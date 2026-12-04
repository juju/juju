// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"
	"gopkg.in/yaml.v3"

	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/domain/export"
	exportstate "github.com/juju/juju/domain/export/state/model"
	"github.com/juju/juju/domain/export/types/v4_1_0"
	importstate "github.com/juju/juju/domain/modelimport/state/model"
	relationstate "github.com/juju/juju/domain/relation/state"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type roundTripSuite struct {
	schematesting.ModelSuite
}

func TestRoundTripSuite(t *testing.T) {
	tc.Run(t, &roundTripSuite{})
}

func (s *roundTripSuite) TestUnitlessMetadataRoundTrip(c *tc.C) {
	s.bootstrapModel(c)
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	payload := &v4_1_0.ModelExport{
		Charm: []v4_1_0.Charm{
			{UUID: "ordinary-charm", SourceID: 1, Revision: 1, ReferenceName: "ordinary", CreateTime: now},
			{UUID: "unitless-charm", SourceID: 1, Revision: 1, ReferenceName: "unitless", CreateTime: now},
		},
		CharmMetadata: []v4_1_0.CharmMetadata{
			{CharmUUID: "ordinary-charm", Name: "ordinary", Unitless: false},
			{CharmUUID: "unitless-charm", Name: "unitless", Unitless: true},
		},
	}

	data, err := yaml.Marshal(payload)
	c.Assert(err, tc.ErrorIsNil)
	decoded, err := export.DecodePayload(semversion.MustParse("4.1.0"), data)
	c.Assert(err, tc.ErrorIsNil)
	decodedPayload, ok := decoded.(v4_1_0.ModelExport)
	c.Assert(ok, tc.IsTrue)
	c.Assert(importstate.NewState(s.TxnRunnerFactory()).Import(c.Context(), &decodedPayload), tc.ErrorIsNil)

	got, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.CharmMetadata, tc.SameContents, payload.CharmMetadata)
}

// TestImportExportRoundTrip imports a payload and re-exports it, asserting the
// generated importer is a faithful write-mirror of the exporter. The payload
// deliberately covers the following cases:
//   - sequence: an FK-free content table (exact round-trip).
//   - provider_space -> space: a foreign key whose child table ("provider_space")
//     sorts before its parent ("space"), so the child is inserted before the
//     parent. This only succeeds because the importer defers foreign-key checks
//     to commit; with eager checks (which the model DB enforces by default) it
//     would fail.
//   - space: a seeded-extensible table. Its well-known alpha seed row is skipped
//     by ON CONFLICT DO NOTHING (not duplicated) while the user-created space is
//     inserted.
//   - unit_resource: a row with a denormalized resource name and its complete
//     foreign-key chain (exact round-trip).
//   - relation_status: integer IDs and both NULL and non-NULL metadata survive
//     YAML serialisation, import and export.
//   - relation settings: zero and positive revisions and their sequence survive
//     the round trip, and subsequent writes continue the imported sequence.
func (s *roundTripSuite) TestImportExportRoundTrip(c *tc.C) {
	const (
		userSpaceUUID = "11111111-1111-1111-1111-111111111111"
		charmUUID     = "22222222-2222-2222-2222-222222222222"
		appUUID       = "33333333-3333-3333-3333-333333333333"
		netNodeUUID   = "44444444-4444-4444-4444-444444444444"
		unitUUID      = "55555555-5555-5555-5555-555555555555"
		resourceUUID  = "66666666-6666-6666-6666-666666666666"
		joiningUUID   = "77777777-7777-7777-7777-777777777777"
		joinedUUID    = "88888888-8888-8888-8888-888888888888"
		resourceName  = "foo"
	)
	s.bootstrapModel(c)
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	payload := &v4_1_0.ModelExport{
		Application: []v4_1_0.Application{{
			UUID: appUUID, Name: "test-app", LifeID: 0, CharmUUID: charmUUID,
			SpaceUUID: "656b4a82-e28c-53d6-a014-f0dd53417eb6",
		}},
		ApplicationEndpoint: []v4_1_0.ApplicationEndpoint{{
			UUID: "app-endpoint", ApplicationUUID: appUUID,
			CharmRelationUUID: "charm-relation",
		}},
		Charm: []v4_1_0.Charm{{
			UUID: charmUUID, SourceID: 1, Revision: 1,
			ReferenceName: "test-charm", CreateTime: now,
		}},
		CharmRelation: []v4_1_0.CharmRelation{{
			UUID: "charm-relation", CharmUUID: charmUUID, Name: "peer", RoleID: 2,
		}},
		CharmResource: []v4_1_0.CharmResource{{
			CharmUUID: charmUUID, Name: resourceName, KindID: 0,
		}},
		NetNode: []v4_1_0.NetNode{{UUID: netNodeUUID}},
		Resource: []v4_1_0.Resource{{
			UUID: resourceUUID, CharmUUID: charmUUID,
			CharmResourceName: resourceName, OriginTypeID: 0,
			StateID: 0, CreatedAt: now,
		}},
		Relation: []v4_1_0.Relation{
			{UUID: joiningUUID, RelationID: 0},
			{UUID: joinedUUID, RelationID: 1},
		},
		RelationApplicationSettingsHash: []v4_1_0.RelationApplicationSettingsHash{
			{RelationEndpointUUID: "joining-endpoint", Sha256: "app-hash", Revision: 10},
			{RelationEndpointUUID: "joined-endpoint", Sha256: "legacy-app-hash", Revision: 0},
		},
		RelationEndpoint: []v4_1_0.RelationEndpoint{
			{UUID: "joining-endpoint", RelationUUID: joiningUUID, EndpointUUID: "app-endpoint"},
			{UUID: "joined-endpoint", RelationUUID: joinedUUID, EndpointUUID: "app-endpoint"},
		},
		RelationStatus: []v4_1_0.RelationStatus{
			{RelationUUID: joiningUUID, RelationStatusTypeID: 0},
			{RelationUUID: joinedUUID, RelationStatusTypeID: 1, Message: new("joined"), UpdatedAt: &now},
		},
		RelationUnit: []v4_1_0.RelationUnit{
			{UUID: "joining-unit", RelationEndpointUUID: "joining-endpoint", UnitUUID: unitUUID},
			{UUID: "joined-unit", RelationEndpointUUID: "joined-endpoint", UnitUUID: unitUUID},
		},
		RelationUnitSettingsHash: []v4_1_0.RelationUnitSettingsHash{
			{RelationUnitUUID: "joining-unit", Sha256: "unit-hash", Revision: 11},
			{RelationUnitUUID: "joined-unit", Sha256: "legacy-unit-hash", Revision: 0},
		},
		Sequence: []v4_1_0.Sequence{
			{Namespace: "machine", Value: 7},
			{Namespace: "unit", Value: 3},
			{Namespace: "relation-settings_" + joiningUUID, Value: 11},
		},
		Space: []v4_1_0.Space{
			{UUID: userSpaceUUID, Name: "user-space"},
		},
		ProviderSpace: []v4_1_0.ProviderSpace{
			{ProviderID: "provider-1", SpaceUUID: userSpaceUUID},
		},
		Unit: []v4_1_0.Unit{{
			UUID: unitUUID, Name: "test-app/0", LifeID: 0,
			ApplicationUUID: appUUID, NetNodeUUID: netNodeUUID,
			CharmUUID: charmUUID,
		}},
		UnitStateRelation: []v4_1_0.UnitStateRelation{
			{UnitUUID: unitUUID, Key: 0, Value: "zero"},
			{UnitUUID: unitUUID, Key: 1, Value: "one"},
		},
		UnitResource: []v4_1_0.UnitResource{{
			ResourceUUID: resourceUUID, UnitUUID: unitUUID,
			CharmResourceName: resourceName, AddedAt: now,
		}},
	}

	data, err := yaml.Marshal(payload)
	c.Assert(err, tc.ErrorIsNil)
	decoded, err := export.DecodePayload(semversion.MustParse("4.1.0"), data)
	c.Assert(err, tc.ErrorIsNil)
	decodedPayload, ok := decoded.(v4_1_0.ModelExport)
	c.Assert(ok, tc.IsTrue)

	importSt := importstate.NewState(s.TxnRunnerFactory())
	err = importSt.Import(c.Context(), &decodedPayload)
	c.Assert(err, tc.ErrorIsNil)

	exportSt := exportstate.NewState(s.TxnRunnerFactory())
	got, err := exportSt.Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// FK-free content tables round-trip exactly.
	c.Check(got.Sequence, tc.SameContents, payload.Sequence)
	c.Check(got.ProviderSpace, tc.SameContents, payload.ProviderSpace)
	c.Check(got.UnitResource, tc.DeepEquals, payload.UnitResource)
	c.Check(got.RelationStatus, tc.SameContents, payload.RelationStatus)
	c.Check(got.UnitStateRelation, tc.SameContents, payload.UnitStateRelation)
	c.Check(got.RelationApplicationSettingsHash, tc.SameContents, payload.RelationApplicationSettingsHash)
	c.Check(got.RelationUnitSettingsHash, tc.SameContents, payload.RelationUnitSettingsHash)

	data, err = yaml.Marshal(got)
	c.Assert(err, tc.ErrorIsNil)
	decoded, err = export.DecodePayload(semversion.MustParse("4.1.0"), data)
	c.Assert(err, tc.ErrorIsNil)
	reexported, ok := decoded.(v4_1_0.ModelExport)
	c.Assert(ok, tc.IsTrue)
	c.Check(reexported.RelationStatus, tc.SameContents, payload.RelationStatus)
	c.Check(reexported.UnitStateRelation, tc.SameContents, payload.UnitStateRelation)
	c.Check(reexported.RelationStatusType, tc.SameContents, got.RelationStatusType)
	c.Check(reexported.RelationApplicationSettingsHash, tc.SameContents, payload.RelationApplicationSettingsHash)
	c.Check(reexported.RelationUnitSettingsHash, tc.SameContents, payload.RelationUnitSettingsHash)

	relationSt := relationstate.NewState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c), nil)
	err = relationSt.SetRelationUnitSettings(c.Context(), corerelation.UnitUUID("joining-unit"), map[string]string{"token": "updated"}, nil)
	c.Assert(err, tc.ErrorIsNil)
	changes, err := relationSt.GetConsumerRelationUnitsChange(c.Context(), joiningUUID, appUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.UnitsSettingsVersions, tc.DeepEquals, map[string]int64{"test-app/0": 12})
	c.Check(changes.AppSettingsVersion, tc.DeepEquals, map[string]int64{"test-app": 10})

	// The user space was imported; the alpha seed row was preserved exactly once
	// (skipped by ON CONFLICT DO NOTHING, not duplicated).
	var userSpaces, alphaSpaces int
	for _, sp := range got.Space {
		switch sp.UUID {
		case userSpaceUUID:
			c.Check(sp.Name, tc.Equals, "user-space")
			userSpaces++
		default:
			if sp.Name == "alpha" {
				alphaSpaces++
			}
		}
	}
	c.Check(userSpaces, tc.Equals, 1)
	c.Check(alphaSpaces, tc.Equals, 1)
}

// TestRemovalForceRoundTrip imports removal jobs with both force values and
// asserts they are exported and stored as booleans.
func (s *roundTripSuite) TestRemovalForceRoundTrip(c *tc.C) {
	s.bootstrapModel(c)
	now := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	payload := &v4_1_0.ModelExport{
		Removal: []v4_1_0.Removal{
			{UUID: "r-false", RemovalTypeID: 0, EntityUUID: "e1", Force: false, ScheduledFor: now},
			{UUID: "r-true", RemovalTypeID: 0, EntityUUID: "e2", Force: true, ScheduledFor: now, Arg: new("{}")},
		},
	}

	err := importstate.NewState(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	got, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.Removal, tc.SameContents, payload.Removal)

	var stored map[string]bool
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT uuid, force FROM removal`)
		if err != nil {
			return err
		}
		defer rows.Close()
		stored = map[string]bool{}
		for rows.Next() {
			var uuid string
			var force bool
			if err := rows.Scan(&uuid, &force); err != nil {
				return err
			}
			stored[uuid] = force
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(stored, tc.DeepEquals, map[string]bool{"r-false": false, "r-true": true})

	// The booleans are persisted as the integers 0 and 1.
	var raw int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM removal
WHERE  (uuid = 'r-false' AND CAST(force AS TEXT) = '0' AND typeof(force) = 'integer')
OR     (uuid = 'r-true'  AND CAST(force AS TEXT) = '1' AND typeof(force) = 'integer')
`).Scan(&raw)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(raw, tc.Equals, 2)
}

func (s *roundTripSuite) bootstrapModel(c *tc.C) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES (?, ?, 'test-model', 'test-qualifier', 'iaas', 'test-cloud', 'test-cloud-type')
`, s.ModelUUID(), "controller-uuid"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO model_agent (model_uuid) VALUES (?)`, s.ModelUUID())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

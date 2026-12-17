// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package to_v4_1_0

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	coreerrors "github.com/juju/juju/core/errors"
	corelogger "github.com/juju/juju/core/logger"
	"github.com/juju/juju/domain/export/types/v4_0_12"
	"github.com/juju/juju/domain/export/types/v4_1_0"
)

type deltasSuite struct{}

func TestDeltasSuite(t *testing.T) {
	tc.Run(t, &deltasSuite{})
}

// TestRelationApplicationSettingDropsEmptyValues verifies that a set value is
// carried through while NULL and empty values are dropped, since the 4.1.0
// value column is NOT NULL and disallows the empty string.
func (s *deltasSuite) TestRelationApplicationSettingDropsEmptyValues(c *tc.C) {
	src := []v4_0_12.RelationApplicationSetting{
		{RelationEndpointUUID: "re-uuid", Key: "set", Value: new("v")},
		{RelationEndpointUUID: "re-uuid", Key: "null", Value: nil},
		{RelationEndpointUUID: "re-uuid", Key: "empty", Value: new("")},
	}

	got, err := deltas{}.RelationApplicationSetting(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.RelationApplicationSetting{
		{RelationEndpointUUID: "re-uuid", Key: "set", Value: "v"},
	})
}

// TestRelationUnitSettingDropsEmptyValues verifies that a set value is carried
// through while NULL and empty values are dropped, since the 4.1.0 value column
// is NOT NULL and disallows the empty string.
func (s *deltasSuite) TestRelationUnitSettingDropsEmptyValues(c *tc.C) {
	src := []v4_0_12.RelationUnitSetting{
		{RelationUnitUUID: "ru-uuid", Key: "set", Value: new("v")},
		{RelationUnitUUID: "ru-uuid", Key: "null", Value: nil},
		{RelationUnitUUID: "ru-uuid", Key: "empty", Value: new("")},
	}

	got, err := deltas{}.RelationUnitSetting(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.RelationUnitSetting{
		{RelationUnitUUID: "ru-uuid", Key: "set", Value: "v"},
	})
}

func (s *deltasSuite) TestRelationSettingsHashesPreserveLegacyVersions(c *tc.C) {
	const (
		applicationHash          = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		unitHash                 = "89abcdef0123456789abcdef0123456789abcdef0123456789abcdef01234567"
		applicationVersion int64 = 0x3736353433323130
		unitVersion        int64 = 0x6665646362613938
	)
	src := v4_0_12.ModelExport{
		RelationApplicationSettingsHash: []v4_0_12.RelationApplicationSettingsHash{
			{RelationEndpointUUID: "endpoint-a", Sha256: applicationHash},
			{RelationEndpointUUID: "endpoint-b", Sha256: ""},
		},
		RelationUnitSettingsHash: []v4_0_12.RelationUnitSettingsHash{
			{RelationUnitUUID: "unit-a", Sha256: unitHash},
			{RelationUnitUUID: "unit-b", Sha256: ""},
		},
		Sequence: []v4_0_12.Sequence{
			{Namespace: "machine", Value: 7},
			{Namespace: "relation-settings_relation-a", Value: 10000},
		},
	}
	originalSequences := slices.Clone(src.Sequence)

	transform := NewTransform(NewDeltas())
	got, err := transform(c.Context(), src)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.RelationApplicationSettingsHash, tc.DeepEquals, []v4_1_0.RelationApplicationSettingsHash{
		{RelationEndpointUUID: "endpoint-a", Sha256: applicationHash, Revision: applicationVersion},
		{RelationEndpointUUID: "endpoint-b", Sha256: "", Revision: 0},
	})
	c.Check(got.RelationUnitSettingsHash, tc.DeepEquals, []v4_1_0.RelationUnitSettingsHash{
		{RelationUnitUUID: "unit-a", Sha256: unitHash, Revision: unitVersion},
		{RelationUnitUUID: "unit-b", Sha256: "", Revision: 0},
	})
	c.Check(got.Sequence, tc.SameContents, []v4_1_0.Sequence{
		{Namespace: "machine", Value: 7},
		{Namespace: "relation-settings_relation-a", Value: 10000},
	})
	c.Check(src.Sequence, tc.DeepEquals, originalSequences)
	repeated, err := transform(c.Context(), src)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(repeated.Sequence, tc.DeepEquals, got.Sequence)

	empty, err := transform(c.Context(), v4_0_12.ModelExport{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(empty.RelationApplicationSettingsHash, tc.HasLen, 0)
	c.Check(empty.RelationUnitSettingsHash, tc.HasLen, 0)
	c.Check(empty.Sequence, tc.HasLen, 0)
}

func (s *deltasSuite) TestLegacyHashToInt(c *tc.C) {
	for _, test := range []struct {
		hash    string
		version int64
	}{
		{hash: "", version: 0},
		{hash: "42", version: 0x3234},
		{hash: "01234567", version: 0x3736353433323130},
		{hash: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", version: 0x6666666666666666},
	} {
		c.Check(hashToInt(test.hash), tc.Equals, test.version, tc.Commentf("hash %q", test.hash))
	}
}

func (s *deltasSuite) TestApplicationScale(c *tc.C) {
	scale := int64(2)
	target := int64(3)
	scaling := true
	src := []v4_0_12.ApplicationScale{{
		ApplicationUUID: "app-uuid",
		Scale:           &scale,
		ScaleTarget:     &target,
		Scaling:         &scaling,
	}}

	got, err := deltas{}.ApplicationScale(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.ApplicationScale{{
		ApplicationUUID: "app-uuid",
		Scale:           &scale,
		ScaleTarget:     &target,
		Scaling:         &scaling,
		StartOrdinal:    0,
	}})
}

// TestOfferLeavesDescriptionNil verifies that offers exported from a 4.0.12
// model, which has no offer description column, are carried through with a
// nil description.
func (s *deltasSuite) TestOfferLeavesDescriptionNil(c *tc.C) {
	src := []v4_0_12.Offer{
		{UUID: "offer-uuid", Name: "test-offer"},
	}

	got, err := deltas{}.Offer(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.Offer{
		{UUID: "offer-uuid", Name: "test-offer", Description: nil},
	})
}

func (s *deltasSuite) TestRelationUnitDepartureStartsEmpty(c *tc.C) {
	got, err := deltas{}.RelationUnitDeparture(c.Context(), &v4_0_12.ModelExport{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.HasLen, 0)
}

// TestSecretRemoteUnitConsumerAddsOfferConnection verifies that each remote
// consumer is assigned the offer connection of the synthetic application it
// is named after, and that consumers without an offer connection are
// dropped.
func (s *deltasSuite) TestSecretRemoteUnitConsumerAddsOfferConnection(c *tc.C) {
	model := &v4_0_12.ModelExport{
		Application: []v4_0_12.Application{
			{UUID: "synth-uuid", Name: "remote-synth"},
			{UUID: "local-uuid", Name: "local"},
		},
		ApplicationRemoteConsumer: []v4_0_12.ApplicationRemoteConsumer{
			{OfferConnectionUUID: "synth-uuid"},
		},
	}
	src := []v4_0_12.SecretRemoteUnitConsumer{
		{SecretID: "secret-1", UnitName: "remote-synth/0", CurrentRevision: 1},
		{SecretID: "secret-1", UnitName: "local/0", CurrentRevision: 2},
		{SecretID: "secret-2", UnitName: "removed/0", CurrentRevision: 3},
		{SecretID: "secret-2", UnitName: "remote-synth/1", CurrentRevision: 4},
	}

	log := &deltaWarningLogger{}
	got, err := (deltas{logger: log}).SecretRemoteUnitConsumer(c.Context(), src, model)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(log.warnings, tc.DeepEquals, []string{
		`dropping remote consumer "local/0" of secret "secret-1": offer connection not found`,
		`dropping remote consumer "removed/0" of secret "secret-2": application not found`,
	})
	c.Check(got, tc.DeepEquals, []v4_1_0.SecretRemoteUnitConsumer{
		{SecretID: "secret-1", OfferConnectionUUID: "synth-uuid", UnitName: "remote-synth/0", CurrentRevision: 1},
		{SecretID: "secret-2", OfferConnectionUUID: "synth-uuid", UnitName: "remote-synth/1", CurrentRevision: 4},
	})
}

func (s *deltasSuite) TestSecretRemoteUnitConsumerDropsInvalidNamesAndPreservesValidConsumers(c *tc.C) {
	appUUID := "12345678-1234-1234-1234-123456789abc"
	appName := coreapplication.RemoteApplicationNameFromUUID(coreapplication.UUID(appUUID))
	model := &v4_0_12.ModelExport{
		Application:               []v4_0_12.Application{{UUID: appUUID, Name: appName}},
		ApplicationRemoteConsumer: []v4_0_12.ApplicationRemoteConsumer{{OfferConnectionUUID: appUUID}},
	}
	invalidNames := []string{"not-a-unit", "/0", appName + "/-1", appName + "/01", appUUID + "/0"}
	src := []v4_0_12.SecretRemoteUnitConsumer{
		{SecretID: "secret-1", UnitName: appName + "/0", CurrentRevision: 1},
	}
	for _, unitName := range invalidNames {
		src = append(src, v4_0_12.SecretRemoteUnitConsumer{SecretID: "secret-1", UnitName: unitName, CurrentRevision: 2})
	}
	src = append(src, v4_0_12.SecretRemoteUnitConsumer{SecretID: "secret-2", UnitName: appName + "/1", CurrentRevision: 3})

	log := &deltaWarningLogger{}
	got, err := (deltas{logger: log}).SecretRemoteUnitConsumer(c.Context(), src, model)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.SecretRemoteUnitConsumer{
		{SecretID: "secret-1", OfferConnectionUUID: appUUID, UnitName: appName + "/0", CurrentRevision: 1},
		{SecretID: "secret-2", OfferConnectionUUID: appUUID, UnitName: appName + "/1", CurrentRevision: 3},
	})
	c.Assert(log.warnings, tc.HasLen, len(invalidNames))
	for i, unitName := range invalidNames {
		c.Check(log.warnings[i], tc.Contains,
			fmt.Sprintf("dropping remote consumer %q of secret %q: invalid unit name:", unitName, "secret-1"))
	}
}

type deltaWarningLogger struct {
	corelogger.Logger
	warnings []string
}

func (l *deltaWarningLogger) Warningf(_ context.Context, message string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(message, args...))
}

func (s *deltasSuite) TestUnitResourceAddsNameAndReconcilesDuplicates(c *tc.C) {
	oldTime := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	newTime := oldTime.Add(time.Hour)
	model := &v4_0_12.ModelExport{
		Resource: []v4_0_12.Resource{
			{UUID: "resource-a", CharmUUID: "charm-a", CharmResourceName: "foo"},
			{UUID: "resource-a2", CharmUUID: "charm-a", CharmResourceName: "foo"},
			{UUID: "resource-b", CharmUUID: "charm-b", CharmResourceName: "foo"},
			{UUID: "resource-bar", CharmUUID: "charm-b", CharmResourceName: "bar"},
		},
		Unit: []v4_0_12.Unit{
			{UUID: "unit-0", CharmUUID: "charm-b"},
			{UUID: "unit-1", CharmUUID: "charm-a"},
		},
	}
	src := []v4_0_12.UnitResource{
		{ResourceUUID: "resource-a", UnitUUID: "unit-0", AddedAt: newTime},
		{ResourceUUID: "resource-b", UnitUUID: "unit-0", AddedAt: oldTime},
		{ResourceUUID: "resource-bar", UnitUUID: "unit-0", AddedAt: newTime},
		{ResourceUUID: "resource-a", UnitUUID: "unit-1", AddedAt: oldTime},
		{ResourceUUID: "resource-a2", UnitUUID: "unit-1", AddedAt: newTime},
	}

	got, err := deltas{}.UnitResource(c.Context(), src, model)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.UnitResource{
		{
			ResourceUUID:      "resource-b",
			UnitUUID:          "unit-0",
			CharmResourceName: "foo",
			AddedAt:           oldTime,
		}, {
			ResourceUUID:      "resource-bar",
			UnitUUID:          "unit-0",
			CharmResourceName: "bar",
			AddedAt:           newTime,
		}, {
			ResourceUUID:      "resource-a2",
			UnitUUID:          "unit-1",
			CharmResourceName: "foo",
			AddedAt:           newTime,
		},
	})
}

func (s *deltasSuite) TestUnitResourceBreaksEqualTimestampTieByUUID(c *tc.C) {
	addedAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	model := &v4_0_12.ModelExport{
		Resource: []v4_0_12.Resource{
			{UUID: "resource-a", CharmUUID: "charm-a", CharmResourceName: "foo"},
			{UUID: "resource-b", CharmUUID: "charm-a", CharmResourceName: "foo"},
		},
		Unit: []v4_0_12.Unit{{UUID: "unit-0", CharmUUID: "charm-a"}},
	}

	for _, src := range [][]v4_0_12.UnitResource{
		{
			{ResourceUUID: "resource-a", UnitUUID: "unit-0", AddedAt: addedAt},
			{ResourceUUID: "resource-b", UnitUUID: "unit-0", AddedAt: addedAt},
		}, {
			{ResourceUUID: "resource-b", UnitUUID: "unit-0", AddedAt: addedAt},
			{ResourceUUID: "resource-a", UnitUUID: "unit-0", AddedAt: addedAt},
		},
	} {
		got, err := deltas{}.UnitResource(c.Context(), src, model)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, []v4_1_0.UnitResource{{
			ResourceUUID:      "resource-b",
			UnitUUID:          "unit-0",
			CharmResourceName: "foo",
			AddedAt:           addedAt,
		}})
	}
}

// TestTextIDsParsedToIntegers verifies that identifier columns that changed
// from TEXT to INTEGER are parsed while every other field, including NULL
// values, survives the hand-written conversions.
func (s *deltasSuite) TestTextIDsParsedToIntegers(c *tc.C) {
	ctx := c.Context()
	startedAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

	agents, err := deltas{}.ApplicationAgent(ctx, []v4_0_12.ApplicationAgent{
		{ApplicationUUID: "a", PasswordHashAlgorithmID: new("0"), PasswordHash: new("app-hash")},
		{ApplicationUUID: "b"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(agents, tc.DeepEquals, []v4_1_0.ApplicationAgent{
		{ApplicationUUID: "a", PasswordHashAlgorithmID: new(int64(0)), PasswordHash: new("app-hash")},
		{ApplicationUUID: "b"},
	})

	machines, err := deltas{}.Machine(ctx, []v4_0_12.Machine{
		{
			UUID:                    "m",
			Name:                    "0",
			NetNodeUUID:             "machine-node",
			LifeID:                  1,
			Nonce:                   new("nonce"),
			PasswordHashAlgorithmID: new("2"),
			PasswordHash:            new("machine-hash"),
			ForceDestroyed:          new(true),
			AgentStartedAt:          &startedAt,
			Hostname:                new("host"),
			KeepInstance:            new(true),
		},
		{UUID: "m-null", Name: "1", NetNodeUUID: "machine-node-null", LifeID: 2},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.DeepEquals, []v4_1_0.Machine{
		{
			UUID:                    "m",
			Name:                    "0",
			NetNodeUUID:             "machine-node",
			LifeID:                  1,
			Nonce:                   new("nonce"),
			PasswordHashAlgorithmID: new(int64(2)),
			PasswordHash:            new("machine-hash"),
			ForceDestroyed:          new(true),
			AgentStartedAt:          &startedAt,
			Hostname:                new("host"),
			KeepInstance:            new(true),
		},
		{UUID: "m-null", Name: "1", NetNodeUUID: "machine-node-null", LifeID: 2},
	})

	units, err := deltas{}.Unit(ctx, []v4_0_12.Unit{
		{
			UUID:                    "u",
			Name:                    "app/0",
			LifeID:                  2,
			ApplicationUUID:         "a",
			NetNodeUUID:             "unit-node",
			CharmUUID:               "c",
			PasswordHashAlgorithmID: new("3"),
			PasswordHash:            new("unit-hash"),
		},
		{UUID: "u-null", Name: "app/1", LifeID: 1, ApplicationUUID: "a", NetNodeUUID: "unit-node-null", CharmUUID: "c"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(units, tc.DeepEquals, []v4_1_0.Unit{
		{
			UUID:                    "u",
			Name:                    "app/0",
			LifeID:                  2,
			ApplicationUUID:         "a",
			NetNodeUUID:             "unit-node",
			CharmUUID:               "c",
			PasswordHashAlgorithmID: new(int64(3)),
			PasswordHash:            new("unit-hash"),
		},
		{UUID: "u-null", Name: "app/1", LifeID: 1, ApplicationUUID: "a", NetNodeUUID: "unit-node-null", CharmUUID: "c"},
	})

	appPlatforms, err := deltas{}.ApplicationPlatform(ctx, []v4_0_12.ApplicationPlatform{
		{ApplicationUUID: "a", OsID: "1", Channel: new("24.04"), ArchitectureID: 2},
		{ApplicationUUID: "b", OsID: "0", ArchitectureID: 1},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(appPlatforms, tc.DeepEquals, []v4_1_0.ApplicationPlatform{
		{ApplicationUUID: "a", OsID: 1, Channel: new("24.04"), ArchitectureID: 2},
		{ApplicationUUID: "b", OsID: 0, ArchitectureID: 1},
	})

	machinePlatforms, err := deltas{}.MachinePlatform(ctx, []v4_0_12.MachinePlatform{
		{MachineUUID: "m", OsID: "1", Channel: new("24.04"), ArchitectureID: 2},
		{MachineUUID: "m-null", OsID: "0", ArchitectureID: 1},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machinePlatforms, tc.DeepEquals, []v4_1_0.MachinePlatform{
		{MachineUUID: "m", OsID: 1, Channel: new("24.04"), ArchitectureID: 2},
		{MachineUUID: "m-null", OsID: 0, ArchitectureID: 1},
	})

	configs, err := deltas{}.CharmConfig(ctx, []v4_0_12.CharmConfig{
		{CharmUUID: "c", Key: "k", TypeID: new("4"), DefaultValue: new("default"), Description: new("description")},
		{CharmUUID: "c", Key: "nil"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(configs, tc.DeepEquals, []v4_1_0.CharmConfig{
		{CharmUUID: "c", Key: "k", TypeID: new(int64(4)), DefaultValue: new("default"), Description: new("description")},
		{CharmUUID: "c", Key: "nil"},
	})

	lives, err := deltas{}.ModelLife(ctx, []v4_0_12.ModelLife{{ModelUUID: "m", LifeID: "1"}}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lives, tc.DeepEquals, []v4_1_0.ModelLife{{ModelUUID: "m", LifeID: 1}})

	perms, err := deltas{}.SecretPermission(ctx, []v4_0_12.SecretPermission{
		{SecretID: "s", RoleID: 1, SubjectUUID: "subject", SubjectTypeID: 2, ScopeUUID: "scope", ScopeTypeID: "3"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(perms, tc.DeepEquals, []v4_1_0.SecretPermission{
		{SecretID: "s", RoleID: 1, SubjectUUID: "subject", SubjectTypeID: 2, ScopeUUID: "scope", ScopeTypeID: 3},
	})
}

// TestTextIDsRejectInvalid verifies that malformed required and optional IDs
// halt the transform and retain their NotValid classification through wrapping.
func (s *deltasSuite) TestTextIDsRejectInvalid(c *tc.C) {
	transform := NewTransform(deltas{})
	for _, id := range []string{"", "alive", "1.5", "9223372036854775808"} {
		c.Logf("invalid ID %q", id)
		_, err := transform(c.Context(), v4_0_12.ModelExport{
			ModelLife: []v4_0_12.ModelLife{{ModelUUID: "m", LifeID: id}},
		})
		c.Check(err, tc.ErrorMatches, `ModelLife delta: invalid life_id .*`)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)

		_, err = transform(c.Context(), v4_0_12.ModelExport{
			Unit: []v4_0_12.Unit{{UUID: "u", PasswordHashAlgorithmID: &id}},
		})
		c.Check(err, tc.ErrorMatches, `Unit delta: invalid password_hash_algorithm_id .*`)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

// TestRelationStatusParsesIDs verifies every seeded status ID is converted
// without changing nullable messages or timestamps.
func (s *deltasSuite) TestRelationStatusParsesIDs(c *tc.C) {
	since := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	var statuses []v4_0_12.RelationStatus
	var types []v4_0_12.RelationStatusType
	var expectedStatuses []v4_1_0.RelationStatus
	var expectedTypes []v4_1_0.RelationStatusType
	for id, name := range []string{"joining", "joined", "broken", "suspending", "suspended", "error"} {
		textID := strconv.Itoa(id)
		var message *string
		var updatedAt *time.Time
		if id%2 != 0 {
			message, updatedAt = &name, &since
		}
		statuses = append(statuses, v4_0_12.RelationStatus{
			RelationUUID: textID, RelationStatusTypeID: textID,
			Message: message, UpdatedAt: updatedAt,
		})
		types = append(types, v4_0_12.RelationStatusType{ID: textID, Name: name})
		expectedStatuses = append(expectedStatuses, v4_1_0.RelationStatus{
			RelationUUID: textID, RelationStatusTypeID: int64(id),
			Message: message, UpdatedAt: updatedAt,
		})
		expectedTypes = append(expectedTypes, v4_1_0.RelationStatusType{ID: int64(id), Name: name})
	}

	gotStatuses, err := deltas{}.RelationStatus(c.Context(), statuses, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatuses, tc.DeepEquals, expectedStatuses)

	gotTypes, err := deltas{}.RelationStatusType(c.Context(), types, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotTypes, tc.DeepEquals, expectedTypes)
}

// TestRelationStatusRejectsInvalidIDs checks that malformed or overflowing
// identifiers halt the transform rather than silently becoming zero.
func (s *deltasSuite) TestRelationStatusRejectsInvalidIDs(c *tc.C) {
	transform := NewTransform(deltas{})
	for _, id := range []string{"", "joined", "1.5", "9223372036854775808"} {
		c.Logf("invalid ID %q", id)
		_, err := transform(c.Context(), v4_0_12.ModelExport{
			RelationStatus: []v4_0_12.RelationStatus{{RelationUUID: "r", RelationStatusTypeID: id}},
		})
		c.Check(err, tc.ErrorMatches, `RelationStatus delta: invalid relation_status_type_id .*`)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)

		_, err = transform(c.Context(), v4_0_12.ModelExport{
			RelationStatusType: []v4_0_12.RelationStatusType{{ID: id, Name: "joining"}},
		})
		c.Check(err, tc.ErrorMatches, `RelationStatusType delta: invalid relation_status_type.id .*`)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

func (s *deltasSuite) TestUnitStateRelationKeys(c *tc.C) {
	transform := NewTransform(deltas{})
	got, err := transform(c.Context(), v4_0_12.ModelExport{
		UnitStateRelation: []v4_0_12.UnitStateRelation{
			{UnitUUID: "unit-0", Key: "0", Value: "zero"},
			{UnitUUID: "unit-1", Key: "42", Value: "checkpoint"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.UnitStateRelation, tc.DeepEquals, []v4_1_0.UnitStateRelation{
		{UnitUUID: "unit-0", Key: 0, Value: "zero"},
		{UnitUUID: "unit-1", Key: 42, Value: "checkpoint"},
	})

	for _, key := range []string{"", "bad", "1.5", "9223372036854775808"} {
		_, err := transform(c.Context(), v4_0_12.ModelExport{
			UnitStateRelation: []v4_0_12.UnitStateRelation{{UnitUUID: "unit-0", Key: key}},
		})
		c.Check(err, tc.ErrorMatches, `UnitStateRelation delta: unit state relation for "unit-0": invalid unit_state_relation.key .*`)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

// TestRemovalConvertsForceToBoolean verifies that the legacy integer flag maps
// 0 to false and 1 to true, and that every other field is carried unchanged.
func (s *deltasSuite) TestRemovalConvertsForceToBoolean(c *tc.C) {
	scheduled := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	src := []v4_0_12.Removal{
		{UUID: "a", RemovalTypeID: 1, EntityUUID: "e1", Force: 0, ScheduledFor: scheduled},
		{UUID: "b", RemovalTypeID: 2, EntityUUID: "e2", Force: 1, ScheduledFor: scheduled, Arg: new("{}")},
	}

	got, err := deltas{}.Removal(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.Removal{
		{UUID: "a", RemovalTypeID: 1, EntityUUID: "e1", Force: false, ScheduledFor: scheduled},
		{UUID: "b", RemovalTypeID: 2, EntityUUID: "e2", Force: true, ScheduledFor: scheduled, Arg: new("{}")},
	})
}

// TestRemovalRejectsInvalidForce verifies that any value other than 0 or 1 is
// rejected, naming the offending job, and that no partial result is returned
// even when valid rows precede the invalid one.
func (s *deltasSuite) TestRemovalRejectsInvalidForce(c *tc.C) {
	for _, force := range []int64{-1, 2, 100, math.MinInt64, math.MaxInt64} {
		src := []v4_0_12.Removal{
			{UUID: "valid-false", Force: 0},
			{UUID: "valid-true", Force: 1},
			{UUID: "invalid", Force: force},
		}

		got, err := deltas{}.Removal(c.Context(), src, nil)
		c.Check(err, tc.ErrorMatches, fmt.Sprintf(
			`invalid removal force value %d for "invalid": expected 0 or 1`, force))
		c.Check(got, tc.IsNil)
	}
}

// TestRemovalEmpty verifies that a model without removal jobs produces an
// empty, non-nil slice, as the generated copy of other tables does.
func (s *deltasSuite) TestRemovalEmpty(c *tc.C) {
	got, err := deltas{}.Removal(c.Context(), nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.NotNil)
	c.Check(got, tc.HasLen, 0)
}

// TestCharmContainerMountCopiesKey verifies that every field is carried through
// and the container key, now NOT NULL, is dereferenced.
func (s *deltasSuite) TestCharmContainerMountCopiesKey(c *tc.C) {
	src := []v4_0_12.CharmContainerMount{
		{ArrayIndex: 0, CharmUUID: "charm-uuid", CharmContainerKey: new("c1"),
			Storage: new("data"), Location: new("/data")},
		{ArrayIndex: 1, CharmUUID: "charm-uuid", CharmContainerKey: new("c1")},
	}

	got, err := deltas{}.CharmContainerMount(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_1_0.CharmContainerMount{
		{ArrayIndex: 0, CharmUUID: "charm-uuid", CharmContainerKey: "c1",
			Storage: new("data"), Location: new("/data")},
		{ArrayIndex: 1, CharmUUID: "charm-uuid", CharmContainerKey: "c1"},
	})
}

// TestCharmContainerMountRejectsNullKey verifies that a mount without a
// container key is rejected and that no partial result is returned.
func (s *deltasSuite) TestCharmContainerMountRejectsNullKey(c *tc.C) {
	src := []v4_0_12.CharmContainerMount{
		{ArrayIndex: 0, CharmUUID: "charm-uuid", CharmContainerKey: new("c1")},
		{ArrayIndex: 1, CharmUUID: "charm-uuid"},
	}

	got, err := deltas{}.CharmContainerMount(c.Context(), src, nil)
	c.Check(err, tc.ErrorMatches,
		`charm container mount 1 for charm "charm-uuid" has no container key`)
	c.Check(got, tc.IsNil)
}

// TestCharmManifestBasePreservesRows covers nullable attributes and positions
// distinguished by either index or the charm UUID.
func (s *deltasSuite) TestCharmManifestBasePreservesRows(c *tc.C) {
	src := []v4_0_12.CharmManifestBase{
		{CharmUUID: "charm-a", ArrayIndex: 0, NestedArrayIndex: 0, Risk: "stable"},
		{CharmUUID: "charm-a", ArrayIndex: 0, NestedArrayIndex: 1, OsID: new(int64(0)),
			Track: new("22.04"), Risk: "edge", Branch: new("test"), ArchitectureID: new(int64(0))},
		{CharmUUID: "charm-a", ArrayIndex: 1, NestedArrayIndex: 0, Risk: "stable"},
		{CharmUUID: "charm-b", ArrayIndex: 0, NestedArrayIndex: 0, Risk: "stable"},
	}
	got, err := deltas{}.CharmManifestBase(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	want := make([]v4_1_0.CharmManifestBase, len(src))
	for i, base := range src {
		want[i] = v4_1_0.CharmManifestBase(base)
	}
	c.Check(got, tc.DeepEquals, want)
}

// TestCharmManifestBaseRejectsDuplicatePosition checks both identical rows and
// rows whose descriptive attributes differed under the legacy key.
func (s *deltasSuite) TestCharmManifestBaseRejectsDuplicatePosition(c *tc.C) {
	base := v4_0_12.CharmManifestBase{
		CharmUUID: "charm-a", ArrayIndex: 2, NestedArrayIndex: 3, Risk: "stable",
	}
	for _, track := range []*string{nil, new("24.04")} {
		duplicate := base
		duplicate.Track = track
		got, err := deltas{}.CharmManifestBase(c.Context(), []v4_0_12.CharmManifestBase{base, duplicate}, nil)
		c.Check(err, tc.ErrorMatches, `duplicate charm manifest base position \(2, 3\) for charm "charm-a"`)
		c.Check(got, tc.IsNil)
	}
}

func (s *deltasSuite) TestCharmManifestBaseEmpty(c *tc.C) {
	got, err := deltas{}.CharmManifestBase(c.Context(), nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.NotNil)
	c.Check(got, tc.HasLen, 0)
}

// TestCharmContainerMountEmpty verifies that a model without container mounts
// produces an empty, non-nil slice, as the generated copy of other tables does.
func (s *deltasSuite) TestCharmContainerMountEmpty(c *tc.C) {
	got, err := deltas{}.CharmContainerMount(c.Context(), nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.NotNil)
	c.Check(got, tc.HasLen, 0)
}

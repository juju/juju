// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"

	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/domain/unitstate/internal"
)

type settingsRevisionSnapshot struct {
	unitHash, applicationHash         string
	unitRevision, applicationRevision int64
}

func (s *commitHookSuite) TestCommitHookSettingsRevisionsABA(c *tc.C) {
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	relationUUID := s.addRelation(c)
	endpointUUID := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)
	unitUUID := s.addUnitAndNetNode(c, "source/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, endpointUUID)

	write := func(value string) {
		err := s.state.CommitHookChanges(c.Context(), internal.CommitHookChangesArg{
			UnitUUID: unitUUID.String(),
			RelationSettings: []internal.RelationSettings{{
				RelationUUID:   relationUUID,
				UnitSet:        map[string]string{"token": value},
				ApplicationSet: map[string]string{"token": value},
			}},
		})
		c.Assert(err, tc.ErrorIsNil)
	}

	write("A")
	a := s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID)
	write("B")
	b := s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID)
	write("A")
	current := s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID)
	c.Check(a.unitRevision > 0, tc.IsTrue)
	c.Check(a.applicationRevision > 0, tc.IsTrue)
	c.Check(a.unitRevision != a.applicationRevision, tc.IsTrue)
	c.Check(b.unitRevision > a.unitRevision, tc.IsTrue)
	c.Check(b.applicationRevision > a.applicationRevision, tc.IsTrue)
	c.Check(current.unitRevision > b.unitRevision, tc.IsTrue)
	c.Check(current.applicationRevision > b.applicationRevision, tc.IsTrue)
	c.Check(current.unitHash, tc.Equals, a.unitHash)
	c.Check(current.applicationHash, tc.Equals, a.applicationHash)

	write("A")
	c.Check(s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID), tc.DeepEquals, current)
}

func (s *commitHookSuite) TestHashSettings(c *tc.C) {
	// Keep these vectors in sync with the relation state tests so both
	// writers agree on the persisted hash format.
	for _, test := range []struct {
		settings []relationSetting
		encoded  string
	}{
		{settings: nil, encoded: `[]`},
		{settings: []relationSetting{}, encoded: `[]`},
		{
			settings: []relationSetting{{SettingKey: "x", SettingValue: "one y two"}},
			encoded:  `[{"SettingKey":"x","SettingValue":"one y two"}]`,
		},
		{
			settings: []relationSetting{
				{SettingKey: "x", SettingValue: "one"},
				{SettingKey: "y", SettingValue: "two"},
			},
			encoded: `[{"SettingKey":"x","SettingValue":"one"},{"SettingKey":"y","SettingValue":"two"}]`,
		},
		{
			settings: []relationSetting{{SettingKey: "x one", SettingValue: "y two"}},
			encoded:  `[{"SettingKey":"x one","SettingValue":"y two"}]`,
		},
		{
			settings: []relationSetting{{SettingKey: "", SettingValue: ""}},
			encoded:  `[{"SettingKey":"","SettingValue":""}]`,
		},
		{
			settings: []relationSetting{{SettingKey: "x\"\\", SettingValue: "ä\n\t\x00<>&"}},
			encoded:  `[{"SettingKey":"x\"\\","SettingValue":"ä\n\t\u0000<>&"}]`,
		},
	} {
		expected := sha256.Sum256([]byte(test.encoded))
		for range 2 {
			hash, err := hashSettings(test.settings)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(hash, tc.Equals, hex.EncodeToString(expected[:]), tc.Commentf("settings: %#v", test.settings))
		}
	}
}

func (s *commitHookSuite) TestHashSettingsInvalidUTF8(c *tc.C) {
	for _, setting := range []relationSetting{
		{SettingKey: "\xff", SettingValue: "value"},
		{SettingKey: "key", SettingValue: "\xff"},
	} {
		hash, err := hashSettings([]relationSetting{setting})
		c.Assert(err, tc.ErrorMatches, `(?s)encoding relation settings: .*invalid UTF-8.*`)
		c.Check(hash, tc.Equals, "")
	}
}

func (s *commitHookSuite) TestSettingsHashDistinguishesKeyBoundaries(c *tc.C) {
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	relationUUID := s.addRelation(c)
	endpointUUID := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)
	unitUUID := s.addUnitAndNetNode(c, "source/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, endpointUUID)
	write := func(settings map[string]string) {
		err := s.state.CommitHookChanges(c.Context(), internal.CommitHookChangesArg{
			UnitUUID: unitUUID.String(),
			RelationSettings: []internal.RelationSettings{{
				RelationUUID:   relationUUID,
				UnitSet:        settings,
				ApplicationSet: settings,
			}},
		})
		c.Assert(err, tc.ErrorIsNil)
	}

	write(map[string]string{"x": "one y two"})
	initial := s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID)
	c.Check(initial.unitHash, tc.Equals, initial.applicationHash)
	write(map[string]string{"x": "one", "y": "two"})
	current := s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID)
	c.Check(current.unitHash, tc.Not(tc.Equals), initial.unitHash)
	c.Check(current.applicationHash, tc.Not(tc.Equals), initial.applicationHash)
	c.Check(current.unitHash, tc.Equals, current.applicationHash)
	c.Check(current.unitRevision, tc.GreaterThan, initial.unitRevision)
	c.Check(current.applicationRevision, tc.GreaterThan, initial.applicationRevision)

	write(map[string]string{"x": "one", "y": "two"})
	c.Check(s.settingsRevisionSnapshot(c, relationUnitUUID, endpointUUID), tc.DeepEquals, current)
}

func (s *commitHookSuite) TestSettingsOrderedByKey(c *tc.C) {
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	relationUUID := s.addRelation(c)
	endpointUUID := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)
	unitUUID := s.addUnitAndNetNode(c, "source/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, endpointUUID)

	settings := []relationSetting{
		{SettingKey: "z", SettingValue: "first"},
		{SettingKey: "a", SettingValue: "second"},
		{SettingKey: "ä", SettingValue: "third"},
		{SettingKey: "Z", SettingValue: "fourth"},
		{SettingKey: "aa", SettingValue: "fifth"},
	}
	for _, setting := range settings {
		s.addRelationUnitSetting(c, relationUnitUUID, setting.Key(), setting.Value())
		s.addRelationApplicationSetting(c, endpointUUID, setting.Key(), setting.Value())
	}
	expected := []relationSetting{settings[3], settings[1], settings[4], settings[0], settings[2]}

	err := s.Txn(c, func(ctx context.Context, tx *sqlair.TX) error {
		// Reverse unordered reads so index order cannot satisfy the contract
		// accidentally. Both readers must order the slice before hashing.
		reverse, err := sqlair.Prepare(`PRAGMA reverse_unordered_selects = ON`)
		c.Assert(err, tc.ErrorIsNil)
		reset, err := sqlair.Prepare(`PRAGMA reverse_unordered_selects = OFF`)
		c.Assert(err, tc.ErrorIsNil)
		if err := tx.Query(ctx, reverse).Run(); err != nil {
			return err
		}
		defer func() {
			c.Check(tx.Query(ctx, reset).Run(), tc.ErrorIsNil)
		}()

		unitSettings, err := s.state.getRelationUnitSettings(ctx, tx, relationUnitUUID.String())
		if err != nil {
			return err
		}
		c.Check(unitSettings, tc.DeepEquals, expected)
		applicationSettings, err := s.state.getApplicationSettings(ctx, tx, endpointUUID)
		if err != nil {
			return err
		}
		c.Check(applicationSettings, tc.DeepEquals, expected)
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *commitHookSuite) settingsRevisionSnapshot(
	c *tc.C, relationUnitUUID corerelation.UnitUUID, endpointUUID string,
) settingsRevisionSnapshot {
	var snapshot settingsRevisionSnapshot
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT rush.sha256, rush.revision, rash.sha256, rash.revision
FROM relation_unit_settings_hash AS rush
CROSS JOIN relation_application_settings_hash AS rash
WHERE rush.relation_unit_uuid = ? AND rash.relation_endpoint_uuid = ?
`, relationUnitUUID, endpointUUID).Scan(
			&snapshot.unitHash, &snapshot.unitRevision,
			&snapshot.applicationHash, &snapshot.applicationRevision,
		)
	})
	c.Assert(err, tc.ErrorIsNil)
	return snapshot
}

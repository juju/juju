// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"maps"

	"github.com/juju/tc"

	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/unitstate"
	"github.com/juju/juju/domain/unitstate/internal"
	"github.com/juju/juju/internal/uuid"
)

func (s *stateSuite) TestSetUnitStateMapsIncremental(c *tc.C) {
	for id := range 5 {
		s.addRelation(c, id, life.Alive)
	}
	initial := unitstate.UnitState{
		Name:       s.unitName,
		CharmState: new(map[string]string{"": "", "changed": "old", "removed": "old"}),
		RelationState: new(map[int]string{
			0: "", 1: "old", 2: "removed", 4: "missing",
		}),
	}
	err := s.state.SetUnitState(c.Context(), initial)
	c.Assert(err, tc.ErrorIsNil)

	// Another unit's entries must not be reconciled by this replacement.
	otherUnitUUID := tc.Must(c, uuid.NewUUID).String()
	s.query(c, `
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
SELECT ?, 'app/1', life_id, application_uuid, net_node_uuid, charm_uuid
FROM unit WHERE uuid = ?`, otherUnitUUID, s.unitUUID)
	other := unitstate.UnitState{
		Name:          "app/1",
		CharmState:    new(map[string]string{"other": "value"}),
		RelationState: new(map[int]string{0: "other"}),
	}
	err = s.state.SetUnitState(c.Context(), other)
	c.Assert(err, tc.ErrorIsNil)

	// Leave a stale checkpoint, including its key in the incoming snapshot.
	s.query(c, `DELETE FROM relation WHERE relation_id = 4`)
	s.recordUnitStateMapChanges(c)
	updated := unitstate.UnitState{
		Name:       s.unitName,
		CharmState: new(map[string]string{"": "", "changed": "new", "added": ""}),
		RelationState: new(map[int]string{
			0: "", 1: "new", 3: "added", 4: "missing",
		}),
	}
	err = s.state.SetUnitState(c.Context(), updated)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, []string{
		"charm:delete:removed",
		"charm:insert:added",
		"charm:update:changed",
		"relation:delete:2",
		"relation:delete:4",
		"relation:insert:3",
		"relation:update:1",
	})
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, *updated.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, map[int]string{0: "", 1: "new", 3: "added"})
	c.Check(*updated.RelationState, tc.DeepEquals, map[int]string{
		0: "", 1: "new", 3: "added", 4: "missing",
	})
	actual, err = s.state.GetUnitState(c.Context(), other.Name)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, *other.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, *other.RelationState)
}

func (s *stateSuite) TestSetUnitStateMapsUnchanged(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)
	defer s.readOnlyUnitStateDB(c)()

	err := s.state.SetUnitState(c.Context(), initial)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, *initial.RelationState)
}

func (s *stateSuite) TestSetUnitStateMapsEmptyReadOnly(c *tc.C) {
	defer s.readOnlyUnitStateDB(c)()

	for _, state := range []unitstate.UnitState{
		{
			Name:          s.unitName,
			CharmState:    new(map[string]string{}),
			RelationState: new(map[int]string{}),
		},
		{
			Name:          s.unitName,
			CharmState:    new(map[string]string(nil)),
			RelationState: new(map[int]string(nil)),
		},
		{
			Name:          s.unitName,
			RelationState: new(map[int]string{0: "missing relation"}),
		},
		{Name: s.unitName},
	} {
		err := s.state.SetUnitState(c.Context(), state)
		c.Assert(err, tc.ErrorIsNil)
	}
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{})
}

func (s *stateSuite) TestSetUnitStateMapsMissingRelations(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	// Bypass removal cleanup to leave persisted checkpoints for missing
	// relations, including one whose value matches the incoming snapshot.
	s.query(c, `DELETE FROM relation WHERE relation_id IN (0, 1)`)
	s.recordUnitStateMapChanges(c)

	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:          s.unitName,
		RelationState: new(map[int]string{0: "", 1: "changed"}),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, []string{
		"relation:delete:0",
		"relation:delete:1",
	})
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.RelationState, tc.HasLen, 0)
	c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
}

func (s *stateSuite) TestSetUnitStateMapsOmitted(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)

	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:        s.unitName,
		UniterState: new("checkpoint"),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.UniterState, tc.Equals, "checkpoint")
	c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, *initial.RelationState)
}

func (s *stateSuite) TestSetUnitStateMapsEmpty(c *tc.C) {
	s.testSetUnitStateMapsClear(c, map[string]string{}, map[int]string{})
}

func (s *stateSuite) TestSetUnitStateMapsNil(c *tc.C) {
	s.testSetUnitStateMapsClear(c, nil, nil)
}

func (s *stateSuite) TestSetUnitStateMapsIndependent(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	initial.UniterState = new("uniter")
	initial.StorageState = new("storage")
	initial.SecretState = new("secret")
	for _, replacement := range []unitstate.UnitState{
		{CharmState: new(map[string]string(nil))},
		{CharmState: new(map[string]string{})},
		{RelationState: new(map[int]string(nil))},
		{RelationState: new(map[int]string{})},
	} {
		err := s.state.SetUnitState(c.Context(), initial)
		c.Assert(err, tc.ErrorIsNil)
		replacement.Name = s.unitName
		err = s.state.SetUnitState(c.Context(), replacement)
		c.Assert(err, tc.ErrorIsNil)
		expected := unitstate.RetrievedUnitState{
			UniterState:   *initial.UniterState,
			StorageState:  *initial.StorageState,
			SecretState:   *initial.SecretState,
			CharmState:    *initial.CharmState,
			RelationState: *initial.RelationState,
		}
		if replacement.CharmState != nil {
			expected.CharmState = nil
		} else {
			expected.RelationState = nil
		}
		actual, err := s.state.GetUnitState(c.Context(), s.unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(actual, tc.DeepEquals, expected)
	}
}

func (s *stateSuite) testSetUnitStateMapsClear(c *tc.C, charm map[string]string, relations map[int]string) {
	s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)

	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:          s.unitName,
		CharmState:    &charm,
		RelationState: &relations,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, []string{
		"charm:delete:",
		"charm:delete:key",
		"relation:delete:0",
		"relation:delete:1",
	})
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.HasLen, 0)
	c.Check(actual.RelationState, tc.HasLen, 0)
}

func (s *stateSuite) TestSetUnitStateMapsFailedUpsertRollsBack(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)
	s.query(c, `
CREATE TRIGGER reject_relation_state_insert BEFORE INSERT ON unit_state_relation
BEGIN SELECT RAISE(ABORT, 'relation state rejected'); END`)

	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:          s.unitName,
		UniterState:   new("checkpoint"),
		CharmState:    new(map[string]string{"key": "changed"}),
		RelationState: new(map[int]string{1: "changed"}),
	})
	c.Assert(err, tc.ErrorMatches, `(?s).*relation state rejected.*`)
	c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.UniterState, tc.Equals, "")
	c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, *initial.RelationState)
}

func (s *commitHookSuite) TestCommitHookCharmStateIncremental(c *tc.C) {
	s.addUnitStateCharm(c, "unchanged", "value")
	s.addUnitStateCharm(c, "changed", "old")
	s.addUnitStateCharm(c, "removed", "old")
	s.recordUnitStateMapChanges(c)
	charmState := map[string]string{
		"unchanged": "value",
		"changed":   "new",
		"added":     "",
	}
	arg := internal.CommitHookChangesArg{
		UnitUUID:   s.unitUUID,
		UnitLife:   life.Alive,
		CharmState: &charmState,
	}
	err := s.state.CommitHookChanges(c.Context(), arg)
	c.Assert(err, tc.ErrorIsNil)
	expectedChanges := []string{
		"charm:delete:removed",
		"charm:insert:added",
		"charm:update:changed",
	}
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, expectedChanges)
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, charmState)

	// Replaying the hook commit must not rewrite the persisted charm state.
	err = s.state.CommitHookChanges(c.Context(), arg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, expectedChanges)
}

func (s *commitHookSuite) TestCommitHookCharmStateOptional(c *tc.C) {
	initial := map[string]string{"": "", "key": "value"}
	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:         s.unitName,
		UniterState:  new("uniter"),
		StorageState: new("storage"),
		SecretState:  new("secret"),
	})
	c.Assert(err, tc.ErrorIsNil)
	s.recordUnitStateMapChanges(c)
	for _, test := range []struct {
		charmState *map[string]string
		expected   map[string]string
		cleared    bool
	}{
		{expected: initial},
		{charmState: new(map[string]string(nil)), cleared: true},
		{charmState: new(map[string]string{}), cleared: true},
		{charmState: &initial, expected: initial},
	} {
		s.query(c, `DELETE FROM unit_state_charm WHERE unit_uuid = ?`, s.unitUUID)
		for key, value := range initial {
			s.addUnitStateCharm(c, key, value)
		}
		s.query(c, `DELETE FROM unit_state_map_change`)
		var snapshot map[string]string
		if test.charmState != nil {
			snapshot = maps.Clone(*test.charmState)
		}
		err := s.state.CommitHookChanges(c.Context(), internal.CommitHookChangesArg{
			UnitUUID:   s.unitUUID,
			UnitLife:   life.Alive,
			CharmState: test.charmState,
		})
		c.Assert(err, tc.ErrorIsNil)
		var changes []string
		if test.cleared {
			changes = []string{"charm:delete:", "charm:delete:key"}
		}
		c.Check(s.unitStateMapChanges(c), tc.DeepEquals, changes)
		if test.charmState != nil {
			c.Check(*test.charmState, tc.DeepEquals, snapshot)
		}
		actual, err := s.state.GetUnitState(c.Context(), s.unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
			UniterState:  "uniter",
			StorageState: "storage",
			SecretState:  "secret",
			CharmState:   test.expected,
		})
	}
}

func (s *stateSuite) TestSetUnitStateScalarsInsert(c *tc.C) {
	s.testSetUnitStateScalars(c, nil)
}

func (s *stateSuite) TestSetUnitStateScalarsUpdate(c *tc.C) {
	s.testSetUnitStateScalars(c, &[3]sql.NullString{
		{String: "old uniter", Valid: true},
		{String: "old storage", Valid: true},
		{String: "old secret", Valid: true},
	})
}

func (s *stateSuite) TestSetUnitStateScalarsNull(c *tc.C) {
	// Restored rows and first checkpoints can contain NULL fields. Clearing
	// them must persist an empty string, while omitted fields remain NULL.
	s.testSetUnitStateScalars(c, &[3]sql.NullString{})
}

func (s *stateSuite) TestSetUnitStateScalarsUnchangedReadOnly(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	values := [3]string{"", "storage", "secret"}
	initial.UniterState = &values[0]
	initial.StorageState = &values[1]
	initial.SecretState = &values[2]
	err := s.state.SetUnitState(c.Context(), initial)
	c.Assert(err, tc.ErrorIsNil)
	defer s.readOnlyUnitStateDB(c)()

	for fields := range 8 {
		state := scalarStateForFields(fields, values)
		state.Name = s.unitName
		state.CharmState = initial.CharmState
		state.RelationState = initial.RelationState
		err := s.state.SetUnitState(c.Context(), state)
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("fields: %d", fields))
	}
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
		UniterState:   values[0],
		StorageState:  values[1],
		SecretState:   values[2],
		CharmState:    *initial.CharmState,
		RelationState: *initial.RelationState,
	})
}

func (s *stateSuite) TestSetUnitStateScalarsUnitNotFound(c *tc.C) {
	defer s.readOnlyUnitStateDB(c)()
	for fields := range 8 {
		state := scalarStateForFields(fields, [3]string{})
		state.Name = "app/99"
		err := s.state.SetUnitState(c.Context(), state)
		c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound,
			tc.Commentf("fields: %d", fields))
	}
	err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
		Name:          "app/99",
		CharmState:    new(map[string]string{"key": "value"}),
		RelationState: new(map[int]string{0: "value"}),
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *stateSuite) TestSetUnitStateScalarsUnitIsolation(c *tc.C) {
	otherUnitUUID := tc.Must(c, uuid.NewUUID).String()
	s.query(c, `
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
SELECT ?, 'app/1', life_id, application_uuid, net_node_uuid, charm_uuid
FROM unit WHERE uuid = ?`, otherUnitUUID, s.unitUUID)
	s.query(c, `
INSERT INTO unit_state (unit_uuid, uniter_state, storage_state, secret_state)
VALUES (?, 'other uniter', 'other storage', 'other secret')`, otherUnitUUID)

	state := scalarStateForFields(7, [3]string{"uniter", "storage", "secret"})
	state.Name = s.unitName
	err := s.state.SetUnitState(c.Context(), state)
	c.Assert(err, tc.ErrorIsNil)
	actual, err := s.state.GetUnitState(c.Context(), "app/1")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
		UniterState:  "other uniter",
		StorageState: "other storage",
		SecretState:  "other secret",
	})
	actual, err = s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
		UniterState:  "uniter",
		StorageState: "storage",
		SecretState:  "secret",
	})
}

func (s *stateSuite) TestSetUnitStateScalarsMapFailureRollsBack(c *tc.C) {
	initial := [3]sql.NullString{
		{String: "old uniter", Valid: true},
		{},
		{String: "old secret", Valid: true},
	}
	s.query(c, `
INSERT INTO unit_state (unit_uuid, uniter_state, storage_state, secret_state)
VALUES (?, ?, ?, ?)`, s.unitUUID, initial[0], initial[1], initial[2])
	s.addUnitStateCharm(c, "kept", "value")
	s.recordUnitStateScalarChanges(c)
	s.query(c, `
CREATE TRIGGER reject_charm_state_insert BEFORE INSERT ON unit_state_charm
BEGIN SELECT RAISE(ABORT, 'charm state rejected'); END`)

	state := scalarStateForFields(7, [3]string{"uniter", "", "secret"})
	state.Name = s.unitName
	state.CharmState = new(map[string]string{"replacement": "value"})
	err := s.state.SetUnitState(c.Context(), state)
	c.Assert(err, tc.ErrorMatches, `(?s).*charm state rejected.*`)
	s.checkUnitStateScalars(c, initial, true)
	s.checkUnitStateScalarChanges(c, "")
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, map[string]string{"kept": "value"})

	// Reusing the same request after failure must persist its original values.
	s.query(c, `DROP TRIGGER reject_charm_state_insert`)
	err = s.state.SetUnitState(c.Context(), state)
	c.Assert(err, tc.ErrorIsNil)
	s.checkUnitStateScalarChanges(c, "update")
	actual, err = s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
		UniterState: "uniter",
		SecretState: "secret",
		CharmState:  *state.CharmState,
	})
	s.checkUnitStateScalars(c, [3]sql.NullString{
		{String: "uniter", Valid: true},
		{String: "", Valid: true},
		{String: "secret", Valid: true},
	}, true)
}

func (s *stateSuite) TestSetUnitStateScalarsWriteFailure(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)
	s.recordUnitStateScalarChanges(c)
	for _, existing := range []bool{false, true} {
		var scalars [3]sql.NullString
		query := `
CREATE TRIGGER reject_scalar_state BEFORE INSERT ON unit_state
BEGIN SELECT RAISE(ABORT, 'scalar state rejected'); END`
		if existing {
			scalars[0] = sql.NullString{String: "old uniter", Valid: true}
			s.query(c, `INSERT INTO unit_state (unit_uuid, uniter_state) VALUES (?, ?)`, s.unitUUID, scalars[0])
			s.query(c, `DELETE FROM unit_state_scalar_change`)
			query = `
CREATE TRIGGER reject_scalar_state BEFORE UPDATE ON unit_state
BEGIN SELECT RAISE(ABORT, 'scalar state rejected'); END`
		}
		s.query(c, query)
		err := s.state.SetUnitState(c.Context(), unitstate.UnitState{
			Name:          s.unitName,
			UniterState:   new("uniter"),
			CharmState:    new(map[string]string{}),
			RelationState: new(map[int]string{}),
		})
		c.Assert(err, tc.ErrorMatches, `(?s).*scalar state rejected.*`)
		s.checkUnitStateScalars(c, scalars, existing)
		s.checkUnitStateScalarChanges(c, "")
		c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
		actual, err := s.state.GetUnitState(c.Context(), s.unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
		c.Check(actual.RelationState, tc.DeepEquals, *initial.RelationState)
		s.query(c, `DROP TRIGGER reject_scalar_state`)
	}
}

func (s *stateSuite) TestSetUnitStateMixedChanges(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	initial.UniterState = new("uniter")
	initial.StorageState = new("storage")
	initial.SecretState = new("secret")
	err := s.state.SetUnitState(c.Context(), initial)
	c.Assert(err, tc.ErrorIsNil)
	s.recordUnitStateScalarChanges(c)
	s.recordUnitStateMapChanges(c)

	// One changed scalar alongside unchanged scalars and maps still needs
	// exactly one scalar mutation, without rewriting either map.
	replacement := initial
	replacement.StorageState = new("changed storage")
	err = s.state.SetUnitState(c.Context(), replacement)
	c.Assert(err, tc.ErrorIsNil)
	s.checkUnitStateScalarChanges(c, "update")
	c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
	s.query(c, `DELETE FROM unit_state_scalar_change`)

	// Unchanged scalars must not prevent changed maps from being saved.
	replacement.CharmState = new(map[string]string{"": "", "key": "changed"})
	replacement.RelationState = new(map[int]string{0: "changed", 1: "value"})
	err = s.state.SetUnitState(c.Context(), replacement)
	c.Assert(err, tc.ErrorIsNil)
	s.checkUnitStateScalarChanges(c, "")
	c.Check(s.unitStateMapChanges(c), tc.DeepEquals, []string{
		"charm:update:key",
		"relation:update:0",
	})
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
		UniterState:   *replacement.UniterState,
		StorageState:  *replacement.StorageState,
		SecretState:   *replacement.SecretState,
		CharmState:    *replacement.CharmState,
		RelationState: *replacement.RelationState,
	})
}

func (s *stateSuite) TestSetUnitStateCancelled(c *tc.C) {
	initial := s.setInitialUnitStateMaps(c)
	s.recordUnitStateMapChanges(c)
	s.recordUnitStateScalarChanges(c)
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	err := s.state.SetUnitState(ctx, unitstate.UnitState{
		Name:          s.unitName,
		UniterState:   new("uniter"),
		CharmState:    new(map[string]string{}),
		RelationState: new(map[int]string{}),
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)
	s.checkUnitStateScalarChanges(c, "")
	c.Check(s.unitStateMapChanges(c), tc.HasLen, 0)
	actual, err := s.state.GetUnitState(c.Context(), s.unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual.CharmState, tc.DeepEquals, *initial.CharmState)
	c.Check(actual.RelationState, tc.DeepEquals, *initial.RelationState)
}

func (s *stateSuite) testSetUnitStateScalars(c *tc.C, initial *[3]sql.NullString) {
	s.recordUnitStateScalarChanges(c)
	// Exercise every presence combination with both replacement and clearing
	// values. Inserts and multi-field updates must each mutate just one row.
	for _, values := range [][3]string{{"uniter", "storage", "secret"}, {}} {
		for fields := range 8 {
			c.Logf("fields: %d, values: %q", fields, values)
			s.query(c, `DELETE FROM unit_state WHERE unit_uuid = ?`, s.unitUUID)
			var expected [3]sql.NullString
			if initial != nil {
				expected = *initial
				s.query(c, `
INSERT INTO unit_state (unit_uuid, uniter_state, storage_state, secret_state)
VALUES (?, ?, ?, ?)`, s.unitUUID, initial[0], initial[1], initial[2])
			}
			s.query(c, `DELETE FROM unit_state_scalar_change`)
			state := scalarStateForFields(fields, values)
			state.Name = s.unitName
			for i, value := range values {
				if fields&(1<<i) != 0 {
					expected[i] = sql.NullString{String: value, Valid: true}
				}
			}
			err := s.state.SetUnitState(c.Context(), state)
			c.Assert(err, tc.ErrorIsNil)
			s.checkUnitStateScalars(c, expected, initial != nil || fields != 0)
			change := ""
			if fields != 0 {
				change = "update"
				if initial == nil {
					change = "insert"
				}
			}
			s.checkUnitStateScalarChanges(c, change)
			actual, err := s.state.GetUnitState(c.Context(), s.unitName)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(actual, tc.DeepEquals, unitstate.RetrievedUnitState{
				UniterState:  expected[0].String,
				StorageState: expected[1].String,
				SecretState:  expected[2].String,
			})
		}
	}
}

func scalarStateForFields(fields int, values [3]string) unitstate.UnitState {
	var state unitstate.UnitState
	if fields&1 != 0 {
		state.UniterState = &values[0]
	}
	if fields&2 != 0 {
		state.StorageState = &values[1]
	}
	if fields&4 != 0 {
		state.SecretState = &values[2]
	}
	return state
}

func (s *stateSuite) checkUnitStateScalars(c *tc.C, expected [3]sql.NullString, exists bool) {
	var actual [3]sql.NullString
	err := s.DB().QueryRowContext(c.Context(), `
SELECT uniter_state, storage_state, secret_state
FROM unit_state WHERE unit_uuid = ?`, s.unitUUID).Scan(&actual[0], &actual[1], &actual[2])
	if !exists {
		c.Assert(err, tc.ErrorIs, sql.ErrNoRows)
		return
	}
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actual, tc.DeepEquals, expected)
}

func (s *stateSuite) recordUnitStateScalarChanges(c *tc.C) {
	for _, query := range []string{
		`CREATE TABLE unit_state_scalar_change (change TEXT NOT NULL)`,
		`CREATE TRIGGER record_scalar_state_insert AFTER INSERT ON unit_state
BEGIN INSERT INTO unit_state_scalar_change VALUES ('insert'); END`,
		`CREATE TRIGGER record_scalar_state_update AFTER UPDATE ON unit_state
BEGIN INSERT INTO unit_state_scalar_change VALUES ('update'); END`,
	} {
		s.query(c, query)
	}
}

func (s *stateSuite) checkUnitStateScalarChanges(c *tc.C, expected string) {
	var changes sql.NullString
	err := s.DB().QueryRowContext(c.Context(), `
SELECT GROUP_CONCAT(change, ',') FROM unit_state_scalar_change`).Scan(&changes)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.String, tc.Equals, expected)
}

func (s *stateSuite) setInitialUnitStateMaps(c *tc.C) unitstate.UnitState {
	s.addRelation(c, 0, life.Alive)
	s.addRelation(c, 1, life.Alive)
	initial := unitstate.UnitState{
		Name:          s.unitName,
		CharmState:    new(map[string]string{"": "", "key": "value"}),
		RelationState: new(map[int]string{0: "", 1: "value"}),
	}
	err := s.state.SetUnitState(c.Context(), initial)
	c.Assert(err, tc.ErrorIsNil)
	return initial
}

// readOnlyUnitStateDB rejects even mutation statements that affect no rows.
// Defer the returned function to restore writes before test teardown.
func (s *baseSuite) readOnlyUnitStateDB(c *tc.C) func() {
	db := s.DB()
	// query_only is connection-local; keep all queries on the same connection.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	_, err := db.ExecContext(c.Context(), `PRAGMA query_only = ON`)
	c.Assert(err, tc.ErrorIsNil)
	return func() {
		_, err := db.ExecContext(c.Context(), `PRAGMA query_only = OFF`)
		c.Check(err, tc.ErrorIsNil)
	}
}

// recordUnitStateMapChanges observes mutations, including rewrites whose final
// values are unchanged. Reading final state alone cannot detect those writes.
func (s *baseSuite) recordUnitStateMapChanges(c *tc.C) {
	for _, query := range []string{
		`CREATE TABLE unit_state_map_change (change TEXT NOT NULL)`,
		`CREATE TRIGGER record_charm_state_insert AFTER INSERT ON unit_state_charm
BEGIN INSERT INTO unit_state_map_change VALUES ('charm:insert:' || NEW."key"); END`,
		`CREATE TRIGGER record_charm_state_update AFTER UPDATE ON unit_state_charm
BEGIN INSERT INTO unit_state_map_change VALUES ('charm:update:' || NEW."key"); END`,
		`CREATE TRIGGER record_charm_state_delete AFTER DELETE ON unit_state_charm
BEGIN INSERT INTO unit_state_map_change VALUES ('charm:delete:' || OLD."key"); END`,
		`CREATE TRIGGER record_relation_state_insert AFTER INSERT ON unit_state_relation
BEGIN INSERT INTO unit_state_map_change VALUES ('relation:insert:' || NEW."key"); END`,
		`CREATE TRIGGER record_relation_state_update AFTER UPDATE ON unit_state_relation
BEGIN INSERT INTO unit_state_map_change VALUES ('relation:update:' || NEW."key"); END`,
		`CREATE TRIGGER record_relation_state_delete AFTER DELETE ON unit_state_relation
BEGIN INSERT INTO unit_state_map_change VALUES ('relation:delete:' || OLD."key"); END`,
	} {
		s.query(c, query)
	}
}

func (s *baseSuite) unitStateMapChanges(c *tc.C) []string {
	rows, err := s.DB().QueryContext(c.Context(), `SELECT change FROM unit_state_map_change ORDER BY change`)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	var changes []string
	for rows.Next() {
		var change string
		err := rows.Scan(&change)
		c.Assert(err, tc.ErrorIsNil)
		changes = append(changes, change)
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	return changes
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"github.com/juju/tc"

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

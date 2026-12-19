// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/clock/testclock"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/core/unit"
	domaincharm "github.com/juju/juju/domain/application/charm"
	applicationservice "github.com/juju/juju/domain/application/service"
	crossmodelrelationstate "github.com/juju/juju/domain/crossmodelrelation/state/model"
	"github.com/juju/juju/domain/life"
	domainrelation "github.com/juju/juju/domain/relation"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	relationstate "github.com/juju/juju/domain/relation/state"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/domain/removal/internal"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type relationSuite struct {
	baseSuite
}

func TestRelationSuite(t *testing.T) {
	tc.Run(t, &relationSuite{})
}

func (s *relationSuite) TestRelationExists(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.RelationExists(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)
}

func (s *relationSuite) TestRelationExistsDoesNotExist(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.RelationExists(c.Context(), "not-today-henry")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *relationSuite) TestRelationExistsCrossModelRelation(c *tc.C) {
	relUUID, _ := s.createRelationWithRemoteOfferer(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.RelationExists(c.Context(), relUUID.String())
	c.Check(exists, tc.Equals, false)
	c.Check(err, tc.ErrorIs, removalerrors.RelationIsCrossModel)
}

func (s *relationSuite) TestGetRelationKindOrdinaryRelation(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	kind, err := st.GetRelationKind(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(kind, tc.Equals, internal.RelationKindOrdinary)
}

func (s *relationSuite) TestGetRelationKindRelationWithRemoteOfferer(c *tc.C) {
	relUUID, _ := s.createRelationWithRemoteOfferer(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	kind, err := st.GetRelationKind(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(kind, tc.Equals, internal.RelationKindWithRemoteOfferer)
}

func (s *relationSuite) TestGetRelationKindRelationWithRemoteConsumer(c *tc.C) {
	relUUID, _, _ := s.createRelationWithRemoteConsumer(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	kind, err := st.GetRelationKind(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(kind, tc.Equals, internal.RelationKindWithRemoteConsumer)
}

func (s *relationSuite) TestGetRelationKindNotExists(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetRelationKind(c.Context(), "not-today-henry")
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestEnsureRelationNotAliveNormalSuccess(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.EnsureRelationNotAlive(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Relation had life "alive" and should now be "dying".
	row := s.DB().QueryRow("SELECT life_id FROM relation where uuid = ?", relUUID)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *relationSuite) TestEnsureRelationNotAliveDyingSuccess(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.EnsureRelationNotAlive(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Relation was already "dying" and should be unchanged.
	row := s.DB().QueryRow("SELECT life_id FROM relation where uuid = ?", relUUID)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *relationSuite) TestEnsureRelationNotAliveNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// We don't care if it's already gone.
	err := st.EnsureRelationNotAlive(c.Context(), "some-relation-uuid")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *relationSuite) TestRelationRemovalNormalSuccess(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.RelationScheduleRemoval(
		c.Context(), "removal-uuid", relUUID.String(), false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal where uuid = ?",
		"removal-uuid",
	)
	var (
		removalTypeID int
		rUUID         string
		force         bool
		scheduledFor  time.Time
	)
	err = row.Scan(&removalTypeID, &rUUID, &force, &scheduledFor)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(removalTypeID, tc.Equals, 0)
	c.Check(rUUID, tc.Equals, relUUID.String())
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *relationSuite) TestRelationRemovalNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.RelationScheduleRemoval(
		c.Context(), "removal-uuid", "some-relation-uuid", true, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	// It doesn't matter that the relation does not exist.
	// We rely on the worker to handle that fact.
	row := s.DB().QueryRow(`
SELECT t.name, r.entity_uuid, r.force, r.scheduled_for 
FROM   removal r JOIN removal_type t ON r.removal_type_id = t.id
where  r.uuid = ?`, "removal-uuid",
	)

	var (
		removalType  string
		rUUID        string
		force        bool
		scheduledFor time.Time
	)
	err = row.Scan(&removalType, &rUUID, &force, &scheduledFor)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(removalType, tc.Equals, "relation")
	c.Check(rUUID, tc.Equals, "some-relation-uuid")
	c.Check(force, tc.Equals, true)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *relationSuite) TestGetRelationLifeSuccess(c *tc.C) {
	relUUID := s.createRelation(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetRelationLife(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *relationSuite) TestGetRelationLifeDying(c *tc.C) {
	relUUID := s.createRelation(c)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	st.EnsureRelationNotAlive(c.Context(), relUUID.String())

	l, err := st.GetRelationLife(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *relationSuite) TestGetRelationLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetRelationLife(c.Context(), "some-relation-uuid")
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestUnitNamesInScopeNoRows(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	inScope, err := st.UnitNamesInScope(c.Context(), "some-relation-uuid")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.HasLen, 0)
}

func (s *relationSuite) TestUnitNamesInScopeSuccess(c *tc.C) {
	rel, unit, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	inScope, err := st.UnitNamesInScope(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.SameContents, []string{unit})
}

func (s *relationSuite) TestUnitNamesInScopeDropsSyntheticUnits(c *tc.C) {
	rel, _, _ := s.addAppUnitRelationScope(c, domaincharm.CMRSource)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	inScope, err := st.UnitNamesInScope(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.SameContents, []string{})
}

func (s *relationSuite) TestDeleteRelationUnitsSuccess(c *tc.C) {
	rel, _, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	inScope, err := st.UnitNamesInScope(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(inScope, tc.HasLen, 0)
}

func (s *relationSuite) TestDeleteRelationUnitsInScopeFails(c *tc.C) {
	rel, unitUUID, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)
	s.addUnitRelationState(c, unitUUID, 42, "checkpoint")

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorIs, removalerrors.UnitsStillInScope)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	var checkpoint string
	err = s.DB().QueryRow(`SELECT value FROM unit_state_relation WHERE unit_uuid = ? AND "key" = 42`,
		unitUUID).Scan(&checkpoint)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(checkpoint, tc.Equals, "checkpoint")
}

func (s *relationSuite) TestDeleteRelationUnitsInScopeSuccess(c *tc.C) {
	rel, _, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetRelationLife(c.Context(), rel)
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestDeleteRelationRemovesUnitDeparture(c *tc.C) {
	rel, _, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	var departureCount int
	err = s.DB().QueryRow(`
SELECT COUNT(*)
FROM   relation_unit_departure
WHERE  relation_uuid = ?`, rel).Scan(&departureCount)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(departureCount, tc.Equals, 1)

	err = st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	err = s.DB().QueryRow(`
SELECT COUNT(*)
FROM   relation_unit_departure
WHERE  relation_uuid = ?`, rel).Scan(&departureCount)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(departureCount, tc.Equals, 0)
}

func (s *relationSuite) TestDeleteRelationRemovesUnitState(c *tc.C) {
	rel, unitUUID, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)
	otherUnitUUID := s.addUnit(c, "some-charm-uuid")

	_, err := s.DB().Exec(`
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES ('other-relation-uuid', 0, 43, 0)`)
	c.Assert(err, tc.ErrorIsNil)

	for _, u := range []string{unitUUID, otherUnitUUID} {
		s.addUnitRelationState(c, u, 42, "removed checkpoint")
		s.addUnitRelationState(c, u, 43, "retained checkpoint for "+u)
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	// Forced removal clears scope before finally deleting the relation.
	// Checkpoints must be removed even for units no longer in scope.
	err = st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	rows, err := s.DB().Query(`SELECT unit_uuid, "key", value FROM unit_state_relation`)
	c.Assert(err, tc.ErrorIsNil)
	defer rows.Close()
	checkpoints := make(map[string]string)
	for rows.Next() {
		var u, value string
		var key int
		c.Assert(rows.Scan(&u, &key, &value), tc.ErrorIsNil)
		c.Check(key, tc.Equals, 43)
		checkpoints[u] = value
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	c.Check(checkpoints, tc.DeepEquals, map[string]string{
		unitUUID:      "retained checkpoint for " + unitUUID,
		otherUnitUUID: "retained checkpoint for " + otherUnitUUID,
	})

	_, err = st.GetRelationLife(c.Context(), rel)
	c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound)
	_, err = st.GetRelationLife(c.Context(), "other-relation-uuid")
	c.Check(err, tc.ErrorIsNil)
}

func (s *relationSuite) TestDeleteRelationRollsBackUnitState(c *tc.C) {
	rel, unitUUID, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)
	s.addUnitRelationState(c, unitUUID, 42, "checkpoint")
	initialSequence, err := s.relationSettingsSequence(c, rel)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	// Fail the final deletion to check that checkpoint cleanup rolls back.
	_, err = s.DB().Exec(`
CREATE TRIGGER fail_relation_deletion BEFORE DELETE ON relation
BEGIN
    SELECT RAISE(ABORT, 'relation deletion failed');
END`)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorMatches, ".*relation deletion failed.*")

	var checkpoint string
	err = s.DB().QueryRow(`SELECT value FROM unit_state_relation WHERE unit_uuid = ? AND "key" = 42`,
		unitUUID).Scan(&checkpoint)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(checkpoint, tc.Equals, "checkpoint")
	_, err = st.GetRelationLife(c.Context(), rel)
	c.Check(err, tc.ErrorIsNil)
	currentSequence, err := s.relationSettingsSequence(c, rel)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(currentSequence, tc.Equals, initialSequence)
}

func (s *relationSuite) TestDeleteRelationUnitsInScopeSuccessHasSecretPermission(c *tc.C) {
	rel, _, _ := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)

	_, err := s.DB().Exec(`INSERT INTO secret (id) VALUES (?)`, "secret-id")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec(`
INSERT INTO secret_metadata (secret_id, version, rotate_policy_id, create_time, update_time)
VALUES (?, ?, ?, ?, ?)`, "secret-id", 1, 0, s.now, s.now)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec(`
INSERT INTO secret_permission (secret_id, role_id, subject_uuid, subject_type_id, scope_uuid, scope_type_id)
VALUES (?, ?, ?, ?, ?, ?)`, "secret-id", 0, "subject-uuid", 0, rel, 3)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteRelationUnits(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteRelation(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetRelationLife(c.Context(), rel)
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestLeaveScopeSuccess(c *tc.C) {
	// Arrange
	rel, unit, relUnit := s.addAppUnitRelationScope(c, domaincharm.CharmHubSource)

	ctx := c.Context()

	// Add some archived relation settings to simulate this unit
	// leaving and re-entering the relation scope.
	// We expect these to be overwritten.
	s.DB().ExecContext(ctx, `
INSERT INTO relation_unit_setting_archive (relation_uuid, unit_name, "key", value)
VALUES (?, ?, 'old-key', 'old-value')`, rel, unit)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Act
	err := st.LeaveScope(ctx, relUnit)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	inScope, err := st.UnitNamesInScope(c.Context(), rel)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.HasLen, 0)

	// We should have two records in the archive; one each for different units.
	rows, err := s.DB().QueryContext(
		ctx, "SELECT unit_name, key, value FROM relation_unit_setting_archive where relation_uuid = ?", rel)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	var (
		unitName, key, val string
		ours, others       int
	)
	for rows.Next() {
		err := rows.Scan(&unitName, &key, &val)
		c.Assert(err, tc.ErrorIsNil)

		if unitName == unit {
			ours++
			c.Check(key, tc.Equals, "key")
			c.Check(val, tc.Equals, "value")
			continue
		}
		others++
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)

	c.Check(ours, tc.Equals, 1)
	c.Check(others, tc.Equals, 1)
}

func (s *relationSuite) TestLeaveScopeDeletesSyntheticUnits(c *tc.C) {
	// Arrange
	s.createRelationWithRemoteOfferer(c)

	var (
		relUnitUUID string
		netNodeUUID string
	)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `
SELECT ru.uuid
FROM relation_unit AS ru
JOIN unit AS u ON ru.unit_uuid = u.uuid
WHERE u.name = ?`, "foo/0").Scan(&relUnitUUID)
		if err != nil {
			return err
		}

		err = tx.QueryRowContext(ctx, `SELECT net_node_uuid FROM unit WHERE name = ?`, "foo/0").Scan(&netNodeUUID)
		if err != nil {
			return err
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Act
	err = st.LeaveScope(c.Context(), relUnitUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	var (
		unitCount    int
		netNodeCount int
	)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM unit WHERE name = ?`, "foo/0").Scan(&unitCount)
		if err != nil {
			return err
		}

		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM net_node WHERE uuid = ?`, netNodeUUID).Scan(&netNodeCount)
		if err != nil {
			return err
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitCount, tc.Equals, 0)
	c.Check(netNodeCount, tc.Equals, 0)
}

func (s *relationSuite) TestLeaveScopeSyntheticUnitsInMultipleRelations(c *tc.C) {
	synthAppUUID, rel1UUID, rel2UUID := s.createSharedRemoteOffererRelations(c)
	offerUUID := s.createOffer(c, "tracking-offer")
	otherAppUUID, _ := s.createRemoteApplicationConsumer(c, "tracking-consumer", offerUUID)

	// Remote offerers normally have no local consumer tracking. Attach a
	// schema-valid connection to exercise the shared synthetic-unit cleanup
	// defensively, with all offer, application and relation parents present.
	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
SELECT ?, offer_uuid, ?, username
FROM offer_connection WHERE uuid = ?`, synthAppUUID.String(), rel1UUID.String(), otherAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO application_remote_consumer
    (offer_connection_uuid, offerer_application_uuid, consumer_application_uuid, consumer_model_uuid, life_id)
SELECT ?, offerer_application_uuid, ?, ?, life_id
FROM application_remote_consumer WHERE offer_connection_uuid = ?`,
		synthAppUUID.String(), tc.Must(c, coreapplication.NewUUID).String(),
		tc.Must(c, coremodel.NewUUID).String(), otherAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	consumers := []secretRemoteUnitConsumerRow{
		{"secret-1", synthAppUUID.String(), "foo/0", 1},
		{"secret-2", synthAppUUID.String(), "foo/0", 2},
		{"secret-1", synthAppUUID.String(), "foo/1", 3},
		{"secret-1", otherAppUUID.String(), "foo/0", 4},
	}
	s.addSecretRemoteUnitConsumers(c, consumers...)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.EnsureRelationWithRemoteOffererNotAliveCascade(c.Context(), rel1UUID.String())
	c.Assert(err, tc.ErrorIsNil)
	err = s.setupRelationService(c).SetRelationRemoteApplicationAndUnitSettings(
		c.Context(), synthAppUUID, rel1UUID, nil,
		map[unit.Name]map[string]string{"foo/0": {"stale": "update"}},
	)
	c.Check(err, tc.ErrorIs, relationerrors.CannotEnterScopeNotAlive)

	var aliveUnits int
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM unit WHERE application_uuid = ? AND life_id = 0`, synthAppUUID.String()).Scan(&aliveUnits)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(aliveUnits, tc.Equals, 3)
	var inScope int
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM relation_unit AS ru
JOIN relation_endpoint AS re ON ru.relation_endpoint_uuid = re.uuid
WHERE re.relation_uuid = ?`, rel1UUID.String()).Scan(&inScope)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.Equals, 0)
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM relation_unit AS ru
JOIN relation_endpoint AS re ON ru.relation_endpoint_uuid = re.uuid
WHERE re.relation_uuid = ?`, rel2UUID.String()).Scan(&inScope)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inScope, tc.Equals, 3)
	relationLife, err := st.GetRelationLife(c.Context(), rel2UUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationLife, tc.Equals, life.Alive)
	var settings int
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*)
FROM relation_unit_setting AS rus
JOIN relation_unit AS ru ON rus.relation_unit_uuid = ru.uuid
JOIN relation_endpoint AS re ON ru.relation_endpoint_uuid = re.uuid
WHERE re.relation_uuid = ? AND rus.key = 'da' AND rus.value = 'do'`, rel2UUID.String()).Scan(&settings)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(settings, tc.Equals, 3)
	c.Check(s.secretRemoteUnitConsumers(c), tc.SameContents, consumers)

	err = st.EnsureRelationWithRemoteOffererNotAliveCascade(c.Context(), rel2UUID.String())
	c.Assert(err, tc.ErrorIsNil)
	var units int
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM unit WHERE application_uuid = ?`, synthAppUUID.String()).Scan(&units)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(units, tc.Equals, 0)
	c.Check(s.secretRemoteUnitConsumers(c), tc.SameContents, consumers[3:])
}

func (s *relationSuite) TestRemoveSharedRemoteOffererRelationsConcurrentRecreated(c *tc.C) {
	synthAppUUID, rel1UUID, rel2UUID := s.createSharedRemoteOffererRelations(c)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	ctx := c.Context()

	for cycle := range 3 {
		previousRelUUID := rel1UUID
		results := make(chan error, 4)
		start := make(chan struct{})
		for _, relUUID := range []corerelation.UUID{rel1UUID, rel1UUID, rel2UUID, rel2UUID} {
			go func() {
				<-start
				err := st.EnsureRelationWithRemoteOffererNotAliveCascade(ctx, relUUID.String())
				select {
				case results <- err:
				case <-ctx.Done():
				}
			}()
		}
		close(start)
		for range 4 {
			c.Check(<-results, tc.ErrorIsNil)
		}
		for _, relUUID := range []corerelation.UUID{rel1UUID, rel2UUID} {
			var inScope int
			err := s.DB().QueryRowContext(ctx, `
SELECT COUNT(*) FROM relation_unit AS ru
JOIN relation_endpoint AS re ON ru.relation_endpoint_uuid = re.uuid
WHERE re.relation_uuid = ?`, relUUID.String()).Scan(&inScope)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(inScope, tc.Equals, 0)
			err = st.DeleteRelationWithRemoteOfferer(ctx, relUUID.String())
			c.Assert(err, tc.ErrorIsNil)
		}
		var units int
		err := s.DB().QueryRowContext(ctx, `
SELECT COUNT(*) FROM unit WHERE application_uuid = ?`, synthAppUUID.String()).Scan(&units)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(units, tc.Equals, 0)
		if cycle == 2 {
			break
		}

		relSvc := s.setupRelationService(c)
		for _, appName := range []string{"bar1", "bar2"} {
			_, _, err := relSvc.AddRelation(ctx, "foo:foo", appName+":bar")
			c.Assert(err, tc.ErrorIsNil)
		}
		rel1UUID, err = relSvc.GetRelationUUIDForRemoval(ctx, domainrelation.GetRelationUUIDForRemovalArgs{
			Endpoints: []string{"foo:foo", "bar1:bar"},
		})
		c.Assert(err, tc.ErrorIsNil)
		rel2UUID, err = relSvc.GetRelationUUIDForRemoval(ctx, domainrelation.GetRelationUUIDForRemovalArgs{
			Endpoints: []string{"foo:foo", "bar2:bar"},
		})
		c.Assert(err, tc.ErrorIsNil)
		cmrState := crossmodelrelationstate.NewState(
			s.TxnRunnerFactory(), coremodel.UUID(s.ModelUUID()), testclock.NewClock(s.now), loggertesting.WrapCheckLog(c),
		)
		err = cmrState.EnsureUnitsExist(ctx, synthAppUUID.String(), []string{"foo/0", "foo/1", "foo/2"})
		c.Assert(err, tc.ErrorIsNil)
		for _, relUUID := range []corerelation.UUID{rel1UUID, rel2UUID} {
			err = relSvc.SetRelationRemoteApplicationAndUnitSettings(ctx, synthAppUUID, relUUID,
				map[string]string{"do": "da"},
				map[unit.Name]map[string]string{
					"foo/0": {"do": "da"},
					"foo/1": {"do": "da"},
					"foo/2": {"do": "da"},
				},
			)
			c.Assert(err, tc.ErrorIsNil)
		}
		c.Check(rel1UUID, tc.Not(tc.Equals), previousRelUUID)
		err = relSvc.SetRelationRemoteApplicationAndUnitSettings(ctx, synthAppUUID, previousRelUUID, nil,
			map[unit.Name]map[string]string{"foo/0": {"stale": "update"}},
		)
		c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound)
	}
}

func (s *relationSuite) createSharedRemoteOffererRelations(c *tc.C) (
	coreapplication.UUID, corerelation.UUID, corerelation.UUID,
) {
	synthAppUUID, _ := s.createRemoteApplicationOfferer(c, "foo")

	s.createIAASApplication(c, s.setupApplicationService(c), "bar1",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)
	s.createIAASApplication(c, s.setupApplicationService(c), "bar2",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)

	relSvc := s.setupRelationService(c)
	_, _, err := relSvc.AddRelation(c.Context(), "foo:foo", "bar1:bar")
	c.Assert(err, tc.ErrorIsNil)
	_, _, err = relSvc.AddRelation(c.Context(), "foo:foo", "bar2:bar")
	c.Assert(err, tc.ErrorIsNil)

	rel1UUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), domainrelation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{"foo:foo", "bar1:bar"},
	})
	c.Assert(err, tc.ErrorIsNil)
	rel2UUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), domainrelation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{"foo:foo", "bar2:bar"},
	})
	c.Assert(err, tc.ErrorIsNil)

	cmrState := crossmodelrelationstate.NewState(
		s.TxnRunnerFactory(), coremodel.UUID(s.ModelUUID()), testclock.NewClock(s.now), loggertesting.WrapCheckLog(c),
	)
	err = cmrState.EnsureUnitsExist(c.Context(), synthAppUUID.String(), []string{"foo/0", "foo/1", "foo/2"})
	c.Assert(err, tc.ErrorIsNil)

	err = relSvc.SetRelationRemoteApplicationAndUnitSettings(c.Context(), synthAppUUID, rel1UUID,
		map[string]string{"do": "da"},
		map[unit.Name]map[string]string{
			"foo/0": {"do": "da"},
			"foo/1": {"do": "da"},
			"foo/2": {"do": "da"},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	err = relSvc.SetRelationRemoteApplicationAndUnitSettings(c.Context(), synthAppUUID, rel2UUID,
		map[string]string{"da": "do"},
		map[unit.Name]map[string]string{
			"foo/0": {"da": "do"},
			"foo/1": {"da": "do"},
			"foo/2": {"da": "do"},
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	return synthAppUUID, rel1UUID, rel2UUID
}

func (s *relationSuite) TestLeaveScopeRelationUnitNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.LeaveScope(c.Context(), "not-here")
	c.Check(err, tc.ErrorIs, relationerrors.RelationUnitNotFound)
}

func (s *relationSuite) TestIsUnitDyingAndBlocked(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	row := s.DB().QueryRowContext(c.Context(), "SELECT name FROM unit WHERE uuid = ?", unitUUID)
	var unitName string
	err := row.Scan(&unitName)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	isBlocked, err := st.IsUnitDyingAndBlocked(c.Context(), unitName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isBlocked, tc.Equals, false)

	const (
		blockedStatus = 4
		errorStatus   = 7
	)
	for _, status := range []int{blockedStatus, errorStatus} {
		_, err = s.DB().Exec("UPDATE unit_workload_status SET status_id = ? WHERE unit_uuid = ?", status, unitUUID.String())
		c.Assert(err, tc.ErrorIsNil)

		isBlocked, err = st.IsUnitDyingAndBlocked(c.Context(), unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isBlocked, tc.Equals, false)
	}

	// Now check with the life set to dying.
	s.advanceUnitLife(c, unitUUID, life.Dying)

	for _, status := range []int{blockedStatus, errorStatus} {
		_, err = s.DB().Exec("UPDATE unit_workload_status SET status_id = ? WHERE unit_uuid = ?", status, unitUUID.String())
		c.Assert(err, tc.ErrorIsNil)

		isBlocked, err = st.IsUnitDyingAndBlocked(c.Context(), unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isBlocked, tc.Equals, true)
	}
}

func (s *relationSuite) TestIsUnitDyingAndBlockedDead(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	row := s.DB().QueryRowContext(c.Context(), "SELECT name FROM unit WHERE uuid = ?", unitUUID)
	var unitName string
	err := row.Scan(&unitName)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Now check with the life set to dying.
	s.advanceUnitLife(c, unitUUID, life.Dead)

	const (
		blockedStatus = 4
		errorStatus   = 7
	)
	for _, status := range []int{blockedStatus, errorStatus} {
		_, err = s.DB().Exec("UPDATE unit_workload_status SET status_id = ? WHERE unit_uuid = ?", status, unitUUID.String())
		c.Assert(err, tc.ErrorIsNil)

		isBlocked, err := st.IsUnitDyingAndBlocked(c.Context(), unitName)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isBlocked, tc.Equals, true)
	}
}

func (s *relationSuite) addUnitRelationState(c *tc.C, unitUUID string, key int, value string) {
	_, err := s.DB().Exec(`
INSERT INTO unit_state_relation (unit_uuid, "key", value) VALUES (?, ?, ?)`,
		unitUUID, key, value)
	c.Assert(err, tc.ErrorIsNil)
}

// addAppUnitRelationScope adds charm, application, unit and relation
// infrastructure such that a single unit is in the scope of a single relation.
// The relation, unit and relation-unit identifiers are returned.
func (s *relationSuite) addAppUnitRelationScope(c *tc.C, source domaincharm.CharmSource) (string, string, string) {
	charmUUID := "some-charm-uuid"
	// cmr charms don't have an architecture
	if source == domaincharm.CMRSource {
		_, err := s.DB().Exec(
			"INSERT INTO charm (uuid, reference_name, source_id) VALUES (?, ?, ?)",
			charmUUID, charmUUID, encodeCharmSource(c, source))
		c.Assert(err, tc.ErrorIsNil)
	} else {
		_, err := s.DB().Exec(
			"INSERT INTO charm (uuid, reference_name, source_id, architecture_id) VALUES (?, ?, ?, ?)",
			charmUUID, charmUUID, encodeCharmSource(c, source), 0)
		c.Assert(err, tc.ErrorIsNil)
	}

	app := "some-app-uuid"
	_, err := s.DB().Exec(
		"INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES (?, ?, ?, ?, ?)",
		app, app, 0, charmUUID, network.AlphaSpaceId,
	)
	c.Assert(err, tc.ErrorIsNil)

	cr := "some-charm-relation-uuid"
	_, err = s.DB().Exec(`
INSERT INTO charm_relation (uuid, charm_uuid, name, interface, capacity, role_id,  scope_id)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cr, charmUUID, cr, "interface", 0, 0, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	appEndpoint := "some-app-endpoint-uuid"
	_, err = s.DB().Exec(
		"INSERT INTO application_endpoint (uuid, application_uuid, space_uuid, charm_relation_uuid) VALUES (?, ?, ?, ?)",
		appEndpoint, app, network.AlphaSpaceId, cr,
	)
	c.Assert(err, tc.ErrorIsNil)

	rel := "some-relation-uuid"
	_, err = s.DB().Exec(
		"INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, ?, ?, ?)", rel, 0, 42, 0)
	c.Assert(err, tc.ErrorIsNil)

	relEndpoint := "some-relation-endpoint-uuid"
	_, err = s.DB().Exec(
		"INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES (?, ?, ?)",
		relEndpoint, rel, appEndpoint,
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec(
		"INSERT INTO relation_application_setting (relation_endpoint_uuid, key, value) VALUES (?, ?, ?)",
		relEndpoint, "key", "value",
	)
	c.Assert(err, tc.ErrorIsNil)

	relationState := relationstate.NewState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c), nil)
	err = relationState.SetRelationApplicationSettings(c.Context(), corerelation.UUID(rel), coreapplication.UUID(app), map[string]string{"key": "value"})
	c.Assert(err, tc.ErrorIsNil)

	node := "some-net-node-uuid"
	_, err = s.DB().Exec("INSERT INTO net_node (uuid) VALUES (?)", node)
	c.Assert(err, tc.ErrorIsNil)

	unit := "some-unit-uuid"
	_, err = s.DB().Exec(
		"INSERT INTO unit (uuid, name, life_id, application_uuid, charm_uuid, net_node_uuid) VALUES (?, ?, ?, ?, ?, ?)",
		unit, unit, 0, app, charmUUID, node)
	c.Assert(err, tc.ErrorIsNil)

	relUnit := "some-rel-unit-uuid"
	_, err = s.DB().Exec("INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
		relUnit, relEndpoint, unit,
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO relation_unit_setting (relation_unit_uuid, key, value) VALUES (?, ?, ?)",
		relUnit, "key", "value",
	)
	c.Assert(err, tc.ErrorIsNil)

	err = relationState.SetRelationUnitSettings(c.Context(), corerelation.UnitUUID(relUnit), map[string]string{"key": "value"}, nil)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec(
		"INSERT INTO relation_unit_setting_archive (relation_uuid, unit_name, key, value) VALUES (?, ?, ?, ?)",
		rel, "unit-name-does-not-matter-no-fk", "key", "value",
	)
	c.Assert(err, tc.ErrorIsNil)

	return rel, unit, relUnit
}

func encodeCharmSource(c *tc.C, source domaincharm.CharmSource) int {
	switch source {
	case domaincharm.LocalSource:
		return 0
	case domaincharm.CharmHubSource:
		return 1
	case domaincharm.CMRSource:
		return 2
	default:
		c.Fatalf("unsupported source type: %s", source)
		return -1
	}
}

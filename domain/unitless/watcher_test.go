// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless_test

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"

	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	corerelation "github.com/juju/juju/core/relation"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain"
	domainlife "github.com/juju/juju/domain/life"
	unitlessservice "github.com/juju/juju/domain/unitless/service"
	unitlessstate "github.com/juju/juju/domain/unitless/state"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type charmKind int

const (
	regularCharm charmKind = iota
	unitlessCharm
)

type watcherSuite struct {
	changestreamtesting.ModelSuite
}

func TestWatcherSuite(t *testing.T) {
	tc.Run(t, &watcherSuite{})
}

func (s *watcherSuite) TestWatchScriptletApplications(c *tc.C) {
	scriptletCharmID := s.insertCharm(c, unitlessCharm)
	regularCharmID := s.insertCharm(c, regularCharm)

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	factory := domain.NewWatcherFactory(
		changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "unitless"),
		loggertesting.WrapCheckLog(c),
	)
	svc := unitlessservice.NewWatchableService(st, factory)
	w, err := svc.WatchScriptletApplications(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		s.insertApplication(c, tc.Must(c, coreapplication.NewUUID), regularCharmID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	scriptletApplicationID := tc.Must(c, coreapplication.NewUUID)
	harness.AddTest(c, func(c *tc.C) {
		s.insertApplication(c, scriptletApplicationID, scriptletCharmID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert(scriptletApplicationID.String()))
	})
	harness.AddTest(c, func(c *tc.C) {
		s.setApplicationLife(c, scriptletApplicationID, domainlife.Dying)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert(scriptletApplicationID.String()))
	})
	harness.AddTest(c, func(c *tc.C) {
		s.setApplicationLife(c, scriptletApplicationID, domainlife.Dead)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert(scriptletApplicationID.String()))
	})

	harness.Run(c, []string{})
}

func (s *watcherSuite) TestWatchScriptletApplication(c *tc.C) {
	charmID := s.insertCharm(c, unitlessCharm)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, applicationID, charmID)
	s.AssertChangeStreamIdle(c, "before watching application")

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	factory := domain.NewWatcherFactory(
		changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "unitless-application"),
		loggertesting.WrapCheckLog(c),
	)
	svc := unitlessservice.NewWatchableService(st, factory)
	w, err := svc.WatchScriptletApplication(c.Context(), applicationID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		// Changes to another application must not reach this watcher.
		s.insertApplication(c, tc.Must(c, coreapplication.NewUUID), charmID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})
	harness.AddTest(c, func(c *tc.C) {
		s.setApplicationCharm(c, applicationID, s.insertCharm(c, unitlessCharm))
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})
	harness.AddTest(c, func(c *tc.C) {
		// A charm without scriptlets must still notify the application watcher.
		s.setApplicationCharm(c, applicationID, s.insertCharm(c, regularCharm))
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})
	harness.AddTest(c, func(c *tc.C) {
		s.setApplicationLife(c, applicationID, domainlife.Dying)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})
	harness.Run(c, struct{}{})
}

func (s *watcherSuite) TestWatchApplicationEvents(c *tc.C) {
	charmID := s.insertCharm(c, unitlessCharm)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, applicationID, charmID)
	s.setApplicationConfigHash(c, applicationID, "hash-1")

	otherCharmID := s.insertCharm(c, unitlessCharm)
	otherID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, otherID, otherCharmID)
	s.setApplicationConfigHash(c, otherID, "other-hash-1")

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	factory := domain.NewWatcherFactory(
		changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "application_config_hash"),
		loggertesting.WrapCheckLog(c),
	)
	svc := unitlessservice.NewWatchableService(st, factory)
	w, err := svc.WatchApplicationEvents(c.Context(), applicationID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		// A change to another application's config hash is not reported.
		s.setApplicationConfigHash(c, otherID, "other-hash-2")
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})
	harness.AddTest(c, func(c *tc.C) {
		s.setApplicationConfigHash(c, applicationID, "hash-2")
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("config_changed"))
	})
	harness.AddTest(c, func(c *tc.C) {
		// Setting the config hash to the same value is not a change.
		s.setApplicationConfigHash(c, applicationID, "hash-2")
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})
	// The first config hash is dispatched as the initial watcher state.
	harness.Run(c, []string{"config_changed"})
}

func (s *watcherSuite) TestWatchApplicationEventsRelations(c *tc.C) {
	watchedCharmID := s.insertCharm(c, unitlessCharm)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedID, watchedCharmID)
	s.setApplicationConfigHash(c, watchedID, "hash-1")

	remoteCharmID := s.insertCharm(c, regularCharm)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteID, remoteCharmID)

	otherCharmID := s.insertCharm(c, regularCharm)
	otherID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, otherID, otherCharmID)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID, watchedCharmID)
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID, remoteCharmID)
	// A relation that exists before the watcher starts is not replayed as a
	// relation_created event.
	s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	factory := domain.NewWatcherFactory(
		changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "application_config_hash"),
		loggertesting.WrapCheckLog(c),
	)
	svc := unitlessservice.NewWatchableService(st, factory)
	w, err := svc.WatchApplicationEvents(c.Context(), watchedID)
	c.Assert(err, tc.ErrorIsNil)

	remoteUnitUUID := s.insertUnit(c, remoteID, remoteCharmID)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))

	// A relation between other applications is not reported.
	otherEndpoint := s.insertApplicationEndpoint(c, otherID, otherCharmID)
	remoteEndpoint2 := s.insertApplicationEndpoint(c, remoteID, remoteCharmID)
	harness.AddTest(c, func(c *tc.C) {
		s.insertRelation(c, 0, otherEndpoint, remoteEndpoint2)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// The relation created for the application, and its remote relation
	// endpoint, are named by the test steps below.
	var relationUUID, relationEndpointUUID, relationUnitUUID string

	// A new relation with an endpoint on the application reports
	// relation_created.
	var relationEndpointUUIDs []string
	harness.AddTest(c, func(c *tc.C) {
		relationUUID, relationEndpointUUIDs = s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)
		relationEndpointUUID = relationEndpointUUIDs[1]
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("relation_created"))
	})

	// A remote unit entering the relation reports relation_joined followed
	// by relation_changed, mirroring jujuc's hook ordering. The relation
	// endpoint it joins is the remote application's.
	harness.AddTest(c, func(c *tc.C) {
		relationUnitUUID = s.insertRelationUnit(c, relationEndpointUUID, remoteUnitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("relation_joined", "relation_changed"))
	})

	// A settings change of the remote unit reports relation_changed.
	harness.AddTest(c, func(c *tc.C) {
		s.insertRelationUnitSettingsHash(c, relationUnitUUID, "hash-1")
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("relation_changed"))
	})

	// The remote unit leaving the relation reports relation_departed.
	harness.AddTest(c, func(c *tc.C) {
		s.deleteRelationUnit(c, relationUnitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("relation_departed"))
	})

	// The relation dying reports relation_broken.
	harness.AddTest(c, func(c *tc.C) {
		s.setRelationLife(c, relationUUID, domainlife.Dying)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert("relation_broken"))
	})

	// Only the initial config hash is dispatched at subscription time; the
	// pre-existing relation is not replayed.
	harness.Run(c, []string{"config_changed"})
}

func (s *watcherSuite) insertCharm(c *tc.C, kind charmKind) corecharm.ID {
	charmID := tc.Must(c, corecharm.NewID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO charm (uuid, reference_name, architecture_id)
VALUES (?, ?, 0);
`, charmID.String(), charmID.String())
		if err != nil || kind == regularCharm {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_scriptlet (charm_uuid, path, content)
VALUES (?, 'hook.star', 'def init(): pass');
`, charmID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return charmID
}

func (s *watcherSuite) insertApplication(
	c *tc.C, applicationID coreapplication.UUID, charmID corecharm.ID,
) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES (?, ?, 0, ?, '656b4a82-e28c-53d6-a014-f0dd53417eb6');
`, applicationID.String(), applicationID.String(), charmID.String())
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) setApplicationLife(
	c *tc.C, applicationID coreapplication.UUID, life domainlife.Life,
) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE application
SET life_id = ?
WHERE uuid = ?;
`, life, applicationID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) setApplicationCharm(
	c *tc.C, applicationID coreapplication.UUID, charmID corecharm.ID,
) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE application SET charm_uuid = ? WHERE uuid = ?;
`, charmID.String(), applicationID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) setApplicationConfigHash(
	c *tc.C, applicationID coreapplication.UUID, hash string,
) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO application_config_hash (application_uuid, sha256)
VALUES (?, ?)
ON CONFLICT(application_uuid) DO UPDATE SET sha256 = excluded.sha256;
`, applicationID.String(), hash)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// relationIDCounter allocates unique relation_id values across the suite.
var relationIDCounter atomic.Int64

// insertApplicationEndpoint inserts an endpoint bound to a new charm
// relation of the application's charm, and returns its UUID.
func (s *watcherSuite) insertApplicationEndpoint(
	c *tc.C, applicationID coreapplication.UUID, charmID corecharm.ID,
) string {
	charmRelationUUID := tc.Must(c, corecharm.NewID).String()
	var endpointUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO charm_relation (uuid, charm_uuid, name, role_id, scope_id)
VALUES (?, ?, ?, 0, 0);
`, charmRelationUUID, charmID.String(), charmRelationUUID); err != nil {
			return err
		}
		endpointUUID = tc.Must(c, coreapplication.NewUUID).String()
		_, err := tx.ExecContext(ctx, `
INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid)
VALUES (?, ?, ?);
`, endpointUUID, applicationID.String(), charmRelationUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return endpointUUID
}

// insertRelation inserts a relation over the given application endpoints,
// in one transaction. It returns the relation and relation endpoint UUIDs.
func (s *watcherSuite) insertRelation(
	c *tc.C, life domainlife.Life, endpoints ...string,
) (string, []string) {
	relationUUID := tc.Must(c, corerelation.NewUUID).String()
	relationEndpointUUIDs := make([]string, len(endpoints))
	for i := range relationEndpointUUIDs {
		relationEndpointUUIDs[i] = tc.Must(c, coreapplication.NewUUID).String()
	}
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?, ?, ?, 0);
`, relationUUID, life, relationIDCounter.Add(1)); err != nil {
			return err
		}
		for i, endpointUUID := range endpoints {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?);
`, relationEndpointUUIDs[i], relationUUID, endpointUUID); err != nil {
				return err
			}
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return relationUUID, relationEndpointUUIDs
}

// insertUnit inserts a unit of the application. It returns the unit UUID.
func (s *watcherSuite) insertUnit(
	c *tc.C, applicationID coreapplication.UUID, charmID corecharm.ID,
) string {
	unitUUID := tc.Must(c, coreunit.NewUUID).String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO net_node (uuid)
VALUES (?);
`, unitUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES (?, ?, 0, ?, ?, ?);
`, unitUUID, unitUUID, applicationID.String(), unitUUID, charmID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return unitUUID
}

// insertRelationUnit inserts a relation unit joining the unit to the
// relation endpoint. It returns the relation unit UUID.
func (s *watcherSuite) insertRelationUnit(c *tc.C, relationEndpointUUID, unitUUID string) string {
	relationUnitUUID := tc.Must(c, coreunit.NewUUID).String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?, ?, ?);
`, relationUnitUUID, relationEndpointUUID, unitUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return relationUnitUUID
}

// insertRelationUnitSettingsHash inserts a settings hash for the relation
// unit, as a relation-set would.
func (s *watcherSuite) insertRelationUnitSettingsHash(c *tc.C, relationUnitUUID, hash string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256, revision)
VALUES (?, ?, 0)
ON CONFLICT(relation_unit_uuid) DO UPDATE SET sha256 = excluded.sha256;
`, relationUnitUUID, hash)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// deleteRelationUnit removes the relation unit and its settings hash, as a
// departure would.
func (s *watcherSuite) deleteRelationUnit(c *tc.C, relationUnitUUID string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
DELETE FROM relation_unit_settings_hash
WHERE relation_unit_uuid = ?;
`, relationUnitUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
DELETE FROM relation_unit
WHERE uuid = ?;
`, relationUnitUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// setRelationLife sets the life of the relation.
func (s *watcherSuite) setRelationLife(c *tc.C, relationUUID string, life domainlife.Life) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE relation
SET life_id = ?
WHERE uuid = ?;
`, life, relationUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

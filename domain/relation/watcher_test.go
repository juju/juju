// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package relation_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/collections/transform"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	charmtesting "github.com/juju/juju/core/charm/testing"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/relation"
	relationtesting "github.com/juju/juju/core/relation/testing"
	coreunit "github.com/juju/juju/core/unit"
	unittesting "github.com/juju/juju/core/unit/testing"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain"
	domainrelation "github.com/juju/juju/domain/relation"
	"github.com/juju/juju/domain/relation/service"
	"github.com/juju/juju/domain/relation/state"
	domaintesting "github.com/juju/juju/domain/testing"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type watcherSuite struct {
	changestreamtesting.ModelSuite

	charmUUID         corecharm.ID
	charmRelationUUID uuid.UUID
	appUUID           coreapplication.UUID
	appEndpointUUID   uuid.UUID
	appName           string
	// helps generation of consecutive relation_id
	relationCount int
}

func TestWatcherSuite(t *testing.T) {
	tc.Run(t, &watcherSuite{})
}

func (s *watcherSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)

	s.charmUUID = charmtesting.GenCharmID(c)
	s.charmRelationUUID = uuid.MustNewUUID()
	s.appUUID = tc.Must(c, coreapplication.NewUUID)
	s.appEndpointUUID = uuid.MustNewUUID()
	s.appName = "my-application"
	s.relationCount = 1

	// Populate DB with charm, application and endpoints
	s.addCharm(c, s.charmUUID, "app")
	s.addCharmRelation(c, s.charmUUID, s.charmRelationUUID, 0)
	s.addApplication(c, s.charmUUID, s.appUUID, s.appName)
	s.addApplicationEndpoint(c, s.appEndpointUUID, s.appUUID, s.charmRelationUUID)
}

func (s *watcherSuite) TestWatchRelationUnitApplicationLifeSuspendedStatusPrincipal(c *tc.C) {
	// Arrange: create the required state, with one relation and its status.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())

	relationUUID, _, _ := s.setupSecondAppAndRelate(c, "two")
	unitUUID := unittesting.GenUnitUUID(c)
	s.addUnit(c, unitUUID, "my-application/0", s.appUUID, s.charmUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	relationKey := relationtesting.GenNewKey(c, "two:fake-1 my-application:fake-0").String()
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act 0: change the relation life.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 1 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received changed of relation key.
		w.Check(
			watchertest.StringSliceAssert(relationKey),
		)
	})

	// Act 1: change the relation status other than suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: no change received. Change received only if status changes to
		// suspended.
		w.AssertNoChange()
	})

	// Act 2: change the relation status to suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = TRUE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received change of relation key,
		// relation status changed to suspended.
		w.Check(
			watchertest.StringSliceAssert(relationKey),
		)
	})

	// Act 3: add a relation unrelated to the current unit.
	harness.AddTest(c, func(c *tc.C) {
		_ = s.setupSecondRelationNotFound(c)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act 4: change the relation status to joined and life to dead, to get
	// changes on both tables watched.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 2 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(
				ctx, "UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: with changes in both tables at the same time, the relation
		// key is sent once.
		w.Check(
			watchertest.StringSliceAssert(relationKey),
		)
	})

	harness.Run(c, []string{relationKey})
}

func (s *watcherSuite) TestWatchRelationUnitApplicationLifeSuspendedStatusSubordinate(c *tc.C) {
	// Arrange: create the required state, with one relation and its status.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())

	relationUUID, appTwoUUID, charmTwoUUID := s.setupSecondAppAndRelate(c, "two")

	subordinateUnitUUID := unittesting.GenUnitUUID(c)
	principalUnitUUID := unittesting.GenUnitUUID(c)
	s.setCharmSubordinate(c, s.charmUUID, true)
	s.addUnit(c, subordinateUnitUUID, "my-application/0", s.appUUID, s.charmUUID)
	s.addUnit(c, principalUnitUUID, "two/0", appTwoUUID, charmTwoUUID)
	s.setUnitSubordinate(c, subordinateUnitUUID, principalUnitUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), subordinateUnitUUID)
	c.Assert(err, tc.ErrorIsNil)

	relationKey := relationtesting.GenNewKey(c, "two:fake-1 my-application:fake-0").String()
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act 0: change the relation life.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 1 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received changed of relation key.
		w.Check(
			watchertest.StringSliceAssert(relationKey),
		)
	})

	// Act 1: change the relation status other than suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: no change received. Change received only if status changes to
		// suspended.
		w.AssertNoChange()
	})

	// Act 2: change the relation status to suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = TRUE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received changed of relation key, relation status changed to suspended.
		w.Check(
			watchertest.StringSliceAssert(relationKey),
		)
	})

	var relationTwoUUID relation.UUID
	// Act 3: add a relation unrelated to the current unit.
	harness.AddTest(c, func(c *tc.C) {
		relationTwoUUID = s.setupSecondRelationNotFound(c)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act 4: change the relation status to joined and life to dead, to get
	// changes on both tables watched. Change the second relations status also,
	// only the first relation should trigger an event.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 2 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(
				ctx, "UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET life_id = 2 WHERE uuid=?", relationTwoUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: with changes in both tables at the same time, the relation
		// key is sent once.
		w.Check(
			watchertest.StringSliceAssert[string](relationKey),
		)
	})

	// Act: run test harness.
	// Assert: initial event is relationKey.
	harness.Run(c, []string{relationKey})
}

// TestWatchRelationUnitApplicationLifeSuspendedStatusSubordinateNewGlobalRelation
// is a regression test for: https://github.com/juju/juju/issues/21967
// It verifies that when a subordinate unit's watcher is running, it is notified
// when a new global-scoped relation is created between the subordinate
// application and a third-party application (not the principal).
func (s *watcherSuite) TestWatchRelationUnitApplicationLifeSuspendedStatusSubordinateNewGlobalRelation(c *tc.C) {
	// Arrange: create the required state.
	// - my-application (subordinate) is related to two (principal).
	// - my-application/0 is the subordinate unit under two/0.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())

	_, appTwoUUID, charmTwoUUID := s.setupSecondAppAndRelate(c, "two")

	subordinateUnitUUID := unittesting.GenUnitUUID(c)
	principalUnitUUID := unittesting.GenUnitUUID(c)
	s.setCharmSubordinate(c, s.charmUUID, true)
	s.addUnit(c, subordinateUnitUUID, "my-application/0", s.appUUID, s.charmUUID)
	s.addUnit(c, principalUnitUUID, "two/0", appTwoUUID, charmTwoUUID)
	s.setUnitSubordinate(c, subordinateUnitUUID, principalUnitUUID)

	// Set up a third application (ldap-integrator) that is NOT the principal.
	charmThirdUUID := charmtesting.GenCharmID(c)
	charmRelationThirdUUID := uuid.MustNewUUID()
	appThirdUUID := tc.Must(c, coreapplication.NewUUID)
	appEndpointThirdUUID := uuid.MustNewUUID()
	s.addCharm(c, charmThirdUUID, "ldap-integrator")
	// scope_id=0 is global scope — the ldap relation is cross-application.
	s.addCharmRelation(c, charmThirdUUID, charmRelationThirdUUID, 1)
	s.addApplication(c, charmThirdUUID, appThirdUUID, "ldap-integrator")
	s.addApplicationEndpoint(c, appEndpointThirdUUID, appThirdUUID, charmRelationThirdUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), subordinateUnitUUID)
	c.Assert(err, tc.ErrorIsNil)

	// The relation key for the principal-subordinate relation (initial state).
	initialRelationKey := relationtesting.GenNewKey(c, "two:fake-1 my-application:fake-0").String()
	// The relation key for the new global-scope relation with the third app.
	newRelationKey := relationtesting.GenNewKey(c, "ldap-integrator:fake-1 my-application:fake-0").String()

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: create a new relation between my-application and ldap-integrator.
	// This simulates `juju integrate my-application:ldap ldap-integrator:ldap`.
	// All inserts must be in a single transaction so that when the relation
	// change event fires, the endpoints already exist and the mapper can
	// resolve the application UUID correctly.
	harness.AddTest(c, func(c *tc.C) {
		newRelUUID := relationtesting.GenRelationUUID(c)
		newRelEndpointSubUUID := relationtesting.GenEndpointUUID(c)
		newRelEndpointThirdUUID := relationtesting.GenEndpointUUID(c)
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?,0,?,0)`,
				newRelUUID, s.relationCount,
			); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES (?,?,?)`,
				newRelEndpointSubUUID, newRelUUID, s.appEndpointUUID.String(),
			); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES (?,?,?)`,
				newRelEndpointThirdUUID, newRelUUID, appEndpointThirdUUID.String(),
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		s.relationCount++
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: the watcher fires with the new relation key.
		w.Check(
			watchertest.StringSliceAssert(newRelationKey),
		)
	})

	// Act: run test harness.
	// Assert: initial event is only the principal-subordinate relation key.
	harness.Run(c, []string{initialRelationKey})
}

// These tests reproduce #24040: each subordinate must only see container
// relations to its own principal, even when principals share a charm revision.
func (s *watcherSuite) TestSubordinateRelationsDifferentPrincipalCharms(c *tc.C) {
	s.testSubordinateRelations(c, false, true, false)
}

func (s *watcherSuite) TestSubordinateRelationsSamePrincipalCharm(c *tc.C) {
	s.testSubordinateRelations(c, true, true, false)
}

func (s *watcherSuite) TestSubordinateRelationsNewDifferentPrincipalCharms(c *tc.C) {
	s.testSubordinateRelations(c, false, false, false)
}

func (s *watcherSuite) TestSubordinateRelationsNewSamePrincipalCharm(c *tc.C) {
	s.testSubordinateRelations(c, true, false, false)
}

func (s *watcherSuite) TestSubordinateRelationsDuringWatcherConstruction(c *tc.C) {
	s.testSubordinateRelations(c, true, false, true)
}

func (s *watcherSuite) TestSubordinateRelationsSamePrincipalApplication(c *tc.C) {
	relUUID, principalApp, principalCharm := s.setupSecondAppAndRelate(c, "principal")
	s.arrange(c, `
INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'principal', false)
`, principalCharm)
	s.arrange(c, "UPDATE relation SET scope_id = 1 WHERE uuid = ?", relUUID)
	s.setCharmSubordinate(c, s.charmUUID, true)
	peerCharmRelation := uuid.MustNewUUID()
	peerEndpoint := uuid.MustNewUUID()
	peerRelation := relationtesting.GenRelationUUID(c)
	s.addCharmRelation(c, s.charmUUID, peerCharmRelation, 2)
	s.addApplicationEndpoint(c, peerEndpoint, s.appUUID, peerCharmRelation)
	s.addRelation(c, peerRelation)
	s.addRelationEndpoint(c, relationtesting.GenEndpointUUID(c), peerRelation, peerEndpoint)
	var units [2]coreunit.UUID
	for i := range units {
		principalUnit := unittesting.GenUnitUUID(c)
		units[i] = unittesting.GenUnitUUID(c)
		s.addUnit(c, principalUnit, coreunit.Name(fmt.Sprintf("principal/%d", i)), principalApp, principalCharm)
		s.addUnit(c, units[i], coreunit.Name(fmt.Sprintf("my-application/%d", i)), s.appUUID, s.charmUUID)
		s.setUnitSubordinate(c, units[i], principalUnit)
	}
	s.AssertChangeStreamIdle(c, "before watcher start")
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())
	svc := s.setupService(c, factory)
	key := relationtesting.GenNewKey(c, "principal:fake-1 my-application:fake-0").String()
	peerKey := relationtesting.GenNewKey(c, "my-application:fake-2").String()
	var watchers [2]watchertest.WatcherC[[]string]
	for i, unitUUID := range units {
		w, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), unitUUID)
		c.Assert(err, tc.ErrorIsNil)
		defer watchertest.CleanKill(c, w)
		watchers[i] = watchertest.NewWatcherC(c, w)
		watchers[i].CheckInitial(watchertest.StringSliceAssert(key, peerKey))
	}
	s.AssertChangeStreamIdle(c, "after initial events")
	s.act(c, "UPDATE relation SET life_id = 1")
	s.AssertChangeStreamIdle(c, "after life change")
	for i := range watchers {
		watchers[i].Check(watchertest.StringSliceAssert(key, peerKey))
		watchers[i].AssertNoChange()
	}
}

func (s *watcherSuite) TestSubordinateRelationsFilteredInitialEvent(c *tc.C) {
	foreignRelation, _, foreignCharm := s.setupSecondAppAndRelate(c, "foreign")
	s.arrange(c, "UPDATE relation SET scope_id = 1 WHERE uuid = ?", foreignRelation)
	s.arrange(c, `
INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'foreign', false)
`, foreignCharm)
	s.setCharmSubordinate(c, s.charmUUID, true)
	principalCharm := charmtesting.GenCharmID(c)
	principalCharmRelation := uuid.MustNewUUID()
	principalApp := tc.Must(c, coreapplication.NewUUID)
	principalEndpoint := uuid.MustNewUUID()
	s.addCharm(c, principalCharm, "principal")
	s.arrange(c, `
INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'principal', false)
`, principalCharm)
	s.addCharmRelationWithScope(c, principalCharm, principalCharmRelation, 1, 1)
	s.addApplication(c, principalCharm, principalApp, "principal")
	s.addApplicationEndpoint(c, principalEndpoint, principalApp, principalCharmRelation)
	principalUnit := unittesting.GenUnitUUID(c)
	subordinateUnit := unittesting.GenUnitUUID(c)
	s.addUnit(c, principalUnit, "principal/0", principalApp, principalCharm)
	s.addUnit(c, subordinateUnit, "my-application/0", s.appUUID, s.charmUUID)
	s.setUnitSubordinate(c, subordinateUnit, principalUnit)
	s.AssertChangeStreamIdle(c, "before watcher start")
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())
	svc := s.setupService(c, factory)
	w, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), subordinateUnit)
	c.Assert(err, tc.ErrorIsNil)
	defer watchertest.CleanKill(c, w)
	wc := watchertest.NewWatcherC(c, w)
	wc.CheckInitial(watchertest.StringSliceAssert[string]())
	s.AssertChangeStreamIdle(c, "after empty initial event")
	s.act(c, "UPDATE relation SET suspended = true WHERE uuid = ?", foreignRelation)
	s.AssertChangeStreamIdle(c, "after rejected relation changes")
	wc.AssertNoChange()

	relUUID := relationtesting.GenRelationUUID(c)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, 0, ?, 1)
`, relUUID, s.relationCount); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?), (?, ?, ?)
`, relationtesting.GenEndpointUUID(c), relUUID, s.appEndpointUUID.String(),
			relationtesting.GenEndpointUUID(c), relUUID, principalEndpoint.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	s.relationCount++
	s.AssertChangeStreamIdle(c, "after eligible relation creation")
	wc.Check(watchertest.StringSliceAssert(relationtesting.GenNewKey(c, "principal:fake-1 my-application:fake-0").String()))
	wc.AssertNoChange()
}

func (s *watcherSuite) testSubordinateRelations(c *tc.C, sameCharm, initialRelations, duringConstruction bool) {
	s.setCharmSubordinate(c, s.charmUUID, true)

	var principalApps [2]coreapplication.UUID
	var principalEndpoints [2]uuid.UUID
	var subordinateUnits [2]coreunit.UUID
	var principalCharm corecharm.ID
	var principalCharmRelation uuid.UUID
	for i, name := range []string{"principal-a", "principal-b"} {
		if i == 0 || !sameCharm {
			principalCharm = charmtesting.GenCharmID(c)
			principalCharmRelation = uuid.MustNewUUID()
			s.addCharm(c, principalCharm, name)
			s.arrange(c, `
INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, ?, false)
`, principalCharm, name)
			s.addCharmRelationWithScope(c, principalCharm, principalCharmRelation, 1, 1)
		}
		principalApps[i] = tc.Must(c, coreapplication.NewUUID)
		principalEndpoints[i] = uuid.MustNewUUID()
		s.addApplication(c, principalCharm, principalApps[i], name)
		s.addApplicationEndpoint(c, principalEndpoints[i], principalApps[i], principalCharmRelation)
		principalUnit := unittesting.GenUnitUUID(c)
		subordinateUnits[i] = unittesting.GenUnitUUID(c)
		s.addUnit(c, principalUnit, coreunit.Name(name+"/0"), principalApps[i], principalCharm)
		s.addUnit(c, subordinateUnits[i], coreunit.Name(fmt.Sprintf("my-application/%d", i)), s.appUUID, s.charmUUID)
		s.setUnitSubordinate(c, subordinateUnits[i], principalUnit)
	}

	// Peers, global relations and relations to another subordinate are visible
	// to both units, irrespective of their principal application.
	peerCharmRelation := uuid.MustNewUUID()
	peerEndpoint := uuid.MustNewUUID()
	s.addCharmRelationWithScope(c, s.charmUUID, peerCharmRelation, 2, 1)
	s.addApplicationEndpoint(c, peerEndpoint, s.appUUID, peerCharmRelation)
	addSharedRelations := func(c *tc.C) {
		for scope, name := range []string{"global", "other-subordinate"} {
			charmID := charmtesting.GenCharmID(c)
			charmRelation := uuid.MustNewUUID()
			appID := tc.Must(c, coreapplication.NewUUID)
			endpoint := uuid.MustNewUUID()
			s.addCharm(c, charmID, name)
			s.addCharmRelationWithScope(c, charmID, charmRelation, 1, scope)
			s.addApplication(c, charmID, appID, name)
			s.addApplicationEndpoint(c, endpoint, appID, charmRelation)
			if scope == 1 {
				s.setCharmSubordinate(c, charmID, true)
			}
			relUUID := relationtesting.GenRelationUUID(c)
			err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, 0, ?, ?)
`, relUUID, s.relationCount, scope); err != nil {
					return err
				}
				_, err := tx.ExecContext(ctx, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?), (?, ?, ?)
`, relationtesting.GenEndpointUUID(c), relUUID, s.appEndpointUUID.String(),
					relationtesting.GenEndpointUUID(c), relUUID, endpoint.String())
				return err
			})
			c.Assert(err, tc.ErrorIsNil)
			s.relationCount++
		}
	}
	if initialRelations || duringConstruction {
		addSharedRelations(c)
	}

	var principalRelations [2]relation.UUID
	var peerRelation relation.UUID
	addContainerRelations := func(c *tc.C) {
		principalRelations = [2]relation.UUID{relationtesting.GenRelationUUID(c), relationtesting.GenRelationUUID(c)}
		peerRelation = relationtesting.GenRelationUUID(c)
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			for i, relUUID := range principalRelations {
				if _, err := tx.ExecContext(ctx, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, 0, ?, 1)
`, relUUID, s.relationCount+i); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?), (?, ?, ?)
`, relationtesting.GenEndpointUUID(c), relUUID, s.appEndpointUUID.String(),
					relationtesting.GenEndpointUUID(c), relUUID, principalEndpoints[i].String()); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, 0, ?, 1)
`, peerRelation, s.relationCount+2); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES (?, ?, ?)
`, relationtesting.GenEndpointUUID(c), peerRelation, peerEndpoint.String())
			return err
		})
		c.Assert(err, tc.ErrorIsNil)
		s.relationCount += 3
	}
	if initialRelations {
		addContainerRelations(c)
	}
	s.AssertChangeStreamIdle(c, "before watcher start")

	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())
	svc := s.setupService(c, factory)
	var watchers [2]watchertest.WatcherC[[]string]
	keys := [2]string{
		relationtesting.GenNewKey(c, "principal-a:fake-1 my-application:fake-0").String(),
		relationtesting.GenNewKey(c, "principal-b:fake-1 my-application:fake-0").String(),
	}
	peerKey := relationtesting.GenNewKey(c, "my-application:fake-2").String()
	globalKey := relationtesting.GenNewKey(c, "global:fake-1 my-application:fake-0").String()
	subordinateKey := relationtesting.GenNewKey(c, "other-subordinate:fake-1 my-application:fake-0").String()
	for i, unitUUID := range subordinateUnits {
		w, err := svc.WatchRelationUnitApplicationLifeSuspendedStatus(c.Context(), unitUUID)
		c.Assert(err, tc.ErrorIsNil)
		defer watchertest.CleanKill(c, w)
		watchers[i] = watchertest.NewWatcherC(c, w)
		var initial []string
		if initialRelations {
			initial = []string{globalKey, subordinateKey, keys[i], peerKey}
		}
		if duringConstruction {
			if i == 0 {
				// Constructor return is not a readiness barrier. The relations
				// can appear in the initial event or a subsequent notification.
				addContainerRelations(c)
			}
			watchers[i].Check(watchertest.StringSliceAssert(globalKey, subordinateKey, keys[i], peerKey))
		} else {
			watchers[i].CheckInitial(watchertest.StringSliceAssert(initial...))
		}
	}
	s.AssertChangeStreamIdle(c, "after initial events")

	if !initialRelations && !duringConstruction {
		// An empty initial event is still the readiness barrier. Global and
		// subordinate-to-subordinate relations must also pass the new filter.
		addSharedRelations(c)
		addContainerRelations(c)
		// The watchers must be drained before the change stream can settle.
		// A watcher stops reading its subscription while it is still
		// delivering the results of the previous term, so if the changes
		// arrive in more than one term, the later term cannot complete
		// until the consumer reads the watcher's output. Waiting for idle
		// first would deadlock the stream's term pipeline and time out.
		for i := range watchers {
			watchers[i].Check(watchertest.StringSliceAssert(globalKey, subordinateKey, keys[i], peerKey))
		}
		s.AssertChangeStreamIdle(c, "after new relations")
	}

	// Changing both principals' relations must not leak the rejected relation
	// through the watcher's cache populated by its initial query.
	s.act(c, "UPDATE relation SET suspended = true")
	s.AssertChangeStreamIdle(c, "after suspension")
	for i := range watchers {
		watchers[i].Check(watchertest.StringSliceAssert(globalKey, subordinateKey, keys[i], peerKey))
		watchers[i].AssertNoChange()
	}
	s.act(c, "UPDATE relation SET suspended = true")
	s.AssertChangeStreamIdle(c, "after unchanged suspension")
	for i := range watchers {
		watchers[i].AssertNoChange()
	}
	for _, life := range []int{1, 2} {
		// Life and suspension changes coalesce to one key per eligible relation.
		s.act(c, "UPDATE relation SET life_id = ?, suspended = false", life)
		s.AssertChangeStreamIdle(c, "after life change")
		for i := range watchers {
			watchers[i].Check(watchertest.StringSliceAssert(globalKey, subordinateKey, keys[i], peerKey))
			watchers[i].AssertNoChange()
		}
	}

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM relation_endpoint WHERE relation_uuid IN (?, ?, ?)",
			principalRelations[0], principalRelations[1], peerRelation); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM relation WHERE uuid IN (?, ?, ?)",
			principalRelations[0], principalRelations[1], peerRelation)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	s.AssertChangeStreamIdle(c, "after removal")
	for i := range watchers {
		watchers[i].Check(watchertest.StringSliceAssert(keys[i], peerKey))
		watchers[i].AssertNoChange()
	}

	addContainerRelations(c)
	s.AssertChangeStreamIdle(c, "after re-addition")
	for i := range watchers {
		watchers[i].Check(watchertest.StringSliceAssert(keys[i], peerKey))
		watchers[i].AssertNoChange()
	}
}

func (s *watcherSuite) TestWatchRelationsLifeSuspendedStatusForApplication(c *tc.C) {
	// Arrange: create the required state, with one relation and its status.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())

	relationUUID, applicationUUID, _ := s.setupSecondAppAndRelate(c, "two")
	unitUUID := unittesting.GenUnitUUID(c)
	s.addUnit(c, unitUUID, "my-application/0", s.appUUID, s.charmUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationsLifeSuspendedStatusForApplication(c.Context(), applicationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act 0: change the relation life.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 1 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received changed of relation key.
		w.Check(
			watchertest.StringSliceAssert(relationUUID.String()),
		)
	})

	// Act 1: change the relation status other than suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: no change received. Change received only if status changes to
		// suspended.
		w.AssertNoChange()
	})

	// Act 2: change the relation status to suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = TRUE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: received change of relation key,
		// relation status changed to suspended.
		w.Check(
			watchertest.StringSliceAssert(relationUUID.String()),
		)
	})

	// Act 3: add a relation unrelated to the current unit.
	harness.AddTest(c, func(c *tc.C) {
		_ = s.setupSecondRelationNotFound(c)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act 4: change the relation status to joined and life to dead, to get
	// changes on both tables watched.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 2 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(
				ctx, "UPDATE relation SET suspended = FALSE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		// Assert: with changes in both tables at the same time, the relation
		// key is sent once.
		w.Check(
			watchertest.StringSliceAssert(relationUUID.String()),
		)
	})

	harness.Run(c, []string{relationUUID.String()})
}

func (s *watcherSuite) TestWatchRelationLifeSuspendedStatus(c *tc.C) {
	// Arrange: create the a relation.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, s.ModelUUID())

	relationUUID := tc.Must(c, relation.NewUUID)
	s.addRelation(c, relationUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationLifeSuspendedStatus(c.Context(), relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act 0: change the relation life.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "UPDATE relation SET life_id = 1 WHERE uuid=?", relationUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	// Act 1: set the relation to suspended.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"UPDATE relation SET suspended = TRUE WHERE uuid=?", relationUUID,
			); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	// Act 3: add a relation unrelated to the current unit.
	harness.AddTest(c, func(c *tc.C) {
		_ = s.setupSecondRelationNotFound(c)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	harness.Run(c, struct{}{})
}

func (s *watcherSuite) setupSecondAppAndRelate(
	c *tc.C, appNameTwo string,
) (relation.UUID, coreapplication.UUID, corecharm.ID) {
	relationUUID := relationtesting.GenRelationUUID(c)
	relationEndpointUUID := relationtesting.GenEndpointUUID(c)

	charmTwoUUID := charmtesting.GenCharmID(c)
	charmRelationTwoUUID := uuid.MustNewUUID()
	appTwoUUID := tc.Must(c, coreapplication.NewUUID)
	relationEndpointTwoUUID := relationtesting.GenEndpointUUID(c)
	appEndpointTwoUUID := uuid.MustNewUUID()
	s.addCharm(c, charmTwoUUID, appNameTwo)
	s.addCharmRelation(c, charmTwoUUID, charmRelationTwoUUID, 1)
	s.addApplication(c, charmTwoUUID, appTwoUUID, appNameTwo)
	s.addApplicationEndpoint(c, appEndpointTwoUUID, appTwoUUID, charmRelationTwoUUID)
	s.addRelation(c, relationUUID)
	s.addRelationEndpoint(c, relationEndpointUUID, relationUUID, s.appEndpointUUID)
	s.addRelationEndpoint(c, relationEndpointTwoUUID, relationUUID, appEndpointTwoUUID)
	s.addRelationStatus(c, relationUUID, 1)

	return relationUUID, appTwoUUID, charmTwoUUID
}

// setupSecondRelationNotFound adds a relation between new applications
// foo and bar. Neither are the application under test.
func (s *watcherSuite) setupSecondRelationNotFound(c *tc.C) relation.UUID {
	charmOneUUID := charmtesting.GenCharmID(c)
	charmRelationOneUUID := uuid.MustNewUUID()
	appOneUUID := tc.Must(c, coreapplication.NewUUID)
	appEndpointOneUUID := uuid.MustNewUUID()
	s.addCharm(c, charmOneUUID, "foo")
	s.addCharmRelation(c, charmOneUUID, charmRelationOneUUID, 1)
	s.addApplication(c, charmOneUUID, appOneUUID, "foo")
	s.addApplicationEndpoint(c, appEndpointOneUUID, appOneUUID, charmRelationOneUUID)

	charmTwoUUID := charmtesting.GenCharmID(c)
	charmRelationTwoUUID := uuid.MustNewUUID()
	appTwoUUID := tc.Must(c, coreapplication.NewUUID)
	appEndpointTwoUUID := uuid.MustNewUUID()
	s.addCharm(c, charmTwoUUID, "bar")
	s.addCharmRelation(c, charmTwoUUID, charmRelationTwoUUID, 1)
	s.addApplication(c, charmTwoUUID, appTwoUUID, "bar")
	s.addApplicationEndpoint(c, appEndpointTwoUUID, appTwoUUID, charmRelationTwoUUID)

	relationUUID := relationtesting.GenRelationUUID(c)
	relationEndpointOneUUID := relationtesting.GenEndpointUUID(c)
	relationEndpointTwoUUID := relationtesting.GenEndpointUUID(c)
	s.addRelation(c, relationUUID)
	s.addRelationEndpoint(c, relationEndpointOneUUID, relationUUID, appEndpointOneUUID)
	s.addRelationEndpoint(c, relationEndpointTwoUUID, relationUUID, appEndpointTwoUUID)
	s.addRelationStatus(c, relationUUID, 1)

	return relationUUID
}

func (s *watcherSuite) TestWatchRelatedUnitsUnitScope(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_application_settings_hash")
	config := s.setupTestWatchRelationUnit(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: insert relation_unit for watched/0 (enter scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.otherRelationUUID, config.watched0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: delete relation_unit for watched/0 (leave scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.watched0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: insert relation_unit for other/0 (enter scope) => event with other/0
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.otherRelationUUID, config.other0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other0UUID.String())),
		)
	})

	// Act: delete relation_unit for other/0 (leave scope) => event with other/0
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.other0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other0UUID.String())),
		)
	})

	// Act: insert relation_unit for watched/1 (enter scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.watchedRelationUUID, config.watched1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: delete relation_unit for watched/1 (leave scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.watched1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: insert relation_unit for other/1 (enter scope) => event with other/1
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.otherRelationUUID, config.other1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other1UUID.String())),
		)
	})

	// Act: delete relation_unit for other/1 (leave scope) => event with other/1
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.other1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other1UUID.String())),
		)
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}
func (s *watcherSuite) TestWatchRelatedUnitsSettings(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")
	config := s.setupTestWatchRelationUnit(c)

	// Relation units UUID
	watchedRelUnit0UUID := relationtesting.GenRelationUnitUUID(c)
	watchedRelUnit1UUID := relationtesting.GenRelationUnitUUID(c)
	otherRelUnit0UUID := relationtesting.GenRelationUnitUUID(c)
	otherRelUnit1UUID := relationtesting.GenRelationUnitUUID(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Arrange: Add relation unit, before updating hash settings => will
	// generate event for both other units.
	harness.AddTest(c, func(c *tc.C) {
		s.arrange(c, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?,?,?),
       (?,?,?),
       (?,?,?),
       (?,?,?)`,
			watchedRelUnit0UUID, config.watchedRelationUUID, config.watched0UUID,
			watchedRelUnit1UUID, config.watchedRelationUUID, config.watched1UUID,
			otherRelUnit0UUID, config.otherRelationUUID, config.other0UUID,
			otherRelUnit1UUID, config.otherRelationUUID, config.other1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other0UUID.String()),
				domainrelation.EncodeUnitUUID(config.other1UUID.String())),
		)
	})

	// Act: update setting_hash in watched/0 unit setting => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			watchedRelUnit0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: update setting_hash in other/0 unit setting => event with other/0
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			otherRelUnit0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other0UUID.String())),
		)
	})

	// Act: update setting_hash in other/1 unit setting => event with other/1
	// unit_uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			otherRelUnit1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.other1UUID.String())),
		)
	})

	// Act: update setting_hash in watched/1 unit setting => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			watchedRelUnit1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: update settings hash for "other" application => event with other app UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.otherRelationUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeApplicationUUID(config.otherUUID.String())),
		)
	})

	// Act: update settings hash for watched application => no event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.watchedRelationUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}

func (s *watcherSuite) TestWatchRelatedUnitsSettingsNoRemoteUnits(c *tc.C) {
	// Arrange: remote application is in the relation, but has no units.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_application_settings_hash")
	config := s.setupTestWatchRelationUnitNoRemoteUnits(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: update settings hash for remote application => event with remote app UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.otherRelationUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeApplicationUUID(config.otherUUID.String())),
		)
	})

	// Act: update settings hash for local application => no event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.watchedRelationUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}

func (s *watcherSuite) TestWatchRelatedUnitsApplicationSettings(c *tc.C) {
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_application_settings_hash")
	config := s.setupTestWatchRelationUnitNoRemoteUnits(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))
	for _, test := range []struct {
		name     string
		settings map[string]string
		changed  bool
	}{
		{
			name: "absent settings before the first write",
		},
		{
			name:     "first explicitly empty settings",
			settings: map[string]string{},
			changed:  true,
		},
		{
			name:     "repeated empty settings",
			settings: map[string]string{},
		},
		{
			name:     "populated settings",
			settings: map[string]string{"key": "value"},
			changed:  true,
		},
		{
			name: "absent settings leave populated settings unchanged",
		},
		{
			name:     "clearing populated settings",
			settings: map[string]string{},
			changed:  true,
		},
		{
			name:     "repeated clear",
			settings: map[string]string{},
		},
		{
			name: "absent settings after clearing",
		},
	} {
		harness.AddTest(c, func(c *tc.C) {
			c.Logf("updating application settings: %s", test.name)
			err := svc.SetRelationRemoteApplicationAndUnitSettings(
				c.Context(), config.otherUUID, config.relationUUID, test.settings, nil,
			)
			c.Assert(err, tc.ErrorIsNil)
		}, func(w watchertest.WatcherC[[]string]) {
			if test.changed {
				w.Check(watchertest.StringSliceAssert(
					domainrelation.EncodeApplicationUUID(config.otherUUID.String()),
				))
			} else {
				w.AssertNoChange()
			}
		})
	}

	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}

func (s *watcherSuite) TestWatchRelatedUnitsPeerSettings(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")
	config := s.setupTestWatchPeerRelationUnit(c)

	// Relation units UUID
	watchedRelUnit0UUID := relationtesting.GenRelationUnitUUID(c)
	watchedRelUnit1UUID := relationtesting.GenRelationUnitUUID(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Arrange: Add relation unit, before updating hash settings => will generate
	// event for units except the watched one.
	harness.AddTest(c, func(c *tc.C) {
		s.arrange(c, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?,?,?),
       (?,?,?)`,
			watchedRelUnit0UUID, config.watchedRelationUUID, config.watched0UUID,
			watchedRelUnit1UUID, config.watchedRelationUUID, config.watched1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](
				domainrelation.EncodeUnitUUID(config.watched1UUID.String())),
		)
	})

	// Act: update settings hash for watched application =>
	// event with watched app UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.watchedRelationUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](domainrelation.EncodeApplicationUUID(config.watchedUUID.String())),
		)
	})

	// Act: update settings hash for peer units =>
	// event with peer unit UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			watchedRelUnit1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](domainrelation.EncodeUnitUUID(config.watched1UUID.String())),
		)
	})

	// Act: update settings hash for current unit => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			watchedRelUnit0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}

func (s *watcherSuite) TestWatchRelatedUnitsPeerEnterScope(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")
	config := s.setupTestWatchPeerRelationUnit(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.watched0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: insert relation_unit for watched/0 (enter scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.watchedRelationUUID, config.watched0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: delete relation_unit for watched/0 (leave scope) => no event
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.watched0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: insert relation_unit for watched/1 (enter scope) => event with watched/1 uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.watchedRelationUUID, config.watched1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](domainrelation.EncodeUnitUUID(config.watched1UUID.String())),
		)
	})

	// Act: delete relation_unit for watched/1 (leave scope) => event with watched/1 uuid
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "DELETE FROM relation_unit WHERE unit_uuid = ?", config.watched1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](domainrelation.EncodeUnitUUID(config.watched1UUID.String())),
		)
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, initialEvents(config.initialAppUUID, config.initialUnitUUIDs))
}

func (s *watcherSuite) TestWatchRelationUnits(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")

	config := s.setupTestWatchRelationUnits(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelationUnits(c.Context(), config.relationUUID, config.watchedAppUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	relationUnitUUID := uuid.MustNewUUID().String()
	// Arrange: insert two relation units
	// Assert: change seen
	harness.AddTest(c, func(c *tc.C) {
		s.arrange(c, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?,?,?),
       (?,?,?)`,
			relationUnitUUID, config.watchedRelationEndpointUUID, config.watched0UUID,
			uuid.MustNewUUID().String(), config.watchedRelationEndpointUUID, config.watched1UUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Act: update the unit settings hash.
	// Assert: change seen
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			relationUnitUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Act: add relation unit for not watch endpoint
	// Assert: no change
	ignoredRelationUnitUUID := uuid.MustNewUUID().String()
	harness.AddTest(c, func(c *tc.C) {
		s.arrange(c, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?,?,?)`,
			ignoredRelationUnitUUID, config.otherRelationEndpointUUID, config.other0UUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// Act: update the unit settings hash of unwatched endpoint.
	// Assert: change seen
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			ignoredRelationUnitUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// Act: update the application settings hash.
	// Assert: change seen
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256) VALUES (?, 'hash')",
			config.watchedRelationEndpointUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, struct{}{})
}

func (s *watcherSuite) TestWatchRelationUnitsInitial(c *tc.C) {
	// Arrange:
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")

	config := s.setupTestWatchRelationUnits(c)

	svc := s.setupService(c, factory)

	// Ensure that if we start the watcher after the relation units are created,
	// we still get the events for them.
	relationUnitUUID := uuid.MustNewUUID().String()
	s.arrange(c, `
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?,?,?),
       (?,?,?)`,
		relationUnitUUID, config.watchedRelationEndpointUUID, config.watched0UUID,
		uuid.MustNewUUID().String(), config.watchedRelationEndpointUUID, config.watched1UUID)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := svc.WatchRelationUnits(c.Context(), config.relationUUID, config.watchedAppUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: update the unit settings hash.
	// Assert: change seen
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			relationUnitUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Act: run test harness.
	// Assert: initial events are related units
	harness.Run(c, struct{}{})
}

type testWatchRelationUnits struct {
	relationUUID                relation.UUID
	watchedAppUUID              coreapplication.UUID
	watchedRelationEndpointUUID string
	watched0UUID, watched1UUID  string
	otherRelationEndpointUUID   string
	other0UUID                  string
}

func (s *watcherSuite) setupTestWatchRelationUnits(c *tc.C) testWatchRelationUnits {
	watchedUnit1 := "watched/0"
	relationUUID := relationtesting.GenRelationUUID(c)
	charmUUID := charmtesting.GenCharmID(c)
	watchedAppUUID := tc.Must(c, coreapplication.NewUUID)
	otherAppUUID := tc.Must(c, coreapplication.NewUUID)
	watched0UUID := unittesting.GenUnitUUID(c)
	watched1UUID := unittesting.GenUnitUUID(c)
	other0UUID := unittesting.GenUnitUUID(c)
	charmRelationProviderUUID := uuid.MustNewUUID()
	charmRelationRequiresUUID := uuid.MustNewUUID()
	watchedEndpointUUID := uuid.MustNewUUID()
	otherEndpointUUID := uuid.MustNewUUID()
	watchedRelationEndpointUUID := relationtesting.GenEndpointUUID(c)
	otherRelationEndpointUUID := relationtesting.GenEndpointUUID(c)
	s.addCharm(c, charmUUID, "whatever")
	s.addCharmRelation(c, charmUUID, charmRelationProviderUUID, 0)
	s.addCharmRelation(c, charmUUID, charmRelationRequiresUUID, 1)
	s.addApplication(c, charmUUID, watchedAppUUID, "watched")
	s.addApplication(c, charmUUID, otherAppUUID, "other")
	s.addUnit(c, watched0UUID, coreunit.Name(watchedUnit1), watchedAppUUID, charmUUID)
	s.addUnit(c, watched1UUID, "watched/1", watchedAppUUID, charmUUID)
	s.addUnit(c, other0UUID, "other/0", otherAppUUID, charmUUID)
	s.addApplicationEndpoint(c, watchedEndpointUUID, watchedAppUUID, charmRelationProviderUUID)
	s.addApplicationEndpoint(c, otherEndpointUUID, otherAppUUID, charmRelationRequiresUUID)
	s.addRelation(c, relationUUID)
	s.addRelationEndpoint(c, watchedRelationEndpointUUID, relationUUID, watchedEndpointUUID)
	s.addRelationEndpoint(c, otherRelationEndpointUUID, relationUUID, otherEndpointUUID)

	return testWatchRelationUnits{
		relationUUID:                relationUUID,
		watchedAppUUID:              watchedAppUUID,
		watchedRelationEndpointUUID: watchedRelationEndpointUUID.String(),
		watched0UUID:                watched0UUID.String(),
		watched1UUID:                watched1UUID.String(),
		otherRelationEndpointUUID:   otherRelationEndpointUUID.String(),
		other0UUID:                  other0UUID.String(),
	}
}

type testWatchRelationUnit struct {
	watchedUnit0                           coreunit.Name
	relationUUID                           relation.UUID
	other0UUID, other1UUID                 coreunit.UUID
	watched0UUID, watched1UUID             coreunit.UUID
	otherRelationUUID, watchedRelationUUID relation.EndpointUUID
	otherUUID                              coreapplication.UUID

	initialAppUUID   coreapplication.UUID
	initialUnitUUIDs []coreunit.UUID
}

func (s *watcherSuite) setupTestWatchRelationUnit(c *tc.C) testWatchRelationUnit {
	// Arrange:
	// - 2 apps linked through a relation
	//   - watched/0: we will create a watcher on this unit
	//   - watched/1: second unit on the same app, required to verify watcher
	//                behavior, which shouldn't return any events for it.
	//   - other/0: first unit on the second app.
	//   - other/1: second unit on the second app.
	config := testWatchRelationUnit{}
	config.watchedUnit0 = "watched/0"
	config.relationUUID = relationtesting.GenRelationUUID(c)

	charmUUID := charmtesting.GenCharmID(c)
	watchedUUID := tc.Must(c, coreapplication.NewUUID)
	config.otherUUID = tc.Must(c, coreapplication.NewUUID)
	config.watched0UUID = unittesting.GenUnitUUID(c)
	config.watched1UUID = unittesting.GenUnitUUID(c)
	config.other0UUID = unittesting.GenUnitUUID(c)
	config.other1UUID = unittesting.GenUnitUUID(c)
	charmRelationProviderUUID := uuid.MustNewUUID()
	charmRelationRequiresUUID := uuid.MustNewUUID()
	watchedEndpointUUID := uuid.MustNewUUID()
	otherEndpointUUID := uuid.MustNewUUID()
	config.watchedRelationUUID = relationtesting.GenEndpointUUID(c)
	config.otherRelationUUID = relationtesting.GenEndpointUUID(c)
	s.addCharm(c, charmUUID, "whatever")
	s.addCharmRelation(c, charmUUID, charmRelationProviderUUID, 0)
	s.addCharmRelation(c, charmUUID, charmRelationRequiresUUID, 1)
	s.addApplication(c, charmUUID, watchedUUID, "watched")
	s.addApplication(c, charmUUID, config.otherUUID, "other")
	s.addUnit(c, config.watched0UUID, config.watchedUnit0, watchedUUID, charmUUID)
	s.addUnit(c, config.watched1UUID, "watched/1", watchedUUID, charmUUID)
	s.addUnit(c, config.other0UUID, "other/0", config.otherUUID, charmUUID)
	s.addUnit(c, config.other1UUID, "other/1", config.otherUUID, charmUUID)
	s.addApplicationEndpoint(c, watchedEndpointUUID, watchedUUID, charmRelationProviderUUID)
	s.addApplicationEndpoint(c, otherEndpointUUID, config.otherUUID, charmRelationRequiresUUID)
	s.addRelation(c, config.relationUUID)
	s.addRelationEndpoint(c, config.watchedRelationUUID, config.relationUUID, watchedEndpointUUID)
	s.addRelationEndpoint(c, config.otherRelationUUID, config.relationUUID, otherEndpointUUID)

	config.initialAppUUID = config.otherUUID
	config.initialUnitUUIDs = []coreunit.UUID{config.other0UUID, config.other1UUID}
	slices.Sort(config.initialUnitUUIDs)

	return config
}

func (s *watcherSuite) setupTestWatchRelationUnitNoRemoteUnits(c *tc.C) testWatchRelationUnit {
	// Arrange:
	// - 2 apps linked through a relation.
	// - local app has units, remote app has no units.
	// - this validates app settings watch behavior without remote units.
	config := testWatchRelationUnit{}
	config.watchedUnit0 = "watched/0"
	config.relationUUID = relationtesting.GenRelationUUID(c)

	charmUUID := charmtesting.GenCharmID(c)
	watchedUUID := tc.Must(c, coreapplication.NewUUID)
	config.otherUUID = tc.Must(c, coreapplication.NewUUID)
	config.watched0UUID = unittesting.GenUnitUUID(c)
	config.watched1UUID = unittesting.GenUnitUUID(c)
	charmRelationProviderUUID := uuid.MustNewUUID()
	charmRelationRequiresUUID := uuid.MustNewUUID()
	watchedEndpointUUID := uuid.MustNewUUID()
	otherEndpointUUID := uuid.MustNewUUID()
	config.watchedRelationUUID = relationtesting.GenEndpointUUID(c)
	config.otherRelationUUID = relationtesting.GenEndpointUUID(c)
	s.addCharm(c, charmUUID, "whatever")
	s.addCharmRelation(c, charmUUID, charmRelationProviderUUID, 0)
	s.addCharmRelation(c, charmUUID, charmRelationRequiresUUID, 1)
	s.addApplication(c, charmUUID, watchedUUID, "watched")
	s.addApplication(c, charmUUID, config.otherUUID, "other")
	s.addUnit(c, config.watched0UUID, config.watchedUnit0, watchedUUID, charmUUID)
	s.addUnit(c, config.watched1UUID, "watched/1", watchedUUID, charmUUID)
	s.addApplicationEndpoint(c, watchedEndpointUUID, watchedUUID, charmRelationProviderUUID)
	s.addApplicationEndpoint(c, otherEndpointUUID, config.otherUUID, charmRelationRequiresUUID)
	s.addRelation(c, config.relationUUID)
	s.addRelationEndpoint(c, config.watchedRelationUUID, config.relationUUID, watchedEndpointUUID)
	s.addRelationEndpoint(c, config.otherRelationUUID, config.relationUUID, otherEndpointUUID)

	config.initialAppUUID = config.otherUUID
	config.initialUnitUUIDs = nil
	return config
}

type testWatchPeerRelationUnit struct {
	watchedUnit0               coreunit.Name
	relationUUID               relation.UUID
	watched0UUID, watched1UUID coreunit.UUID
	watchedRelationUUID        relation.EndpointUUID
	watchedUUID                coreapplication.UUID

	initialAppUUID   coreapplication.UUID
	initialUnitUUIDs []coreunit.UUID
}

func (s *watcherSuite) setupTestWatchPeerRelationUnit(c *tc.C) testWatchPeerRelationUnit {
	// Arrange:
	// - 2 apps linked through a relation
	//   - watched/0 : we will create a watcher on this unit
	//   - watched/1 : second unit on the same app, required to verify watcher behavior
	config := testWatchPeerRelationUnit{}
	config.watchedUnit0 = "watched/0"
	config.relationUUID = relationtesting.GenRelationUUID(c)

	charmUUID := charmtesting.GenCharmID(c)
	config.watchedUUID = tc.Must(c, coreapplication.NewUUID)
	config.watched0UUID = unittesting.GenUnitUUID(c)
	config.watched1UUID = unittesting.GenUnitUUID(c)
	charmRelationPeerUUID := uuid.MustNewUUID()
	watchedEndpointUUID := uuid.MustNewUUID()
	config.watchedRelationUUID = relationtesting.GenEndpointUUID(c)
	s.addCharm(c, charmUUID, "whatever")
	s.addCharmRelation(c, charmUUID, charmRelationPeerUUID, 2)
	s.addApplication(c, charmUUID, config.watchedUUID, "watched")
	s.addUnit(c, config.watched0UUID, config.watchedUnit0, config.watchedUUID, charmUUID)
	s.addUnit(c, config.watched1UUID, "watched/1", config.watchedUUID, charmUUID)
	s.addApplicationEndpoint(c, watchedEndpointUUID, config.watchedUUID, charmRelationPeerUUID)
	s.addRelation(c, config.relationUUID)
	s.addRelationEndpoint(c, config.watchedRelationUUID, config.relationUUID, watchedEndpointUUID)

	config.initialAppUUID = config.watchedUUID
	config.initialUnitUUIDs = []coreunit.UUID{config.watched1UUID}

	return config
}

func (s *watcherSuite) setupService(c *tc.C, factory domain.WatchableDBFactory) *service.WatchableService {
	modelDB := func(ctx context.Context) (database.TxnRunner, error) {
		return s.ModelTxnRunner(), nil
	}

	return service.NewWatchableService(
		state.NewState(modelDB, clock.WallClock, loggertesting.WrapCheckLog(c), nil),
		nil,
		domain.NewWatcherFactory(factory, loggertesting.WrapCheckLog(c)),
		domaintesting.NoopLeaderEnsurer(),
		nil,
		loggertesting.WrapCheckLog(c),
	)
}

// setCharmSubordinate updates the charm's metadata to mark it as subordinate,
// or inserts it if not present in the database.
func (s *watcherSuite) setCharmSubordinate(c *tc.C, charmUUID corecharm.ID, subordinate bool) {
	s.arrange(c, `
INSERT INTO charm_metadata (charm_uuid, name, subordinate)
VALUES (?,?,true)
ON CONFLICT DO UPDATE SET subordinate = ?
`, charmUUID, charmUUID, subordinate)
}

// setUnitSubordinate sets unit 1 to be a subordinate of unit 2.
func (s *watcherSuite) setUnitSubordinate(c *tc.C, subordinate, principal coreunit.UUID) {
	s.arrange(c, `
INSERT INTO unit_principal (unit_uuid, principal_uuid)
VALUES (?,?)
`, subordinate, principal)
}

// addApplication adds a new application to the database with the specified UUID
// and name.
func (s *watcherSuite) addApplication(c *tc.C, charmUUID corecharm.ID, appUUID coreapplication.UUID, appName string) {
	s.arrange(c, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) 
VALUES (?, ?, ?, ?, ?)
`, appUUID, appName, 0 /* alive */, charmUUID, network.AlphaSpaceId)
}

// addApplicationEndpoint inserts a new application endpoint into the database
// with the specified UUIDs and relation data.
func (s *watcherSuite) addApplicationEndpoint(c *tc.C, applicationEndpointUUID uuid.UUID, applicationUUID coreapplication.UUID, charmRelationUUID uuid.UUID) {
	s.arrange(c, `
INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid,space_uuid)
VALUES (?, ?, ?, ?)
`, applicationEndpointUUID.String(), applicationUUID, charmRelationUUID.String(), network.AlphaSpaceId)
}

// addCharm inserts a new charm into the database with a predefined UUID,
// reference name, and architecture ID.
func (s *watcherSuite) addCharm(c *tc.C, charmUUID corecharm.ID, charmName string) {
	s.arrange(c, `
INSERT INTO charm (uuid, reference_name, architecture_id) 
VALUES (?, ?, 0)
`, charmUUID, charmName)
}

// addCharmRelation inserts a new charm relation into the database with the
// given UUID and predefined attributes.
func (s *watcherSuite) addCharmRelation(c *tc.C, charmUUID corecharm.ID, charmRelationUUID uuid.UUID, roleID int) {
	s.addCharmRelationWithScope(c, charmUUID, charmRelationUUID, roleID, 0)
}

// addCharmRelationWithScope inserts a new charm relation into the database
// with the given UUID, role and scope (0: global, 1: container).
func (s *watcherSuite) addCharmRelationWithScope(c *tc.C, charmUUID corecharm.ID, charmRelationUUID uuid.UUID, roleID int, scopeID int) {
	name := fmt.Sprintf("fake-%d", roleID)
	s.arrange(c, `
INSERT INTO charm_relation (uuid, charm_uuid, scope_id, role_id, name)
VALUES (?, ?, ?,?, ?)
`, charmRelationUUID.String(), charmUUID, scopeID, roleID, name)
}

// addRelation inserts a new relation into the database with the given UUID and
// default relation and life IDs.
func (s *watcherSuite) addRelation(c *tc.C, relationUUID relation.UUID) {
	s.arrange(c, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?,0,?, 0)
`, relationUUID, s.relationCount)
	s.relationCount++
}

// addRelationEndpoint inserts a relation endpoint into the database using the
// provided UUIDs for relation and endpoint.
func (s *watcherSuite) addRelationEndpoint(
	c *tc.C, relationEndpointUUID relation.EndpointUUID, relationUUID relation.UUID, applicationEndpointUUID uuid.UUID,
) {
	s.arrange(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?,?,?)
`, relationEndpointUUID, relationUUID, applicationEndpointUUID.String())
}

// addRelationStatus inserts a relation_status row into the database using the
// provided UUID for relation and status id.
func (s *watcherSuite) addRelationStatus(c *tc.C, relationUUID relation.UUID, status_id int) {
	s.arrange(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id, updated_at)
VALUES (?,?,?)
`, relationUUID, status_id, time.Now())
}

// addUnit adds a new unit to the specified application in the database with
// the given UUID and name.
func (s *watcherSuite) addUnit(
	c *tc.C,
	unitUUID coreunit.UUID,
	unitName coreunit.Name,
	appUUID coreapplication.UUID,
	charmUUID corecharm.ID,
) {
	fakeNetNodeUUID := "fake-net-node-uuid"
	s.arrange(c, `
INSERT INTO net_node (uuid) 
VALUES (?)
ON CONFLICT DO NOTHING
`, fakeNetNodeUUID)

	s.arrange(c, `
INSERT INTO unit (uuid, name, life_id, application_uuid, charm_uuid, net_node_uuid)
VALUES (?, ?, ?, ?, ?, ?)
`, unitUUID, unitName, 0 /* alive */, appUUID, charmUUID, fakeNetNodeUUID)
}

// query is dedicated to build up the initial state of the db during a test
func (s *watcherSuite) arrange(c *tc.C, query string, args ...any) {
	s.query(c, func(err error) tc.CommentInterface {
		return tc.Commentf("(Arrange) failed to populate DB: %v",
			errors.ErrorStack(err))
	}, query, args...)
}

// act is dedicated to update the db during the test, as an action
func (s *watcherSuite) act(c *tc.C, query string, args ...any) {
	s.query(c, func(err error) tc.CommentInterface {
		return tc.Commentf("(Act) failed to update DB: %v",
			errors.ErrorStack(err))
	}, query, args...)
}

// query executes a database query within a standard transaction. If something
// goes wrong, the assertion allows to define a specific error as comment
// interface.
func (s *watcherSuite) query(c *tc.C, comment func(error) tc.CommentInterface, query string, args ...any) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return errors.Errorf("%w: query: %s (args: %s)", err, query, args)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil, comment(err))
}

func initialEvents(appUUID coreapplication.UUID, initialEvents []coreunit.UUID) []string {
	units := transform.Slice(initialEvents, func(uuid coreunit.UUID) string {
		return domainrelation.EncodeUnitUUID(uuid.String())
	})
	return append([]string{domainrelation.EncodeApplicationUUID(appUUID.String())}, units...)
}

// TestWatchRelatedUnitsContainerScopedSubordinateView is a regression test
// for: https://github.com/juju/juju/issues/23742
// It verifies that on a container-scoped relation, a subordinate unit only
// sees the principal unit it is co-located with, and not the principal units
// running on other machines.
func (s *watcherSuite) TestWatchRelatedUnitsContainerScopedSubordinateView(c *tc.C) {
	// Arrange: a container-scoped relation between a principal application
	// with two units and a subordinate application with one unit per
	// principal unit. The watcher is created for subordinate/1.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")
	config := s.setupTestWatchContainerScopedRelationUnit(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.subordinate1UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	var principal0RelUnitUUID, principal1RelUnitUUID relation.UnitUUID

	// Act: principal/0 (not co-located) enters scope => no event.
	harness.AddTest(c, func(c *tc.C) {
		principal0RelUnitUUID = relationtesting.GenRelationUnitUUID(c)
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			principal0RelUnitUUID, config.principalRelEndpointUUID, config.principal0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: settings change for a principal unit that is not co-located =>
	// no event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			principal0RelUnitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: the co-located principal unit enters scope => event with its
	// unit UUID.
	harness.AddTest(c, func(c *tc.C) {
		principal1RelUnitUUID = relationtesting.GenRelationUnitUUID(c)
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			principal1RelUnitUUID, config.principalRelEndpointUUID, config.principal1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.principal1UUID.String())),
		)
	})

	// Act: settings change for the co-located principal unit => event with
	// its unit UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256) VALUES (?, 'hash')",
			principal1RelUnitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.principal1UUID.String())),
		)
	})

	// Act: the other subordinate unit (same side of the relation) enters
	// scope => no event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.subordinateRelEndpointUUID, config.subordinate0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: the co-located principal unit leaves scope => event with its
	// unit UUID. The settings hash row must go away in the same
	// transaction, both for referential integrity and so that the change
	// stream coalesces the deletions into a single event.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"DELETE FROM relation_unit_settings_hash WHERE relation_unit_uuid = ?",
				principal1RelUnitUUID); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM relation_unit WHERE uuid = ?",
				principal1RelUnitUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.principal1UUID.String())),
		)
	})

	// Act: a principal unit that is not co-located leaves scope => no
	// event: a unit the watching unit never saw cannot visibly depart.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx,
				"DELETE FROM relation_unit_settings_hash WHERE relation_unit_uuid = ?",
				principal0RelUnitUUID); err != nil {
				return errors.Capture(err)
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM relation_unit WHERE uuid = ?",
				principal0RelUnitUUID); err != nil {
				return errors.Capture(err)
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: run test harness.
	// Assert: the initial event only holds the remote application and the
	// co-located principal unit.
	harness.Run(c, initialEvents(config.principalAppUUID, []coreunit.UUID{config.principal1UUID}))
}

// TestWatchRelatedUnitsContainerScopedPrincipalView is a regression test
// for: https://github.com/juju/juju/issues/23742
// It verifies that on a container-scoped relation, a principal unit only
// sees its own subordinate units, and not the subordinate units co-located
// with other principal units.
func (s *watcherSuite) TestWatchRelatedUnitsContainerScopedPrincipalView(c *tc.C) {
	// Arrange: a container-scoped relation between a principal application
	// with two units and a subordinate application with one unit per
	// principal unit. The watcher is created for principal/0.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "relation_unit_settings_hash")
	config := s.setupTestWatchContainerScopedRelationUnit(c)

	svc := s.setupService(c, factory)
	watcher, err := svc.WatchRelatedUnits(c.Context(), config.principal0UUID, config.relationUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Act: subordinate/1 (co-located with principal/1) enters scope => no
	// event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.subordinateRelEndpointUUID, config.subordinate1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: subordinate/0 (co-located with the watching principal) enters
	// scope => event with its unit UUID.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.subordinateRelEndpointUUID, config.subordinate0UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(domainrelation.EncodeUnitUUID(config.subordinate0UUID.String())),
		)
	})

	// Act: the other principal unit (same side of the relation) enters
	// scope => no event.
	harness.AddTest(c, func(c *tc.C) {
		s.act(c, "INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			relationtesting.GenRelationUnitUUID(c), config.principalRelEndpointUUID, config.principal1UUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Act: run test harness.
	// Assert: the initial event only holds the remote application and the
	// co-located subordinate unit.
	harness.Run(c, initialEvents(config.subordinateAppUUID, []coreunit.UUID{config.subordinate0UUID}))
}

type testWatchContainerScopedRelationUnit struct {
	relationUUID                       relation.UUID
	principalAppUUID                   coreapplication.UUID
	subordinateAppUUID                 coreapplication.UUID
	principalRelEndpointUUID           string
	subordinateRelEndpointUUID         string
	principal0UUID, principal1UUID     coreunit.UUID
	subordinate0UUID, subordinate1UUID coreunit.UUID
}

// setupTestWatchContainerScopedRelationUnit arranges:
//   - a principal application with two units,
//   - a subordinate application with one unit per principal unit,
//   - both linked by a container-scoped relation.
//
// No unit has entered the relation scope yet.
func (s *watcherSuite) setupTestWatchContainerScopedRelationUnit(c *tc.C) testWatchContainerScopedRelationUnit {
	config := testWatchContainerScopedRelationUnit{}
	config.relationUUID = relationtesting.GenRelationUUID(c)

	charmUUID := charmtesting.GenCharmID(c)
	subordinateCharmUUID := charmtesting.GenCharmID(c)
	config.principalAppUUID = tc.Must(c, coreapplication.NewUUID)
	config.subordinateAppUUID = tc.Must(c, coreapplication.NewUUID)
	config.principal0UUID = unittesting.GenUnitUUID(c)
	config.principal1UUID = unittesting.GenUnitUUID(c)
	config.subordinate0UUID = unittesting.GenUnitUUID(c)
	config.subordinate1UUID = unittesting.GenUnitUUID(c)

	charmRelationProvidesUUID := uuid.MustNewUUID()
	charmRelationRequiresUUID := uuid.MustNewUUID()
	principalEndpointUUID := uuid.MustNewUUID()
	subordinateEndpointUUID := uuid.MustNewUUID()
	principalRelEndpointUUID := relationtesting.GenEndpointUUID(c)
	subordinateRelEndpointUUID := relationtesting.GenEndpointUUID(c)

	s.addCharm(c, charmUUID, "principal")
	s.addCharmRelation(c, charmUUID, charmRelationProvidesUUID, 0)
	s.addCharm(c, subordinateCharmUUID, "subordinate")
	s.setCharmSubordinate(c, subordinateCharmUUID, true)
	// The subordinate's endpoint is container-scoped, which is what makes
	// the relation between the two applications container-scoped.
	s.addCharmRelationWithScope(c, subordinateCharmUUID, charmRelationRequiresUUID, 1, 1)
	s.addApplication(c, charmUUID, config.principalAppUUID, "principal")
	s.addApplication(c, subordinateCharmUUID, config.subordinateAppUUID, "subordinate")
	s.addUnit(c, config.principal0UUID, "principal/0", config.principalAppUUID, charmUUID)
	s.addUnit(c, config.principal1UUID, "principal/1", config.principalAppUUID, charmUUID)
	s.addUnit(c, config.subordinate0UUID, "subordinate/0", config.subordinateAppUUID, subordinateCharmUUID)
	s.addUnit(c, config.subordinate1UUID, "subordinate/1", config.subordinateAppUUID, subordinateCharmUUID)
	s.setUnitSubordinate(c, config.subordinate0UUID, config.principal0UUID)
	s.setUnitSubordinate(c, config.subordinate1UUID, config.principal1UUID)
	s.addApplicationEndpoint(c, principalEndpointUUID, config.principalAppUUID, charmRelationProvidesUUID)
	s.addApplicationEndpoint(c, subordinateEndpointUUID, config.subordinateAppUUID, charmRelationRequiresUUID)

	// A relation is container-scoped when either of its endpoints is, which
	// is recorded on the relation itself (scope_id 1).
	s.arrange(c, `
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?,0,?,1)
`, config.relationUUID, s.relationCount)
	s.relationCount++
	s.addRelationEndpoint(c, principalRelEndpointUUID, config.relationUUID, principalEndpointUUID)
	s.addRelationEndpoint(c, subordinateRelEndpointUUID, config.relationUUID, subordinateEndpointUUID)

	config.principalRelEndpointUUID = principalRelEndpointUUID.String()
	config.subordinateRelEndpointUUID = subordinateRelEndpointUUID.String()

	return config
}

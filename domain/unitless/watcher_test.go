// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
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

func (s *watcherSuite) insertCharm(c *tc.C, kind charmKind) corecharm.ID {
	charmID := tc.Must(c, corecharm.NewID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO charm (uuid, reference_name, architecture_id)
VALUES ($1, $2, 0);
`, charmID.String(), charmID.String())
		if err != nil || kind == regularCharm {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_scriptlet (charm_uuid, path, content)
VALUES ($1, 'hook.star', 'def init(): pass');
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
VALUES ($1, $2, 0, $3, '656b4a82-e28c-53d6-a014-f0dd53417eb6');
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
SET life_id = $1
WHERE uuid = $2;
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
UPDATE application SET charm_uuid = $1 WHERE uuid = $2;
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
VALUES ($1, $2)
ON CONFLICT(application_uuid) DO UPDATE SET sha256 = excluded.sha256;
`, applicationID.String(), hash)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

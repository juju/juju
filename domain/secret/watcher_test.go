// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secret_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	stdtesting "testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/model"
	coresecrets "github.com/juju/juju/core/secrets"
	corestorage "github.com/juju/juju/core/storage"
	coreunit "github.com/juju/juju/core/unit"
	unittesting "github.com/juju/juju/core/unit/testing"
	corewatcher "github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationservice "github.com/juju/juju/domain/application/service"
	applicationstorageservice "github.com/juju/juju/domain/application/service/storage"
	applicationstate "github.com/juju/juju/domain/application/state"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/secret"
	"github.com/juju/juju/domain/secret/service"
	"github.com/juju/juju/domain/secret/state"
	domaintesting "github.com/juju/juju/domain/testing"
	"github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalstorage "github.com/juju/juju/internal/storage"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

type watcherSuite struct {
	testing.ModelSuite
}

func TestWatcherSuite(t *stdtesting.T) {
	tc.Run(t, &watcherSuite{})
}

func (s *watcherSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES (?, ?, 'test', 'prod', 'iaas', 'fluffy', 'ec2')
		`, s.ModelUUID(), coretesting.ControllerTag.Id())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) TestWatchObsoleteForAppsAndUnitsOwned(c *tc.C) {
	mysqlappUUID := s.setupUnits(c, "mysql")
	wikiappUUID := s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	mysqlUnitUUID, err := st.GetUnitUUIDsForNames(c.Context(), []string{"mysql/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(mysqlUnitUUID, tc.HasLen, 1)

	wikiUnitUUID, err := st.GetUnitUUIDsForNames(c.Context(), []string{"mediawiki/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(wikiUnitUUID, tc.HasLen, 1)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI(), coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]
	uri3 := uris[2]
	uri4 := uris[3]

	// Create an initial secret to ensure it is not picked up
	// when the watcher is created.
	sp := secret.UpsertSecretParams{
		Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
		CreateTime: time.Now(),
		UpdateTime: time.Now(),
	}
	sp.RevisionUUID = new(uuid.MustNewUUID().String())
	err = st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlappUUID), sp)
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchObsoleteSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mysql/0",
		},

		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mediawiki",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mediawiki/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri2, coreunit.UUID(mysqlUnitUUID[0]), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmApplicationSecret(ctx, 1, uri3, coreapplication.UUID(wikiappUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri4, coreunit.UUID(wikiUnitUUID[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// We create a new revision 2, then the old revision 1 of each secret should become obsolete.
	checkObsoleteSecretEvent(c, st, harness, uri1, new(1))
	checkObsoleteSecretEvent(c, st, harness, uri2, new(1))
	checkObsoleteSecretEvent(c, st, harness, uri3, new(1))
	checkObsoleteSecretEvent(c, st, harness, uri4, new(1))

	//  We create a new revision 3, then the old revision 2 of each secret should become obsolete.
	checkObsoleteSecretEvent(c, st, harness, uri1, new(2))
	checkObsoleteSecretEvent(c, st, harness, uri2, new(2))
	checkObsoleteSecretEvent(c, st, harness, uri3, new(2))

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchObsoleteForAppsOwned(c *tc.C) {
	mysqlAppUUID := s.setupUnits(c, "mysql")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	mysqlUnitUUID, err := st.GetUnitUUIDsForNames(c.Context(), []string{"mysql/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(mysqlUnitUUID, tc.HasLen, 1)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchObsoleteSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlAppUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri2, coreunit.UUID(mysqlUnitUUID[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// We create a new revision 2, then the old revision 1 of each secret should become obsolete.
	// We watch for the application owned secrets, so the unit owned secret uri2 should not be included.
	checkObsoleteSecretEvent(c, st, harness, uri1, new(1))
	checkObsoleteSecretEvent(c, st, harness, uri2, nil)

	// We create a new revision 3, then the old revision 2 of each secret should become obsolete.
	// We watch for the application owned secrets, so the unit owned secret uri2 should not be included.
	checkObsoleteSecretEvent(c, st, harness, uri1, new(2))
	checkObsoleteSecretEvent(c, st, harness, uri2, nil)

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchObsoleteForUnitsOwned(c *tc.C) {
	mysqlAppUUID := s.setupUnits(c, "mysql")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	mysqlUnitUUID, err := st.GetUnitUUIDsForNames(c.Context(), []string{"mysql/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(mysqlUnitUUID, tc.HasLen, 1)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchObsoleteSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mysql/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlAppUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri2, coreunit.UUID(mysqlUnitUUID[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// We create a new revision 2, then the old revision 1 of each secret should become obsolete.
	// We watch for the unit owned secrets, so the application owned secret uri1 should not be included.
	checkObsoleteSecretEvent(c, st, harness, uri1, nil)
	checkObsoleteSecretEvent(c, st, harness, uri2, new(1))

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchObsoleteUserSecretsToPrune(c *tc.C) {
	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	data := coresecrets.SecretData{"foo": "bar", "hello": "world"}
	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]
	c.Logf("uri1: %v, uri2: %v", uri1, uri2)

	w, err := svc.WatchObsoleteUserSecretsToPrune(ctx)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		err := st.CreateUserSecret(ctx, 1, uri1, secret.UpsertSecretParams{
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
			Data:         data,
			RevisionUUID: new(uuid.MustNewUUID().String()),
		})
		c.Assert(err, tc.ErrorIsNil)
		err = st.CreateUserSecret(ctx, 1, uri2, secret.UpsertSecretParams{
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
			Data:         data,
			AutoPrune:    new(true),
			RevisionUUID: new(uuid.MustNewUUID().String()),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// We create a new revision 2, then the old revision 1 of uri1 should become obsolete.
	// There is no event has been fired because the auto prune is not turned on for uri1.
	checkObsoleteUserSecretToPruneEvent(c, st, harness, uri1, 0)

	// We create a new revision 2, then the old revision 1 of uri2 should become obsolete.
	// An event is fired because the auto prune is turned on for uri2.
	checkObsoleteUserSecretToPruneEvent(c, st, harness, uri2, 2)

	harness.AddTest(c, func(c *tc.C) {
		err = st.UpdateSecret(c.Context(), uri1, secret.UpsertSecretParams{
			AutoPrune:  new(true),
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.Run(c, struct{}{})

	// Pretend that the agent restarted and the watcher is re-created.
	w1, err := svc.WatchObsoleteUserSecretsToPrune(ctx)
	c.Assert(err, tc.IsNil)
	c.Assert(w1, tc.NotNil)
	defer watchertest.CleanKill(c, w1)

	harness1 := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w1))
	harness1.AddTest(c, func(c *tc.C) {}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	harness1.Run(c, struct{}{})
}

func (s *watcherSuite) TestWatchDeletedForAppOwnedSecret(c *tc.C) {
	mysqlUUID := s.setupUnits(c, "mysql")
	s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]
	uri3 := uris[2]

	// Create an initial secret to ensure it is not picked up
	// when the watcher is created.
	sp := secret.UpsertSecretParams{
		Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
		CreateTime: time.Now(),
		UpdateTime: time.Now(),
	}
	sp.RevisionUUID = new(uuid.MustNewUUID().String())
	err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlUUID), sp)
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchDeletedSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	unitUUIDs, err := st.GetUnitUUIDsForNames(ctx, []string{"mysql/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		// Create another app owned secret with an extra revision.
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmApplicationSecret(ctx, 1, uri2, coreapplication.UUID(mysqlUUID), sp)
		c.Assert(err, tc.ErrorIsNil)
		createNewRevision(c, st, uri2)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri3, coreunit.UUID(unitUUIDs[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the application owned secret.
		s.deleteSecretForWatcher(c, uri1, nil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri1.ID,
			),
		)
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete an application owned revision.
		s.deleteSecretForWatcher(c, uri2, []int{1})
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri2.ID + "/1",
			),
		)
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the unit owned secret.
		s.deleteSecretForWatcher(c, uri3, nil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchDeletedSecretRemovesRevisionFromChangeSet(c *tc.C) {
	appUUID := s.setupUnits(c, "mysql")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchDeletedSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(appUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		// Create another app owned secret with a few extra revisions.
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmApplicationSecret(ctx, 1, uri2, coreapplication.UUID(appUUID), sp)
		c.Assert(err, tc.ErrorIsNil)
		createNewRevision(c, st, uri2)
		createNewRevision(c, st, uri2)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the application owned secret.
		s.deleteSecretForWatcher(c, uri1, nil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri1.ID,
			),
		)
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete few application owned revisions.
		s.deleteSecretForWatcher(c, uri2, []int{1, 3})
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri2.ID+"/1",
				uri2.ID+"/3",
			),
		)
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the extra revision of the above secret
		s.deleteSecretForWatcher(c, uri2, []int{2})
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				// the latest revision has been removed, so the whole secret is
				// reported in event
				uri2.ID,
			),
		)
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchDeletedForUnitsOwnedSecret(c *tc.C) {
	mysqlUUID := s.setupUnits(c, "mysql")
	s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchDeletedSecrets(ctx,
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mysql/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	unitUUIDs, err := st.GetUnitUUIDsForNames(ctx, []string{"mysql/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}
		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri2, coreunit.UUID(unitUUIDs[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the application owned secret.
		s.deleteSecretForWatcher(c, uri1, nil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Delete the unit owned secret.
		s.deleteSecretForWatcher(c, uri2, nil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri2.ID,
			),
		)
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchConsumedSecretsChanges(c *tc.C) {
	mysqlUUID := s.setupUnits(c, "mysql")
	s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	saveConsumer := func(uri *coresecrets.URI, revision int, consumerID string) {
		consumer := coresecrets.SecretConsumerMetadata{
			CurrentRevision: revision,
		}
		unitName := unittesting.GenNewName(c, consumerID)
		err := st.SaveSecretConsumer(ctx, uri, unitName, consumer)
		c.Assert(err, tc.ErrorIsNil)
	}

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchConsumedSecretsChanges(ctx, "mediawiki/0")
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmApplicationSecret(ctx, 1, uri2, coreapplication.UUID(mysqlUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		// The consumed revision 1 is the initial revision - will be ignored.
		saveConsumer(uri1, 1, "mediawiki/0")
		// The consumed revision 1 is the initial revision - will be ignored.
		saveConsumer(uri2, 1, "mediawiki/0")
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// We create a new revision 2, then the old revision 1 of each secret should become obsolete.
	// A consumed secret change event of uri1 should be fired.
	harness.AddTest(c, func(c *tc.C) {
		// create revision 2.
		createNewRevision(c, st, uri1)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri1.String(),
			),
		)
	})
	harness.Run(c, []string(nil))

	// Pretend that the agent restarted and the watcher is re-created.
	w1, err := svc.WatchConsumedSecretsChanges(ctx, "mediawiki/0")
	c.Assert(err, tc.IsNil)
	c.Assert(w1, tc.NotNil)
	defer watchertest.CleanKill(c, w1)

	harness1 := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w1))
	harness1.AddTest(c, func(c *tc.C) {
		// The consumed revision 2 is the updated current_revision.
		saveConsumer(uri1, 2, "mediawiki/0")
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})
	harness1.Run(c, []string{uri1.String()})
}

func (s *watcherSuite) updateRemoteSecretRevisionInConsumingModel(c *tc.C, uri *coresecrets.URI, latestRevision int, appUUID string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO secret (id) VALUES (?) ON CONFLICT(id) DO NOTHING`, uri.ID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO secret_reference (secret_id, latest_revision, owner_application_uuid, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT(secret_id) DO UPDATE SET
    latest_revision=excluded.latest_revision
`,
			uri.ID, latestRevision, appUUID, time.Now().UTC())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) TestWatchConsumedRemoteSecretsChanges(c *tc.C) {
	appUUID := s.setupUnits(c, "mediawiki")
	var unitUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT uuid FROM unit WHERE name = ?", "mediawiki/0").Scan(&unitUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	ctx := c.Context()
	svc, _ := s.setupServiceAndState(c)

	saveConsumer := func(uri *coresecrets.URI, revision int, consumerUUID string) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO secret (id) VALUES (?) ON CONFLICT(id) DO NOTHING`, uri.ID)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `
INSERT INTO secret_reference (secret_id, latest_revision, owner_application_uuid, updated_at) VALUES (?, ?, ?, ?)
ON CONFLICT(secret_id) DO UPDATE SET
    latest_revision=excluded.latest_revision
`, uri.ID, revision, appUUID, time.Now().UTC())
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `
INSERT INTO secret_unit_consumer(secret_id, unit_uuid, source_model_uuid, current_revision)
VALUES (?, ?, ?, ?)
ON CONFLICT(secret_id, unit_uuid) DO UPDATE SET
    label=excluded.label,
    current_revision=excluded.current_revision`,
				uri.ID, consumerUUID, uri.SourceUUID, revision)
			return err
		})
		c.Assert(err, tc.ErrorIsNil)
	}

	sourceModelUUID := uuid.MustNewUUID()
	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri1.SourceUUID = sourceModelUUID.String()

	uri2 := uris[1]
	uri2.SourceUUID = sourceModelUUID.String()

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchConsumedSecretsChanges(ctx, "mediawiki/0")
	c.Assert(err, tc.ErrorIsNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		// The consumed revision 1 is the initial revision - will be ignored.
		saveConsumer(uri1, 1, unitUUID)
		// The consumed revision 1 is the initial revision - will be ignored.
		saveConsumer(uri2, 1, unitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// We update the remote secret revision to 2.
	// A remote consumed secret change event of uri1 should be fired.
	harness.AddTest(c, func(c *tc.C) {
		s.updateRemoteSecretRevisionInConsumingModel(c, uri1, 2, appUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert(
				uri1.String(),
			),
		)
	})

	harness.Run(c, []string(nil))

	// Pretend that the agent restarted and the watcher is re-created.
	w1, err := svc.WatchConsumedSecretsChanges(ctx, "mediawiki/0")
	c.Assert(err, tc.ErrorIsNil)
	defer watchertest.CleanKill(c, w1)

	harness1 := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w1))
	harness1.AddTest(c, func(c *tc.C) {
		// The consumed revision 2 is the updated current_revision.
		saveConsumer(uri1, 2, unitUUID)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})
	harness1.Run(c, []string{uri1.String()})
}

func (s *watcherSuite) TestWatchSecretsRotationChanges(c *tc.C) {
	mysqlAppUUID := s.setupUnits(c, "mysql")
	s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	wikiUnitUUIDs, err := st.GetUnitUUIDsForNames(ctx, []string{"mediawiki/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(wikiUnitUUIDs, tc.HasLen, 1)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	uri1 := uris[0]
	uri2 := uris[1]

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchSecretsRotationChanges(c.Context(),
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mediawiki/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:       coresecrets.SecretData{"foo": "bar", "hello": "world"},
			CreateTime: time.Now(),
			UpdateTime: time.Now(),
		}

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err := st.CreateCharmApplicationSecret(ctx, 1, uri1, coreapplication.UUID(mysqlAppUUID), sp)
		c.Assert(err, tc.ErrorIsNil)

		sp.RevisionUUID = new(uuid.MustNewUUID().String())
		err = st.CreateCharmUnitSecret(ctx, 1, uri2, coreunit.UUID(wikiUnitUUIDs[0]), sp)
		c.Assert(err, tc.ErrorIsNil)
		createNewRevision(c, st, uri2)
	}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.AssertNoChange()
	})

	now := time.Now()
	harness.AddTest(c, func(c *tc.C) {
		err = st.SecretRotated(ctx, uri1, now.Add(1*time.Hour))
		c.Assert(err, tc.ErrorIsNil)
		err = st.SecretRotated(ctx, uri2, now.Add(2*time.Hour))
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.Check(
			watchertest.SecretTriggerSliceAssert(
				corewatcher.SecretTriggerChange{
					URI:             uri1,
					Revision:        1,
					NextTriggerTime: now.Add(1 * time.Hour),
				},
				corewatcher.SecretTriggerChange{
					URI:             uri2,
					Revision:        2,
					NextTriggerTime: now.Add(2 * time.Hour),
				},
			),
		)
	})

	harness.Run(c, []corewatcher.SecretTriggerChange(nil))

	// Pretend that the agent restarted and the watcher is re-created.
	w1, err := svc.WatchSecretsRotationChanges(c.Context(),
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mediawiki/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w1, tc.NotNil)
	defer watchertest.CleanKill(c, w1)

	harness1 := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w1))

	harness1.AddTest(c, func(c *tc.C) {}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.Check(
			watchertest.SecretTriggerSliceAssert(
				corewatcher.SecretTriggerChange{
					URI:             uri1,
					Revision:        1,
					NextTriggerTime: now.Add(1 * time.Hour),
				},
				corewatcher.SecretTriggerChange{
					URI:             uri2,
					Revision:        2,
					NextTriggerTime: now.Add(2 * time.Hour),
				},
			),
		)
	})

	harness1.Run(c, []corewatcher.SecretTriggerChange(nil))
}

func (s *watcherSuite) TestWatchSecretsRevisionExpiryChanges(c *tc.C) {
	mysqlAppUUID := s.setupUnits(c, "mysql")
	s.setupUnits(c, "mediawiki")

	ctx := c.Context()
	svc, st := s.setupServiceAndState(c)

	wikiUnitUUIDs, err := st.GetUnitUUIDsForNames(c.Context(), []string{"mediawiki/0"})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(wikiUnitUUIDs, tc.HasLen, 1)

	uris := []*coresecrets.URI{coresecrets.NewURI(), coresecrets.NewURI()}
	slices.SortFunc(uris, coresecrets.CompareURI)
	c.Logf("uri1: %v, uri2: %v", uris[0], uris[1])

	s.AssertChangeStreamIdle(c, "before watcher start")

	w, err := svc.WatchSecretRevisionsExpiryChanges(c.Context(),
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mediawiki/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w, tc.NotNil)
	defer watchertest.CleanKill(c, w)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w))
	harness.AddTest(c, func(c *tc.C) {
		err := st.CreateCharmUnitSecret(ctx, 1, uris[1], coreunit.UUID(wikiUnitUUIDs[0]), secret.UpsertSecretParams{
			Data:         coresecrets.SecretData{"foo": "bar", "hello": "world"},
			RevisionUUID: new(uuid.MustNewUUID().String()),
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.AssertNoChange()
	})

	now := time.Now()
	// The create and the update are performed in separate steps: writing
	// both in a single step can split the changes across multiple change
	// stream terms, and a watcher still delivering one term's results
	// cannot receive the next, which stops the stream from becoming idle
	// before the assertion runs.
	harness.AddTest(c, func(c *tc.C) {
		err = st.CreateCharmApplicationSecret(ctx, 1, uris[0], coreapplication.UUID(mysqlAppUUID), secret.UpsertSecretParams{
			Data:         coresecrets.SecretData{"foo": "bar", "hello": "world"},
			ExpireTime:   new(now.Add(1 * time.Hour)),
			RevisionUUID: new(uuid.MustNewUUID().String()),
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.Check(
			watchertest.SecretTriggerSliceAssert(
				corewatcher.SecretTriggerChange{
					URI:             uris[0],
					Revision:        1,
					NextTriggerTime: now.Add(1 * time.Hour),
				},
			),
		)
	})

	harness.AddTest(c, func(c *tc.C) {
		err = st.UpdateSecret(c.Context(), uris[1], secret.UpsertSecretParams{
			Data:         coresecrets.SecretData{"foo-new": "bar-new"},
			ExpireTime:   new(now.Add(2 * time.Hour)),
			RevisionUUID: new(uuid.MustNewUUID().String()),
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.Check(
			watchertest.SecretTriggerSliceAssert(
				corewatcher.SecretTriggerChange{
					URI:             uris[1],
					Revision:        2,
					NextTriggerTime: now.Add(2 * time.Hour),
				},
			),
		)
	})

	harness.Run(c, []corewatcher.SecretTriggerChange(nil))

	// Pretend that the agent restarted and the watcher is re-created.
	w1, err := svc.WatchSecretRevisionsExpiryChanges(c.Context(),
		secret.CharmSecretOwner{
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mysql",
		},
		secret.CharmSecretOwner{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mediawiki/0",
		},
	)
	c.Assert(err, tc.IsNil)
	c.Assert(w1, tc.NotNil)
	defer watchertest.CleanKill(c, w1)

	harness1 := watchertest.NewHarness(s, watchertest.NewWatcherC(c, w1))
	harness1.AddTest(c, func(c *tc.C) {}, func(w watchertest.WatcherC[[]corewatcher.SecretTriggerChange]) {
		w.Check(
			watchertest.SecretTriggerSliceAssert(
				corewatcher.SecretTriggerChange{
					URI:             uris[0],
					Revision:        1,
					NextTriggerTime: now.Add(1 * time.Hour),
				},
				corewatcher.SecretTriggerChange{
					URI:             uris[1],
					Revision:        2,
					NextTriggerTime: now.Add(2 * time.Hour),
				},
			),
		)
	})

	harness1.Run(c, []corewatcher.SecretTriggerChange(nil))
}

func (s *watcherSuite) setupUnits(c *tc.C, appName string) string {
	logger := loggertesting.WrapCheckLog(c)
	st := applicationstate.NewState(s.TxnRunnerFactory(), model.UUID(s.ModelUUID()), clock.WallClock, logger)
	storageProviderRegistryGetter := corestorage.ConstModelStorageRegistry(
		func() internalstorage.ProviderRegistry {
			return internalstorage.NotImplementedProviderRegistry{}
		},
	)
	storageSvc := applicationstorageservice.NewService(
		st,
		applicationstorageservice.NewStoragePoolProvider(
			storageProviderRegistryGetter, st,
		),
		loggertesting.WrapCheckLog(c),
	)

	svc := applicationservice.NewProviderService(
		st,
		storageSvc,
		domaintesting.NoopLeaderEnsurer(),
		nil,
		func(ctx context.Context) (applicationservice.Provider, error) {
			return serviceProvider{}, nil
		},
		func(ctx context.Context) (applicationservice.CAASProvider, error) {
			return serviceProvider{}, nil
		},
		func(ctx context.Context) (applicationservice.CloudInfoProvider, error) {
			return nil, coreerrors.NotSupported
		},
		nil,
		domain.NewStatusHistory(loggertesting.WrapCheckLog(c), clock.WallClock),
		model.UUID(s.ModelUUID()),
		clock.WallClock,
		logger,
	)

	appUUID, err := svc.CreateIAASApplication(c.Context(),
		appName,
		&stubCharm{},
		corecharm.Origin{
			Source: corecharm.CharmHub,
			Platform: corecharm.Platform{
				Channel:      "24.04",
				OS:           "ubuntu",
				Architecture: "amd64",
			},
		},
		applicationservice.AddApplicationArgs{
			ReferenceName: appName,
			DownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "wordpress-1",
				DownloadURL:        "https://example.com/wordpress-1",
				DownloadSize:       1000,
			},
		},
		applicationservice.AddIAASUnitArg{},
	)
	c.Assert(err, tc.ErrorIsNil)
	return appUUID.String()
}

func (s *watcherSuite) setupServiceAndState(c *tc.C) (*service.WatchableService, *state.State) {
	logger := loggertesting.WrapCheckLog(c)
	st := state.NewState(s.TxnRunnerFactory(), logger, clock.WallClock)
	factory := domain.NewWatcherFactory(
		changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "secret_revision"),
		logger,
	)
	return service.NewWatchableService(st, nil, nil, factory, logger), st
}

func revID(uri *coresecrets.URI, rev int) string {
	return fmt.Sprintf("%s/%d", uri.ID, rev)
}

func createNewRevision(c *tc.C, st *state.State, uri *coresecrets.URI) {
	sp := secret.UpsertSecretParams{
		Data:         coresecrets.SecretData{"foo-new": "bar-new"},
		RevisionUUID: new(uuid.MustNewUUID().String()),
		CreateTime:   time.Now(),
		UpdateTime:   time.Now(),
	}
	err := st.UpdateSecret(c.Context(), uri, sp)
	c.Assert(err, tc.ErrorIsNil)
}

// deleteSecretForWatcher removes only records needed to trigger watcher events.
// It deletes selected secret revisions and, when no revisions remain, removes
// secret metadata (with minimal dependent rows) so deleted-secret events fire.
func (s *watcherSuite) deleteSecretForWatcher(c *tc.C, uri *coresecrets.URI, revisions []int) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT uuid, revision FROM secret_revision WHERE secret_id = ?", uri.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		wantedRevisions := make(map[int]struct{}, len(revisions))
		for _, r := range revisions {
			wantedRevisions[r] = struct{}{}
		}

		var toDelete []string
		for rows.Next() {
			var (
				revisionUUID string
				revisionNo   int
			)
			if err := rows.Scan(&revisionUUID, &revisionNo); err != nil {
				return err
			}
			if len(revisions) == 0 {
				toDelete = append(toDelete, revisionUUID)
				continue
			}
			if _, ok := wantedRevisions[revisionNo]; ok {
				toDelete = append(toDelete, revisionUUID)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(toDelete) == 0 {
			return fmt.Errorf("secret revisions %v not found for %q", revisions, uri.ID)
		}

		deleteRevisionQueries := []string{
			`DELETE FROM secret_revision_expire WHERE revision_uuid = ?`,
			`DELETE FROM secret_content WHERE revision_uuid = ?`,
			`DELETE FROM secret_value_ref WHERE revision_uuid = ?`,
			`DELETE FROM secret_revision_obsolete WHERE revision_uuid = ?`,
			`DELETE FROM secret_revision WHERE uuid = ?`,
		}
		for _, revisionUUID := range toDelete {
			for _, q := range deleteRevisionQueries {
				if _, err := tx.ExecContext(ctx, q, revisionUUID); err != nil {
					return err
				}
			}
		}

		var remaining int
		q := "SELECT count(*) FROM secret_revision WHERE secret_id = ?"
		if err := tx.QueryRowContext(ctx, q, uri.ID).Scan(&remaining); err != nil {
			return err
		}
		if remaining > 0 {
			return nil
		}

		deleteSecretMetadataQueries := []string{
			`DELETE FROM secret_rotation WHERE secret_id = ?`,
			`DELETE FROM secret_unit_owner WHERE secret_id = ?`,
			`DELETE FROM secret_application_owner WHERE secret_id = ?`,
			`DELETE FROM secret_model_owner WHERE secret_id = ?`,
			`DELETE FROM secret_remote_unit_consumer WHERE secret_id = ?`,
			`DELETE FROM secret_permission WHERE secret_id = ?`,
			`DELETE FROM secret_metadata WHERE secret_id = ?`,
		}
		for _, q := range deleteSecretMetadataQueries {
			if _, err := tx.ExecContext(ctx, q, uri.ID); err != nil {
				return err
			}
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func checkObsoleteSecretEvent(c *tc.C, st *state.State, harness *watchertest.Harness[[]string], uri *coresecrets.URI, rev *int) {
	harness.AddTest(c, func(c *tc.C) {
		createNewRevision(c, st, uri)
	}, func(w watchertest.WatcherC[[]string]) {
		if rev != nil {
			w.Check(
				watchertest.StringSliceAssert(
					revID(uri, *rev),
				),
			)
		} else {
			w.AssertNoChange()
		}
	})
}

func checkObsoleteUserSecretToPruneEvent(c *tc.C, st *state.State, harness *watchertest.Harness[struct{}],
	uri *coresecrets.URI, changeCount int) {
	harness.AddTest(c, func(c *tc.C) {
		sp := secret.UpsertSecretParams{
			Data:         coresecrets.SecretData{"foo-new": "bar-new"},
			RevisionUUID: new(uuid.MustNewUUID().String()),
			CreateTime:   time.Now(),
			UpdateTime:   time.Now(),
		}
		err := st.UpdateSecret(c.Context(), uri, sp)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		if changeCount > 0 {
			w.AssertNChanges(changeCount)
		} else {
			w.AssertNoChange()
		}
	})
}

type stubCharm struct{}

var _ charm.Charm = (*stubCharm)(nil)

func (m *stubCharm) Meta() *charm.Meta {
	return &charm.Meta{
		Name: "foo",
	}
}

func (m *stubCharm) Manifest() *charm.Manifest {
	return &charm.Manifest{
		Bases: []charm.Base{{
			Name:          "ubuntu",
			Channel:       charm.Channel{Risk: charm.Stable},
			Architectures: []string{"amd64"},
		}},
	}
}

func (m *stubCharm) Config() *charm.ConfigSpec {
	return &charm.ConfigSpec{}
}

func (m *stubCharm) Actions() *charm.Actions {
	return &charm.Actions{}
}

func (m *stubCharm) Revision() int {
	return 1
}

func (m *stubCharm) Version() string {
	return ""
}

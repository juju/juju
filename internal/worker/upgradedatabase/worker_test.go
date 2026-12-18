// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package upgradedatabase

import (
	"context"
	"sync"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/errors"
	names "github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	"github.com/juju/worker/v5/workertest"

	coreagentbinary "github.com/juju/juju/core/agentbinary"
	"github.com/juju/juju/core/arch"
	coredatabase "github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/testing"
	upgrade "github.com/juju/juju/core/upgrade"
	jujuversion "github.com/juju/juju/core/version"
	watcher "github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain/schema"
	domainupgrade "github.com/juju/juju/domain/upgrade"
	upgradeerrors "github.com/juju/juju/domain/upgrade/errors"
	databasetesting "github.com/juju/juju/internal/database/testing"
	"github.com/juju/juju/internal/uuid"
)

type workerSuite struct {
	baseSuite
	databasetesting.DqliteSuite

	upgradeUUID domainupgrade.UUID

	upgradeService        *MockUpgradeService
	controllerNodeService *MockControllerNodeService
}

func TestWorkerSuite(t *stdtesting.T) {
	tc.Run(t, &workerSuite{})
}

func (s *workerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	s.upgradeUUID = domainupgrade.UUID(uuid.MustNewUUID().String())
	s.upgradeService = NewMockUpgradeService(ctrl)
	s.controllerNodeService = NewMockControllerNodeService(ctrl)

	c.Cleanup(func() {
		s.upgradeService = nil
		s.controllerNodeService = nil
		s.upgradeUUID = domainupgrade.UUID("")
	})
	return ctrl
}

func (s *workerSuite) TestLockAlreadyUnlocked(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	s.lock.EXPECT().IsUnlocked().Return(true)

	w, err := NewUpgradeDatabaseWorker(s.getConfig())
	c.Assert(err, tc.ErrorIsNil)

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestLockIsUnlockedIfMatchingVersions(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	s.lock.EXPECT().IsUnlocked().Return(false)
	s.lock.EXPECT().Unlock()

	cfg := s.getConfig()
	cfg.FromVersion = jujuversion.Current
	cfg.ToVersion = jujuversion.Current

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

// TestChangeAfterReadyUpgradeCompletes verifies that an upgrade completion
// event arriving after the watcher readiness barriers causes the lock to be
// unlocked. This exercises the race between watcher subscription and the
// initial state query: the worker must not miss a DBCompleted transition
// that arrives after the subscriptions become active.
func (s *workerSuite) TestChangeAfterReadyUpgradeCompletes(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for the upgrade to be completed.
	//  - Watch for the upgrade to be failed, but do not act upon it.
	//  - Get the upgrade info and ensure it's not in an error state.

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(nil)

	done := make(chan struct{})

	// We expect the lock to be unlocked when the upgrade completes.
	s.lock.EXPECT().Unlock().Do(func() {
		defer close(done)
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	s.dispatchChange(c, chCompleted)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

// TestChangeDuringStartupUpgradeCompletes verifies that a DBCompleted
// transition arriving during the subscription window is not lost. The
// completion event is pre-seeded on a buffered channel alongside the initial
// event. The worker consumes the initial event as a readiness barrier, reads
// UpgradeInfo, then processes the completion event in the main loop. This
// exercises the race between watcher construction, subscription, and the
// initial query (rule 6).
func (s *workerSuite) TestChangeDuringStartupUpgradeCompletes(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	// Pre-seed the completed watcher channel with the initial event AND
	// the DBCompleted change event on a buffered channel. The initial
	// event is consumed by addWatcher (readiness barrier); the completion
	// event is processed in the main loop after UpgradeInfo is read.
	chCompleted := make(chan struct{}, 2)
	chCompleted <- struct{}{}
	chCompleted <- struct{}{}
	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	chFailed := make(chan struct{})
	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(nil)

	done := make(chan struct{})

	// We expect the lock to be unlocked when the upgrade completes.
	s.lock.EXPECT().Unlock().Do(func() {
		defer close(done)
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)

	// Dispatch the failed watcher initial event (readiness barrier).
	// The completed watcher initial event and the completion event are
	// already pre-seeded on the buffered channel.
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

// TestKillBeforeInitialEvent ensures that killing the worker while it is
// waiting for the completed watcher's initial event results in a clean
// kill, rather than the worker reporting the initial event consumption
// error. The upgrade is marked failed on the abort path, as on shutdown
// the watcher subscription did not complete.
func (s *workerSuite) TestKillBeforeInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(gomock.Any(), "0", gomock.Any())
	s.lock.EXPECT().IsUnlocked().Return(false)
	cfg := s.getConfig()
	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)
	srv.SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).Return(nil)

	completedWatcher := watchertest.NewMockNotifyWatcher(make(chan struct{}))
	watching := make(chan struct{})
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).
		DoAndReturn(func(context.Context, domainupgrade.UUID, upgrade.State) (watcher.NotifyWatcher, error) {
			close(watching)
			return completedWatcher, nil
		})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)
	select {
	case <-watching:
	case <-c.Context().Done():
		c.Fatal("timed out waiting for upgrade watcher")
	}
	workertest.CleanKill(c, w)
	c.Assert(workertest.CheckKilled(c, completedWatcher), tc.ErrorIsNil)
}

// TestClosedUpgradeChangesPreservesWatcherError ensures that closing the
// watchers' changes channels does not fabricate an error; the worker
// preserves the watcher's own error as its kill reason.
func (s *workerSuite) TestClosedUpgradeChangesPreservesWatcherError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(gomock.Any(), "0", gomock.Any())
	s.lock.EXPECT().IsUnlocked().Return(false)
	cfg := s.getConfig()
	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)
	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(nil)

	completedChanges := make(chan struct{})
	completedWatcher := watchertest.NewMockNotifyWatcher(completedChanges)
	failedChanges := make(chan struct{})
	failedWatcher := watchertest.NewMockNotifyWatcher(failedChanges)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)
	s.dispatchChange(c, completedChanges)
	s.dispatchChange(c, failedChanges)
	close(completedChanges)
	close(failedChanges)
	watcherErr := errors.New("upgrade watcher failed")
	completedWatcher.KillErr(watcherErr)
	c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, watcherErr)
	c.Assert(workertest.CheckKilled(c, failedWatcher), tc.ErrorIsNil)
}

func (s *workerSuite) TestWatchUpgradeCompletedErrorSetControllerReady(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for completed and failed (readiness barriers).
	//  - Get the upgrade info and ensure it's not in an error state.
	//  - Set controller ready, but fails.
	//  - Set upgrade failed, so it causes everyone else to bounce.

	done := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(errors.Errorf("boom"))
	srv.SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID) error {
		defer close(done)
		return nil
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrBounce)
}

func (s *workerSuite) TestWatchUpgradeCompletedErrorSetControllerReadyError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for completed and failed (readiness barriers).
	//  - Get the upgrade info and ensure it's not in an error state.
	//  - Set controller ready, but fails.
	//  - Set upgrade failed also fails, which kills the worker causing manual intervention.

	done := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(errors.Errorf("boom"))
	srv.SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID) error {
		defer close(done)
		return errors.Errorf("boom")
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial events for both watchers (consumed by addWatcher).
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, nil)
}

func (s *workerSuite) TestWatchUpgradeCompletedNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for completed and failed (readiness barriers).
	//  - Get the upgrade info and returns not found.
	//  - Cause the worker to bounce.

	done := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID) (upgrade.Info, error) {
		defer close(done)
		return upgrade.Info{State: upgrade.Created}, upgradeerrors.NotFound
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial events for the readiness barriers.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrBounce)
}

func (s *workerSuite) TestWatchUpgradeCompletedInErrorState(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for completed and failed (readiness barriers).
	//  - Get the upgrade info and find it in an error state.
	//  - Stop the worker, requires manual intervention.

	done := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID) (upgrade.Info, error) {
		defer close(done)
		return upgrade.Info{State: upgrade.Error}, nil
	})

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial events for the readiness barriers.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, nil)
}

// TestChangeAfterReadyUpgradeFails verifies that an upgrade failure event
// arriving after the watcher readiness barriers causes the worker to bounce.
// This exercises the race between watcher subscription and the initial state
// query: the worker must not miss an Error transition that arrives after the
// subscriptions become active.
func (s *workerSuite) TestChangeAfterReadyUpgradeFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade.
	//  - Watch for the upgrade to be completed.
	//  - Watch for the upgrade to be failed, but do not act upon it.
	//  - Get the upgrade info and ensure it's not in an error state.
	//  - Ensure that we _don't_ unlock the lock.

	sync := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)

	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.DBCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID, state upgrade.State) (watcher.Watcher[struct{}], error) {
		defer close(sync)
		return failedWatcher, nil
	})

	srv.UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{State: upgrade.Created}, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(nil)

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-sync:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for watcher to respond")
	}

	s.dispatchChange(c, chFailed)

	// Wait for the events to be consumed.
	select {
	case <-time.After(time.Second):
	case <-c.Context().Done():
		c.Fatal("timed out waiting for events to be consumed")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrBounce)
}

func (s *workerSuite) TestWatchUpgradeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{})

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade, but it's already started.
	//  - Get the active upgrade, but it doesn't exist.

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(domainupgrade.UUID(""), upgradeerrors.AlreadyExists)
	srv.ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, upgradeerrors.NotFound)

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrBounce)
}

func (s *workerSuite) TestUpgradeController(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready for upgrade.
	//  - Watch for the upgrade to be ready. The first event on Changes()
	//    signals that all controllers are ready (no addWatcher barrier).
	//  - Start the upgrade, we're the leader.
	//  - Upgrade the controller db.
	//  - Set the db upgrade complete.
	//  - Unlock the lock.

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade (there are no models).
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(nil, nil)

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeControllerThatIsAlreadyUpgraded(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready for upgrade.
	//  - Watch for the upgrade to be ready. The first event on Changes()
	//    signals that all controllers are ready (no addWatcher barrier).
	//  - Start the upgrade, we're the leader.
	//  - Upgrade the controller db.
	//  - Set the db upgrade complete.
	//  - Unlock the lock.

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	//  - Upgrade the controller db and re-run the upgrades to ensure that they
	//    don't break in the worker.

	schema := schema.ControllerDDL()
	_, err := schema.Ensure(c.Context(), s.TxnRunner())
	c.Assert(err, tc.ErrorIsNil)

	s.expectControllerDBUpgrade()

	// Model upgrade (there are no models).
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(nil, nil)

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeModels(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready for upgrade.
	//  - Watch for the upgrade to be ready. The first event on Changes()
	//    signals that all controllers are ready (no addWatcher barrier).
	//  - Start the upgrade, we're the leader.
	//  - Upgrade the controller db.
	//  - Upgrade all the model dbs.
	//  - Set the db upgrade complete.
	//  - Unlock the lock.

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade.
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(
		[]coremodel.UUID{modelUUID}, nil,
	)
	s.expectModelDBUpgrade(c, modelUUID)

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeModelsThatIsAlreadyUpgraded(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.CheckKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready for upgrade.
	//  - Watch for the upgrade to be ready. The first event on Changes()
	//    signals that all controllers are ready (no addWatcher barrier).
	//  - Start the upgrade, we're the leader.
	//  - Upgrade the controller db.
	//  - Upgrade all the model dbs.
	//  - Set the db upgrade complete.
	//  - Unlock the lock.

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade.
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(
		[]coremodel.UUID{modelUUID}, nil,
	)
	txnRunner := s.expectModelDBUpgrade(c, modelUUID)

	// Run the upgrade steps on the existing model, to ensure it doesn't break
	// in the worker.
	schema := schema.ModelDDL()
	_, err := schema.Ensure(c.Context(), txnRunner)
	c.Assert(err, tc.ErrorIsNil)

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeFailsWhenKilled(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.CheckKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready — blocks, worker is killed during this call.
	//  - Ensure that killing the worker also sets the upgrade to failed.

	done := make(chan struct{})
	kill := make(chan worker.Worker)

	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), cfg.FromVersion, cfg.ToVersion).Return(s.upgradeUUID, nil)
	// SetControllerReady is now called before WatchForUpgradeReady (the
	// controller registers readiness first, then subscribes). The
	// DoAndReturn blocks until the test sends the kill signal.
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID, controllerID string) error {
		select {
		case w := <-kill:
			defer close(done)
			w.Kill()
		case <-time.After(testing.LongWait):
			c.Fatalf("timed out waiting for kill")
		}
		return nil
	})
	srv.WatchForUpgradeReady(gomock.Any(), s.upgradeUUID).Return(watcher, nil)
	srv.SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).Return(nil)

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	select {
	case kill <- w:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for kill")
	}

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for done")
	}

	err = workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

// TestReportControllerNodeAgentVersionFails tests that the correct error type
// is propagated.
func (s *workerSuite) TestReportControllerNodeAgentVersionFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	settingError := errors.New("setting controller node agent version")
	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	).Return(settingError)

	w, err := NewUpgradeDatabaseWorker(s.getConfig())
	c.Assert(err, tc.ErrorIsNil)

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, settingError)
}

func (s *workerSuite) TestUpgradeModelsWithUpgradeSteps(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	// Walk through the upgrade process:
	//  - Create Upgrade.
	//  - Set the controller ready for upgrade.
	//  - Watch for the upgrade to be ready. The first event on Changes()
	//    signals that all controllers are ready (no addWatcher barrier).
	//  - Start the upgrade, we're the leader.
	//  - Upgrade the controller db.
	//  - Upgrade all the model dbs with upgrade steps.
	//  - Set the db upgrade complete.
	//  - Unlock the lock.

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade with upgrade steps.
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(
		[]coremodel.UUID{modelUUID}, nil,
	)

	// Set up a custom expectation for model DB upgrade without the controller
	// DB expectation, since we'll handle it separately with the upgrade step.
	modelTxnRunner, _ := s.OpenDB(c)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), modelUUID.String()).Return(modelTxnRunner, nil)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)

	// Track that the upgrade step was called with the correct arguments.
	upgradeStepCalled := make(chan struct{})
	var capturedModelUUID coremodel.UUID

	cfg.UpgradeSteps = []UpgradeStep{
		func(ctx context.Context, controllerDB, modelDB coredatabase.TxnRunner, uuid coremodel.UUID) error {
			capturedModelUUID = uuid
			close(upgradeStepCalled)
			return nil
		},
	}

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-upgradeStepCalled:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for upgrade step to be called")
	}

	c.Check(capturedModelUUID, tc.Equals, modelUUID)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeModelsWithUpgradeStepsMultipleModels(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade with upgrade steps for multiple models.
	modelUUID1 := tc.Must(c, coremodel.NewUUID)
	modelUUID2 := tc.Must(c, coremodel.NewUUID)
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(
		[]coremodel.UUID{modelUUID1, modelUUID2}, nil,
	)

	// Set up expectations for both model DB upgrades.
	modelTxnRunner1, _ := s.OpenDB(c)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), modelUUID1.String()).Return(modelTxnRunner1, nil)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)

	modelTxnRunner2, _ := s.OpenDB(c)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), modelUUID2.String()).Return(modelTxnRunner2, nil)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)

	// Track that the upgrade step was called for each model.
	var capturedModelUUIDs []coremodel.UUID
	var mu sync.Mutex

	cfg.UpgradeSteps = []UpgradeStep{
		func(ctx context.Context, controllerDB, modelDB coredatabase.TxnRunner, uuid coremodel.UUID) error {
			mu.Lock()
			capturedModelUUIDs = append(capturedModelUUIDs, uuid)
			mu.Unlock()
			return nil
		},
	}

	s.expectDBCompleted()
	done := s.expectUnlock()

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for unlock")
	}

	c.Check(capturedModelUUIDs, tc.SameContents, []coremodel.UUID{modelUUID1, modelUUID2})

	err = workertest.CheckKill(c, w)
	c.Check(err, tc.ErrorIs, dependency.ErrUninstall)
}

func (s *workerSuite) TestUpgradeModelsWithUpgradeStepFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().SetControllerNodeReportedAgentVersion(
		gomock.Any(),
		"0",
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   arch.HostArch(),
		},
	)

	// Ensure that the update hasn't already happened.
	s.lock.EXPECT().IsUnlocked().Return(false)

	cfg := s.getConfig()

	ch := make(chan struct{}, 1)

	watcher := watchertest.NewMockNotifyWatcher(ch)
	defer workertest.DirtyKill(c, watcher)

	s.expectStartUpgrade(cfg.FromVersion, cfg.ToVersion, watcher)

	// Controller upgrade.
	s.expectControllerDBUpgrade()

	// Model upgrade with a failing upgrade step.
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.upgradeService.EXPECT().GetAllModelUUIDs(gomock.Any()).Return(
		[]coremodel.UUID{modelUUID}, nil,
	)

	// Set up expectations for model DB upgrade.
	modelTxnRunner, _ := s.OpenDB(c)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), modelUUID.String()).Return(modelTxnRunner, nil)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)

	stepError := errors.New("upgrade step failed")
	done := make(chan struct{})

	cfg.UpgradeSteps = []UpgradeStep{
		func(ctx context.Context, controllerDB, modelDB coredatabase.TxnRunner, uuid coremodel.UUID) error {
			defer close(done)
			return stepError
		},
	}

	// When the upgrade step fails, the upgrade should be marked as failed.
	s.upgradeService.EXPECT().SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).Return(nil)

	w, err := NewUpgradeDatabaseWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the upgrade-ready event (consumed by the loop).
	s.dispatchChange(c, ch)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for upgrade step to be called")
	}

	err = workertest.CheckKill(c, w)
	// The worker aborts with the error from the upgrade step.
	c.Check(err, tc.ErrorMatches, ".*upgrade step failed.*")
}

func (s *workerSuite) getConfig() Config {
	return Config{
		DBUpgradeCompleteLock: s.lock,
		Agent:                 s.agent,
		Logger:                s.logger,
		Clock:                 clock.WallClock,
		UpgradeService:        s.upgradeService,
		ControllerNodeService: s.controllerNodeService,
		DBGetter:              s.dbGetter,
		FromVersion:           semversion.MustParse("3.0.0"),
		ToVersion:             semversion.MustParse("6.6.6"),
		Tag:                   names.NewMachineTag("0"),
	}
}

func (s *workerSuite) expectStartUpgrade(from, to semversion.Number, watcher watcher.NotifyWatcher) {
	srv := s.upgradeService.EXPECT()
	srv.CreateUpgrade(gomock.Any(), from, to).Return(s.upgradeUUID, nil)
	srv.SetControllerReady(gomock.Any(), s.upgradeUUID, "0").Return(nil)
	srv.WatchForUpgradeReady(gomock.Any(), s.upgradeUUID).Return(watcher, nil)
	// StartUpgrade is called after the first Changes() event on the ready
	// watcher, which signals that all controllers are registered and ready.
	srv.StartUpgrade(gomock.Any(), s.upgradeUUID).Return(nil)
}

func (s *workerSuite) expectDBCompleted() {
	srv := s.upgradeService.EXPECT()
	srv.SetDBUpgradeCompleted(gomock.Any(), s.upgradeUUID).Return(nil)
}

func (s *workerSuite) expectControllerDBUpgrade() {
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)
}

func (s *workerSuite) expectModelDBUpgrade(c *tc.C, modelUUID coremodel.UUID) coredatabase.TxnRunner {
	txnRunner, _ := s.OpenDB(c)
	s.dbGetter.EXPECT().GetDB(gomock.Any(), modelUUID.String()).Return(txnRunner, nil)
	// After schema upgrade, the worker also fetches the controller DB to run upgrade steps.
	s.dbGetter.EXPECT().GetDB(gomock.Any(), coredatabase.ControllerNS).Return(s.TxnRunner(), nil)
	return txnRunner
}

func (s *workerSuite) expectUnlock() chan struct{} {
	done := make(chan struct{})
	s.lock.EXPECT().Unlock().Do(func() {
		close(done)
	})
	return done
}

func (s *workerSuite) dispatchChange(c *tc.C, ch chan struct{}) {
	// Send initial event.
	select {
	case ch <- struct{}{}:
	case <-time.After(testing.ShortWait):
		c.Fatalf("timed out waiting to enqueue change")
	}
}

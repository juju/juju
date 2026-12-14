// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package upgradestepscontroller

import (
	"context"
	"errors"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	agent "github.com/juju/juju/agent"
	version "github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/status"
	"github.com/juju/juju/core/upgrade"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	domainupgrade "github.com/juju/juju/domain/upgrade"
	"github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/upgradesteps"
)

type controllerWorkerSuite struct {
	baseSuite

	upgradeUUID    domainupgrade.UUID
	upgradeService *MockUpgradeService
}

func TestControllerWorkerSuite(t *stdtesting.T) {
	tc.Run(t, &controllerWorkerSuite{})
}

func (s *controllerWorkerSuite) TestAlreadyUpgraded(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done

	done := make(chan struct{})
	s.lock.EXPECT().IsUnlocked().DoAndReturn(func() bool {
		defer close(done)
		return true
	})

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for lock to be checked")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestInvalidState(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade if the state is valid

	s.expectUpgradeInfo(c, upgrade.Error)
	done := s.expectAbort(c)

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for error state")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestWatchingFailures(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Register the watchers
	// - Create an upgrade steps worker
	// - Watch for any other nodes to fail to complete

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	done := s.expectAbort(c)

	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	sync := make(chan struct{})

	srv.SetControllerDone(gomock.Any(), s.upgradeUUID, "0").DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID, tag string) error {
		defer close(sync)
		return nil
	})

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-sync:
		s.dispatchChange(c, chFailed)
	case <-c.Context().Done():
		c.Fatalf("timed out waiting setting controller done")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting abort")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestKillBeforeInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	completedWatcher := watchertest.NewMockNotifyWatcher(make(chan struct{}))
	watching := make(chan struct{})
	s.upgradeService.EXPECT().WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).
		DoAndReturn(func(context.Context, domainupgrade.UUID, upgrade.State) (watcher.NotifyWatcher, error) {
			close(watching)
			return completedWatcher, nil
		})

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)
	select {
	case <-watching:
	case <-c.Context().Done():
		c.Fatal("timed out waiting for upgrade watcher")
	}
	workertest.CleanKill(c, w)
	c.Assert(workertest.CheckKilled(c, completedWatcher), tc.ErrorIsNil)
}

func (s *controllerWorkerSuite) TestClosedUpgradeChangesPreservesWatcherError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	s.expectRunUpdates(c)
	s.upgradeService.EXPECT().SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).Return(nil)
	s.upgradeService.EXPECT().SetControllerDone(gomock.Any(), s.upgradeUUID, "0").Return(nil).AnyTimes()

	completedChanges := make(chan struct{})
	completedWatcher := watchertest.NewMockNotifyWatcher(completedChanges)
	failedChanges := make(chan struct{})
	failedWatcher := watchertest.NewMockNotifyWatcher(failedChanges)
	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)
	s.dispatchChange(c, completedChanges)
	s.dispatchChange(c, failedChanges)
	// Closing a watcher is not evidence that the upgrade succeeded or failed.
	close(completedChanges)
	close(failedChanges)
	watcherErr := errors.New("upgrade watcher failed")
	completedWatcher.KillErr(watcherErr)
	c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, watcherErr)
	c.Assert(workertest.CheckKilled(c, failedWatcher), tc.ErrorIsNil)
}

func (s *controllerWorkerSuite) TestWatchingCompleted(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Register the watchers
	// - Create an upgrade steps worker
	// - Watch for all other nodes to complete

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	done := s.expectComplete(c)

	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	sync := make(chan struct{})

	srv.SetControllerDone(gomock.Any(), s.upgradeUUID, "0").DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID, tag string) error {
		defer close(sync)
		return nil
	})

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-sync:
		s.dispatchChange(c, chCompleted)
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting setting controller done")
	}

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting abort")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestUpgradeFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Register the watchers
	// - Create an upgrade steps worker
	// - Upgrades failed with generic error. This causes the worker to abort.

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	done := s.expectAbort(c)

	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	w := s.newWorker(c, func(base *upgradesteps.BaseWorker) {
		base.PreUpgradeSteps = func(_ agent.Config) error {
			return errors.New("boom")
		}
	})
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting abort")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestUpgradeFailureWithAPILostError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Register the watchers
	// - Create an upgrade steps worker
	// - Upgrades failed with api lost error. This causes the worker to restart.

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	w := s.newWorker(c, func(base *upgradesteps.BaseWorker) {
		base.PreUpgradeSteps = func(_ agent.Config) error {
			return upgradesteps.NewAPILostDuringUpgrade(errors.New("boom"))
		}
	})
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	// Manually wait for the worker to be done. This ensures that the worker
	// correctly terminates and we don't encounter a logic race condition for
	// the mocks in the tests.
	done := make(chan struct{})
	go func() {
		w.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting for worker to be done")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorMatches, `.*API connection lost during upgrade: boom`)
}

func (s *controllerWorkerSuite) TestUpgradeStepsComplete(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Register the watchers
	// - Create an upgrade steps worker
	// - Upgrades performed.
	// - Upgrade steps worker completes.
	// - Dispatch the completed event.

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	done := s.expectComplete(c)

	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	sync := make(chan struct{})

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)
	srv.SetControllerDone(gomock.Any(), s.upgradeUUID, "0").DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID, tag string) error {
		defer close(sync)
		return nil
	})

	w := s.newWorker(c, nil)
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case <-sync:
		s.dispatchChange(c, chCompleted)
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting setting controller done")
	}

	select {
	case <-done:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out waiting complete")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) TestUpgradeFailsWhenKilled(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Walk through the upgrade process:
	// - Check if the upgrade is already done
	// - Check if the active and upgrade info is available
	// - Register the watchers
	// - Send initial events
	// - When running the upgrade steps, kill the worker
	// - Expect the upgrade to be marked as failed

	s.expectAnyClock(make(chan time.Time))
	s.expectUpgradeInfo(c, upgrade.DBCompleted)
	s.expectRunUpdates(c)

	chCompleted := make(chan struct{})
	chFailed := make(chan struct{})

	completedWatcher := watchertest.NewMockNotifyWatcher(chCompleted)
	defer workertest.DirtyKill(c, completedWatcher)

	failedWatcher := watchertest.NewMockNotifyWatcher(chFailed)
	defer workertest.DirtyKill(c, failedWatcher)

	done := make(chan struct{})
	kill := make(chan *controllerWorker)

	srv := s.upgradeService.EXPECT()
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.StepsCompleted).Return(completedWatcher, nil)
	srv.WatchForUpgradeState(gomock.Any(), s.upgradeUUID, upgrade.Error).Return(failedWatcher, nil)

	srv.SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).DoAndReturn(func(context.Context, domainupgrade.UUID) error {
		defer close(done)
		return nil
	})

	w := s.newWorker(c, func(base *upgradesteps.BaseWorker) {
		base.PreUpgradeSteps = func(_ agent.Config) error {
			select {
			case w := <-kill:
				w.Kill()
			case <-c.Context().Done():
				c.Error("timed out waiting for kill")
				return errors.New("timed out waiting for kill")
			}
			return nil
		}
	})
	defer workertest.DirtyKill(c, w)

	// Dispatch the initial event.
	s.dispatchChange(c, chCompleted)
	s.dispatchChange(c, chFailed)

	select {
	case kill <- w:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for kill")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for done")
	}

	workertest.CleanKill(c, w)
}

func (s *controllerWorkerSuite) newWorker(c *tc.C, configureBase func(base *upgradesteps.BaseWorker)) *controllerWorker {
	baseWorker := s.newBaseWorker(c, version.MustParse("6.6.6"), version.MustParse("9.9.9"))
	if configureBase != nil {
		configureBase(baseWorker)
	}
	w, err := newControllerWorker(baseWorker, s.upgradeService)
	c.Assert(err, tc.ErrorIsNil)
	return w
}

func (s *controllerWorkerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	var err error
	s.upgradeUUID, err = domainupgrade.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	s.upgradeService = NewMockUpgradeService(ctrl)

	c.Cleanup(func() {
		s.upgradeUUID = ""
		s.upgradeService = nil
	})

	return ctrl
}

func (s *controllerWorkerSuite) expectUpgradeInfo(c *tc.C, state upgrade.State) {
	s.lock.EXPECT().IsUnlocked().Return(false)
	s.upgradeService.EXPECT().ActiveUpgrade(gomock.Any()).Return(s.upgradeUUID, nil)
	s.upgradeService.EXPECT().UpgradeInfo(gomock.Any(), s.upgradeUUID).Return(upgrade.Info{
		State: state,
	}, nil)
}

func (s *controllerWorkerSuite) expectAbort(c *tc.C) chan struct{} {
	done := make(chan struct{})
	// Return an error during setting status and set db upgrade failed when
	// aborting to ensure that we ignore it.
	s.statusSetter.EXPECT().SetStatus(gomock.Any(), status.Error, gomock.Any(), gomock.Any()).Return(errors.New("should never be the cause of a failure"))
	s.upgradeService.EXPECT().SetDBUpgradeFailed(gomock.Any(), s.upgradeUUID).DoAndReturn(func(ctx context.Context, uuid domainupgrade.UUID) error {
		defer close(done)
		return errors.New("this should still abort the work flow")
	})
	return done
}

func (s *controllerWorkerSuite) expectComplete(c *tc.C) chan struct{} {
	done := make(chan struct{})
	// Return an error during setting status and set db upgrade failed when
	// aborting to ensure that we ignore it.
	s.statusSetter.EXPECT().SetStatus(gomock.Any(), status.Started, gomock.Any(), gomock.Any()).Return(errors.New("should never be the cause of a failure"))
	s.lock.EXPECT().Unlock().Do(func() {
		close(done)
	})
	return done
}

func (s *controllerWorkerSuite) expectRunUpdates(c *tc.C) {
	s.agent.EXPECT().CurrentConfig().Return(s.config).AnyTimes()
	s.agent.EXPECT().ChangeConfig(gomock.Any()).Return(nil).AnyTimes()
}

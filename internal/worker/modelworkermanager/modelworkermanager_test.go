// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelworkermanager_test

import (
	"context"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/collections/transform"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	"github.com/juju/worker/v5/workertest"
	"gopkg.in/tomb.v2"

	"github.com/juju/juju/controller"
	corelogger "github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	coretesting "github.com/juju/juju/core/testing"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/core/watcher/watchertest"
	modelerrors "github.com/juju/juju/domain/model/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/pki"
	pkitest "github.com/juju/juju/internal/pki/test"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/testhelpers"
	internaltesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/modelworkermanager"
)

func TestSuite(t *testing.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *testing.T) {
		tc.Run(t, &suite{})
	})
}

type suite struct {
	testhelpers.IsolationSuite

	authority pki.Authority
	workerC   chan *mockWorker
	ctx       context.Context

	providerServicesGetter modelworkermanager.ProviderServicesGetter

	domainServicesGetter *MockDomainServicesGetter
	domainServices       *MockDomainServices
	modelService         *MockModelService
	leaseManager         *MockManager
	removalChanges       chan []string
	removalWatcher       *watchertest.MockStringsWatcher
}

func (s *suite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	authority, err := pkitest.NewTestAuthority()
	c.Assert(err, tc.ErrorIsNil)
	s.authority = authority

	s.workerC = make(chan *mockWorker, 100)
	s.ctx = c.Context()

	s.providerServicesGetter = providerServicesGetter{}
}

func (s *suite) TestStartEmpty(c *tc.C) {
	defer s.setupMocks(c).Finish()
	changes := make(chan []string, 1)
	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	s.runTest(c, func(_ worker.Worker) {
		s.assertNoWorkers(c)
	})
}

func (s *suite) TestStartsInitialWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	activatedModelUUID1 := tc.Must0(c, coremodel.NewUUID)
	activatedModelUUIDs := []coremodel.UUID{activatedModelUUID1}

	s.expectServicesForModel(activatedModelUUID1)
	s.expectGetModel(activatedModelUUID1)

	activatedModelUUIDsStr := transform.Slice(activatedModelUUIDs, func(uuid coremodel.UUID) string {
		return uuid.String()
	})

	s.runTest(c, func(_ worker.Worker) {
		select {
		case changes <- activatedModelUUIDsStr:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		s.assertStarts(c, activatedModelUUID1.String())
	})
}

func (s *suite) TestStartsLaterWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 2)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	select {
	case changes <- nil:
	case <-time.After(coretesting.LongWait):
		c.Fatal("timed out sending changes")
	}

	activatedModelUUID1 := tc.Must0(c, coremodel.NewUUID)
	activatedModelUUIDs := []coremodel.UUID{activatedModelUUID1}

	s.expectServicesForModel(activatedModelUUID1)
	s.expectGetModel(activatedModelUUID1)

	activatedModelUUIDsStr := transform.Slice(activatedModelUUIDs, func(uuid coremodel.UUID) string {
		return uuid.String()
	})
	s.runTest(c, func(_ worker.Worker) {
		select {
		case changes <- activatedModelUUIDsStr:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		s.assertStarts(c, activatedModelUUID1.String())
	})
}

func (s *suite) TestStartsMultiple(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	var activatedModelUUIDs []string
	for range 3 {
		uuid := tc.Must0(c, coremodel.NewUUID)

		activatedModelUUIDs = append(activatedModelUUIDs, uuid.String())

		s.expectServicesForModel(uuid)
		s.expectGetModel(uuid)
	}

	s.runTest(c, func(_ worker.Worker) {
		select {
		case changes <- activatedModelUUIDs:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		s.assertStarts(c, activatedModelUUIDs...)
	})
}

func (s *suite) TestIgnoresRepetition(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	var activatedModelUUIDs []string
	for range 3 {
		uuid := tc.Must0(c, coremodel.NewUUID)

		activatedModelUUIDs = append(activatedModelUUIDs, uuid.String())

		s.expectServicesForModel(uuid)
		s.expectGetModel(uuid)
	}

	// Duplicate the first model uuid and add it to the tail.
	activatedModelUUIDs = append(activatedModelUUIDs, activatedModelUUIDs[0])
	s.expectServicesForModel(coremodel.UUID(activatedModelUUIDs[0]))
	s.expectGetModel(coremodel.UUID(activatedModelUUIDs[0]))

	s.runTest(c, func(_ worker.Worker) {
		select {
		case changes <- activatedModelUUIDs:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		s.assertStarts(c, activatedModelUUIDs[0:3]...)
	})
}

func (s *suite) TestRestartsErrorWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	activatedModelUUID1 := tc.Must0(c, coremodel.NewUUID)
	s.expectServicesForModel(activatedModelUUID1)
	s.expectGetModel(activatedModelUUID1)

	s.runTest(c, func(w worker.Worker) {
		select {
		case changes <- []string{activatedModelUUID1.String()}:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		workers := s.waitWorkers(c, 1)
		workers[0].tomb.Kill(errors.New("blaf"))

		s.assertStarts(c, activatedModelUUID1.String())

		workertest.CheckAlive(c, w)
	})
}

func (s *suite) TestRestartsFinishedWorker(c *tc.C) {
	// It must be possible to restart the workers for a model due to
	// model migrations: a model can be migrated away from a
	// controller and then migrated back later.
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	activatedModelUUID1 := tc.Must0(c, coremodel.NewUUID)
	s.expectServicesForModelTimes(activatedModelUUID1, 2)
	s.expectGetModelTimes(activatedModelUUID1, 2)

	s.runTest(c, func(w worker.Worker) {
		select {
		case changes <- []string{activatedModelUUID1.String()}:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}
		workers := s.waitWorkers(c, 1)
		workertest.CleanKill(c, workers[0])

		s.assertNoWorkers(c)

		select {
		case changes <- []string{activatedModelUUID1.String()}:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}
		workertest.CheckAlive(c, w)
		s.waitWorkers(c, 1)
	})
}

func (s *suite) TestRemovesDeletedModel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)

	modelUUID := tc.Must(c, coremodel.NewUUID)
	otherModelUUID := tc.Must(c, coremodel.NewUUID)
	unknownModelUUID := tc.Must(c, coremodel.NewUUID)
	barrierModelUUID := tc.Must(c, coremodel.NewUUID)
	s.expectServicesForModel(modelUUID)
	s.expectServicesForModel(otherModelUUID)
	gomock.InOrder(
		s.modelService.EXPECT().Model(gomock.Any(), modelUUID).Return(coremodel.Model{
			UUID:      modelUUID,
			ModelType: coremodel.IAAS,
		}, nil),
		s.modelService.EXPECT().Model(gomock.Any(), modelUUID).
			Return(coremodel.Model{}, modelerrors.NotFound).Times(2),
	)
	s.expectGetModel(otherModelUUID)
	s.modelService.EXPECT().Model(gomock.Any(), unknownModelUUID).
		Return(coremodel.Model{}, modelerrors.NotFound)
	processed := make(chan struct{})
	s.modelService.EXPECT().Model(gomock.Any(), barrierModelUUID).DoAndReturn(func(context.Context, coremodel.UUID) (coremodel.Model, error) {
		close(processed)
		return coremodel.Model{}, modelerrors.NotFound
	})

	s.runTest(c, func(w worker.Worker) {
		changes <- []string{modelUUID.String(), otherModelUUID.String()}
		workers := s.waitWorkers(c, 2)

		// No terminal activation event is delivered. Removal alone must stop
		// the model, tolerate repeated/unknown UUIDs, and leave other models up.
		s.removalChanges <- []string{modelUUID.String(), modelUUID.String(), unknownModelUUID.String()}
		for _, modelWorker := range workers {
			if modelWorker.config.ModelUUID == modelUUID.String() {
				c.Assert(workertest.CheckKilled(c, modelWorker), tc.ErrorIsNil)
			} else {
				workertest.CheckAlive(c, modelWorker)
			}
		}
		// Once the worker is killed, a subsequent activation event can only
		// be processed after the entire removal batch has finished.
		changes <- []string{barrierModelUUID.String()}
		waitForEvent(c, processed)
		report := w.(worker.Reporter).Report(c.Context())
		c.Check(report["workers"].(map[string]any), tc.HasLen, 1)
		workertest.CheckAlive(c, w)
	})
}

func (s *suite) TestStaleRemovalKeepsActivatedModelWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string)
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)

	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.expectGetModelTimes(modelUUID, 2)
	removalProcessed := make(chan struct{})
	gomock.InOrder(
		s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), modelUUID).
			Return(s.domainServices, nil),
		s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), modelUUID).
			DoAndReturn(func(context.Context, coremodel.UUID) (services.DomainServices, error) {
				close(removalProcessed)
				return s.domainServices, nil
			}),
	)
	barrierModelUUID := tc.Must(c, coremodel.NewUUID)
	processed := make(chan struct{})
	s.modelService.EXPECT().Model(gomock.Any(), barrierModelUUID).DoAndReturn(func(context.Context, coremodel.UUID) (coremodel.Model, error) {
		close(processed)
		return coremodel.Model{}, modelerrors.NotFound
	})

	s.runTest(c, func(w worker.Worker) {
		changes <- []string{modelUUID.String()}
		modelWorker := waitForEvent(c, s.workerC)

		// A delayed removal can refer to a UUID that has since been imported
		// and activated again. Reconcile its current state before stopping it.
		s.removalChanges <- []string{modelUUID.String()}
		waitForEvent(c, removalProcessed)
		// The barrier is processed after removal reconciliation completes.
		changes <- []string{barrierModelUUID.String()}
		waitForEvent(c, processed)

		workertest.CheckAlive(c, modelWorker)
		workertest.CheckAlive(c, w)
		c.Check(w.(worker.Reporter).Report(c.Context())["workers"].(map[string]any), tc.HasLen, 1)
		c.Check(s.workerC, tc.HasLen, 0)
	})
}

func (s *suite) TestRemovalDuringActivatedWatcherConstruction(c *tc.C) {
	defer s.setupMocks(c).Finish()

	modelUUID := tc.Must(c, coremodel.NewUUID)
	changes := make(chan []string, 1)
	changes <- []string{modelUUID.String()}
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).DoAndReturn(func(context.Context) (watcher.StringsWatcher, error) {
		// The initial removal event must have been consumed before the
		// activation snapshot is taken, not just the watcher constructed.
		c.Check(s.removalChanges, tc.HasLen, 0)
		s.removalChanges <- []string{modelUUID.String()}
		return activatedWatcher, nil
	})

	processed := make(chan struct{}, 2)
	s.modelService.EXPECT().Model(gomock.Any(), modelUUID).DoAndReturn(func(context.Context, coremodel.UUID) (coremodel.Model, error) {
		processed <- struct{}{}
		return coremodel.Model{}, modelerrors.NotFound
	}).Times(2)

	s.runTest(c, func(w worker.Worker) {
		waitForEvent(c, processed)
		waitForEvent(c, processed)
		// Either watcher can notify first. Wait for both lookups before
		// stopping the manager.
		workertest.CleanKill(c, w)
		c.Check(w.(worker.Reporter).Report(c.Context())["workers"].(map[string]any), tc.HasLen, 0)
	})
}

func (s *suite) TestRemovalDoesNotStartWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	activatedWatcher := watchertest.NewMockStringsWatcher(make(chan []string))
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)
	modelUUID := tc.Must(c, coremodel.NewUUID)
	processed := make(chan struct{})
	s.modelService.EXPECT().Model(gomock.Any(), modelUUID).DoAndReturn(func(context.Context, coremodel.UUID) (coremodel.Model, error) {
		close(processed)
		return coremodel.Model{}, modelerrors.NotFound
	})

	s.runTest(c, func(w worker.Worker) {
		s.removalChanges <- []string{modelUUID.String()}
		waitForEvent(c, processed)
		workertest.CleanKill(c, w)
		c.Check(w.(worker.Reporter).Report(c.Context())["workers"].(map[string]any), tc.HasLen, 0)
		c.Check(s.workerC, tc.HasLen, 0)
		c.Assert(workertest.CheckKilled(c, activatedWatcher), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, s.removalWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestRemovalWatcherFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.expectServicesForModel(modelUUID)
	s.expectGetModel(modelUUID)

	s.runDirtyTest(c, func(w worker.Worker) {
		changes <- []string{modelUUID.String()}
		workers := s.waitWorkers(c, 1)
		watcherErr := errors.New("removal watcher failed")
		s.removalWatcher.KillErr(watcherErr)
		c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, watcherErr)
		c.Assert(workertest.CheckKilled(c, workers[0]), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, activatedWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestClosedRemovalChangesChannel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.expectServicesForModel(modelUUID)
	s.expectGetModel(modelUUID)

	s.runDirtyTest(c, func(w worker.Worker) {
		changes <- []string{modelUUID.String()}
		workers := s.waitWorkers(c, 1)
		close(s.removalChanges)
		watcherErr := errors.New("removal watcher failed after closing changes")
		s.removalWatcher.KillErr(watcherErr)
		c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, watcherErr)
		c.Assert(workertest.CheckKilled(c, workers[0]), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, activatedWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestClosedChangesChannelsDuringShutdown(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string)
	activatedWatcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(activatedWatcher, nil)
	modelUUID := tc.Must(c, coremodel.NewUUID)
	s.expectServicesForModel(modelUUID)
	s.expectGetModel(modelUUID)

	s.runTest(c, func(w worker.Worker) {
		changes <- []string{modelUUID.String()}
		modelWorker := waitForEvent(c, s.workerC)
		close(changes)
		close(s.removalChanges)
		workertest.CleanKill(c, w)
		c.Assert(workertest.CheckKilled(c, modelWorker), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, activatedWatcher), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, s.removalWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestRemovalWatcherClosesBeforeInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	waitForEvent(c, s.removalChanges)
	close(s.removalChanges)
	s.runDirtyTest(c, func(w worker.Worker) {
		c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, eventsource.ErrWorkerStopped)
		c.Assert(workertest.CheckKilled(c, s.removalWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestRemovalWatcherFailureBeforeInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	waitForEvent(c, s.removalChanges)
	watcherErr := errors.New("removal watcher failed before initial event")
	s.removalWatcher.KillErr(watcherErr)
	close(s.removalChanges)
	s.runDirtyTest(c, func(w worker.Worker) {
		c.Assert(workertest.CheckKilled(c, w), tc.ErrorIs, watcherErr)
	})
}

func (s *suite) TestKillBeforeRemovalInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	waitForEvent(c, s.removalChanges)
	s.runTest(c, func(w worker.Worker) {
		workertest.CleanKill(c, w)
		c.Assert(workertest.CheckKilled(c, s.removalWatcher), tc.ErrorIsNil)
	})
}

func (s *suite) TestKillsManagers(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	var activatedModelUUIDs []string
	for range 2 {
		uuid := tc.Must0(c, coremodel.NewUUID)

		activatedModelUUIDs = append(activatedModelUUIDs, uuid.String())

		s.expectServicesForModel(uuid)
		s.expectGetModel(uuid)
	}

	s.runTest(c, func(w worker.Worker) {
		select {
		case changes <- activatedModelUUIDs:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}

		workers := s.waitWorkers(c, 2)
		workertest.CleanKill(c, w)
		for _, worker := range workers {
			err := workertest.CheckKilled(c, worker)
			c.Assert(err, tc.ErrorIsNil)
		}

		s.assertNoWorkers(c)
	})
}

func (s *suite) TestClosedChangesChannel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	var activatedModelUUIDs []string
	for range 2 {
		uuid := tc.Must0(c, coremodel.NewUUID)

		activatedModelUUIDs = append(activatedModelUUIDs, uuid.String())

		s.expectServicesForModel(uuid)
		s.expectGetModel(uuid)
	}

	s.runDirtyTest(c, func(w worker.Worker) {
		select {
		case changes <- activatedModelUUIDs:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}
		workers := s.waitWorkers(c, 2)

		close(changes)
		watcherErr := errors.New("activation watcher failed after closing changes")
		watcher.KillErr(watcherErr)
		err := workertest.CheckKilled(c, w)
		c.Check(err, tc.ErrorIs, watcherErr)
		for _, worker := range workers {
			err := workertest.CheckKilled(c, worker)
			c.Assert(err, tc.ErrorIsNil)
		}
		s.assertNoWorkers(c)
	})
}

func (s *suite) TestReport(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)

	watcher := watchertest.NewMockStringsWatcher(changes)
	s.modelService.EXPECT().WatchActivatedModels(gomock.Any()).Return(
		watcher, nil,
	)

	activatedModelUUID1 := tc.Must0(c, coremodel.NewUUID)
	s.expectServicesForModel(activatedModelUUID1)
	s.expectGetModel(activatedModelUUID1)

	s.runTest(c, func(w worker.Worker) {
		select {
		case changes <- []string{activatedModelUUID1.String()}:
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out sending changes")
		}
		s.assertStarts(c, activatedModelUUID1.String())

		reporter, ok := w.(worker.Reporter)
		c.Assert(ok, tc.IsTrue)
		report := reporter.Report(c.Context())
		c.Assert(report, tc.NotNil)
		// TODO: pass a clock through in the worker config so it can be passed
		// to the worker.Runner used in the model to control time.
		// For now, we just look at the started state.
		workers := report["workers"].(map[string]any)
		modelWorker := workers[activatedModelUUID1.String()].(map[string]any)
		c.Assert(modelWorker["state"], tc.Equals, "started")
	})
}

type testFunc func(worker.Worker)
type killFunc func(workertest.C, worker.Worker)

func (s *suite) runTest(c *tc.C, test testFunc) {
	s.runKillTest(c, workertest.CleanKill, test)
}

func (s *suite) runDirtyTest(c *tc.C, test testFunc) {
	s.runKillTest(c, workertest.DirtyKill, test)
}

func (s *suite) runKillTest(c *tc.C, kill killFunc, test testFunc) {
	config := modelworkermanager.Config{
		Authority:                     s.authority,
		Logger:                        loggertesting.WrapCheckLog(c),
		NewModelWorker:                s.startModelWorker,
		ModelMetrics:                  dummyModelMetrics{},
		ErrorDelay:                    time.Millisecond,
		LeaseManager:                  s.leaseManager,
		LogSinkGetter:                 dummyLogSinkGetter{logger: c},
		ProviderServicesGetter:        s.providerServicesGetter,
		DomainServicesGetter:          s.domainServicesGetter,
		ModelService:                  s.modelService,
		HTTPClientGetter:              stubHTTPClientGetter{},
		APIRemoteRelationClientGetter: stubAPIRemoteCallerGetter{},
		GetControllerConfig: func(ctx context.Context, domainServices services.DomainServices) (controller.Config, error) {
			return internaltesting.FakeControllerConfig(), nil
		},
	}
	w, err := modelworkermanager.New(config)
	c.Assert(err, tc.ErrorIsNil)
	defer kill(c, w)
	test(w)
}

func (s *suite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.domainServicesGetter = NewMockDomainServicesGetter(ctrl)
	s.domainServices = NewMockDomainServices(ctrl)
	s.modelService = NewMockModelService(ctrl)
	s.leaseManager = NewMockManager(ctrl)
	s.removalChanges = make(chan []string, 1)
	s.removalChanges <- nil
	s.removalWatcher = watchertest.NewMockStringsWatcher(s.removalChanges)
	s.modelService.EXPECT().WatchModelRemovals(gomock.Any()).Return(s.removalWatcher, nil)

	return ctrl
}

func (s *suite) expectServicesForModel(modelUUID coremodel.UUID) {
	s.expectServicesForModelTimes(modelUUID, 1)
}

func (s *suite) expectServicesForModelTimes(modelUUID coremodel.UUID, times int) {
	s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), modelUUID).Return(s.domainServices, nil).Times(times)
}

func (s *suite) expectGetModel(modelUUID coremodel.UUID) {
	s.expectGetModelTimes(modelUUID, 1)
}

func (s *suite) expectGetModelTimes(modelUUID coremodel.UUID, times int) {
	s.modelService.EXPECT().Model(gomock.Any(), modelUUID).Return(coremodel.Model{
		UUID:      modelUUID,
		ModelType: coremodel.IAAS,
	}, nil).Times(times)
}

type dummyModelMetrics struct{}

func (dummyModelMetrics) ForModel(model names.ModelTag) modelworkermanager.MetricSink {
	return dummyMetricSink{
		Metrics: dependency.DefaultMetrics(),
	}
}

type dummyMetricSink struct {
	dependency.Metrics
}

func (dummyMetricSink) Unregister() bool {
	return true
}

type dummyLogSinkGetter struct {
	corelogger.ModelLogger
	corelogger.LoggerContextGetter

	logger loggertesting.CheckLogger
}

func (l dummyLogSinkGetter) GetLoggerContext(ctx context.Context, modelUUID coremodel.UUID) (corelogger.LoggerContext, error) {
	return loggertesting.WrapCheckLogForContext(l.logger), nil
}

func (s *suite) startModelWorker(config modelworkermanager.NewModelConfig) (worker.Worker, error) {
	worker := newMockWorker(s.ctx, config)
	select {
	case s.workerC <- worker:
	case <-time.After(coretesting.LongWait):
		return nil, errors.New("timed out sending worker")
	}
	return worker, nil
}

func (s *suite) assertStarts(c *tc.C, expect ...string) {
	count := len(expect)
	actual := make([]string, count)
	workers := s.waitWorkers(c, count)
	for i, worker := range workers {
		actual[i] = worker.config.ModelUUID
		c.Assert(worker.config.ModelType, tc.Equals, coremodel.IAAS)
	}
	c.Assert(actual, tc.SameContents, expect)
}

func (s *suite) waitWorkers(c *tc.C, expectedCount int) []*mockWorker {
	if expectedCount < 1 {
		c.Fatal("expectedCount must be >= 1")
	}
	workers := make([]*mockWorker, 0, expectedCount)
	for {
		select {
		case worker := <-s.workerC:
			workers = append(workers, worker)
			if len(workers) == expectedCount {
				s.assertNoWorkers(c)
				return workers
			}
		case <-time.After(coretesting.LongWait):
			c.Fatal("timed out waiting for workers to be started")
		}
	}
}

func (s *suite) assertNoWorkers(c *tc.C) {
	select {
	case worker := <-s.workerC:
		c.Fatalf("saw unexpected worker: %s", worker.config.ModelUUID)
	case <-time.After(coretesting.ShortWait):
	}
}

func waitForEvent[T any](c *tc.C, ch <-chan T) T {
	c.Helper()
	select {
	case value := <-ch:
		return value
	case <-c.Context().Done():
		c.Fatal("timed out waiting for event")
		return *new(T)
	}
}

func newMockWorker(ctx context.Context, config modelworkermanager.NewModelConfig) *mockWorker {
	w := &mockWorker{config: config}
	w.tomb.Go(func() error {
		select {
		case <-w.tomb.Dying():
		case <-ctx.Done():
		}
		return nil
	})
	return w
}

type mockWorker struct {
	tomb   tomb.Tomb
	config modelworkermanager.NewModelConfig
}

func (mock *mockWorker) Kill() {
	mock.tomb.Kill(nil)
}

func (mock *mockWorker) Wait() error {
	return mock.tomb.Wait()
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelworkermanager_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/changestream"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/domain"
	modelservice "github.com/juju/juju/domain/model/service"
	modelstate "github.com/juju/juju/domain/model/state/controller"
	modeltesting "github.com/juju/juju/domain/model/state/testing"
	removalstate "github.com/juju/juju/domain/removal/state/controller"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	pkitest "github.com/juju/juju/internal/pki/test"
	"github.com/juju/juju/internal/services"
	internaltesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/modelworkermanager"
)

type removalIntegrationSuite struct {
	changestreamtesting.ControllerSuite
}

func TestRemovalIntegrationSuite(t *testing.T) {
	tc.Run(t, &removalIntegrationSuite{})
}

func (s *removalIntegrationSuite) TestStopsWorkerWhenDeadAndDeletedInOneTerm(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	modelUUID := modeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "doomed")
	s.AssertChangeStreamIdle(c, "before manager start")

	logger := loggertesting.WrapCheckLog(c)
	watchableDBFactory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "model")
	modelService := modelservice.NewWatchableService(
		modelstate.NewState(func(ctx context.Context) (database.TxnRunner, error) {
			return watchableDBFactory(ctx)
		}),
		domain.NewWatcherFactory(watchableDBFactory, logger),
		nil,
		clock.WallClock,
		logger,
	)

	domainServicesGetter := NewMockDomainServicesGetter(ctrl)
	domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), modelUUID).
		Return(NewMockDomainServices(ctrl), nil)
	authority, err := pkitest.NewTestAuthority()
	c.Assert(err, tc.ErrorIsNil)

	workerC := make(chan *mockWorker, 1)
	w, err := modelworkermanager.New(modelworkermanager.Config{
		Authority:    authority,
		Logger:       logger,
		ModelMetrics: dummyModelMetrics{},
		ErrorDelay:   time.Millisecond,
		NewModelWorker: func(cfg modelworkermanager.NewModelConfig) (worker.Worker, error) {
			mw := newMockWorker(c.Context(), cfg)
			workerC <- mw
			return mw, nil
		},
		LeaseManager:                  NewMockManager(ctrl),
		LogSinkGetter:                 dummyLogSinkGetter{logger: c},
		ProviderServicesGetter:        providerServicesGetter{},
		DomainServicesGetter:          domainServicesGetter,
		ModelService:                  modelService,
		HTTPClientGetter:              stubHTTPClientGetter{},
		APIRemoteRelationClientGetter: stubAPIRemoteCallerGetter{},
		GetControllerConfig: func(context.Context, services.DomainServices) (controller.Config, error) {
			return internaltesting.FakeControllerConfig(), nil
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	modelWorker := waitForEvent(c, workerC)
	c.Check(modelWorker.config.ModelUUID, tc.Equals, modelUUID.String())

	// Commit all lifecycle changes together so the changestream can only see
	// the coalesced DELETE. The activation watcher filters it out because the
	// model no longer exists; the manager must still stop its worker.
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		st := removalstate.NewState(func(context.Context) (database.TxnRunner, error) {
			return sharedTxRunner{tx: tx}, nil
		}, logger)
		if err := st.EnsureModelNotAliveUnlessMigrating(ctx, modelUUID.String(), false); err != nil {
			return err
		}
		if err := st.MarkModelAsDead(ctx, modelUUID.String()); err != nil {
			return err
		}
		return st.DeleteModel(ctx, modelUUID.String())
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(workertest.CheckKilled(c, modelWorker), tc.ErrorIsNil)
	workertest.CheckAlive(c, w)
}

// sharedTxRunner keeps state calls in one transaction to force coalescing.
type sharedTxRunner struct {
	tx *sqlair.TX
}

func (r sharedTxRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	return fn(ctx, r.tx)
}

func (r sharedTxRunner) StdTxn(context.Context, func(context.Context, *sql.Tx) error) error {
	return errors.New("StdTxn not supported in a shared transaction")
}

func (r sharedTxRunner) Dying() <-chan struct{} {
	return nil
}

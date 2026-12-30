// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package remoterelationconsumer

import (
	"context"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"
	"gopkg.in/macaroon.v2"

	"github.com/juju/juju/core/application"
	"github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/relation"
	corerelationtesting "github.com/juju/juju/core/relation/testing"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/status"
	coretesting "github.com/juju/juju/core/testing"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	crossmodelrelationerrors "github.com/juju/juju/domain/crossmodelrelation/errors"
	"github.com/juju/juju/domain/deployment/charm"
	domainrelation "github.com/juju/juju/domain/relation"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	"github.com/juju/juju/domain/removal"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/internal/worker/remoterelationconsumer/consumerunitrelations"
	"github.com/juju/juju/internal/worker/remoterelationconsumer/offererrelations"
	"github.com/juju/juju/internal/worker/remoterelationconsumer/offererunitrelations"
	"github.com/juju/juju/rpc/params"
)

func TestLocalConsumerWorker(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) {
		tc.Run(t, &localConsumerWorkerSuite{})
	})
}

type localConsumerWorkerSuite struct {
	baseSuite

	applicationName         string
	applicationUUID         application.UUID
	consumerApplicationUUID application.UUID
	offererModelUUID        string
	consumerModelUUID       model.UUID
	offerUUID               string
	macaroon                *macaroon.Macaroon

	relationLifeChanges          chan []string
	secretRevisionChanges        chan []watcher.SecretRevisionChange
	secretRevisionWatcherStarted chan struct{}

	consumerUnitRelationsWorkerStarted chan struct{}
	offererUnitRelationsWorkerStarted  chan struct{}
	offererRelationWorkerStarted       chan struct{}
}

func (s *localConsumerWorkerSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.applicationName = "foo"
	s.applicationUUID = tc.Must(c, application.NewUUID)
	s.consumerApplicationUUID = tc.Must(c, application.NewUUID)
	s.offererModelUUID = tc.Must(c, model.NewUUID).String()
	s.consumerModelUUID = tc.Must(c, model.NewUUID)
	s.offerUUID = tc.Must(c, uuid.NewUUID).String()

	s.relationLifeChanges = make(chan []string)
	s.secretRevisionChanges = make(chan []watcher.SecretRevisionChange)

	s.macaroon = newMacaroon(c, "test")
}

func (s *localConsumerWorkerSuite) TestValidateConfig(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newLocalConsumerWorkerConfig(c)
	c.Check(cfg.Validate(), tc.ErrorIsNil)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.CrossModelService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.RemoteRelationClientGetter = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.OfferUUID = ""
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.ApplicationName = ""
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.ApplicationUUID = ""
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.ConsumerModelUUID = ""
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.OffererModelUUID = ""
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.Macaroon = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.NewConsumerUnitRelationsWorker = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.NewOffererUnitRelationsWorker = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.NewOffererRelationsWorker = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.Clock = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)

	cfg = s.newLocalConsumerWorkerConfig(c)
	cfg.Logger = nil
	c.Check(cfg.Validate(), tc.ErrorIs, errors.NotValid)
}

func (s *localConsumerWorkerSuite) TestStart(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			ch := make(chan []string)
			return watchertest.NewMockStringsWatcher(ch), nil
		})

	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			defer close(done)

			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestStartFailedWatchApplicationLife(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			defer close(done)
			return nil, applicationerrors.ApplicationNotFound
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err = workertest.CheckKilled(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestStartNoRemoteClient(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			ch := make(chan []string)
			return watchertest.NewMockStringsWatcher(ch), nil
		})

	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, errors.NotFound)

	s.crossModelService.EXPECT().
		SetRemoteApplicationOffererStatusByApplicationUUID(gomock.Any(), s.applicationUUID, status.StatusInfo{
			Status:  status.Error,
			Message: "cannot connect to external controller: not found",
		}).
		DoAndReturn(func(context.Context, application.UUID, status.StatusInfo) error {
			defer close(done)
			return nil
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err = workertest.CheckKilled(c, w)
	c.Assert(err, tc.ErrorMatches, `cannot connect to external controller: not found`)
}

func (s *localConsumerWorkerSuite) TestStartWatchOfferStatusFailed(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			ch := make(chan []string)
			return watchertest.NewMockStringsWatcher(ch), nil
		})

	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			defer close(done)
			return nil, errors.NotValid
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err = workertest.CheckKilled(c, w)
	c.Assert(err, tc.ErrorMatches, `watching status for offer: not valid`)
}

func (s *localConsumerWorkerSuite) TestStartWatchOfferStatusDischargeRequired(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		Return(watchertest.NewMockStringsWatcher(make(chan []string)), nil)
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)
	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		Return(nil, params.Error{
			Code:    params.CodeDischargeRequired,
			Message: "discharge required",
		})
	s.crossModelService.EXPECT().
		SetRemoteApplicationOffererStatusByApplicationUUID(gomock.Any(), s.applicationUUID, status.StatusInfo{
			Status:  status.Error,
			Message: "discharge required",
		}).
		DoAndReturn(func(context.Context, application.UUID, status.StatusInfo) error {
			close(done)
			return nil
		})

	w := s.newLocalConsumerWorker(c)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for remote application status update")
	}

	err := workertest.CheckKilled(c, w)
	c.Assert(err, tc.ErrorMatches, `watching status for offer: discharge required`)
}

func (s *localConsumerWorkerSuite) TestStartWatchOfferStatusOfferRemoved(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			ch := make(chan []string)
			return watchertest.NewMockStringsWatcher(ch), nil
		})

	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			defer close(done)
			return nil, errors.NotFound
		})

	// The offer is gone, so the remote application offerer must be removed
	// from the local model via its application UUID.
	s.crossModelService.EXPECT().
		RemoveRemoteApplicationOffererByApplicationUUID(gomock.Any(), s.applicationUUID, true, time.Minute).
		Return(tc.Must(c, removal.NewUUID), nil)

	w := s.newLocalConsumerWorker(c)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	// The worker must stop with the terminal error, so that it is not
	// restarted by the runner.
	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIs, RemoteApplicationOffererDeadErr)
}

func (s *localConsumerWorkerSuite) TestStartWatchOfferStatusOfferRemovedAlreadyGone(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			ch := make(chan []string)
			return watchertest.NewMockStringsWatcher(ch), nil
		})

	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			defer close(done)
			return nil, errors.NotFound
		})

	// The remote application offerer has already been removed locally, so
	// the worker must still terminate instead of bouncing.
	s.crossModelService.EXPECT().
		RemoveRemoteApplicationOffererByApplicationUUID(gomock.Any(), s.applicationUUID, true, time.Minute).
		Return(removal.UUID(""), internalerrors.Errorf(
			"getting remote application offerer for application %q: %w",
			s.applicationUUID, crossmodelrelationerrors.RemoteApplicationNotFound,
		))

	w := s.newLocalConsumerWorker(c)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIs, RemoteApplicationOffererDeadErr)
}

func (s *localConsumerWorkerSuite) TestStartWatchOfferStatusOfferRemovedRemovalError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		Return(watchertest.NewMockStringsWatcher(make(chan []string)), nil)
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)
	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(context.Context, params.OfferArg) (watcher.OfferStatusWatcher, error) {
			close(done)
			return nil, errors.NotFound
		})
	s.crossModelService.EXPECT().
		RemoveRemoteApplicationOffererByApplicationUUID(gomock.Any(), s.applicationUUID, true, time.Minute).
		Return(removal.UUID(""), internalerrors.New("front fell off"))

	w := s.newLocalConsumerWorker(c)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err := workertest.CheckKilled(c, w)
	c.Assert(err, tc.ErrorMatches, `removing remote application offerer for "foo": front fell off`)
}

func (s *localConsumerWorkerSuite) TestWatchApplicationStatusChanged(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := make(chan struct{})

	ch := make(chan []string)
	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {

			return watchertest.NewMockStringsWatcher(ch), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	// Handle the change.
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		DoAndReturn(func(ctx context.Context, u relation.UUID) (domainrelation.RelationDetails, error) {
			defer close(done)

			return domainrelation.RelationDetails{
				UUID: relationUUID,
				Life: life.Alive,
			}, nil
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	select {
	case ch <- []string{relationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting to send on application status channel")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.

	err = workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *localConsumerWorkerSuite) TestWatchOfferStatusChanged(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := make(chan struct{})

	ch := make(chan []string)
	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			return watchertest.NewMockStringsWatcher(ch), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	offerStatusChanges := make(chan []watcher.OfferStatusChange)
	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			return watchertest.NewMockWatcher(offerStatusChanges), nil
		})

	// The status update must be targeted at the remote application offerer
	// via its application UUID, and not via the application name.
	s.crossModelService.EXPECT().
		SetRemoteApplicationOffererStatusByApplicationUUID(gomock.Any(), s.applicationUUID, status.StatusInfo{
			Status:  status.Active,
			Message: "all good",
		}).
		DoAndReturn(func(context.Context, application.UUID, status.StatusInfo) error {
			defer close(done)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case offerStatusChanges <- []watcher.OfferStatusChange{{
		UUID:   s.offerUUID,
		Status: status.StatusInfo{Status: status.Active, Message: "all good"},
	}}:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting to send on offer status channel")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for status to be set")
	}
}

func (s *localConsumerWorkerSuite) TestWatchApplicationStatusChangedNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	done := make(chan struct{})

	ch := make(chan []string)
	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			return watchertest.NewMockStringsWatcher(ch), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	// Handle the change.
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		DoAndReturn(func(ctx context.Context, u relation.UUID) (domainrelation.RelationDetails, error) {
			close(done)
			return domainrelation.RelationDetails{}, relationerrors.RelationNotFound
		})

	// Expect the notification to the offering model when the relation is found
	// to be removed and the offerer unit worker has a macaroon.
	mac := newMacaroon(c, "relation-mac")
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), gomock.Any()).
		Return(nil).
		AnyTimes()

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	// Force the creation of the workers, we will then check that they
	// are removed when we process the relation removal.
	w.runner.StartWorker(c.Context(), consumerUnitRelationWorkerName(relationUUID), func(ctx context.Context) (worker.Worker, error) {
		return newErrWorker(nil), nil
	})
	w.runner.StartWorker(c.Context(), offererUnitRelationWorkerName(relationUUID), func(ctx context.Context) (worker.Worker, error) {
		return newMacaroonErrWorker(mac, relationUUID, s.consumerApplicationUUID), nil
	})

	s.waitForWorkerStarted(c, w.runner,
		consumerUnitRelationWorkerName(relationUUID),
		offererUnitRelationWorkerName(relationUUID),
	)

	select {
	case ch <- []string{relationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting to send on application status channel")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	// Wait until the workers are gone... we should have created them, and now
	// they should be gone.
	s.waitUntilWorkerIsGone(c, w.runner,
		consumerUnitRelationWorkerName(relationUUID),
		offererUnitRelationWorkerName(relationUUID),
	)

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.
	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestWatchApplicationStatusChangedError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := make(chan struct{})

	ch := make(chan []string)
	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			return watchertest.NewMockStringsWatcher(ch), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	// Handle the change.
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		DoAndReturn(func(ctx context.Context, u relation.UUID) (domainrelation.RelationDetails, error) {
			defer close(done)

			return domainrelation.RelationDetails{}, internalerrors.Errorf("front fell off")
		})

	w, err := NewLocalConsumerWorker(s.newLocalConsumerWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	select {
	case ch <- []string{relationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting to send on application status channel")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.

	err = workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorMatches, `.*front fell off.*`)
}

func (s *localConsumerWorkerSuite) expectRegisterRemoteRelation(c *tc.C) relation.UUID {
	return s.expectRegisterRemoteRelationMultiple(c, 1)
}

func (s *localConsumerWorkerSuite) expectRegisterRemoteRelationMultiple(c *tc.C, times int) relation.UUID {
	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	mac := newMacaroon(c, "test")
	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: s.consumerApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "blog",
			Role:      charm.RoleRequirer,
			Interface: "blog",
		},
		OfferEndpointName: "db",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.crossModelService.EXPECT().
		GetApplicationUUIDByName(gomock.Any(), "bar").
		Return(s.consumerApplicationUUID, nil).Times(times)
	offeredAppToken := tc.Must(c, uuid.NewUUID).String()
	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return([]params.RegisterConsumingRelationResult{{
			Result: &params.ConsumingRelationDetails{
				Token:         offeredAppToken,
				Macaroon:      mac,
				BakeryVersion: bakery.LatestVersion,
			},
		}}, nil).Times(times)

	s.remoteModelRelationClient.EXPECT().
		WatchConsumedSecretsChanges(gomock.Any(), offeredAppToken, consumingRelationUUID.String(), s.macaroon).
		DoAndReturn(func(ctx context.Context, appToken, relToken string, mac *macaroon.Macaroon) (watcher.SecretsRevisionWatcher, error) {
			return watchertest.NewMockWatcher(s.secretRevisionChanges), nil
		})
	s.crossModelService.EXPECT().
		SaveMacaroonForRelation(gomock.Any(), consumingRelationUUID, mac).
		Return(nil).Times(times)
	return consumingRelationUUID
}

func (s *localConsumerWorkerSuite) TestHandleConsumerRelationChange(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended:    false,
		InScopeUnits: 0,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

}

func (s *localConsumerWorkerSuite) TestHandleConsumerRelationChangeApplicationNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)
	consumingApplicationUUID := tc.Must(c, application.NewUUID)

	done := s.expectWorkerStartup()

	s.crossModelService.EXPECT().
		GetApplicationUUIDByName(gomock.Any(), "bar").
		Return(consumingApplicationUUID, applicationerrors.ApplicationNotFound)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerRelationChange(c.Context(), domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
	})
	c.Assert(err, tc.ErrorIs, errors.NotFound)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerRelationChangeOneEndpoint(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerRelationChange(c.Context(), domainrelation.RelationDetails{
		UUID: relationUUID,
		Life: life.Alive,
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}},
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerRelationChangeNoMatchingEndpointApplicationName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerRelationChange(c.Context(), domainrelation.RelationDetails{
		UUID: relationUUID,
		Life: life.Alive,
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}},
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerRelationChangePeerRelation(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerRelationChange(c.Context(), domainrelation.RelationDetails{
		UUID: relationUUID,
		Life: life.Alive,
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}},
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *localConsumerWorkerSuite) TestRegisterConsumerRelation(c *tc.C) {
	defer s.setupMocks(c).Finish()

	token := tc.Must(c, application.NewUUID)
	consumingRelationUUID := tc.Must(c, relation.NewUUID)
	mac := newMacaroon(c, "test")

	done := s.expectWorkerStartup()

	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: s.consumerApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "db",
			Role:      charm.RoleProvider,
			Interface: "db",
		},
		OfferEndpointName: "blog",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return([]params.RegisterConsumingRelationResult{{
			Result: &params.ConsumingRelationDetails{
				Token:         token.String(),
				Macaroon:      mac,
				BakeryVersion: bakery.LatestVersion,
			},
		}}, nil)
	s.crossModelService.EXPECT().
		SaveMacaroonForRelation(gomock.Any(), consumingRelationUUID, mac).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	result, err := w.registerConsumerRelation(c.Context(),
		consumingRelationUUID,
		s.offerUUID,
		s.consumerApplicationUUID,
		domainrelation.Endpoint{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		},
		"blog",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, consumerRelationResult{
		offererApplicationUUID: token,
		macaroon:               mac,
	})
}

func (s *localConsumerWorkerSuite) TestRegisterConsumerRelationFailedRequest(c *tc.C) {
	defer s.setupMocks(c).Finish()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: s.consumerApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "db",
			Role:      charm.RoleProvider,
			Interface: "db",
		},
		OfferEndpointName: "blog",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return(nil, internalerrors.New("front fell off"))

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	_, err := w.registerConsumerRelation(c.Context(),
		consumingRelationUUID,
		s.offerUUID,
		s.consumerApplicationUUID,
		domainrelation.Endpoint{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		},
		"blog",
	)
	c.Assert(err, tc.ErrorMatches, `.*front fell off.*`)
}

func (s *localConsumerWorkerSuite) TestRegisterConsumerRelationInvalidResultLength(c *tc.C) {
	defer s.setupMocks(c).Finish()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: s.consumerApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "db",
			Role:      charm.RoleProvider,
			Interface: "db",
		},
		OfferEndpointName: "blog",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return([]params.RegisterConsumingRelationResult{}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	_, err := w.registerConsumerRelation(c.Context(),
		consumingRelationUUID,
		s.offerUUID,
		s.consumerApplicationUUID,
		domainrelation.Endpoint{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		},
		"blog",
	)
	c.Assert(err, tc.ErrorMatches, `.*no result from registering consumer relation.*`)
}

func (s *localConsumerWorkerSuite) TestRegisterConsumerRelationFailedRequestError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: s.consumerApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "blog",
			Role:      charm.RoleRequirer,
			Interface: "blog",
		},
		OfferEndpointName: "db",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return([]params.RegisterConsumingRelationResult{{
			Error: &params.Error{
				Code:    params.CodeBadRequest,
				Message: "bad request",
			},
		}}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	_, err := w.registerConsumerRelation(c.Context(),
		consumingRelationUUID,
		s.offerUUID,
		s.consumerApplicationUUID,
		domainrelation.Endpoint{
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		},
		"db",
	)
	c.Assert(err, tc.ErrorMatches, `.*registering relation.*`)
}

func (s *localConsumerWorkerSuite) TestRegisterConsumerRelationFailedToSaveMacaroon(c *tc.C) {
	defer s.setupMocks(c).Finish()

	token := tc.Must(c, application.NewUUID)
	consumingRelationUUID := tc.Must(c, relation.NewUUID)
	consumingApplicationUUID := tc.Must(c, application.NewUUID)
	mac := newMacaroon(c, "test")

	done := s.expectWorkerStartup()

	arg := params.RegisterConsumingRelationArg{
		ConsumerApplicationToken: consumingApplicationUUID.String(),
		SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
		RelationToken:            consumingRelationUUID.String(),
		OfferUUID:                s.offerUUID,
		Macaroons:                macaroon.Slice{s.macaroon},
		ConsumerApplicationEndpoint: params.RemoteEndpoint{
			Name:      "blog",
			Role:      charm.RoleRequirer,
			Interface: "blog",
		},
		OfferEndpointName: "db",
		ConsumeVersion:    1,
		BakeryVersion:     bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), arg).
		Return([]params.RegisterConsumingRelationResult{{
			Result: &params.ConsumingRelationDetails{
				Token:         token.String(),
				Macaroon:      mac,
				BakeryVersion: bakery.LatestVersion,
			},
		}}, nil)
	s.crossModelService.EXPECT().
		SaveMacaroonForRelation(gomock.Any(), consumingRelationUUID, mac).
		Return(internalerrors.Errorf("front fell off"))

	// When SaveMacaroonForRelation fails, the worker should immediately
	// notify the offering model to clean up the offer_connection that was
	// just created by RegisterRemoteRelations.
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: consumingApplicationUUID.String(),
			Macaroons:               macaroon.Slice{mac},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	_, err := w.registerConsumerRelation(c.Context(),
		consumingRelationUUID,
		s.offerUUID,
		consumingApplicationUUID,
		domainrelation.Endpoint{
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		},
		"db",
	)
	c.Assert(err, tc.ErrorMatches, `.*front fell off.*`)
}

// TestRegisterConsumerRelationSaveMacaroonFailsNotifiesOfferingModel tests the
// main fix for https://github.com/juju/juju/issues/21771.
// When the local removal worker deletes a relation WHILE the localConsumerWorker
// is registering it on the offering side, RegisterRemoteRelations succeeds
// (creating the offer_connection) but SaveMacaroonForRelation fails (FK
// constraint). The worker must immediately notify the offering model to clean up
// the orphaned offer_connection.
func (s *localConsumerWorkerSuite) TestRegisterConsumerRelationSaveMacaroonFailsNotifiesOfferingModel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)
	offeredAppToken := tc.Must(c, uuid.NewUUID).String()
	mac := newMacaroon(c, "test")

	s.crossModelService.EXPECT().
		GetApplicationUUIDByName(gomock.Any(), "bar").
		Return(s.consumerApplicationUUID, nil)

	s.remoteModelRelationClient.EXPECT().
		RegisterRemoteRelations(gomock.Any(), params.RegisterConsumingRelationArg{
			ConsumerApplicationToken: s.consumerApplicationUUID.String(),
			SourceModelTag:           names.NewModelTag(s.consumerModelUUID.String()).String(),
			RelationToken:            consumingRelationUUID.String(),
			OfferUUID:                s.offerUUID,
			Macaroons:                macaroon.Slice{s.macaroon},
			ConsumerApplicationEndpoint: params.RemoteEndpoint{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
			OfferEndpointName: "db",
			ConsumeVersion:    1,
			BakeryVersion:     bakery.LatestVersion,
		}).
		Return([]params.RegisterConsumingRelationResult{{
			Result: &params.ConsumingRelationDetails{
				Token:         offeredAppToken,
				Macaroon:      mac,
				BakeryVersion: bakery.LatestVersion,
			},
		}}, nil)

	// SaveMacaroonForRelation fails with FK constraint because the relation
	// has been deleted by the removal worker during registration.
	s.crossModelService.EXPECT().
		SaveMacaroonForRelation(gomock.Any(), consumingRelationUUID, mac).
		Return(internalerrors.Errorf("FOREIGN KEY constraint failed"))

	// Expect the worker to immediately notify the offering model to clean
	// up the offer_connection that was just created.
	publishDone := make(chan struct{})
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{mac},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).DoAndReturn(func(ctx context.Context, evt params.RemoteRelationChangeEvent) error {
		defer close(publishDone)
		return nil
	})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Send the alive event. The worker will register the relation on the
	// offering side, but SaveMacaroonForRelation will fail.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	// Verify PublishRelationChange was called with ForceCleanup.
	select {
	case <-publishDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for PublishRelationChange to be called")
	}
}

func (s *localConsumerWorkerSuite) TestHandleRelationConsumption(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Ensure that we create remote relation worker.
	names := w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 3)
	c.Check(names, tc.SameContents, []string{
		"offerer-relation:" + consumingRelationUUID.String(),
		"offerer-unit-relation:" + consumingRelationUUID.String(),
		"consumer-unit-relation:" + consumingRelationUUID.String(),
	})

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestHandleRelationConsumptionEnsureSingular(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelationMultiple(c, 2)

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil).Times(2)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Ensure that we create remote relation worker.
	names := w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 3)
	c.Check(names, tc.SameContents, []string{
		"offerer-relation:" + consumingRelationUUID.String(),
		"offerer-unit-relation:" + consumingRelationUUID.String(),
		"consumer-unit-relation:" + consumingRelationUUID.String(),
	})

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	select {
	case <-s.offererRelationWorkerStarted:
		c.Fatalf("remote relation worker started more than once")
	case <-time.After(coretesting.ShortWait):
		// Wait briefly to ensure no second start arrives.
	}

	// Ensure that calling handleRelationConsumption again doesn't create
	// another remote relation worker.
	names = w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 3)
	c.Check(names, tc.SameContents, []string{
		"offerer-relation:" + consumingRelationUUID.String(),
		"offerer-unit-relation:" + consumingRelationUUID.String(),
		"consumer-unit-relation:" + consumingRelationUUID.String(),
	})

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestHandleRelationConsumptionRelationDying(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	publishDone := make(chan struct{})
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{s.macaroon},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).DoAndReturn(func(ctx context.Context, evt params.RemoteRelationChangeEvent) error {
		defer close(publishDone)
		return nil
	})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Dying,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Ensure that we create remote relation worker.
	names := w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 3)
	c.Check(names, tc.SameContents, []string{
		"offerer-relation:" + consumingRelationUUID.String(),
		"offerer-unit-relation:" + consumingRelationUUID.String(),
		"consumer-unit-relation:" + consumingRelationUUID.String(),
	})

	select {
	case <-publishDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for change to be published")
	}

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestHandleRelationConsumptionRelationDyingDischargeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{s.macaroon},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).
		Return(params.Error{
			Code:    params.CodeDischargeRequired,
			Message: "discharge required",
		})

	statusDone := make(chan struct{})
	s.crossModelService.EXPECT().
		SetRemoteApplicationOffererStatusByApplicationUUID(gomock.Any(), s.applicationUUID, status.StatusInfo{
			Status:  status.Error,
			Message: "offer permission revoked: discharge required",
		}).DoAndReturn(func(ctx context.Context, appUUID application.UUID, sts status.StatusInfo) error {
		defer close(statusDone)
		return nil
	})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Dying,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	select {
	case <-statusDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for change to be published")
	}
}

func (s *localConsumerWorkerSuite) TestHandleDischargeRequiredErrorWhilstDyingNonDischargeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	relationUUID := tc.Must(c, relation.NewUUID)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleDischargeRequiredErrorWhilstDying(c.Context(), internalerrors.Errorf("front fell off"), relationUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestNotifyOfferPermissionDeniedDischargeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	s.crossModelService.EXPECT().
		SetRemoteApplicationOffererStatusByApplicationUUID(gomock.Any(), s.applicationUUID, status.StatusInfo{
			Status:  status.Error,
			Message: "offer permission revoked: discharge required",
		}).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleDischargeRequiredErrorWhilstDying(c.Context(), params.Error{
		Code:    params.CodeDischargeRequired,
		Message: "discharge required",
	}, consumingRelationUUID)
	c.Assert(err, tc.ErrorIs, ErrPermissionRevokedWhilstDying)
}

func (s *localConsumerWorkerSuite) TestHandleSecretRevisionChange(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	secretUpdated := make(chan struct{})
	uri := coresecrets.NewURI()
	s.crossModelService.EXPECT().UpdateRemoteSecretRevision(gomock.Any(), uri, 666, s.applicationUUID).
		DoAndReturn(func(ctx context.Context, uri *coresecrets.URI, revision int, appUUID application.UUID) error {
			defer close(secretUpdated)
			return nil
		})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended:    false,
		InScopeUnits: 0,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	select {
	case s.secretRevisionChanges <- []watcher.SecretRevisionChange{{
		URI:      uri,
		Revision: 666,
	}}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending secret revision change")
	}

	select {
	case <-secretUpdated:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for secret to be updated")
	}

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChange(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           consumingRelationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Force the offerer relation worker to be created, so that we can
	// test the relation dead logic.
	known, err := w.ensureOffererRelationWorker(c.Context(), consumingRelationUUID, w.applicationUUID, s.macaroon)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(known, tc.IsFalse)

	select {
	case <-s.offererRelationWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for offerer relation worker to be started")
	}

	err = w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: consumingRelationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangeNonNilApplicationSettings(c *tc.C) {
	s.testHandleConsumerUnitChangeApplicationSettings(c, map[string]string{"foo": "bar"}, map[string]any{"foo": "bar"})
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangeEmptyApplicationSettings(c *tc.C) {
	s.testHandleConsumerUnitChangeApplicationSettings(c, map[string]string{}, map[string]any{})
}

func (s *localConsumerWorkerSuite) testHandleConsumerUnitChangeApplicationSettings(c *tc.C, settings map[string]string, expected map[string]any) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           consumingRelationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ApplicationSettings:     expected,
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Force the offerer relation worker to be created, so that we can
	// test the relation dead logic.
	known, err := w.ensureOffererRelationWorker(c.Context(), consumingRelationUUID, w.applicationUUID, s.macaroon)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(known, tc.IsFalse)

	select {
	case <-s.offererRelationWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for offerer relation worker to be started")
	}

	err = w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID:        consumingRelationUUID,
			Life:                life.Alive,
			ApplicationSettings: settings,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangeNilUnitSettings(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           consumingRelationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Force the offerer relation worker to be created, so that we can
	// test the relation dead logic.
	known, err := w.ensureOffererRelationWorker(c.Context(), consumingRelationUUID, w.applicationUUID, s.macaroon)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(known, tc.IsFalse)

	select {
	case <-s.offererRelationWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for offerer relation worker to be started")
	}

	err = w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: consumingRelationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangeAlreadyDeadWithInScopeUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	consumingRelationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           consumingRelationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.runner.StopAndRemoveWorker(offererRelationWorkerName(consumingRelationUUID), c.Context().Done())
	c.Assert(internalerrors.Is(err, errors.NotFound), tc.IsTrue)

	err = w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: consumingRelationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangeAlreadyDeadWithNoInScopeUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           consumingRelationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		DepartedUnits: []int{3},
		UnitCount:     0, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(nil)

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended:    false,
		InScopeUnits: 0,
	}, nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Ensure that we create remote relation worker.
	names := w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 3)
	c.Check(names, tc.SameContents, []string{
		"offerer-relation:" + consumingRelationUUID.String(),
		"offerer-unit-relation:" + consumingRelationUUID.String(),
		"consumer-unit-relation:" + consumingRelationUUID.String(),
	})

	// Rip out the offerer relation worker to simulate it being dead.
	err := w.runner.StopAndRemoveWorker(offererRelationWorkerName(consumingRelationUUID), c.Context().Done())
	c.Assert(err, tc.ErrorIsNil)

	// Ensure that it is gone, otherwise we don't know if the next step
	// is valid.
	s.waitUntilWorkerIsGone(c, w.runner, offererRelationWorkerName(consumingRelationUUID))

	err = w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: consumingRelationUUID,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits: []int{3},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)

	// Ensure that we create remote relation worker.
	names = w.runner.WorkerNames()
	c.Assert(names, tc.HasLen, 0)

	workertest.CleanKill(c, w)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangePublishRelationChangeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	relationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           relationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(internalerrors.Errorf("front fell off"))

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: relationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorMatches, `.*front fell off.*`)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangePublishRelationChangeNotFoundError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	relationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           relationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(errors.NotFound)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: relationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleConsumerUnitChangePublishRelationChangeDispatchError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	relationUUID := tc.Must(c, relation.NewUUID)

	event := params.RemoteRelationChangeEvent{
		RelationToken:           relationUUID.String(),
		ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
		ChangedUnits: []params.RemoteRelationUnitChange{{
			UnitId: 0,
			Settings: map[string]any{
				"foo": "bar",
			},
		}},
		InScopeUnits:  []int{0, 1, 2},
		DepartedUnits: []int{3},
		UnitCount:     3, // This is the length of InScopeUnits.
		Macaroons:     macaroon.Slice{s.macaroon},
		BakeryVersion: bakery.LatestVersion,
	}

	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), event).
		Return(params.Error{
			Code:    params.CodeDischargeRequired,
			Message: "discharge required",
		})

	s.crossModelService.EXPECT().
		SetRemoteRelationSuspendedState(gomock.Any(), relationUUID, true, "Offer permission revoked").
		Return(nil)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	err := w.handleConsumerUnitChange(c.Context(), consumerunitrelations.RelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: relationUUID,
			Life:         life.Alive,
			UnitsSettings: []domainrelation.UnitSettings{{
				UnitID: 0,
				Settings: map[string]string{
					"foo": "bar",
				},
			}},
			AllUnits:     []int{0, 1, 2, 3},
			InScopeUnits: []int{0, 1, 2},
		},
		ConsumerApplicationUUID: s.consumerApplicationUUID,
		Macaroon:                s.macaroon,
	})
	c.Assert(params.ErrCode(err) == params.CodeDischargeRequired, tc.IsTrue)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeDyingRelation(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{}, nil)
	s.crossModelService.EXPECT().
		RemoveRelationWithRemoteOfferer(gomock.Any(), relationUUID, false, time.Duration(0)).
		DoAndReturn(func(context.Context, relation.UUID, bool, time.Duration) (removal.UUID, error) {
			close(sync)
			return "", nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Dying,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeDeadRelation(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{}, nil)
	s.crossModelService.EXPECT().
		RemoveRelationWithRemoteOfferer(gomock.Any(), relationUUID, false, time.Duration(0)).
		DoAndReturn(func(context.Context, relation.UUID, bool, time.Duration) (removal.UUID, error) {
			close(sync)
			return "", nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Dead,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeSuspendedRelation(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Suspended: false,
		}, nil)
	s.crossModelService.EXPECT().
		SetRemoteRelationSuspendedState(gomock.Any(), relationUUID, true, "front fell off").
		DoAndReturn(func(context.Context, relation.UUID, bool, string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
		Suspended:       new(true),
		SuspendedReason: "front fell off",
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeSuspendedRelationSameValue(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	unitNames := []unit.Name{"foo/0", "foo/1", "foo/2"}
	unitSettings := map[unit.Name]map[string]string{
		"foo/0": {
			"foo": "bar",
		},
		"foo/1": map[string]string(nil),
		"foo/2": map[string]string(nil),
	}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Suspended: true,
		}, nil)
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		DoAndReturn(func(context.Context, application.UUID, relation.UUID, map[string]string, map[unit.Name]map[string]string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
		Suspended:       new(true),
		SuspendedReason: "front fell off",
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

// TestHandleOffererRelationUnitChangeNoSuspendedState ensures a units change
// that does not carry the suspended state (all but the initial event from the
// remote relation units watcher) does not revert a locally suspended
// relation back to unsuspended.
func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeNoSuspendedState(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	unitNames := []unit.Name{"foo/0", "foo/1", "foo/2"}
	unitSettings := map[unit.Name]map[string]string{
		"foo/0": {
			"foo": "bar",
		},
		"foo/1": map[string]string(nil),
		"foo/2": map[string]string(nil),
	}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	// The local relation is already suspended.
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Suspended: true,
		}, nil)
	// The unit settings must still be processed. Note there is
	// deliberately no expectation for SetRemoteRelationSuspendedState:
	// an unexpected call would fail the test, which is exactly what
	// we are guarding against.
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		DoAndReturn(func(context.Context, application.UUID, relation.UUID, map[string]string, map[unit.Name]map[string]string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	// The change does not carry the suspended state, for example when
	// units leave scope as a consequence of the relation being suspended
	// on the offering side.
	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChange(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	unitNames := []unit.Name{"foo/0", "foo/1", "foo/2"}
	unitSettings := map[unit.Name]map[string]string{
		"foo/0": {
			"foo": "bar",
		},
		"foo/1": map[string]string(nil),
		"foo/2": map[string]string(nil),
	}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Life:      life.Alive,
			Suspended: false,
		}, nil)
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		DoAndReturn(func(context.Context, application.UUID, relation.UUID, map[string]string, map[unit.Name]map[string]string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeMissingLife(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	unitNames := []unit.Name{"foo/0", "foo/1", "foo/2"}
	unitSettings := map[unit.Name]map[string]string{
		"foo/0": {
			"foo": "bar",
		},
		"foo/1": map[string]string(nil),
		"foo/2": map[string]string(nil),
	}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Life:      life.Alive,
			Suspended: false,
		}, nil)
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		DoAndReturn(func(context.Context, application.UUID, relation.UUID, map[string]string, map[unit.Name]map[string]string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeNoUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	unitNames := []unit.Name{}
	unitSettings := map[unit.Name]map[string]string{}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Life:      life.Alive,
			Suspended: false,
		}, nil)
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		DoAndReturn(func(context.Context, application.UUID, relation.UUID, map[string]string, map[unit.Name]map[string]string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeLeaveScope(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	relationUnitUUID := tc.Must(c, relation.NewUnitUUID)
	unitNames := []unit.Name{"foo/0", "foo/1", "foo/2"}
	unitSettings := map[unit.Name]map[string]string{
		"foo/0": {
			"foo": "bar",
		},
		"foo/1": map[string]string(nil),
		"foo/2": map[string]string(nil),
	}
	applicationSettings := map[string]string{
		"foo": "bar",
	}

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		Return(domainrelation.RelationDetails{
			UUID:      relationUUID,
			Life:      life.Alive,
			Suspended: false,
		}, nil)
	s.crossModelService.EXPECT().
		EnsureUnitsExist(gomock.Any(), s.applicationUUID, unitNames).
		Return(nil)
	s.crossModelService.EXPECT().
		SetRelationRemoteApplicationAndUnitSettings(gomock.Any(), s.applicationUUID, relationUUID, applicationSettings, unitSettings).
		Return(nil)
	s.crossModelService.EXPECT().
		GetRelationUnitUUID(gomock.Any(), relationUUID, unit.Name("foo/3")).
		Return(relationUnitUUID, nil)
	s.crossModelService.EXPECT().
		LeaveScope(gomock.Any(), relationUnitUUID).
		DoAndReturn(func(context.Context, relation.UnitUUID) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationUnitChanges <- offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ApplicationSettings:    applicationSettings,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: 0,
			Settings: map[string]string{
				"foo": "bar",
			},
		}, {
			UnitID: 1,
		}, {
			UnitID: 2,
		}},
		DeprecatedDepartedUnits: []int{3},
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationUnitChangeInvalidUnitInt(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		DoAndReturn(func(ctx context.Context, u relation.UUID) (domainrelation.RelationDetails, error) {
			return domainrelation.RelationDetails{
				UUID:      relationUUID,
				Life:      life.Alive,
				Suspended: false,
			}, nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	err := w.handleOffererRelationUnitChange(c.Context(), offererunitrelations.RelationUnitChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		ChangedUnits: []offererunitrelations.UnitChange{{
			UnitID: -1,
			Settings: map[string]string{
				"foo": "bar",
			},
		}},
	})
	c.Assert(err, tc.ErrorMatches, `.*parsing unit names.*`)

	err = workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationChangeDying(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		RemoveRelationWithRemoteOfferer(gomock.Any(), relationUUID, false, time.Duration(0)).
		DoAndReturn(func(context.Context, relation.UUID, bool, time.Duration) (removal.UUID, error) {
			close(sync)
			return "", nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationChanges <- offererrelations.RelationChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Dying,
		Suspended:              false,
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.
	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationChangeAlive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		SetRemoteRelationSuspendedState(gomock.Any(), relationUUID, true, "front fell off").
		DoAndReturn(func(context.Context, relation.UUID, bool, string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationChanges <- offererrelations.RelationChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Life:                   life.Alive,
		Suspended:              true,
		SuspendedReason:        "front fell off",
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.
	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) TestHandleOffererRelationChangeMissingLife(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)

	done := s.expectWorkerStartup()

	sync := make(chan struct{})
	s.crossModelService.EXPECT().
		SetRemoteRelationSuspendedState(gomock.Any(), relationUUID, true, "front fell off").
		DoAndReturn(func(context.Context, relation.UUID, bool, string) error {
			close(sync)
			return nil
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for WatchOfferStatus to be called")
	}

	w.offererRelationChanges <- offererrelations.RelationChange{
		ConsumerRelationUUID:   relationUUID,
		OffererApplicationUUID: s.applicationUUID,
		Suspended:              true,
		SuspendedReason:        "front fell off",
	}

	select {
	case <-sync:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for ProcessRelationChange to be called")
	}

	// We don't want to test the full loop, just that we handle the change.
	// The rest of the logic is covered in other tests.
	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *localConsumerWorkerSuite) newLocalConsumerWorker(c *tc.C) *localConsumerWorker {
	return tc.Must1(c, NewLocalConsumerWorker, s.newLocalConsumerWorkerConfig(c)).(*localConsumerWorker)
}

func (s *localConsumerWorkerSuite) newLocalConsumerWorkerConfig(c *tc.C) LocalConsumerWorkerConfig {
	return LocalConsumerWorkerConfig{
		CrossModelService:          s.crossModelService,
		RemoteRelationClientGetter: s.remoteRelationClientGetter,
		OfferUUID:                  s.offerUUID,
		ApplicationName:            s.applicationName,
		ApplicationUUID:            s.applicationUUID,
		ConsumerModelUUID:          s.consumerModelUUID,
		OffererModelUUID:           s.offererModelUUID,
		ConsumeVersion:             1,
		Macaroon:                   s.macaroon,
		NewConsumerUnitRelationsWorker: func(consumerunitrelations.Config) (consumerunitrelations.ReportableWorker, error) {
			defer func() {
				select {
				case s.consumerUnitRelationsWorkerStarted <- struct{}{}:
				case <-c.Context().Done():
					c.Fatalf("timed out trying to send on consumerUnitRelationsWorkerStarted channel")
				}
			}()
			return newErrWorker(nil), nil
		},
		NewOffererUnitRelationsWorker: func(cfg offererunitrelations.Config) (offererunitrelations.ReportableWorker, error) {
			defer func() {
				select {
				case s.offererUnitRelationsWorkerStarted <- struct{}{}:
				case <-c.Context().Done():
					c.Fatalf("timed out trying to send on offererUnitRelationsWorkerStarted channel")
				}
			}()
			return newMacaroonErrWorker(cfg.Macaroon, cfg.ConsumerRelationUUID, cfg.ConsumerApplicationUUID), nil
		},
		NewOffererRelationsWorker: func(offererrelations.Config) (offererrelations.ReportableWorker, error) {
			defer func() {
				select {
				case s.offererRelationWorkerStarted <- struct{}{}:
				case <-c.Context().Done():
					c.Fatalf("timed out trying to send on offererRelationWorkerStarted channel")
				}
			}()
			return newErrWorker(nil), nil
		},
		Clock:  clock.WallClock,
		Logger: s.logger,
	}
}

func (s *localConsumerWorkerSuite) expectWorkerStartup() <-chan struct{} {
	done := make(chan struct{})

	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			return watchertest.NewMockStringsWatcher(s.relationLifeChanges), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			defer close(done)
			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	return done
}

func (s *localConsumerWorkerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	s.offererRelationWorkerStarted = make(chan struct{}, 1)
	s.offererUnitRelationsWorkerStarted = make(chan struct{}, 1)
	s.consumerUnitRelationsWorkerStarted = make(chan struct{}, 1)
	s.secretRevisionWatcherStarted = make(chan struct{}, 1)

	return ctrl
}

func (s *localConsumerWorkerSuite) waitForAllWorkersStarted(c *tc.C) {
	select {
	case <-s.consumerUnitRelationsWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for remote relation worker to be started")
	}

	select {
	case <-s.offererUnitRelationsWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for remote relation worker to be started")
	}

	select {
	case <-s.offererRelationWorkerStarted:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for remote relation worker to be started")
	}
}

func (s *localConsumerWorkerSuite) waitUntilWorkerIsGone(c *tc.C, runner *worker.Runner, names ...string) {
	unique := set.NewStrings(names...)

	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			workerNames := set.NewStrings(runner.WorkerNames()...)
			if workerNames.Intersection(unique).IsEmpty() {
				return
			}

		case <-c.Context().Done():
			c.Fatalf("timed out waiting for worker %q to be gone", names)
		}
	}
}

func (s *localConsumerWorkerSuite) waitForWorkerStarted(c *tc.C, runner *worker.Runner, names ...string) {
	unique := set.NewStrings(names...)

	timer := time.NewTicker(50 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			workerNames := set.NewStrings(runner.WorkerNames()...)
			if workerNames.Intersection(unique).Size() == unique.Size() {
				return
			}

		case <-c.Context().Done():
			c.Fatalf("timed out waiting for worker %q to be gone", names)
		}
	}
}

// TestRelationRemovedNotifiesOfferingModel tests the fix for
// https://github.com/juju/juju/issues/21771.
// When the local removal worker deletes a CMR relation before the
// localConsumerWorker can send the dying notification via the normal path,
// the worker should use the cached macaroon to notify the offering model.
func (s *localConsumerWorkerSuite) TestRelationRemovedNotifiesOfferingModel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	// First event: relation is alive. This triggers registerConsumerRelation
	// which caches the macaroon.
	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	// Second event: relation is gone (removal worker won the race).
	// Expect the worker to publish dying with ForceCleanup to the offering model.
	publishDone := make(chan struct{})
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{newMacaroon(c, "test")},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).DoAndReturn(func(ctx context.Context, evt params.RemoteRelationChangeEvent) error {
		defer close(publishDone)
		return nil
	})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(
		domainrelation.RelationDetails{}, relationerrors.RelationNotFound,
	)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Send the first event (relation alive) to cache the macaroon.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending first relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Send the second event (relation gone) to trigger the notification.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending second relation change")
	}

	// Verify that PublishRelationChange was called with ForceCleanup.
	select {
	case <-publishDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for PublishRelationChange to be called")
	}

	// Wait for the worker to be fully stopped before inspecting the cache:
	// the removal handling deletes from it after publishing.
	workertest.CleanKill(c, w)

	// The primary path does not consume the cached credential, so this
	// eviction must come from the removal handling once the relation is
	// confirmed gone.
	c.Check(w.relationMacaroons, tc.HasLen, 0)
}

// TestRelationRemovedNotifiesOfferingModelWithCachedMacaroon verifies that
// the offering model is notified of a locally removed relation even when the
// relation workers have already been stopped. The macaroon and consuming
// application UUID retained by the parent when the relation was registered
// are used, as no child worker is around to provide them. Skipping the
// notification in that case would leave the offering model's offer
// connection behind.
func (s *localConsumerWorkerSuite) TestRelationRemovedNotifiesOfferingModelWithCachedMacaroon(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	// First event: the relation is alive, which registers it and caches the
	// macaroon with the consuming application UUID.
	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	// Second event: the relation is gone and the offerer unit worker has
	// already been removed. The fallback must publish dying with ForceCleanup
	// using the cached credentials.
	publishDone := make(chan struct{})
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{newMacaroon(c, "test")},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).DoAndReturn(func(ctx context.Context, evt params.RemoteRelationChangeEvent) error {
		defer close(publishDone)
		return nil
	})

	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(
		domainrelation.RelationDetails{}, relationerrors.RelationNotFound,
	)

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Drive the registration through the real consumption path.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending first relation change")
	}

	s.waitForAllWorkersStarted(c)

	// The cache must hold the macaroon and consuming application UUID
	// recorded at registration.
	c.Assert(w.relationMacaroons, tc.HasLen, 1)
	c.Check(w.relationMacaroons[consumingRelationUUID], tc.DeepEquals, relationMacaroonInfo{
		macaroon:                 newMacaroon(c, "test"),
		consumingApplicationUUID: s.consumerApplicationUUID,
	})

	// A speculative removal handled for the still-alive relation must not
	// evict the cached credential.
	err := w.handleRelationRemoved(c.Context(), consumingRelationUUID, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(w.relationMacaroons, tc.HasLen, 1)

	// Simulate the race: the offerer unit worker is already gone when the
	// removal is observed.
	err = w.runner.StopAndRemoveWorker(offererUnitRelationWorkerName(consumingRelationUUID), c.Context().Done())
	c.Assert(err, tc.ErrorIsNil)

	// Send the second event (relation gone) to trigger the notification.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending second relation change")
	}

	select {
	case <-publishDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for PublishRelationChange to be called")
	}

	// Wait for the worker to be fully stopped before inspecting the cache:
	// the removal handling deletes from it after publishing.
	workertest.CleanKill(c, w)

	// The cached credential was consumed by the fallback notification.
	c.Check(w.relationMacaroons, tc.HasLen, 0)
}

func (s *localConsumerWorkerSuite) TestIsRelationWorkerDeadWhenRunnerDeadAndWorkerDying(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	w := s.newLocalConsumerWorker(c)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	workertest.CleanKill(c, w)

	dead, err := w.isRelationWorkerDead(c.Context(), tc.Must(c, relation.NewUUID))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(dead, tc.IsTrue)
}

// TestIsRelationWorkerDeadWhenContextCancelled verifies that
// isRelationWorkerDead returns true when the supplied context is cancelled
// before the runner can return the worker (ErrAborted path). This covers the
// race where CleanKill cancels the context while the loop is mid-way through
// handleRelationRemoved.
func (s *localConsumerWorkerSuite) TestIsRelationWorkerDeadWhenContextCancelled(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	cancelledCtx, cancel := context.WithCancel(c.Context())
	cancel()

	dead, err := w.isRelationWorkerDead(cancelledCtx, tc.Must(c, relation.NewUUID))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dead, tc.IsTrue)
}

// TestRelationRemovedWithoutOffererUnitWorker tests that when a relation is
// removed and no offerer unit relation worker or cached macaroon exists (e.g.
// the relation was never registered by this worker), the worker gracefully
// handles the situation without trying to notify the offering model.
func (s *localConsumerWorkerSuite) TestRelationRemovedWithoutOffererUnitWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	relationUUID := tc.Must(c, relation.NewUUID)
	done := make(chan struct{})

	ch := make(chan []string)
	s.crossModelService.EXPECT().
		WatchRelationsLifeSuspendedStatusForApplication(gomock.Any(), s.applicationUUID).
		DoAndReturn(func(ctx context.Context, i application.UUID) (watcher.StringsWatcher, error) {
			return watchertest.NewMockStringsWatcher(ch), nil
		})
	s.remoteRelationClientGetter.EXPECT().
		GetRemoteRelationClient(gomock.Any(), s.offererModelUUID).
		Return(s.remoteModelRelationClient, nil)

	s.remoteModelRelationClient.EXPECT().
		WatchOfferStatus(gomock.Any(), params.OfferArg{
			OfferUUID:     s.offerUUID,
			Macaroons:     macaroon.Slice{s.macaroon},
			BakeryVersion: bakery.LatestVersion,
		}).
		DoAndReturn(func(ctx context.Context, oa params.OfferArg) (watcher.OfferStatusWatcher, error) {
			ch := make(chan []watcher.OfferStatusChange)
			return watchertest.NewMockWatcher(ch), nil
		})

	// The relation is already gone. With no offerer unit worker or cached
	// macaroon, no PublishRelationChange is expected.
	s.crossModelService.EXPECT().
		GetRelationDetails(gomock.Any(), relationUUID).
		DoAndReturn(func(ctx context.Context, u relation.UUID) (domainrelation.RelationDetails, error) {
			close(done)
			return domainrelation.RelationDetails{}, relationerrors.RelationNotFound
		})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	// Force the creation of only the consumer unit worker (no offerer unit
	// worker). This simulates a restart where the offerer unit worker was
	// never created for this relation.
	w.runner.StartWorker(c.Context(), consumerUnitRelationWorkerName(relationUUID), func(ctx context.Context) (worker.Worker, error) {
		return newErrWorker(nil), nil
	})

	s.waitForWorkerStarted(c, w.runner,
		consumerUnitRelationWorkerName(relationUUID),
	)

	select {
	case ch <- []string{relationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting to send on application status channel")
	}

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for GetRelationDetails to be called")
	}

	// Consumer unit worker should be cleaned up.
	s.waitUntilWorkerIsGone(c, w.runner,
		consumerUnitRelationWorkerName(relationUUID),
	)

	err := workertest.CheckKill(c, w)
	c.Assert(err, tc.ErrorIsNil)
}

// TestPublishModelDying tests that when PublishModelDying is called
// (e.g. during model destruction), it sends ForceCleanup notifications
// for all relations that have offerer unit relation workers.
// This is the main fix for https://github.com/juju/juju/issues/21771.
func (s *localConsumerWorkerSuite) TestPublishModelDying(c *tc.C) {
	defer s.setupMocks(c).Finish()

	done := s.expectWorkerStartup()
	consumingRelationUUID := s.expectRegisterRemoteRelation(c)

	// Relation is alive. This triggers registerConsumerRelation which
	// starts the offerer unit relation worker with the macaroon.
	s.crossModelService.EXPECT().GetRelationDetails(gomock.Any(), consumingRelationUUID).Return(domainrelation.RelationDetails{
		UUID: consumingRelationUUID,
		Life: life.Alive,
		ID:   1,
		Key:  corerelationtesting.GenNewKey(c, "blog:blog foo:db"),
		Endpoints: []domainrelation.Endpoint{{
			ApplicationName: "foo",
			Relation: charm.Relation{
				Name:      "db",
				Role:      charm.RoleProvider,
				Interface: "db",
			},
		}, {
			ApplicationName: "bar",
			Relation: charm.Relation{
				Name:      "blog",
				Role:      charm.RoleRequirer,
				Interface: "blog",
			},
		}},
		Suspended: false,
	}, nil)

	// Expect the model dying notification with ForceCleanup=true.
	publishDone := make(chan struct{})
	s.remoteModelRelationClient.EXPECT().
		PublishRelationChange(gomock.Any(), params.RemoteRelationChangeEvent{
			RelationToken:           consumingRelationUUID.String(),
			Life:                    life.Dying,
			ApplicationOrOfferToken: s.consumerApplicationUUID.String(),
			Macaroons:               macaroon.Slice{newMacaroon(c, "test")},
			BakeryVersion:           bakery.LatestVersion,
			ForceCleanup:            new(true),
		}).DoAndReturn(func(ctx context.Context, evt params.RemoteRelationChangeEvent) error {
		defer close(publishDone)
		return nil
	})

	w := s.newLocalConsumerWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for worker to be started")
	}

	// Send the alive event to start the offerer unit workers.
	select {
	case s.relationLifeChanges <- []string{consumingRelationUUID.String()}:
	case <-c.Context().Done():
		c.Fatalf("timed out sending relation change")
	}

	s.waitForAllWorkersStarted(c)

	// Call PublishModelDying directly (simulating model destruction).
	err := w.PublishModelDying(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// Verify PublishRelationChange was called with ForceCleanup.
	select {
	case <-publishDone:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for PublishModelDying PublishRelationChange to be called")
	}

	workertest.CleanKill(c, w)
}

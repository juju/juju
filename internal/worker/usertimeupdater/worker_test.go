// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	"github.com/juju/juju/domain/access"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

type workerSuite struct {
	coretesting.BaseSuite
}

func TestWorkerSuite(t *testing.T) {
	defer goleak.VerifyNone(t)
	tc.Run(t, &workerSuite{})
}

func (s *workerSuite) TestInvalidConfig(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	for _, invalidate := range []func(*Config){
		func(config *Config) { config.AccessService = nil },
		func(config *Config) { config.Clock = nil },
		func(config *Config) { config.FlushInterval = 0 },
		func(config *Config) { config.FlushInterval = -time.Second },
		func(config *Config) { config.Logger = nil },
	} {
		config := Config{
			AccessService: service,
			Clock:         clock.WallClock,
			FlushInterval: time.Hour,
			Logger:        loggertesting.WrapCheckLog(c),
		}
		invalidate(&config)
		w, err := NewWorker(config)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
		c.Check(w, tc.IsNil)
	}
}

func (s *workerSuite) TestEmptyBatchDoesNotCallService(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	w.flush(c.Context())
}

func (s *workerSuite) TestQueuesAndCoalescesWithoutPersistence(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	before := time.Now().UTC()
	c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
	first := s.pending(w)[modelUUID][name]
	c.Check(first, tc.Not(tc.Before), before)
	c.Check(first.Location(), tc.Equals, time.UTC)
	c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
	pending := s.pending(w)
	c.Check(pending, tc.HasLen, 1)
	c.Check(pending[modelUUID], tc.HasLen, 1)
	c.Check(pending[modelUUID][name], tc.Not(tc.Before), first)
}

func (s *workerSuite) TestFlushClearsCommittedAndDroppedEntries(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	alice := usertesting.GenNewName(c, "alice")
	bob := usertesting.GenNewName(c, "bob")
	model1, model2 := tc.Must(c, model.NewUUID), tc.Must(c, model.NewUUID)
	c.Assert(w.UpdateLastModelLogin(c.Context(), alice, model1), tc.ErrorIsNil)
	c.Assert(w.UpdateLastModelLogin(c.Context(), bob, model1), tc.ErrorIsNil)
	c.Assert(w.UpdateLastModelLogin(c.Context(), alice, model2), tc.ErrorIsNil)
	pending := s.pending(w)
	results := []access.ModelLastLoginResult{
		{ModelUUID: model1, UserName: alice},
		{ModelUUID: model2, UserName: alice, Dropped: true},
	}
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), pending).Return(results, nil)
	w.flush(c.Context())
	c.Check(s.pending(w), tc.DeepEquals, map[model.UUID]map[user.Name]time.Time{
		model1: {bob: pending[model1][bob]},
	})

	remaining := s.pending(w)
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), remaining).Return([]access.ModelLastLoginResult{
		{ModelUUID: model1, UserName: bob},
	}, nil)
	w.flush(c.Context())
	c.Check(s.pending(w), tc.HasLen, 0)
}

func (s *workerSuite) TestNewLoginDuringFlushIsRetainedUnlessDropped(c *tc.C) {
	for _, drop := range []bool{false, true} {
		service := NewMockAccessService(gomock.NewController(c))
		w := s.newWorker(c, service, time.Hour)
		name := usertesting.GenNewName(c, "alice")
		modelUUID := tc.Must(c, model.NewUUID)
		c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
		snapshot := s.pending(w)
		started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		ctx, cancel := context.WithCancel(c.Context())
		defer cancel()
		service.EXPECT().UpdateLastModelLogin(gomock.Any(), snapshot).DoAndReturn(
			func(ctx context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
				close(started)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-release:
					return s.loginResults(logins, drop), nil
				}
			},
		)
		go func() {
			defer close(done)
			w.flush(ctx)
		}()
		<-started
		// Enqueuing must not wait for the database call to return.
		c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
		latest := s.pending(w)[modelUUID][name]
		c.Check(latest, tc.After, snapshot[modelUUID][name])
		close(release)
		<-done
		if drop {
			c.Check(s.pending(w), tc.HasLen, 0)
		} else {
			c.Check(s.pending(w), tc.DeepEquals, map[model.UUID]map[user.Name]time.Time{
				modelUUID: {name: latest},
			})
		}
	}
}

func (s *workerSuite) TestTimerFlushesAndRetriesPendingEntries(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	batches := make(chan map[model.UUID]map[user.Name]time.Time, 2)
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			batches <- logins
			return nil, errors.New("database unavailable")
		},
	)
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			batches <- logins
			return s.loginResults(logins, false), nil
		},
	)
	w := s.newWorker(c, service, time.Millisecond)
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
	first, second := <-batches, <-batches
	c.Check(first, tc.DeepEquals, second)
	c.Check(first[modelUUID], tc.HasLen, 1)
	w.Kill()
	c.Assert(w.Wait(), tc.ErrorIsNil)
	c.Check(s.pending(w), tc.HasLen, 0)
}

func (s *workerSuite) TestTimerClearsDroppedEntries(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	flushed := make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			close(flushed)
			return s.loginResults(logins, true), nil
		},
	)
	w := s.newWorker(c, service, time.Millisecond)
	c.Assert(w.UpdateLastModelLogin(c.Context(), usertesting.GenNewName(c, "alice"), tc.Must(c, model.NewUUID)), tc.ErrorIsNil)
	<-flushed
	w.Kill()
	c.Assert(w.Wait(), tc.ErrorIsNil)
	c.Check(s.pending(w), tc.HasLen, 0)
}

func (s *workerSuite) TestKillCancelsFlush(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	started, cancelled := make(chan struct{}), make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, _ map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		},
	)
	w := s.newWorker(c, service, time.Millisecond)
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	c.Assert(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
	<-started
	w.Kill()
	c.Assert(w.Wait(), tc.ErrorIsNil)
	<-cancelled
	c.Check(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIs, worker.ErrDead)
}

func (s *workerSuite) TestCancelledAndInvalidRequestsAreNotQueued(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	c.Check(w.UpdateLastModelLogin(ctx, name, modelUUID), tc.ErrorIs, context.Canceled)
	c.Check(w.UpdateLastModelLogin(c.Context(), user.Name{}, modelUUID), tc.ErrorIs, accesserrors.UserNameNotValid)
	c.Check(w.UpdateLastModelLogin(c.Context(), name, "invalid"), tc.ErrorIs, coreerrors.NotValid)
	c.Check(s.pending(w), tc.HasLen, 0)
}

func (s *workerSuite) TestCallerCancellationAfterQueueDoesNotDiscardLogin(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	ctx, cancel := context.WithCancel(c.Context())
	c.Assert(w.UpdateLastModelLogin(ctx, usertesting.GenNewName(c, "alice"), tc.Must(c, model.NewUUID)), tc.ErrorIsNil)
	cancel()
	pending := s.pending(w)
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), pending).DoAndReturn(
		func(ctx context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			c.Check(ctx.Err(), tc.ErrorIsNil)
			return s.loginResults(logins, false), nil
		},
	)
	w.flush(c.Context())
	c.Check(s.pending(w), tc.HasLen, 0)
}

func (s *workerSuite) TestConcurrentUpdates(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	w := s.newWorker(c, service, time.Hour)
	modelUUID := tc.Must(c, model.NewUUID)
	var wg sync.WaitGroup
	for i := range 20 {
		name := usertesting.GenNewName(c, fmt.Sprintf("user-%d", i))
		wg.Go(func() {
			c.Check(w.UpdateLastModelLogin(c.Context(), name, modelUUID), tc.ErrorIsNil)
		})
	}
	wg.Wait()
	c.Check(s.pending(w)[modelUUID], tc.HasLen, 20)
}

func (s *workerSuite) newWorker(c *tc.C, service AccessService, interval time.Duration) *userTimeUpdaterWorker {
	w, err := NewWorker(Config{
		AccessService: service,
		Clock:         clock.WallClock,
		FlushInterval: interval,
		Logger:        loggertesting.WrapCheckLog(c),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		w.Kill()
		c.Check(w.Wait(), tc.ErrorIsNil)
	})
	return w.(*userTimeUpdaterWorker)
}

func (s *workerSuite) pending(w *userTimeUpdaterWorker) map[model.UUID]map[user.Name]time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := make(map[model.UUID]map[user.Name]time.Time)
	for modelUUID, users := range w.pending {
		result[modelUUID] = maps.Clone(users)
	}
	return result
}

func (s *workerSuite) loginResults(logins map[model.UUID]map[user.Name]time.Time, dropped bool) []access.ModelLastLoginResult {
	var results []access.ModelLastLoginResult
	for modelUUID, users := range logins {
		for name := range users {
			results = append(results, access.ModelLastLoginResult{
				ModelUUID: modelUUID,
				UserName:  name,
				Dropped:   dropped,
			})
		}
	}
	return results
}

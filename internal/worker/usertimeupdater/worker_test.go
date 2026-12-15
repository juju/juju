// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"
	"testing"

	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	accesserrors "github.com/juju/juju/domain/access/errors"
	modelerrors "github.com/juju/juju/domain/model/errors"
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
	err := Config{}.Validate()
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "nil AccessService not valid")

	w, err := NewWorker(Config{})
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(w, tc.IsNil)
}

func (s *workerSuite) TestUpdateLastModelLogin(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	type contextKey struct{}
	ctx := context.WithValue(c.Context(), contextKey{}, "request")
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).DoAndReturn(
		func(ctx context.Context, _ user.Name, _ model.UUID) error {
			c.Check(ctx.Value(contextKey{}), tc.Equals, "request")
			return nil
		},
	)

	_, updater := s.newWorker(c, service)
	err := updater.UpdateLastModelLogin(ctx, name, modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *workerSuite) TestServiceErrorsDoNotStopWorker(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	_, updater := s.newWorker(c, service)

	for _, expected := range []error{
		accesserrors.UserNameNotValid,
		accesserrors.UserNotFound,
		modelerrors.NotFound,
	} {
		service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).Return(expected)
		err := updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
		c.Check(err, tc.ErrorIs, expected)
	}

	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).Return(nil)
	err := updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *workerSuite) TestUpdateWaitsForPersistence(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	started := make(chan struct{})
	release := make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).DoAndReturn(
		func(ctx context.Context, _ user.Name, _ model.UUID) error {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		},
	)
	_, updater := s.newWorker(c, service)
	done := make(chan error, 1)
	go func() {
		done <- updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	}()
	<-started
	select {
	case err := <-done:
		c.Fatalf("update returned before persistence completed: %v", err)
	default:
	}
	close(release)
	c.Assert(<-done, tc.ErrorIsNil)
}

func (s *workerSuite) TestCancelledContextDoesNotCallService(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	_, updater := s.newWorker(c, service)
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	err := updater.UpdateLastModelLogin(ctx, user.Name{}, tc.Must(c, model.NewUUID))
	c.Check(err, tc.ErrorIs, context.Canceled)
}

func (s *workerSuite) TestCancelInFlightUpdate(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).DoAndReturn(
		func(ctx context.Context, _ user.Name, _ model.UUID) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	)
	_, updater := s.newWorker(c, service)
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- updater.UpdateLastModelLogin(ctx, name, modelUUID)
	}()
	<-started
	cancel()
	c.Check(<-done, tc.ErrorIs, context.Canceled)
	<-cancelled

	// A caller abandoning its result must not block subsequent requests.
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).Return(nil)
	err := updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *workerSuite) TestCancelWhileWaitingForWorker(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	started := make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).DoAndReturn(
		func(ctx context.Context, _ user.Name, _ model.UUID) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		},
	)
	w, updater := s.newWorker(c, service)
	first := make(chan error, 1)
	go func() {
		first <- updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	}()
	<-started

	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	second := make(chan error, 1)
	go func() {
		second <- updater.UpdateLastModelLogin(ctx, name, modelUUID)
	}()
	cancel()
	c.Check(<-second, tc.ErrorIs, context.Canceled)
	w.Kill()
	c.Check(<-first, tc.ErrorIs, worker.ErrDead)
	c.Assert(w.Wait(), tc.ErrorIsNil)
}

func (s *workerSuite) TestKillCancelsInFlightUpdate(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).DoAndReturn(
		func(ctx context.Context, _ user.Name, _ model.UUID) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	)
	w, updater := s.newWorker(c, service)
	done := make(chan error, 1)
	go func() {
		done <- updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	}()
	<-started
	w.Kill()
	c.Check(<-done, tc.ErrorIs, worker.ErrDead)
	c.Assert(w.Wait(), tc.ErrorIsNil)
	<-cancelled

	err := updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Check(err, tc.ErrorIs, worker.ErrDead)
}

func (s *workerSuite) TestConcurrentUpdates(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	_, updater := s.newWorker(c, service)
	const requests = 10
	done := make(chan error, requests)
	for range requests {
		name := usertesting.GenNewName(c, "alice")
		modelUUID := tc.Must(c, model.NewUUID)
		service.EXPECT().UpdateLastModelLogin(gomock.Any(), name, modelUUID).Return(nil)
		go func() {
			done <- updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
		}()
	}
	for range requests {
		c.Assert(<-done, tc.ErrorIsNil)
	}
}

func (s *workerSuite) newWorker(c *tc.C, service AccessService) (worker.Worker, UserTimeUpdater) {
	w, err := NewWorker(Config{AccessService: service})
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		w.Kill()
		c.Check(w.Wait(), tc.ErrorIsNil)
	})
	var updater UserTimeUpdater
	err = output(w, &updater)
	c.Assert(err, tc.ErrorIsNil)
	return w, updater
}

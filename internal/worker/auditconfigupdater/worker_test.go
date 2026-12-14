// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package auditconfigupdater

import (
	"context"
	stdtesting "testing"
	time "time"

	gomock "github.com/canonical/gomock/gomock"
	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/auditlog"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/internal/testing"
)

type workerSuite struct {
	baseSuite

	states chan string
}

func TestWorkerSuite(t *stdtesting.T) {
	tc.Run(t, &workerSuite{})
}

func (s *workerSuite) TestNewWorker(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := auditlog.Config{}

	s.expectControllerConfigWatcher(c)

	worker, err := s.newWorker(cfg, nil)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, worker)

	s.ensureStartup(c)

	workertest.CleanKill(c, worker)
}

func (s *workerSuite) TestKillBeforeInitialEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	w := watchertest.NewMockStringsWatcher(make(chan []string))
	watching := make(chan struct{})
	s.controllerConfigService.EXPECT().WatchControllerConfig(gomock.Any()).DoAndReturn(func(context.Context) (watcher.StringsWatcher, error) {
		close(watching)
		return w, nil
	})

	u, err := s.newWorker(auditlog.Config{}, nil)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, u)
	select {
	case <-watching:
	case <-c.Context().Done():
		c.Fatal("timed out waiting for config watcher")
	}
	workertest.CleanKill(c, u)
	c.Assert(workertest.CheckKilled(c, w), tc.ErrorIsNil)
	c.Check(s.states, tc.HasLen, 0)
}

func (s *workerSuite) TestClosedChangesPreservesWatcherError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	changes := make(chan []string, 1)
	changes <- nil
	w := watchertest.NewMockStringsWatcher(changes)
	s.controllerConfigService.EXPECT().WatchControllerConfig(gomock.Any()).Return(w, nil)
	u, err := s.newWorker(auditlog.Config{}, nil)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, u)
	s.ensureStartup(c)
	close(changes)
	watcherErr := errors.New("config watcher failed")
	w.KillErr(watcherErr)
	c.Assert(workertest.CheckKilled(c, u), tc.ErrorIs, watcherErr)
}

func (s *workerSuite) TestNewWorkerUpdatedCurrentConfig(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := auditlog.Config{}

	ch := s.expectControllerConfigWatcher(c)

	controllerConfig := testing.FakeControllerConfig()
	controllerConfig[controller.AuditingEnabled] = true
	controllerConfig[controller.AuditLogCaptureArgs] = true
	controllerConfig[controller.AuditLogMaxSize] = "10MB"
	controllerConfig[controller.AuditLogMaxBackups] = 5
	controllerConfig[controller.AuditLogExcludeMethods] = "foo,bar"
	s.expectControllerConfigWithConfig(controllerConfig)

	worker, err := s.newWorker(cfg, func(c auditlog.Config) auditlog.AuditLog {
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, worker)

	s.ensureStartup(c)

	select {
	case ch <- []string{}:
	case <-time.After(testing.LongWait):
		c.Fatalf("timed out seeding initial event")
	}

	s.ensureChanged(c)

	current := worker.CurrentConfig()
	c.Assert(current, tc.DeepEquals, auditlog.Config{
		Enabled:        true,
		CaptureAPIArgs: true,
		MaxSizeMB:      10,
		MaxBackups:     5,
		ExcludeMethods: set.NewStrings("foo", "bar"),
	})

	workertest.CleanKill(c, worker)
}

func (s *workerSuite) newWorker(initial auditlog.Config, logFactory AuditLogFactory) (*updater, error) {
	return newWorker(s.controllerConfigService, initial, logFactory, s.states)
}

func (s *workerSuite) setupMocks(c *tc.C) *gomock.Controller {
	// Ensure we buffer the channel, this is because we might miss the
	// event if we're too quick at starting up.
	s.states = make(chan string, 1)

	return s.baseSuite.setupMocks(c)
}

func (s *workerSuite) ensureStartup(c *tc.C) {
	select {
	case state := <-s.states:
		c.Assert(state, tc.Equals, stateStarted)
	case <-time.After(testing.ShortWait * 10):
		c.Fatalf("timed out waiting for startup")
	}
}

func (s *workerSuite) ensureChanged(c *tc.C) {
	select {
	case state := <-s.states:
		c.Assert(state, tc.Equals, stateChanged)
	case <-time.After(testing.ShortWait * 10):
		c.Fatalf("timed out waiting for startup")
	}
}

func (s *workerSuite) expectControllerConfigWatcher(c *tc.C) chan []string {
	ch := make(chan []string)
	// Seed the initial event.
	go func() {
		select {
		case ch <- []string{}:
		case <-time.After(testing.LongWait):
			c.Fatalf("timed out seeding initial event")
		}
	}()

	watcher := watchertest.NewMockStringsWatcher(ch)

	s.controllerConfigService.EXPECT().WatchControllerConfig(gomock.Any()).Return(watcher, nil)

	return ch
}

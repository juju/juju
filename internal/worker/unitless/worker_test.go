// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	coreapplication "github.com/juju/juju/core/application"
	coreerrors "github.com/juju/juju/core/errors"
	corelife "github.com/juju/juju/core/life"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	domainapplication "github.com/juju/juju/domain/application"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	domainunitless "github.com/juju/juju/domain/unitless"
	"github.com/juju/juju/internal/scriptlet"
	"github.com/juju/juju/internal/testhelpers"
)

type workerSuite struct {
	testhelpers.IsolationSuite
}

func TestWorkerSuite(t *testing.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *testing.T) {
		tc.Run(t, &workerSuite{})
	})
}

func (s *workerSuite) TestConfigValidate(c *tc.C) {
	err := Config{}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil ScriptletService not valid")

	ctrl := gomock.NewController(c)
	scriptletService := NewMockScriptletService(ctrl)
	err = Config{ScriptletService: scriptletService}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil StatusService not valid")

	statusService := NewMockApplicationStatusService(ctrl)
	err = Config{
		ScriptletService: scriptletService,
		StatusService:    statusService,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil ApplicationInfoService not valid")

	infoService := &fakeApplicationInfoService{}
	err = Config{
		ScriptletService:       scriptletService,
		StatusService:          statusService,
		ApplicationInfoService: infoService,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil ApplicationConfigService not valid")

	configService := &fakeApplicationConfigService{}
	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil NewExecutor not valid")

	newExecutor := func(context.Context, ExecutorConfig) (Executor, error) {
		return nil, nil
	}
	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil Clock not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		MaxDuration:              time.Minute,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "nil Logger not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		Logger:                   newRecordingLogger(),
		MaxAllocs:                -1,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "negative MaxAllocs not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		Logger:                   newRecordingLogger(),
		MaxSteps:                 -1,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "negative MaxSteps not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		Logger:                   newRecordingLogger(),
		MaxDuration:              0,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "non-positive MaxDuration not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		Logger:                   newRecordingLogger(),
		MaxDuration:              -1,
	}.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Assert(err, tc.ErrorMatches, "non-positive MaxDuration not valid")

	err = Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor:              newExecutor,
		Clock:                    clock.WallClock,
		Logger:                   newRecordingLogger(),
		MaxDuration:              time.Minute,
	}.Validate()
	c.Assert(err, tc.ErrorIsNil)
}

func (s *workerSuite) TestWorkerDispatchesEventAndLogsIntents(c *tc.C) {
	ctrl := gomock.NewController(c)
	scriptletService := NewMockScriptletService(ctrl)
	statusService := NewMockApplicationStatusService(ctrl)
	statusService.EXPECT().SetApplicationStatusByUUID(gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	infoService := &fakeApplicationInfoService{
		getApplicationInfo: func(context.Context, coreapplication.UUID) (domainapplication.ApplicationInfo, error) {
			return domainapplication.ApplicationInfo{Name: "app"}, nil
		},
	}
	configService := &fakeApplicationConfigService{
		getApplicationConfig: func(context.Context, coreapplication.UUID) (internalcharm.Config, error) {
			return internalcharm.Config{"name": "app"}, nil
		},
	}
	applicationUUID := coreapplication.UUID("app-uuid-1")
	scriptletApp := domainunitless.ScriptletApplication{
		UUID: applicationUUID,
		Name: "app",
		Life: corelife.Alive,
		Sources: []domainunitless.ScriptSource{{
			LoadPath: "hooks.star",
			Source:   "def init(): pass",
		}},
	}
	event := domainunitless.Event{
		Name: "config_changed",
		Attrs: map[string]any{
			"message": "updated",
		},
	}
	appChanges := make(chan []string, 1)
	eventChanges := make(chan []string, 1)
	dyingChanges := make(chan struct{}, 1)
	dyingChanges <- struct{}{}
	eventWatchers := make(chan coreapplication.UUID, 1)

	scriptletService.EXPECT().WatchScriptletApplications(gomock.Any()).Return(
		watchertest.NewMockStringsWatcher(appChanges), nil,
	)
	scriptletService.EXPECT().GetScriptletApplication(gomock.Any(), applicationUUID).Return(
		scriptletApp, nil,
	)
	scriptletService.EXPECT().WatchScriptletApplication(gomock.Any(), applicationUUID).Return(
		watchertest.NewMockNotifyWatcher(dyingChanges), nil,
	)
	scriptletService.EXPECT().WatchApplicationEvents(gomock.Any(), applicationUUID).DoAndReturn(
		func(context.Context, coreapplication.UUID) (watcher.StringsWatcher, error) {
			eventWatchers <- applicationUUID
			return watchertest.NewMockStringsWatcher(eventChanges), nil
		},
	)
	scriptletService.EXPECT().GetScriptletEvent(gomock.Any(), applicationUUID, domainunitless.EventConfigChanged).Return(
		event, nil,
	)

	registry := globalEnv()
	executor := &fakeExecutor{
		handled:    make(chan domainunitless.Event, 1),
		collectors: registry.IntentCollectors(),
	}
	statusCollector := executor.collectors.Get[scriptlet.StatusCollector]()
	statusCollector.Set = true
	statusCollector.Status = "active"
	statusCollector.Message = "updated"
	executorConfigs := make(chan ExecutorConfig, 1)
	log := newRecordingLogger()
	maxAllocs := int64(12345)
	maxSteps := int64(67890)
	maxDuration := 5 * time.Second

	w, err := NewWorker(Config{
		ScriptletService:         scriptletService,
		StatusService:            statusService,
		ApplicationInfoService:   infoService,
		ApplicationConfigService: configService,
		NewExecutor: func(ctx context.Context, config ExecutorConfig) (Executor, error) {
			executorConfigs <- config
			return executor, nil
		},
		Clock:       clock.WallClock,
		MaxAllocs:   maxAllocs,
		MaxSteps:    maxSteps,
		MaxDuration: maxDuration,
		Logger:      log,
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	appChanges <- []string{applicationUUID.String()}
	executorConfig := waitFor(c, executorConfigs)
	c.Check(executorConfig.Scriptlet, tc.DeepEquals, scriptletApp)
	c.Check(executorConfig.MaxAllocs, tc.Equals, maxAllocs)
	c.Check(executorConfig.MaxSteps, tc.Equals, maxSteps)
	c.Check(executorConfig.MaxDuration, tc.Equals, maxDuration)
	c.Check(executorConfig.Logger, tc.NotNil)
	waitFor(c, eventWatchers)

	eventChanges <- []string{"config_changed"}
	handledEvent := waitFor(c, executor.handled)
	c.Check(handledEvent, tc.DeepEquals, event)
	log.waitFor(c, `scriptlet application "app-uuid-1" event "config_changed" intent: set-status`)

	workertest.CleanKill(c, w)
}

// fakeApplicationInfoService is a test double for ApplicationInfoService.
type fakeApplicationInfoService struct {
	getApplicationInfo func(context.Context, coreapplication.UUID) (domainapplication.ApplicationInfo, error)
}

func (s *fakeApplicationInfoService) GetApplicationInfo(
	ctx context.Context, applicationUUID coreapplication.UUID,
) (domainapplication.ApplicationInfo, error) {
	return s.getApplicationInfo(ctx, applicationUUID)
}

// fakeApplicationConfigService is a test double for ApplicationConfigService.
type fakeApplicationConfigService struct {
	getApplicationConfig func(context.Context, coreapplication.UUID) (internalcharm.Config, error)
}

func (s *fakeApplicationConfigService) GetApplicationConfigWithDefaults(
	ctx context.Context, applicationUUID coreapplication.UUID,
) (internalcharm.Config, error) {
	return s.getApplicationConfig(ctx, applicationUUID)
}

type fakeExecutor struct {
	handled    chan domainunitless.Event
	collectors *scriptlet.IntentCollectors
	err        error

	mu     sync.Mutex
	info   scriptlet.ApplicationInfo
	config scriptlet.ApplicationConfig
}

func (e *fakeExecutor) Handle(
	_ context.Context, event domainunitless.Event, info scriptlet.ApplicationInfo, config scriptlet.ApplicationConfig,
) (*scriptlet.IntentCollectors, error) {
	e.mu.Lock()
	e.info = info
	e.config = config
	e.mu.Unlock()
	// Signal only after recording so receivers see the recorded state.
	e.handled <- event
	if e.collectors != nil {
		return e.collectors, e.err
	}
	registry := globalEnv()
	return registry.IntentCollectors(), e.err
}

// lastInfo returns the application information of the most recently handled
// event.
func (e *fakeExecutor) lastInfo() scriptlet.ApplicationInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.info
}

// lastConfig returns the application config of the most recently handled
// event.
func (e *fakeExecutor) lastConfig() scriptlet.ApplicationConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.config
}

type recordingLogger struct {
	mu       sync.Mutex
	messages []string
	waiting  chan string
}

func newRecordingLogger() *recordingLogger {
	return &recordingLogger{
		waiting: make(chan string, 100),
	}
}

func (l *recordingLogger) Criticalf(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Errorf(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Warningf(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Infof(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Debugf(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Tracef(ctx context.Context, msg string, args ...any) {
	l.record(msg, args...)
}

func (l *recordingLogger) Logf(ctx context.Context, level logger.Level, labels logger.Labels, format string, args ...any) {
	l.record(format, args...)
}

func (l *recordingLogger) IsLevelEnabled(logger.Level) bool {
	return true
}

func (l *recordingLogger) Child(string, ...string) logger.Logger {
	return l
}

func (l *recordingLogger) GetChildByName(string) logger.Logger {
	return l
}

func (l *recordingLogger) Helper() {}

func (l *recordingLogger) record(msg string, args ...any) {
	formatted := fmt.Sprintf(msg, args...)
	l.mu.Lock()
	l.messages = append(l.messages, formatted)
	l.mu.Unlock()
	l.waiting <- formatted
}

func (l *recordingLogger) waitFor(c *tc.C, contains string) {
	for {
		msg := waitFor(c, l.waiting)
		if strings.Contains(msg, contains) {
			return
		}
	}
}

func waitFor[T any](c *tc.C, ch <-chan T) T {
	select {
	case value := <-ch:
		return value
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for value")
		var zero T
		return zero
	}
}

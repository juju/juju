// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"
	"errors"
	"time"

	"github.com/juju/clock"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/logger"
	corestatus "github.com/juju/juju/core/status"
	"github.com/juju/juju/core/watcher"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	domainunitless "github.com/juju/juju/domain/unitless"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/scriptlet"
)

type applicationRunnerConfig struct {
	ApplicationUUID  coreapplication.UUID
	ScriptletService ScriptletService
	InfoService      ApplicationInfoService
	StatusService    ApplicationStatusService
	NewExecutor      ExecutorFactory
	MaxAllocs        int64
	MaxSteps         int64
	MaxDuration      time.Duration
	Clock            clock.Clock
	Logger           logger.Logger
}

type applicationRunner struct {
	catacomb catacomb.Catacomb
	config   applicationRunnerConfig

	charmUUID    corecharm.ID
	fallbackInfo scriptlet.ApplicationInfo
	eventWatcher watcher.StringsWatcher
	executor     Executor
}

func newApplicationRunner(config applicationRunnerConfig) (worker.Worker, error) {
	r := &applicationRunner{
		config: config,
	}
	if err := catacomb.Invoke(catacomb.Plan{
		Name: "scriptlet-" + config.ApplicationUUID.String(),
		Site: &r.catacomb,
		Work: r.loop,
	}); err != nil {
		return nil, internalerrors.Capture(err)
	}
	return r, nil
}

// Kill is part of the worker.Worker interface.
func (r *applicationRunner) Kill() {
	r.catacomb.Kill(nil)
}

// Wait is part of the worker.Worker interface.
func (r *applicationRunner) Wait() error {
	return r.catacomb.Wait()
}

func (r *applicationRunner) loop() error {
	ctx := r.catacomb.Context(context.Background())
	log := r.config.Logger

	applicationUUID := r.config.ApplicationUUID

	log.Infof(ctx, "starting scriptlet application runner %q", applicationUUID)
	appWatcher, err := r.config.ScriptletService.WatchScriptletApplication(ctx, applicationUUID)
	if err != nil {
		return internalerrors.Errorf("watching scriptlet application %q: %w", applicationUUID, err)
	}
	if err := r.catacomb.Add(appWatcher); err != nil {
		return internalerrors.Capture(err)
	}

	// Wait for the subscription to be active before reading application state.
	select {
	case <-r.catacomb.Dying():
		return r.catacomb.ErrDying()
	case _, ok := <-appWatcher.Changes():
		if !ok {
			return internalerrors.New("scriptlet application watcher closed")
		}
	}

	application, stop, err := r.getScriptletApplication(ctx)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if stop {
		return nil
	}

	if err := r.startScriptlet(ctx, application); err != nil {
		return internalerrors.Capture(err)
	}

	for {
		select {
		case <-r.catacomb.Dying():
			return r.catacomb.ErrDying()

		case _, ok := <-appWatcher.Changes():
			if !ok {
				return internalerrors.New("scriptlet application watcher closed")
			}

			application, stop, err := r.getScriptletApplication(ctx)
			if err != nil {
				return internalerrors.Capture(err)
			}
			if stop {
				return nil
			}
			if application.CharmUUID == r.charmUUID {
				continue
			}

			log.Infof(ctx, "refreshing scriptlet application %q", applicationUUID)
			if err := worker.Stop(r.eventWatcher); err != nil {
				return internalerrors.Errorf("stopping scriptlet events for application %q: %w", applicationUUID, err)
			}
			if err := r.startScriptlet(ctx, application); err != nil {
				return internalerrors.Capture(err)
			}

		case eventNames, ok := <-r.eventWatcher.Changes():
			if !ok {
				return internalerrors.New("scriptlet event watcher closed")
			}

			for _, eventName := range eventNames {
				select {
				case <-r.catacomb.Dying():
					return r.catacomb.ErrDying()
				default:
				}

				if err := r.handleEvent(ctx, eventName); internalerrors.Is(err, applicationerrors.ApplicationNotFound) {
					log.Infof(ctx, "scriptlet application %q was removed, stopping runner", applicationUUID)
					return nil
				} else if err != nil {
					return internalerrors.Errorf(
						"handling scriptlet event %q for application %q: %w",
						eventName, applicationUUID, err,
					)
				}
			}
		}
	}
}

// getScriptletApplication returns the current scriptlet application and whether
// the runner should stop because it was removed, became a normal charm, or is
// no longer alive.
func (r *applicationRunner) getScriptletApplication(
	ctx context.Context,
) (domainunitless.ScriptletApplication, bool, error) {
	applicationUUID := r.config.ApplicationUUID
	log := r.config.Logger

	application, err := r.config.ScriptletService.GetScriptletApplication(ctx, applicationUUID)
	if internalerrors.Is(err, applicationerrors.ApplicationNotFound) {
		// The application was removed or its charm no longer has scriptlets,
		// so stop executing it.
		log.Infof(ctx, "scriptlet application %q not found, stopping runner", applicationUUID)
		return domainunitless.ScriptletApplication{}, true, nil
	} else if err != nil {
		return domainunitless.ScriptletApplication{}, false,
			internalerrors.Errorf("getting scriptlet application %q: %w", applicationUUID, err)
	}

	if life.IsNotAlive(application.Life) {
		log.Infof(ctx, "scriptlet application %q is no longer alive, stopping runner", applicationUUID)
		return application, true, nil
	}
	return application, false, nil
}

// getApplicationInfo returns the application information exposed by the
// juju.app builtin for the event being handled. When the lookup fails, the
// info recorded at startup is used; the error is returned for the caller
// to log.
func (r *applicationRunner) getApplicationInfo(ctx context.Context) (scriptlet.ApplicationInfo, error) {
	info, err := r.config.InfoService.GetApplicationInfo(ctx, r.config.ApplicationUUID)
	if err != nil {
		return r.fallbackInfo, err
	}
	return scriptlet.ApplicationInfo{
		Name:            info.Name,
		Revision:        info.Revision,
		RevisionPresent: info.RevisionPresent,
		Channel:         info.Channel,
	}, nil
}

// startScriptlet creates a fresh executor and event watcher. Restarting the
// watcher dispatches the initial config event to the refreshed charm.
func (r *applicationRunner) startScriptlet(
	ctx context.Context, application domainunitless.ScriptletApplication,
) error {
	applicationUUID := r.config.ApplicationUUID
	eventWatcher, err := r.config.ScriptletService.WatchApplicationEvents(ctx, applicationUUID)
	if err != nil {
		return internalerrors.Errorf("watching scriptlet events for application %q: %w", applicationUUID, err)
	}

	if err := r.catacomb.Add(eventWatcher); err != nil {
		return internalerrors.Capture(err)
	}

	executor, err := r.config.NewExecutor(ctx, ExecutorConfig{
		Scriptlet:   application,
		MaxAllocs:   r.config.MaxAllocs,
		MaxSteps:    r.config.MaxSteps,
		MaxDuration: r.config.MaxDuration,
		Logger:      NewStarformLogAdapter(r.config.Logger),
	})
	if err != nil {
		return internalerrors.Errorf("creating scriptlet executor for application %q: %w", applicationUUID, err)
	}
	r.charmUUID = application.CharmUUID
	// Fallback info, served if the application info lookup fails; the
	// name cannot be recovered from the UUID once the lookup is failing.
	r.fallbackInfo = scriptlet.ApplicationInfo{Name: application.Name}
	r.eventWatcher = eventWatcher
	r.executor = executor
	return nil
}

func (r *applicationRunner) handleEvent(ctx context.Context, eventName string) error {
	if eventName == "" {
		r.config.Logger.Warningf(ctx, "ignoring empty scriptlet event for application %q", r.config.ApplicationUUID)
		return nil
	}

	event, err := r.config.ScriptletService.GetScriptletEvent(
		ctx, r.config.ApplicationUUID, domainunitless.EventType(eventName))
	if err != nil {
		return internalerrors.Errorf("getting event snapshot: %w", err)
	}

	// Application information is fetched before scriptlet execution, so
	// juju.app can expose it without I/O.
	info, infoErr := r.getApplicationInfo(ctx)
	if infoErr != nil {
		r.config.Logger.Errorf(
			ctx, "getting application info for application %q: %v", r.config.ApplicationUUID, infoErr)
	}

	intents, err := r.executor.Handle(ctx, event, info)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			select {
			case <-r.catacomb.Dying():
				// Respect runner shutdown.
				r.config.Logger.Infof(
					ctx, "scriptlet event %q for application %q interrupted by shutdown",
					event.Name, r.config.ApplicationUUID)
				return nil
			default:
				// E.g. scriptlet timeout reached.
			}
		}
		r.config.Logger.Errorf(
			ctx, "executing scriptlet event %q for application %q: %v", event.Name, r.config.ApplicationUUID, err)
		if err := r.setStatus(ctx, corestatus.Error, err.Error()); err != nil {
			r.config.Logger.Errorf(
				ctx, "setting blocked status for application %q event %q: %v",
				r.config.ApplicationUUID, event.Name, err)
		}
		return nil
	}
	for _, intent := range intents {
		r.config.Logger.Infof(
			ctx, "scriptlet application %q event %q intent: %s", r.config.ApplicationUUID, event.Name, intent.Type)
	}
	if err := r.applyIntents(ctx, intents); err != nil {
		r.config.Logger.Errorf(
			ctx, "applying intents for application %q event %q: %v",
			r.config.ApplicationUUID, event.Name, err)
	}
	return nil
}

// applyIntents applies the given intents, logging and skipping unknown
// types. It returns the errors of any intents that failed to apply.
func (r *applicationRunner) applyIntents(ctx context.Context, intents []scriptlet.Intent) error {
	var errs []error
	for _, intent := range intents {
		switch intent.Type {
		case scriptlet.IntentSetStatus:
			if err := r.applySetStatusIntent(ctx, intent); err != nil {
				errs = append(errs, internalerrors.Errorf("applying intent %q: %w", intent.Type, err))
			}
		default:
			r.config.Logger.Warningf(ctx, "ignoring unknown intent type %q", intent.Type)
		}
	}
	return internalerrors.Join(errs...)
}

// applySetStatusIntent applies the given set-status intent.
func (r *applicationRunner) applySetStatusIntent(ctx context.Context, intent scriptlet.Intent) error {
	statusName, _ := intent.Args["status"].(string)
	message, _ := intent.Args["message"].(string)
	return r.setStatus(ctx, corestatus.Status(statusName), message)
}

// setStatus sets the given application's status and message.
func (r *applicationRunner) setStatus(ctx context.Context, status corestatus.Status, message string) error {
	return r.config.StatusService.SetApplicationStatusByUUID(
		ctx, r.config.ApplicationUUID,
		corestatus.StatusInfo{
			Status:  status,
			Message: message,
			Since:   new(r.config.Clock.Now()),
		},
	)
}

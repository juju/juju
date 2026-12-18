// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelworkermanager

import (
	"context"
	"fmt"
	"time"

	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	agentengine "github.com/juju/juju/agent/engine"
	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/http"
	"github.com/juju/juju/core/lease"
	"github.com/juju/juju/core/life"
	corelogger "github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/internal/pki"
	"github.com/juju/juju/internal/services"
	internalworker "github.com/juju/juju/internal/worker"
	"github.com/juju/juju/internal/worker/apiremoterelationcaller"
)

// MetricSink describes a way to unregister a model metrics collector. This
// ensures that we correctly tidy up after the removal of a model.
type MetricSink = agentengine.MetricSink

// ModelService provides access to the model services required by the
// apiserver.
type ModelService interface {
	// WatchActivatedModels returns a watcher that emits an event containing the model UUID
	// when a model becomes activated or an activated model receives an update.
	WatchActivatedModels(ctx context.Context) (watcher.StringsWatcher, error)

	// WatchModelRemovals returns a watcher that emits the UUIDs of models
	// removed from the controller. Its empty initial event signals that the
	// subscription is established.
	WatchModelRemovals(ctx context.Context) (watcher.StringsWatcher, error)

	// Model returns the model associated with the provided uuid.
	Model(ctx context.Context, uuid model.UUID) (model.Model, error)
}

// ModelMetrics defines a way to create metrics for a model.
type ModelMetrics interface {
	ForModel(names.ModelTag) MetricSink
}

// GetControllerConfigFunc is a function that returns the controller config,
// from the given service.
type GetControllerConfigFunc func(ctx context.Context, domainServices services.DomainServices) (controller.Config, error)

// NewModelConfig holds the information required by the NewModelWorkerFunc
// to start the workers for the specified model
type NewModelConfig struct {
	Authority                     pki.Authority
	ModelName                     string
	ModelQualifier                model.Qualifier
	ModelUUID                     string
	ModelType                     model.ModelType
	ModelMetrics                  MetricSink
	LoggerContext                 corelogger.LoggerContext
	ControllerConfig              controller.Config
	ProviderServicesGetter        ProviderServicesGetter
	DomainServices                services.DomainServices
	DomainServicesGetter          services.DomainServicesGetter
	LeaseManager                  lease.Manager
	HTTPClientGetter              http.HTTPClientGetter
	APIRemoteRelationClientGetter apiremoterelationcaller.APIRemoteCallerGetter
}

// NewModelWorkerFunc should return a worker responsible for running
// all a model's required workers; and for returning nil when there's
// no more model to manage.
type NewModelWorkerFunc func(config NewModelConfig) (worker.Worker, error)

// Config holds the dependencies and configuration necessary to run
// a model worker manager.
type Config struct {
	Authority                     pki.Authority
	Logger                        corelogger.Logger
	ModelMetrics                  ModelMetrics
	Mux                           *apiserverhttp.Mux
	NewModelWorker                NewModelWorkerFunc
	ErrorDelay                    time.Duration
	LogSinkGetter                 corelogger.ModelLogSinkGetter
	ProviderServicesGetter        ProviderServicesGetter
	DomainServicesGetter          services.DomainServicesGetter
	ModelService                  ModelService
	GetControllerConfig           GetControllerConfigFunc
	LeaseManager                  lease.Manager
	HTTPClientGetter              http.HTTPClientGetter
	APIRemoteRelationClientGetter apiremoterelationcaller.APIRemoteCallerGetter
}

// Validate returns an error if config cannot be expected to drive
// a functional model worker manager.
func (config Config) Validate() error {
	if config.Authority == nil {
		return errors.NotValidf("nil authority")
	}
	if config.Logger == nil {
		return errors.NotValidf("nil Logger")
	}
	if config.ModelService == nil {
		return errors.NotValidf("nil ModelService")
	}
	if config.ModelMetrics == nil {
		return errors.NotValidf("nil ModelMetrics")
	}
	if config.NewModelWorker == nil {
		return errors.NotValidf("nil NewModelWorker")
	}
	if config.LogSinkGetter == nil {
		return errors.NotValidf("nil LogSinkGetter")
	}
	if config.ErrorDelay <= 0 {
		return errors.NotValidf("non-positive ErrorDelay")
	}
	if config.ProviderServicesGetter == nil {
		return errors.NotValidf("nil ProviderServicesGetter")
	}
	if config.DomainServicesGetter == nil {
		return errors.NotValidf("nil DomainServicesGetter")
	}
	if config.GetControllerConfig == nil {
		return errors.NotValidf("nil GetControllerConfig")
	}
	if config.LeaseManager == nil {
		return errors.NotValidf("nil LeaseManager")
	}
	if config.HTTPClientGetter == nil {
		return errors.NotValidf("nil HTTPClientGetter")
	}
	if config.APIRemoteRelationClientGetter == nil {
		return errors.NotValidf("nil APIRemoteRelationClientGetter")
	}
	return nil
}

// New starts a new model worker manager.
func New(config Config) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Trace(err)
	}

	runner, err := worker.NewRunner(worker.RunnerParams{
		Name:          "model-worker-manager",
		IsFatal:       neverFatal,
		ShouldRestart: internalworker.ShouldRunnerRestart,
		MoreImportant: neverImportant,
		RestartDelay:  config.ErrorDelay,
		Logger:        internalworker.WrapLogger(config.Logger),
	})
	if err != nil {
		return nil, errors.Trace(err)
	}

	m := &modelWorkerManager{
		config: config,
		runner: runner,
	}

	if err := catacomb.Invoke(catacomb.Plan{
		Name: "model-worker-manager",
		Site: &m.catacomb,
		Work: m.loop,
		Init: []worker.Worker{
			m.runner,
		},
	}); err != nil {
		return nil, errors.Trace(err)
	}
	return m, nil
}

type modelWorkerManager struct {
	catacomb catacomb.Catacomb
	config   Config
	runner   *worker.Runner
}

// Kill satisfies the Worker interface.
func (m *modelWorkerManager) Kill() {
	m.catacomb.Kill(nil)
}

// Wait satisfies the Worker interface.
func (m *modelWorkerManager) Wait() error {
	return m.catacomb.Wait()
}

func (m *modelWorkerManager) loop() error {
	ctx, cancel := m.scopedContext()
	defer cancel()

	removalWatcher, err := m.config.ModelService.WatchModelRemovals(ctx)
	if err != nil {
		return errors.Annotate(err, "watching model removals")
	}
	if err := m.catacomb.Add(removalWatcher); err != nil {
		return errors.Trace(err)
	}

	// Establish the removal subscription before taking the activated-model
	// snapshot, so a model started from that snapshot cannot miss its removal.
	if _, err := eventsource.ConsumeInitialEvent(ctx, removalWatcher); err != nil {
		select {
		case <-m.catacomb.Dying():
			return m.catacomb.ErrDying()
		default:
			return errors.Annotate(err, "waiting for model removals watcher")
		}
	}

	activationWatcher, err := m.config.ModelService.WatchActivatedModels(ctx)
	if err != nil {
		return errors.Trace(err)
	}

	if err := m.catacomb.Add(activationWatcher); err != nil {
		return errors.Trace(err)
	}

	// Let the catacomb propagate watcher failures and clean shutdowns rather
	// than racing it with a synthetic error when a changes channel closes.
	activationChanges := activationWatcher.Changes()
	removalChanges := removalWatcher.Changes()
	for {
		select {
		case <-m.catacomb.Dying():
			return m.catacomb.ErrDying()

		case uuids, ok := <-activationChanges:
			if !ok {
				activationChanges = nil
				continue
			}
			for _, modelUUID := range uuids {
				if err := m.reconcileModel(ctx, modelUUID); err != nil {
					return errors.Trace(err)
				}
			}

		case uuids, ok := <-removalChanges:
			if !ok {
				removalChanges = nil
				continue
			}
			for _, modelUUID := range uuids {
				if err := m.reconcileModel(ctx, modelUUID); err != nil {
					return errors.Trace(err)
				}
			}
		}
	}
}

func (m *modelWorkerManager) reconcileModel(ctx context.Context, modelUUID string) error {
	model, err := m.config.ModelService.Model(ctx, model.UUID(modelUUID))

	// If the model is not found, it means two things, either it was removed or
	// more likely it was never activated. In either case, we don't need to
	// start a worker for it.
	if !internalworker.ShouldRunnerRestart(err) || model.Life == life.Dead {
		return m.modelRemoved(ctx, modelUUID)
	} else if err != nil {
		return errors.Trace(err)
	}

	cfg := NewModelConfig{
		Authority:      m.config.Authority,
		ModelName:      model.Name,
		ModelQualifier: model.Qualifier,
		ModelUUID:      modelUUID,
		ModelType:      model.ModelType,
		ModelMetrics:   m.config.ModelMetrics.ForModel(names.NewModelTag(modelUUID)),
	}

	// Creates a new worker func based on the model config.
	newWorker, err := m.newWorkerFuncFromConfig(ctx, cfg)
	if err != nil {
		return errors.Trace(err)
	}

	// If the worker is already running, this will return an AlreadyExists
	// error and the start function will not be called.
	if err := m.runner.StartWorker(ctx, modelUUID, func(ctx context.Context) (worker.Worker, error) {
		return newWorker(ctx)
	}); !errors.Is(err, errors.AlreadyExists) {
		return errors.Trace(err)
	}

	return nil
}

func (m *modelWorkerManager) modelRemoved(ctx context.Context, modelUUID string) error {
	// Stop and remove the worker so the runner cannot restart it.
	if err := m.runner.StopAndRemoveWorker(modelUUID, ctx.Done()); err != nil && !errors.Is(err, errors.NotFound) {
		return errors.Annotatef(err, "removing model worker for %q", modelUUID)
	}
	return nil
}

func (m *modelWorkerManager) newWorkerFuncFromConfig(ctx context.Context, cfg NewModelConfig) (func(context.Context) (worker.Worker, error), error) {
	modelUUID := model.UUID(cfg.ModelUUID)
	modelName := fmt.Sprintf("%s/%s", cfg.ModelQualifier, cfg.ModelName)
	absoluteModelName := fmt.Sprintf("%q (%s)", modelName, modelUUID)

	// Get the provider domain services for the model.
	cfg.ProviderServicesGetter = m.config.ProviderServicesGetter

	cfg.LeaseManager = m.config.LeaseManager
	cfg.HTTPClientGetter = m.config.HTTPClientGetter
	cfg.APIRemoteRelationClientGetter = m.config.APIRemoteRelationClientGetter
	cfg.DomainServicesGetter = m.config.DomainServicesGetter

	// We don't want to get this in the start worker function because it
	// won't change. Hammering the domainservices getter to get the services
	// if the model worker is constantly restarting isn't helping anyone.
	// Especially if the model is in a bad state.
	domainServices, err := m.config.DomainServicesGetter.ServicesForModel(ctx, modelUUID)
	if err != nil {
		return nil, errors.Annotate(err, "unable to get domain services")
	}
	cfg.DomainServices = domainServices

	// LoggerContext for the model worker, this is then used for all
	// logging.
	cfg.LoggerContext, err = m.config.LogSinkGetter.GetLoggerContext(ctx, modelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}

	return func(ctx context.Context) (worker.Worker, error) {
		m.config.Logger.Debugf(ctx, "starting workers for model %s", absoluteModelName)

		// Get the controller config for the model worker so that we correctly
		// handle the case where the controller config changes between model
		// worker restarts.
		controllerConfig, err := m.config.GetControllerConfig(ctx, domainServices)
		if err != nil {
			return nil, errors.Annotate(err, "unable to get controller config")
		}
		cfg.ControllerConfig = controllerConfig

		worker, err := m.config.NewModelWorker(cfg)
		if err != nil {
			return nil, errors.Annotatef(err, "cannot manage model %s", absoluteModelName)
		}
		return worker, nil
	}, nil
}

func (m *modelWorkerManager) scopedContext() (context.Context, context.CancelFunc) {
	return context.WithCancel(m.catacomb.Context(context.Background()))
}

func neverFatal(error) bool {
	return false
}

func neverImportant(error, error) bool {
	return false
}

// Report shows up in the dependency engine report.
func (m *modelWorkerManager) Report(ctx context.Context) map[string]any {
	if m.runner == nil {
		return nil
	}
	return m.runner.Report(ctx)
}

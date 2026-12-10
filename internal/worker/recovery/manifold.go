// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"

	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/worker/gate"
)

// FinaliserFunc runs the substrate-specific recovery finalisation step.
// Manifold wiring selects [FinaliseMachine] for machine controllers or
// [FinaliseK8s] for Kubernetes controllers.
type FinaliserFunc func(context.Context, FinaliseDeps) error

// FinaliseDeps carries the resolved controller services and runtime startup
// values supplied to a substrate finaliser.
type FinaliseDeps struct {
	Controller      services.ControllerDomainServices
	Model           services.ModelDomainServices
	ProviderFactory providertracker.ProviderFactory
	ControllerModel coremodel.Model
	Params          internalrecovery.Params
	DataDir         string
	ControllerID    string
	AgentPassword   string
	APIPort         int
}

// ManifoldConfig supplies startup values directly from the provisioned agent.
type ManifoldConfig struct {
	BootstrapGateName   string
	DomainServicesName  string
	ProviderFactoryName string
	DataDir             string
	AgentPassword       string
	ControllerID        string
	APIPort             int
	Finalise            FinaliserFunc
	NewWorker           func(WorkerConfig) (worker.Worker, error)
	Logger              logger.Logger
}

// Validate checks dependencies before the manifold starts.
func (cfg ManifoldConfig) Validate() error {
	switch {
	case cfg.BootstrapGateName == "":
		return errors.Errorf("empty BootstrapGateName %w", coreerrors.NotValid)
	case cfg.DomainServicesName == "":
		return errors.Errorf("empty DomainServicesName %w", coreerrors.NotValid)
	case cfg.ProviderFactoryName == "":
		return errors.Errorf("empty ProviderFactoryName %w", coreerrors.NotValid)
	case cfg.DataDir == "":
		return errors.Errorf("empty DataDir %w", coreerrors.NotValid)
	case cfg.AgentPassword == "":
		return errors.Errorf("empty AgentPassword %w", coreerrors.NotValid)
	case cfg.ControllerID == "":
		return errors.Errorf("empty ControllerID %w", coreerrors.NotValid)
	case cfg.APIPort == 0:
		return errors.Errorf("missing APIPort %w", coreerrors.NotValid)
	case cfg.Finalise == nil:
		return errors.Errorf("nil Finalise %w", coreerrors.NotValid)
	case cfg.NewWorker == nil:
		return errors.Errorf("nil NewWorker %w", coreerrors.NotValid)
	case cfg.Logger == nil:
		return errors.Errorf("nil Logger %w", coreerrors.NotValid)
	}
	return nil
}

// Manifold returns the recovery finalisation manifold.
func Manifold(cfg ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{cfg.BootstrapGateName, cfg.DomainServicesName, cfg.ProviderFactoryName},
		Start:  cfg.start,
	}
}

func (cfg ManifoldConfig) start(ctx context.Context, getter dependency.Getter) (worker.Worker, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	params, err := internalrecovery.ReadParams(cfg.DataDir)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var unlocker gate.Unlocker
	if err := getter.Get(cfg.BootstrapGateName, &unlocker); err != nil {
		return nil, errors.Capture(err)
	}
	var controller services.ControllerDomainServices
	if err := getter.Get(cfg.DomainServicesName, &controller); err != nil {
		return nil, errors.Capture(err)
	}
	var domains services.DomainServicesGetter
	if err := getter.Get(cfg.DomainServicesName, &domains); err != nil {
		return nil, errors.Capture(err)
	}
	var factory providertracker.ProviderFactory
	if err := getter.Get(cfg.ProviderFactoryName, &factory); err != nil {
		return nil, errors.Capture(err)
	}
	controllerModel, err := controller.Model().ControllerModel(ctx)
	if err != nil {
		return nil, errors.Errorf("getting controller model for recovery worker: %w", err)
	}
	modelServices, err := domains.ServicesForModel(ctx, controllerModel.UUID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	deps := FinaliseDeps{
		Controller:      controller,
		Model:           modelServices,
		ProviderFactory: factory,
		ControllerModel: controllerModel,
		Params:          params,
		DataDir:         cfg.DataDir,
		ControllerID:    cfg.ControllerID,
		AgentPassword:   cfg.AgentPassword,
		APIPort:         cfg.APIPort,
	}
	return cfg.NewWorker(WorkerConfig{
		ArchivePath: params.ArchivePath,
		DataDir:     cfg.DataDir,
		Checksum:    params.SHA256,
		Operation:   func(ctx context.Context) error { return cfg.Finalise(ctx, deps) },
		FlagService: controller.Flag(),
		Unlocker:    unlocker,
		Logger:      cfg.Logger,
	})
}

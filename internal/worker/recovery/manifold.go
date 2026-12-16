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
	"github.com/juju/juju/internal/worker/bootstrap"
	"github.com/juju/juju/internal/worker/gate"
)

// ManifoldConfig supplies startup values directly from the provisioned agent.
type ManifoldConfig struct {
	BootstrapGateName   string
	DomainServicesName  string
	ProviderFactoryName string
	DataDir             string
	ControllerID        string
	APIPort             int
	NewWorker           func(WorkerConfig) (worker.Worker, error)
	Logger              logger.Logger
}

// Validate checks dependencies shared by both recovery manifolds.
func (cfg ManifoldConfig) Validate() error {
	if cfg.BootstrapGateName == "" {
		return errors.Errorf("empty BootstrapGateName %w", coreerrors.NotValid)
	}
	if cfg.DomainServicesName == "" {
		return errors.Errorf("empty DomainServicesName %w", coreerrors.NotValid)
	}
	if cfg.ProviderFactoryName == "" {
		return errors.Errorf("empty ProviderFactoryName %w", coreerrors.NotValid)
	}
	if cfg.DataDir == "" {
		return errors.Errorf("empty DataDir %w", coreerrors.NotValid)
	}
	if cfg.ControllerID == "" {
		return errors.Errorf("empty ControllerID %w", coreerrors.NotValid)
	}
	if cfg.APIPort == 0 {
		return errors.Errorf("missing APIPort %w", coreerrors.NotValid)
	}
	if cfg.NewWorker == nil {
		return errors.Errorf("nil NewWorker %w", coreerrors.NotValid)
	}
	if cfg.Logger == nil {
		return errors.Errorf("nil Logger %w", coreerrors.NotValid)
	}
	return nil
}

// MachineManifoldConfig supplies startup values for machine controller
// recovery finalisation.
type MachineManifoldConfig struct {
	ManifoldConfig
	AgentPassword          string
	RemoveBootstrapSSHKeys bootstrap.RemoveBootstrapSSHKeysFunc
}

// Validate checks dependencies before the machine recovery manifold starts.
func (cfg MachineManifoldConfig) Validate() error {
	if err := cfg.ManifoldConfig.Validate(); err != nil {
		return err
	}
	if cfg.AgentPassword == "" {
		return errors.Errorf("empty AgentPassword %w", coreerrors.NotValid)
	}
	if cfg.RemoveBootstrapSSHKeys == nil {
		return errors.Errorf("nil RemoveBootstrapSSHKeys %w", coreerrors.NotValid)
	}
	return nil
}

// MachineManifold returns the recovery finalisation manifold for machine
// controllers.
func MachineManifold(cfg MachineManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: cfg.inputs(),
		Start: func(ctx context.Context, getter dependency.Getter) (worker.Worker, error) {
			if err := cfg.Validate(); err != nil {
				return nil, errors.Capture(err)
			}
			deps, err := cfg.getDependencies(ctx, getter, coremodel.IAAS)
			if err != nil {
				return nil, errors.Capture(err)
			}
			finaliser, err := newMachineFinaliser(cfg, deps)
			if err != nil {
				return nil, errors.Capture(err)
			}
			return cfg.start(deps, finaliser)
		},
	}
}

// K8sManifold returns the recovery finalisation manifold for Kubernetes
// controllers.
func K8sManifold(cfg ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: cfg.inputs(),
		Start: func(ctx context.Context, getter dependency.Getter) (worker.Worker, error) {
			if err := cfg.Validate(); err != nil {
				return nil, errors.Capture(err)
			}
			deps, err := cfg.getDependencies(ctx, getter, coremodel.CAAS)
			if err != nil {
				return nil, errors.Capture(err)
			}
			return cfg.start(deps, newK8sFinaliser(cfg, deps))
		},
	}
}

func (cfg ManifoldConfig) inputs() []string {
	return []string{cfg.BootstrapGateName, cfg.DomainServicesName, cfg.ProviderFactoryName}
}

type manifoldDependencies struct {
	controller    services.ControllerDomainServices
	modelServices services.ModelDomainServices
	factory       providertracker.ProviderFactory
	modelUUID     coremodel.UUID
	params        internalrecovery.Params
	unlocker      gate.Unlocker
}

func (cfg ManifoldConfig) getDependencies(
	ctx context.Context,
	getter dependency.Getter,
	expectedType coremodel.ModelType,
) (*manifoldDependencies, error) {
	params, err := internalrecovery.ReadParams(cfg.DataDir)
	if err != nil {
		return nil, errors.Capture(err)
	}
	deps := &manifoldDependencies{params: params}
	if err := getter.Get(cfg.BootstrapGateName, &deps.unlocker); err != nil {
		return nil, errors.Capture(err)
	}
	if err := getter.Get(cfg.DomainServicesName, &deps.controller); err != nil {
		return nil, errors.Capture(err)
	}
	var domains services.DomainServicesGetter
	if err := getter.Get(cfg.DomainServicesName, &domains); err != nil {
		return nil, errors.Capture(err)
	}
	if err := getter.Get(cfg.ProviderFactoryName, &deps.factory); err != nil {
		return nil, errors.Capture(err)
	}
	controllerModel, err := deps.controller.Model().ControllerModel(ctx)
	if err != nil {
		return nil, errors.Errorf("getting controller model for recovery worker: %w", err)
	}
	if controllerModel.ModelType != expectedType {
		return nil, errors.Errorf(
			"expected %q controller model type for recovery, got %q",
			expectedType, controllerModel.ModelType,
		)
	}
	deps.modelUUID = controllerModel.UUID
	deps.modelServices, err = domains.ServicesForModel(ctx, deps.modelUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return deps, nil
}

func (cfg ManifoldConfig) start(deps *manifoldDependencies, finaliser Finaliser) (worker.Worker, error) {
	return cfg.NewWorker(WorkerConfig{
		ArchivePath: deps.params.ArchivePath,
		DataDir:     cfg.DataDir,
		Checksum:    deps.params.SHA256,
		Finaliser:   finaliser,
		FlagService: deps.controller.Flag(),
		Unlocker:    deps.unlocker,
		Logger:      cfg.Logger,
	})
}

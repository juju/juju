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
	"github.com/juju/juju/environs"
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
	switch {
	case cfg.BootstrapGateName == "":
		return errors.Errorf("empty BootstrapGateName %w", coreerrors.NotValid)
	case cfg.DomainServicesName == "":
		return errors.Errorf("empty DomainServicesName %w", coreerrors.NotValid)
	case cfg.ProviderFactoryName == "":
		return errors.Errorf("empty ProviderFactoryName %w", coreerrors.NotValid)
	case cfg.DataDir == "":
		return errors.Errorf("empty DataDir %w", coreerrors.NotValid)
	case cfg.ControllerID == "":
		return errors.Errorf("empty ControllerID %w", coreerrors.NotValid)
	case cfg.APIPort == 0:
		return errors.Errorf("missing APIPort %w", coreerrors.NotValid)
	case cfg.NewWorker == nil:
		return errors.Errorf("nil NewWorker %w", coreerrors.NotValid)
	case cfg.Logger == nil:
		return errors.Errorf("nil Logger %w", coreerrors.NotValid)
	}
	return nil
}

// MachineManifoldConfig supplies startup values for machine controller
// recovery finalisation.
type MachineManifoldConfig struct {
	ManifoldConfig
	AgentPassword          string
	RemoveBootstrapSSHKeys func([]string) error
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
			return cfg.start(ctx, getter, coremodel.IAAS, func(
				controller services.ControllerDomainServices,
				modelServices services.ModelDomainServices,
				factory providertracker.ProviderFactory,
				controllerModel coremodel.Model,
				params internalrecovery.Params,
			) func(context.Context) error {
				deps := machineFinalisationDeps{
					controllerConfig: controller.ControllerConfig(),
					controllerNode:   controller.ControllerNode(),
					machines:         modelServices.Machine(),
					passwords:        modelServices.AgentPassword(),
					network:          modelServices.Network(),
					provider: providertracker.ProviderRunner[environs.BootstrapEnviron](
						factory, controllerModel.UUID.String(),
					),
					params:                 params,
					controllerID:           cfg.ControllerID,
					agentPassword:          cfg.AgentPassword,
					apiPort:                cfg.APIPort,
					removeBootstrapSSHKeys: cfg.RemoveBootstrapSSHKeys,
				}
				return func(ctx context.Context) error {
					return finaliseMachineController(ctx, deps)
				}
			})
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
			return cfg.start(ctx, getter, coremodel.CAAS, func(
				controller services.ControllerDomainServices,
				modelServices services.ModelDomainServices,
				factory providertracker.ProviderFactory,
				controllerModel coremodel.Model,
				_ internalrecovery.Params,
			) func(context.Context) error {
				deps := k8sFinalisationDeps{
					controllerConfig: controller.ControllerConfig(),
					controllerNode:   controller.ControllerNode(),
					network:          modelServices.Network(),
					passwords:        modelServices.AgentPassword(),
					applications:     modelServices.Application(),
					serviceManager: providertracker.ProviderRunner[bootstrap.ServiceManager](
						factory, controllerModel.UUID.String(),
					),
					controllerID: cfg.ControllerID,
					dataDir:      cfg.DataDir,
					apiPort:      cfg.APIPort,
				}
				return func(ctx context.Context) error {
					return finaliseK8sController(ctx, deps)
				}
			})
		},
	}
}

func (cfg ManifoldConfig) inputs() []string {
	return []string{cfg.BootstrapGateName, cfg.DomainServicesName, cfg.ProviderFactoryName}
}

func (cfg ManifoldConfig) start(
	ctx context.Context,
	getter dependency.Getter,
	expectedType coremodel.ModelType,
	buildOp func(
		services.ControllerDomainServices,
		services.ModelDomainServices,
		providertracker.ProviderFactory,
		coremodel.Model,
		internalrecovery.Params,
	) func(context.Context) error,
) (worker.Worker, error) {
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
	if controllerModel.ModelType != expectedType {
		return nil, errors.Errorf(
			"expected %q controller model type for recovery, got %q",
			expectedType, controllerModel.ModelType,
		)
	}
	modelServices, err := domains.ServicesForModel(ctx, controllerModel.UUID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return cfg.NewWorker(WorkerConfig{
		ArchivePath: params.ArchivePath,
		DataDir:     cfg.DataDir,
		Checksum:    params.SHA256,
		Operation:   buildOp(controller, modelServices, factory, controllerModel, params),
		FlagService: controller.Flag(),
		Unlocker:    unlocker,
		Logger:      cfg.Logger,
	})
}

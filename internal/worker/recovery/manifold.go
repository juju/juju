// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"

	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/machine"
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
	GateName            string
	DomainServicesName  string
	ProviderFactoryName string
	DataDir             string
	AgentPassword       string
	ControllerID        string
	APIPort             int
	Logger              logger.Logger
}

// Validate checks dependencies before the manifold starts.
func (cfg ManifoldConfig) Validate() error {
	switch {
	case cfg.GateName == "":
		return errors.Errorf("empty GateName %w", coreerrors.NotValid)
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
	case cfg.Logger == nil:
		return errors.Errorf("nil Logger %w", coreerrors.NotValid)
	}
	return nil
}

// Manifold returns the recovery finalisation manifold.
func Manifold(cfg ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{cfg.GateName, cfg.DomainServicesName, cfg.ProviderFactoryName},
		Start: func(ctx context.Context, getter dependency.Getter) (worker.Worker, error) {
			if err := cfg.Validate(); err != nil {
				return nil, err
			}
			params, err := internalrecovery.ReadParams(cfg.DataDir)
			if err != nil {
				return nil, errors.Capture(err)
			}
			var unlocker gate.Unlocker
			if err := getter.Get(cfg.GateName, &unlocker); err != nil {
				return nil, err
			}
			var controller services.ControllerDomainServices
			if err := getter.Get(cfg.DomainServicesName, &controller); err != nil {
				return nil, err
			}
			var domains services.DomainServicesGetter
			if err := getter.Get(cfg.DomainServicesName, &domains); err != nil {
				return nil, err
			}
			var factory providertracker.ProviderFactory
			if err := getter.Get(cfg.ProviderFactoryName, &factory); err != nil {
				return nil, err
			}
			controllerModel, err := controller.Model().ControllerModel(ctx)
			if err != nil {
				return nil, errors.Capture(err)
			}
			modelServices, err := domains.ServicesForModel(ctx, controllerModel.UUID)
			if err != nil {
				return nil, errors.Capture(err)
			}
			operation := func(ctx context.Context) error {
				switch controllerModel.ModelType {
				case coremodel.CAAS:
					return finaliseK8sController(ctx, k8sFinalisationDeps{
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
					})
				case coremodel.IAAS:
					return finaliseMachineController(ctx, machineFinalisationDeps{
						controllerConfig: controller.ControllerConfig(),
						controllerNode:   controller.ControllerNode(),
						machines:         modelServices.Machine(),
						passwords:        modelServices.AgentPassword(),
						network:          modelServices.Network(),
						provider: providertracker.ProviderRunner[environs.BootstrapEnviron](
							factory, controllerModel.UUID.String(),
						),
						params:        params,
						controllerID:  cfg.ControllerID,
						agentPassword: cfg.AgentPassword,
						apiPort:       cfg.APIPort,
					})
				default:
					return errors.Errorf("unsupported recovery model type %q", controllerModel.ModelType)
				}
			}
			return NewWorker(WorkerConfig{
				ArchivePath: params.ArchivePath,
				DataDir:     cfg.DataDir,
				Checksum:    params.SHA256,
				Operation:   operation,
				FlagService: controller.Flag(),
				Unlocker:    unlocker,
				Logger:      cfg.Logger,
			})
		},
	}
}

type machineFinalisationDeps struct {
	controllerConfig       bootstrap.ControllerConfigService
	controllerNode         bootstrap.ControllerNodeService
	machines               bootstrap.MachineService
	passwords              bootstrap.AgentPasswordService
	network                bootstrap.NetworkService
	provider               func(context.Context) (environs.BootstrapEnviron, error)
	params                 internalrecovery.Params
	controllerID           string
	agentPassword          string
	apiPort                int
	removeBootstrapSSHKeys func([]string) error
}

// finaliseMachineController rebinds the replacement machine's passwords and
// publishes its API host ports before ordinary workers start.
func finaliseMachineController(ctx context.Context, deps machineFinalisationDeps) error {
	if deps.params.ControllerID != deps.controllerID {
		return errors.Errorf("recovery controller ID %q does not match agent %q", deps.params.ControllerID, deps.controllerID)
	}
	name := machine.Name(deps.params.ControllerID)
	machineID, err := deps.machines.GetMachineUUID(ctx, name)
	if err != nil {
		return errors.Capture(err)
	}
	id, displayName, err := deps.machines.GetInstanceIDAndName(ctx, machineID)
	if err != nil {
		return errors.Capture(err)
	}
	if id != deps.params.Node.BootstrapMachineInstanceId || displayName != deps.params.Node.BootstrapMachineDisplayName {
		return errors.New("recovered machine does not describe the replacement instance")
	}
	if err := deps.passwords.SetMachinePassword(ctx, name, deps.agentPassword); err != nil {
		return errors.Capture(err)
	}
	if err := deps.passwords.SetControllerNodePassword(ctx, deps.controllerID, deps.agentPassword); err != nil {
		return errors.Capture(err)
	}
	provider, err := deps.provider(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	finder, err := environs.NewBootstrapAddressFinder(provider, deps.params.Node.BootstrapMachineInstanceId)
	if err != nil {
		return errors.Capture(err)
	}
	addresses, err := finder.BootstrapControllerAddresses(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	config, err := deps.controllerConfig.ControllerConfig(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	if err := bootstrap.InitialiseAPIHostPorts(ctx, deps.controllerNode,
		deps.network, nil, deps.controllerID, coremodel.IAAS,
		config, addresses, deps.apiPort); err != nil {
		return errors.Capture(err)
	}
	removeKeys := deps.removeBootstrapSSHKeys
	if removeKeys == nil {
		removeKeys = bootstrap.DeleteBootstrapSSHKeys
	}
	return errors.Capture(removeKeys(deps.params.Node.BootstrapSSHAuthorizedKeys))
}

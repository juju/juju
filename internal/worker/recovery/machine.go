// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"

	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/worker/bootstrap"
)

type machineService interface {
	GetMachineUUID(context.Context, machine.Name) (machine.UUID, error)
	GetInstanceIDAndName(context.Context, machine.UUID) (instance.Id, string, error)
}

type machinePasswordService interface {
	SetMachinePassword(context.Context, machine.Name, string) error
	SetControllerNodePassword(context.Context, string, string) error
}

// FinaliseMachine returns a [FinaliserFunc] that rebinds the replacement
// machine's passwords, publishes its API host ports and removes bootstrap-only
// SSH keys.
func FinaliseMachine(removeBootstrapSSHKeys func([]string) error) FinaliserFunc {
	return func(ctx context.Context, deps FinaliseDeps) error {
		if deps.ControllerModel.ModelType != coremodel.IAAS {
			return errors.Errorf("expected machine controller model type for recovery, got %q", deps.ControllerModel.ModelType)
		}
		if removeBootstrapSSHKeys == nil {
			return errors.New("nil removeBootstrapSSHKeys")
		}
		return finaliseMachineController(ctx, machineFinalisationDeps{
			controllerConfig: deps.Controller.ControllerConfig(),
			controllerNode:   deps.Controller.ControllerNode(),
			machines:         deps.Model.Machine(),
			passwords:        deps.Model.AgentPassword(),
			network:          deps.Model.Network(),
			provider: providertracker.ProviderRunner[environs.BootstrapEnviron](
				deps.ProviderFactory, deps.ControllerModel.UUID.String(),
			),
			params:                 deps.Params,
			controllerID:           deps.ControllerID,
			agentPassword:          deps.AgentPassword,
			apiPort:                deps.APIPort,
			removeBootstrapSSHKeys: removeBootstrapSSHKeys,
		})
	}
}

type machineFinalisationDeps struct {
	controllerConfig       bootstrap.ControllerConfigService
	controllerNode         bootstrap.ControllerNodeService
	machines               machineService
	passwords              machinePasswordService
	network                bootstrap.NetworkService
	provider               func(context.Context) (environs.BootstrapEnviron, error)
	params                 internalrecovery.Params
	controllerID           string
	agentPassword          string
	apiPort                int
	removeBootstrapSSHKeys func([]string) error
}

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
	return errors.Capture(deps.removeBootstrapSSHKeys(deps.params.Node.BootstrapSSHAuthorizedKeys))
}

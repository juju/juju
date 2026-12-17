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
	"github.com/juju/juju/internal/worker/bootstrap"
)

// machineService identifies the recovered machine's cloud instance.
type machineService interface {
	// GetMachineUUID looks up the machine by its model-local name.
	GetMachineUUID(context.Context, machine.Name) (machine.UUID, error)
	// GetInstanceIDAndName returns the provider ID and display name.
	GetInstanceIDAndName(context.Context, machine.UUID) (instance.Id, string, error)
}

// machinePasswordService updates the credentials used by the replacement agent.
type machinePasswordService interface {
	// SetMachinePassword sets the agent password for the named machine.
	SetMachinePassword(context.Context, machine.Name, string) error
	// SetControllerNodePassword sets the password for the controller node.
	SetControllerNodePassword(context.Context, string, string) error
}

type machineFinaliser struct {
	controllerConfig       bootstrap.ControllerConfigService
	controllerNode         bootstrap.ControllerNodeService
	machines               machineService
	passwords              machinePasswordService
	network                bootstrap.NetworkService
	provider               providertracker.ProviderGetter[environs.BootstrapEnviron]
	instanceID             instance.Id
	displayName            string
	bootstrapSSHKeys       []string
	controllerID           string
	agentPassword          string
	apiPort                int
	removeBootstrapSSHKeys bootstrap.RemoveBootstrapSSHKeysFunc
}

func newMachineFinaliser(cfg MachineManifoldConfig, deps *manifoldDependencies) (*machineFinaliser, error) {
	if deps.params.ControllerID != cfg.ControllerID {
		return nil, errors.Errorf("recovery controller ID %q does not match agent %q", deps.params.ControllerID, cfg.ControllerID)
	}
	return &machineFinaliser{
		controllerConfig:       deps.controller.ControllerConfig(),
		controllerNode:         deps.controller.ControllerNode(),
		machines:               deps.modelServices.Machine(),
		passwords:              deps.modelServices.AgentPassword(),
		network:                deps.modelServices.Network(),
		provider:               providertracker.ProviderRunner[environs.BootstrapEnviron](deps.factory, deps.modelUUID.String()),
		instanceID:             deps.params.Node.BootstrapMachineInstanceId,
		displayName:            deps.params.Node.BootstrapMachineDisplayName,
		bootstrapSSHKeys:       deps.params.Node.BootstrapSSHAuthorizedKeys,
		controllerID:           cfg.ControllerID,
		agentPassword:          cfg.AgentPassword,
		apiPort:                cfg.APIPort,
		removeBootstrapSSHKeys: cfg.RemoveBootstrapSSHKeys,
	}, nil
}

// Finalise rebinds the replacement machine's passwords, publishes its API host
// ports and requests bootstrap-only SSH key removal.
// TODO(recovery): the production wiring is snap-confined, where
// RemoveBootstrapSSHKeys is a no-op, so host-side key cleanup remains
// pending; the completion marker must not claim the keys were removed.
func (f *machineFinaliser) Finalise(ctx context.Context) error {
	name := machine.Name(f.controllerID)
	if err := f.verifyInstance(ctx, name); err != nil {
		return errors.Capture(err)
	}
	if err := f.passwords.SetMachinePassword(ctx, name, f.agentPassword); err != nil {
		return errors.Capture(err)
	}
	if err := f.passwords.SetControllerNodePassword(ctx, f.controllerID, f.agentPassword); err != nil {
		return errors.Capture(err)
	}
	provider, err := f.provider(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	finder, err := environs.NewBootstrapAddressFinder(provider, f.instanceID)
	if err != nil {
		return errors.Capture(err)
	}
	addresses, err := finder.BootstrapControllerAddresses(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	if len(addresses) == 0 {
		return errors.New("replacement controller machine has no API addresses")
	}
	config, err := f.controllerConfig.ControllerConfig(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	if err := bootstrap.InitialiseAPIHostPorts(ctx, f.controllerNode,
		f.network, nil, f.controllerID, coremodel.IAAS,
		config, addresses, f.apiPort); err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(f.removeBootstrapSSHKeys(f.bootstrapSSHKeys))
}

func (f *machineFinaliser) verifyInstance(ctx context.Context, name machine.Name) error {
	machineID, err := f.machines.GetMachineUUID(ctx, name)
	if err != nil {
		return errors.Capture(err)
	}
	id, displayName, err := f.machines.GetInstanceIDAndName(ctx, machineID)
	if err != nil {
		return errors.Capture(err)
	}
	if id != f.instanceID || displayName != f.displayName {
		return errors.New("recovered machine does not describe the replacement instance")
	}
	return nil
}

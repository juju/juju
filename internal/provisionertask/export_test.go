// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package provisionertask

import (
	"maps"
	"sort"

	"github.com/juju/tc"

	apiprovisioner "github.com/juju/juju/api/agent/provisioner"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/rpc/params"
)

var ClassifyMachine = classifyMachine

// StuckMachines returns a copy of the retry counts. The task must be stopped
// before calling this, as only its loop goroutine accesses the map.
func StuckMachines(p ProvisionerTask) map[string]int {
	return maps.Clone(p.(*provisionerTask).stuckMachines)
}

// GetCopyAvailabilityZoneMachines returns a copy of p.(*provisionerTask).availabilityZoneMachines
func GetCopyAvailabilityZoneMachines(p ProvisionerTask) []AvailabilityZoneMachine {
	task := p.(*provisionerTask)
	task.machinesMutex.RLock()
	defer task.machinesMutex.RUnlock()
	// Sort to make comparisons in the tests easier.
	zoneMachines := task.availabilityZoneMachines
	sort.Slice(task.availabilityZoneMachines, func(i, j int) bool {
		switch {
		case zoneMachines[i].MachineIds.Size() < zoneMachines[j].MachineIds.Size():
			return true
		case zoneMachines[i].MachineIds.Size() == zoneMachines[j].MachineIds.Size():
			return zoneMachines[i].ZoneName < zoneMachines[j].ZoneName
		}
		return false
	})
	retvalues := make([]AvailabilityZoneMachine, len(zoneMachines))
	for i := range zoneMachines {
		retvalues[i] = *zoneMachines[i]
	}
	return retvalues
}

func SetupToStartMachine(
	c *tc.C,
	p ProvisionerTask,
	machine apiprovisioner.MachineProvisioner,
	version *semversion.Number,
	pInfoResult params.ProvisioningInfoResult,
) (environs.StartInstanceParams, error) {
	task := p.(*provisionerTask)
	modelConfig, err := task.controllerAPI.ModelConfig(c.Context())
	if err != nil {
		return environs.StartInstanceParams{}, err
	}
	return task.setupToStartMachine(c.Context(), machine, version, pInfoResult, modelConfig)
}

func QueueStartMachines(
	c *tc.C,
	p ProvisionerTask,
	machines ...apiprovisioner.MachineProvisioner,
) error {
	return p.(*provisionerTask).queueStartMachines(c.Context(), machines)
}

func WaitForProvisionerPoolIdle(c *tc.C, p ProvisionerTask) bool {
	return p.(*provisionerTask).wp.Idle(c.Context())
}

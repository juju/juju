// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package machine

import (
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/modelcmd"
)

var usageListMachinesSummary = `
Lists machines in a model.`[1:]

var usageListMachinesDetails = `
By default, the tabular format is used.
The columns are Machine, State, Address, Inst id, Base, AZ, and Message.
State is the machine agent's status; Message comes from instance status.
AZ is the backing instance's availability zone, when known.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/
`

const usageListMachinesExamples = `
     juju machines
`

// NewListMachineCommand returns a command that lists the machines in a model.
func NewListMachinesCommand() cmd.Command {
	return modelcmd.Wrap(newListMachinesCommand(nil))
}

func newListMachinesCommand(api statusAPI) *listMachinesCommand {
	listCmd := &listMachinesCommand{}
	listCmd.defaultFormat = "tabular"
	listCmd.api = api
	return listCmd
}

// listMachineCommand holds information about machines in a model.
type listMachinesCommand struct {
	baselistMachinesCommand
}

// Info implements Command.Info.
func (c *listMachinesCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "machines",
		Purpose:  usageListMachinesSummary,
		Doc:      usageListMachinesDetails,
		Aliases:  []string{"list-machines"},
		Examples: usageListMachinesExamples,
		SeeAlso: []string{
			"status",
		},
	})
}

// Init ensures the machines Command does not take arguments.
func (c *listMachinesCommand) Init(args []string) error {
	return cmd.CheckEmpty(args)
}

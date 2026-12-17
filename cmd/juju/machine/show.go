// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package machine

import (
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/modelcmd"
)

const showMachineCommandDoc = `
Show details for the named machines in the model. With no IDs, show all
machines. Unknown IDs are omitted. To see an LXD container, specify its
host machine ID and look under ` + "`containers`" + ` in the host's details.

The default format is ` + "`yaml`" + `. Use ` + "`--format`" + ` to choose
` + "`yaml`" + `, ` + "`tabular`" + `, or ` + "`json`" + `.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/machine/
`

const showMachineExamples = `
    juju show-machine 0
    juju show-machine 1 2 3
`

// NewShowMachineCommand returns a command that shows details on the specified machine[s].
func NewShowMachineCommand() cmd.Command {
	return modelcmd.Wrap(newShowMachineCommand(nil))
}

func newShowMachineCommand(api statusAPI) *showMachineCommand {
	showCmd := &showMachineCommand{}
	showCmd.defaultFormat = "yaml"
	showCmd.api = api
	return showCmd
}

// showMachineCommand struct holds details on the specified machine[s].
type showMachineCommand struct {
	baselistMachinesCommand
}

// Info implements Command.Info.
func (c *showMachineCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "show-machine",
		Args:     "[<machine-id> ...]",
		Purpose:  "Show a machine's status.",
		Doc:      showMachineCommandDoc,
		Examples: showMachineExamples,
		SeeAlso: []string{
			"add-machine",
		},
	})
}

// Init captures machineId's to show from CL args.
func (c *showMachineCommand) Init(args []string) error {
	c.machineIds = args
	return nil
}

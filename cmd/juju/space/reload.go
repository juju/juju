// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package space

import (
	"strings"

	"github.com/juju/errors"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
)

// NewListCommand returns a command used to list spaces.
func NewReloadCommand() modelcmd.ModelCommand {
	return modelcmd.Wrap(&ReloadCommand{})
}

// listCommand displays a list of all spaces known to Juju.
type ReloadCommand struct {
	SpaceCommandBase
}

const ReloadCommandDoc = `
The cloud determines whether the command reloads spaces or subnets. To check
the inventory after reloading, run ` + "`juju spaces`" + `.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/space/
`

const ReloadCommandExamples = `
	juju reload-spaces
`

// Info is defined on the cmd.Command interface.
func (c *ReloadCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "reload-spaces",
		Purpose:  "Refresh spaces or subnets from the model's cloud.",
		Doc:      strings.TrimSpace(ReloadCommandDoc),
		Examples: ReloadCommandExamples,
		SeeAlso: []string{
			"spaces",
			"add-space",
			"show-space",
			"move-to-space",
		},
	})
}

// Run implements Command.Run.
func (c *ReloadCommand) Run(ctx *cmd.Context) error {
	return c.RunWithSpaceAPI(ctx, func(api SpaceAPI, ctx *cmd.Context) error {
		err := api.ReloadSpaces(ctx)
		if err != nil {
			if errors.Is(err, errors.NotSupported) {
				ctx.Infof("cannot reload spaces: %v", err)
			}
			return block.ProcessBlockedError(errors.Annotate(err, "could not reload spaces"), block.BlockChange)
		}
		return nil
	})
}

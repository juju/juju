// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	"github.com/juju/juju/api/client/application"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
)

var usageUnexposeSummary = `
Removes exposure rules for an application.`[1:]

var usageUnexposeDetails = `
With no options, this clears the application's saved exposure rules.
On machine clouds, Juju uses these rules to manage access to open ports.

Use ` + "`--endpoints`" + ` to remove rules for a comma-delimited list of endpoints.
This keeps any separate default rule, which may then cover those endpoints.
Clear all rules and re-add the ones you want if you need to narrow the
default rule. Juju does not unexpose the controller application.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/application/
`[1:]

// NewUnexposeCommand returns a command to unexpose applications.
func NewUnexposeCommand() modelcmd.ModelCommand {
	return modelcmd.Wrap(&unexposeCommand{})
}

// unexposeCommand is responsible exposing applications.
type unexposeCommand struct {
	modelcmd.ModelCommandBase
	ApplicationName      string
	ExposedEndpointsList string

	api ApplicationExposeAPI
}

const unexposeCommandExample = `
    juju unexpose apache2

To remove named rules while keeping any default rule:

    juju unexpose apache2 --endpoints www

    juju unexpose apache2 --endpoints www,logs
`

func (c *unexposeCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "unexpose",
		Args:     "<application name>",
		Purpose:  usageUnexposeSummary,
		Doc:      usageUnexposeDetails,
		Examples: unexposeCommandExample,
		SeeAlso: []string{
			"expose",
		},
	})
}

func (c *unexposeCommand) SetFlags(f *gnuflag.FlagSet) {
	c.ModelCommandBase.SetFlags(f)
	f.StringVar(&c.ExposedEndpointsList, "endpoints", "", "Remove rules for this comma-delimited list of endpoints")
}

func (c *unexposeCommand) Init(args []string) error {
	if len(args) == 0 {
		return errors.New("no application name specified")
	}
	c.ApplicationName = args[0]
	return cmd.CheckEmpty(args[1:])
}

func (c *unexposeCommand) getAPI(ctx context.Context) (ApplicationExposeAPI, error) {
	if c.api != nil {
		return c.api, nil
	}
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return application.NewClient(root), nil
}

// Run changes the juju-managed firewall to hide any
// ports that were also explicitly marked by units as closed.
func (c *unexposeCommand) Run(ctx *cmd.Context) error {
	client, err := c.getAPI(ctx)
	if err != nil {
		return err
	}
	defer client.Close()

	endpoints := splitCommaDelimitedList(c.ExposedEndpointsList)
	return block.ProcessBlockedError(client.Unexpose(ctx, c.ApplicationName, endpoints), block.BlockChange)
}

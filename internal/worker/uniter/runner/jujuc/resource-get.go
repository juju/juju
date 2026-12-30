// Copyright 2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc

import (
	"fmt"

	"github.com/juju/errors"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
)

// NewResourceGetCmd creates a new ResourceGetCmd for the given hook context.
func NewResourceGetCmd(ctx Context) (cmd.Command, error) {
	return &ResourceGetCmd{ctx: ctx}, nil
}

// ResourceGetCmd provides the functionality of the resource-get command.
type ResourceGetCmd struct {
	cmd.CommandBase
	ctx ContextResources

	resourceName string
}

// TODO(ericsnow) Also provide an indicator of whether or not
// the resource has changed (in addition to the file path)?

// Info implements cmd.Command.
func (c ResourceGetCmd) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:    "resource-get",
		Args:    "<resource name>",
		Purpose: "Gets the local path of a named charm resource.",
		Doc: `
Run ` + "`resource-get <resource name>`" + ` in a charm hook to get a
unit-local pathname. For a file resource, the path points to the fetched
file. For an OCI image resource, the path points to a YAML file with image
details. The ` + "`registrypath`" + ` key contains the registry image reference.

Run the command whenever your hook needs the current resource, for example
during ` + "`install`" + ` and when handling ` + "`upgrade-charm`" + `. Each call
looks up the resource again. A path saved from an earlier call does not
tell you whether the application has since selected different content.
The command prints the path, not the revision.

Further reading: https://canonical.com/juju/docs/juju-cli/latest/reference/resource-charm/
`,
		Examples: `
    # resource-get software
    /var/lib/juju/agents/unit-resources-example-0/resources/software/software.zip
`,
	})
}

// Init implements cmd.Command.
func (c *ResourceGetCmd) Init(args []string) error {
	if len(args) < 1 {
		return errors.Errorf("missing required resource name")
	} else if err := cmd.CheckEmpty(args[1:]); err != nil {
		return errors.Trace(err)
	}
	c.resourceName = args[0]
	return nil
}

// Run implements cmd.Command.
func (c ResourceGetCmd) Run(ctx *cmd.Context) error {
	filePath, err := c.ctx.DownloadResource(ctx, c.resourceName)
	if err != nil {
		return errors.Annotate(err, "could not download resource")
	}

	if _, err := fmt.Fprint(ctx.Stdout, filePath); err != nil {
		return errors.Annotate(err, "could not write resource path to stdout")
	}
	return nil
}

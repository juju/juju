// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	"context"
	"fmt"

	modelgeneration "github.com/juju/juju/api/client/modelgeneration"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/rpc/params"
)

// TODO: update the docs
const addGenerationDoc = `
Add a new in-flight generation to the model.
`

const addGenerationExamples = `
Add a new generation with the specified name:

    juju add-generation mygen

Add a new generation to a specific model:

    juju add-generation mygen -m mymodel
`

type addCommand struct {
	modelcmd.ModelCommandBase
	api        AddGenerationAPI
	generation string
}

// NewAddCommand returns a new command to add a model generation.
func NewAddCommand() cmd.Command {
	return modelcmd.Wrap(&addCommand{})
}

// Info implements cmd.Command.
func (c *addCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "add-generation",
		Args:     "<name>",
		Purpose:  "Add a new generation to the model.",
		Doc:      addGenerationDoc,
		Examples: addGenerationExamples,
		// TODO: SeeAlso
	})
}

// Init implements cmd.Command.
func (c *addCommand) Init(args []string) error {
	if len(args) < 1 {
		return errors.New("generation name must be supplied")
	}
	if err := cmd.CheckEmpty(args[1:]); err != nil {
		return errors.Capture(err)
	}

	c.generation = args[0]
	return nil
}

// Run implements cmd.Command.
func (c *addCommand) Run(ctx *cmd.Context) error {
	api, err := c.newAPIClient(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	defer api.Close()

	result, err := api.AddGeneration(ctx, c.generation)
	if err != nil {
		if params.IsCodeUnauthorized(err) {
			common.PermissionsMessage(ctx.Stderr, "add a generation")
		}
		return errors.Capture(err)
	}
	logger.Debugf(ctx, "added generation %q (uuid %s, id %d)", result.Name, result.UUID, result.ID)
	_, err = fmt.Fprintf(ctx.Stdout, "Added generation %q (#%d)\n", result.Name, result.ID)
	return errors.Capture(err)
}

func (c *addCommand) newAPIClient(ctx *cmd.Context) (AddGenerationAPI, error) {
	if c.api != nil {
		return c.api, nil
	}
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Errorf("opening API connection: %w", err)
	}
	return modelgeneration.NewClient(root), nil
}

// AddGenerationAPI defines the ModelGeneration API client methods required by
// the add-generation command.
type AddGenerationAPI interface {
	// Close closes the underlying API connection.
	Close() error

	// AddGeneration adds a new in-flight generation to the model.
	AddGeneration(ctx context.Context, name string) (params.AddGenerationResult, error)
}

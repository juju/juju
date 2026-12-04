// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc

import (
	"fmt"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
)

// RelationListCommand implements the relation-list command.
type RelationListCommand struct {
	cmd.CommandBase
	ctx                   Context
	RelationId            int
	relationIdProxy       gnuflag.Value
	ListRemoteApplication bool
	out                   cmd.Output
}

func NewRelationListCommand(ctx Context) (cmd.Command, error) {
	c := &RelationListCommand{ctx: ctx}

	rV, err := NewRelationIdValue(c.ctx, &c.RelationId)
	if err != nil {
		return nil, errors.Trace(err)
	}
	c.relationIdProxy = rV

	return c, nil

}

func (c *RelationListCommand) Info() *cmd.Info {
	doc := `
List the counterpart units visible to this unit on the selected relation.
Use ` + "`" + `--app` + "`" + ` to print the counterpart application name.

In a relation hook the relation defaults from context. Elsewhere, supply
` + "`" + `-r` + "`" + ` with the ID of a relation known to the unit.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/
`
	return jujucmd.Info(&cmd.Info{
		Name:    "relation-list",
		Purpose: "Lists relation units.",
		Doc:     doc,
	})
}

func (c *RelationListCommand) SetFlags(f *gnuflag.FlagSet) {
	c.out.AddFlags(f, "smart", cmd.DefaultFormatters.Formatters())
	f.Var(c.relationIdProxy, "r", "Specifies a relation by ID.")
	f.Var(c.relationIdProxy, "relation", "")
	f.BoolVar(&c.ListRemoteApplication, "app", false, "Lists remote application instead of participating units.")
}

func (c *RelationListCommand) Init(args []string) (err error) {
	if c.RelationId == -1 {
		return fmt.Errorf("no relation id specified")
	}
	return cmd.CheckEmpty(args)
}

func (c *RelationListCommand) Run(ctx *cmd.Context) error {
	r, err := c.ctx.Relation(c.RelationId)
	if err != nil {
		return errors.Trace(err)
	}

	if c.ListRemoteApplication {
		return c.out.Write(ctx, r.RemoteApplicationName())
	}

	unitNames := r.UnitNames()
	if unitNames == nil {
		unitNames = []string{}
	}
	return c.out.Write(ctx, unitNames)
}

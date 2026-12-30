// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc

import (
	"fmt"
	"io"
	"maps"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/utils/v4/keyvalues"
	goyaml "gopkg.in/yaml.v2"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
)

const relationSetDoc = `
Stage string settings for this unit on one relation. To stage settings for
the unit's application, the unit must be leader and use ` + "`" + `--app` + "`" + `. An empty
value removes the key. Read an application value with ` + "`" + `relation-get --app` + "`" + `.

` + "`" + `-r` + "`" + ` selects the relation; it is required outside a relation hook. For
large sets of arguments, ` + "`" + `--file` + "`" + ` accepts a YAML map, or ` + "`" + `-` + "`" + ` for standard
input. Key=value arguments override entries from the file.

A successful hook or unit command submits the staged changes for commit.
Success from ` + "`" + `relation-set` + "`" + ` alone does not publish them.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/
`

const relationSetExamples = `
    relation-set port=80 tuning=default

    relation-set -r server:3 maintenance-window=planned
`

// RelationSetCommand implements the relation-set command.
type RelationSetCommand struct {
	cmd.CommandBase
	ctx             Context
	RelationId      int
	relationIdProxy gnuflag.Value
	Settings        map[string]string
	settingsFile    cmd.FileVar
	formatFlag      string // deprecated
	Application     bool
}

func NewRelationSetCommand(ctx Context) (cmd.Command, error) {
	c := &RelationSetCommand{ctx: ctx}

	rV, err := NewRelationIdValue(ctx, &c.RelationId)
	if err != nil {
		return nil, errors.Trace(err)
	}
	c.relationIdProxy = rV
	c.Application = false

	return c, nil
}

func (c *RelationSetCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "relation-set",
		Args:     "key=value [key=value ...]",
		Purpose:  "Sets relation settings.",
		Doc:      relationSetDoc,
		Examples: relationSetExamples,
	})
}

func (c *RelationSetCommand) SetFlags(f *gnuflag.FlagSet) {
	f.Var(c.relationIdProxy, "r", "Specifies a relation by ID.")
	f.Var(c.relationIdProxy, "relation", "")

	c.settingsFile.SetStdin()
	f.Var(&c.settingsFile, "file", "Specifies a file containing key-value pairs.")

	f.BoolVar(&c.Application, "app", false, "Sets relation settings for the application instead of the unit (leader only).")

	f.StringVar(&c.formatFlag, "format", "", "(DEPRECATED) Format flag.")
}

func (c *RelationSetCommand) Init(args []string) error {
	if c.RelationId == -1 {
		return errors.Errorf("no relation id specified")
	}

	// The overrides will be applied during Run when c.settingsFile is handled.
	overrides, err := keyvalues.Parse(args, true)
	if err != nil {
		return errors.Trace(err)
	}
	c.Settings = overrides
	return nil
}

func readSettings(in io.Reader) (map[string]string, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return nil, errors.Trace(err)
	}

	kvs := make(map[string]string)
	if err := goyaml.Unmarshal(data, kvs); err != nil {
		return nil, errors.Trace(err)
	}

	return kvs, nil
}

func (c *RelationSetCommand) handleSettingsFile(ctx *cmd.Context) error {
	if c.settingsFile.Path == "" {
		return nil
	}

	file, err := c.settingsFile.Open(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	defer file.Close()

	settings, err := readSettings(file)
	if err != nil {
		return errors.Trace(err)
	}

	overrides := c.Settings
	maps.Copy(settings, overrides)
	c.Settings = settings
	return nil
}

func (c *RelationSetCommand) Run(ctx *cmd.Context) (err error) {
	if c.formatFlag != "" {
		fmt.Fprintf(ctx.Stderr, "--format flag deprecated for command %q", c.Info().Name)
	}
	if err := c.handleSettingsFile(ctx); err != nil {
		return errors.Trace(err)
	}

	r, err := c.ctx.Relation(c.RelationId)
	if err != nil {
		return errors.Trace(err)
	}
	var settings Settings
	if c.Application {
		isLeader, lErr := c.ctx.IsLeader()
		if lErr != nil {
			return errors.Annotate(lErr, "cannot determine leadership status")
		} else if isLeader == false {
			return errors.Errorf("cannot write relation settings")
		}
		settings, err = r.ApplicationSettings(ctx)
		if err != nil {
			return errors.Annotate(err, "cannot read relation application settings")
		}
	} else {
		settings, err = r.Settings(ctx)
		if err != nil {
			return errors.Annotate(err, "cannot read relation settings")
		}
	}
	for k, v := range c.Settings {
		if v != "" {
			settings.Set(k, v)
		} else {
			settings.Delete(k)
		}
	}
	return nil
}

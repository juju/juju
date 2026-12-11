// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secretbackends

import (
	"context"
	"fmt"
	"maps"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	"github.com/juju/juju/api/client/secretbackends"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/modelcmd"
	_ "github.com/juju/juju/internal/secrets/provider/all"
)

type updateSecretBackendCommand struct {
	modelcmd.ControllerCommandBase

	UpdateSecretBackendsAPIFunc func(ctx context.Context) (UpdateSecretBackendsAPI, error)

	Name  string
	Force bool

	// Attributes from a file.
	ConfigFile cmd.FileVar
	// Attributes from key value args.
	KeyValueAttrs map[string]any
	Reset         []string
}

var updateSecretBackendsDoc = `
Updates an existing secret backend for storing secret content.

You must specify the current name of the backend to update, followed by a
config file, ` + "`key=value`" + ` arguments, or ` + "`--reset`" + ` flags. Pass ` + "`name=<new-name>`" + `
to rename the backend. Config may be specified as ` + "`key=value`" + ` arguments or
read from a file with ` + "`--config`" + ` (use ` + "`--config -`" + ` for stdin). Any ` + "`key=value`" + `
arguments override file content if both are specified. A ` + "`token=`" + ` or
` + "`password=`" + ` argument is recorded in shell history and visible in the process
list while the command runs; pass credentials with ` + "`--config`" + ` instead.

Config attributes may be reset to their default values using ` + "`--reset`" + `,
applied after file and ` + "`key=value`" + ` updates. Repeat ` + "`--reset`" + ` once per key;
commas do not separate keys.

To rotate the backend access credential/token (if supported by the provider),
use ` + "`token-rotate`" + ` and supply a duration of at least ` + "`1h`" + `. To disable an
existing token rotation interval, supply ` + "`token-rotate=0`" + ` (` + "`--reset token-rotate`" + `
has no effect).

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/
`

const updateSecretBackendsExamples = `
Update the ` + "`myvault`" + ` backend from a configuration file:

    juju update-secret-backend myvault --config /path/to/cfg.yaml

Rename the ` + "`myvault`" + ` backend to ` + "`myvault2`" + `:

    juju update-secret-backend myvault name=myvault2

Update the ` + "`myvault`" + ` backend from a configuration file and set a one-hour token rotation interval:

    juju update-secret-backend myvault token-rotate=1h --config /path/to/cfg.yaml

Disable automatic token rotation on ` + "`myvault`" + `:

    juju update-secret-backend myvault token-rotate=0

Reset the ` + "`ca-cert`" + ` and ` + "`tls-server-name`" + ` config keys on ` + "`myvault`" + `:

    juju update-secret-backend myvault --reset ca-cert --reset tls-server-name
`

// UpdateSecretBackendsAPI is the secrets client API.
type UpdateSecretBackendsAPI interface {
	UpdateSecretBackend(context.Context, secretbackends.UpdateSecretBackend, bool) error
	Close() error
}

// NewUpdateSecretBackendCommand returns a command to update a secret backend.
func NewUpdateSecretBackendCommand() cmd.Command {
	c := &updateSecretBackendCommand{}
	c.UpdateSecretBackendsAPIFunc = c.secretBackendsAPI

	return modelcmd.WrapController(c)
}

func (c *updateSecretBackendCommand) secretBackendsAPI(ctx context.Context) (UpdateSecretBackendsAPI, error) {
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return secretbackends.NewClient(root), nil

}

// Info implements cmd.Info.
func (c *updateSecretBackendCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "update-secret-backend",
		Purpose:  "Update an existing secret backend on the controller.",
		Doc:      updateSecretBackendsDoc,
		Args:     "<backend-name> (--config <file> | <key>=<value> | --reset <key>) ...",
		Examples: updateSecretBackendsExamples,
		SeeAlso: []string{
			"add-secret-backend",
			"secret-backends",
			"remove-secret-backend",
			"show-secret-backend",
		},
	})
}

// SetFlags implements cmd.SetFlags.
func (c *updateSecretBackendCommand) SetFlags(f *gnuflag.FlagSet) {
	f.Var(&c.ConfigFile, "config", "Path to yaml-formatted configuration file, or - for stdin")
	f.Var(cmd.NewAppendStringsValue(&c.Reset), "reset",
		"Reset the provided config key; repeat for each key")
	f.BoolVar(&c.Force, "force", false, "Force update even if the backend is unreachable")
}

func (c *updateSecretBackendCommand) Init(args []string) error {
	if len(args) < 1 {
		return errors.New("must specify backend name")
	}
	c.Name = args[0]
	// The remaining arguments are divided into keys to set.
	var err error
	if c.KeyValueAttrs, err = parseArgs(args[1:]); err != nil {
		return errors.Trace(err)
	}
	for _, key := range c.Reset {
		delete(c.KeyValueAttrs, key)
	}

	if len(c.KeyValueAttrs) == 0 && len(c.Reset) == 0 && c.ConfigFile.Path == "" {
		return errors.New("must specify a config file or key/reset values")
	}
	return nil
}

// Run implements cmd.Run.
func (c *updateSecretBackendCommand) Run(ctxt *cmd.Context) error {
	attrs, err := readFile(ctxt, c.ConfigFile)
	if err != nil {
		return errors.Trace(err)
	}
	maps.Copy(attrs, c.KeyValueAttrs)

	tokenRotateInterval, err := parseTokenRotate(attrs, true)
	if err != nil {
		return errors.Trace(err)
	}

	var nameChange string
	if n, ok := attrs["name"]; ok {
		delete(attrs, "name")
		nameChange = fmt.Sprintf("%v", n)
	}
	backend := secretbackends.UpdateSecretBackend{
		Name:                c.Name,
		TokenRotateInterval: tokenRotateInterval,
		Config:              attrs,
		Reset:               c.Reset,
	}
	if nameChange != "" {
		backend.NameChange = &nameChange
	}

	api, err := c.UpdateSecretBackendsAPIFunc(ctxt)
	if err != nil {
		return errors.Trace(err)
	}
	defer api.Close()

	err = api.UpdateSecretBackend(ctxt, backend, c.Force)
	return errors.Trace(err)
}

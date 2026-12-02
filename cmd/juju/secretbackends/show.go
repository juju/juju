// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secretbackends

import (
	"context"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	"github.com/juju/juju/api/client/secretbackends"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/output"
)

type showSecretBackendCommand struct {
	modelcmd.ControllerCommandBase
	out cmd.Output

	ShowSecretBackendsAPIFunc func(ctx context.Context) (ShowSecretBackendsAPI, error)
	backendName               string
	revealSecrets             bool
}

var showSecretBackendsDoc = `
Displays the specified secret backend, in YAML by default or JSON. The ` + "`id`" + `
field is omitted whenever the backend's ID is a UUID (built-in or user-added)
and is shown only for a non-UUID ` + "`--import-id`" + `. ` + "`--reveal`" + ` includes sensitive
backend config settings (not stored secret values, and not an omitted ` + "`id`" + `).

If no backend matches the given name, the command prints
` + "`no secret backends have been added to this controller`" + ` and exits without
formatted output, even when other backends exist on the controller.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret-backend/
`

const showSecretBackendsExamples = `
Display the ` + "`myvault`" + ` secret backend:

    juju show-secret-backend myvault

Display the ` + "`myvault`" + ` secret backend with sensitive config content:

    juju show-secret-backend myvault --reveal
`

// ShowSecretBackendsAPI is the secrets client API.
type ShowSecretBackendsAPI interface {
	ListSecretBackends(context.Context, []string, bool) ([]secretbackends.SecretBackend, error)
	Close() error
}

// NewShowSecretBackendCommand returns a command to show a secrets backend.
func NewShowSecretBackendCommand() cmd.Command {
	c := &showSecretBackendCommand{}
	c.ShowSecretBackendsAPIFunc = c.secretBackendsAPI

	return modelcmd.WrapController(c)
}

func (c *showSecretBackendCommand) secretBackendsAPI(ctx context.Context) (ShowSecretBackendsAPI, error) {
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return secretbackends.NewClient(root), nil

}

// Info implements cmd.Info.
func (c *showSecretBackendCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "show-secret-backend",
		Purpose:  "Displays the specified secret backend.",
		Doc:      showSecretBackendsDoc,
		Args:     "<backend-name>",
		Examples: showSecretBackendsExamples,
		SeeAlso: []string{
			"add-secret-backend",
			"secret-backends",
			"remove-secret-backend",
			"update-secret-backend",
		},
	})
}

// SetFlags implements cmd.SetFlags.
func (c *showSecretBackendCommand) SetFlags(f *gnuflag.FlagSet) {
	f.BoolVar(&c.revealSecrets, "reveal", false, "Include sensitive backend config content")
	c.out.AddFlags(f, "yaml", output.DefaultFormatters)
}

// Init implements cmd.Init.
func (c *showSecretBackendCommand) Init(args []string) error {
	if len(args) < 1 {
		return errors.New("must specify backend name")
	}
	c.backendName = args[0]
	return cmd.CheckEmpty(args[1:])
}

// Run implements cmd.Run.
func (c *showSecretBackendCommand) Run(ctxt *cmd.Context) error {
	api, err := c.ShowSecretBackendsAPIFunc(ctxt)
	if err != nil {
		return errors.Trace(err)
	}
	defer api.Close()

	result, err := api.ListSecretBackends(ctxt, []string{c.backendName}, c.revealSecrets)
	if err != nil {
		return errors.Trace(err)
	}
	details := gatherSecretBackendInfo(result)
	if len(details) == 0 {
		ctxt.Infof("no secret backends have been added to this controller\n")
		return nil
	}
	return c.out.Write(ctxt, details)
}

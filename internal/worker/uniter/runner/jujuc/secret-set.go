// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc

import (
	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/core/secrets"
)

type secretUpdateCommand struct {
	secretUpsertCommand

	secretURI *secrets.URI
}

// NewSecretSetCommand returns a command to create a secret.
func NewSecretSetCommand(ctx Context) (cmd.Command, error) {
	return &secretUpdateCommand{
		secretUpsertCommand: secretUpsertCommand{ctx: ctx},
	}, nil
}

// Info implements cmd.Command.
func (c *secretUpdateCommand) Info() *cmd.Info {
	doc := `
Supply the full set of keys for a content update. Use the ` + "`#base64`" + ` suffix
on a key whose value is already base64 encoded, or the ` + "`#file`" + ` suffix to
read a key's value from a file. To update metadata alone, omit the content.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/secret/
`
	examples := `
    secret-set secret:9m4e2mr0ui3e8a215n4g token=34ae35facd4
    secret-set secret:9m4e2mr0ui3e8a215n4g key#base64=AA==
    secret-set secret:9m4e2mr0ui3e8a215n4g --rotate monthly token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 24h
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 24h token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --expire 2025-01-01T06:06:06 token=s3cret
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password" \
        data#base64=ZGVtbw==
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password"
    secret-set secret:9m4e2mr0ui3e8a215n4g --label db-password \
        --description "my database password" \
        --file=/path/to/file
        # With YAML-like content, one key per line, value coerced to a string:
        # string42: 42
        # null-byte: "\0"
        # key#base64: AA==
`
	return jujucmd.Info(&cmd.Info{
		Name:     "secret-set",
		Args:     "<ID> [key[#base64|#file]=value...]",
		Purpose:  "Updates an existing secret.",
		Doc:      doc,
		Examples: examples,
	})
}

// SetFlags implements cmd.Command.
func (c *secretUpdateCommand) SetFlags(f *gnuflag.FlagSet) {
	c.setFlags(f, "Ignored. Accepts application or unit but has no effect.")
}

// Init implements cmd.Command.
func (c *secretUpdateCommand) Init(args []string) error {
	if len(args) < 1 {
		return errors.New("missing secret URI")
	}
	var err error
	if c.secretURI, err = secrets.ParseURI(args[0]); err != nil {
		return errors.Trace(err)
	}
	return c.secretUpsertCommand.Init(args[1:])
}

// Run implements cmd.Command.
func (c *secretUpdateCommand) Run(ctx *cmd.Context) error {
	return c.ctx.UpdateSecret(ctx, c.secretURI, c.marshallArg())
}

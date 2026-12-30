// Copyright 2017 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"strconv"
	"strings"

	"github.com/juju/errors"

	"github.com/juju/juju/api/client/application"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
)

var resumeHelpSummary = `
Resumes a suspended relation to an application offer.`[1:]

var resumeHelpDetails = `
Request resumption of a suspended cross-model relation. If consume permission
was revoked, have the offering operator restore it first.

Give one numeric ID per argument, from the model you address. Use
` + "`" + `juju offers` + "`" + ` in the offering model or ` + "`" + `juju show-unit` + "`" + ` in the
consuming model. Success does not wait for joined or changed hooks to finish.
If the command reports an error for a batch, check each connection before retrying.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/relation/
`

const resumeHelpExamples = `
    juju resume-relation 123
    juju resume-relation 123 456
`

// NewResumeRelationCommand returns a command to resume a relation.
func NewResumeRelationCommand() cmd.Command {
	cmd := &resumeRelationCommand{}
	cmd.newAPIFunc = func(ctx context.Context) (SetRelationSuspendedAPI, error) {
		root, err := cmd.NewAPIRoot(ctx)
		if err != nil {
			return nil, errors.Trace(err)
		}
		return application.NewClient(root), nil

	}
	return modelcmd.Wrap(cmd)
}

type resumeRelationCommand struct {
	modelcmd.ModelCommandBase
	relationIds []int
	newAPIFunc  func(ctx context.Context) (SetRelationSuspendedAPI, error)
}

func (c *resumeRelationCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "resume-relation",
		Args:     "<relation-id> [<relation-id> ...]",
		Purpose:  resumeHelpSummary,
		Doc:      resumeHelpDetails,
		Examples: resumeHelpExamples,
		SeeAlso: []string{
			"integrate",
			"offers",
			"remove-relation",
			"suspend-relation",
		},
	})
}

func (c *resumeRelationCommand) Init(args []string) (err error) {
	if len(args) == 0 {
		return errors.New("no relation ids specified")
	}
	for _, id := range args {
		if relId, err := strconv.Atoi(strings.TrimSpace(id)); err != nil || relId < 0 {
			return errors.NotValidf("relation ID %q", id)
		} else {
			c.relationIds = append(c.relationIds, relId)
		}
	}
	return nil
}

func (c *resumeRelationCommand) Run(ctx *cmd.Context) error {
	client, err := c.newAPIFunc(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	err = client.SetRelationSuspended(ctx, c.relationIds, false, "")
	return block.ProcessBlockedError(err, block.BlockChange)
}

// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package jujuc

import (
	"fmt"
	"strings"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"

	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	corelogger "github.com/juju/juju/core/logger"
)

// JujuLogContext is the Context for the JujuLogCommand
//
//go:generate go run github.com/canonical/gomock/mockgen -package mocks -destination mocks/juju-log_mock.go github.com/juju/juju/internal/worker/uniter/runner/jujuc JujuLogContext
type JujuLogContext interface {
	UnitName() string
	HookRelation() (ContextRelation, error)
	GetLoggerByName(module string) corelogger.Logger
}

// JujuLogCommand implements the juju-log command.
type JujuLogCommand struct {
	cmd.CommandBase
	ctx        JujuLogContext
	Message    string
	Debug      bool
	Level      string
	formatFlag string // deprecated
}

func NewJujuLogCommand(ctx Context) (cmd.Command, error) {
	return &JujuLogCommand{ctx: ctx}, nil
}

func (c *JujuLogCommand) Info() *cmd.Info {
	examples := `
    juju-log -l 'WARN' Something has transpired
`
	return jujucmd.Info(&cmd.Info{
		Name:    "juju-log",
		Args:    "<message>",
		Purpose: "Writes a message to Juju logs.",
		Doc: `Use this hook command to write through the unit's logger. The unit's
capture level still applies. The default level is INFO. ` + "`--debug`" + `
overrides the specified level. If a level is invalid, the command logs
a warning and uses INFO for the message.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/log/
`,
		Examples: examples,
	})
}

func (c *JujuLogCommand) SetFlags(f *gnuflag.FlagSet) {
	f.BoolVar(&c.Debug, "debug", false, "Sends message at debug level.")
	f.StringVar(&c.Level, "l", "INFO", "Sends message at the given level.")
	f.StringVar(&c.Level, "log-level", "INFO", "")
	f.StringVar(&c.formatFlag, "format", "", "(DEPRECATED) Specifies the message format.")
}

func (c *JujuLogCommand) Init(args []string) error {
	if args == nil {
		return errors.New("no message specified")
	}
	c.Message = strings.Join(args, " ")
	return nil
}

func (c *JujuLogCommand) Run(ctx *cmd.Context) error {
	if c.formatFlag != "" {
		fmt.Fprintf(ctx.Stderr, "--format flag deprecated for command %q", c.Info().Name)
	}
	logger := c.ctx.GetLoggerByName(fmt.Sprintf("unit.%s.juju-log", c.ctx.UnitName()))

	logLevel := corelogger.INFO
	if c.Debug {
		logLevel = corelogger.DEBUG
	} else if c.Level != "" {
		var ok bool
		logLevel, ok = corelogger.ParseLevelFromString(c.Level)
		if !ok {
			logger.Warningf(ctx, "Specified log level of %q is not valid", c.Level)
			logLevel = corelogger.INFO
		}
	}

	prefix := ""
	if r, err := c.ctx.HookRelation(); err == nil {
		prefix = r.FakeId() + ": "
	} else if errors.Is(err, errors.NotImplemented) {
		// if the hook relation is not implemented, then we want to continue
		// without a FakeId
	} else if !errors.Is(err, errors.NotFound) {
		return errors.Trace(err)
	}

	logger.Logf(ctx, logLevel, corelogger.Labels{}, "%s%s", prefix, c.Message)
	return nil
}

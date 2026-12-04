// Copyright 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package action

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"
	"github.com/juju/utils/v4"

	actionapi "github.com/juju/juju/api/client/action"
	"github.com/juju/juju/api/jujuclient"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/internal/naturalsort"
)

// NewExecCommand returns an exec command.
func NewExecCommand(store jujuclient.ClientStore) cmd.Command {
	logMessageHandler := func(ctx *cmd.Context, msg string) {
		ctx.Infof("%s", msg)
	}
	return newExecCommand(store, logMessageHandler, clock.WallClock)
}

func newExecCommand(store jujuclient.ClientStore, logMessageHandler func(*cmd.Context, string), clock clock.Clock) cmd.Command {
	cmd := modelcmd.Wrap(&execCommand{
		runCommandBase: runCommandBase{
			defaultWait:       5 * time.Minute,
			logMessageHandler: logMessageHandler,
			clock:             clock,
			hideProgress:      true,
		},
	})
	cmd.SetClientStore(store)
	return cmd
}

// execCommand is responsible for running arbitrary commands on remote machines.
type execCommand struct {
	runCommandBase
	all            bool
	machines       []string
	applications   []string
	units          []string
	commands       string
	parallel       bool
	executionGroup string
}

const execDoc = `
Run a shell command on the specified targets. Use --machine for machine IDs,
--application (or --app or -a) for application names, or --unit (or -u) for
unit names such as mysql/0 and mysql/leader. Separate multiple values for
one target type with commas. Repeating a flag for that type replaces its
previous values.
You must specify at least one target or use --all.

On a machine model, --all targets all machines, and cannot be combined
with other targets. On a Kubernetes model, specify applications or units.
To pass options to the shell command, put -- before the command.

If mysql has exactly two units, mysql/0 and mysql/1, --application mysql
is equivalent to --unit mysql/0,mysql/1.

The CLI accepts --parallel and --execution-group, but does not send them
to the controller. Neither flag changes scheduling.

In the foreground, the default wait is five minutes (also used for
--wait=0). The CLI sends the wait value as the shell execution timeout
and starts a separate polling deadline shared by all tasks after enqueue.
A negative wait disables CLI polling expiry but makes the agent execution
timeout due immediately. If polling expires, no final results are formatted
and the CLI does not cancel the tasks. Use --background to skip polling and
see IDs for any tasks that were queued. Do not combine it with a positive
--wait.

Check per-target errors and IDs: the command can exit successfully even if
no tasks were queued. It streams progress if exactly one task was queued.
After collecting results it fails if a task reports a positive return code;
check the task status too, since the status alone may not cause failure.

Plain output prints available stdout followed by stderr. It labels the
targets when more than one target contributed stream output.
To find the operation later, use juju operations; for a machine target,
use juju operations --machines <id> without an action-name filter.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/script/
`

const example = `

    juju exec --all -- hostname -f

    juju exec --unit hello/0 env
`

// Info implements Command.Info.
func (c *execCommand) Info() *cmd.Info {
	info := jujucmd.Info(&cmd.Info{
		Name:     "exec",
		Args:     "<commands>",
		Purpose:  "Run the commands on the remote targets specified.",
		Doc:      execDoc,
		Examples: example,
		SeeAlso: []string{
			"run",
			"ssh",
		},
	})
	return info
}

// SetFlags implements Command.SetFlags.
func (c *execCommand) SetFlags(f *gnuflag.FlagSet) {
	// Set runCommandBase flags EXCEPT the formatting flags.
	// We need a custom plain formatter here.
	c.runCommandBase.setNonFormatFlags(f)

	// Set formatting flags
	c.out.AddFlags(f, "plain", map[string]cmd.Formatter{
		"yaml":  c.formatYaml,
		"json":  c.formatJson,
		"plain": c.printExecOutput,
	})

	f.BoolVar(&c.all, "all", false, "Run the commands on all the machines")
	f.BoolVar(&c.parallel, "parallel", true, "Accepted but has no effect")
	f.StringVar(&c.executionGroup, "execution-group", "", "Accepted but has no effect")
	f.Var(cmd.NewStringsValue(nil, &c.machines), "machine", "One or more machine ids")
	f.Var(cmd.NewStringsValue(nil, &c.applications), "a", "One or more application names")
	f.Var(cmd.NewStringsValue(nil, &c.applications), "app", "")
	f.Var(cmd.NewStringsValue(nil, &c.applications), "application", "")
	f.Var(cmd.NewStringsValue(nil, &c.units), "u", "One or more unit ids")
	f.Var(cmd.NewStringsValue(nil, &c.units), "unit", "")
}

// Init implements Command.Init.
func (c *execCommand) Init(args []string) error {
	if err := c.runCommandBase.Init(args); err != nil {
		return errors.Trace(err)
	}
	if len(args) == 0 {
		return errors.Errorf("no commands specified")
	}
	if len(args) == 1 {
		// If just one argument is specified, we don't pass it through
		// utils.CommandString in case it contains multiple arguments
		// (e.g. juju run --all "sudo whatever"). Passing it through
		// utils.CommandString would quote the string, which the backend
		// does not expect.
		c.commands = args[0]
	} else {
		c.commands = utils.CommandString(args...)
	}

	if c.all {
		if len(c.machines) != 0 {
			return errors.Errorf("You cannot specify --all and individual machines")
		}
		if len(c.applications) != 0 {
			return errors.Errorf("You cannot specify --all and individual applications")
		}
		if len(c.units) != 0 {
			return errors.Errorf("You cannot specify --all and individual units")
		}
	} else {
		if len(c.machines) == 0 && len(c.applications) == 0 && len(c.units) == 0 {
			return errors.Errorf("You must specify a target, either through --all, --machine, --application or --unit")
		}
	}

	var nameErrors []string
	for _, machineId := range c.machines {
		if !names.IsValidMachine(machineId) {
			nameErrors = append(nameErrors, fmt.Sprintf("  %q is not a valid machine id", machineId))
		}
	}
	for _, application := range c.applications {
		if !names.IsValidApplication(application) {
			nameErrors = append(nameErrors, fmt.Sprintf("  %q is not a valid application name", application))
		}
	}
	for _, unit := range c.units {
		if validLeader.MatchString(unit) {
			continue
		}

		if !names.IsValidUnit(unit) {
			nameErrors = append(nameErrors, fmt.Sprintf("  %q is not a valid unit name", unit))
		}
	}
	if len(nameErrors) > 0 {
		return errors.Errorf("The following exec targets are not valid:\n%s",
			strings.Join(nameErrors, "\n"))
	}

	return nil
}

// Run implements Command.Run.
func (c *execCommand) Run(ctx *cmd.Context) error {
	if err := c.ensureAPI(ctx); err != nil {
		return errors.Trace(err)
	}
	defer c.api.Close()

	modelType, err := c.ModelType(ctx)
	if err != nil {
		return errors.Annotatef(err, "unable to get model type")
	}

	if modelType == model.CAAS {
		if len(c.machines) > 0 {
			return errors.Errorf("unable to target machines with a k8s controller")
		}
	}

	var runResults actionapi.EnqueuedActions
	if c.all {
		runResults, err = c.api.RunOnAllMachines(ctx, c.commands, c.wait)
	} else {
		runParams := actionapi.RunParams{
			Commands:       c.commands,
			Timeout:        c.wait,
			Machines:       c.machines,
			Applications:   c.applications,
			Units:          c.units,
			Parallel:       &c.parallel,
			ExecutionGroup: &c.executionGroup,
		}
		runResults, err = c.api.Run(ctx, runParams)
	}

	if err != nil {
		return block.ProcessBlockedError(err, block.BlockChange)
	}

	return c.operationResults(ctx, &runResults)
}

// printExecOutput is the default "plain" formatter for the exec command.
func (c *execCommand) printExecOutput(w io.Writer, value any) error {
	info, ok := value.(map[string]any)
	if !ok {
		return errors.Errorf("expected value of type %T, got %T", info, value)
	}

	// unit/machine name -> stdout+stderr
	outputs := make(map[string]string)
	// Store all unit/machine names. We need to sort them before printing to
	// ensure a consistent iteration order.
	names := make([]string, 0, len(info))

	for name := range info {
		names = append(names, name)
		resultMetadata, ok := info[name].(map[string]any)
		if !ok {
			return errors.Errorf("expected value of type %T, got %T", resultMetadata, info[name])
		}
		resultData, ok := resultMetadata["results"].(map[string]any)
		if ok {
			if stdout, ok := resultData["stdout"]; ok {
				outputs[name] += forceNewline(stdout.(string))
			}
			if stderr, ok := resultData["stderr"]; ok {
				outputs[name] += forceNewline(stderr.(string))
			}
		}
	}

	// Iteration order for maps is not guaranteed -> need to sort the keys first
	naturalsort.Sort(names)
	for _, name := range names {
		if len(outputs) > 1 {
			fmt.Fprintf(w, "%s:\n", name)
		}
		fmt.Fprintf(w, "%s", outputs[name])
		if len(outputs) > 1 {
			fmt.Fprintln(w)
		}
	}
	return nil
}

// forceNewline ensures that the string (if not empty) ends in a newline.
func forceNewline(s string) string {
	if len(s) > 0 && s[len(s)-1] != '\n' {
		s += "\n"
	}
	return s
}

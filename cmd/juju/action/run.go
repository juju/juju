// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package action

import (
	"strings"

	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"
	"gopkg.in/yaml.v2"

	actionapi "github.com/juju/juju/api/client/action"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/cmd/modelcmd"
)

func NewRunCommand() cmd.Command {
	return modelcmd.Wrap(&runCommand{
		runCommandBase: runCommandBase{
			logMessageHandler: func(ctx *cmd.Context, msg string) {
				ctx.Infof("%s", msg)
			},
			clock: clock.WallClock,
		},
	})
}

// runCommand enqueues an Action for running on the given unit with given
// params
type runCommand struct {
	runCommandBase
	unitReceivers []string
	actionName    string
	paramsYAML    cmd.FileVar
	parseStrings  bool
	args          [][]string
}

const runDoc = `
Queue a named action on one or more units of the same application. Use a
unit name such as mysql/3, or mysql/leader to select the leader at queue
time, not when the task runs. Check for per-target failures. Use the
operation ID with juju show-operation and task IDs with juju show-task.

Use --background to return after enqueue without polling. In the
foreground, omitting --wait or passing --wait=0 gives a 60-second polling
deadline shared by all tasks after enqueue; a negative duration disables
that deadline. Polling expiry leaves no final formatted results.
The CLI does not cancel the tasks. Do not combine --background with a positive
--wait.

If just one task was queued, the CLI streams progress while it waits.
For a single result entry, plain output can print both stdout and stderr
to the same output stream. With multiple entries it omits both. Use
--format yaml or --format json for structured output.

Check per-target errors and task IDs: the command can exit successfully
even if no tasks were queued. After collecting results, it fails if a
task reports a positive return code. Check each task's status too: a
failed or error task without a positive return code need not fail the CLI.

Use juju actions <application> --schema to identify the inputs. Pass
--params <file> for a YAML parameter map, add key=value arguments, or do
both. Dots separate nested keys. Each segment starts and ends with a
lowercase ASCII letter or digit and may contain hyphens. Command-line
values override the corresponding file values; a dotted path replaces any
non-map intermediate value.
The CLI parses argument values as YAML unless --string-args is set; that
flag does not change how the file is read. An object or array value can be
queued, but it does not keep its type. If the schema requires that type,
the task fails validation before running the action.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/action/
`

const runExamples = `
    juju run mysql/3 backup --background
    juju run mysql/3 backup --wait=2m
    juju run mysql/3 backup --format yaml
    juju run mysql/3 backup --utc
    juju run mysql/3 backup
    juju run mysql/leader backup
    juju show-operation <ID>
    juju run mysql/3 backup --params parameters.yml
    juju run sleeper/0 pause time=1000
    juju run sleeper/0 pause --string-args time=1000
`

// SetFlags offers an option for YAML output.
func (c *runCommand) SetFlags(f *gnuflag.FlagSet) {
	c.runCommandBase.SetFlags(f)

	f.Var(&c.paramsYAML, "params", "Path to yaml-formatted params file")
	f.BoolVar(&c.parseStrings, "string-args", false, "Use raw string values of CLI args")
}

func (c *runCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "run",
		Args:     "<unit> [<unit> ...] <action-name> [<key>=<value> [<key>[.<key> ...]=<value>]]",
		Purpose:  "Run an action on a specified unit.",
		Doc:      runDoc,
		Examples: runExamples,
		SeeAlso: []string{
			"operations",
			"show-operation",
			"show-task",
		},
	})
}

// Init gets the unit tag(s), action name and action arguments.
func (c *runCommand) Init(args []string) (err error) {
	if err := c.runCommandBase.Init(args); err != nil {
		return errors.Trace(err)
	}
	applicationNames := set.NewStrings()
	for _, arg := range args {
		if s := validUnitOrLeader.FindStringSubmatch(arg); s != nil {
			applicationNames.Add(s[1])
			c.unitReceivers = append(c.unitReceivers, arg)
		} else if nameRule.MatchString(arg) {
			c.actionName = arg
			break
		} else {
			return errors.Errorf("invalid unit or action name %q", arg)
		}
	}
	if len(c.unitReceivers) == 0 {
		return errors.New("no unit specified")
	}
	if c.actionName == "" {
		return errors.New("no action specified")
	}
	if len(applicationNames) > 1 {
		return errors.New("all units must be of the same application")
	}

	// Parse CLI key-value args if they exist.
	c.args = make([][]string, 0)
	for _, arg := range args[len(c.unitReceivers)+1:] {
		thisArg := strings.SplitN(arg, "=", 2)
		if len(thisArg) != 2 {
			return errors.Errorf("argument %q must be of the form key.key.key...=value", arg)
		}
		keySlice := strings.Split(thisArg[0], ".")
		// check each key for validity
		for _, key := range keySlice {
			if valid := nameRule.MatchString(key); !valid {
				return errors.Errorf("key %q must start and end with lowercase alphanumeric, "+
					"and contain only lowercase alphanumeric and hyphens", key)
			}
		}
		c.args = append(c.args, append(keySlice, thisArg[1]))
	}
	return nil
}

func (c *runCommand) Run(ctx *cmd.Context) error {
	if err := c.ensureAPI(ctx); err != nil {
		return errors.Trace(err)
	}
	defer c.api.Close()

	results, err := c.enqueueActions(ctx)
	if err != nil {
		return errors.Trace(err)
	}
	return c.operationResults(ctx, results)
}

func (c *runCommand) enqueueActions(ctx *cmd.Context) (*actionapi.EnqueuedActions, error) {
	actionParams := map[string]any{}
	if c.paramsYAML.Path != "" {
		b, err := c.paramsYAML.Read(ctx)
		if err != nil {
			return nil, errors.Trace(err)
		}

		err = yaml.Unmarshal(b, &actionParams)
		if err != nil {
			return nil, errors.Trace(err)
		}

		conformantParams, err := common.ConformYAML(actionParams)
		if err != nil {
			return nil, errors.Trace(err)
		}

		betterParams, ok := conformantParams.(map[string]any)
		if !ok {
			return nil, errors.New("params must contain a YAML map with string keys")
		}

		actionParams = betterParams
	}
	// If we had explicit args {..., [key, key, key, key, value], ...}
	// then iterate and set params ..., key.key.key.key=value, ...
	for _, argSlice := range c.args {
		valueIndex := len(argSlice) - 1
		keys := argSlice[:valueIndex]
		value := argSlice[valueIndex]
		cleansedValue := any(value)
		if !c.parseStrings {
			err := yaml.Unmarshal([]byte(value), &cleansedValue)
			if err != nil {
				return nil, errors.Trace(err)
			}
		}
		// Insert the value in the map.
		addValueToMap(keys, cleansedValue, actionParams)
	}
	conformantParams, err := common.ConformYAML(actionParams)
	if err != nil {
		return nil, errors.Trace(err)
	}
	typedConformantParams, ok := conformantParams.(map[string]any)
	if !ok {
		return nil, errors.Errorf("params must be a map, got %T", typedConformantParams)
	}
	actions := make([]actionapi.Action, len(c.unitReceivers))
	for i, unitReceiver := range c.unitReceivers {
		if strings.HasSuffix(unitReceiver, "leader") {
			actions[i].Receiver = unitReceiver
		} else {
			actions[i].Receiver = names.NewUnitTag(unitReceiver).String()
		}
		actions[i].Name = c.actionName
		actions[i].Parameters = actionParams
	}
	results, err := c.api.EnqueueOperation(ctx, actions)
	if err != nil {
		return nil, errors.Trace(err)
	}
	if len(results.Actions) != len(c.unitReceivers) {
		return nil, errors.New("illegal number of results returned")
	}
	return &results, nil
}

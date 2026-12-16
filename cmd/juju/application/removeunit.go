// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"

	"github.com/juju/juju/api/client/application"
	"github.com/juju/juju/api/client/modelconfig"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/block"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/rpc/params"
)

// NewRemoveUnitCommand returns a command which removes an application's units.
func NewRemoveUnitCommand() modelcmd.ModelCommand {
	return modelcmd.Wrap(&removeUnitCommand{})
}

// removeUnitCommand is responsible for destroying application units.
type removeUnitCommand struct {
	modelcmd.RemoveConfirmationCommandBase
	modelcmd.ModelCommandBase
	DestroyStorage bool
	NumUnits       int
	EntityNames    []string

	api            RemoveApplicationAPI
	modelConfigApi ModelConfigClient

	unknownModel bool
	Force        bool
	NoWait       bool
	NoPrompt     bool
	DryRun       bool
	fs           *gnuflag.FlagSet
}

const removeUnitDoc = `
On machines, supply one or more principal unit names, separated by spaces.
Back up needed data outside the host. Use ` + "`--dry-run`" + ` to review each storage
ID before removal. By default, the preview lists detachable storage for
detachment and the rest for removal. Include ` + "`--destroy-storage`" + ` only if you
intend to destroy storage owned by the unit.

The CLI asks for confirmation if the model requires prompts or the CLI cannot
read its mode from the model configuration. ` + "`--no-prompt`" + ` suppresses confirmation.

A successful request schedules removal; it does not wait for disappearance.
After an error, check every named unit before retrying. Removing the last
unit does not remove the application.

Use ` + "`--force`" + ` only as a last resort. It can remove a unit before the workload
shuts down cleanly or its storage detaches. ` + "`--no-wait`" + ` requires ` + "`--force`" + `.
It explicitly requests a zero maximum wait; omitting it does not add a grace
period.

On Kubernetes, check the units and back up data before reducing scale. Supply
one application name and a positive ` + "`--num-units`" + ` count.
This reduces desired scale. It cannot select particular units, preview storage,
or request its destruction. Neither force option speeds up scaling.

Further reading:

- https://canonical.com/juju/docs/juju-cli/latest/reference/unit/
`

const removeUnitExamples = `
Preview removal of wordpress/2 and its storage consequences on machines:

    juju remove-unit --dry-run wordpress/2

Remove three named machine units:

    juju remove-unit wordpress/2 wordpress/3 wordpress/4

Remove a machine unit and request destruction of storage it owns:

    juju remove-unit wordpress/2 --destroy-storage

Force removal of a machine unit after normal recovery has failed:

    juju remove-unit wordpress/2 --force

Explicitly request zero wait for forced removal of machine unit wordpress/2:

    juju remove-unit wordpress/2 --force --no-wait

Reduce a Kubernetes application's desired unit count by two, without choosing units:

    juju remove-unit wordpress --num-units 2
`

var removeUnitMsgNoDryRun = `
This command will remove unit(s) %q
Your controller does not support dry runs`[1:]

var removeUnitMsgPrefix = "This command will perform the following actions:"

func (c *removeUnitCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:     "remove-unit",
		Args:     "<unit> [...] | <application> --num-units <count>",
		Purpose:  "Remove application units from the model.",
		Doc:      removeUnitDoc,
		Examples: removeUnitExamples,
		SeeAlso: []string{
			"remove-application",
			"scale-application",
		},
	})
}

func (c *removeUnitCommand) SetFlags(f *gnuflag.FlagSet) {
	c.ModelCommandBase.SetFlags(f)
	c.RemoveConfirmationCommandBase.SetFlags(f)
	f.BoolVar(&c.DryRun, "dry-run", false, "Preview named unit removal and storage effects (machine models only)")
	f.IntVar(&c.NumUnits, "num-units", 0, "Decrease desired scale by this many units (Kubernetes only)")
	f.BoolVar(&c.DestroyStorage, "destroy-storage", false, "Request destruction of storage owned by the unit (machine models only)")
	f.BoolVar(&c.Force, "force", false, "Allow named unit removal to bypass normal cleanup; no effect on Kubernetes scale")
	f.BoolVar(&c.NoWait, "no-wait", false, "Explicitly request zero maximum wait for forced named removal")
	c.fs = f
}

func (c *removeUnitCommand) Init(args []string) error {
	c.EntityNames = args
	if err := c.validateArgsByModelType(context.Background()); err != nil {
		if !errors.Is(err, errors.NotFound) {
			return errors.Trace(err)
		}

		c.unknownModel = true
	}
	if !c.Force && c.NoWait {
		return errors.NotValidf("--no-wait without --force")
	}
	return nil
}

func (c *removeUnitCommand) validateArgsByModelType(ctx context.Context) error {
	modelType, err := c.ModelType(ctx)
	if err != nil {
		return err
	}
	if modelType == model.CAAS {
		return c.validateCAASRemoval()
	}

	return c.validateIAASRemoval()
}

func (c *removeUnitCommand) validateCAASRemoval() error {
	if c.DryRun {
		// TODO(caas): enable --dry-run for caas model.
		return errors.New("`--dry-run` is not supported for kubernetes units")
	}
	if c.DestroyStorage {
		// TODO(caas): enable --destroy-storage for caas model.
		return errors.New("k8s models only support --num-units")
	}
	if len(c.EntityNames) == 0 {
		return errors.Errorf("no application specified")
	}
	if len(c.EntityNames) != 1 {
		return errors.Errorf("only single application supported")
	}
	if names.IsValidUnit(c.EntityNames[0]) {
		msg := `
k8s models do not support removing named units.
Instead specify an application with --num-units.
`[1:]
		return errors.New(msg)
	}
	if !names.IsValidApplication(c.EntityNames[0]) {
		return errors.NotValidf("application name %q", c.EntityNames[0])
	}
	if c.NumUnits <= 0 {
		return errors.New("specify the number of units (> 0) to remove using --num-units")
	}
	return nil
}

func (c *removeUnitCommand) validateIAASRemoval() error {
	if c.NumUnits != 0 {
		return errors.NotValidf("--num-units for non k8s models")
	}
	if len(c.EntityNames) == 0 {
		return errors.Errorf("no units specified")
	}
	for _, name := range c.EntityNames {
		if !names.IsValidUnit(name) {
			return errors.Errorf("invalid unit name %q", name)
		}
	}

	return nil
}

func (c *removeUnitCommand) getAPI(ctx context.Context) (RemoveApplicationAPI, error) {
	if c.api != nil {
		return c.api, nil
	}
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	api := application.NewClient(root)
	return api, nil
}

func (c *removeUnitCommand) getModelConfigAPI(ctx context.Context) (ModelConfigClient, error) {
	if c.modelConfigApi != nil {
		return c.modelConfigApi, nil
	}
	root, err := c.NewAPIRoot(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	c.modelConfigApi = modelconfig.NewClient(root)
	return c.modelConfigApi, nil
}

// Run connects to the environment specified on the command line and destroys
// units therein.
func (c *removeUnitCommand) Run(ctx *cmd.Context) error {
	client, err := c.getAPI(ctx)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := c.validateArgsByModelType(ctx); err != nil {
		return errors.Trace(err)
	}

	modelType, err := c.ModelType(ctx)
	if err != nil {
		return err
	}
	if modelType == model.CAAS {
		return c.removeCaasUnits(ctx, client)
	}

	return c.removeUnits(ctx, client)
}

func (c *removeUnitCommand) removeUnits(ctx *cmd.Context, client RemoveApplicationAPI) error {
	var maxWait *time.Duration
	if c.NoWait {
		zeroSec := 0 * time.Second
		maxWait = &zeroSec
	}
	if c.DryRun {
		return c.performDryRun(ctx, client)
	}
	modelConfigClient, err := c.getModelConfigAPI(ctx)
	if err != nil {
		return err
	}
	defer modelConfigClient.Close()

	needsConfirmation := c.NeedsConfirmation(ctx, modelConfigClient)
	if needsConfirmation {
		err := c.performDryRun(ctx, client)
		if err == errDryRunNotSupportedByController {
			ctx.Warningf(removeUnitMsgNoDryRun, strings.Join(c.EntityNames, ", "))
		} else if err != nil {
			return err
		}
		if err := jujucmd.UserConfirmYes(ctx); err != nil {
			return errors.Annotate(err, "unit removal")
		}
	}

	results, err := client.DestroyUnits(ctx, application.DestroyUnitsParams{
		Units:          c.EntityNames,
		DestroyStorage: c.DestroyStorage,
		Force:          c.Force,
		MaxWait:        maxWait,
		DryRun:         false,
	})
	if err != nil {
		return block.ProcessBlockedError(err, block.BlockRemove)
	}
	logAll := !needsConfirmation || client.BestAPIVersion() < 16
	if logAll {
		return c.logResults(ctx, results)
	} else {
		return c.logErrors(ctx, results)
	}
}

func (c *removeUnitCommand) performDryRun(ctx *cmd.Context, client RemoveApplicationAPI) error {
	// TODO(jack-w-shaw) Drop this once application 15 support is dropped
	if client.BestAPIVersion() < 16 {
		return errDryRunNotSupportedByController
	}
	results, err := client.DestroyUnits(ctx, application.DestroyUnitsParams{
		Units:          c.EntityNames,
		DestroyStorage: c.DestroyStorage,
		DryRun:         true,
	})
	if err != nil {
		return block.ProcessBlockedError(err, block.BlockRemove)
	}
	if err := c.logErrors(ctx, results); err != nil {
		return err
	}
	ctx.Warningf(removeUnitMsgPrefix)
	_ = c.logResults(ctx, results)
	return nil
}

func (c *removeUnitCommand) logErrors(ctx *cmd.Context, results []params.DestroyUnitResult) error {
	return c.log(ctx, results, true)
}

func (c *removeUnitCommand) logResults(ctx *cmd.Context, results []params.DestroyUnitResult) error {
	return c.log(ctx, results, false)
}

func (c *removeUnitCommand) log(
	ctx *cmd.Context,
	results []params.DestroyUnitResult,
	errorOnly bool,
) error {
	anyFailed := false
	for i, name := range c.EntityNames {
		result := results[i]
		if err := c.logResult(ctx, name, result, errorOnly); err != nil {
			anyFailed = true
		}
	}
	if anyFailed {
		return cmd.ErrSilent
	}
	return nil
}

func (c *removeUnitCommand) logResult(
	ctx *cmd.Context,
	name string,
	result params.DestroyUnitResult,
	errorOnly bool,
) error {
	if result.Error != nil {
		err := errors.Annotatef(result.Error, "removing unit %s failed", name)
		cmd.WriteError(ctx.Stderr, err)
		return errors.Trace(err)
	}
	if !errorOnly {
		c.logRemovedUnit(ctx, name, result.Info)
	}
	return nil
}

func (c *removeUnitCommand) logRemovedUnit(ctx *cmd.Context, name string, info *params.DestroyUnitInfo) {
	_, _ = fmt.Fprintf(ctx.Stdout, "will remove unit %s\n", name)
	for _, entity := range info.DestroyedStorage {
		storageTag, err := names.ParseStorageTag(entity.Tag)
		if err != nil {
			ctx.Warningf("%s", err)
			continue
		}
		_, _ = fmt.Fprintf(ctx.Stdout, "- will remove %s\n", names.ReadableString(storageTag))
	}
	for _, entity := range info.DetachedStorage {
		storageTag, err := names.ParseStorageTag(entity.Tag)
		if err != nil {
			ctx.Warningf("%s", err)
			continue
		}
		_, _ = fmt.Fprintf(ctx.Stdout, "- will detach %s\n", names.ReadableString(storageTag))
	}
}

func (c *removeUnitCommand) removeCaasUnits(ctx *cmd.Context, client RemoveApplicationAPI) error {
	result, err := client.ScaleApplication(ctx, application.ScaleApplicationParams{
		ApplicationName: c.EntityNames[0],
		ScaleChange:     -c.NumUnits,
		Force:           c.Force,
	})
	if params.IsCodeNotSupported(err) {
		return errors.Annotate(err, "can not remove unit")
	}
	if err != nil {
		return block.ProcessBlockedError(err, block.BlockRemove)
	}
	ctx.Infof("scaling down to %d units", result.Info.Scale)
	return nil
}

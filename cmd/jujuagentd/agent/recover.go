// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"github.com/juju/gnuflag"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/agent/agentbootstrap"
	"github.com/juju/juju/agent/agentrecovery"
	agentconfig "github.com/juju/juju/agent/config"
	"github.com/juju/juju/cloud"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	coredatabase "github.com/juju/juju/core/database"
	corelogger "github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/network"
	jujuversion "github.com/juju/juju/core/version"
	controllernodeservice "github.com/juju/juju/domain/controllernode/service"
	controllernodestate "github.com/juju/juju/domain/controllernode/state"
	"github.com/juju/juju/environs"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/password"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

// RecoverDqliteFunc initialises the replacement controller's Dqlite database.
// It is injectable for tests.
type RecoverDqliteFunc = agentrecovery.DqliteInitialiserFunc

// RecoverCommand represents a jujuagentd recover-state command. It prepares a
// replacement controller's local configuration from an archived controller
// and replays its databases. It is invoked instead of bootstrap-state by the
// recovery setup generated for a replacement instance, and never performs a
// fresh bootstrap.
type RecoverCommand struct {
	cmd.CommandBase
	agentconf.AgentConf

	Timeout                   time.Duration
	RecoverDqlite             RecoverDqliteFunc
	DqliteBindAddressResolver agentbootstrap.DqliteBindAddressResolverFunc
}

// NewRecoverCommand returns a new RecoverCommand that has been initialised.
func NewRecoverCommand() *RecoverCommand {
	return &RecoverCommand{
		AgentConf:                 agentconf.NewAgentConf(""),
		RecoverDqlite:             recoverDqlite,
		DqliteBindAddressResolver: agentbootstrap.NewDqliteBindAddressResolver(logger),
	}
}

// Info returns a description of the command.
func (c *RecoverCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:    "recover-state",
		Purpose: "initialise juju state for controller recovery",
	})
}

// SetFlags adds the flags for this command to the passed gnuflag.FlagSet.
func (c *RecoverCommand) SetFlags(f *gnuflag.FlagSet) {
	c.AgentConf.AddFlags(f)
	f.DurationVar(&c.Timeout, "timeout", 0, "set the recovery timeout")
}

// Init initialises the command for running.
func (c *RecoverCommand) Init(args []string) error {
	if err := cmd.CheckEmpty(args); err != nil {
		return err
	}
	return c.AgentConf.CheckArgs(args)
}

// Run initialises state for a recovered controller.
func (c *RecoverCommand) Run(ctx *cmd.Context) error {
	isRecovery, err := agent.IsRecovery(c.DataDir())
	if err != nil {
		return errors.Errorf("checking recovery marker: %w", err)
	}
	if !isRecovery {
		return errors.New("agent data directory holds no recovery marker")
	}

	params, err := internalrecovery.ReadParams(c.DataDir())
	if err != nil {
		return errors.Capture(err)
	}
	if !params.Node.RecoveryMode {
		return errors.New("recovery params are not for a recovery allocation")
	}
	return errors.Capture(c.initialiseRecoveryDatabase(ctx, params))
}

// initialiseRecoveryDatabase validates the uploaded archive and replays its
// controller and model databases into the replacement.
func (c *RecoverCommand) initialiseRecoveryDatabase(ctx *cmd.Context, params internalrecovery.Params) (resultErr error) {
	stagingDir := filepath.Join(c.DataDir(), "recovery", "staging")
	// Keep the lock outside stagingDir so clearing an interrupted attempt
	// cannot unlink the lock held by a live one. Process exit releases it.
	lock := flock.New(stagingDir + ".lock")
	locked, err := lock.TryLock()
	if err != nil {
		return errors.Errorf("locking recovery staging directory: %w", err)
	}
	if !locked {
		return errors.New("another recovery attempt is using the staging directory")
	}
	defer func() {
		if err := lock.Unlock(); err != nil {
			resultErr = errors.Join(resultErr, errors.Errorf("unlocking recovery staging directory: %w", err))
		}
	}()
	if err := os.RemoveAll(stagingDir); err != nil {
		return errors.Errorf("clearing staged recovery dumps: %w", err)
	}

	initialised, err := internalrecovery.HasMarker(
		c.DataDir(), internalrecovery.InitialisedFile, params.SHA256,
	)
	if err != nil {
		return errors.Capture(err)
	}
	started, err := internalrecovery.HasMarker(
		c.DataDir(), internalrecovery.StartedFile, params.SHA256,
	)
	if err != nil {
		return errors.Capture(err)
	}
	if initialised {
		return nil
	}
	if started {
		return errors.New("recovery initialisation was already started; provision a new replacement")
	}

	stdCtx := ctx.Context
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		stdCtx, cancel = context.WithTimeout(stdCtx, c.Timeout)
		defer cancel()
	}

	if err := c.replayRecoveryArchive(stdCtx, params, stagingDir); err != nil {
		return errors.Capture(err)
	}
	// Reconciliation, the local password write and staging cleanup succeeded.
	// Record completion even if cancellation has since arrived.
	if err := internalrecovery.WriteMarker(c.DataDir(), internalrecovery.InitialisedFile, params.SHA256); err != nil {
		return errors.Capture(err)
	}
	logger.Infof(stdCtx, "replayed archived databases and reconciled controller state")
	return nil
}

func (c *RecoverCommand) replayRecoveryArchive(
	ctx context.Context, params internalrecovery.Params, stagingDir string,
) (resultErr error) {
	if err := os.Mkdir(stagingDir, 0700); err != nil {
		return errors.Errorf("creating recovery staging directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(stagingDir); err != nil {
			resultErr = errors.Join(resultErr, errors.Errorf("cleaning up staged recovery dumps: %w", err))
		}
	}()
	contents, info, err := internalrecovery.ReadArchiveInto(ctx, logger, params.ArchivePath, params.SHA256, stagingDir)
	if err != nil {
		return errors.Capture(err)
	}
	if err := info.CheckAgentVersion(jujuversion.Current); err != nil {
		return errors.Capture(err)
	}

	node := params.Node
	isK8s := node.ControllerCloud.Type == cloud.CloudTypeKubernetes
	if isK8s {
		if err := ensureConfigFilesForK8s(c.DataDir()); err != nil {
			return errors.Capture(err)
		}
	}
	if err := agentconfig.ReadAgentConfig(c, params.MachineName); err != nil {
		return errors.Errorf("reading recovery agent config: %w", err)
	}
	if modelUUID := c.CurrentConfig().Model().Id(); info.ControllerModelUUID != modelUUID {
		return errors.Errorf("archive controller model %q does not match the bootstrap controller model %q",
			info.ControllerModelUUID, modelUUID)
	}
	if err := agent.WriteSystemIdentityFile(c.CurrentConfig()); err != nil {
		return errors.Capture(err)
	}

	cloudSpec, err := environscloudspec.MakeCloudSpec(
		node.ControllerCloud, node.ControllerCloudRegion, node.ControllerCloudCredential,
	)
	if err != nil {
		return errors.Capture(err)
	}
	cloudSpec.IsControllerCloud = true
	openParams := environs.OpenParams{
		ControllerUUID: node.ControllerConfig.ControllerUUID(),
		Cloud:          cloudSpec,
		Config:         node.ControllerModelConfig,
	}
	var env environs.BootstrapEnviron
	if isK8s {
		env, err = environsNewK8s(ctx, openParams, environs.NoopCredentialInvalidator())
	} else {
		env, err = environsNewIAAS(ctx, openParams, environs.NoopCredentialInvalidator())
	}
	if err != nil {
		return errors.Capture(err)
	}

	addresses, err := bootstrapControllerAddresses(ctx, env, node.BootstrapMachineInstanceId)
	if err != nil {
		return errors.Errorf("getting replacement controller addresses: %w", err)
	}
	var podFQDN string
	if isK8s {
		if len(addresses) != 1 || addresses[0].Type != network.HostName || addresses[0].Value == "" {
			return errors.New("expected one DNS name for the replacement controller pod")
		}
		podFQDN = addresses[0].Value
	}
	bindAddress, err := c.DqliteBindAddressResolver(ctx, addresses)
	if err != nil {
		return errors.Capture(err)
	}

	if err := internalrecovery.BeginInitialisation(c.DataDir(), params.SHA256); err != nil {
		return errors.Capture(err)
	}

	if err := agentrecovery.Initialise(
		ctx, c.CurrentConfig(), contents, params, podFQDN, bindAddress, c.RecoverDqlite, logger,
	); err != nil {
		return errors.Capture(err)
	}
	newPassword, err := password.RandomPassword()
	if err != nil {
		return errors.Capture(err)
	}
	if err := c.ChangeConfig(func(agentConfig agent.ConfigSetter) error {
		agentConfig.SetPassword(newPassword)
		return nil
	}); err != nil {
		return errors.Errorf("cannot write agent config: %w", err)
	}
	return nil
}

// recoverDqlite wires the controller node service to the recovery session.
func recoverDqlite(
	ctx context.Context,
	mgr database.BootstrapNodeManager,
	bindAddress string,
	machineName string,
	logger corelogger.Logger,
	replay database.ReplayFunc,
) error {
	newControllerNodeService := func(runner coredatabase.TxnRunner) database.ControllerNodeService {
		state := controllernodestate.NewState(func(context.Context) (coredatabase.TxnRunner, error) {
			return runner, nil
		})
		return controllernodeservice.NewService(state, logger)
	}
	return database.RecoverDqlite(ctx, mgr, newControllerNodeService, bindAddress, machineName, logger, replay)
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/agent/agentbootstrap"
	"github.com/juju/juju/agent/agentrecovery"
	"github.com/juju/juju/cloud"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	"github.com/juju/juju/controller"
	coredatabase "github.com/juju/juju/core/database"
	jujuversion "github.com/juju/juju/core/version"
	controllernodeservice "github.com/juju/juju/domain/controllernode/service"
	controllernodestate "github.com/juju/juju/domain/controllernode/state"
	domainservices "github.com/juju/juju/domain/services"
	"github.com/juju/juju/environs"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	internalerrors "github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

// RecoverCommand prepares the identity and local configuration of a
// replacement controller allocated from a recovery archive, initialises the
// replacement Dqlite database, and replays the archived databases.
//
// On 4.1, jujuagentd is a single binary that runs both the controller role
// and the machine agent. On main, the controller is the jujud binary,
// delivered as a snap, while jujuagentd is a machine agent only. The
// replacement's controller material lives in runtime.conf rather than an
// agent.conf. This command generates a fresh system identity for the
// replacement, persists it to runtime.conf, and writes only the
// system-identity file into the data directory.
//
// A snap controller cannot read host-writable paths such as /var/lib/juju.
// Cloud-init therefore stages the recovery archive and parameters for
// jujud.init, which copies them into $SNAP_COMMON. That handoff is separate
// from the per-attempt dump staging below: recover-state extracts the archive
// into $SNAP_DATA/recovery/staging, serialises access with a lock, removes
// abandoned files before a retry, and cleans them up before marking replay
// complete.
type RecoverCommand struct {
	cmd.CommandBase
	agentconf.AgentConf

	Timeout                   time.Duration
	NewDqliteRunner           func(database.DqliteRecoveryConfig) agentrecovery.DqliteRunner
	DqliteBindAddressResolver agentbootstrap.DqliteBindAddressResolverFunc
}

// NewRecoverCommand returns a new RecoverCommand that has been initialised.
func NewRecoverCommand() *RecoverCommand {
	return &RecoverCommand{
		AgentConf:                 agentconf.NewAgentConf(""),
		NewDqliteRunner:           newDqliteRunner,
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
		return errors.Trace(err)
	}
	return c.AgentConf.CheckArgs(args)
}

// Run initialises state for a recovered controller.
func (c *RecoverCommand) Run(ctx *cmd.Context) error {
	recoveryDir := c.recoveryDir()
	// The recovery marker is staged immediately before recover-state runs;
	// its absence means the controller is not a recovery allocation.
	isRecovery, err := agent.IsRecovery(recoveryDir)
	if err != nil {
		return internalerrors.Errorf("checking recovery marker: %w", err)
	}
	if !isRecovery {
		return internalerrors.New("controller data directories hold no recovery marker")
	}

	params, err := internalrecovery.ReadParams(recoveryDir)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if !params.Node.RecoveryMode {
		return internalerrors.New("recovery params are not for a recovery allocation")
	}
	return internalerrors.Capture(c.initialiseRecoveryController(ctx, params))
}

// recoveryDir returns the directory the recovery markers are delivered to:
// $SNAP_COMMON for the snap controller, the data directory for the
// Kubernetes controller.
func (c *RecoverCommand) recoveryDir() string {
	if snapCommon := os.Getenv("SNAP_COMMON"); snapCommon != "" {
		return snapCommon
	}
	return c.DataDir()
}

// recoveryArchivePath returns the path that recover-state can read. The snap
// init command copies the host-staged archive into $SNAP_COMMON, while a
// Kubernetes controller receives it directly in its data directory.
func (c *RecoverCommand) recoveryArchivePath(params internalrecovery.Params) string {
	if snapCommon := os.Getenv("SNAP_COMMON"); snapCommon != "" {
		return filepath.Join(snapCommon, internalrecovery.ArchiveFile)
	}
	return params.ArchivePath
}

// initialiseRecoveryController prepares the replacement controller for its
// recovery allocation and replays the archived databases. The runtime config
// is never written as an agent.conf under agents/controller-<id>.
func (c *RecoverCommand) initialiseRecoveryController(
	ctx *cmd.Context, params internalrecovery.Params,
) (resultErr error) {
	// Resolve the runtime.conf path. For IAAS snap controllers, SNAP_DATA
	// overrides the --data-dir flag (see runFromRuntimeConf).
	runtimeCfgDir := c.DataDir()
	if snapData := os.Getenv("SNAP_DATA"); snapData != "" {
		runtimeCfgDir = snapData
	}
	runtimeCfgPath := filepath.Join(runtimeCfgDir, controllerruntimeconfig.Filename)
	runtimeCfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(runtimeCfgPath)
	if err != nil {
		return errors.Annotate(err, "reading controller runtime config")
	}

	stagingDir := filepath.Join(runtimeCfg.DataDir, "recovery", "staging")
	if err := os.MkdirAll(filepath.Dir(stagingDir), 0o700); err != nil {
		return internalerrors.Errorf("creating recovery staging parent directory: %w", err)
	}
	// Keep the lock outside stagingDir so clearing an interrupted attempt
	// cannot unlink the lock held by a live one. Process exit releases it.
	lock := flock.New(stagingDir + ".lock")
	locked, err := lock.TryLock()
	if err != nil {
		return internalerrors.Errorf("locking recovery staging directory: %w", err)
	}
	if !locked {
		return internalerrors.New("another recovery attempt is using the staging directory")
	}
	defer func() {
		if err := lock.Unlock(); err != nil {
			resultErr = internalerrors.Join(resultErr,
				internalerrors.Errorf("unlocking recovery staging directory: %w", err))
		}
	}()
	if err := os.RemoveAll(stagingDir); err != nil {
		return internalerrors.Errorf("clearing staged recovery dumps: %w", err)
	}

	// Markers make re-running recover-state safe: a completed initialisation
	// is a no-op, and a claimed-but-unfinished one must never be replayed.
	initialised, err := internalrecovery.HasMarker(
		c.recoveryDir(), internalrecovery.InitialisedFile, params.SHA256,
	)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if initialised {
		return nil
	}
	started, err := internalrecovery.HasMarker(
		c.recoveryDir(), internalrecovery.StartedFile, params.SHA256,
	)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if started {
		return internalerrors.New("recovery initialisation was already started; provision a new replacement")
	}

	stdCtx := ctx.Context
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		stdCtx, cancel = context.WithTimeout(stdCtx, c.Timeout)
		defer cancel()
	}

	if err := c.replayRecoveryArchive(stdCtx, params, runtimeCfg, runtimeCfgPath, stagingDir); err != nil {
		return internalerrors.Capture(err)
	}
	// All dumps have committed and their staged copies are gone. Record
	// completion even if cancellation has since arrived.
	if err := internalrecovery.WriteMarker(
		c.recoveryDir(), internalrecovery.InitialisedFile, params.SHA256,
	); err != nil {
		return internalerrors.Capture(err)
	}
	logger.Infof(stdCtx, "replayed archived controller and model databases")
	return nil
}

func (c *RecoverCommand) replayRecoveryArchive(
	ctx context.Context,
	params internalrecovery.Params,
	runtimeCfg controllerruntimeconfig.ControllerRuntimeConfig,
	runtimeCfgPath, stagingDir string,
) (resultErr error) {
	if err := os.Mkdir(stagingDir, 0o700); err != nil {
		return internalerrors.Errorf("creating recovery staging directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(stagingDir); err != nil {
			resultErr = internalerrors.Join(resultErr,
				internalerrors.Errorf("cleaning up staged recovery dumps: %w", err))
		}
	}()

	contents, archiveInfo, err := internalrecovery.ReadArchiveInto(
		ctx, logger, c.recoveryArchivePath(params), params.SHA256, stagingDir,
	)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if err := archiveInfo.CheckAgentVersion(jujuversion.Current); err != nil {
		return internalerrors.Capture(err)
	}
	if archiveInfo.ControllerModelUUID != runtimeCfg.ControllerModelUUID {
		return internalerrors.Errorf(
			"archive controller model %q does not match the bootstrap controller model %q",
			archiveInfo.ControllerModelUUID, runtimeCfg.ControllerModelUUID,
		)
	}

	// Generate a fresh system identity for the replacement controller. The
	// archived controller config carries no system identity, so the
	// replacement gets its own key pair; the public half is not propagated
	// into the archived controller config.
	args := params.Node
	info := controllerInfoFromRuntimeConfig(runtimeCfg)
	if err := ensureKeys(false, &args, &info); err != nil {
		return errors.Trace(err)
	}

	// Persist the generated system identity back to runtime.conf. The
	// controller application reads its identity from there at engine start.
	if err := controllerruntimeconfig.ChangeControllerRuntimeConfig(runtimeCfgPath, func(cfg *controllerruntimeconfig.ControllerRuntimeConfig) error {
		cfg.SystemIdentity = info.SystemIdentity
		return nil
	}); err != nil {
		return errors.Annotate(err, "persisting identity mutations to runtime config")
	}

	// Write the system identity file to the snap-private DataDir. The
	// in-memory agent config is never written to disk as agent.conf.
	controllerTag := names.NewControllerTag(runtimeCfg.ControllerUUID)
	modelTag := names.NewModelTag(runtimeCfg.ControllerModelUUID)
	controllerAgentTag := names.NewControllerAgentTag(runtimeCfg.ControllerID)
	agentConfigParams := agent.AgentConfigParams{
		Paths: agent.Paths{
			DataDir: runtimeCfg.DataDir,
			LogDir:  runtimeCfg.LogDir,
		},
		Tag:               controllerAgentTag,
		UpgradedToVersion: jujuversion.Current,
		Password:          runtimeCfg.AgentPassword,
		Controller:        controllerTag,
		Model:             modelTag,
		APIAddresses:      runtimeCfg.APIAddresses,
		CACert:            runtimeCfg.CACert,
	}
	agentCfgWriter, err := agent.NewStateMachineConfig(agentConfigParams, info)
	if err != nil {
		return errors.Annotate(err, "building in-memory controller agent config")
	}
	if err := agent.WriteSystemIdentityFile(agentCfgWriter); err != nil {
		return errors.Trace(err)
	}

	// Resolve the replacement controller's addresses from the provider, so
	// Dqlite binds and advertises an address the surviving controllers can
	// reach.
	cloudSpec, err := environscloudspec.MakeCloudSpec(
		args.ControllerCloud, args.ControllerCloudRegion, args.ControllerCloudCredential,
	)
	if err != nil {
		return internalerrors.Capture(err)
	}
	cloudSpec.IsControllerCloud = true
	openParams := environs.OpenParams{
		ControllerUUID: args.ControllerConfig.ControllerUUID(),
		Cloud:          cloudSpec,
		Config:         args.ControllerModelConfig,
	}
	var env environs.BootstrapEnviron
	if args.ControllerCloud.Type == cloud.CloudTypeKubernetes {
		env, err = environsNewCAAS(ctx, openParams, environs.NoopCredentialInvalidator())
	} else {
		env, err = environsNewIAAS(ctx, openParams, environs.NoopCredentialInvalidator())
	}
	if err != nil {
		return internalerrors.Capture(err)
	}

	addresses, err := bootstrapControllerAddresses(ctx, env, args.BootstrapMachineInstanceId)
	if err != nil {
		return internalerrors.Errorf("getting replacement controller addresses: %w", err)
	}
	bindAddress, err := c.DqliteBindAddressResolver(ctx, addresses)
	if err != nil {
		return internalerrors.Capture(err)
	}

	// Claim exclusive ownership before the Dqlite work: a concurrent or
	// repeated initialisation must never replay a partially initialised
	// database. The marker is retained on failure.
	if err := internalrecovery.BeginInitialisation(c.recoveryDir(), params.SHA256); err != nil {
		return internalerrors.Capture(err)
	}

	// On 4.1 the node manager is built from the agent.conf the single
	// binary wrote; on main the same controller material lives in
	// runtime.conf, so the node manager is built here.
	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              runtimeCfg.DataDir,
		CACert:               runtimeCfg.CACert,
		ControllerCert:       info.Cert,
		ControllerPrivateKey: info.PrivateKey,
	}, logger, coredatabase.NoopSlowQueryLogger{})
	runner := c.NewDqliteRunner(database.DqliteRecoveryConfig{
		NodeManager:  mgr,
		BindAddress:  bindAddress,
		ControllerID: runtimeCfg.ControllerID,
		Logger:       logger,
	})
	return internalerrors.Capture(runner.Run(ctx, func(
		ctx context.Context,
		session *database.DqliteSession,
		controller coredatabase.TxnRunner,
	) error {
		svc, err := domainservices.NewRecoveryServices(domainservices.RecoveryServicesConfig{
			Controller:        controller,
			WithModelDatabase: session.WithModelDatabase,
			Logger:            logger,
		})
		if err != nil {
			return internalerrors.Capture(err)
		}
		return internalerrors.Capture(internalrecovery.Load(ctx, svc.Recovery, contents, logger))
	}))
}

// controllerInfoFromRuntimeConfig builds the controller agent info from the
// archived controller material carried by runtime.conf.
func controllerInfoFromRuntimeConfig(
	runtimeCfg controllerruntimeconfig.ControllerRuntimeConfig,
) controller.ControllerAgentInfo {
	return controller.ControllerAgentInfo{
		Cert:           runtimeCfg.ControllerCert,
		PrivateKey:     runtimeCfg.ControllerPrivateKey,
		CAPrivateKey:   runtimeCfg.CAPrivateKey,
		APIPort:        runtimeCfg.APIPort,
		SystemIdentity: runtimeCfg.SystemIdentity,
	}
}

// newDqliteRunner wires the controller node service to the recovery session.
func newDqliteRunner(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
	newControllerNodeService := func(runner coredatabase.TxnRunner) database.ControllerNodeService {
		state := controllernodestate.NewState(func(context.Context) (coredatabase.TxnRunner, error) {
			return runner, nil
		})
		return controllernodeservice.NewService(state, cfg.Logger)
	}
	return database.NewDqliteRecovery(cfg, newControllerNodeService)
}

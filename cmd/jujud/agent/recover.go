// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"time"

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
	corelogger "github.com/juju/juju/core/logger"
	jujuversion "github.com/juju/juju/core/version"
	controllernodeservice "github.com/juju/juju/domain/controllernode/service"
	controllernodestate "github.com/juju/juju/domain/controllernode/state"
	"github.com/juju/juju/environs"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/internal/bootstrap"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/txn"
	internalerrors "github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

// RecoverDqliteFunc initialises the replacement controller's Dqlite
// database and replays its archived dumps. It is injectable for tests.
type RecoverDqliteFunc = agentrecovery.DqliteInitialiserFunc

// RecoverCommand prepares the identity and local configuration of a
// replacement controller allocated from a recovery archive, and initialises
// the replacement Dqlite database. It deliberately stops before importing
// any state: database import is not available in this build, and the
// controller application's dependency engine does not start while the
// recovery marker exists.
//
// The command mirrors the 4.1 recover-state flow, keeping the marker
// guards, the exclusive initialisation claim, the provider address
// resolution and the Dqlite node row, but the controller architecture
// around it changed between the 4.1 branch and main, and the command
// adapts to the differences:
//
// On 4.1, jujuagentd is a single binary that runs both the controller role
// and the machine agent, and the replacement reuses the archived identity
// material directly: recover-state reads the archived agent.conf written
// next to the recovery parameters and takes the Dqlite certificates from
// it, seeding it from the template-agent.conf configmap on Kubernetes. On
// main the controller is the jujud binary, delivered as a snap, while
// jujuagentd is a machine agent only. The replacement's material lives in
// the snap-delivered runtime.conf rather than an agent.conf, and this
// command never writes agents/controller-<id>/agent.conf: it reads the
// archived certificate material from runtime.conf, generates a fresh
// system identity for the replacement instead of reusing the archived
// one, persists that identity back into runtime.conf so the controller
// application picks it up at engine start, and writes only the
// system-identity file into the data directory. The Kubernetes controller
// follows the same path: main delivers runtime.conf to it through the
// controller-config-seed init container, so both cloud types share one
// configuration source.
//
// Snap confinement shapes where those files live. The snap controller
// cannot read host-writable paths such as /var/lib/juju, so cloud-init
// stages the material in a temporary directory and hands it over by
// running jujud init inside the snap's context. jujud init writes
// runtime.conf into $SNAP_DATA, which is specific to the installed snap
// revision, and copies bootstrap-params and the empty recovery/params
// marker into $SNAP_COMMON, which survives snap refreshes. recover-state
// follows that layout: runtime.conf is read from $SNAP_DATA when it is
// set, and the recovery markers are looked for in $SNAP_COMMON when it is
// set (snap controllers) and in the data directory otherwise.
//
// The parameter source differs too. On 4.1 the command reads populated
// recovery parameters, carrying the archive path, its checksum, the agent
// version, the machine name and the archived node configuration. On main
// the staged recovery/params file is an empty marker until a later
// recovery stage populates it, so the node material comes from the
// bootstrap-params file that cloud-init staged alongside it. For the same
// reason the staged archive is not validated here and the markers are not
// yet bound to a checksum: the checksum is transient and never serialised
// into the bootstrap params. Binding the markers, validating the archive
// and replaying its databases return once the recovery stage populates
// the parameters file; until then the Dqlite initialiser's replay
// callback does nothing.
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
		return errors.Trace(err)
	}
	return c.AgentConf.CheckArgs(args)
}

// Run initialises state for a recovered controller.
func (c *RecoverCommand) Run(ctx *cmd.Context) error {
	// The recovery marker is staged immediately before recover-state runs;
	// its absence means the controller is not a recovery allocation. The
	// snap controller receives the marker in $SNAP_COMMON, the Kubernetes
	// controller in its data directory.
	isRecovery, err := agent.IsRecovery(c.recoveryDir())
	if err != nil {
		return internalerrors.Errorf("checking recovery marker: %w", err)
	}
	if !isRecovery {
		return internalerrors.New("controller data directories hold no recovery marker")
	}

	// Unlike the 4.1 flow, main's recovery allocation parameters arrive
	// through the bootstrap params file: the staged recovery/params file is
	// an empty marker until a later recovery stage populates it.
	bootstrapParamsData, err := os.ReadFile(bootstrap.BootstrapParamsPath(c.DataDir()))
	if err != nil {
		return internalerrors.Errorf("reading bootstrap params file: %w", err)
	}
	var args instancecfg.StateInitializationParams
	if err := args.Unmarshal(bootstrapParamsData); err != nil {
		return internalerrors.Capture(err)
	}
	if !args.RecoveryMode {
		return internalerrors.New("bootstrap params are not for a recovery allocation")
	}
	return internalerrors.Capture(c.initialiseRecoveryController(ctx, args))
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

// initialiseRecoveryController prepares the replacement controller for its
// recovery allocation and initialises its Dqlite database with its
// controller node row. It never imports archived state. The runtime config
// is never written as an agent.conf under agents/controller-<id>.
func (c *RecoverCommand) initialiseRecoveryController(
	ctx *cmd.Context, args instancecfg.StateInitializationParams,
) error {
	// Markers make re-running recover-state safe: a completed initialisation
	// is a no-op, and a claimed-but-unfinished one must never be replayed.
	// The markers record the archive checksum so that they are invalidated
	// when the parameters name a different archive; main's bootstrap params
	// carry no checksum yet, so the markers are currently unbound.
	checksum := ""
	initialised, err := internalrecovery.HasMarker(
		c.recoveryDir(), internalrecovery.InitialisedFile, checksum,
	)
	if err != nil {
		return internalerrors.Capture(err)
	}
	if initialised {
		return nil
	}
	started, err := internalrecovery.HasMarker(
		c.recoveryDir(), internalrecovery.StartedFile, checksum,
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

	// Generate a fresh system identity for the replacement controller. The
	// archived controller config carries no system identity, so the
	// replacement gets its own key pair; the public half is not propagated
	// into the archived controller config.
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
		env, err = environsNewCAAS(stdCtx, openParams, environs.NoopCredentialInvalidator())
	} else {
		env, err = environsNewIAAS(stdCtx, openParams, environs.NoopCredentialInvalidator())
	}
	if err != nil {
		return internalerrors.Capture(err)
	}

	addresses, err := bootstrapControllerAddresses(stdCtx, env, args.BootstrapMachineInstanceId)
	if err != nil {
		return internalerrors.Errorf("getting replacement controller addresses: %w", err)
	}
	bindAddress, err := c.DqliteBindAddressResolver(stdCtx, addresses)
	if err != nil {
		return internalerrors.Capture(err)
	}

	// Claim exclusive ownership before the Dqlite work: a concurrent or
	// repeated initialisation must never replay a partially initialised
	// database. The marker is retained on failure.
	if err := internalrecovery.BeginInitialisation(c.recoveryDir(), checksum); err != nil {
		return internalerrors.Capture(err)
	}

	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              runtimeCfg.DataDir,
		CACert:               runtimeCfg.CACert,
		ControllerCert:       info.Cert,
		ControllerPrivateKey: info.PrivateKey,
	}, logger, coredatabase.NoopSlowQueryLogger{})
	// Main has no archive to replay yet: the archive path and checksum
	// arrive with the recovery stage that populates the params file, so
	// the replay callback does nothing here. 4.1's recover-state loads
	// the archived dumps through this callback.
	var replayNothing database.ReplayFunc = func(
		context.Context, *database.DqliteSession, *txn.RecoveryRunner,
	) error {
		return nil
	}
	if err := c.RecoverDqlite(stdCtx, mgr, bindAddress, runtimeCfg.ControllerID, logger, replayNothing); err != nil {
		return internalerrors.Capture(err)
	}
	if err := internalrecovery.WriteMarker(
		c.recoveryDir(), internalrecovery.InitialisedFile, checksum,
	); err != nil {
		return internalerrors.Capture(err)
	}

	logger.Infof(ctx, "recovery database import is not available in this build; stopped after Dqlite initialisation")
	return nil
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

// recoverDqlite wires the controller node service to the recovery session
// and replays the archived dumps through it.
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

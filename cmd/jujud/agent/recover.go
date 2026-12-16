// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"github.com/juju/names/v6"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/agent/agentbootstrap"
	"github.com/juju/juju/agent/agentrecovery"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	"github.com/juju/juju/controller"
	coreapplication "github.com/juju/juju/core/application"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/network"
	jujuversion "github.com/juju/juju/core/version"
	controllernodeservice "github.com/juju/juju/domain/controllernode/service"
	controllernodestate "github.com/juju/juju/domain/controllernode/state"
	"github.com/juju/juju/environs"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/password"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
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
	// Reconciliation, the runtime.conf password write and staging cleanup
	// succeeded. Record completion even if cancellation has since arrived.
	if err := internalrecovery.WriteMarker(
		c.recoveryDir(), internalrecovery.InitialisedFile, params.SHA256,
	); err != nil {
		return internalerrors.Capture(err)
	}
	logger.Infof(stdCtx, "imported recovery archive and verified the object store")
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

	// The replacement's bootstrap nonce authenticates the machine agent.
	// Main's bootstrap writes it to the data directory's nonce file, as
	// cloud-init does for machines and the pod bootstrap does for
	// Kubernetes; 4.1 read it from the bootstrap-written agent.conf. An
	// absent file leaves the archived nonce in place.
	replacementNonce, err := readReplacementNonce(runtimeCfg.DataDir)
	if err != nil {
		return internalerrors.Capture(err)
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
		Nonce:             replacementNonce,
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
	var broker caas.Broker
	if args.ControllerCloud.Type == cloud.CloudTypeKubernetes {
		broker, err = environsNewCAAS(ctx, openParams, environs.NoopCredentialInvalidator())
		env = broker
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
	var k8s *agentrecovery.K8sReplacement
	if args.ControllerCloud.Type == cloud.CloudTypeKubernetes {
		// Resolve the replacement pod's live Service, seeded credentials and
		// introduction nonce before the claim, so a malformed replacement is
		// rejected without burning the allocation.
		if k8s, err = c.k8sReplacement(ctx, broker, addresses); err != nil {
			return internalerrors.Capture(err)
		}
	}
	bindAddress, err := c.DqliteBindAddressResolver(ctx, addresses)
	if err != nil {
		return internalerrors.Capture(err)
	}

	// The bootstrap admin secret carried by runtime.conf is the archived
	// administrator's password; reconciliation resets the admin account to
	// it, so the in-memory agent config exposes it as the old password.
	agentCfgWriter.SetOldPassword(runtimeCfg.AgentPassword)

	// Rotate the replacement's agent credential: reconciliation installs
	// this fresh password on the replacement's agent records, and it is
	// persisted below so the controller engine reads it from runtime.conf
	// at start.
	newPassword, err := password.RandomPassword()
	if err != nil {
		return internalerrors.Capture(err)
	}
	initialiser, err := agentrecovery.NewInitialiser(agentrecovery.InitialiseConfig{
		AgentConfig:     agentCfgWriter,
		Contents:        contents,
		Recovery:        params,
		BindAddress:     bindAddress,
		AgentPassword:   newPassword,
		K8s:             k8s,
		NewDqliteRunner: c.NewDqliteRunner,
		Logger:          logger,
	})
	if err != nil {
		return internalerrors.Capture(err)
	}

	// Claim exclusive ownership before the Dqlite work: a concurrent or
	// repeated initialisation must never replay a partially initialised
	// database. The marker is retained on failure.
	if err := internalrecovery.BeginInitialisation(c.recoveryDir(), params.SHA256); err != nil {
		return internalerrors.Capture(err)
	}
	if err := initialiser.Run(ctx); err != nil {
		return internalerrors.Capture(err)
	}
	if err := controllerruntimeconfig.ChangeControllerRuntimeConfig(runtimeCfgPath, func(cfg *controllerruntimeconfig.ControllerRuntimeConfig) error {
		cfg.AgentPassword = newPassword
		return nil
	}); err != nil {
		return internalerrors.Errorf("persisting the rotated agent password to runtime config: %w", err)
	}
	return nil
}

// readReplacementNonce reads the replacement's bootstrap nonce from the data
// directory's nonce file. A missing file is not an error: the rebind then
// leaves the archived nonce on the machine record.
func readReplacementNonce(dataDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, cloudconfig.NonceFile))
	if err != nil && !os.IsNotExist(err) {
		return "", internalerrors.Errorf("reading replacement bootstrap nonce: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// k8sReplacement gathers the replacement pod's live API Service, the seeded
// unit and application passwords and the per-ordinal introduction nonce. The
// same Secret and nonce feed the controller pod's own bootstrap, so they are
// read here to reconcile the recovered records with the replacement.
func (c *RecoverCommand) k8sReplacement(
	ctx context.Context,
	broker caas.Broker,
	addresses network.ProviderAddresses,
) (*agentrecovery.K8sReplacement, error) {
	if len(addresses) != 1 || addresses[0].Type != network.HostName || addresses[0].Value == "" {
		return nil, internalerrors.New("expected one DNS name for the replacement controller pod")
	}
	service, err := broker.GetService(ctx, coreapplication.ControllerApplicationName, true)
	if err != nil {
		return nil, internalerrors.Errorf("getting replacement controller API Service: %w", err)
	}
	if service == nil || service.Id == "" {
		return nil, internalerrors.New("replacement controller API Service has not been provisioned")
	}
	unitPassword := os.Getenv(k8sconstants.EnvJujuK8sUnitPassword)
	applicationPassword := os.Getenv(k8sconstants.EnvJujuK8sApplicationPassword)
	if len(unitPassword) < password.MinAgentPasswordLength || len(applicationPassword) < password.MinAgentPasswordLength {
		return nil, internalerrors.New("missing or invalid replacement controller unit or application password")
	}
	raw, err := os.ReadFile(filepath.Join(c.DataDir(), cloudconfig.NonceFile))
	if err != nil {
		return nil, internalerrors.Errorf("reading replacement controller introduction nonce: %w", err)
	}
	nonce := strings.TrimSpace(string(raw))
	if nonce == "" {
		return nil, internalerrors.New("missing replacement controller introduction nonce")
	}
	return &agentrecovery.K8sReplacement{
		PodFQDN:             addresses[0].Value,
		APIService:          *service,
		UnitPassword:        unitPassword,
		ApplicationPassword: applicationPassword,
		IntroductionNonce:   nonce,
	}, nil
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

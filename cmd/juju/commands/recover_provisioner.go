// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"context"
	"maps"
	"os"
	"os/signal"
	"sort"
	"time"

	"github.com/juju/clock"
	"github.com/juju/names/v6"
	"github.com/juju/retry"
	jujusshtools "github.com/juju/utils/v4/ssh"

	"github.com/juju/juju/api/jujuclient"
	"github.com/juju/juju/caas"
	jujucloud "github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/juju/common"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/arch"
	"github.com/juju/juju/core/base"
	"github.com/juju/juju/core/network"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/cloudspec"
	environscmd "github.com/juju/juju/environs/cmd"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/password"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	jujussh "github.com/juju/juju/internal/ssh"
	internalstorage "github.com/juju/juju/internal/storage"
)

const (
	// recoveryAllocationTimeout bounds provider preparation, replacement
	// allocation and agent startup after the client has resolved the cloud
	// and credentials.
	recoveryAllocationTimeout = 20 * time.Minute

	// recoveryConnectTimeout bounds endpoint discovery and waiting for the
	// recovered controller's API after the replacement has started.
	recoveryConnectTimeout = 5 * time.Minute

	// recoveryDialRetryDelay is the delay between attempts to connect to
	// the replacement instance during bootstrap configuration.
	recoveryDialRetryDelay = 5 * time.Second

	// recoveryDialAddressesDelay is the delay between refreshing the
	// replacement instance addresses during bootstrap configuration.
	recoveryDialAddressesDelay = 5 * time.Second
)

// provisionRecovery allocates a replacement machine or Kubernetes namespace
// and starts the agent that imports the recovery archive.
func provisionRecovery(
	command *recoveryCommand,
	ctx *cmd.Context,
	store jujuclient.ClientStore,
	archivePath string,
	info *recovery.ArchiveInfo,
) error {
	// Both allocation and the subsequent connection must unwind on Ctrl-C.
	interruptCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	ctx = ctx.With(interruptCtx)
	if jujucloud.CloudTypeIsCAAS(info.CloudType) {
		// Kubernetes recovery does not obtain its agent from the archive.
		if err := info.CheckAgentVersion(jujuversion.Current); err != nil {
			return errors.Capture(err)
		}
		return provisionK8sRecovery(command, ctx, store, archivePath, info)
	}
	// Machine recovery can use the archived agent, but that agent must
	// understand the bootstrap parameters written by this client.
	if err := info.CheckAgentCompatibility(jujuversion.Current); err != nil {
		return errors.Capture(err)
	}
	return provisionMachineRecovery(command, ctx, store, archivePath, info)
}

// provisionMachineRecovery starts a replacement controller machine, uploads
// the archive and initialises the replacement Dqlite database.
func provisionMachineRecovery(
	command *recoveryCommand,
	ctx *cmd.Context,
	store jujuclient.ClientStore,
	archivePath string,
	info *recovery.ArchiveInfo,
) error {
	params, err := recoveryParamsFromArchive(info)
	if err != nil {
		return errors.Capture(err)
	}
	if !names.IsValidMachine(info.ControllerID) {
		return errors.New("archive does not record a usable controller machine")
	}
	params.MachineID = info.ControllerID

	// The recovering client's public keys are installed on the replacement
	// instance so bootstrap configuration can connect to it.
	keyFiles := jujusshtools.PrivateKeyFiles()
	if len(keyFiles) == 0 {
		return errors.New("no Juju SSH keys available for recovery")
	}
	sort.Strings(keyFiles)
	authorizedKeys, err := jujussh.PublicKeysForPrivateKeyFiles(keyFiles)
	if err != nil {
		return errors.Errorf("reading Juju recovery SSH key: %w", err)
	}

	target, err := resolveRecoveryTarget(ctx, store, info)
	if err != nil {
		return errors.Capture(err)
	}
	allocationCtx, cancel := context.WithTimeout(ctx, recoveryAllocationTimeout)
	defer cancel()
	provisionCtx := environscmd.BootstrapContext(allocationCtx, ctx)
	allocation, err := openRecoveryAllocation(provisionCtx, store, info, target)
	if err != nil {
		return errors.Capture(err)
	}

	target.apply(&params.AllocationParams)
	params.CloudCredentialName = target.credentialName
	params.CAPrivateKey = info.CAPrivateKey
	params.AdminSecret = allocation.adminSecret
	params.BootstrapSSHAuthorizedKeys = authorizedKeys
	params.DialOpts = environs.BootstrapDialOpts{
		Timeout:        recoveryAllocationTimeout,
		IdentityFiles:  keyFiles,
		RetryDelay:     recoveryDialRetryDelay,
		AddressesDelay: recoveryDialAddressesDelay,
	}
	params.ArchivePath = archivePath
	params.ArchiveSHA256 = info.Checksum
	params.SystemIdentity = info.SystemIdentity

	instanceID, err := bootstrap.RecoverMachine(provisionCtx, allocation.environ, params)
	if err != nil {
		return handleRecoveryAllocationError(store, info.ControllerName, err)
	}
	finder, err := environs.NewBootstrapAddressFinder(allocation.environ, instanceID)
	if err != nil {
		return registeredControllerError(info.ControllerName, "instance", string(instanceID), err)
	}
	if err := allocation.connect(ctx, command, store, info, finder.BootstrapControllerAddresses); err != nil {
		return registeredControllerError(info.ControllerName, "instance", string(instanceID), err)
	}
	return nil
}

// provisionK8sRecovery prepares and starts a replacement controller pod in
// the replacement namespace from the recovery archive.
func provisionK8sRecovery(
	command *recoveryCommand,
	ctx *cmd.Context,
	store jujuclient.ClientStore,
	archivePath string,
	info *recovery.ArchiveInfo,
) error {
	params, err := k8sRecoveryParamsFromArchive(info)
	if err != nil {
		return errors.Capture(err)
	}
	if info.ControllerID != "" && info.ControllerID != "0" {
		return errors.Errorf(
			"archive records Kubernetes controller ordinal %q; recovery only supports controller/0",
			info.ControllerID,
		)
	}

	target, err := resolveRecoveryTarget(ctx, store, info)
	if err != nil {
		return errors.Capture(err)
	}
	allocationCtx, cancel := context.WithTimeout(ctx, recoveryAllocationTimeout)
	defer cancel()
	provisionCtx := environscmd.BootstrapContext(allocationCtx, ctx)
	allocation, err := openRecoveryAllocation(provisionCtx, store, info, target)
	if err != nil {
		return errors.Capture(err)
	}

	target.apply(&params.AllocationParams)
	params.CloudCredentialName = target.credentialName
	params.CAPrivateKey = info.CAPrivateKey
	params.AdminSecret = allocation.adminSecret
	params.DialOpts.Timeout = recoveryAllocationTimeout
	params.ArchivePath = archivePath
	params.ArchiveSHA256 = info.Checksum
	params.SystemIdentity = info.SystemIdentity

	namespace, err := bootstrap.RecoverK8s(provisionCtx, allocation.environ, params)
	if err != nil {
		return handleRecoveryAllocationError(store, info.ControllerName, err)
	}
	if err := allocation.connect(ctx, command, store, info, allocation.k8sControllerAddresses); err != nil {
		return registeredControllerError(info.ControllerName, "namespace", namespace, err)
	}
	return nil
}

func registeredControllerError(controllerName, replacementKind, replacementID string, err error) error {
	return errors.Errorf("controller %q is registered locally (replacement %s %q): %w",
		controllerName, replacementKind, replacementID, err)
}

// handleRecoveryAllocationError rolls back the registration unless the agent
// may already be using the generated password in the client's controller record.
func handleRecoveryAllocationError(store jujuclient.ClientStore, name string, allocationErr error) error {
	if errors.Is(allocationErr, environs.ErrRecoveryAgentMayBeRunning) {
		return errors.Errorf("controller %q registered locally: %w", name, allocationErr)
	}
	if err := store.RemoveController(name); err != nil {
		return errors.Join(allocationErr, errors.Errorf("removing recovery controller record: %w", err))
	}
	return errors.Capture(allocationErr)
}

// recoveryAllocation is the replacement environment together with the archived
// inputs used to provision and connect to the controller.
type recoveryAllocation struct {
	environ          environs.BootstrapEnviron
	controllerConfig controller.Config
	adminSecret      string
}

// connect discovers the replacement endpoints and selects the controller once
// the client can reach its API.
func (a *recoveryAllocation) connect(
	ctx *cmd.Context,
	command *recoveryCommand,
	store jujuclient.ClientStore,
	info *recovery.ArchiveInfo,
	getAddresses func(context.Context) (network.ProviderAddresses, error),
) error {
	stdCtx, cancel := context.WithTimeout(ctx, recoveryConnectTimeout)
	defer cancel()
	connectCtx := environscmd.BootstrapContext(stdCtx, ctx)
	addresses, err := waitForRecoveryAddresses(connectCtx, getAddresses)
	if err != nil {
		return errors.Capture(err)
	}
	if err := saveControllerConnection(connectCtx, store, info.ControllerName,
		a.environ, a.controllerConfig, info.AgentVersion.String(), addresses,
	); err != nil {
		return errors.Capture(err)
	}
	modelName := modelcmd.JoinModelName(info.ControllerName, bootstrap.ControllerModelName)
	if err := command.SetModelIdentifier(modelName, false); err != nil {
		return errors.Capture(err)
	}
	if err := common.WaitForControllerAPI(connectCtx, &command.ModelCommandBase, info.ControllerName, command.tryAPI); err != nil {
		return errors.Capture(err)
	}
	if err := store.SetCurrentController(info.ControllerName); err != nil {
		return errors.Capture(err)
	}
	ctx.Infof("Recovery complete, controller %q is now available", info.ControllerName)
	return nil
}

// waitForRecoveryAddresses retries a successful but empty lookup while the
// provider assigns addresses to the replacement.
func waitForRecoveryAddresses(
	ctx context.Context,
	getAddresses func(context.Context) (network.ProviderAddresses, error),
) (network.ProviderAddresses, error) {
	addressesPending := errors.New("replacement controller API addresses are pending")
	var addresses network.ProviderAddresses
	err := retry.Call(retry.CallArgs{
		Clock:    clock.WallClock,
		Delay:    recoveryDialAddressesDelay,
		Attempts: retry.UnlimitedAttempts,
		Stop:     ctx.Done(),
		Func: func() error {
			var err error
			addresses, err = getAddresses(ctx)
			if err == nil && len(addresses) == 0 {
				return addressesPending
			}
			return err
		},
		IsFatalError: func(err error) bool { return err != addressesPending },
	})
	// A provider can return a stopped retry of its own.
	if retry.IsRetryStopped(err) && retry.LastError(err) == addressesPending {
		return nil, errors.Errorf("waiting for replacement controller API addresses: %w", ctx.Err())
	}
	if err != nil {
		return nil, errors.Capture(err)
	}
	return addresses, nil
}

// k8sControllerAddresses fetches the external and cluster API addresses.
func (a *recoveryAllocation) k8sControllerAddresses(ctx context.Context) (network.ProviderAddresses, error) {
	manager, ok := a.environ.(caas.ServiceManager)
	if !ok {
		return nil, errors.Errorf("recovery provider %T cannot resolve the controller service", a.environ)
	}
	svc, err := manager.GetService(ctx, k8sconstants.JujuControllerStackName, true)
	if err != nil {
		return nil, errors.Capture(err)
	}
	if svc == nil || len(svc.Addresses) == 0 {
		return nil, errors.New("replacement controller service has no API addresses")
	}
	return svc.Addresses, nil
}

// openRecoveryAllocation prepares the replacement environment and registers
// the controller and its generated admin password locally.
func openRecoveryAllocation(
	ctx environs.BootstrapContext,
	store jujuclient.ClientStore,
	info *recovery.ArchiveInfo,
	target *recoveryTarget,
) (*recoveryAllocation, error) {
	adminSecret, err := password.RandomPassword()
	if err != nil {
		return nil, errors.Capture(err)
	}
	environ, err := bootstrap.PrepareController(jujucloud.CloudTypeIsCAAS(info.CloudType), ctx, store, bootstrap.PrepareParams{
		ControllerConfig: target.controllerConfig,
		ModelConfig:      target.modelConfig.AllAttrs(),
		ControllerName:   info.ControllerName,
		Cloud:            target.spec,
		CredentialName:   target.credentialName,
		AdminSecret:      adminSecret,
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return &recoveryAllocation{
		adminSecret:      adminSecret,
		environ:          environ,
		controllerConfig: target.controllerConfig,
	}, nil
}

// recoveryParamsFromArchive prepares the machine-specific inputs before cloud
// access. The client can run on a different platform from the controller.
func recoveryParamsFromArchive(info *recovery.ArchiveInfo) (bootstrap.MachineRecoveryParams, error) {
	if info.SourceBase == "" {
		return bootstrap.MachineRecoveryParams{}, errors.New("archive does not record a usable controller base")
	}
	targetBase, err := base.ParseBaseFromString(info.SourceBase)
	if err != nil {
		return bootstrap.MachineRecoveryParams{}, errors.Errorf("archive does not record a usable controller base: %w", err)
	}
	targetArch := arch.NormaliseArch(info.SourceArch)
	if !arch.IsSupportedArch(targetArch) {
		return bootstrap.MachineRecoveryParams{}, errors.Errorf("archive does not record a usable controller architecture: %q", info.SourceArch)
	}
	// The archived architecture is authoritative: allocation pins it over
	// whatever the recorded constraint says.
	bootstrapConstraints := info.ControllerConstraints
	bootstrapConstraints.Arch = &targetArch
	return bootstrap.MachineRecoveryParams{
		AllocationParams: bootstrap.AllocationParams{
			ControllerName:          info.ControllerName,
			ModelConstraints:        info.ModelConstraints,
			BootstrapConstraints:    bootstrapConstraints,
			StoragePools:            cloneStoragePools(info.StoragePools),
			BootstrapBase:           targetBase,
			SupportedBootstrapBases: []base.Base{targetBase},
		},
		ControllerRecoveryParams: bootstrap.ControllerRecoveryParams{
			AgentVersion: info.AgentVersion,
		},
		Arch: targetArch,
	}, nil
}

// k8sRecoveryParamsFromArchive prepares the Kubernetes allocation inputs
// before cloud access.
func k8sRecoveryParamsFromArchive(info *recovery.ArchiveInfo) (bootstrap.K8sRecoveryParams, error) {
	if info.ControllerName == "" {
		return bootstrap.K8sRecoveryParams{}, errors.New("recovery archive does not record the source controller name")
	}
	return bootstrap.K8sRecoveryParams{
		AllocationParams: bootstrap.AllocationParams{
			ControllerName:          info.ControllerName,
			ModelConstraints:        info.ModelConstraints,
			BootstrapConstraints:    info.ControllerConstraints,
			StoragePools:            cloneStoragePools(info.StoragePools),
			SupportedBootstrapBases: base.ControllerBases(),
		},
		ControllerRecoveryParams: bootstrap.ControllerRecoveryParams{
			AgentVersion: info.AgentVersion,
		},
		ControllerServiceType:  info.ControllerServiceType,
		ControllerExternalName: info.ControllerExternalName,
		ControllerExternalIPs:  append([]string(nil), info.ControllerExternalIPs...),
	}, nil
}

// cloneStoragePools copies the archived storage pools so allocation cannot
// mutate the validated archive summary. The bootstrap representation is shared
// by value, so each pool's attributes are copied too.
func cloneStoragePools(pools map[string]internalstorage.Attrs) map[string]internalstorage.Attrs {
	if len(pools) == 0 {
		return nil
	}
	cloned := make(map[string]internalstorage.Attrs, len(pools))
	for name, attrs := range pools {
		cloned[name] = maps.Clone(attrs)
	}
	return cloned
}

type recoveryTarget struct {
	cloud            jujucloud.Cloud
	spec             cloudspec.CloudSpec
	credentialName   string
	controllerConfig controller.Config
	modelConfig      *config.Config
}

// apply fills the shared allocation inputs from the resolved recovery target.
func (t *recoveryTarget) apply(params *bootstrap.AllocationParams) {
	params.Cloud = t.cloud
	params.CloudRegion = t.spec.Region
	params.CloudCredential = t.spec.Credential
	params.ControllerConfig = t.controllerConfig
}

// resolveRecoveryTarget resolves the cloud, credentials and archived
// configuration before the provider's allocation deadline starts.
func resolveRecoveryTarget(ctx *cmd.Context, store jujuclient.ClientStore, info *recovery.ArchiveInfo) (*recoveryTarget, error) {
	isK8s := jujucloud.CloudTypeIsCAAS(info.CloudType)
	cloud, err := common.CloudByName(info.CloudName)
	if err != nil {
		return nil, errors.Capture(err)
	}
	if err := info.CheckProviderFamily(cloud.Type); err != nil {
		return nil, errors.Capture(err)
	}
	provider, err := environs.Provider(info.CloudType)
	if err != nil {
		return nil, errors.Capture(err)
	}
	if finalizer, ok := provider.(environs.CloudFinalizer); ok {
		finalized, err := finalizer.FinalizeCloud(ctx, *cloud)
		if err != nil {
			return nil, errors.Capture(err)
		}
		cloud = &finalized
	}
	if isK8s && cloud.HostCloudRegion == "" {
		return nil, errors.New("recovery cloud does not record a host cloud region; re-import it with juju add-k8s --client")
	}
	credentialArgs := modelcmd.GetCredentialsParams{Cloud: *cloud}
	if !isK8s {
		credentialArgs.CloudRegion = info.CloudRegion
	}
	credential, credentialName, regionName, _, err := common.GetOrDetectCredential(
		ctx, store, provider, credentialArgs,
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	// Machine clouds pin the archived region: allocating anywhere else would
	// move the replacement controller out of the location the archive
	// records, and a region this cloud definition does not know fails here
	// rather than silently falling back. A Kubernetes cloud names regions
	// after local kubeconfig contexts, so the archived name can be stale
	// once the cloud is re-imported on this client: the locally resolved
	// region wins.
	targetRegion := info.CloudRegion
	if isK8s || targetRegion == "" {
		targetRegion = regionName
	}
	region, err := common.ChooseCloudRegion(*cloud, targetRegion)
	if err != nil {
		return nil, errors.Capture(err)
	}
	spec, err := cloudspec.MakeCloudSpec(*cloud, region.Name, credential)
	if err != nil {
		return nil, errors.Capture(err)
	}
	spec.IsControllerCloud = true
	controllerConfig, modelConfig, err := recoveryConfigs(ctx, info, provider)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return &recoveryTarget{
		cloud:            *cloud,
		spec:             spec,
		credentialName:   credentialName,
		controllerConfig: controllerConfig,
		modelConfig:      modelConfig,
	}, nil
}

// recoveryConfigs builds the controller and controller model configuration the
// replacement is allocated with. Archived settings are preserved so provider
// specific values, such as an LXD project, allocate into the same target as the
// source controller; the archived identity and agent version always win over a
// stale stored value.
func recoveryConfigs(
	ctx context.Context,
	info *recovery.ArchiveInfo,
	provider environs.EnvironProvider,
) (controller.Config, *config.Config, error) {
	rawController := make(map[string]any, len(info.ControllerConfig)+1)
	for k, v := range info.ControllerConfig {
		rawController[k] = v
	}
	if info.ControllerName != "" {
		rawController[controller.ControllerName] = info.ControllerName
	}
	controllerConfig, err := controller.NewConfig(
		info.ControllerUUID, info.CACert, rawController)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	rawModel := make(map[string]any, len(info.ControllerModelConfig)+4)
	for k, v := range info.ControllerModelConfig {
		rawModel[k] = v
	}
	rawModel[config.NameKey] = bootstrap.ControllerModelName
	rawModel[config.TypeKey] = info.CloudType
	rawModel[config.UUIDKey] = info.ControllerModelUUID
	rawModel[config.AgentVersionKey] = info.AgentVersion.String()
	// The local bootstrap name is conventional; the archived UUID identifies
	// the model.
	modelConfig, err := config.New(config.UseDefaults, rawModel)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	if provider != nil {
		// Let the provider coerce and validate its own attributes (such as
		// LXD's project or EC2's vpc-id-force) via its standard Validate path.
		modelConfig, err = provider.Validate(ctx, modelConfig, nil)
		if err != nil {
			return nil, nil, errors.Capture(err)
		}
	}
	return controllerConfig, modelConfig, nil
}

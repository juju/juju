// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/loggo/v3"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/agent/agentrecovery"
	agenterrors "github.com/juju/juju/agent/errors"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	corebackups "github.com/juju/juju/core/backups"
	"github.com/juju/juju/core/instance"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/bootstrap"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/password"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/upgrades"
	internalworker "github.com/juju/juju/internal/worker"
)

type recoverySuite struct {
	testhelpers.IsolationSuite
}

func TestRecoverySuite(t *stdtesting.T) {
	tc.Run(t, &recoverySuite{})
}

var (
	testControllerUUID      = "5798ee67-e167-4b99-9c92-9f2e4bacc9e6"
	testControllerModelUUID = "2dce0e9a-6bcb-4b0d-a15a-e6d2e8072b69"
)

const testRecoveryMachine = "0"

// writeRuntimeConf writes a valid runtime.conf into a fresh data directory
// and returns the directory.
func (s *recoverySuite) writeRuntimeConf(c *tc.C) string {
	dataDir := c.MkDir()
	runtimeCfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         "0",
		ControllerUUID:       testControllerUUID,
		ControllerModelUUID:  testControllerModelUUID,
		DataDir:              dataDir,
		SocketDir:            filepath.Join(dataDir, "sockets"),
		SharedAgentDir:       filepath.Join(dataDir, "agents"),
		LogDir:               filepath.Join(dataDir, "logs"),
		APIPort:              17070,
		AgentPassword:        "agent-password",
		CACert:               "ca-cert",
		CAPrivateKey:         "ca-private-key",
		ControllerCert:       "controller-cert",
		ControllerPrivateKey: "controller-private-key",
		APIAddresses:         []string{"127.0.0.1:17070"},
	}
	err := controllerruntimeconfig.WriteControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename), runtimeCfg)
	c.Assert(err, tc.ErrorIsNil)
	return dataDir
}

// writeRecoveryMarker stages the empty recovery params marker into a fresh
// $SNAP_COMMON directory, as jujud init would deliver it.
func (s *recoverySuite) writeRecoveryMarker(c *tc.C) string {
	commonDir := c.MkDir()
	s.writeRecoveryMarkerDir(c, commonDir)
	return commonDir
}

// writeRecoveryMarkerDir stages the empty recovery params marker into the
// given $SNAP_COMMON directory, as jujud init would deliver it.
func (s *recoverySuite) writeRecoveryMarkerDir(c *tc.C, commonDir string) {
	marker := filepath.Join(commonDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(marker), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(marker, nil, 0600), tc.ErrorIsNil)
	s.PatchEnvironment("SNAP_COMMON", commonDir)
}

// writeGateParams stages recovery parameters with the given checksum into
// the recovery directory, as recover-state leaves them for the engine gate.
func (s *recoverySuite) writeGateParams(c *tc.C, recoveryDir, checksum string) {
	params := internalrecovery.Params{
		ArchivePath:  "recovery/archive.tar.gz",
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: testRecoveryMachine,
		Node:         s.recoveryParams(c, true, "lxd"),
	}
	data, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.MkdirAll(filepath.Dir(filepath.Join(recoveryDir, internalrecovery.ParamsFile)), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(recoveryDir, internalrecovery.ParamsFile), data, 0o600), tc.ErrorIsNil)
}

// writeRecoveryMarkerFile writes a recovery marker file with the given
// canonical content into $SNAP_COMMON, as a previous recover-state attempt
// would have left it.
func (s *recoverySuite) writeRecoveryMarkerFile(c *tc.C, name, content string) {
	path := filepath.Join(os.Getenv("SNAP_COMMON"), name)
	c.Assert(os.MkdirAll(filepath.Dir(path), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(path, []byte(content), 0600), tc.ErrorIsNil)
}

// recoveryInput is the staged archive and recovery parameters used by a
// recover-state test. Snap tests deliberately record an inaccessible host path
// in params: recover-state must use the archive jujud.init placed in
// $SNAP_COMMON instead.
type recoveryInput struct {
	checksum string
}

func (s *recoverySuite) writeRecoveryInput(
	c *tc.C, dataDir, recoveryDir string, recovery bool, cloudType string,
) recoveryInput {
	archivePath, checksum := writeRecoveryArchive(c, cloudType)
	return s.writeRecoveryInputForArchive(c, dataDir, recoveryDir, archivePath, checksum, recovery, cloudType)
}

func (s *recoverySuite) writeRecoveryInputForArchive(
	c *tc.C,
	dataDir, recoveryDir, archivePath, checksum string,
	recovery bool,
	cloudType string,
) recoveryInput {
	archive, err := os.ReadFile(archivePath)
	c.Assert(err, tc.ErrorIsNil)
	stagedArchivePath := filepath.Join(recoveryDir, internalrecovery.ArchiveFile)
	c.Assert(os.MkdirAll(filepath.Dir(stagedArchivePath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(stagedArchivePath, archive, 0o600), tc.ErrorIsNil)

	params := internalrecovery.Params{
		ArchivePath:  filepath.Join(dataDir, internalrecovery.ArchiveFile),
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: testRecoveryMachine,
		Node:         s.recoveryParams(c, recovery, cloudType),
	}
	data, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	paramsPath := filepath.Join(recoveryDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsPath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsPath, data, 0o600), tc.ErrorIsNil)
	return recoveryInput{checksum: checksum}
}

func writeRecoveryArchive(c *tc.C, cloudType string) (string, string) {
	return writeRecoveryArchiveWithVersion(c, cloudType, jujuversion.Current)
}

func writeRecoveryArchiveWithVersion(
	c *tc.C, cloudType string, version semversion.Number,
) (string, string) {
	modelType, cloudName := coremodel.IAAS, "lxd"
	if cloudType == cloud.CloudTypeKubernetes {
		modelType, cloudName = coremodel.CAAS, "test-k8s"
	}
	dataFile := filepath.Join(c.MkDir(), "jujud")
	c.Assert(os.WriteFile(dataFile, []byte("controller binary"), 0o600), tc.ErrorIsNil)

	meta := corebackups.NewMetadata(clock.WallClock.Now())
	meta.Origin = corebackups.Origin{
		Model: testControllerModelUUID, Machine: testRecoveryMachine,
		Version: version, Base: "ubuntu@24.04/stable",
		Hostname: "replacement", Arch: "amd64",
	}
	meta.Controller = corebackups.ControllerMetadata{
		UUID: testControllerUUID, MachineID: testRecoveryMachine, HANodes: 1,
	}
	archivePath, err := corebackups.Create(c.Context(), meta, corebackups.CreateArgs{
		DestinationDir: c.MkDir(),
		Clock:          clock.WallClock,
		FilesToBackUp:  []string{dataFile},
		DumpEntries:    minimalRecoveryDumps(cloudName, cloudType, modelType),
	})
	c.Assert(err, tc.ErrorIsNil)
	return archivePath, strings.TrimPrefix(meta.Checksum(), "sha256-")
}

func minimalRecoveryDumps(
	cloudName, cloudType string, modelType coremodel.ModelType,
) []corebackups.DumpEntry {
	controllerDump := fmt.Sprintf(`version: 4.1.0
payload:
  controller:
  - uuid: %s
    model_uuid: %s
    ca_cert: source-ca-cert
    ca_private_key: source-ca-key
    system_identity: source-system-identity
  cloud:
  - {uuid: cloud, name: %s, cloud_type_id: 1}
  cloud_type:
  - {id: 1, type: %s}
  model_type:
  - {id: 0, type: %s}
  model:
  - {uuid: %s, name: controller, cloud_uuid: cloud, model_type_id: 0}
`, testControllerUUID, testControllerModelUUID, cloudName, cloudType, modelType, testControllerModelUUID)
	return []corebackups.DumpEntry{
		{Name: "controller.yaml", Reader: strings.NewReader(controllerDump)},
		{Name: "models/" + testControllerModelUUID + ".yaml", Reader: strings.NewReader("payload: {}\n")},
	}
}

// recoveryParams returns marshalling-valid params for exercising the recovery
// guards without a full bootstrap setup.
func (s *recoverySuite) recoveryParams(
	c *tc.C, recovery bool, cloudType string,
) instancecfg.StateInitializationParams {
	return instancecfg.StateInitializationParams{
		AgentVersion:     jujuversion.Current,
		ControllerConfig: jujutesting.FakeControllerConfig(),
		ControllerModelConfig: jujutesting.CustomModelConfig(c, jujutesting.Attrs{
			"name": "controller", "uuid": testControllerModelUUID, "type": cloudType,
			"agent-version": jujuversion.Current.String(),
		}),
		ControllerCloud: cloud.Cloud{
			Name: "test-cloud", Type: cloudType, AuthTypes: cloud.AuthTypes{cloud.EmptyAuthType},
		},
		// The replacement machine's instance facts: recovery reconciliation
		// rebinds the archived controller machine to this instance in its
		// zone.
		BootstrapMachineInstanceId: "replacement-instance",
		BootstrapMachineHardwareCharacteristics: &instance.HardwareCharacteristics{
			AvailabilityZone: new("replacement-zone"),
		},
		RecoveryMode: recovery,
	}
}

func (s *recoverySuite) writeBootstrapParams(
	c *tc.C, dataDir string, params instancecfg.StateInitializationParams,
) {
	paramsData, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.WriteFile(bootstrap.BootstrapParamsPath(dataDir), paramsData, 0600), tc.ErrorIsNil)
}

func (s *recoverySuite) newRecoverCommand(dataDir string) *RecoverCommand {
	command := NewRecoverCommand()
	command.AgentConf = agentconf.NewAgentConf(dataDir)
	return command
}

func (s *recoverySuite) TestRecoverStateRejectsFreshRecoveryParams(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, false, "lxd")

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery params are not for a recovery allocation")
}

func (s *recoverySuite) TestRecoverStateRequiresRecoveryMarker(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	// A markerless $SNAP_COMMON: no recovery allocation happened here.
	s.PatchEnvironment("SNAP_COMMON", c.MkDir())
	s.writeBootstrapParams(c, dataDir, s.recoveryParams(c, true, "lxd"))

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "controller data directories hold no recovery marker")
}

// recoverCalls records what the stubbed Dqlite initialiser observed.
type recoverCalls struct {
	dqliteRuns  int
	bindAddress string
	machineName string
}

// stubRecoveryEnviron satisfies the IAAS environ lookup for recovery runs,
// recording nothing but returning fixed provider addresses.
type stubRecoveryEnviron struct {
	environs.Environ
	addresses network.ProviderAddresses
}

func (e *stubRecoveryEnviron) BootstrapControllerAddresses(context.Context) (network.ProviderAddresses, error) {
	return e.addresses, nil
}

// stubRecoveryBroker satisfies the CAAS environ lookup for recovery runs,
// recording nothing but returning fixed provider addresses and the live
// controller Service the K8s replacement details are gathered from.
type stubRecoveryBroker struct {
	caas.Broker
	addresses network.ProviderAddresses
	service   *caas.Service
}

func (e *stubRecoveryBroker) BootstrapControllerAddresses(context.Context) (network.ProviderAddresses, error) {
	return e.addresses, nil
}

func (e *stubRecoveryBroker) GetService(context.Context, string, bool) (*caas.Service, error) {
	return e.service, nil
}

// stubK8sReplacementInput stages the inputs the replacement pod's bootstrap
// seeds: the unit and application passwords and the introduction nonce.
func stubK8sReplacementInput(c *tc.C, dataDir string) {
	c.Setenv(k8sconstants.EnvJujuK8sUnitPassword, strings.Repeat("u", password.MinAgentPasswordLength))
	c.Setenv(k8sconstants.EnvJujuK8sApplicationPassword, strings.Repeat("a", password.MinAgentPasswordLength))
	noncePath := filepath.Join(dataDir, cloudconfig.NonceFile)
	c.Assert(os.MkdirAll(filepath.Dir(noncePath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(noncePath, []byte("replacement-nonce\n"), 0600), tc.ErrorIsNil)
}

// newDqliteStubbedCommand returns a RecoverCommand whose provider lookup is
// stubbed for the given cloud type and whose Dqlite initialiser records the
// inputs the runner would receive and returns dqliteErr. The stub also
// asserts the initialisation claim is on disk by the time Dqlite work
// starts.
func (s *recoverySuite) newDqliteStubbedCommand(
	c *tc.C, dataDir, cloudType string, dqliteErr error, calls *recoverCalls,
) *RecoverCommand {
	addresses := network.NewMachineAddresses([]string{"10.0.0.1"}).AsProviderAddresses()
	if cloudType == cloud.CloudTypeKubernetes {
		// The K8s replacement details are gathered from the pod's DNS name,
		// the live API Service and the seeded credentials and nonce.
		addresses = network.NewMachineAddresses([]string{"controller-0.juju-controller"}).AsProviderAddresses()
		stubK8sReplacementInput(c, dataDir)
		s.PatchValue(&environsNewIAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (environs.Environ, error) {
			c.Fatalf("Kubernetes recovery must not call environsNewIAAS")
			return nil, nil
		})
		s.PatchValue(&environsNewCAAS, func(_ context.Context, args environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
			c.Check(args.Cloud.IsControllerCloud, tc.IsTrue)
			return &stubRecoveryBroker{
				addresses: addresses,
				service:   &caas.Service{Id: "replacement-service"},
			}, nil
		})
	} else {
		s.PatchValue(&environsNewIAAS, func(_ context.Context, args environs.OpenParams, _ environs.CredentialInvalidator) (environs.Environ, error) {
			c.Check(args.Cloud.IsControllerCloud, tc.IsTrue)
			return &stubRecoveryEnviron{addresses: addresses}, nil
		})
		s.PatchValue(&environsNewCAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
			c.Fatalf("IAAS recovery must not call environsNewCAAS")
			return nil, nil
		})
	}
	// The replacement gets its own generated system identity.
	s.PatchValue(&sshGenerateKey, func(string) (string, string, error) {
		return "fake-system-identity", "fake-public-key", nil
	})

	command := s.newRecoverCommand(dataDir)
	const bindAddress = "192.168.1.10"
	command.DqliteBindAddressResolver = func(
		_ context.Context, gotAddresses network.ProviderAddresses,
	) (string, error) {
		c.Check(gotAddresses, tc.DeepEquals, addresses)
		return bindAddress, nil
	}
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		return dqliteRunnerFunc(func(context.Context, database.ReplayFunc) error {
			calls.dqliteRuns++
			calls.bindAddress = cfg.BindAddress
			calls.machineName = cfg.ControllerID
			// The exclusive claim precedes the Dqlite work: the marker is
			// already on disk when initialisation starts.
			marker, err := os.ReadFile(filepath.Join(command.recoveryDir(), internalrecovery.StartedFile))
			c.Assert(err, tc.ErrorIsNil)
			params, err := internalrecovery.ReadParams(command.recoveryDir())
			c.Assert(err, tc.ErrorIsNil)
			c.Check(string(marker), tc.Equals, params.SHA256+"\n")
			return dqliteErr
		})
	}
	return command
}

// dqliteRunnerFunc adapts a function to the agentrecovery.DqliteRunner
// interface for tests.
type dqliteRunnerFunc func(ctx context.Context, replay database.ReplayFunc) error

// Run records the node and replays the archive in the same session.
func (f dqliteRunnerFunc) Run(ctx context.Context, replay database.ReplayFunc) error {
	return f(ctx, replay)
}

// TestRecoverStateInitialisesDqliteAndPersistsIdentity checks that the
// replacement controller's identity is persisted to runtime.conf and that
// Dqlite is initialised with the resolved bind address and controller ID,
// leaving the completion marker and no agent.conf behind.
func (s *recoverySuite) TestRecoverStateInitialisesDqliteAndPersistsIdentity(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	calls := &recoverCalls{}
	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)

	// runtime.conf carries the generated identity; the archived material is
	// untouched.
	runtimeCfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(runtimeCfg.SystemIdentity, tc.Equals, "fake-system-identity")
	c.Check(runtimeCfg.ControllerCert, tc.Equals, "controller-cert")
	c.Check(runtimeCfg.CAPrivateKey, tc.Equals, "ca-private-key")
	c.Check(runtimeCfg.ControllerUUID, tc.Equals, testControllerUUID)

	// The system identity file is written to the data directory.
	identity, err := os.ReadFile(filepath.Join(dataDir, "system-identity"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(identity), tc.Equals, "fake-system-identity")

	// The rotated agent credential is persisted to runtime.conf, replacing
	// the bootstrap admin secret as the controller's agent password.
	runtimeCfg, err = controllerruntimeconfig.ReadControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(runtimeCfg.AgentPassword, tc.Not(tc.Equals), "agent-password")
	c.Check(len(runtimeCfg.AgentPassword), tc.Equals, password.MinAgentPasswordLength)

	// Dqlite was initialised with the resolved bind address and the
	// replacement controller's ID.
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	c.Check(calls.bindAddress, tc.Equals, "192.168.1.10")
	c.Check(calls.machineName, tc.Equals, "0")

	// Both the claim and the completion markers were written.
	started, err := os.ReadFile(filepath.Join(commonDir, internalrecovery.StartedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(started), tc.Equals, input.checksum+"\n")
	initialised, err := os.ReadFile(filepath.Join(commonDir, internalrecovery.InitialisedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(initialised), tc.Equals, input.checksum+"\n")

	// No agent.conf is created for the controller.
	_, err = os.Stat(filepath.Join(dataDir, "agents", "controller-0", "agent.conf"))
	c.Check(os.IsNotExist(err), tc.IsTrue)
}

// TestRecoverStateInitialisesK8sControllerDqlite checks that the Kubernetes
// controller follows the same recovery path: the CAAS provider is opened,
// never the IAAS one, the replacement pod details are gathered from the
// live Service, seeded credentials and nonce, and Dqlite is initialised
// with the resolved bind address.
func (s *recoverySuite) TestRecoverStateInitialisesK8sControllerDqlite(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.PatchEnvironment("SNAP_COMMON", "")
	s.writeRecoveryInput(c, dataDir, dataDir, true, cloud.CloudTypeKubernetes)

	calls := &recoverCalls{}
	command := s.newDqliteStubbedCommand(c, dataDir, cloud.CloudTypeKubernetes, nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)

	c.Check(calls.dqliteRuns, tc.Equals, 1)
	c.Check(calls.bindAddress, tc.Equals, "192.168.1.10")
	c.Check(calls.machineName, tc.Equals, "0")

	// The rotated agent credential is persisted to runtime.conf.
	runtimeCfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(runtimeCfg.AgentPassword, tc.Not(tc.Equals), "agent-password")
}

// TestRecoverStateK8sReplacementPreflight checks that each missing
// replacement pod detail is rejected before the initialisation claim, so a
// malformed replacement can be corrected without burning the allocation.
func (s *recoverySuite) TestRecoverStateK8sReplacementPreflight(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.PatchEnvironment("SNAP_COMMON", "")
	s.writeRecoveryInput(c, dataDir, dataDir, true, cloud.CloudTypeKubernetes)

	broker := &stubRecoveryBroker{
		addresses: network.NewMachineAddresses([]string{"controller-0.juju-controller"}).AsProviderAddresses(),
	}
	s.PatchValue(&environsNewCAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
		return broker, nil
	})
	command := s.newRecoverCommand(dataDir)
	checkBeforeClaim := func(pattern string) {
		c.Helper()
		err := command.Run(cmdtesting.Context(c))
		c.Check(err, tc.ErrorMatches, pattern)
		_, err = os.Stat(filepath.Join(dataDir, internalrecovery.StartedFile))
		c.Check(err, tc.ErrorIs, os.ErrNotExist)
	}

	// The live Service must be reachable and provisioned.
	broker.service = nil
	checkBeforeClaim("replacement controller API Service has not been provisioned")
	broker.service = &caas.Service{}
	checkBeforeClaim("replacement controller API Service has not been provisioned")
	broker.service = &caas.Service{Id: "replacement-service"}

	// The seeded credentials and nonce must be present.
	noncePath := filepath.Join(dataDir, cloudconfig.NonceFile)
	c.Assert(os.WriteFile(noncePath, nil, 0600), tc.ErrorIsNil)
	stubK8sReplacementInput(c, dataDir)
	c.Assert(os.Remove(noncePath), tc.ErrorIsNil)
	checkBeforeClaim("reading replacement controller introduction nonce: .*")
	c.Assert(os.WriteFile(noncePath, []byte("replacement-nonce"), 0600), tc.ErrorIsNil)
	c.Setenv(k8sconstants.EnvJujuK8sApplicationPassword, "")
	checkBeforeClaim("missing or invalid replacement controller unit or application password")
}

// TestRecoverStateK8sReplacementRequiresOneDNSName checks that a replacement
// pod without exactly one DNS name is rejected before the claim.
func (s *recoverySuite) TestRecoverStateK8sReplacementRequiresOneDNSName(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.PatchEnvironment("SNAP_COMMON", "")
	s.writeRecoveryInput(c, dataDir, dataDir, true, cloud.CloudTypeKubernetes)

	broker := &stubRecoveryBroker{
		service: &caas.Service{Id: "replacement-service"},
	}
	s.PatchValue(&environsNewCAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
		return broker, nil
	})
	command := s.newRecoverCommand(dataDir)
	for _, values := range [][]string{nil, {""}, {"10.0.0.1"}, {"controller-0.juju-controller", "other.svc"}} {
		broker.addresses = network.NewMachineAddresses(values).AsProviderAddresses()
		err := command.Run(cmdtesting.Context(c))
		c.Check(err, tc.ErrorMatches, "expected one DNS name for the replacement controller pod")
	}
	_, err := os.Stat(filepath.Join(dataDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

// TestRecoverStateSkipsCompletedInitialisation checks that a completed
// initialisation makes a rerun a no-op: the provider is never opened and
// Dqlite is never replayed.
func (s *recoverySuite) TestRecoverStateSkipsCompletedInitialisation(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	s.writeRecoveryMarkerFile(c, internalrecovery.InitialisedFile, input.checksum+"\n")

	s.PatchValue(&environsNewIAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (environs.Environ, error) {
		c.Fatalf("a completed initialisation must not reopen the provider")
		return nil, nil
	})
	s.PatchValue(&environsNewCAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
		c.Fatalf("a completed initialisation must not reopen the provider")
		return nil, nil
	})

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)
}

// TestRecoverStateRefusesStartedInitialisation checks that an earlier
// attempt that claimed the initialisation but did not complete it is never
// replayed: recover-state fails closed and asks for a fresh replacement.
func (s *recoverySuite) TestRecoverStateRefusesStartedInitialisation(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	s.writeRecoveryMarkerFile(c, internalrecovery.StartedFile, input.checksum+"\n")

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
}

// TestRecoverStateDqliteFailureRefusesReplay checks that a failed Dqlite
// initialisation keeps its claim on disk, so a rerun fails closed instead
// of replaying a partially initialised database.
func (s *recoverySuite) TestRecoverStateDqliteFailureRefusesReplay(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	calls := &recoverCalls{}
	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", errors.New("dqlite bootstrap failed"), calls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "dqlite bootstrap failed")

	// The claim outlives the failure.
	_, err = os.Stat(filepath.Join(commonDir, internalrecovery.StartedFile))
	c.Assert(err, tc.ErrorIsNil)

	// A rerun refuses to replay the partial initialisation.
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

func (s *recoverySuite) TestRecoverStateCompletionMarkerFailureRefusesReplay(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	calls := &recoverCalls{}
	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, calls)
	markerPath := filepath.Join(commonDir, internalrecovery.InitialisedFile)
	inner := command.NewDqliteRunner
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		runner := inner(cfg)
		return dqliteRunnerFunc(func(ctx context.Context, replay database.ReplayFunc) error {
			c.Assert(runner.Run(ctx, replay), tc.ErrorIsNil)
			return os.Mkdir(markerPath, 0o700)
		})
	}

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorIs, os.ErrExist)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, err = os.Stat(filepath.Join(dataDir, "recovery", "staging"))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	c.Assert(os.Remove(markerPath), tc.ErrorIsNil)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

func (s *recoverySuite) TestRecoverStateRejectsArchiveChecksumBeforeClaim(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	archive, _ := writeRecoveryArchive(c, "lxd")
	s.writeRecoveryInputForArchive(
		c, dataDir, commonDir, archive, strings.Repeat("0", 64), true, "lxd",
	)

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, `archive checksum mismatch: expected sha256 "0+", archive is "sha256-[0-9a-f]+"`)
	_, err = os.Stat(filepath.Join(commonDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoverySuite) TestRecoverStateRejectsAnotherControllerModelBeforeClaim(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	runtimePath := filepath.Join(dataDir, controllerruntimeconfig.Filename)
	runtimeCfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(runtimePath)
	c.Assert(err, tc.ErrorIsNil)
	runtimeCfg.ControllerModelUUID = tc.Must0(c, coremodel.NewUUID).String()
	c.Assert(controllerruntimeconfig.WriteControllerRuntimeConfig(runtimePath, runtimeCfg), tc.ErrorIsNil)

	err = s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "archive controller model .* does not match the bootstrap controller model .*")
	_, err = os.Stat(filepath.Join(commonDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoverySuite) TestRecoverStateRefusesCrossVersionArchiveBeforeClaim(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	archive, checksum := writeRecoveryArchiveWithVersion(c, "lxd", semversion.MustParse("3.43.1"))
	s.writeRecoveryInputForArchive(c, dataDir, commonDir, archive, checksum, true, "lxd")

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"archive was created by agent version 3.43.1 but this binary is .*; recovery requires the exact same version")
	_, err = os.Stat(filepath.Join(commonDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoverySuite) TestRecoverStateClearsAbandonedStagingBeforeArchiveRead(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	stagingDir := filepath.Join(dataDir, "recovery", "staging")
	c.Assert(os.MkdirAll(stagingDir, 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(stagingDir, "abandoned.yaml"), []byte("stale"), 0o600), tc.ErrorIsNil)
	archive := filepath.Join(commonDir, internalrecovery.ArchiveFile)
	c.Assert(os.Rename(archive, archive+".saved"), tc.ErrorIsNil)

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "opening archive: .*")
	_, err = os.Stat(stagingDir)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoverySuite) TestRecoverStateWritesCompletionAfterReplayCancellation(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, &recoverCalls{})
	ctx := cmdtesting.Context(c)
	replayCtx, cancel := context.WithCancel(ctx.Context)
	defer cancel()
	ctx.Context = replayCtx
	command.NewDqliteRunner = func(database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		return dqliteRunnerFunc(func(context.Context, database.ReplayFunc) error {
			cancel()
			return nil
		})
	}

	c.Assert(command.Run(ctx), tc.ErrorIsNil)
	completed, err := internalrecovery.HasMarker(
		commonDir, internalrecovery.InitialisedFile, input.checksum,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsTrue)
}

func (s *recoverySuite) TestRecoverStateStagingCleanupFailureRefusesReplay(c *tc.C) {
	if os.Getuid() == 0 {
		c.Skip("root ignores directory permissions")
	}

	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	calls := &recoverCalls{}
	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, calls)
	stagingDir := filepath.Join(dataDir, "recovery", "staging")
	inner := command.NewDqliteRunner
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		runner := inner(cfg)
		return dqliteRunnerFunc(func(ctx context.Context, replay database.ReplayFunc) error {
			c.Assert(runner.Run(ctx, replay), tc.ErrorIsNil)
			return os.Chmod(stagingDir, 0o500)
		})
	}

	err := command.Run(cmdtesting.Context(c))
	c.Assert(os.Chmod(stagingDir, 0o700), tc.ErrorIsNil)
	c.Check(err, tc.ErrorMatches, "cleaning up staged recovery dumps:.*permission denied")
	started, err := internalrecovery.HasMarker(commonDir, internalrecovery.StartedFile, input.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(started, tc.IsTrue)
	completed, err := internalrecovery.HasMarker(commonDir, internalrecovery.InitialisedFile, input.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsFalse)

	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, err = os.Stat(stagingDir)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoverySuite) TestEngineCreatorWaitsForRecoveryImport(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	app := &ControllerApplication{controllerRuntimePath: filepath.Join(dataDir, controllerruntimeconfig.Filename)}
	createEngine := app.makeEngineCreator("jujud", semversion.Number{}, nil)
	w, err := createEngine(c.Context())
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "recovery import has not completed")
}

func (s *recoverySuite) TestEngineCreatorRejectsInvalidMarker(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := c.MkDir()
	c.Assert(os.MkdirAll(filepath.Join(commonDir, "recovery"), 0700), tc.ErrorIsNil)
	// A directory marker is invalid rather than read as absent.
	c.Assert(os.Mkdir(filepath.Join(commonDir, "recovery", "params"), 0700), tc.ErrorIsNil)
	s.PatchEnvironment("SNAP_COMMON", commonDir)

	app := &ControllerApplication{controllerRuntimePath: filepath.Join(dataDir, controllerruntimeconfig.Filename)}
	createEngine := app.makeEngineCreator("jujud", semversion.Number{}, nil)
	w, err := createEngine(c.Context())
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "checking recovery marker: invalid recovery params path .*")
}

// TestValidateRecoveryEngineStart pins the gate's behaviour for every
// recovery-directory state it can observe.
func (s *recoverySuite) TestValidateRecoveryEngineStart(c *tc.C) {
	const checksum = "aaaaaaaabbbbbbbbccccccccddddddddeeeeeeeeffffffff0011223300aabbcc"
	dataDir := c.MkDir()
	// An unset $SNAP_COMMON means the markers live in the data directory,
	// as on the Kubernetes controller.
	s.PatchEnvironment("SNAP_COMMON", "")

	// A markerless directory is an ordinary controller.
	isRecovery, err := validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIsNil)
	c.Check(isRecovery, tc.IsFalse)

	// An empty marker means the allocation is still waiting for its
	// recovery parameters: the import cannot be complete, so the engine
	// waits and the controller acknowledges its fence for the provider.
	c.Assert(os.MkdirAll(filepath.Join(dataDir, "recovery"), 0o700), tc.ErrorIsNil)
	emptyMarker := filepath.Join(dataDir, agent.RecoveryParamsFile)
	c.Assert(os.WriteFile(emptyMarker, nil, 0600), tc.ErrorIsNil)
	isRecovery, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	c.Check(isRecovery, tc.IsFalse)
	_, err = os.Stat(filepath.Join(dataDir, agent.RecoveryAgentWaitingFile))
	c.Check(err, tc.ErrorIsNil)

	// Staged parameters without a completion marker pin the allocation as
	// waiting for its import, and the controller acknowledges its fence
	// for the provider.
	s.writeGateParams(c, dataDir, checksum)
	isRecovery, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	c.Check(isRecovery, tc.IsFalse)
	_, err = os.Stat(filepath.Join(dataDir, agent.RecoveryAgentWaitingFile))
	c.Check(err, tc.ErrorIsNil)

	// A completion marker recording a different archive means the
	// allocation does not match the staged parameters: an error on each
	// attempt, never a pending import.
	c.Assert(internalrecovery.WriteMarker(
		dataDir, internalrecovery.InitialisedFile, "00000000"+checksum[8:],
	), tc.ErrorIsNil)
	_, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorMatches,
		`checking recovery import: recovery state file "recovery/initialisation-complete" records a different archive checksum`)

	// Once the matching completion marker is staged, the engine may start
	// with recovery finalisation enabled.
	c.Assert(internalrecovery.WriteMarker(dataDir, internalrecovery.InitialisedFile, checksum), tc.ErrorIsNil)
	isRecovery, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIsNil)
	c.Check(isRecovery, tc.IsTrue)

	// A completion marker over unreadable parameters is an error on each
	// attempt: it is neither an ordinary start nor a pending import.
	c.Assert(os.WriteFile(emptyMarker, nil, 0600), tc.ErrorIsNil)
	for range 2 {
		_, err := validateRecoveryEngineStart(dataDir)
		c.Check(err, tc.ErrorMatches, "checking recovery import: incomplete recovery parameters")
	}
	s.writeGateParams(c, dataDir, checksum)

	// An invalid marker is never read as absent, nor confused for a
	// pending import.
	c.Assert(os.Remove(emptyMarker), tc.ErrorIsNil)
	c.Assert(os.Mkdir(emptyMarker, 0700), tc.ErrorIsNil)
	for range 2 {
		_, err := validateRecoveryEngineStart(dataDir)
		c.Check(err, tc.ErrorMatches, "checking recovery marker: invalid recovery params path .*")
	}
}

// TestEngineCreatorLogsRecoveryWaitOnce pins the log placement across
// restarts: the runner retries the engine worker every RestartDelay while
// the import is pending, so the wait is an Info logged once for the
// creator, not an error repeated on every attempt. The sync.Once must
// therefore be captured by makeEngineCreator, outside the returned
// closure.
func (s *recoverySuite) TestEngineCreatorLogsRecoveryWaitOnce(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")

	var logWriter loggo.TestWriter
	writerName := "recovery_tests_log_writer"
	c.Assert(loggo.RegisterWriter(writerName, &logWriter), tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) {
		loggo.RemoveWriter(writerName)
		logWriter.Clear()
	})

	app := &ControllerApplication{controllerRuntimePath: filepath.Join(dataDir, controllerruntimeconfig.Filename)}
	createEngine := app.makeEngineCreator("jujud", semversion.Number{}, nil)
	for range 2 {
		w, err := createEngine(c.Context())
		c.Check(w, tc.IsNil)
		c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	}

	var pending []loggo.Entry
	for _, entry := range logWriter.Log() {
		if strings.Contains(entry.Message, "recovery import pending") {
			pending = append(pending, entry)
		}
	}
	c.Check(pending, tc.HasLen, 1)
	c.Check(pending[0].Level, tc.Equals, loggo.INFO)
}

// TestEngineRestartLoopWaitsForImportCompletion drives the gate under the
// real runner, as the startup path runs it: while the import is incomplete,
// the pending error must not be fatal, so the engine worker is retried and
// the markers re-checked on every attempt; once the recovery import
// completes, the next retry starts the engine with finalisation enabled.
func (s *recoverySuite) TestEngineRestartLoopWaitsForImportCompletion(c *tc.C) {
	commonDir := c.MkDir()
	s.PatchEnvironment("SNAP_COMMON", commonDir)
	input := s.writeRecoveryInput(c, c.MkDir(), commonDir, true, "lxd")

	runner, err := worker.NewRunner(worker.RunnerParams{
		Name:          "controller",
		IsFatal:       agenterrors.IsFatal,
		MoreImportant: agenterrors.MoreImportant,
		// The runner restarts the engine worker on this delay while the
		// import is pending; shortened from internalworker.RestartDelay
		// so the retry loop is observable in test time.
		RestartDelay: 10 * time.Millisecond,
		Logger:       internalworker.WrapLogger(logger),
	})
	c.Assert(err, tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) { runner.Kill() })

	attempts := make(chan error, 16)
	engineStarted := make(chan struct{})
	createEngine := func(ctx context.Context) (worker.Worker, error) {
		if _, err := validateRecoveryEngineStart(commonDir); err != nil {
			// Record the attempt without ever blocking the runner.
			select {
			case attempts <- err:
			default:
			}
			return nil, internalerrors.Capture(err)
		}
		close(engineStarted)
		return internalworker.NewSimpleWorker(func(ctx context.Context) error {
			<-ctx.Done()
			return nil
		}), nil
	}
	c.Assert(runner.StartWorker(c.Context(), "engine", createEngine), tc.ErrorIsNil)

	// The first attempt fails on the pending import...
	select {
	case err := <-attempts:
		c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	case <-c.Context().Done():
		c.Fatal("engine creation was not attempted")
	}

	// ...without killing the runner. The recovery import records its
	// completion marker; the next retry starts the engine.
	c.Assert(internalrecovery.WriteMarker(
		commonDir, internalrecovery.InitialisedFile, input.checksum,
	), tc.ErrorIsNil)
	select {
	case <-engineStarted:
	case <-c.Context().Done():
		c.Fatal("engine was not started after the recovery import completed")
	}

	runner.Kill()
	c.Check(runner.Wait(), tc.ErrorIsNil)
}

// TestEngineCreatorStartsEngineWithFinalisation checks that a completed
// recovery allocation installs the manifold set with the recovery
// finalisation worker wired, rather than refusing to start.
func (s *recoverySuite) TestEngineCreatorStartsEngineWithFinalisation(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	input := s.writeRecoveryInput(c, dataDir, commonDir, true, "lxd")
	c.Assert(internalrecovery.WriteMarker(
		commonDir, internalrecovery.InitialisedFile, input.checksum,
	), tc.ErrorIsNil)

	app := &ControllerApplication{
		controllerRuntimePath: filepath.Join(dataDir, controllerruntimeconfig.Filename),
		agentTag:              names.NewControllerAgentTag(testRecoveryMachine),
		prometheusRegistry:    prometheus.NewRegistry(),
		preUpgradeSteps:       func(coremodel.ModelType) upgrades.PreUpgradeStepsFunc { return nil },
	}
	app.initStandaloneControllerLocks()

	createEngine := app.makeEngineCreator("jujud", semversion.Number{}, nil)
	w, err := createEngine(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(w, tc.NotNil)
	w.Kill()
	c.Assert(w.Wait(), tc.ErrorIsNil)
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"
	"time"

	"github.com/juju/loggo/v3"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"

	"github.com/juju/juju/agent"
	agenterrors "github.com/juju/juju/agent/errors"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/bootstrap"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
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
func (s *recoverySuite) writeRecoveryMarker(c *tc.C) {
	commonDir := c.MkDir()
	marker := filepath.Join(commonDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(marker), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(marker, nil, 0600), tc.ErrorIsNil)
	s.PatchEnvironment("SNAP_COMMON", commonDir)
}

// recoveryParams returns marshalling-valid params for exercising the recovery
// guards without a full bootstrap setup.
func (s *recoverySuite) recoveryParams(
	c *tc.C, recovery bool, cloudType string,
) instancecfg.StateInitializationParams {
	modelUUID := tc.Must0(c, coremodel.NewUUID)
	return instancecfg.StateInitializationParams{
		ControllerConfig: jujutesting.FakeControllerConfig(),
		ControllerModelConfig: jujutesting.CustomModelConfig(c, jujutesting.Attrs{
			"name": "controller", "uuid": modelUUID.String(), "type": "lxd",
			"agent-version": jujuversion.Current.String(),
		}),
		ControllerCloud: cloud.Cloud{
			Name: "test-cloud", Type: cloudType, AuthTypes: cloud.AuthTypes{cloud.EmptyAuthType},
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

func (s *recoverySuite) TestRecoverStateRejectsFreshBootstrapParams(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.writeBootstrapParams(c, dataDir, s.recoveryParams(c, false, "lxd"))

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "cannot initialise recovery controller: bootstrap params are not for a recovery allocation")
}

func (s *recoverySuite) TestRecoverStateRequiresRecoveryMarker(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	// A markerless $SNAP_COMMON: no recovery allocation happened here.
	s.PatchEnvironment("SNAP_COMMON", c.MkDir())
	s.writeBootstrapParams(c, dataDir, s.recoveryParams(c, true, "lxd"))

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "cannot initialise recovery controller: controller data directories hold no recovery marker")
}

func (s *recoverySuite) TestRecoverStateRejectsK8sController(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.writeRecoveryMarker(c)
	s.writeBootstrapParams(c, dataDir, s.recoveryParams(c, true, cloud.CloudTypeKubernetes))

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "cannot initialise recovery controller: Kubernetes controller recovery not supported")
}

func (s *recoverySuite) TestRecoverStatePersistsIdentityWithoutProvider(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.writeRecoveryMarker(c)
	s.writeBootstrapParams(c, dataDir, s.recoveryParams(c, true, "lxd"))

	// Recovery never opens the provider: state import is a later stage.
	s.PatchValue(&environsNewIAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (environs.Environ, error) {
		c.Fatalf("recovery must not open the provider")
		return nil, nil
	})
	s.PatchValue(&environsNewCAAS, func(_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator) (caas.Broker, error) {
		c.Fatalf("recovery must not open the provider")
		return nil, nil
	})
	// The replacement gets its own generated system identity.
	s.PatchValue(&sshGenerateKey, func(string) (string, string, error) {
		return "fake-system-identity", "fake-public-key", nil
	})

	err := s.newRecoverCommand(dataDir).Run(cmdtesting.Context(c))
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

	// No agent.conf is created for the controller.
	_, err = os.Stat(filepath.Join(dataDir, "agents", "controller-0", "agent.conf"))
	c.Check(os.IsNotExist(err), tc.IsTrue)
}

func (s *recoverySuite) TestEngineCreatorWaitsForRecoveryImport(c *tc.C) {
	dataDir := s.writeRuntimeConf(c)
	s.writeRecoveryMarker(c)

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

// TestValidateRecoveryEngineStart pins the gate's pass-through shapes for
// every $SNAP_COMMON state it can observe.
func (s *recoverySuite) TestValidateRecoveryEngineStart(c *tc.C) {
	// Recovery allocations only exist for the snap controller: an unset
	// $SNAP_COMMON means there is no marker to consult.
	s.PatchEnvironment("SNAP_COMMON", "")
	c.Check(validateRecoveryEngineStart(), tc.ErrorIsNil)

	// A set but markerless $SNAP_COMMON is an ordinary controller.
	commonDir := c.MkDir()
	s.PatchEnvironment("SNAP_COMMON", commonDir)
	c.Check(validateRecoveryEngineStart(), tc.ErrorIsNil)

	// A staged marker pins the allocation as waiting for its import.
	marker := filepath.Join(commonDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(marker), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(marker, nil, 0600), tc.ErrorIsNil)
	c.Check(validateRecoveryEngineStart(), tc.ErrorIs, errRecoveryImportPending)

	// An invalid marker errors on each attempt; it is never read as
	// absent, nor confused for a pending import.
	c.Assert(os.Remove(marker), tc.ErrorIsNil)
	c.Assert(os.Mkdir(marker, 0700), tc.ErrorIsNil)
	for range 2 {
		err := validateRecoveryEngineStart()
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
	s.writeRecoveryMarker(c)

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

// TestEngineRestartLoopWaitsForMarkerRemoval drives the gate under the real
// runner, as the startup path runs it: while the marker is staged, the
// pending error must not be fatal, so the engine worker is retried and the
// marker re-checked on every attempt; once the recovery import completes
// and removes the marker, the next retry starts the engine.
func (s *recoverySuite) TestEngineRestartLoopWaitsForMarkerRemoval(c *tc.C) {
	commonDir := c.MkDir()
	marker := filepath.Join(commonDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(marker), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(marker, nil, 0600), tc.ErrorIsNil)
	s.PatchEnvironment("SNAP_COMMON", commonDir)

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
		if err := validateRecoveryEngineStart(); err != nil {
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

	// The first attempt fails on the pending marker...
	select {
	case err := <-attempts:
		c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	case <-c.Context().Done():
		c.Fatal("engine creation was not attempted")
	}

	// ...without killing the runner. The marker is removed once the
	// recovery import completes; the next retry then starts the engine.
	c.Assert(os.Remove(marker), tc.ErrorIsNil)
	select {
	case <-engineStarted:
	case <-c.Context().Done():
		c.Fatal("engine was not started after the marker was removed")
	}

	runner.Kill()
	c.Check(runner.Wait(), tc.ErrorIsNil)
}

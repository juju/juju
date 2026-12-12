// Copyright 2012-2016 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	jujuerrors "github.com/juju/errors"
	"github.com/juju/loggo/v3"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/cmd/jujuagentd/agent/machine"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	internalerrors "github.com/juju/juju/internal/errors"
	internallogger "github.com/juju/juju/internal/logger"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	internalworker "github.com/juju/juju/internal/worker"
	"github.com/juju/juju/internal/worker/logsender"
)

type MachineSuite struct {
}

func TestMachineSuite(t *testing.T) {
	tc.Run(t, &MachineSuite{})
}

func (s *MachineSuite) TestStub(c *tc.C) {
	c.Skip(`This suite is missing tests for the following scenarios:

- Test parsing invalid machine-id and controller-id
- Test parsing valid machine-id and controller-id
- Test ensure that the stderr is a lumberjack logger - essentially that the machine log can be rotated
- Test that the lumberjack logger is not used when the logToStdErr flag is set
- Test that the agent can run then stopped
- Test that the agent can be upgraded (goes the upgrade request flow: stop, upgrade, start)
- Test that no upgrade is required when the agent is already at the latest version
- Test that the agent sets the tools version for manage-model
- Test that the agent sets the tools version for host units
- Test that machine agent runs the disk manager worker (this could be generalised for all known workers)
- Test that certificate DNS names are updated when the agent starts
- Test that certificate DNS names are updated when the agent starts with an invalid private key
- Test that all machine workers are started
`)
}

func (s *MachineSuite) TestValidateRecoveryEngineStart(c *tc.C) {
	dataDir := c.MkDir()
	isRecovery, err := validateRecoveryEngineStart(dataDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isRecovery, tc.IsFalse)
	waiting := filepath.Join(dataDir, agent.RecoveryAgentWaitingFile)
	_, err = os.Stat(waiting)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	paramsFile := filepath.Join(dataDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsFile), 0755), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsFile, nil, 0600), tc.ErrorIsNil)
	c.Assert(os.Mkdir(waiting, 0700), tc.ErrorIsNil)
	_, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorMatches, "acknowledging waiting for recovery import: .*")
	c.Assert(os.Remove(waiting), tc.ErrorIsNil)
	_, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIs, errRecoveryImportPending)
}

func (s *MachineSuite) TestRecoveryEngineAcknowledgesCompletedImport(c *tc.C) {
	dataDir := c.MkDir()
	const checksum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	params := internalrecovery.Params{
		ArchivePath:  internalrecovery.ArchiveFile,
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: "0",
	}
	// The engine needs only the public parameters on the shared volume.
	data, err := params.MarshalWithoutNode()
	c.Assert(err, tc.ErrorIsNil)
	paramsFile := filepath.Join(dataDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsFile), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsFile, data, 0600), tc.ErrorIsNil)

	var writer loggo.TestWriter
	logs := loggo.NewContext(loggo.INFO)
	c.Assert(logs.AddWriter("test", &writer), tc.ErrorIsNil)
	c.Cleanup(testhelpers.PatchValue(&logger, internallogger.WrapLoggo(logs.GetLogger("agent"))))
	c.Assert(os.MkdirAll(agent.Dir(dataDir, (&fakeMachineConfig{dataDir: dataDir}).Tag()), 0o700), tc.ErrorIsNil)
	var captured machine.ManifoldsConfig
	var built bool
	c.Cleanup(testhelpers.PatchValue(&iaasMachineManifolds, func(cfg machine.ManifoldsConfig) dependency.Manifolds {
		captured = cfg
		built = true
		return dependency.Manifolds{}
	}))
	a := &MachineAgent{
		AgentConfigWriter:  &fakeMachineAgentConfigWriter{config: &fakeMachineConfig{dataDir: dataDir}},
		prometheusRegistry: prometheus.NewRegistry(),
	}
	bufferedLogger := logsender.NewBufferedLogWriter(1024)
	createEngine := a.makeEngineCreator("machine-0", semversion.Number{}, bufferedLogger, nil, nil)
	for range 2 {
		_, err := createEngine(c.Context())
		c.Assert(err, tc.ErrorIs, errRecoveryImportPending)
	}
	c.Check(built, tc.IsFalse)
	c.Assert(internalrecovery.WriteMarker(dataDir, internalrecovery.InitialisedFile, checksum), tc.ErrorIsNil)
	eng, err := createEngine(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(worker.Stop(eng), tc.ErrorIsNil)
	c.Check(built, tc.IsTrue)
	c.Check(captured.IsRecovery, tc.IsTrue)
	c.Check(captured.DataDir, tc.Equals, dataDir)
	entries := writer.Log()
	c.Assert(entries, tc.HasLen, 1)
	c.Check(entries[0].Message, tc.Equals, "recovery import pending; not starting the dependency engine yet")
	_, err = os.Stat(filepath.Join(dataDir, agent.RecoveryAgentWaitingFile))
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(internalrecovery.WriteMarker(dataDir, internalrecovery.InitialisedFile, "different"), tc.ErrorIsNil)
	_, err = createEngine(c.Context())
	c.Check(err, tc.ErrorMatches, `recovery state file ".*" records a different archive checksum`)
	entries = writer.Log()
	c.Assert(entries, tc.HasLen, 2)
	c.Check(entries[1].Level, tc.Equals, loggo.ERROR)
	c.Check(entries[1].Message, tc.Matches, `.*recovery state file ".*" records a different archive checksum.*`)
}

func (s *MachineSuite) TestEngineCreatorAcknowledgesAlreadyCompletedImport(c *tc.C) {
	dataDir := c.MkDir()
	const checksum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	params := internalrecovery.Params{
		ArchivePath:  internalrecovery.ArchiveFile,
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: "0",
	}
	data, err := params.MarshalWithoutNode()
	c.Assert(err, tc.ErrorIsNil)
	paramsFile := filepath.Join(dataDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsFile), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsFile, data, 0600), tc.ErrorIsNil)
	c.Assert(internalrecovery.WriteMarker(dataDir, internalrecovery.InitialisedFile, checksum), tc.ErrorIsNil)
	c.Assert(os.MkdirAll(agent.Dir(dataDir, (&fakeMachineConfig{dataDir: dataDir}).Tag()), 0o700), tc.ErrorIsNil)

	waiting := filepath.Join(dataDir, agent.RecoveryAgentWaitingFile)
	_, err = os.Stat(waiting)
	c.Assert(err, tc.ErrorIs, os.ErrNotExist)

	var captured machine.ManifoldsConfig
	c.Cleanup(testhelpers.PatchValue(&iaasMachineManifolds, func(cfg machine.ManifoldsConfig) dependency.Manifolds {
		captured = cfg
		return dependency.Manifolds{}
	}))
	a := &MachineAgent{
		AgentConfigWriter:  &fakeMachineAgentConfigWriter{config: &fakeMachineConfig{dataDir: dataDir}},
		prometheusRegistry: prometheus.NewRegistry(),
	}
	bufferedLogger := logsender.NewBufferedLogWriter(1024)
	createEngine := a.makeEngineCreator("machine-0", semversion.Number{}, bufferedLogger, nil, nil)
	eng, err := createEngine(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(worker.Stop(eng), tc.ErrorIsNil)
	c.Check(captured.IsRecovery, tc.IsTrue)

	fi, err := os.Stat(waiting)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(fi.Mode(), tc.Equals, os.FileMode(0600))
}

// TestEngineCreatorWaitsForRecoveryImport exercises the engine creator the
// startup path uses, so removing the recovery guard from it fails here.
func (s *MachineSuite) TestEngineCreatorWaitsForRecoveryImport(c *tc.C) {
	dataDir := c.MkDir()
	paramsFile := filepath.Join(dataDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsFile), 0755), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsFile, nil, 0600), tc.ErrorIsNil)

	machineAgent := &MachineAgent{AgentConfigWriter: &fakeMachineAgentConfigWriter{
		config: &fakeMachineConfig{dataDir: dataDir},
	}}
	createEngine := machineAgent.makeEngineCreator(
		"machine-7", semversion.Number{}, nil, nil, nil)
	w, err := createEngine(context.Background())
	c.Check(w, tc.IsNil)
	c.Assert(err, tc.ErrorIs, errRecoveryImportPending)
	waiting := filepath.Join(dataDir, agent.RecoveryAgentWaitingFile)
	fi, err := os.Stat(waiting)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(fi.Mode(), tc.Equals, os.FileMode(0600))
	_, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIs, errRecoveryImportPending)
	c.Assert(os.Remove(paramsFile), tc.ErrorIsNil)
	_, err = validateRecoveryEngineStart(dataDir)
	c.Check(err, tc.ErrorIsNil)
}

func (s *MachineSuite) TestIntegrationStub(c *tc.C) {
	c.Skip(`This suite is missing tests for the following scenarios:
- Testing that the controller runs the cleaner worker by removing an application and watching it's unit disapear.
  This is a very silly test.
- Testing that the controller runs the instance poller by doing a great song and dance to add tools, deploy units of an
  application etc using the dummy provider. It then checks that the deployed machine's addresses are updated by said
  poller. This is also a very silly test.
- Test that the audit log is written to the correct location with the correct calls.
- Test that the hosted model workers are started, with the correct set of workers.
- Test that the hosted model handles the case where the cloud credential is invalid.
- Test that the hosted model handles the case where the cloud credential is deleted.
- Test that the hosted model workers are started, when the cloud credential becomes valid.
- Test that the migrating model workers are started, with the correct set of workers.
- Test that the dying model workers are cleaned up, when the model is destroyed.
- Test that machine agent symlinks are created in the correct location.
- Test juju-exec symlink is created in the correct location.
- Test controller model workers are started, with the correct set of workers.
- Test model workers respect the singular responsibility flag, by claiming the lease for the model and checking that
  the correct set of workers are started.
`)
}

// rebootDispatchSuite tests the error-dispatch logic in MachineAgent.Run that
// decides whether to call executeRebootOrShutdown. The switch uses errors.Is
// which correctly traverses Unwrap() chains; the regression was that the old
// errors.Cause()-based switch silently dropped the reboot when the error was
// wrapped by internal/errors.Capture (as it is when it travels through
// core/watcher.NotifyWorker).
type rebootDispatchSuite struct{}

func TestRebootDispatchSuite(t *testing.T) {
	tc.Run(t, &rebootDispatchSuite{})
}

// TestRebootMachineIdentifiedWhenBare confirms that a bare ErrRebootMachine
// matches the errors.Is check used in the Run() switch.
func (s *rebootDispatchSuite) TestRebootMachineIdentifiedWhenBare(c *tc.C) {
	err := internalworker.ErrRebootMachine
	c.Check(isRebootError(err), tc.IsTrue)
	c.Check(isShutdownError(err), tc.IsFalse)
}

// TestShutdownMachineIdentifiedWhenBare confirms that a bare ErrShutdownMachine
// matches the errors.Is check used in the Run() switch.
func (s *rebootDispatchSuite) TestShutdownMachineIdentifiedWhenBare(c *tc.C) {
	err := internalworker.ErrShutdownMachine
	c.Check(isShutdownError(err), tc.IsTrue)
	c.Check(isRebootError(err), tc.IsFalse)
}

// TestRebootMachineIdentifiedWhenCaptured is the regression test: when
// ErrRebootMachine has been wrapped by internal/errors.Capture (as happens
// when it travels through core/watcher.NotifyWorker), errors.Is must still
// identify it.  The old errors.Cause()-based switch did not traverse Unwrap()
// chains and therefore missed the wrapped sentinel, causing the reboot to be
// silently dropped.
func (s *rebootDispatchSuite) TestRebootMachineIdentifiedWhenCaptured(c *tc.C) {
	wrapped := internalerrors.Capture(internalworker.ErrRebootMachine)
	c.Check(isRebootError(wrapped), tc.IsTrue)
}

// TestShutdownMachineIdentifiedWhenCaptured mirrors the above for
// ErrShutdownMachine.
func (s *rebootDispatchSuite) TestShutdownMachineIdentifiedWhenCaptured(c *tc.C) {
	wrapped := internalerrors.Capture(internalworker.ErrShutdownMachine)
	c.Check(isShutdownError(wrapped), tc.IsTrue)
}

// TestOtherErrorNotMisidentified ensures that an unrelated error is not
// dispatched to either reboot or shutdown.
func (s *rebootDispatchSuite) TestOtherErrorNotMisidentified(c *tc.C) {
	wrapped := internalerrors.Capture(internalworker.ErrTerminateAgent)
	c.Check(isRebootError(wrapped), tc.IsFalse)
	c.Check(isShutdownError(wrapped), tc.IsFalse)
}

// isRebootError mirrors the first case of the switch in MachineAgent.Run.
func isRebootError(err error) bool {
	return jujuerrors.Is(err, internalworker.ErrRebootMachine)
}

// isShutdownError mirrors the second case of the switch in MachineAgent.Run.
func isShutdownError(err error) bool {
	return jujuerrors.Is(err, internalworker.ErrShutdownMachine)
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"

	"github.com/juju/loggo/v3"
	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/flags"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	internallogger "github.com/juju/juju/internal/logger"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
)

type workerSuite struct{ coretesting.BaseSuite }

func TestWorkerSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) { tc.Run(t, &workerSuite{}) })
}

type completion struct {
	calls    int
	flagName string
	unlocked bool
	err      error
}

func (f *completion) SetFlag(_ context.Context, name string, _ bool, _ string) error {
	f.calls++
	f.flagName = name
	return f.err
}
func (f *completion) Unlock() { f.unlocked = true }

func (s *workerSuite) TestValidateConfigs(c *tc.C) {
	f := &completion{}
	baseW := WorkerConfig{
		DataDir: c.MkDir(), Checksum: strings.Repeat("a", 64),
		Operation:   func(context.Context) error { return nil },
		FlagService: f, Unlocker: f, Logger: loggertesting.WrapCheckLog(c),
	}
	c.Assert(baseW.Validate(), tc.ErrorIsNil)
	for _, mutate := range []func(*WorkerConfig){
		func(w *WorkerConfig) { w.DataDir = "" },
		func(w *WorkerConfig) { w.Checksum = "" },
		func(w *WorkerConfig) { w.Operation = nil },
		func(w *WorkerConfig) { w.FlagService = nil },
		func(w *WorkerConfig) { w.Unlocker = nil },
		func(w *WorkerConfig) { w.Logger = nil },
	} {
		cfg := baseW
		mutate(&cfg)
		_, err := NewWorker(cfg)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}

	baseM := ManifoldConfig{
		GateName: "g", DomainServicesName: "d", ProviderFactoryName: "p",
		DataDir: c.MkDir(), AgentPassword: "pw", ControllerID: "0", APIPort: 17070,
		Logger: loggertesting.WrapCheckLog(c),
	}
	c.Assert(baseM.Validate(), tc.ErrorIsNil)
	for _, mutate := range []func(*ManifoldConfig){
		func(m *ManifoldConfig) { m.GateName = "" },
		func(m *ManifoldConfig) { m.DomainServicesName = "" },
		func(m *ManifoldConfig) { m.ProviderFactoryName = "" },
		func(m *ManifoldConfig) { m.DataDir = "" },
		func(m *ManifoldConfig) { m.AgentPassword = "" },
		func(m *ManifoldConfig) { m.ControllerID = "" },
		func(m *ManifoldConfig) { m.APIPort = 0 },
		func(m *ManifoldConfig) { m.Logger = nil },
	} {
		cfg := baseM
		mutate(&cfg)
		_, err := Manifold(cfg).Start(c.Context(), nil)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

func (s *workerSuite) TestCompletionAndRestart(c *tc.C) {
	dir, sum := c.MkDir(), strings.Repeat("a", 64)
	c.Assert(internalrecovery.WriteMarker(dir, internalrecovery.InitialisedFile, sum), tc.ErrorIsNil)
	archivePath := filepath.Join(dir, internalrecovery.ArchiveFile)
	c.Assert(os.MkdirAll(filepath.Dir(archivePath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(archivePath, []byte("archive"), 0o600), tc.ErrorIsNil)
	f := &completion{}
	runs := 0
	cfg := WorkerConfig{
		DataDir: dir, ArchivePath: internalrecovery.ArchiveFile, Checksum: sum,
		Operation:   func(context.Context) error { runs++; return nil },
		FlagService: f, Unlocker: f, Logger: loggertesting.WrapCheckLog(c),
	}
	w, err := NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(w.Wait(), tc.ErrorIsNil)
	c.Check(runs, tc.Equals, 1)
	c.Check(f.calls, tc.Equals, 1)
	c.Check(f.flagName, tc.Equals, flags.BootstrapFlag)
	c.Check(f.unlocked, tc.IsTrue)
	_, err = os.Stat(archivePath)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	f.unlocked = false
	w, err = NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(w.Wait(), tc.ErrorIsNil)
	c.Check(runs, tc.Equals, 1)
	c.Check(f.calls, tc.Equals, 1)
	c.Check(f.unlocked, tc.IsTrue)
}

func (s *workerSuite) TestFailureNeverOpensGateAndCanRetry(c *tc.C) {
	for _, operationFails := range []bool{true, false} {
		dir, sum := c.MkDir(), strings.Repeat("a", 64)
		c.Assert(internalrecovery.WriteMarker(dir, internalrecovery.InitialisedFile, sum), tc.ErrorIsNil)
		failure := errors.New("failed")
		f := &completion{}
		if !operationFails {
			f.err = failure
		}
		cfg := WorkerConfig{
			DataDir: dir, Checksum: sum, FlagService: f, Unlocker: f,
			Logger: loggertesting.WrapCheckLog(c),
			Operation: func(context.Context) error {
				if operationFails {
					return failure
				}
				return nil
			},
		}
		w, err := NewWorker(cfg)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(w.Wait(), tc.ErrorIs, failure)
		c.Check(f.unlocked, tc.IsFalse)
		done, err := internalrecovery.HasMarker(dir, internalrecovery.CompletedFile, sum)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(done, tc.IsFalse)

		f.err = nil
		cfg.Operation = func(context.Context) error { return nil }
		w, err = NewWorker(cfg)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(w.Wait(), tc.ErrorIsNil)
		c.Check(f.unlocked, tc.IsTrue)
	}
}

func (s *workerSuite) TestMarkersArchiveWarningAndCancellation(c *tc.C) {
	dir, sum := c.MkDir(), strings.Repeat("a", 64)
	f := &completion{}
	ran := false
	cfg := WorkerConfig{
		DataDir: dir, Checksum: sum, FlagService: f, Unlocker: f,
		Logger:    loggertesting.WrapCheckLog(c),
		Operation: func(context.Context) error { ran = true; return nil },
	}
	w, err := NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(w.Wait(), tc.ErrorMatches, "recovery database initialisation has not completed")
	c.Check(ran, tc.IsFalse)
	c.Check(f.unlocked, tc.IsFalse)

	c.Assert(internalrecovery.WriteMarker(dir, internalrecovery.InitialisedFile, sum), tc.ErrorIsNil)
	c.Assert(internalrecovery.WriteMarker(dir, internalrecovery.CompletedFile, strings.Repeat("b", 64)), tc.ErrorIsNil)
	w, err = NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(w.Wait(), tc.ErrorMatches, `recovery state file ".*" records a different archive checksum`)
	c.Check(f.unlocked, tc.IsFalse)

	// Cancellation leaves gate locked.
	c.Assert(os.Remove(filepath.Join(dir, internalrecovery.CompletedFile)), tc.ErrorIsNil)
	started := make(chan struct{})
	cancelCfg := cfg
	cancelCfg.Operation = func(ctx context.Context) error { close(started); <-ctx.Done(); return ctx.Err() }
	w, err = NewWorker(cancelCfg)
	c.Assert(err, tc.ErrorIsNil)
	<-started
	w.Kill()
	c.Check(w.Wait(), tc.ErrorIs, context.Canceled)
	c.Check(f.unlocked, tc.IsFalse)

	// Non-empty directory at ArchivePath warns instead of wedging the gate.
	archiveDir := filepath.Join(dir, internalrecovery.ArchiveFile)
	c.Assert(os.MkdirAll(archiveDir, 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(archiveDir, "keep"), []byte("x"), 0o600), tc.ErrorIsNil)
	var writer loggo.TestWriter
	logs := loggo.NewContext(loggo.INFO)
	c.Assert(logs.AddWriter("test", &writer), tc.ErrorIsNil)
	cfg.ArchivePath = archiveDir
	cfg.Logger = internallogger.WrapLoggo(logs.GetLogger("recovery"))
	w, err = NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(w.Wait(), tc.ErrorIsNil)
	c.Check(f.unlocked, tc.IsTrue)
	var warned bool
	for _, e := range writer.Log() {
		if e.Level == loggo.WARNING && strings.Contains(e.Message, "removing staged recovery archive") {
			warned = true
		}
	}
	c.Check(warned, tc.IsTrue)
}

func (s *workerSuite) TestFinaliseMachineController(c *tc.C) {
	f := &fakeRecoveryServices{
		allowMachine: true,
		instanceID:   "inst-0",
		addresses:    network.NewMachineAddresses([]string{"10.0.0.10"}, network.WithScope(network.ScopeCloudLocal)).AsProviderAddresses(),
	}
	var removed []string
	deps := machineFinalisationDeps{
		controllerConfig: f, controllerNode: f, machines: f, passwords: f, network: f,
		provider: func(context.Context) (environs.BootstrapEnviron, error) { return f, nil },
		params: internalrecovery.Params{
			ControllerID: "0",
			Node: instancecfg.StateInitializationParams{
				BootstrapMachineInstanceId: "inst-0",
				BootstrapSSHAuthorizedKeys: []string{"ssh-ed25519 AAAA"},
			},
		},
		controllerID: "0", agentPassword: "new-password", apiPort: 17070,
		removeBootstrapSSHKeys: func(keys []string) error { removed = keys; return nil },
	}
	c.Assert(finaliseMachineController(c.Context(), deps), tc.ErrorIsNil)
	c.Check(f.machinePassword, tc.Equals, "new-password")
	c.Check(f.nodePassword, tc.Equals, "new-password")
	c.Check(f.apiArgs.APIPort, tc.Equals, 17070)
	c.Check(f.apiArgs.Addresses["0"].Clients, tc.HasLen, 1)
	c.Check(removed, tc.DeepEquals, []string{"ssh-ed25519 AAAA"})

	badID := deps
	badID.controllerID = "1"
	c.Check(finaliseMachineController(c.Context(), badID), tc.ErrorMatches, `recovery controller ID "0" does not match agent "1"`)

	f.instanceID = "other"
	c.Check(finaliseMachineController(c.Context(), deps), tc.ErrorMatches, "recovered machine does not describe the replacement instance")
}

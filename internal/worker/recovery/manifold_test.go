// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"

	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	dependencytesting "github.com/juju/worker/v5/dependency/testing"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/providertracker"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
)

type manifoldSuite struct{ coretesting.BaseSuite }

func TestManifoldSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) { tc.Run(t, &manifoldSuite{}) })
}

func (s *manifoldSuite) validBaseConfig(c *tc.C) ManifoldConfig {
	return ManifoldConfig{
		BootstrapGateName:   "is-bootstrap-gate",
		DomainServicesName:  "domain-services",
		ProviderFactoryName: "provider-tracker",
		DataDir:             c.MkDir(),
		ControllerID:        "0",
		APIPort:             17070,
		NewWorker:           func(WorkerConfig) (worker.Worker, error) { return nil, nil },
		Logger:              loggertesting.WrapCheckLog(c),
	}
}

func (s *manifoldSuite) validMachineConfig(c *tc.C) MachineManifoldConfig {
	return MachineManifoldConfig{
		ManifoldConfig:         s.validBaseConfig(c),
		AgentPassword:          "pw",
		RemoveBootstrapSSHKeys: func([]string) error { return nil },
	}
}

func (s *manifoldSuite) TestValidateAndInputs(c *tc.C) {
	baseK8s := s.validBaseConfig(c)
	c.Assert(baseK8s.Validate(), tc.ErrorIsNil)
	c.Check(K8sManifold(baseK8s).Inputs, tc.SameContents, []string{
		"is-bootstrap-gate",
		"domain-services",
		"provider-tracker",
	})
	for _, mutate := range []func(*ManifoldConfig){
		func(m *ManifoldConfig) { m.BootstrapGateName = "" },
		func(m *ManifoldConfig) { m.DomainServicesName = "" },
		func(m *ManifoldConfig) { m.ProviderFactoryName = "" },
		func(m *ManifoldConfig) { m.DataDir = "" },
		func(m *ManifoldConfig) { m.ControllerID = "" },
		func(m *ManifoldConfig) { m.APIPort = 0 },
		func(m *ManifoldConfig) { m.NewWorker = nil },
		func(m *ManifoldConfig) { m.Logger = nil },
	} {
		cfg := baseK8s
		mutate(&cfg)
		_, err := K8sManifold(cfg).Start(c.Context(), nil)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}

	baseMachine := s.validMachineConfig(c)
	c.Assert(baseMachine.Validate(), tc.ErrorIsNil)
	c.Check(MachineManifold(baseMachine).Inputs, tc.SameContents, []string{
		"is-bootstrap-gate",
		"domain-services",
		"provider-tracker",
	})
	for _, mutate := range []func(*MachineManifoldConfig){
		func(m *MachineManifoldConfig) { m.DataDir = "" },
		func(m *MachineManifoldConfig) { m.AgentPassword = "" },
		func(m *MachineManifoldConfig) { m.RemoveBootstrapSSHKeys = nil },
	} {
		cfg := baseMachine
		mutate(&cfg)
		_, err := MachineManifold(cfg).Start(c.Context(), nil)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

func (s *manifoldSuite) TestStartErrors(c *tc.C) {
	cfg := s.validMachineConfig(c)
	_, err := MachineManifold(cfg).Start(c.Context(), dependencytesting.StubGetter(nil))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	modelConfig, err := config.New(config.UseDefaults, map[string]any{
		"name": "controller", "type": "lxd", "uuid": "c0ffee00-aaaa-2222-3333-444455556666",
	})
	c.Assert(err, tc.ErrorIsNil)
	params := internalrecovery.Params{
		ArchivePath:  internalrecovery.ArchiveFile,
		SHA256:       strings.Repeat("a", 64),
		AgentVersion: jujuversion.Current,
		ControllerID: "0",
		Node: instancecfg.StateInitializationParams{
			AgentVersion:          jujuversion.Current,
			ControllerModelConfig: modelConfig,
		},
	}
	data, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	paramsPath := filepath.Join(cfg.DataDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsPath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsPath, data, 0o600), tc.ErrorIsNil)

	for _, missing := range []string{"is-bootstrap-gate", "domain-services", "provider-tracker"} {
		resources := map[string]any{
			"is-bootstrap-gate": &completion{},
			"domain-services": struct {
				services.ControllerDomainServices
				services.DomainServicesGetter
			}{},
			"provider-tracker": struct {
				providertracker.ProviderFactory
			}{},
		}
		resources[missing] = dependency.ErrMissing
		_, err := MachineManifold(cfg).Start(c.Context(), dependencytesting.StubGetter(resources))
		c.Check(err, tc.ErrorIs, dependency.ErrMissing)
		_, err = K8sManifold(cfg.ManifoldConfig).Start(c.Context(), dependencytesting.StubGetter(resources))
		c.Check(err, tc.ErrorIs, dependency.ErrMissing)
	}
}

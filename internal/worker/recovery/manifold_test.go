// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"

	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	dependencytesting "github.com/juju/worker/v5/dependency/testing"

	coreerrors "github.com/juju/juju/core/errors"
	coremodel "github.com/juju/juju/core/model"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
)

type manifoldSuite struct{ coretesting.BaseSuite }

func TestManifoldSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) { tc.Run(t, &manifoldSuite{}) })
}

func (s *manifoldSuite) validConfig(c *tc.C) ManifoldConfig {
	return ManifoldConfig{
		BootstrapGateName:   "is-bootstrap-gate",
		DomainServicesName:  "domain-services",
		ProviderFactoryName: "provider-tracker",
		DataDir:             c.MkDir(),
		AgentPassword:       "pw",
		ControllerID:        "0",
		APIPort:             17070,
		Finalise:            func(context.Context, FinaliseDeps) error { return nil },
		NewWorker:           func(WorkerConfig) (worker.Worker, error) { return nil, nil },
		Logger:              loggertesting.WrapCheckLog(c),
	}
}

func (s *manifoldSuite) TestValidateAndInputs(c *tc.C) {
	base := s.validConfig(c)
	c.Assert(base.Validate(), tc.ErrorIsNil)
	c.Check(Manifold(base).Inputs, tc.SameContents, []string{
		"is-bootstrap-gate",
		"domain-services",
		"provider-tracker",
	})
	for _, mutate := range []func(*ManifoldConfig){
		func(m *ManifoldConfig) { m.BootstrapGateName = "" },
		func(m *ManifoldConfig) { m.DomainServicesName = "" },
		func(m *ManifoldConfig) { m.ProviderFactoryName = "" },
		func(m *ManifoldConfig) { m.DataDir = "" },
		func(m *ManifoldConfig) { m.AgentPassword = "" },
		func(m *ManifoldConfig) { m.ControllerID = "" },
		func(m *ManifoldConfig) { m.APIPort = 0 },
		func(m *ManifoldConfig) { m.Finalise = nil },
		func(m *ManifoldConfig) { m.NewWorker = nil },
		func(m *ManifoldConfig) { m.Logger = nil },
	} {
		cfg := base
		mutate(&cfg)
		_, err := Manifold(cfg).Start(c.Context(), nil)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	}
}

func (s *manifoldSuite) TestStartErrors(c *tc.C) {
	cfg := s.validConfig(c)
	_, err := Manifold(cfg).Start(c.Context(), dependencytesting.StubGetter(nil))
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
			"domain-services":   dependency.ErrMissing,
			"provider-tracker":  dependency.ErrMissing,
		}
		resources[missing] = dependency.ErrMissing
		_, err := Manifold(cfg).Start(c.Context(), dependencytesting.StubGetter(resources))
		c.Check(err, tc.ErrorIs, dependency.ErrMissing)
	}
}

func (s *manifoldSuite) TestFinaliseModelTypeMismatch(c *tc.C) {
	err := FinaliseMachine(func([]string) error { return nil })(c.Context(), FinaliseDeps{
		ControllerModel: coremodel.Model{ModelType: coremodel.CAAS},
	})
	c.Check(err, tc.ErrorMatches, `expected machine controller model type for recovery, got "caas"`)

	err = FinaliseMachine(nil)(c.Context(), FinaliseDeps{
		ControllerModel: coremodel.Model{ModelType: coremodel.IAAS},
	})
	c.Check(err, tc.ErrorMatches, "nil removeBootstrapSSHKeys")

	err = FinaliseK8s(c.Context(), FinaliseDeps{
		ControllerModel: coremodel.Model{ModelType: coremodel.IAAS},
	})
	c.Check(err, tc.ErrorMatches, `expected Kubernetes controller model type for recovery, got "iaas"`)
}

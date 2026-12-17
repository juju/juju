// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package controlsocket

import (
	"context"
	stdtesting "testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	"github.com/prometheus/client_golang/prometheus"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/model"
	agentpasswordservice "github.com/juju/juju/domain/agentpassword/service"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/testhelpers"
)

type manifoldConfigSuite struct {
	testhelpers.IsolationSuite

	config ManifoldConfig
}

func TestManifoldConfigSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) {
		tc.Run(t, &manifoldConfigSuite{})
	})
}

func (s *manifoldConfigSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.config = validManifoldConfig(c)
}

func (s *manifoldConfigSuite) TestMissingDomainServicesName(c *tc.C) {
	s.config.DomainServicesName = ""
	s.checkNotValid(c, "empty DomainServicesName not valid")
}

func (s *manifoldConfigSuite) TestMissingObjectStoreServicesName(c *tc.C) {
	s.config.ObjectStoreServicesName = ""
	s.checkNotValid(c, "empty ObjectStoreServicesName not valid")
}

func (s *manifoldConfigSuite) TestMissingLogger(c *tc.C) {
	s.config.Logger = nil
	s.checkNotValid(c, "nil Logger not valid")
}

func (s *manifoldConfigSuite) TestMissingNewWorker(c *tc.C) {
	s.config.NewWorker = nil
	s.checkNotValid(c, "nil NewWorker func not valid")
}

func (s *manifoldConfigSuite) TestMissingNewSocketListener(c *tc.C) {
	s.config.NewSocketListener = nil
	s.checkNotValid(c, "nil NewSocketListener func not valid")
}

func (s *manifoldConfigSuite) TestMissingSocketName(c *tc.C) {
	s.config.SocketName = ""
	s.checkNotValid(c, "empty SocketName not valid")
}

func (s *manifoldConfigSuite) TestMissingGetControllerDomainServices(c *tc.C) {
	s.config.GetControllerDomainServices = nil
	s.checkNotValid(c, "nil GetControllerDomainServices func not valid")
}

func (s *manifoldConfigSuite) TestMissingGetModelServices(c *tc.C) {
	s.config.GetModelServices = nil
	s.checkNotValid(c, "nil GetModelServices func not valid")
}

func (s *manifoldConfigSuite) TestMissingGetControllerObjectStoreService(c *tc.C) {
	s.config.GetControllerObjectStoreService = nil
	s.checkNotValid(c, "nil GetControllerObjectStoreService func not valid")
}

func (s *manifoldConfigSuite) TestMissingPrometheusRegisterer(c *tc.C) {
	s.config.PrometheusRegisterer = nil
	s.checkNotValid(c, "nil PrometheusRegisterer not valid")
}

func (s *manifoldConfigSuite) TestMissingNewMetricsCollector(c *tc.C) {
	s.config.NewMetricsCollector = nil
	s.checkNotValid(c, "nil NewMetricsCollector not valid")
}

func (s *manifoldConfigSuite) checkNotValid(c *tc.C, expect string) {
	err := s.config.Validate()
	c.Check(err, tc.ErrorMatches, expect)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
}

func validManifoldConfig(c *tc.C) ManifoldConfig {
	return ManifoldConfig{
		DomainServicesName:              "domain-services",
		ObjectStoreServicesName:         "object-store-services",
		Logger:                          loggertesting.WrapCheckLog(c),
		NewWorker:                       func(Config) (worker.Worker, error) { return noWorker{}, nil },
		NewSocketListener:               NewSocketListener,
		SocketName:                      "/tmp/test.socket",
		GetControllerDomainServices:     GetControllerDomainServices,
		GetModelServices:                GetModelServices,
		GetControllerObjectStoreService: GetControllerObjectStoreService,
		PrometheusRegisterer:            prometheus.NewRegistry(),
		NewMetricsCollector:             NewMetricsCollector,
	}
}

type manifoldSuite struct {
	testhelpers.IsolationSuite

	accessService         *MockAccessService
	tracingService        *MockTracingService
	loggingService        *MockLoggingService
	sshServerService      *MockSSHServerService
	objectStoreService    *MockControllerObjectStoreService
	controllerInfoService *MockControllerInfoService
	controllerNodeService *MockControllerNodeService
	agentPasswordService  *MockAgentPasswordService
	domainServicesGetter  *MockDomainServicesGetter
	domainServices        *MockDomainServices
}

func TestManifoldSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) {
		tc.Run(t, &manifoldSuite{})
	})
}

func (s *manifoldSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.accessService = NewMockAccessService(ctrl)
	s.tracingService = NewMockTracingService(ctrl)
	s.loggingService = NewMockLoggingService(ctrl)
	s.sshServerService = NewMockSSHServerService(ctrl)
	s.objectStoreService = NewMockControllerObjectStoreService(ctrl)
	s.controllerInfoService = NewMockControllerInfoService(ctrl)
	s.controllerNodeService = NewMockControllerNodeService(ctrl)
	s.agentPasswordService = NewMockAgentPasswordService(ctrl)
	s.domainServicesGetter = NewMockDomainServicesGetter(ctrl)
	s.domainServices = NewMockDomainServices(ctrl)

	return ctrl
}

// newStartConfig returns a manifold config whose getter functions are
// overridden with the suite's mocks, so start can be exercised without a
// dependency engine.
func (s *manifoldSuite) newStartConfig(c *tc.C) ManifoldConfig {
	cfg := validManifoldConfig(c)
	cfg.GetControllerDomainServices = func(_ dependency.Getter, _ string) (ControllerServices, error) {
		return controllerServices{
			accessService:         s.accessService,
			tracingService:        s.tracingService,
			loggingService:        s.loggingService,
			sshServerService:      s.sshServerService,
			controllerInfoService: s.controllerInfoService,
			controllerNodeService: s.controllerNodeService,
		}, nil
	}
	cfg.GetControllerObjectStoreService = func(_ dependency.Getter, _ string) (ControllerObjectStoreService, error) {
		return s.objectStoreService, nil
	}
	return cfg
}

func (s *manifoldSuite) TestStartSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	s.controllerInfoService.EXPECT().ControllerModelUUID(gomock.Any()).Return(controllerModelUUID, nil)

	cfg := s.newStartConfig(c)
	cfg.GetModelServices = func(_ context.Context, _ dependency.Getter, _ string, gotUUID model.UUID) (ModelServices, error) {
		// The controller model UUID resolved from the controller
		// info service selects the model-scoped services.
		c.Check(gotUUID, tc.Equals, controllerModelUUID)
		return modelDomainServices{agentPasswordService: s.agentPasswordService}, nil
	}
	cfg.NewWorker = func(cfg Config) (worker.Worker, error) {
		c.Assert(cfg.Validate(), tc.ErrorIsNil)
		c.Check(cfg.ControllerInfoService, tc.Equals, s.controllerInfoService)
		c.Check(cfg.ControllerNodeService, tc.Equals, s.controllerNodeService)
		// The agent password service is obtained from the controller
		// model's domain services.
		c.Check(cfg.AgentPasswordService, tc.Equals, s.agentPasswordService)
		c.Check(cfg.ControllerModelUUID, tc.Equals, controllerModelUUID)
		return noWorker{}, nil
	}

	w, err := Manifold(cfg).Start(c.Context(), noGetter{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(w, tc.NotNil)
}

func (s *manifoldSuite) TestStartValidatesBeforeGettingDependencies(c *tc.C) {
	defer s.setupMocks(c).Finish()

	getter := stubGetter{get: func(_ string, _ any) error {
		c.Fatal("getter must not be used before config validation")
		return nil
	}}

	w, err := Manifold(ManifoldConfig{}).Start(c.Context(), getter)
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *manifoldSuite) TestStartGetControllerDomainServicesError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newStartConfig(c)
	cfg.GetControllerDomainServices = func(_ dependency.Getter, _ string) (ControllerServices, error) {
		return nil, errors.New("no controller domain services dependency")
	}
	cfg.NewWorker = func(Config) (worker.Worker, error) {
		c.Fatal("NewWorker must not be called")
		return nil, nil
	}

	w, err := Manifold(cfg).Start(c.Context(), noGetter{})
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "no controller domain services dependency")
}

func (s *manifoldSuite) TestStartControllerModelUUIDError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerInfoService.EXPECT().ControllerModelUUID(gomock.Any()).
		Return(model.UUID(""), errors.New("no controller model"))

	cfg := s.newStartConfig(c)
	cfg.NewWorker = func(Config) (worker.Worker, error) {
		c.Fatal("NewWorker must not be called")
		return nil, nil
	}

	w, err := Manifold(cfg).Start(c.Context(), noGetter{})
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "no controller model")
}

func (s *manifoldSuite) TestStartGetModelServicesError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	s.controllerInfoService.EXPECT().ControllerModelUUID(gomock.Any()).Return(controllerModelUUID, nil)

	cfg := s.newStartConfig(c)
	cfg.GetModelServices = func(_ context.Context, _ dependency.Getter, _ string, _ model.UUID) (ModelServices, error) {
		return nil, errors.New("no model services")
	}
	cfg.NewWorker = func(Config) (worker.Worker, error) {
		c.Fatal("NewWorker must not be called")
		return nil, nil
	}

	w, err := Manifold(cfg).Start(c.Context(), noGetter{})
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "no model services")
}

func (s *manifoldSuite) TestStartGetControllerObjectStoreServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The object store services dependency is resolved before the
	// controller model UUID, so no controller info service call is
	// expected.
	cfg := s.newStartConfig(c)
	cfg.GetControllerObjectStoreService = func(_ dependency.Getter, _ string) (ControllerObjectStoreService, error) {
		return nil, errors.New("no object store services dependency")
	}
	cfg.NewWorker = func(Config) (worker.Worker, error) {
		c.Fatal("NewWorker must not be called")
		return nil, nil
	}

	w, err := Manifold(cfg).Start(c.Context(), noGetter{})
	c.Check(w, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "no object store services dependency")
}

func (s *manifoldSuite) TestGetModelServicesSelectsControllerModel(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	// The domain services getter hands out the controller model's
	// services; the agent password service is obtained there.
	s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), controllerModelUUID).
		Return(s.domainServices, nil)
	agentPasswordService := &agentpasswordservice.Service{}
	s.domainServices.EXPECT().AgentPassword().Return(agentPasswordService)

	getter := stubGetter{get: func(_ string, out any) error {
		*(out.(*services.DomainServicesGetter)) = s.domainServicesGetter
		return nil
	}}

	modelServices, err := GetModelServices(c.Context(), getter, "domain-services", controllerModelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelServices.AgentPassword(), tc.Equals, agentPasswordService)
}

func (s *manifoldSuite) TestGetModelServicesGetterError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	getter := stubGetter{get: func(_ string, _ any) error {
		return errors.New("no domain services getter dependency")
	}}

	modelServices, err := GetModelServices(c.Context(), getter, "domain-services", controllerModelUUID)
	c.Check(modelServices, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "no domain services getter dependency")
}

func (s *manifoldSuite) TestGetModelServicesServicesForModelError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), controllerModelUUID).
		Return(nil, errors.New("model services boom"))

	getter := stubGetter{get: func(_ string, out any) error {
		*(out.(*services.DomainServicesGetter)) = s.domainServicesGetter
		return nil
	}}

	modelServices, err := GetModelServices(c.Context(), getter, "domain-services", controllerModelUUID)
	c.Check(modelServices, tc.IsNil)
	c.Check(err, tc.ErrorMatches, "model services boom")
}

type noGetter struct {
	dependency.Getter
}

type noWorker struct {
	worker.Worker
}

// stubGetter is a dependency.Getter that delegates to a function.
type stubGetter struct {
	get func(name string, out any) error
}

func (g stubGetter) Get(name string, out any) error {
	if g.get != nil {
		return g.get(name, out)
	}
	return nil
}

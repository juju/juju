// Copyright 2020 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package caasapplication_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facades/agent/caasapplication"
	apiservertesting "github.com/juju/juju/apiserver/testing"
	"github.com/juju/juju/controller"
	coreapplication "github.com/juju/juju/core/application"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/logging"
	loggingerrors "github.com/juju/juju/domain/logging/errors"
	tracingservice "github.com/juju/juju/domain/tracing/service"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

func TestCAASApplicationSuite(t *testing.T) {
	tc.Run(t, &CAASApplicationSuite{})
}

type CAASApplicationSuite struct {
	testhelpers.IsolationSuite

	authorizer *apiservertesting.FakeAuthorizer
	facade     *caasapplication.Facade

	modelUUID               coremodel.UUID
	controllerConfigService *caasapplication.MockControllerConfigService
	controllerNodeService   *caasapplication.MockControllerNodeService
	agentPasswordService    *caasapplication.MockAgentPasswordService
	applicationService      *caasapplication.MockApplicationService
	modelAgentService       *caasapplication.MockModelAgentService
	tracingService          *caasapplication.MockTracingService
	lokiConfigService       *caasapplication.MockLokiConfigService
}

func (s *CAASApplicationSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)
}

func (s *CAASApplicationSuite) setupMocks(c *tc.C, authTag string, controllerModelScope ...bool) *gomock.Controller {
	ctrl := gomock.NewController(c)

	tag, err := names.ParseTag(authTag)
	c.Assert(err, tc.ErrorIsNil)
	s.authorizer = &apiservertesting.FakeAuthorizer{
		Tag: tag,
	}

	s.modelUUID = tc.Must0(c, coremodel.NewUUID)

	s.controllerConfigService = caasapplication.NewMockControllerConfigService(ctrl)
	s.controllerNodeService = caasapplication.NewMockControllerNodeService(ctrl)
	s.agentPasswordService = caasapplication.NewMockAgentPasswordService(ctrl)
	s.applicationService = caasapplication.NewMockApplicationService(ctrl)
	s.modelAgentService = caasapplication.NewMockModelAgentService(ctrl)
	s.tracingService = caasapplication.NewMockTracingService(ctrl)
	s.lokiConfigService = caasapplication.NewMockLokiConfigService(ctrl)

	isControllerModelScope := true
	if len(controllerModelScope) > 0 {
		isControllerModelScope = controllerModelScope[0]
	}
	s.facade = caasapplication.NewFacade(s.authorizer,
		coretesting.ControllerTag.Id(), s.modelUUID, isControllerModelScope,
		s.controllerConfigService, s.controllerNodeService,
		s.agentPasswordService, s.applicationService,
		s.modelAgentService, s.tracingService, s.lokiConfigService, loggertesting.WrapCheckLog(c))
	c.Assert(err, tc.ErrorIsNil)

	return ctrl
}

func (s *CAASApplicationSuite) TestUnitIntroductionMissingName(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "not valid", Message: "pod-name not valid"},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroductionMissingUUID(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "not valid", Message: "pod-uuid not valid"},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroduction(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	controllerCfg := controller.Config{
		controller.CACertKey: coretesting.CACert,
	}
	s.controllerConfigService.EXPECT().ControllerConfig(gomock.Any()).Return(controllerCfg, nil)

	addrs := []string{"10.6.6.6:17070"}
	s.controllerNodeService.EXPECT().GetAllAPIAddressesForAgents(gomock.Any()).Return(addrs, nil)
	vers := semversion.MustParse("6.6.6")
	s.modelAgentService.EXPECT().GetModelTargetAgentVersion(gomock.Any()).Return(vers, nil)
	insecureSkipVerify := true
	stackTraces := true
	sampleRatio := 0.5
	tailSamplingThreshold := "123ms"
	s.tracingService.EXPECT().GetWorkloadTracingConfig(gomock.Any()).Return(tracingservice.WorkloadTracingConfig{
		GRPCEndpoint:                       "localhost:4317",
		InsecureSkipVerify:                 &insecureSkipVerify,
		OpenTelemetryStackTraces:           &stackTraces,
		OpenTelemetrySampleRatio:           &sampleRatio,
		OpenTelemetryTailSamplingThreshold: &tailSamplingThreshold,
	}, nil)
	s.lokiConfigService.EXPECT().GetLokiConfig(gomock.Any()).Return(logging.LokiConfig{}, loggingerrors.LokiConfigNotFound)

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "gitlab",
		ProviderID:      "gitlab-666",
	}).Return("gitlab/666", "secret", nil)

	expectedConf, err := agent.NewAgentConfig(
		agent.AgentConfigParams{
			Paths: agent.Paths{
				DataDir: "/var/lib/juju",
				LogDir:  "/var/log/juju",
			},
			Tag:                                names.NewUnitTag("gitlab/666"),
			Controller:                         names.NewControllerTag(coretesting.ControllerTag.Id()),
			Model:                              names.NewModelTag(s.modelUUID.String()),
			APIAddresses:                       []string{"10.6.6.6:17070"},
			CACert:                             coretesting.CACert,
			Password:                           "secret",
			UpgradedToVersion:                  vers,
			OpenTelemetryEnabled:               true,
			OpenTelemetryGRPCEndpoint:          "localhost:4317",
			OpenTelemetryInsecure:              true,
			OpenTelemetryStackTraces:           true,
			OpenTelemetrySampleRatio:           0.5,
			OpenTelemetryTailSamplingThreshold: 123 * time.Millisecond,
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	confBytes, err := expectedConf.Render()
	c.Assert(err, tc.ErrorIsNil)

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Result: &params.CAASUnitIntroduction{
			UnitName:  "gitlab/666",
			AgentConf: confBytes,
		},
	})
}

func (s *CAASApplicationSuite) TestControllerUnitIntroductionCreatesControllerIdentity(c *tc.C) {
	defer s.setupMocks(c, "application-controller").Finish()

	applicationUUID := tc.Must0(c, coreapplication.NewUUID)
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "controller").Return(applicationUUID, nil)
	s.applicationService.EXPECT().IsControllerApplication(gomock.Any(), applicationUUID).Return(true, nil)
	s.agentPasswordService.EXPECT().ValidateControllerNodeNonce(gomock.Any(), "2", "nonce").Return(true, nil)
	controllerCfg := controller.Config{
		controller.CACertKey: coretesting.CACert,
		controller.APIPort:   17070,
	}
	s.controllerConfigService.EXPECT().ControllerConfig(gomock.Any()).Return(controllerCfg, nil)
	addrs := []string{"10.6.6.6:17070"}
	s.controllerNodeService.EXPECT().GetAllAPIAddressesForAgents(gomock.Any()).Return(addrs, nil)
	version := semversion.MustParse("6.6.6")
	s.modelAgentService.EXPECT().GetModelTargetAgentVersion(gomock.Any()).Return(version, nil)
	s.tracingService.EXPECT().GetWorkloadTracingConfig(gomock.Any()).Return(tracingservice.WorkloadTracingConfig{}, nil)
	s.lokiConfigService.EXPECT().GetLokiConfig(gomock.Any()).Return(logging.LokiConfig{}, loggingerrors.LokiConfigNotFound)
	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "controller",
		ProviderID:      "controller-2",
	}).Return("controller/2", "unit-secret", nil)
	s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "2")

	var storedPassword string
	s.agentPasswordService.EXPECT().SetControllerNodePassword(gomock.Any(), "2", gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, password string) error {
			storedPassword = password
			return nil
		})

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "controller-2",
		PodUUID: "pod-uuid",
		Nonce:   "nonce",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Error, tc.IsNil)
	c.Assert(result.Result, tc.NotNil)
	c.Check(result.Result.UnitName, tc.Equals, "controller/2")
	c.Check(result.Result.ControllerAgentTag, tc.Equals, "controller-2")

	controllerConf, err := agent.ParseConfigData(result.Result.ControllerAgentConf)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConf.Tag(), tc.DeepEquals, names.NewControllerAgentTag("2"))
	c.Check(controllerConf.Value(agent.ProviderType), tc.Equals, "kubernetes")
	// The scale-out machine config carries no serving info: the pod's
	// controller material is delivered outside agent.conf.
	_, isController := controllerConf.ControllerAgentInfo()
	c.Check(isController, tc.IsFalse)
	// The same plaintext credential rendered into the config is the one
	// stored (hashed) by SetControllerNodePassword.
	c.Check(controllerConf.OldPassword(), tc.Equals, storedPassword)
	apiInfo, ok := controllerConf.APIInfo()
	c.Assert(ok, tc.IsTrue)
	c.Check(apiInfo.Addrs, tc.DeepEquals, []string{"localhost:17070", "10.6.6.6:17070"})
}

func (s *CAASApplicationSuite) TestControllerUnitIntroductionInvalidNonce(c *tc.C) {
	defer s.setupMocks(c, "application-controller").Finish()

	applicationUUID := tc.Must0(c, coreapplication.NewUUID)
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "controller").Return(applicationUUID, nil)
	s.applicationService.EXPECT().IsControllerApplication(gomock.Any(), applicationUUID).Return(true, nil)
	s.agentPasswordService.EXPECT().ValidateControllerNodeNonce(gomock.Any(), "2", "bad-nonce").Return(false, nil)

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "controller-2",
		PodUUID: "pod-uuid",
		Nonce:   "bad-nonce",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
	c.Check(result, tc.DeepEquals, params.CAASUnitIntroductionResult{})
}

func (s *CAASApplicationSuite) TestControllerUnitIntroductionOutsideControllerModelDenied(c *tc.C) {
	defer s.setupMocks(c, "application-controller", false).Finish()

	_, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "controller-2",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
}

func (s *CAASApplicationSuite) TestControllerUnitIntroductionForUnmarkedApplicationDenied(c *tc.C) {
	defer s.setupMocks(c, "application-controller").Finish()

	applicationUUID := tc.Must0(c, coreapplication.NewUUID)
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "controller").Return(applicationUUID, nil)
	s.applicationService.EXPECT().IsControllerApplication(gomock.Any(), applicationUUID).Return(false, nil)

	_, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "controller-2",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
}

func (s *CAASApplicationSuite) TestUnitIntroductionPermissionDenied(c *tc.C) {
	defer s.setupMocks(c, "unit-gitlab-666").Finish()

	_, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *CAASApplicationSuite) TestUnitIntroductionApplicationNotFound(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "gitlab",
		ProviderID:      "gitlab-666",
	}).Return("", "", applicationerrors.ApplicationNotFound)
	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "not found", Message: "application gitlab not found"},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroductionUnitlessApplication(c *tc.C) {
	defer s.setupMocks(c, "application-unitless").Finish()

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "unitless",
		ProviderID:      "unitless-0",
	}).Return("", "", fmt.Errorf("registering unit: %w", applicationerrors.UnitlessApplicationCannotHaveUnits))

	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "unitless-0",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{
			Code:    params.CodeNotSupported,
			Message: "registering unit: unitless application cannot have units",
		},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroductionApplicationNotAlive(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "gitlab",
		ProviderID:      "gitlab-666",
	}).Return("", "", applicationerrors.ApplicationNotAlive)
	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "not provisioned", Message: "application gitlab not provisioned"},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroductionUnitNotAssigned(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "gitlab",
		ProviderID:      "gitlab-666",
	}).Return("", "", applicationerrors.UnitNotAssigned)
	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "not assigned", Message: "unit for pod gitlab-666 not assigned"},
	})
}

func (s *CAASApplicationSuite) TestUnitIntroductionUnitAlreadyExists(c *tc.C) {
	defer s.setupMocks(c, "application-gitlab").Finish()

	s.applicationService.EXPECT().RegisterCAASUnit(gomock.Any(), application.RegisterCAASUnitParams{
		ApplicationName: "gitlab",
		ProviderID:      "gitlab-666",
	}).Return("", "", applicationerrors.UnitAlreadyExists)
	result, err := s.facade.UnitIntroduction(c.Context(), params.CAASUnitIntroductionArgs{
		PodName: "gitlab-666",
		PodUUID: "pod-uuid",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitIntroductionResult{
		Error: &params.Error{Code: "already exists", Message: "unit for pod gitlab-666 already exists"},
	})
}

func (s *CAASApplicationSuite) TestUnitTerminating(c *tc.C) {
	defer s.setupMocks(c, "unit-gitlab-666").Finish()

	s.applicationService.EXPECT().CAASUnitTerminating(gomock.Any(), "gitlab/666").Return(true, nil)

	result, err := s.facade.UnitTerminating(c.Context(), params.Entity{
		Tag: "unit-gitlab-666",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitTerminationResult{
		WillRestart: true,
	})
}

func (s *CAASApplicationSuite) TestUnitTerminatingNotFound(c *tc.C) {
	defer s.setupMocks(c, "unit-gitlab-666").Finish()

	s.applicationService.EXPECT().CAASUnitTerminating(gomock.Any(), "gitlab/666").Return(false, applicationerrors.UnitNotFound)

	result, err := s.facade.UnitTerminating(c.Context(), params.Entity{
		Tag: "unit-gitlab-666",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.CAASUnitTerminationResult{
		Error: &params.Error{
			Code:    "not found",
			Message: "unit gitlab/666 not found",
		},
	})
}

func (s *CAASApplicationSuite) TestUnitTerminatingPermissionDenied(c *tc.C) {
	defer s.setupMocks(c, "unit-gitlab-666").Finish()

	_, err := s.facade.UnitTerminating(c.Context(), params.Entity{
		Tag: "unit-mysql-666",
	})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

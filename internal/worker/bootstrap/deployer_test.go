// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"context"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/controller"
	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/network"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/internal/bootstrap"
	"github.com/juju/juju/internal/testhelpers"
)

type deployerConfigSuite struct {
	testhelpers.IsolationSuite
}

func TestDeployerConfigSuite(t *testing.T) {
	tc.Run(t, &deployerConfigSuite{})
}

func (s *deployerConfigSuite) TestMakeBaseDeployerConfigForwardsControllerCharmPath(c *tc.C) {
	// The worker forwards the raw --controller-charm-path value to the
	// bootstrap deployer unchanged; the deployer interprets it.
	cfg := ControllerCharmDeployerConfig{
		ControllerCharmPath: "ch:juju-controller-obscura",
	}

	got := makeBaseDeployerConfig(cfg)

	c.Check(got.ControllerCharmPath, tc.Equals, "ch:juju-controller-obscura")
}

type deployerSuite struct {
	baseSuite

	serviceManager *MockServiceManager
}

func TestDeployerSuite(t *testing.T) {
	tc.Run(t, &deployerSuite{})
}

func (s *deployerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)
	s.serviceManager = NewMockServiceManager(ctrl)
	return ctrl
}

// resourceDeclaringCharm is the metadata of the Step 3 machine controller
// charm: exactly one file resource named jujud-snap with filename
// jujud-snap.tar.
type resourceDeclaringCharm struct{}

func (resourceDeclaringCharm) Meta() *charm.Meta {
	return &charm.Meta{
		Name: "controller",
		Resources: map[string]charmresource.Meta{
			"jujud-snap": {
				Name: "jujud-snap",
				Type: charmresource.TypeFile,
				Path: "jujud-snap.tar",
			},
		},
	}
}

func (resourceDeclaringCharm) Manifest() *charm.Manifest { return nil }
func (resourceDeclaringCharm) Config() *charm.ConfigSpec { return nil }
func (resourceDeclaringCharm) Actions() *charm.Actions   { return nil }
func (resourceDeclaringCharm) Revision() int             { return 0 }
func (resourceDeclaringCharm) Version() string           { return "4.2.0" }

// newConfig returns a valid ControllerCharmDeployerConfig with the resource
// service supplied. The controller charm path is empty: the machine deployer
// resolves its own default Charmhub package.
func (s *deployerSuite) newConfig() ControllerCharmDeployerConfig {
	return ControllerCharmDeployerConfig{
		AgentPasswordService:        s.agentPasswordService,
		ApplicationService:          s.applicationService,
		ResourceService:             s.resourceService,
		ModelConfigService:          s.modelConfigService,
		ControllerConfig:            controller.Config{controller.ControllerUUIDKey: "test-uuid"},
		DataDir:                     s.dataDir,
		BootstrapAddresses:          network.ProviderAddresses{},
		BootstrapMachineConstraints: constraints.Value{},
		CharmhubHTTPClient:          s.httpClient,
		Logger:                      s.logger,
		Clock:                       clock.WallClock,
	}
}

// controllerCharmInfo is the deploy info for the resource-declaring machine
// controller charm, with no staged snap archive present.
func (s *deployerSuite) controllerCharmInfo() bootstrap.DeployCharmInfo {
	return bootstrap.DeployCharmInfo{
		URL:   charm.MustParseURL("local:juju-controller-0"),
		Charm: resourceDeclaringCharm{},
		Origin: &corecharm.Origin{
			Source: corecharm.Local,
			Type:   "charm",
			Platform: corecharm.Platform{
				Architecture: "amd64",
				OS:           "ubuntu",
				Channel:      "22.04",
			},
		},
	}
}

// TestIAASControllerCharmUploaderForwardsResourceService proves the worker
// uploader hands the model resource service to the IAAS deployer: with the
// services supplied the deployer reaches the staged-archive read.
func (s *deployerSuite) TestIAASControllerCharmUploaderForwardsResourceService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	deployer, err := IAASControllerCharmUploader(c.Context(), s.newConfig())
	c.Assert(err, tc.ErrorIsNil)

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "controller").
		Return(coreapplication.UUID(""), applicationerrors.ApplicationNotFound)
	s.applicationService.EXPECT().AddControllerCharm(gomock.Any(), gomock.Any()).Return("", nil, nil)
	s.resourceService.EXPECT().
		RemoveUnattachedPendingResources(gomock.Any(), "controller", []string{"jujud-snap"}).
		Return(nil)

	err = deployer.EnsureControllerApplication(c.Context(), s.controllerCharmInfo())
	c.Check(err, tc.ErrorMatches, `(?s).*opening staged controller snap.*`)
}

func (s *deployerSuite) TestIAASControllerCharmUploaderWithoutResourceServiceFailsClosed(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The construction chain fails closed when the resource service is
	// missing: the IAAS deployer cannot deliver the controller snap
	// resource without it, so the configuration is rejected before any
	// bootstrap work runs.
	cfg := s.newConfig()
	cfg.ResourceService = nil

	_, err := IAASControllerCharmUploader(c.Context(), cfg)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "ResourceService not valid")
}

// TestK8sControllerCharmUploaderDoesNotRequireResourceService proves the
// Kubernetes uploader neither needs nor reads the machine resource service.
func (s *deployerSuite) TestK8sControllerCharmUploaderDoesNotRequireResourceService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig()
	cfg.ResourceService = nil
	cfg.ServiceManagerGetter = func(context.Context) (ServiceManager, error) {
		return s.serviceManager, nil
	}
	s.serviceManager.EXPECT().ControllerUnitFQDN(0).Return("controller-0.controller-endpoints")

	deployer, err := K8sControllerCharmUploader(c.Context(), cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(deployer, tc.NotNil)
}

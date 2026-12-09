// Copyright 2023 Canonical Ltd.
// Licensed under the LGPLv3, see LICENCE file for details.

package bootstrap

import (
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/status"
	domainapplication "github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/environs/bootstrap"
)

type deployerIAASSuite struct {
	baseSuite
}

func TestDeployerIAASSuite(t *testing.T) {
	tc.Run(t, &deployerIAASSuite{})
}

func (s *deployerIAASSuite) TestValidate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	err := cfg.Validate()
	c.Assert(err, tc.IsNil)

	cfg = s.newConfig(c)
	cfg.ApplicationService = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.HostBaseFn = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *deployerIAASSuite) TestControllerCharmBase(c *tc.C) {
	defer s.setupMocks(c).Finish()

	deployer := s.newDeployer(c)
	base, err := deployer.ControllerCharmBase()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(base, tc.Equals, corebase.MakeDefaultBase("ubuntu", "22.04"))
}

func (s *deployerIAASSuite) TestControllerCharmPackageDefault(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Machine bootstraps resolve the controller charm from the
	// juju-controller package unless a Charmhub reference is given
	// explicitly.
	deployer := s.newDeployer(c)
	c.Check(deployer.controllerCharmPackage(), tc.Equals, bootstrap.ControllerCharmName)
}

func (s *deployerIAASSuite) TestControllerCharmPackageExplicit(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = "juju-controller-obscura"

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(deployer.controllerCharmPackage(), tc.Equals, "juju-controller-obscura")
}

func (s *deployerIAASSuite) TestControllerCharmPathLocalArchiveAccepted(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A local archive is a trusted override: it is staged under the
	// topology's package name without any package or metadata
	// comparison.
	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = "/tmp/juju-controller.charm"

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(deployer.controllerCharmPackage(), tc.Equals, bootstrap.ControllerCharmName)
}

func (s *deployerIAASSuite) TestControllerCharmPackageExplicitMachinePackage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Explicitly naming this topology's own package is accepted, and
	// the deployer resolves that package rather than any default.
	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = bootstrap.ControllerCharmName

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(deployer.controllerCharmPackage(), tc.Equals, bootstrap.ControllerCharmName)
}

func (s *deployerIAASSuite) TestControllerCharmPathRejectsK8sPackage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Naming the Kubernetes controller charm package must fail actionably;
	// its charm manages Kubernetes runtime paths and cannot run here.
	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = bootstrap.ControllerCharmNameK8s

	_, err := NewIAASDeployer(cfg)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `.*"juju-controller-k8s" is the Kubernetes controller charm package; use "juju-controller" or omit --controller-charm-path`)
}

func (s *deployerIAASSuite) TestControllerCharmPathRejectsSchemaQualifiedK8sPackage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A schema-qualified reference to the Kubernetes controller charm
	// package is rejected like its bare name; the deployer compares the
	// parsed package name, not the raw value.
	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = "ch:juju-controller-k8s"

	_, err := NewIAASDeployer(cfg)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `.*"juju-controller-k8s" is the Kubernetes controller charm package; use "juju-controller" or omit --controller-charm-path`)
}

func (s *deployerIAASSuite) TestDeployCharmhubCharmResolvesMachinePackage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectDownloadAndResolve(c, bootstrap.ControllerCharmName)

	deployer := s.newDeployer(c)

	info, err := deployer.DeployCharmhubCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.URL.String(), tc.Equals, "ch:arm64/juju-controller-1")
}

func (s *deployerIAASSuite) TestDeployLocalCharmResolvesMachinePackage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The local charm archive is stored under the topology's package
	// name, matching the Charmhub resolution. The archive contents are
	// deterministic, so the hashes are stable.
	cfg := s.newConfig(c)
	archivePath, archiveSize := s.ensureControllerCharm(c, cfg.DataDir)

	s.applicationService.EXPECT().ResolveControllerCharmDownload(gomock.Any(), domainapplication.ResolveControllerCharmDownload{
		SHA256: localControllerCharmSHA256,
		SHA384: localControllerCharmSHA384,
		Path:   archivePath,
		Size:   archiveSize,
	}).Return(domainapplication.ResolvedControllerCharmDownload{
		Charm:           s.charm,
		ArchivePath:     "path",
		ObjectStoreUUID: "1234",
	}, nil)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)

	info, err := deployer.DeployLocalCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.URL.String(), tc.Equals, "local:juju-controller-0")
}

func (s *deployerIAASSuite) TestEnsureControllerApplication(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// Creating a new controller application must also expose it before
	// bootstrap can complete.

	now := clock.WallClock.Now()
	mockClock := NewMockClock(ctrl)
	mockClock.EXPECT().Now().Return(now)

	cfg := s.newConfig(c)
	cfg.Clock = mockClock

	curl := "ch:juju-controller-0"

	// The application is always called "controller"; the charm is stored
	// under the topology's package name, "juju-controller" for machine
	// controllers. Creation and any later charm lookups must agree on
	// that name, so do not change one without the other.
	s.expectCreateControllerApplication(bootstrap.ControllerCharmName, now)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)

	origin := corecharm.Origin{
		Source:   corecharm.CharmHub,
		Type:     "charm",
		Channel:  &charm.Channel{},
		Revision: new(1),
		Hash:     "sha-256",
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	}
	err = deployer.EnsureControllerApplication(c.Context(), DeployCharmInfo{
		URL:    charm.MustParseURL(curl),
		Charm:  s.charm,
		Origin: &origin,
		DownloadInfo: &corecharm.DownloadInfo{
			CharmhubIdentifier: "abcd",
			DownloadURL:        "https://inferi.com",
			DownloadSize:       42,
		},
		ArchivePath:     "path",
		ObjectStoreUUID: "1234",
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCustomCharmName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// A custom controller charm package name supplied by the bootstrap
	// is recorded as the charm reference name; a regression re-deriving
	// the name from the topology constant instead of the deployed
	// charm's URL fails here.
	now := clock.WallClock.Now()
	mockClock := NewMockClock(ctrl)
	mockClock.EXPECT().Now().Return(now)

	cfg := s.newConfig(c)
	cfg.Clock = mockClock
	cfg.ControllerCharmPath = "juju-controller-obscura"

	s.expectCreateControllerApplication("juju-controller-obscura", now)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)

	origin := corecharm.Origin{
		Source:   corecharm.CharmHub,
		Type:     "charm",
		Channel:  &charm.Channel{},
		Revision: new(1),
		Hash:     "sha-256",
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	}
	err = deployer.EnsureControllerApplication(c.Context(), DeployCharmInfo{
		URL:    charm.MustParseURL("ch:juju-controller-obscura-1"),
		Charm:  s.charm,
		Origin: &origin,
		DownloadInfo: &corecharm.DownloadInfo{
			CharmhubIdentifier: "abcd",
			DownloadURL:        "https://inferi.com",
			DownloadSize:       42,
		},
		ArchivePath:     "path",
		ObjectStoreUUID: "1234",
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationSchemaQualifiedCharmName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// An explicit Charmhub reference carrying a schema is resolved by
	// the deployer, and the application records the bare package name
	// taken from the resolved charm URL. Deriving the reference name
	// from the raw override instead would persist the schema prefix
	// and fail reference-name validation at application creation.
	now := clock.WallClock.Now()
	mockClock := NewMockClock(ctrl)
	mockClock.EXPECT().Now().Return(now)

	cfg := s.newConfig(c)
	cfg.Clock = mockClock
	cfg.ControllerCharmPath = "ch:juju-controller-obscura"

	origin := corecharm.Origin{
		Source:   corecharm.CharmHub,
		Type:     "charm",
		Channel:  &charm.Channel{},
		Revision: new(1),
		Hash:     "sha-256",
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	}
	s.expectCreateControllerApplication("juju-controller-obscura", now)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)

	err = deployer.EnsureControllerApplication(c.Context(), DeployCharmInfo{
		URL:    charm.MustParseURL("ch:juju-controller-obscura-1"),
		Charm:  s.charm,
		Origin: &origin,
		DownloadInfo: &corecharm.DownloadInfo{
			CharmhubIdentifier: "abcd",
			DownloadURL:        "https://inferi.com",
			DownloadSize:       42,
		},
		ArchivePath:     "path",
		ObjectStoreUUID: "1234",
	})
	c.Assert(err, tc.ErrorIsNil)
}

// expectCreateControllerApplication sets up the CreateIAASApplication
// expectation for EnsureControllerApplication, recording the charm under
// the given reference name.
func (s *deployerIAASSuite) expectCreateControllerApplication(referenceName string, since time.Time) {
	s.iaasApplicationService.EXPECT().CreateIAASApplication(
		gomock.Any(),
		bootstrap.ControllerApplicationName,
		s.charm,
		corecharm.Origin{
			Source:   "charm-hub",
			Type:     "charm",
			Channel:  &charm.Channel{},
			Revision: new(1),
			Hash:     "sha-256",
			Platform: corecharm.Platform{
				Architecture: "arm64",
				OS:           "ubuntu",
				Channel:      "22.04",
			},
		},
		applicationservice.AddApplicationArgs{
			ReferenceName: referenceName,
			DownloadInfo: &applicationcharm.DownloadInfo{
				CharmhubIdentifier: "abcd",
				Provenance:         applicationcharm.ProvenanceBootstrap,
				DownloadURL:        "https://inferi.com",
				DownloadSize:       42,
			},
			CharmStoragePath:     "path",
			CharmObjectStoreUUID: "1234",
			ApplicationConfig: charm.Config{
				"is-juju":               true,
				"identity-provider-url": "https://inferi.com",
				"controller-url":        "wss://obscura.com:1234/api",
			},
			ApplicationSettings: domainapplication.ApplicationSettings{
				Trust: true,
			},
			ApplicationStatus: &status.StatusInfo{
				Status: status.Unset,
				Since:  new(since),
			},
			CharmKind: applicationservice.CharmKindController,
		},
		applicationservice.AddIAASUnitArg{
			Nonce: new(agent.BootstrapNonce),
		},
	).Return("", nil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerCharmInfo()
	s.iaasApplicationService.EXPECT().CreateIAASApplication(
		gomock.Any(), bootstrap.ControllerApplicationName, s.charm,
		*info.Origin, gomock.Any(), gomock.Any(),
	).Return("", errors.Annotate(applicationerrors.ApplicationAlreadyExists, "controller"))
	s.expectControllerApplicationExposure()

	err := s.newDeployer(c).EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCreationFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerCharmInfo()
	expectedErr := errors.New("cannot create controller application")
	s.iaasApplicationService.EXPECT().CreateIAASApplication(
		gomock.Any(), bootstrap.ControllerApplicationName, s.charm,
		*info.Origin, gomock.Any(), gomock.Any(),
	).Return("", expectedErr)

	err := s.newDeployer(c).EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, expectedErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationRetriesExposure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerCharmInfo()
	deployer := s.newDeployer(c)
	expectedErr := errors.New("cannot expose controller application")
	gomock.InOrder(
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm,
			*info.Origin, gomock.Any(), gomock.Any(),
		).Return("", nil),
		s.applicationService.EXPECT().IsApplicationExposed(gomock.Any(), bootstrap.ControllerApplicationName).Return(false, nil),
		s.applicationService.EXPECT().MergeExposeSettings(gomock.Any(), bootstrap.ControllerApplicationName, nil).Return(expectedErr),
	)

	err := deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, expectedErr)

	// The application was created, but bootstrap is not complete until the
	// retry successfully exposes it.
	s.iaasApplicationService.EXPECT().CreateIAASApplication(
		gomock.Any(), bootstrap.ControllerApplicationName, s.charm,
		*info.Origin, gomock.Any(), gomock.Any(),
	).Return("", applicationerrors.ApplicationAlreadyExists)
	s.expectControllerApplicationExposure()

	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) newDeployer(c *tc.C) *IAASDeployer {
	deployer, err := NewIAASDeployer(s.newConfig(c))
	c.Assert(err, tc.IsNil)
	return deployer
}

func (s *deployerIAASSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	return ctrl
}

func (s *deployerIAASSuite) newConfig(c *tc.C) IAASDeployerConfig {
	return IAASDeployerConfig{
		BaseDeployerConfig: s.baseSuite.newConfig(c),
		ApplicationService: s.iaasApplicationService,
		HostBaseFn: func() (corebase.Base, error) {
			return corebase.MakeDefaultBase("ubuntu", "22.04"), nil
		},
	}
}

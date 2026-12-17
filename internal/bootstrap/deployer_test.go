// Copyright 2023 Canonical Ltd.
// Licensed under the LGPLv3, see LICENCE file for details.

package bootstrap

import (
	stderrors "errors"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/errors"
	domainapplication "github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/deployment/charm/charmdownloader"
	"github.com/juju/juju/environs/bootstrap"
	internalerrors "github.com/juju/juju/internal/errors"
)

type deployerSuite struct {
	baseSuite

	clock *MockClock
}

func TestDeployerSuite(t *stdtesting.T) {
	tc.Run(t, &deployerSuite{})
}

func (s *deployerSuite) TestCreateCharmSettingsSSHServerPort(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// The charm has the option, so the bootstrap ssh server port is passed
	// through, as an int64 like other int charm options.
	ch := NewMockCharm(ctrl)
	ch.EXPECT().Config().Return(&charm.ConfigSpec{Options: map[string]charm.Option{
		"ssh-server-port": {Type: "int"},
	}})

	cfg := s.newConfig(c)
	cfg.ControllerConfig[controller.SSHServerPort] = 17055
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	settings, err := deployer.createCharmSettings(ch)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(settings["ssh-server-port"], tc.Equals, int64(17055))
}

func (s *deployerSuite) TestCreateCharmSettingsSSHServerPortNotInCharm(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	// Older charms don't have the option and setting it would fail the
	// deploy, so it's left out.
	cfg := s.newConfig(c)
	cfg.ControllerConfig[controller.SSHServerPort] = 17055
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	settings, err := deployer.createCharmSettings(s.charm)
	c.Assert(err, tc.ErrorIsNil)
	_, ok := settings["ssh-server-port"]
	c.Check(ok, tc.IsFalse)
}

func (s *deployerSuite) TestValidate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	err := cfg.Validate()
	c.Assert(err, tc.IsNil)

	cfg = s.newConfig(c)
	cfg.DataDir = ""
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.ControllerConfig = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.NewCharmHubRepo = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.NewCharmDownloader = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.CharmhubHTTPClient = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)

	cfg = s.newConfig(c)
	cfg.Logger = nil
	err = cfg.Validate()
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *deployerSuite) TestControllerCharmArchWithDefaultArch(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	arch := deployer.ControllerCharmArch()
	c.Assert(arch, tc.Equals, "amd64")
}

func (s *deployerSuite) TestControllerCharmArch(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	cfg.Constraints = constraints.Value{
		Arch: new("arm64"),
	}
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	arch := deployer.ControllerCharmArch()
	c.Assert(arch, tc.Equals, "arm64")
}

func (s *deployerSuite) TestDeployLocalCharmThatDoesNotExist(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Ensure that if the local charm doesn't exist that we get a not found
	// error. The not found error signals to the caller that they should
	// attempt the charmhub path.

	cfg := s.newConfig(c)
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	_, err := deployer.DeployLocalCharm(c.Context(), arch.DefaultArchitecture, corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIs, errors.NotFound)
}

func (s *deployerSuite) TestDeployLocalCharmMissingStagedArchiveFatalWhenRequested(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// When the bootstrap was given a local controller charm, a missing
	// staged archive is a fatal input error. It must not be reported
	// as the ordinary not-found condition that permits a Charmhub
	// fallback, otherwise bootstrap would silently deploy a charm
	// other than the one that was requested.
	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = "/tmp/juju-controller.charm"
	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	_, err := deployer.DeployLocalCharm(c.Context(), arch.DefaultArchitecture, corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorMatches, `missing staged controller charm ".*": a local controller charm was requested, so bootstrap will not fall back to Charmhub`)
	c.Check(internalerrors.Is(err, errors.NotFound), tc.IsFalse)
}

func (s *deployerSuite) TestDeployLocalCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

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

	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	info, err := deployer.DeployLocalCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.URL.String(), tc.Equals, "local:juju-controller-0")
	c.Assert(info.Origin, tc.DeepEquals, &corecharm.Origin{
		Source:   corecharm.Local,
		Type:     "charm",
		Hash:     localControllerCharmSHA256,
		Revision: new(0),
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04/stable",
		},
	})
	c.Assert(info.Charm, tc.NotNil)
}

func (s *deployerSuite) TestDeployCharmhubCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Ensure we can deploy the charmhub charm, which by default is
	// juju-controller.

	cfg := s.newConfig(c)

	s.expectDownloadAndResolve(c, "juju-controller")

	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	info, err := deployer.DeployCharmhubCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.URL.String(), tc.Equals, "ch:arm64/juju-controller-1")
	c.Assert(info.Origin, tc.DeepEquals, &corecharm.Origin{
		Source:   corecharm.CharmHub,
		Type:     "charm",
		Channel:  &charm.Channel{},
		Hash:     "sha-256",
		Revision: new(1),
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	})
	c.Assert(info.Charm, tc.NotNil)
}

func (s *deployerSuite) TestDeployCharmhubCharmRetriesTransientDownloadError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	cfg.Clock = s.clock

	downloadURL := s.expectCharmhubResolve(c, "juju-controller")
	s.expectRetryDelay()

	downloadResult := &charmdownloader.DownloadResult{
		SHA256: "sha-256",
		SHA384: "sha-384",
		Path:   "path",
		Size:   42,
	}
	gomock.InOrder(
		s.charmDownloader.EXPECT().Download(gomock.Any(), downloadURL, "sha-256").
			Return(nil, timeoutError{}),
		s.charmDownloader.EXPECT().Download(gomock.Any(), downloadURL, "sha-256").
			Return(downloadResult, nil),
	)
	s.expectResolveControllerCharmDownload(c, downloadResult)

	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	info, err := deployer.DeployCharmhubCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Charm, tc.NotNil)
}

func (s *deployerSuite) TestDeployCharmhubCharmDoesNotRetryPermanentDownloadError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	cfg.Clock = s.clock

	downloadURL := s.expectCharmhubResolve(c, "juju-controller")
	s.expectRetryClockNow()

	s.charmDownloader.EXPECT().Download(gomock.Any(), downloadURL, "sha-256").
		Return(nil, stderrors.New("invalid digest"))

	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	_, err := deployer.DeployCharmhubCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorMatches, `downloading "https://inferi.com": invalid digest`)
}

func (s *deployerSuite) TestDeployCharmhubCharmWithCustomName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Ensure we can deploy a charmhub charm with a custom name.

	cfg := s.newConfig(c)
	cfg.ControllerCharmPath = "inferi"

	s.expectDownloadAndResolve(c, "inferi")

	deployer := makeBaseDeployer(cfg, bootstrap.ControllerCharmName)

	info, err := deployer.DeployCharmhubCharm(c.Context(), "arm64", corebase.MakeDefaultBase("ubuntu", "22.04"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.URL.String(), tc.Equals, "ch:arm64/inferi-1")
	c.Assert(info.Origin, tc.DeepEquals, &corecharm.Origin{
		Source:   corecharm.CharmHub,
		Type:     "charm",
		Channel:  &charm.Channel{},
		Hash:     "sha-256",
		Revision: new(1),
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	})
	c.Assert(info.Charm, tc.NotNil)
}

func (s *deployerSuite) TestEnsureControllerApplicationPreservesExposure(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An exposed controller may already have restricted CIDRs or spaces.
	// Bootstrap must leave those settings alone rather than merge defaults.
	s.applicationService.EXPECT().IsApplicationExposed(gomock.Any(), bootstrap.ControllerApplicationName).Return(true, nil)
	s.applicationService.EXPECT().MergeExposeSettings(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

	deployer := makeBaseDeployer(s.newConfig(c), bootstrap.ControllerCharmName)
	err := deployer.ensureControllerApplicationExposed(c.Context())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerSuite) TestEnsureControllerApplicationExposureCheckFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	expectedErr := stderrors.New("cannot read controller exposure")
	s.applicationService.EXPECT().IsApplicationExposed(gomock.Any(), bootstrap.ControllerApplicationName).Return(false, expectedErr)

	deployer := makeBaseDeployer(s.newConfig(c), bootstrap.ControllerCharmName)
	err := deployer.ensureControllerApplicationExposed(c.Context())
	c.Assert(err, tc.ErrorIs, expectedErr)
}

func (s *deployerSuite) expectRetryDelay() {
	s.expectRetryClockNow()
	s.clock.EXPECT().After(controllerCharmDownloadRetryDelay).Return(closedTimeChannel())
}

func (s *deployerSuite) expectRetryClockNow() {
	s.clock.EXPECT().Now().Return(time.Now()).AnyTimes()
}

func closedTimeChannel() <-chan time.Time {
	ch := make(chan time.Time)
	close(ch)
	return ch
}

type timeoutError struct{}

func (timeoutError) Error() string {
	return "net/http: TLS handshake timeout"
}

func (timeoutError) Timeout() bool {
	return true
}

func (timeoutError) Temporary() bool {
	return true
}

func (s *deployerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	s.clock = NewMockClock(ctrl)

	return ctrl
}

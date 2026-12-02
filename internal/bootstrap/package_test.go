// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/controller"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/logger"
	network "github.com/juju/juju/core/network"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	domainapplication "github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/deployment/charm/charmdownloader"
	"github.com/juju/juju/domain/deployment/charm/repository"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	charmtesting "github.com/juju/juju/domain/deployment/charm/testing"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/config"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

//go:generate go run github.com/canonical/gomock/mockgen -package bootstrap -destination bootstrap_mock_test.go github.com/juju/juju/internal/bootstrap AgentBinaryStore,ControllerCharmDeployer,HTTPClient,ApplicationService,IAASApplicationService,K8sApplicationService,ModelConfigService,Downloader,AgentPasswordService,ServiceManager,CharmService,ResourceService
//go:generate go run github.com/canonical/gomock/mockgen -package bootstrap -destination core_charm_mock_test.go github.com/juju/juju/core/charm Repository
//go:generate go run github.com/canonical/gomock/mockgen -package bootstrap -destination internal_charm_mock_test.go github.com/juju/juju/domain/deployment/charm Charm
//go:generate go run github.com/canonical/gomock/mockgen -package bootstrap -destination clock_mock_test.go github.com/juju/clock Clock

type baseSuite struct {
	testhelpers.IsolationSuite

	agentBinaryStore       *MockAgentBinaryStore
	deployer               *MockControllerCharmDeployer
	httpClient             *MockHTTPClient
	agentPasswordService   *MockAgentPasswordService
	applicationService     *MockApplicationService
	iaasApplicationService *MockIAASApplicationService
	k8sApplicationService  *MockK8sApplicationService
	modelConfigService     *MockModelConfigService
	charmDownloader        *MockDownloader
	charmRepo              *MockRepository
	charm                  *MockCharm
	charmService           *MockCharmService
	resourceService        *MockResourceService

	logger logger.Logger
}

func (s *baseSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.agentBinaryStore = NewMockAgentBinaryStore(ctrl)
	s.deployer = NewMockControllerCharmDeployer(ctrl)
	s.httpClient = NewMockHTTPClient(ctrl)

	s.agentPasswordService = NewMockAgentPasswordService(ctrl)
	s.applicationService = NewMockApplicationService(ctrl)
	s.iaasApplicationService = NewMockIAASApplicationService(ctrl)
	s.k8sApplicationService = NewMockK8sApplicationService(ctrl)
	s.modelConfigService = NewMockModelConfigService(ctrl)
	s.charmDownloader = NewMockDownloader(ctrl)
	s.charmRepo = NewMockRepository(ctrl)
	s.charm = NewMockCharm(ctrl)
	s.charm.EXPECT().Config().Return(charm.NewConfig()).AnyTimes()
	s.charmService = NewMockCharmService(ctrl)
	s.resourceService = NewMockResourceService(ctrl)

	s.logger = loggertesting.WrapCheckLog(c)

	return ctrl
}

func (s *baseSuite) newConfig(c *tc.C) BaseDeployerConfig {
	controllerUUID := uuid.MustNewUUID()

	return BaseDeployerConfig{
		DataDir:              c.MkDir(),
		AgentPasswordService: s.agentPasswordService,
		ApplicationService:   s.applicationService,
		ModelConfigService:   s.modelConfigService,
		Constraints:          constraints.Value{},
		ControllerConfig: controller.Config{
			controller.ControllerUUIDKey: controllerUUID.String(),
			controller.IdentityURL:       "https://inferi.com",
			controller.PublicDNSAddress:  "obscura.com",
			controller.APIPort:           1234,
		},
		BootstrapAddresses: network.ProviderAddresses{
			{
				MachineAddress: network.MachineAddress{
					Value: "10.0.0.1",
					Type:  network.IPv4Address,
					Scope: network.ScopeMachineLocal,
				},
			},
			{
				MachineAddress: network.MachineAddress{
					Value: "203.0.113.1",
					Type:  network.IPv4Address,
					Scope: network.ScopePublic,
				},
			},
		},
		NewCharmHubRepo: func(repository.CharmHubRepositoryConfig) (corecharm.Repository, error) {
			return s.charmRepo, nil
		},
		NewCharmDownloader: func(h HTTPClient, l logger.Logger) Downloader {
			return s.charmDownloader
		},
		CharmhubHTTPClient: s.httpClient,
		Channel:            charm.Channel{},
		Logger:             s.logger,
		Clock:              clock.WallClock,
	}
}

func (s *baseSuite) expectControllerApplicationExposure() {
	gomock.InOrder(
		s.applicationService.EXPECT().IsApplicationExposed(gomock.Any(), bootstrap.ControllerApplicationName).Return(false, nil),
		s.applicationService.EXPECT().MergeExposeSettings(gomock.Any(), bootstrap.ControllerApplicationName, nil).Return(nil),
	)
}

// expectControllerCharmMeta sets the metadata the mock controller charm
// returns. Every test that reaches controller resource validation must call it.
func (s *baseSuite) expectControllerCharmMeta(meta *charm.Meta) {
	s.charm.EXPECT().Meta().Return(meta).AnyTimes()
}

// resourceFreeCharmMeta is the metadata of a controller charm that declares no
// resources.
func resourceFreeCharmMeta() *charm.Meta {
	return &charm.Meta{Name: "controller"}
}

// controllerSnapCharmMeta is the metadata of the Step 3 machine controller
// charm.
func controllerSnapCharmMeta() *charm.Meta {
	return &charm.Meta{
		Name: "controller",
		Resources: map[string]charmresource.Meta{
			controllerSnapResourceName: {
				Name: controllerSnapResourceName,
				Type: charmresource.TypeFile,
				Path: controllerSnapResourceFilename,
			},
		},
	}
}

// expectDownloadAndResolve sets up the mock expectations for a full
// charmhub controller charm download of the named package.
func (s *baseSuite) expectDownloadAndResolve(c *tc.C, name string) {
	downloadURL := s.expectCharmhubResolve(c, name)

	downloadResult := &charmdownloader.DownloadResult{
		SHA256: "sha-256",
		SHA384: "sha-384",
		Path:   "path",
		Size:   42,
	}
	s.charmDownloader.EXPECT().Download(gomock.Any(), downloadURL, "sha-256").Return(downloadResult, nil)
	s.expectResolveControllerCharmDownload(c, downloadResult)
}

func (s *baseSuite) expectCharmhubResolve(c *tc.C, name string) *url.URL {
	uuid := testing.ModelTag.Id()
	cfg, err := config.New(config.UseDefaults, map[string]any{
		"name":         "model",
		"type":         "type",
		"uuid":         uuid,
		"charmhub-url": "https://api.staging.charmhub.io",
	})
	c.Assert(err, tc.ErrorIsNil)
	s.modelConfigService.EXPECT().ModelConfig(gomock.Any()).Return(cfg, nil)

	curl := &charm.URL{
		Schema:       string(charm.CharmHub),
		Name:         name,
		Revision:     0,
		Architecture: "arm64",
	}
	origin := corecharm.Origin{
		Source:  corecharm.CharmHub,
		Type:    "charm",
		Channel: &charm.Channel{},
		Platform: corecharm.Platform{
			Architecture: "arm64",
			OS:           "ubuntu",
			Channel:      "22.04",
		},
	}
	resolvedOrigin := corecharm.Origin{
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
	}

	s.charmRepo.EXPECT().ResolveWithPreferredChannel(gomock.Any(), name, origin).Return(corecharm.ResolvedData{
		URL:    curl,
		Origin: resolvedOrigin,
		EssentialMetadata: corecharm.EssentialMetadata{
			ResolvedOrigin: resolvedOrigin,
			DownloadInfo: corecharm.DownloadInfo{
				DownloadURL: "https://inferi.com",
			},
		},
	}, nil)

	url, err := url.Parse("https://inferi.com")
	c.Assert(err, tc.ErrorIsNil)
	return url
}

func (s *baseSuite) expectResolveControllerCharmDownload(c *tc.C, result *charmdownloader.DownloadResult) {
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	s.applicationService.EXPECT().ResolveControllerCharmDownload(gomock.Any(), domainapplication.ResolveControllerCharmDownload{
		SHA256: "sha-256",
		SHA384: result.SHA384,
		Path:   result.Path,
		Size:   result.Size,
	}).Return(domainapplication.ResolvedControllerCharmDownload{
		Charm:           s.charm,
		ArchivePath:     result.Path,
		ObjectStoreUUID: objectStoreUUID,
	}, nil)
}

// The local controller charm archive written by ensureControllerCharm has
// deterministic contents, so its hashes are stable across runs.
const (
	localControllerCharmSHA256 = "f40ef5ca6198e9ab205654b17d4b058a29361656232712227809d03811a2d64f"
	localControllerCharmSHA384 = "8ca348a2cde5a711bfd991966568ae0d45bae29c529c852402bff69420918c24f9414975c0901a1cf2698517f2a379c2"
)

// ensureControllerCharm places the most basic charm archive (no hooks, no
// config, no actions) into the data dir so the local charm path can be
// tested, and returns its path and size.
func (s *baseSuite) ensureControllerCharm(c *tc.C, dataDir string) (string, int64) {
	metadata := `
name: controller
summary: Juju controller
description: Juju controller
`

	manifest := `
bases:
- architectures:
  - amd64
  channel: '20.04'
  name: ubuntu
- architectures:
  - amd64
  channel: '22.04'
  name: ubuntu
- architectures:
  - amd64
  channel: '24.04'
  name: ubuntu
`

	dir := c.MkDir()
	err := os.WriteFile(filepath.Join(dir, "metadata.yaml"), []byte(metadata), 0644)
	c.Assert(err, tc.ErrorIsNil)

	err = os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(manifest), 0644)
	c.Assert(err, tc.ErrorIsNil)

	charmDir, err := charmtesting.ReadCharmDir(dir)
	c.Assert(err, tc.ErrorIsNil)

	var buf bytes.Buffer
	charmDir.ArchiveTo(&buf)

	path := filepath.Join(dataDir, "charms")
	err = os.MkdirAll(path, 0755)
	c.Assert(err, tc.ErrorIsNil)

	path = filepath.Join(path, bootstrap.ControllerCharmArchive)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	c.Assert(err, tc.ErrorIsNil)

	defer f.Close()

	size, err := f.Write(buf.Bytes())
	c.Assert(err, tc.ErrorIsNil)
	err = f.Close()
	c.Assert(err, tc.ErrorIsNil)

	return path, int64(size)
}

func (s *baseSuite) controllerCharmInfo() DeployCharmInfo {
	return DeployCharmInfo{
		URL:   charm.MustParseURL("local:juju-controller-0"),
		Charm: s.charm,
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

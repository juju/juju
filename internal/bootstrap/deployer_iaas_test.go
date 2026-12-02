// Copyright 2023 Canonical Ltd.
// Licensed under the LGPLv3, see LICENCE file for details.

package bootstrap

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	coreapplication "github.com/juju/juju/core/application"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	charmtesting "github.com/juju/juju/core/charm/testing"
	coreerrors "github.com/juju/juju/core/errors"
	coreresource "github.com/juju/juju/core/resource"
	coreresourcetesting "github.com/juju/juju/core/resource/testing"
	"github.com/juju/juju/core/status"
	domainapplication "github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/resource"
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
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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

	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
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
		CharmService:       s.charmService,
		ResourceService:    s.resourceService,
		HostBaseFn: func() (corebase.Base, error) {
			return corebase.MakeDefaultBase("ubuntu", "22.04"), nil
		},
	}
}

// controllerSnapFixture is deterministic snap-shaped content: the squashfs
// magic followed by repeated bytes.
func controllerSnapFixture() []byte {
	return append([]byte("hsqs"), bytes.Repeat([]byte("snap-content"), 8)...)
}

// writeStagedControllerSnap writes content at the Step 4 snap staging path.
func (s *baseSuite) writeStagedControllerSnap(c *tc.C, dataDir string, content []byte) {
	path := bootstrap.ControllerSnapStagingPath(dataDir)
	c.Assert(os.MkdirAll(filepath.Dir(path), 0o755), tc.ErrorIsNil)
	c.Assert(os.WriteFile(path, content, 0o644), tc.ErrorIsNil)
}

// writeStagedControllerAssertion writes content at the Step 4 assertion
// staging path.
func (s *baseSuite) writeStagedControllerAssertion(c *tc.C, dataDir string, content []byte) {
	path := bootstrap.ControllerSnapAssertStagingPath(dataDir)
	c.Assert(os.MkdirAll(filepath.Dir(path), 0o755), tc.ErrorIsNil)
	c.Assert(os.WriteFile(path, content, 0o644), tc.ErrorIsNil)
}

// expectControllerSnapBundleUpload expects exactly one StoreResource call for
// uuid and verifies the bundle upload claims: the size and fingerprint
// describe the uploaded bytes, the bundle carries the raw snap and, when the
// assertion was staged, the assertion as deterministic members. The uploaded
// fingerprint is the bundle's, never the raw snap's.
func (s *deployerIAASSuite) expectControllerSnapBundleUpload(
	c *tc.C, uuid coreresource.UUID, rawSnap []byte, assertion []byte, hasAssertion bool,
) {
	s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, args resource.StoreResourceArgs) (coreresource.Resource, error) {
			c.Check(args.ResourceUUID, tc.Equals, uuid)
			c.Check(args.RetrievedBy, tc.Equals, "")
			uploaded, err := io.ReadAll(args.Reader)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(args.Size, tc.Equals, int64(len(uploaded)))
			fingerprint, err := charmresource.GenerateFingerprint(bytes.NewReader(uploaded))
			c.Assert(err, tc.ErrorIsNil)
			c.Check(args.Fingerprint.String(), tc.Equals, fingerprint.String())

			reader := tar.NewReader(bytes.NewReader(uploaded))
			header, err := reader.Next()
			c.Assert(err, tc.ErrorIsNil)
			c.Check(header.Name, tc.Equals, bootstrap.ControllerSnapArchive)
			content, err := io.ReadAll(reader)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(content, tc.DeepEquals, rawSnap)
			if hasAssertion {
				header, err := reader.Next()
				c.Assert(err, tc.ErrorIsNil)
				c.Check(header.Name, tc.Equals, bootstrap.ControllerSnapAssertArchive)
				content, err := io.ReadAll(reader)
				c.Assert(err, tc.ErrorIsNil)
				c.Check(content, tc.DeepEquals, assertion)
			}
			_, err = reader.Next()
			c.Check(err, tc.Equals, io.EOF, tc.Commentf("unexpected extra bundle member"))
			return coreresource.Resource{ID: uuid.String()}, nil
		})
}

// expectControllerCharmPersisted expects AddCharm with the identity
// application creation uses.
func (s *deployerIAASSuite) expectControllerCharmPersisted(c *tc.C, revision int) {
	s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, args applicationcharm.AddCharmArgs) (corecharm.ID, []string, error) {
			c.Check(args.ReferenceName, tc.Equals, "juju-controller")
			c.Check(args.Revision, tc.Equals, revision)
			c.Check(args.Source, tc.Equals, corecharm.Local)
			c.Check(args.RequiresSequencing, tc.IsFalse)
			return charmtesting.GenCharmID(c), nil, nil
		})
}

// expectControllerApplicationAbsent expects the application existence check to
// find no application, so the create path proceeds.
func (s *deployerIAASSuite) expectControllerApplicationAbsent() {
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", applicationerrors.ApplicationNotFound)
}

// expectControllerApplicationExists expects the application existence check to
// find the application, so no CreateIAASApplication call may follow.
func (s *deployerIAASSuite) expectControllerApplicationExists() {
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", nil)
}

// expectCreateControllerSnapResource expects the full staging sequence:
// cleanup, staging, and bundle upload. It returns the staged UUID.
func (s *deployerIAASSuite) expectCreateControllerSnapResource(
	c *tc.C, cfg IAASDeployerConfig, rawSnap []byte, assertion []byte, hasAssertion bool,
) coreresource.UUID {
	stagedUUID := coreresourcetesting.GenResourceUUID(c)
	s.resourceService.EXPECT().RemoveUnattachedPendingResources(
		gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
	).Return(nil)
	s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), resource.AddResourcesBeforeApplicationArgs{
		ApplicationName: bootstrap.ControllerApplicationName,
		CharmLocator: applicationcharm.CharmLocator{
			Name:     bootstrap.ControllerCharmName,
			Revision: 0,
			Source:   applicationcharm.LocalSource,
		},
		ResourceDetails: []resource.AddResourceDetails{{
			Name:   controllerSnapResourceName,
			Origin: charmresource.OriginUpload,
		}},
	}).Return([]coreresource.UUID{stagedUUID}, nil)
	s.expectControllerSnapBundleUpload(c, stagedUUID, rawSnap, assertion, hasAssertion)
	return stagedUUID
}

// controllerSnapCharmInfo returns the deployed charm info of the machine
// controller charm at revision 0, the revision a bootstrap supplies.
func (s *deployerIAASSuite) controllerSnapCharmInfo() DeployCharmInfo {
	info := s.controllerCharmInfo()
	info.Origin.Revision = new(0)
	return info
}

// checkNoTemporaryBundles asserts that no temporary bundle file remains under
// the deployer data dir: the bundle is scratch space and the staged
// snap-private material is the only retained source.
func (s *deployerIAASSuite) checkNoTemporaryBundles(c *tc.C, cfg IAASDeployerConfig) {
	entries, err := os.ReadDir(cfg.DataDir)
	c.Assert(err, tc.ErrorIsNil)
	for _, entry := range entries {
		c.Check(strings.HasPrefix(entry.Name(), "jujud-snap-"), tc.IsFalse,
			tc.Commentf("temporary bundle %q remains", entry.Name()))
	}
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationWithControllerSnapResource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A resource-declaring machine controller charm stages one pending
	// resource with the verified bundle and attaches it in the create
	// transaction.
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	s.expectControllerCharmPersisted(c, 0)
	stagedUUID := s.expectCreateControllerSnapResource(c, cfg, fixture, nil, false)

	var gotPending []coreresource.UUID
	gomock.InOrder(
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ string, _ charm.Charm, _ corecharm.Origin,
			args applicationservice.AddApplicationArgs, _ ...applicationservice.AddIAASUnitArg,
		) (coreapplication.UUID, error) {
			gotPending = args.PendingResources
			return coreapplication.UUID("app-uuid"), nil
		}),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotPending, tc.DeepEquals, []coreresource.UUID{stagedUUID})
	s.checkNoTemporaryBundles(c, cfg)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationWithoutControllerSnapResource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A resource-free charm performs exactly the pre-Step-3 sequence and
	// needs no resource services at all (D8).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	cfg.CharmService = nil
	cfg.ResourceService = nil

	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.expectControllerApplicationAbsent()

	var gotPending []coreresource.UUID
	gomock.InOrder(
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, _ string, _ charm.Charm, _ corecharm.Origin,
			args applicationservice.AddApplicationArgs, _ ...applicationservice.AddIAASUnitArg,
		) (coreapplication.UUID, error) {
			gotPending = args.PendingResources
			return coreapplication.UUID("app-uuid"), nil
		}),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotPending, tc.HasLen, 0)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCleansStaleCandidateBeforeStaging(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The pre-stage reconciliation runs between the charm persistence and
	// the staging of this attempt's candidate (C6 ordering).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()

	stagedUUID := coreresourcetesting.GenResourceUUID(c)
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{stagedUUID}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, args resource.StoreResourceArgs) (coreresource.Resource, error) {
				uploaded, err := io.ReadAll(args.Reader)
				c.Assert(err, tc.ErrorIsNil)
				fingerprint, err := charmresource.GenerateFingerprint(bytes.NewReader(uploaded))
				c.Assert(err, tc.ErrorIsNil)
				c.Check(args.Fingerprint.String(), tc.Equals, fingerprint.String())
				return coreresource.Resource{ID: args.ResourceUUID.String()}, nil
			}),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", nil),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
	s.checkNoTemporaryBundles(c, cfg)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationPreStageCleanupFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	cleanupErr := errors.New("cleanup failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(cleanupErr),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, cleanupErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationInvalidCharmResource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An out-of-date charm that still names the raw snap filename fails
	// before any write.
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)

	s.expectControllerCharmMeta(&charm.Meta{
		Name: "controller",
		Resources: map[string]charmresource.Meta{
			controllerSnapResourceName: {
				Name: controllerSnapResourceName,
				Type: charmresource.TypeFile,
				Path: "jujud.snap",
			},
		},
	})

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorMatches,
		`.*controller charm resource "jujud-snap" has filename "jujud.snap", expected "jujud-snap.tar"`)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCharmAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A charm persisted by an earlier attempt is reused: CharmAlreadyExists
	// is success (D7).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).
		Return("", nil, applicationerrors.CharmAlreadyExists)
	stagedUUID := coreresourcetesting.GenResourceUUID(c)
	gomock.InOrder(
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{stagedUUID}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{ID: stagedUUID.String()}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", nil),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationExistingApplicationReconcilesWithoutCreate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An existing controller application is reconciled by removing
	// unattached candidates and exposing; CreateIAASApplication has no
	// expectation on this path, so any call fails the test (D14).
	cfg := s.newConfig(c)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationExists()
	s.resourceService.EXPECT().RemoveUnattachedPendingResources(
		gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
	).Return(nil)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), s.controllerSnapCharmInfo())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationMissingResourceServices(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A resource-declaring charm on a build without the resource services
	// fails closed before writing anything (D9).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	cfg.CharmService = nil
	cfg.ResourceService = nil

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorMatches, "(?s).*no controller resource delivery service.*")
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationStagingFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	stageErr := errors.New("stage failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).Return(nil, stageErr),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, stageErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationStagedSnapMissing(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	path := bootstrap.ControllerSnapStagingPath(cfg.DataDir)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	// The charm is persisted before the staged material is read.
	s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil)
	s.resourceService.EXPECT().RemoveUnattachedPendingResources(
		gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
	).Return(nil)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorMatches,
		`ensuring the controller snap resource: opening staged controller snap "`+path+`".*`)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationInvalidAssertionSource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An assertion source that is not a non-empty regular file fails the
	// bootstrap before anything is staged (amendment D4).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())
	s.writeStagedControllerAssertion(c, cfg.DataDir, nil)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorMatches,
		`ensuring the controller snap resource: staged controller assertion ".*" is empty`)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationWithSignedControllerSnapMaterial(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A signed bootstrap stages the assertion too, and the uploaded bundle
	// carries both members.
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	assertion := []byte("assertion-material")
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)
	s.writeStagedControllerAssertion(c, cfg.DataDir, assertion)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	s.expectControllerCharmPersisted(c, 0)
	s.expectCreateControllerSnapResource(c, cfg, fixture, assertion, true)

	gomock.InOrder(
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", nil),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
	s.checkNoTemporaryBundles(c, cfg)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationUploadFailsCompensates(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	uploadErr := errors.New("upload failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, uploadErr),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, uploadErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCreateFailsCompensates(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	createErr := errors.New("create failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", createErr),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, createErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCreateCancelledCompensatesWithLiveContext(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A cancelled caller context must not cancel the compensation (D12):
	// the cleanup receives a live context.
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(gomock.Any(),
			bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).DoAndReturn(func(ctx context.Context, _ string, _ []string) error {
			c.Check(ctx.Err(), tc.IsNil)
			return nil
		}),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", context.Canceled),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(gomock.Any(),
			bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).DoAndReturn(func(ctx context.Context, _ string, _ []string) error {
			c.Check(ctx.Err(), tc.IsNil)
			return nil
		}),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(ctx, info)
	c.Assert(err, tc.ErrorIs, context.Canceled)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCreateLosesRaceCompensates(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A lost create race is a compensated replay: this attempt's candidate
	// is removed attachment-safely, then exposure completes (D15).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", applicationerrors.ApplicationAlreadyExists),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
	)
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationCleanupFailureIsJoined(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	uploadErr := errors.New("upload failed")
	cleanupErr := errors.New("cleanup failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, uploadErr),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(cleanupErr),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorIs, uploadErr)
	c.Assert(err, tc.ErrorIs, cleanupErr)
	c.Assert(err, tc.ErrorMatches,
		`(?s).*uploading resource "jujud-snap".*removing unattached controller snap resource.*`)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationApplicationCheckFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)

	checkErr := errors.New("lookup failed")
	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), bootstrap.ControllerApplicationName).
		Return("", checkErr)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), s.controllerSnapCharmInfo())
	c.Assert(err, tc.ErrorIs, checkErr)
	c.Assert(err, tc.ErrorMatches, "checking for the controller application: .*")
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationExistingResourceFreeApplicationExposesWithoutCreate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An existing controller application with a resource-free charm is
	// completed by exposure alone; no resource service is required (D8,
	// D14).
	cfg := s.newConfig(c)
	cfg.CharmService = nil
	cfg.ResourceService = nil

	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	s.expectControllerApplicationExists()
	s.expectControllerApplicationExposure()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), s.controllerSnapCharmInfo())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationExistingApplicationReconcileFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)

	cleanupErr := errors.New("cleanup failed")
	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationExists()
	s.resourceService.EXPECT().RemoveUnattachedPendingResources(
		gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
	).Return(cleanupErr)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), s.controllerSnapCharmInfo())
	c.Assert(err, tc.ErrorIs, cleanupErr)
	c.Assert(err, tc.ErrorMatches,
		`ensuring the controller snap resource: removing unattached controller snap resource: .*`)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationExistingApplicationMissingResourceServices(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// An existing application with a resource-declaring charm still needs
	// the removal to reconcile candidates, so missing services fail closed
	// before any write (D9, D14).
	cfg := s.newConfig(c)
	cfg.CharmService = nil
	cfg.ResourceService = nil

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationExists()

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), s.controllerSnapCharmInfo())
	c.Assert(err, tc.ErrorMatches, "(?s).*no controller resource delivery service.*")
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationRaceCleanupFailureIsJoined(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	cleanupErr := errors.New("cleanup failed")
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(nil),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", applicationerrors.ApplicationAlreadyExists),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(
			gomock.Any(), bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).Return(cleanupErr),
	)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(c.Context(), info)
	c.Assert(err, tc.ErrorMatches,
		`(?s).*controller application "controller" was created concurrently.*removing unattached controller snap resource.*`)
	c.Assert(err, tc.ErrorIs, cleanupErr)
}

func (s *deployerIAASSuite) TestEnsureControllerApplicationRaceWithCancelledContextCompensatesWithLiveContext(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A cancelled caller context must not cancel the race-path
	// compensation (D12, D15).
	info := s.controllerSnapCharmInfo()
	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	s.expectControllerApplicationAbsent()
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	gomock.InOrder(
		s.charmService.EXPECT().AddCharm(gomock.Any(), gomock.Any()).Return(charmtesting.GenCharmID(c), nil, nil),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(gomock.Any(),
			bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).DoAndReturn(func(ctx context.Context, _ string, _ []string) error {
			c.Check(ctx.Err(), tc.IsNil)
			return nil
		}),
		s.resourceService.EXPECT().AddResourcesBeforeApplication(gomock.Any(), gomock.Any()).
			Return([]coreresource.UUID{coreresourcetesting.GenResourceUUID(c)}, nil),
		s.resourceService.EXPECT().StoreResource(gomock.Any(), gomock.Any()).Return(coreresource.Resource{}, nil),
		s.iaasApplicationService.EXPECT().CreateIAASApplication(
			gomock.Any(), bootstrap.ControllerApplicationName, s.charm, *info.Origin, gomock.Any(), gomock.Any(),
		).Return("", applicationerrors.ApplicationAlreadyExists),
		s.resourceService.EXPECT().RemoveUnattachedPendingResources(gomock.Any(),
			bootstrap.ControllerApplicationName, []string{controllerSnapResourceName},
		).DoAndReturn(func(ctx context.Context, _ string, _ []string) error {
			c.Check(ctx.Err(), tc.IsNil)
			return nil
		}),
	)
	s.applicationService.EXPECT().IsApplicationExposed(gomock.Any(), bootstrap.ControllerApplicationName).
		Return(false, context.Canceled)

	deployer, err := NewIAASDeployer(cfg)
	c.Assert(err, tc.ErrorIsNil)
	err = deployer.EnsureControllerApplication(ctx, info)
	c.Assert(err, tc.ErrorIs, context.Canceled)
}

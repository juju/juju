// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/arch"
	"github.com/juju/juju/core/assumes"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	coreconstraints "github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/devices"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/instance"
	coremachine "github.com/juju/juju/core/machine"
	machinetesting "github.com/juju/juju/core/machine/testing"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	"github.com/juju/juju/core/resource"
	resourcetesting "github.com/juju/juju/core/resource/testing"
	"github.com/juju/juju/core/semversion"
	corestatus "github.com/juju/juju/core/status"
	corestorage "github.com/juju/juju/core/storage"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/application/internal"
	storageservice "github.com/juju/juju/domain/application/service/storage"
	"github.com/juju/juju/domain/constraints"
	"github.com/juju/juju/domain/deployment"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	modelerrors "github.com/juju/juju/domain/model/errors"
	domainnetwork "github.com/juju/juju/domain/network"
	"github.com/juju/juju/domain/status"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type providerServiceSuite struct {
	baseSuite
}

func TestProviderServiceSuite(t *testing.T) {
	tc.Run(t, &providerServiceSuite{})
}

func (s *providerServiceSuite) TestCreateCAASApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	now := new(s.clock.Now())
	us := []application.AddCAASUnitArg{{
		AddUnitArg: application.AddUnitArg{
			UnitUUID:    tc.Must(c, coreunit.NewUUID),
			NetNodeUUID: tc.Must(c, domainnetwork.NewNetNodeUUID),
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status: status.UnitAgentStatusAllocating,
					Since:  now,
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusWaiting,
					Message: corestatus.MessageInstallingAgent,
					Since:   now,
				},
			},
			Constraints: constraints.Constraints{
				Arch:     new(arch.ARM64),
				CpuCores: new(uint64(4)),
			},
		},
	}}
	ch := applicationcharm.Charm{
		Metadata: applicationcharm.Metadata{
			Name:  "ubuntu",
			RunAs: "default",
			Resources: map[string]applicationcharm.Resource{
				"foo": {Name: "foo", Type: applicationcharm.ResourceTypeFile},
				"bar": {Name: "bar", Type: applicationcharm.ResourceTypeContainerImage},
				"baz": {Name: "baz", Type: applicationcharm.ResourceTypeFile},
			},
		},
		Manifest:        s.minimalManifest(),
		ReferenceName:   "ubuntu",
		Source:          applicationcharm.CharmHubSource,
		Revision:        42,
		Architecture:    architecture.ARM64,
		ObjectStoreUUID: objectStoreUUID,
	}
	platform := deployment.Platform{
		Channel:      "24.04",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}

	app := application.AddCAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Charm: ch,
			CharmDownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "foo",
				DownloadURL:        "https://example.com/foo",
				DownloadSize:       42,
			},
			Platform: platform,
			Resources: []application.AddApplicationResourceArg{
				{
					Name:   "foo",
					Origin: charmresource.OriginUpload,
				},
				{
					Name:     "bar",
					Revision: new(42),
					Origin:   charmresource.OriginStore,
				},
				{
					Name: "baz",
					// It is ok to not have revision with origin store in case of
					// local charms
					Revision: nil,
					Origin:   charmresource.OriginStore,
				},
			},
			EndpointBindings: map[string]network.SpaceName{
				"":         "default",
				"provider": "beta",
			},
			Constraints: constraints.Constraints{
				Arch: new("arm64"),
			},
		},
		Scale: 1,
	}

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{
		Arch:     new(arch.ARM64),
		CpuCores: new(uint64(4)),
	}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("arch=arm64 cores=4"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
	}).Return(nil)

	var receivedArgs []application.AddCAASUnitArg
	s.state.EXPECT().CreateCAASApplication(gomock.Any(), "ubuntu", gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, a application.AddCAASApplicationArg, args []application.AddCAASUnitArg) (coreapplication.UUID, error) {
		c.Assert(a, tc.DeepEquals, app)
		receivedArgs = args
		return id, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
		Resources: map[string]charmresource.Meta{
			"foo": {Name: "foo", Type: charmresource.TypeFile},
			"bar": {Name: "bar", Type: charmresource.TypeContainerImage},
			"baz": {Name: "baz", Type: charmresource.TypeFile},
		},
	}).MinTimes(1)

	_, err := s.service.CreateCAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		ResolvedResources: ResolvedResources{
			{
				Name:   "foo",
				Origin: charmresource.OriginUpload,
			},
			{
				Name:     "bar",
				Revision: new(42),
				Origin:   charmresource.OriginStore,
			},
			{
				Name:     "baz",
				Revision: nil,
				Origin:   charmresource.OriginStore,
			},
		},
		EndpointBindings: map[string]network.SpaceName{
			"":         "default",
			"provider": "beta",
		},
	}, AddUnitArg{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(receivedArgs, createAddCAASUnitArgsChecker(), us)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithApplicationStatus(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	now := new(s.clock.Now())
	status := &status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "active",
		Data:    []byte(`{"active":true}`),
		Since:   now,
	}

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)

	var receivedArgs application.AddIAASApplicationArg
	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, appArgs application.AddIAASApplicationArg, _ []application.AddIAASUnitArg) (coreapplication.UUID, []coremachine.Name, error) {
		receivedArgs = appArgs
		return id, nil, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		ApplicationStatus: &corestatus.StatusInfo{
			Status:  corestatus.Active,
			Message: "active",
			Data:    map[string]any{"active": true},
			Since:   now,
		},
		Constraints: coreconstraints.MustParse("arch=arm64"),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(receivedArgs.Status, tc.DeepEquals, status)
}

func (s *providerServiceSuite) TestCreateIAASApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	ch := applicationcharm.Charm{
		Metadata: applicationcharm.Metadata{
			Name:  "ubuntu",
			RunAs: "default",
		},
		Manifest:        s.minimalManifest(),
		ReferenceName:   "ubuntu",
		Source:          applicationcharm.CharmHubSource,
		Revision:        42,
		Architecture:    architecture.ARM64,
		ObjectStoreUUID: objectStoreUUID,
	}
	platform := deployment.Platform{
		Channel:      "24.04",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}

	app := application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Charm: ch,
			CharmDownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "foo",
				DownloadURL:        "https://example.com/foo",
				DownloadSize:       42,
			},
			Platform: platform,
			Constraints: constraints.Constraints{
				CpuCores: new(uint64(4)),
				Arch:     new("arm64"),
			},
		},
	}

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{
		Arch:     new(arch.ARM64),
		CpuPower: new(uint64(75)),
	}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
		Placement: "zone=default",
	}).Return(nil)

	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", app, gomock.Any()).Return(id, nil, nil)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		Constraints:          coreconstraints.MustParse("cores=4"),
	}, AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: &instance.Placement{
				Scope:     instance.ModelScope,
				Directive: "zone=default",
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestCreateIAASApplicationUnitlessCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{
		Arch: new(arch.AMD64),
	}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)

	// A unitless-only charm is deployed without units, so no unit args may
	// reach state and no instances are prechecked.
	var receivedUnits []application.AddIAASUnitArg
	s.state.EXPECT().CreateIAASApplication(
		gomock.Any(), "unitless", gomock.Any(), gomock.Any(),
	).DoAndReturn(func(
		_ context.Context, _ string, _ application.AddIAASApplicationArg, units []application.AddIAASUnitArg,
	) (coreapplication.UUID, []coremachine.Name, error) {
		receivedUnits = units
		return id, nil, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "unitless",
		Unitless: true,
		Assumes:  virtualCharmAssumes(),
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "unitless", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "unitless",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "unitless",
			DownloadURL:        "https://example.com/unitless",
			DownloadSize:       42,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(receivedUnits, tc.HasLen, 0)
}

func (s *providerServiceSuite) TestCreateIAASApplicationUnitlessCharmWithUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "unitless",
		Unitless: true,
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	})

	_, err := s.service.CreateIAASApplication(c.Context(), "unitless", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "unitless",
	}, AddIAASUnitArg{})
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitlessApplicationWithUnitsNotSupported)
	c.Check(err, tc.ErrorMatches, "preparing application args: validating create application args: unitless application must be deployed without units")
}

func (s *providerServiceSuite) TestCreateCAASApplicationUnitlessCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{
		Arch: new(arch.AMD64),
	}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)

	// A unitless-only charm is deployed without units, so no unit args and a
	// scale of zero may reach state.
	var receivedUnits []application.AddCAASUnitArg
	s.state.EXPECT().CreateCAASApplication(
		gomock.Any(), "unitless", gomock.Any(), gomock.Any(),
	).DoAndReturn(func(
		_ context.Context, _ string, arg application.AddCAASApplicationArg, units []application.AddCAASUnitArg,
	) (coreapplication.UUID, error) {
		c.Check(arg.Scale, tc.Equals, 0)
		receivedUnits = units
		return id, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "unitless",
		Unitless: true,
		Assumes:  virtualCharmAssumes(),
	}).MinTimes(1)

	_, err := s.service.CreateCAASApplication(c.Context(), "unitless", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "unitless",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "unitless",
			DownloadURL:        "https://example.com/unitless",
			DownloadSize:       42,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(receivedUnits, tc.HasLen, 0)
}

func (s *providerServiceSuite) TestCreateCAASApplicationUnitlessCharmWithUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "unitless",
		Unitless: true,
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	})

	_, err := s.service.CreateCAASApplication(c.Context(), "unitless", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "unitless",
	}, AddUnitArg{})
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitlessApplicationWithUnitsNotSupported)
	c.Check(err, tc.ErrorMatches, "preparing CAAS application args: validating create application args: unitless application must be deployed without units")
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithConfig(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	option := make(map[string]applicationcharm.Option)
	option["foo"] = applicationcharm.Option{
		Type:        "int",
		Description: "foo option",
		Default:     0,
	}
	ch := applicationcharm.Charm{
		Metadata: applicationcharm.Metadata{
			Name:  "ubuntu",
			RunAs: "default",
		},
		Manifest:        s.minimalManifest(),
		ReferenceName:   "ubuntu",
		Source:          applicationcharm.CharmHubSource,
		Revision:        42,
		Architecture:    architecture.ARM64,
		ObjectStoreUUID: objectStoreUUID,
		Config: applicationcharm.Config{
			Options: option,
		},
	}
	platform := deployment.Platform{
		Channel:      "24.04",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}

	app := application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Charm: ch,
			CharmDownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "foo",
				DownloadURL:        "https://example.com/foo",
				DownloadSize:       42,
			},
			Platform: platform,
			Constraints: constraints.Constraints{
				CpuCores: new(uint64(4)),
				CpuPower: new(uint64(75)),
				Arch:     new("arm64"),
			},
			Config: map[string]application.AddApplicationConfig{
				"foo": {
					Value: "3",
					Type:  applicationcharm.OptionInt,
				},
			},
		},
	}

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
		Placement: "zone=default",
	}).Return(nil)

	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", app, gomock.Any()).Return(id, nil, nil)
	options := make(map[string]internalcharm.Option)
	options["foo"] = internalcharm.Option{
		Type:        "int",
		Description: "foo option",
		Default:     0,
	}
	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{
		Options: options,
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).MinTimes(1)
	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		Constraints:          coreconstraints.MustParse("arch=arm64 cores=4 cpu-power=75"),
		ApplicationConfig: internalcharm.Config{
			"foo": "3",
		},
	}, AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: &instance.Placement{
				Scope:     instance.ModelScope,
				Directive: "zone=default",
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestCreateIAASApplicationMachineScope(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
	machineUUID := tc.Must(c, coremachine.NewUUID)
	machineNetNodeUUID := tc.Must(c, domainnetwork.NewNetNodeUUID)

	ch := applicationcharm.Charm{
		Metadata: applicationcharm.Metadata{
			Name:  "ubuntu",
			RunAs: "default",
		},
		Manifest:        s.minimalManifest(),
		ReferenceName:   "ubuntu",
		Source:          applicationcharm.CharmHubSource,
		Revision:        42,
		Architecture:    architecture.ARM64,
		ObjectStoreUUID: objectStoreUUID,
	}
	platform := deployment.Platform{
		Channel:      "24.04",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}

	app := application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Charm: ch,
			CharmDownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "foo",
				DownloadURL:        "https://example.com/foo",
				DownloadSize:       42,
			},
			Platform: platform,
			Constraints: constraints.Constraints{
				CpuCores: new(uint64(4)),
				CpuPower: new(uint64(75)),
				Arch:     new("arm64"),
			},
		},
	}

	s.state.EXPECT().GetMachineUUIDAndNetNodeForName(gomock.Any(), "0").Return(
		machineUUID, machineNetNodeUUID, nil,
	)

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
	}).Return(nil)

	var recievedUnitArgs []application.AddIAASUnitArg
	s.state.EXPECT().CreateIAASApplication(
		gomock.Any(), "ubuntu", app, gomock.Any(),
	).DoAndReturn(func(_ context.Context,
		_ string,
		_ application.AddIAASApplicationArg,
		args []application.AddIAASUnitArg,
	) (coreapplication.UUID, []coremachine.Name, error) {
		recievedUnitArgs = args
		return id, nil, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		Constraints:          coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
	}, AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: &instance.Placement{
				Scope:     instance.MachineScope,
				Directive: "0",
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(recievedUnitArgs, tc.HasLen, 1)
	c.Check(recievedUnitArgs[0].MachineNetNodeUUID, tc.Equals, machineNetNodeUUID)
	c.Check(recievedUnitArgs[0].MachineUUID, tc.Equals, machineUUID)
}

// func (s *providerServiceSuite) TestCreateIAASApplicationWithDefaultStorage(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
//	blockDeviceStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//	filesystemStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "ubuntu",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"foo-data": {
//					Name:        "foo-data",
//					Type:        applicationcharm.StorageBlock,
//					CountMin:    2,
//					CountMax:    -1,
//					MinimumSize: 2048,
//				},
//				"bar-data": {
//					Name:        "bar-data",
//					Type:        applicationcharm.StorageFilesystem,
//					CountMin:    1,
//					CountMax:    1,
//					MinimumSize: 4096,
//				},
//			},
//		},
//		Manifest:        s.minimalManifest(),
//		ReferenceName:   "ubuntu",
//		Source:          applicationcharm.CharmHubSource,
//		Revision:        42,
//		Architecture:    architecture.ARM64,
//		ObjectStoreUUID: objectStoreUUID,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.ARM64,
//	}
//
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{{
//				Name:     "foo-data",
//				Count:    2,
//				Size:     2048,
//				PoolUUID: blockDeviceStoragePoolUUID,
//			}, {
//				Name:     "bar-data",
//				Count:    1,
//				Size:     4096,
//				PoolUUID: filesystemStoragePoolUUID,
//			}},
//		},
//	}
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{
//			BlockdevicePoolUUID: &blockDeviceStoragePoolUUID,
//			FilesystemPoolUUID:  &filesystemStoragePoolUUID,
//		}, nil,
//	)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//		Placement: "zone=default",
//	}).Return(nil)
//
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, a application.AddIAASApplicationArg, _ []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(
//			`_.BaseAddApplicationArg.StorageDirectives`,
//			tc.UnorderedMatch[[]domainstorage.DirectiveArg](tc.DeepEquals),
//			tc.ExpectedValue,
//		)
//		c.Assert(a, mc, app)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{
//		Bases: []charm.Base{
//			{
//				Name: "ubuntu",
//				Channel: charm.Channel{
//					Risk: charm.Stable,
//				},
//				Architectures: []string{"amd64"},
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "ubuntu",
//		Storage: map[string]charm.Storage{
//			"foo-data": {
//				Name:        "foo-data",
//				Type:        charm.StorageBlock,
//				CountMin:    2,
//				CountMax:    -1,
//				MinimumSize: 2048,
//			},
//			"bar-data": {
//				Name:        "bar-data",
//				Type:        charm.StorageFilesystem,
//				CountMin:    1,
//				CountMax:    1,
//				MinimumSize: 4096,
//			},
//		},
//	}).MinTimes(1)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "ubuntu",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		CharmObjectStoreUUID: objectStoreUUID,
//		Constraints:          coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
//	}, AddIAASUnitArg{
//		AddUnitArg: AddUnitArg{},
//	})
//	c.Assert(err, tc.ErrorIsNil)
// }
//
// func (s *providerServiceSuite) TestCreateIAASApplicationWithExplicitStorage(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
//	blockDeviceStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//	filesystemStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "ubuntu",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"foo-data": {
//					Name:        "foo-data",
//					Type:        applicationcharm.StorageBlock,
//					CountMin:    2,
//					CountMax:    -1,
//					MinimumSize: 2048,
//				},
//				"bar-data": {
//					Name:        "bar-data",
//					Type:        applicationcharm.StorageFilesystem,
//					CountMin:    1,
//					CountMax:    1,
//					MinimumSize: 4096,
//				},
//			},
//		},
//		Manifest:        s.minimalManifest(),
//		ReferenceName:   "ubuntu",
//		Source:          applicationcharm.CharmHubSource,
//		Revision:        42,
//		Architecture:    architecture.ARM64,
//		ObjectStoreUUID: objectStoreUUID,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.ARM64,
//	}
//
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{{
//				Name:     "foo-data",
//				Count:    2,
//				PoolUUID: blockDeviceStoragePoolUUID,
//				Size:     2048,
//			}, {
//				Name:     "bar-data",
//				Count:    1,
//				PoolUUID: filesystemStoragePoolUUID,
//				Size:     4096,
//			}},
//		},
//	}
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{
//			FilesystemPoolUUID: &filesystemStoragePoolUUID,
//		}, nil,
//	)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//		Placement: "zone=default",
//	}).Return(nil)
//
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, a application.AddIAASApplicationArg, _ []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(
//			`_.BaseAddApplicationArg.StorageDirectives`,
//			tc.UnorderedMatch[[]domainstorage.DirectiveArg](tc.DeepEquals),
//			tc.ExpectedValue,
//		)
//		c.Assert(a, mc, app)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{
//		Bases: []charm.Base{
//			{
//				Name: "ubuntu",
//				Channel: charm.Channel{
//					Risk: charm.Stable,
//				},
//				Architectures: []string{"amd64"},
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "ubuntu",
//		Storage: map[string]charm.Storage{
//			"foo-data": {
//				Name:        "foo-data",
//				Type:        charm.StorageBlock,
//				CountMin:    2,
//				CountMax:    -1,
//				MinimumSize: 2048,
//			},
//			"bar-data": {
//				Name:        "bar-data",
//				Type:        charm.StorageFilesystem,
//				CountMin:    1,
//				CountMax:    1,
//				MinimumSize: 4096,
//			},
//		},
//	}).MinTimes(1)
//
//	s.storageValidator.EXPECT().CheckPoolSupportsCharmStorage(
//		gomock.Any(), blockDeviceStoragePoolUUID, charm.StorageBlock).Return(true, nil)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "ubuntu",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		CharmObjectStoreUUID: objectStoreUUID,
//		Constraints:          coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
//		StorageDirectiveOverrides: map[string]ApplicationStorageDirectiveOverride{
//			"foo-data": {
//				PoolUUID: &blockDeviceStoragePoolUUID,
//			},
//		},
//	}, AddIAASUnitArg{
//		AddUnitArg: AddUnitArg{
//			Placement: &instance.Placement{
//				Scope:     instance.ModelScope,
//				Directive: "zone=default",
//			},
//		},
//	})
//	c.Assert(err, tc.ErrorIsNil)
// }

func (s *providerServiceSuite) TestCreateIAASApplicationPrecheckFailure(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
	preCheckError := errors.New("precheck failure error")

	s.state.EXPECT().GetMachineUUIDAndNetNodeForName(gomock.Any(), "0").Return(
		machinetesting.GenUUID(c), tc.Must(c, domainnetwork.NewNetNodeUUID), nil,
	)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
	}).Return(preCheckError)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"arm64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		Constraints:          coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
	}, AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: &instance.Placement{
				Scope:     instance.MachineScope,
				Directive: "0",
			},
		},
	})
	c.Assert(err, tc.ErrorIs, preCheckError)
}

func (s *providerServiceSuite) TestCreateIAASApplicationPendingResources(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	ch := applicationcharm.Charm{
		Metadata: applicationcharm.Metadata{
			Name:  "ubuntu",
			RunAs: "default",
			Resources: map[string]applicationcharm.Resource{
				"foo": {Name: "foo", Type: applicationcharm.ResourceTypeFile},
			},
		},
		Manifest:        s.minimalManifest(),
		ReferenceName:   "ubuntu",
		Source:          applicationcharm.CharmHubSource,
		Revision:        42,
		Architecture:    architecture.ARM64,
		ObjectStoreUUID: objectStoreUUID,
	}
	platform := deployment.Platform{
		Channel:      "24.04",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}

	resourceUUID := resourcetesting.GenResourceUUID(c)
	app := application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Charm: ch,
			CharmDownloadInfo: &applicationcharm.DownloadInfo{
				Provenance:         applicationcharm.ProvenanceDownload,
				CharmhubIdentifier: "foo",
				DownloadURL:        "https://example.com/foo",
				DownloadSize:       42,
			},
			Platform:         platform,
			PendingResources: []resource.UUID{resourceUUID},
			Constraints: constraints.Constraints{
				CpuCores: new(uint64(4)),
				CpuPower: new(uint64(75)),
				Arch:     new("arm64"),
			},
		},
	}

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(coreconstraints.NewValidator(), nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
	}).Return(nil)

	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "ubuntu", gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, a application.AddIAASApplicationArg, _ []application.AddIAASUnitArg) (coreapplication.UUID, []coremachine.Name, error) {
		c.Assert(a, tc.DeepEquals, app)
		return id, nil, nil
	})

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{
			{
				Name: "ubuntu",
				Channel: internalcharm.Channel{
					Risk: internalcharm.Stable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
		Resources: map[string]charmresource.Meta{
			"foo": {Name: "foo", Type: charmresource.TypeFile},
		},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		CharmObjectStoreUUID: objectStoreUUID,
		PendingResources:     []resource.UUID{resourceUUID},
		Constraints:          coreconstraints.MustParse("cores=4 cpu-power=75 arch=arm64"),
	}, AddIAASUnitArg{})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidApplicationName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.CreateIAASApplication(c.Context(), "666", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNameNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidCharmName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "666",
	}).AnyTimes()

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "ubuntu",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidReferenceName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "ubuntu",
	}).AnyTimes()
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{}},
	}).AnyTimes()

	_, err := s.service.CreateIAASApplication(c.Context(), "ubuntu", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "666",
		DownloadInfo: &applicationcharm.DownloadInfo{
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithNoCharmName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{}).AnyTimes()

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
	}, AddApplicationArgs{})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithNoApplicationOrCharmName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{}).AnyTimes()

	_, err := s.service.CreateIAASApplication(c.Context(), "", s.charm, corecharm.Origin{
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	}, AddApplicationArgs{})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNameNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithNoMeta(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(nil).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	}, AddApplicationArgs{})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmMetadataNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithNoArchitecture(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo"}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{}},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.Platform{Channel: "24.04", OS: "ubuntu"},
	}, AddApplicationArgs{
		ReferenceName: "foo",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmOriginNotValid)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourcesNotAllResourcesResolved(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo", Resources: map[string]charmresource.Meta{
		"not-resolved": {Name: "not-resolved"},
	}}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"arm64"},
		}},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.Local,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	},
		AddApplicationArgs{
			ReferenceName:     "foo",
			ResolvedResources: nil,
			Constraints:       coreconstraints.MustParse("arch=arm64"),
		})
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)
	c.Assert(err, tc.ErrorMatches,
		".*create application: charm has resources which have not provided: invalid resource args")
}

// TestCreateApplicationWithInvalidResourceBothTypes tests that resolved resources and
// pending resources are mutually exclusive.
func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourceBothTypes(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo", Resources: map[string]charmresource.Meta{
		"not-resolved": {Name: "not-resolved"},
	}}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"amd64"},
		}},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm,
		corecharm.Origin{
			Source:   corecharm.Local,
			Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		},
		AddApplicationArgs{
			ReferenceName:     "foo",
			ResolvedResources: ResolvedResources{ResolvedResource{Name: "testme"}},
			PendingResources:  []resource.UUID{resourcetesting.GenResourceUUID(c)},
		})
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)
	// There are many places where InvalidResourceArgs are returned,
	// verify we have the expected one.
	c.Assert(err, tc.ErrorMatches,
		".*create application: cannot have both pending and resolved resources: invalid resource args")
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourcesMoreResolvedThanCharmResources(c *tc.C) {
	resources := ResolvedResources{
		{
			Name:     "not-in-charm",
			Origin:   charmresource.OriginStore,
			Revision: new(42),
		},
	}
	s.testCreateIAASApplicationWithInvalidResource(c, resources)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourcesUploadWithRevision(c *tc.C) {
	resources := ResolvedResources{
		{
			Name:     "Upload-revision",
			Origin:   charmresource.OriginUpload,
			Revision: new(42),
		},
	}
	s.testCreateIAASApplicationWithInvalidResource(c, resources)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourcesNoName(c *tc.C) {
	resources := ResolvedResources{
		{
			Origin:   charmresource.OriginStore,
			Revision: new(42),
		},
	}
	s.testCreateIAASApplicationWithInvalidResource(c, resources)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidResourcesInvalidOrigin(c *tc.C) {
	resources := ResolvedResources{
		{
			Name:   "invalid-origin",
			Origin: 42,
		},
	}
	s.testCreateIAASApplicationWithInvalidResource(c, resources)
}

func (s *providerServiceSuite) testCreateIAASApplicationWithInvalidResource(c *tc.C, resources ResolvedResources) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo"}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"amd64"},
		}},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.Local,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	},
		AddApplicationArgs{
			ReferenceName:     "foo",
			ResolvedResources: resources,
		})
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidApplicationConfigMissingOption(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo"}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"amd64"},
		}},
	}).MinTimes(1)
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{
		Options: map[string]internalcharm.Option{
			"foo": {
				Type:        "string",
				Description: "a foo",
				Default:     "bar",
			},
			"bar": {
				Type:        "string",
				Description: "a bar",
				Default:     "baz",
			},
		},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.Local,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	},
		AddApplicationArgs{
			ReferenceName: "foo",
			ApplicationConfig: internalcharm.Config{
				"foo": "bar",
				"baz": "qux",
			},
		})
	c.Assert(err, tc.ErrorMatches, `.*validating application config: unknown option "baz"`)
}

func (s *providerServiceSuite) TestCreateIAASApplicationWithInvalidApplicationConfigWrongType(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{Name: "foo"}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"amd64"},
		}},
	}).MinTimes(1)
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{
		Options: map[string]internalcharm.Option{
			"foo": {
				Type:        "int",
				Description: "a foo",
				Default:     "bar",
			},
			"bar": {
				Type:        "string",
				Description: "a bar",
				Default:     "baz",
			},
		},
	}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.Local,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	},
		AddApplicationArgs{
			ReferenceName: "foo",
			ApplicationConfig: internalcharm.Config{
				"foo": "bar",
			},
		})
	c.Assert(err, tc.ErrorMatches, `.*validating application config: option "foo" expected int, got "bar"`)
}

func (s *providerServiceSuite) TestCreateIAASApplicationError(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	id := tc.Must(c, coreapplication.NewUUID)

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)

	rErr := errors.New("boom")
	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), []application.AddIAASUnitArg{}).Return(id, nil, rErr)

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)
	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
	}, AddApplicationArgs{
		ReferenceName: "foo",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		Constraints: coreconstraints.MustParse("arch=arm64"),
	})
	c.Check(err, tc.ErrorIs, rErr)
	c.Assert(err, tc.ErrorMatches, `creating application "foo": boom`)
}

// func (s *providerServiceSuite) TestCreateIAASApplicationWithStorageBlock(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//	blockDeviceStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//
//	now := new(s.clock.Now())
//	us := []application.AddIAASUnitArg{{
//		AddUnitArg: application.AddUnitArg{
//			NetNodeUUID: tc.Must(c, domainnetwork.NewNetNodeUUID),
//			UnitStatusArg: application.UnitStatusArg{
//				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
//					Status: status.UnitAgentStatusAllocating,
//					Since:  now,
//				},
//				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
//					Status:  status.WorkloadStatusWaiting,
//					Message: "waiting for machine",
//					Since:   now,
//				},
//			},
//			CreateUnitStorageArg: application.CreateUnitStorageArg{
//				StorageDirectives: []domainstorage.DirectiveArg{
//					{
//						Count:    1,
//						Name:     "data",
//						Size:     10,
//						PoolUUID: blockDeviceStoragePoolUUID,
//					},
//				},
//				StorageInstances: []application.CreateUnitStorageInstanceArg{
//					{
//						Name: "data",
//					},
//				},
//				NewStorageToAttach: []application.CreateStorageAttachmentArg{
//					{},
//				},
//				StorageToOwn: []storage.StorageInstanceUUID{""},
//			},
//		},
//		Platform: deployment.Platform{
//			OSType:  deployment.Ubuntu,
//			Channel: "24.04",
//		},
//	}}
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "foo",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"data": {
//					Name:        "data",
//					Type:        applicationcharm.StorageBlock,
//					Shared:      false,
//					CountMin:    1,
//					CountMax:    2,
//					MinimumSize: 10,
//				},
//			},
//		},
//		Manifest:      s.minimalManifest(),
//		ReferenceName: "foo",
//		Source:        applicationcharm.LocalSource,
//		Revision:      42,
//		Architecture:  architecture.AMD64,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.AMD64,
//	}
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{
//				{
//					Name:     "data",
//					Count:    1,
//					Size:     10,
//					PoolUUID: blockDeviceStoragePoolUUID,
//				},
//			},
//		},
//	}
//
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//	}).Return(nil)
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{}, nil,
//	)
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, n string, a application.AddIAASApplicationArg, u []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		c.Assert(a, tc.DeepEquals, app)
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(`_[_].AddUnitArg.CreateUnitStorageArg`,
//			s.createUnitStorageArgChecker(), tc.ExpectedValue)
//		c.Assert(u, mc, us)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "foo",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name:        "data",
//				Type:        charm.StorageBlock,
//				Shared:      false,
//				CountMin:    1,
//				CountMax:    2,
//				MinimumSize: 10,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Stable},
//		Architectures: []string{"amd64"},
//	}}}).MinTimes(1)
//
//	s.storageValidator.EXPECT().CheckPoolSupportsCharmStorage(
//		gomock.Any(), blockDeviceStoragePoolUUID, charm.StorageBlock).Return(true, nil)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Source:   corecharm.Local,
//		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		StorageDirectiveOverrides: map[string]ApplicationStorageDirectiveOverride{
//			"data": {
//				PoolUUID: &blockDeviceStoragePoolUUID,
//			},
//		},
//	}, AddIAASUnitArg{})
//	c.Assert(err, tc.ErrorIsNil)
// }

// TODO (tlm): Add a case where a default block and or file system source cannot
// be supplied. What happens then?
// func (s *providerServiceSuite) TestCreateIAASApplicationWithStorageBlockDefaultSource(c *tc.C) {
//	defer s.setupMocks(c).Finish()

//	id := tc.Must(c, coreapplication.NewUUID)
//	blockDeviceStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//	filesystemStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)

//	now := new(s.clock.Now())
//	us := []application.AddIAASUnitArg{{
//		AddUnitArg: application.AddUnitArg{
//			NetNodeUUID: tc.Must(c, domainnetwork.NewNetNodeUUID),
//			UnitStatusArg: application.UnitStatusArg{
//				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
//					Status: status.UnitAgentStatusAllocating,
//					Since:  now,
//				},
//				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
//					Status:  status.WorkloadStatusWaiting,
//					Message: corestatus.MessageWaitForMachine,
//					Since:   now,
//				},
//			},
//			CreateUnitStorageArg: application.CreateUnitStorageArg{
//				StorageDirectives: []domainstorage.DirectiveArg{
//					{
//						Name:     "data",
//						Count:    3,
//						Size:     10,
//						PoolUUID: blockDeviceStoragePoolUUID,
//					},
//				},
//				StorageInstances: []application.CreateUnitStorageInstanceArg{
//					{
//						Name: "data",
//					},
//					{
//						Name: "data",
//					},
//					{
//						Name: "data",
//					},
//				},
//				NewStorageToAttach: []application.CreateStorageAttachmentArg{
//					{}, {}, {},
//				},
//				StorageToOwn: []storage.StorageInstanceUUID{"", "", ""},
//			},
//		},
//		Platform: deployment.Platform{
//			OSType:  deployment.Ubuntu,
//			Channel: "24.04",
//		},
//	}}
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "foo",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"data": {
//					Name:        "data",
//					Type:        applicationcharm.StorageBlock,
//					Shared:      false,
//					CountMin:    1,
//					CountMax:    3,
//					MinimumSize: 10,
//				},
//			},
//		},
//		Manifest:      s.minimalManifest(),
//		ReferenceName: "foo",
//		Source:        applicationcharm.CharmHubSource,
//		Revision:      42,
//		Architecture:  architecture.AMD64,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.AMD64,
//	}
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{
//				{
//					Count:    3,
//					Name:     "data",
//					Size:     10,
//					PoolUUID: blockDeviceStoragePoolUUID,
//				},
//			},
//		},
//	}

//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//	}).Return(nil)

//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{
//			BlockdevicePoolUUID: &blockDeviceStoragePoolUUID,
//			FilesystemPoolUUID:  &filesystemStoragePoolUUID,
//		}, nil,
//	)
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, n string, a application.AddIAASApplicationArg, u []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		c.Assert(a, tc.DeepEquals, app)
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(`_[_].AddUnitArg.CreateUnitStorageArg`,
//			s.createUnitStorageArgChecker(), tc.ExpectedValue)
//		c.Assert(u, mc, us)
//		return id, nil, nil
//	})

//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "foo",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name:        "data",
//				Type:        charm.StorageBlock,
//				Shared:      false,
//				CountMin:    1,
//				CountMax:    3,
//				MinimumSize: 10,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Stable},
//		Architectures: []string{"amd64"},
//	}}}).MinTimes(1)

//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		StorageDirectiveOverrides: map[string]ApplicationStorageDirectiveOverride{
//			"data": {Count: new(uint32(3))},
//		},
//	}, AddIAASUnitArg{})
//	c.Assert(err, tc.ErrorIsNil)
// }

// func (s *providerServiceSuite) TestCreateIAASApplicationWithStorageFilesystem(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//	filesystemStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//
//	now := new(s.clock.Now())
//	us := []application.AddIAASUnitArg{{
//		AddUnitArg: application.AddUnitArg{
//			NetNodeUUID: tc.Must(c, domainnetwork.NewNetNodeUUID),
//			UnitStatusArg: application.UnitStatusArg{
//				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
//					Status: status.UnitAgentStatusAllocating,
//					Since:  now,
//				},
//				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
//					Status:  status.WorkloadStatusWaiting,
//					Message: "waiting for machine",
//					Since:   now,
//				},
//			},
//			CreateUnitStorageArg: application.CreateUnitStorageArg{
//				StorageDirectives: []domainstorage.DirectiveArg{
//					{
//						Name:     "data",
//						Count:    1,
//						Size:     10,
//						PoolUUID: filesystemStoragePoolUUID,
//					},
//				},
//				StorageInstances: []application.CreateUnitStorageInstanceArg{
//					{
//						Name: "data",
//					},
//				},
//				NewStorageToAttach: []application.CreateStorageAttachmentArg{
//					{},
//				},
//				StorageToOwn: []storage.StorageInstanceUUID{""},
//			},
//		},
//		Platform: deployment.Platform{
//			OSType:  deployment.Ubuntu,
//			Channel: "24.04",
//		},
//	}}
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "foo",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"data": {
//					Name:        "data",
//					Type:        applicationcharm.StorageFilesystem,
//					Shared:      false,
//					CountMin:    1,
//					CountMax:    2,
//					MinimumSize: 10,
//				},
//			},
//		},
//		Manifest:      s.minimalManifest(),
//		ReferenceName: "foo",
//		Source:        applicationcharm.CharmHubSource,
//		Revision:      42,
//		Architecture:  architecture.AMD64,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.AMD64,
//	}
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{
//				{
//					Count:    1,
//					Name:     "data",
//					Size:     10,
//					PoolUUID: filesystemStoragePoolUUID,
//				},
//			},
//		},
//	}
//
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//	}).Return(nil)
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{}, nil,
//	)
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, n string, a application.AddIAASApplicationArg, u []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		c.Assert(a, tc.DeepEquals, app)
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(`_[_].AddUnitArg.CreateUnitStorageArg`,
//			s.createUnitStorageArgChecker(), tc.ExpectedValue)
//		c.Assert(u, mc, us)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "foo",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name:        "data",
//				Type:        charm.StorageFilesystem,
//				Shared:      false,
//				CountMin:    1,
//				CountMax:    2,
//				MinimumSize: 10,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Stable},
//		Architectures: []string{"amd64"},
//	}}}).MinTimes(1)
//
//	s.storageValidator.EXPECT().CheckPoolSupportsCharmStorage(
//		gomock.Any(), filesystemStoragePoolUUID, charm.StorageFilesystem).Return(true, nil)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		StorageDirectiveOverrides: map[string]ApplicationStorageDirectiveOverride{
//			"data": {
//				PoolUUID: &filesystemStoragePoolUUID,
//			},
//		},
//	}, AddIAASUnitArg{})
//	c.Assert(err, tc.ErrorIsNil)
// }
//
// func (s *providerServiceSuite) TestCreateIAASApplicationWithStorageFilesystemDefaultSource(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//	blockDeviceStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//	filesystemStoragePoolUUID := storagetesting.GenStoragePoolUUID(c)
//
//	now := new(s.clock.Now())
//	us := []application.AddIAASUnitArg{{
//		AddUnitArg: application.AddUnitArg{
//			UnitStatusArg: application.UnitStatusArg{
//				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
//					Status: status.UnitAgentStatusAllocating,
//					Since:  now,
//				},
//				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
//					Status:  status.WorkloadStatusWaiting,
//					Message: "waiting for machine",
//					Since:   now,
//				},
//			},
//			CreateUnitStorageArg: application.CreateUnitStorageArg{
//				StorageDirectives: []domainstorage.DirectiveArg{
//					{
//						Name:     "data",
//						Count:    2,
//						Size:     10,
//						PoolUUID: filesystemStoragePoolUUID,
//					},
//				},
//				StorageInstances: []application.CreateUnitStorageInstanceArg{
//					{
//						Name: "data",
//					},
//					{
//						Name: "data",
//					},
//				},
//				NewStorageToAttach: []application.CreateStorageAttachmentArg{
//					{}, {},
//				},
//				StorageToOwn: []storage.StorageInstanceUUID{"", ""},
//			},
//		},
//		Platform: deployment.Platform{
//			OSType:  deployment.Ubuntu,
//			Channel: "24.04",
//		},
//	}}
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "foo",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"data": {
//					Name:        "data",
//					Type:        applicationcharm.StorageFilesystem,
//					Shared:      false,
//					CountMin:    1,
//					CountMax:    3,
//					MinimumSize: 10,
//				},
//			},
//		},
//		Manifest:      s.minimalManifest(),
//		ReferenceName: "foo",
//		Source:        applicationcharm.CharmHubSource,
//		Revision:      42,
//		Architecture:  architecture.AMD64,
//	}
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.AMD64,
//	}
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform: platform,
//			StorageDirectives: []domainstorage.DirectiveArg{
//				{
//					Count:    2,
//					Name:     "data",
//					Size:     10,
//					PoolUUID: filesystemStoragePoolUUID,
//				},
//			},
//		},
//	}
//
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//	}).Return(nil)
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{
//			BlockdevicePoolUUID: &blockDeviceStoragePoolUUID,
//			FilesystemPoolUUID:  &filesystemStoragePoolUUID,
//		}, nil,
//	)
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, n string, a application.AddIAASApplicationArg, u []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		c.Assert(a, tc.DeepEquals, app)
//		mc := tc.NewMultiChecker()
//		mc.AddExpr(`_[_].AddUnitArg.CreateUnitStorageArg`,
//			s.createUnitStorageArgChecker(), tc.ExpectedValue)
//		c.Assert(u, mc, us)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "foo",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name:        "data",
//				Type:        charm.StorageFilesystem,
//				Shared:      false,
//				CountMin:    1,
//				CountMax:    3,
//				MinimumSize: 10,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Stable},
//		Architectures: []string{"amd64"},
//	}}}).MinTimes(1)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		StorageDirectiveOverrides: map[string]ApplicationStorageDirectiveOverride{
//			"data": {Count: new(uint32(2))},
//		},
//	}, AddIAASUnitArg{})
//	c.Assert(err, tc.ErrorIsNil)
// }

// func (s *providerServiceSuite) TestCreateIAASApplicationWithSharedStorage(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	id := tc.Must(c, coreapplication.NewUUID)
//
//	platform := deployment.Platform{
//		Channel:      "24.04",
//		OSType:       deployment.Ubuntu,
//		Architecture: architecture.AMD64,
//	}
//
//	now := new(s.clock.Now())
//	us := []application.AddIAASUnitArg{{
//		AddUnitArg: application.AddUnitArg{
//			UnitStatusArg: application.UnitStatusArg{
//				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
//					Status: status.UnitAgentStatusAllocating,
//					Since:  now,
//				},
//				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
//					Status:  status.WorkloadStatusWaiting,
//					Message: "waiting for machine",
//					Since:   now,
//				},
//			},
//		},
//		Platform: platform,
//	}}
//	ch := applicationcharm.Charm{
//		Metadata: applicationcharm.Metadata{
//			Name:  "foo",
//			RunAs: "default",
//			Storage: map[string]applicationcharm.Storage{
//				"data": {
//					Name:     "data",
//					Type:     applicationcharm.StorageFilesystem,
//					Shared:   true,
//					CountMin: 0,
//				},
//			},
//		},
//		Manifest:      s.minimalManifest(),
//		ReferenceName: "foo",
//		Source:        applicationcharm.CharmHubSource,
//		Revision:      42,
//		Architecture:  architecture.AMD64,
//	}
//	app := application.AddIAASApplicationArg{
//		BaseAddApplicationArg: application.BaseAddApplicationArg{
//			Charm: ch,
//			CharmDownloadInfo: &applicationcharm.DownloadInfo{
//				Provenance:         applicationcharm.ProvenanceDownload,
//				CharmhubIdentifier: "foo",
//				DownloadURL:        "https://example.com/foo",
//				DownloadSize:       42,
//			},
//			Platform:          platform,
//			StorageDirectives: []domainstorage.DirectiveArg{},
//		},
//	}
//
//	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
//	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
//	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
//		Base: corebase.Base{
//			OS: "ubuntu",
//			Channel: corebase.Channel{
//				Track: "24.04",
//			},
//		},
//	}).Return(nil)
//
//	s.state.EXPECT().GetDefaultStorageProvisioners(gomock.Any()).Return(
//		application.DefaultStorageProvisioners{}, nil,
//	)
//	s.state.EXPECT().CreateIAASApplication(gomock.Any(), "foo", gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, n string, a application.AddIAASApplicationArg, u []application.AddIAASUnitArg) (coreapplication.ID, []coremachine.Name, error) {
//		c.Assert(a, tc.DeepEquals, app)
//		c.Assert(u, createAddIAASUnitArgsChecker(), us)
//		return id, nil, nil
//	})
//
//	s.charm.EXPECT().Actions().Return(&charm.Actions{})
//	s.charm.EXPECT().Config().Return(&charm.Config{})
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "foo",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name:     "data",
//				Type:     charm.StorageFilesystem,
//				Shared:   true,
//				CountMin: 0,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Stable},
//		Architectures: []string{"amd64"},
//	}}}).MinTimes(1)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Source:   corecharm.CharmHub,
//		Platform: corecharm.MustParsePlatform("amd64/ubuntu/24.04"),
//		Revision: new(42),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			Provenance:         applicationcharm.ProvenanceDownload,
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//	}, AddIAASUnitArg{})
//	c.Assert(err, tc.ErrorIsNil)
// }

func (s *providerServiceSuite) TestCreateIAASApplicationPlatformArchContradictsConstraints(c *tc.C) {
	defer s.setupMocks(c).Finish()
	setCreateApplicationNoopStorageExpects(c, s.state, s.storageService)

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Storage: map[string]internalcharm.Storage{
			"data": {
				Name:     "data",
				Type:     internalcharm.StorageFilesystem,
				Shared:   true,
				CountMin: 0,
			},
		},
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{}).MinTimes(1)

	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
		Source:   corecharm.CharmHub,
		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
		Revision: new(42),
	}, AddApplicationArgs{
		ReferenceName: "foo",
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: "foo",
			DownloadURL:        "https://example.com/foo",
			DownloadSize:       42,
		},
		Constraints: coreconstraints.MustParse("arch=amd64"),
	}, AddIAASUnitArg{})
	c.Assert(err, tc.ErrorMatches, ".*arch in platform and constraints for application do not match")
}

// TODO (tlm): Add this test back in.
// func (s *providerServiceSuite) TestCreateIAASApplicationWithStorageValidates(c *tc.C) {
//	defer s.setupMocks(c).Finish()
//
//	s.charm.EXPECT().Meta().Return(&charm.Meta{
//		Name: "mine",
//		Storage: map[string]charm.Storage{
//			"data": {
//				Name: "data",
//				Type: charm.StorageBlock,
//			},
//		},
//	}).MinTimes(1)
//	s.charm.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{
//		Name:          "ubuntu",
//		Channel:       charm.Channel{Risk: charm.Beta},
//		Architectures: []string{"arm64"},
//	}}}).MinTimes(1)
//
//	_, err := s.service.CreateIAASApplication(c.Context(), "foo", s.charm, corecharm.Origin{
//		Platform: corecharm.MustParsePlatform("arm64/ubuntu/24.04"),
//	}, AddApplicationArgs{
//		ReferenceName: "foo",
//		DownloadInfo: &applicationcharm.DownloadInfo{
//			CharmhubIdentifier: "foo",
//			DownloadURL:        "https://example.com/foo",
//			DownloadSize:       42,
//		},
//		Storage: map[string]storage.Directive{
//			"logs": {Count: 2},
//		},
//	}, AddUnitArg{})
//	c.Assert(err, tc.ErrorMatches, `.*invalid storage directives: charm "mine" has no store called "logs"`)
// }

func (s *providerServiceSuite) TestDeviceConstraintsValidateNotInCharmMeta(c *tc.C) {
	deviceConstraints := map[string]devices.Constraints{
		"dev0": {
			Type:  "type0",
			Count: 42,
		},
	}
	charmMeta := &internalcharm.Meta{
		Name: "foo",
		Devices: map[string]internalcharm.Device{
			"dev1": {
				Description: "dev1 description",
				Type:        "type1",
				CountMin:    1,
			},
		},
	}

	err := validateDeviceConstraints(deviceConstraints, charmMeta)
	c.Assert(err, tc.ErrorMatches, "charm \"foo\" has no device called \"dev0\"")
}

func (s *providerServiceSuite) TestDeviceConstraintsValidateCount(c *tc.C) {
	deviceConstraints := map[string]devices.Constraints{
		"dev0": {
			Type:  "type0",
			Count: 42,
		},
	}
	charmMeta := &internalcharm.Meta{
		Name: "foo",
		Devices: map[string]internalcharm.Device{
			"dev0": {
				Description: "dev0 description",
				Type:        "type0",
				CountMin:    43,
			},
		},
	}

	err := validateDeviceConstraints(deviceConstraints, charmMeta)
	c.Assert(err, tc.ErrorMatches, "minimum device count is 43, 42 specified")
}

func (s *providerServiceSuite) TestDeviceConstraintsMissingFromMeta(c *tc.C) {
	deviceConstraints := map[string]devices.Constraints{
		"dev0": {
			Type:  "type0",
			Count: 43,
		},
	}
	charmMeta := &internalcharm.Meta{
		Name: "foo",
		Devices: map[string]internalcharm.Device{
			"dev0": {
				Description: "dev0 description",
				Type:        "type0",
				CountMin:    42,
			},
			"dev1": {
				Description: "dev1 description",
				Type:        "type1",
				CountMin:    1,
			},
		},
	}

	err := validateDeviceConstraints(deviceConstraints, charmMeta)
	c.Assert(err, tc.ErrorMatches, "no constraints specified for device \"dev1\"")
}

func (s *providerServiceSuite) TestDeviceConstraintsValid(c *tc.C) {
	deviceConstraints := map[string]devices.Constraints{
		"dev0": {
			Type:  "type0",
			Count: 43,
		},
		"dev1": {
			Type:  "type1",
			Count: 2,
		},
	}
	charmMeta := &internalcharm.Meta{
		Name: "foo",
		Devices: map[string]internalcharm.Device{
			"dev0": {
				Description: "dev0 description",
				Type:        "type0",
				CountMin:    42,
			},
			"dev1": {
				Description: "dev1 description",
				Type:        "type1",
				CountMin:    1,
			},
		},
	}

	err := validateDeviceConstraints(deviceConstraints, charmMeta)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestGetSupportedFeatures(c *tc.C) {
	defer s.setupMocks(c).Finish()

	agentVersion := semversion.MustParse("4.0.0")
	s.agentVersionGetter.EXPECT().GetModelTargetAgentVersion(gomock.Any()).Return(agentVersion, nil)

	s.caasProvider.EXPECT().SupportedFeatures().Return(assumes.FeatureSet{}, nil)

	features, err := s.service.GetSupportedFeatures(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var fs assumes.FeatureSet
	fs.Add(assumes.Feature{
		Name:        "juju",
		Description: assumes.UserFriendlyFeatureDescriptions["juju"],
		Version:     &agentVersion,
	}, assumes.VirtualCharmFeature())
	c.Check(features, tc.DeepEquals, fs)
}

func (s *providerServiceSuite) TestGetSupportedFeaturesNotSupported(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.agentVersionGetter = NewMockAgentVersionGetter(ctrl)
	s.state = NewMockState(ctrl)

	c.Cleanup(func() {
		s.agentVersionGetter = nil
		s.state = nil
	})

	modelUUID := tc.Must(c, model.NewUUID)

	s.service = NewProviderService(
		s.state,
		nil, nil,
		s.agentVersionGetter,
		func(ctx context.Context) (Provider, error) {
			return nil, nil
		},
		func(ctx context.Context) (CAASProvider, error) {
			return nil, coreerrors.NotSupported
		},
		func(ctx context.Context) (CloudInfoProvider, error) {
			return nil, nil
		},
		nil,
		nil,
		modelUUID,
		nil,
		loggertesting.WrapCheckLog(c),
	)

	agentVersion := semversion.MustParse("4.0.0")
	s.agentVersionGetter.EXPECT().GetModelTargetAgentVersion(gomock.Any()).Return(agentVersion, nil)

	features, err := s.service.GetSupportedFeatures(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var fs assumes.FeatureSet
	fs.Add(assumes.Feature{
		Name:        "juju",
		Description: assumes.UserFriendlyFeatureDescriptions["juju"],
		Version:     &agentVersion,
	}, assumes.VirtualCharmFeature())
	c.Check(features, tc.DeepEquals, fs)
}

func (s *providerServiceSuite) TestGetApplicationConstraintsInvalidAppID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.GetApplicationConstraints(c.Context(), "bad-app-id")
	c.Assert(err, tc.ErrorMatches, "application UUID: uuid \"bad-app-id\" not valid")
}

func (s *providerServiceSuite) TestSetApplicationConstraintsInvalidAppID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	err := s.service.SetApplicationConstraints(c.Context(), "bad-app-id", coreconstraints.Value{})
	c.Assert(err, tc.ErrorMatches, "application UUID: uuid \"bad-app-id\" not valid")
}

func (s *providerServiceSuite) TestSetConstraintsProviderNotSupported(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.state = NewMockState(ctrl)

	c.Cleanup(func() {
		s.state = nil
	})

	modelUUID := tc.Must(c, model.NewUUID)

	s.service = NewProviderService(
		s.state,
		nil, nil, nil,
		func(ctx context.Context) (Provider, error) {
			return nil, coreerrors.NotSupported
		},
		func(ctx context.Context) (CAASProvider, error) {
			return nil, nil
		},
		func(ctx context.Context) (CloudInfoProvider, error) {
			return nil, nil
		},
		nil, nil,
		modelUUID,
		nil,
		loggertesting.WrapCheckLog(c),
	)

	id := tc.Must(c, coreapplication.NewUUID)

	err := s.service.SetApplicationConstraints(c.Context(), id, coreconstraints.Value{})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *providerServiceSuite) TestSetConstraintsValidatorError(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	id := tc.Must(c, coreapplication.NewUUID)

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, errors.New("boom"))

	err := s.service.SetApplicationConstraints(c.Context(), id, coreconstraints.Value{})
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *providerServiceSuite) TestSetConstraintsValidateError(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	id := tc.Must(c, coreapplication.NewUUID)

	validator := NewMockValidator(ctrl)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(validator, nil)
	validator.EXPECT().Validate(gomock.Any()).Return(nil, errors.New("boom"))

	err := s.service.SetApplicationConstraints(c.Context(), id, coreconstraints.Value{})
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *providerServiceSuite) TestSetConstraintsUnsupportedValues(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	id := tc.Must(c, coreapplication.NewUUID)

	validator := NewMockValidator(ctrl)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(validator, nil)
	validator.EXPECT().Validate(gomock.Any()).Return([]string{"arch", "mem"}, nil)
	s.state.EXPECT().SetApplicationConstraints(gomock.Any(), id, constraints.Constraints{Arch: new("amd64"), Mem: new(uint64(8))}).Return(nil)

	err := s.service.SetApplicationConstraints(c.Context(), id, coreconstraints.Value{Arch: new("amd64"), Mem: new(uint64(8))})
	c.Assert(err, tc.ErrorIsNil)
	// c.Check(c.GetTestLog(), tc.Contains, "unsupported constraints: arch,mem")
}

func (s *providerServiceSuite) TestSetConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	defer s.setupMocks(c).Finish()

	id := tc.Must(c, coreapplication.NewUUID)

	validator := NewMockValidator(ctrl)
	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(validator, nil)
	validator.EXPECT().Validate(gomock.Any()).Return(nil, nil)
	s.state.EXPECT().SetApplicationConstraints(gomock.Any(), id, constraints.Constraints{Arch: new("amd64"), Mem: new(uint64(8))}).Return(nil)

	err := s.service.SetApplicationConstraints(c.Context(), id, coreconstraints.Value{Arch: new("amd64"), Mem: new(uint64(8))})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestAddCAASUnitsEmptyConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)

	now := new(s.clock.Now())
	u := []application.AddCAASUnitArg{{
		AddUnitArg: application.AddUnitArg{
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status: status.UnitAgentStatusAllocating,
					Since:  now,
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusWaiting,
					Message: corestatus.MessageInstallingAgent,
					Since:   now,
				},
			},
			Constraints: constraints.Constraints{
				Arch: new(arch.AMD64),
			},
		},
	}}
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{}, nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Base: corebase.Base{
			OS: "ubuntu",
		},
		Constraints: coreconstraints.Value{
			Arch: new(arch.AMD64),
		},
	}).Return(nil)
	s.expectEmptyUnitConstraints(c, appUUID)

	var received []application.AddCAASUnitArg
	s.state.EXPECT().AddCAASUnits(gomock.Any(), appUUID, gomock.Any()).DoAndReturn(func(_ context.Context, _ coreapplication.UUID, args ...application.AddCAASUnitArg) ([]coreunit.Name, error) {
		received = args
		return []coreunit.Name{"foo/0"}, nil
	})

	unitNames, err := s.service.AddCAASUnits(c.Context(), "ubuntu", AddUnitArg{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, createAddCAASUnitArgsChecker(), u)
	c.Check(unitNames, tc.HasLen, 1)
	c.Check(unitNames[0], tc.Equals, coreunit.Name("foo/0"))
}

func (s *providerServiceSuite) TestAddCAASUnitsAppConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)

	now := new(s.clock.Now())
	u := []application.AddCAASUnitArg{{
		AddUnitArg: application.AddUnitArg{
			Constraints: constraints.Constraints{
				Arch:           new("amd64"),
				Container:      new(instance.LXD),
				CpuCores:       new(uint64(4)),
				Mem:            new(uint64(1024)),
				RootDisk:       new(uint64(1024)),
				RootDiskSource: new("root-disk-source"),
				Tags:           new([]string{"tag1", "tag2"}),
				InstanceRole:   new("instance-role"),
				InstanceType:   new("instance-type"),
				Spaces: new([]constraints.SpaceConstraint{
					{SpaceName: "space1", Exclude: false},
				}),
				VirtType:         new("virt-type"),
				Zones:            new([]string{"zone1", "zone2"}),
				AllocatePublicIP: new(true),
			},
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status: status.UnitAgentStatusAllocating,
					Since:  now,
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusWaiting,
					Message: corestatus.MessageInstallingAgent,
					Since:   now,
				},
			},
			Placement: deployment.Placement{
				Type:      deployment.PlacementTypeMachine,
				Directive: "0/lxd/0",
			},
		},
	}}
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{}, nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Base: corebase.Base{
			OS: "ubuntu",
		},
		Constraints: coreconstraints.MustParse("arch=amd64 container=lxd cores=4 instance-role=instance-role instance-type=instance-type mem=1024M root-disk=1024M root-disk-source=root-disk-source tags=tag1,tag2 spaces=space1 virt-type=virt-type zones=zone1,zone2 allocate-public-ip=true"),
	}).Return(nil)
	s.expectAppConstraints(c, appUUID)

	var received []application.AddCAASUnitArg
	s.state.EXPECT().AddCAASUnits(gomock.Any(), appUUID, gomock.Any()).DoAndReturn(func(_ context.Context, _ coreapplication.UUID, args ...application.AddCAASUnitArg) ([]coreunit.Name, error) {
		received = args
		return []coreunit.Name{"foo/0"}, nil
	})

	a := AddUnitArg{
		Placement: instance.MustParsePlacement("0/lxd/0"),
	}
	unitNames, err := s.service.AddCAASUnits(c.Context(), "ubuntu", a)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, createAddCAASUnitArgsChecker(), u)
	c.Check(unitNames, tc.HasLen, 1)
	c.Check(unitNames[0], tc.Equals, coreunit.Name("foo/0"))
}

func (s *providerServiceSuite) TestAddCAASUnitsModelConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)

	now := new(s.clock.Now())
	u := []application.AddCAASUnitArg{{
		AddUnitArg: application.AddUnitArg{
			Constraints: constraints.Constraints{
				Arch:           new("amd64"),
				Container:      new(instance.LXD),
				CpuCores:       new(uint64(4)),
				Mem:            new(uint64(1024)),
				RootDisk:       new(uint64(1024)),
				RootDiskSource: new("root-disk-source"),
				Tags:           new([]string{"tag1", "tag2"}),
				InstanceRole:   new("instance-role"),
				InstanceType:   new("instance-type"),
				Spaces: new([]constraints.SpaceConstraint{
					{SpaceName: "space1", Exclude: false},
				}),
				VirtType:         new("virt-type"),
				Zones:            new([]string{"zone1", "zone2"}),
				AllocatePublicIP: new(true),
			},
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status: status.UnitAgentStatusAllocating,
					Since:  now,
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusWaiting,
					Message: corestatus.MessageInstallingAgent,
					Since:   now,
				},
			},
		},
	}}
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{}, nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Base: corebase.Base{
			OS: "ubuntu",
		},
		Constraints: coreconstraints.MustParse("arch=amd64 container=lxd cores=4 instance-role=instance-role instance-type=instance-type mem=1024M root-disk=1024M root-disk-source=root-disk-source tags=tag1,tag2 spaces=space1 virt-type=virt-type zones=zone1,zone2 allocate-public-ip=true"),
	}).Return(nil)
	s.expectModelConstraints(appUUID)

	var received []application.AddCAASUnitArg
	s.state.EXPECT().AddCAASUnits(gomock.Any(), appUUID, gomock.Any()).DoAndReturn(func(_ context.Context, _ coreapplication.UUID, args ...application.AddCAASUnitArg) ([]coreunit.Name, error) {
		received = args
		return []coreunit.Name{"foo/0"}, nil
	})

	unitNames, err := s.service.AddCAASUnits(c.Context(), "ubuntu", AddUnitArg{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, createAddCAASUnitArgsChecker(), u)
	c.Check(unitNames, tc.HasLen, 1)
	c.Check(unitNames[0], tc.Equals, coreunit.Name("foo/0"))
}

func (s *providerServiceSuite) TestAddCAASUnitsFullConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	unitUUID := tc.Must(c, coreunit.NewUUID)

	now := new(s.clock.Now())
	u := []application.AddCAASUnitArg{{
		AddUnitArg: application.AddUnitArg{
			Constraints: constraints.Constraints{
				CpuCores: new(uint64(4)),
				CpuPower: new(uint64(75)),
				Arch:     new(arch.AMD64),
			},
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status: status.UnitAgentStatusAllocating,
					Since:  now,
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusWaiting,
					Message: corestatus.MessageInstallingAgent,
					Since:   now,
				},
			},
		},
	}}
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{}, nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Base: corebase.Base{
			OS: "ubuntu",
		},
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=amd64"),
	}).Return(nil)
	s.expectFullConstraints(c, unitUUID, appUUID)

	var received []application.AddCAASUnitArg
	s.state.EXPECT().AddCAASUnits(gomock.Any(), appUUID, gomock.Any()).DoAndReturn(func(_ context.Context, _ coreapplication.UUID, args ...application.AddCAASUnitArg) ([]coreunit.Name, error) {
		received = args
		return []coreunit.Name{"foo/0"}, nil
	})

	unitNames, err := s.service.AddCAASUnits(c.Context(), "ubuntu", AddUnitArg{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, createAddCAASUnitArgsChecker(), u)
	c.Check(unitNames, tc.HasLen, 1)
	c.Check(unitNames[0], tc.Equals, coreunit.Name("foo/0"))
}

func (s *providerServiceSuite) TestAddIAASUnitsInvalidName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	_, _, err := s.service.AddIAASUnits(c.Context(), "!!!", AddIAASUnitArg{})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNameNotValid)
}

func (s *providerServiceSuite) TestAddIAASUnitsNoUnits(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	units, _, err := s.service.AddIAASUnits(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(units, tc.HasLen, 0)
}

func (s *providerServiceSuite) TestAddIAASUnitsApplicationNotFound(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, applicationerrors.ApplicationNotFound)

	_, _, err := s.service.AddIAASUnits(c.Context(), "ubuntu", AddIAASUnitArg{})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *providerServiceSuite) TestAddIAASUnitsInvalidPlacement(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	unitUUID := tc.Must(c, coreunit.NewUUID)

	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{}, nil)
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.expectFullConstraints(c, unitUUID, appUUID)

	placement := &instance.Placement{
		Scope:     instance.MachineScope,
		Directive: "0/kvm/0",
	}

	a := AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: placement,
		},
	}
	_, _, err := s.service.AddIAASUnits(c.Context(), "ubuntu", a)
	c.Assert(err, tc.ErrorMatches, ".*invalid placement.*")
}

// TestAddIAASUnitsMachinePlacement is testing the case where a unit is added to
// a existing IAAS application with a placement on an already existing machine
// in the model.
//
// In this test we want to see that the existing machine is found in the model
// and that the machine uuid and netnode uuid that are used for the machine
// match the already existing machine.
func (s *providerServiceSuite) TestAddIAASUnitsMachinePlacement(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()
	setAddUnitNoopStorageExpects(c, s.state, s.storageService)

	appUUID := tc.Must(c, coreapplication.NewUUID)
	unitUUID := tc.Must(c, coreunit.NewUUID)
	machineUUID := tc.Must(c, coremachine.NewUUID)
	netNodeUUID := tc.Must(c, domainnetwork.NewNetNodeUUID)

	s.state.EXPECT().GetApplicationCharmOrigin(gomock.Any(), appUUID).Return(application.CharmOrigin{
		Platform: deployment.Platform{
			OSType:  deployment.Ubuntu,
			Channel: "24.04",
		},
	}, nil)
	s.provider.EXPECT().PrecheckInstance(gomock.Any(), environs.PrecheckInstanceParams{
		Base: corebase.Base{
			OS: "ubuntu",
			Channel: corebase.Channel{
				Track: "24.04",
			},
		},
		Constraints: coreconstraints.MustParse("cores=4 cpu-power=75 arch=amd64"),
	}).Return(nil)
	s.state.EXPECT().GetMachineUUIDAndNetNodeForName(gomock.Any(), "0").Return(
		machineUUID, netNodeUUID, nil,
	)
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), "ubuntu").Return(appUUID, nil)
	s.expectFullConstraints(c, unitUUID, appUUID)

	var recievedArgs []application.AddIAASUnitArg
	s.state.EXPECT().AddIAASUnits(
		gomock.Any(), appUUID, gomock.Any(),
	).DoAndReturn(func(
		_ context.Context, _ coreapplication.UUID, args ...application.AddIAASUnitArg,
	) ([]coreunit.Name, []coremachine.Name, error) {
		recievedArgs = args
		return []coreunit.Name{"foo/0"}, nil, nil
	})

	placement := &instance.Placement{
		Scope:     instance.MachineScope,
		Directive: "0",
	}

	a := AddIAASUnitArg{
		AddUnitArg: AddUnitArg{
			Placement: placement,
		},
	}
	_, _, err := s.service.AddIAASUnits(c.Context(), "ubuntu", a)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(recievedArgs, tc.HasLen, 1)
	c.Check(recievedArgs[0].MachineNetNodeUUID, tc.Equals, netNodeUUID)
	c.Check(recievedArgs[0].MachineUUID, tc.Equals, machineUUID)
}

func (s *providerServiceSuite) TestResolveApplicationConstraintsNotSupported(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, errors.Errorf("not supported %w", coreerrors.NotSupported))

	_, err := s.service.ResolveApplicationConstraints(c.Context(), coreconstraints.Value{})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *providerServiceSuite) TestResolveApplicationConstraintsNilValidator(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(nil, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, nil)

	cons, err := s.service.ResolveApplicationConstraints(c.Context(), coreconstraints.Value{})
	c.Assert(err, tc.ErrorIsNil)

	// We should always fill in the arch, even if it's not in the model
	// constraints.
	c.Check(cons, tc.DeepEquals, constraints.Constraints{
		Arch: new(arch.AMD64),
	})
}

func (s *providerServiceSuite) TestResolveApplicationConstraintsConstraintsNotFound(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, modelerrors.ConstraintsNotFound)

	s.validator.EXPECT().Merge(
		constraints.EncodeConstraints(constraints.Constraints{}),
		constraints.EncodeConstraints(constraints.Constraints{})).
		Return(coreconstraints.Value{}, nil)

	_, err := s.service.ResolveApplicationConstraints(c.Context(), coreconstraints.Value{})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestResolveApplicationConstraintsWithArch(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(constraints.Constraints{}, modelerrors.ConstraintsNotFound)

	s.validator.EXPECT().Merge(
		constraints.EncodeConstraints(constraints.Constraints{}),
		constraints.EncodeConstraints(constraints.Constraints{
			Arch: new(arch.AMD64),
		})).
		Return(coreconstraints.Value{
			Arch: new(arch.AMD64),
		}, nil)

	merged, err := s.service.ResolveApplicationConstraints(c.Context(), coreconstraints.MustParse("arch=amd64"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(*merged.Arch, tc.Equals, arch.AMD64)
}

func (s *providerServiceSuite) expectEmptyUnitConstraints(c *tc.C, appUUID coreapplication.UUID) {
	c.Helper()

	appConstraints := constraints.Constraints{}
	modelConstraints := constraints.Constraints{}

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.state.EXPECT().GetApplicationConstraints(gomock.Any(), appUUID).Return(appConstraints, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(modelConstraints, nil)

	s.validator.EXPECT().Merge(constraints.EncodeConstraints(appConstraints), constraints.EncodeConstraints(modelConstraints)).Return(coreconstraints.Value{}, nil)
}

func (s *providerServiceSuite) expectAppConstraints(c *tc.C, appUUID coreapplication.UUID) {
	c.Helper()

	appConstraints := constraints.Constraints{
		Arch:           new("amd64"),
		Container:      new(instance.LXD),
		CpuCores:       new(uint64(4)),
		Mem:            new(uint64(1024)),
		RootDisk:       new(uint64(1024)),
		RootDiskSource: new("root-disk-source"),
		Tags:           new([]string{"tag1", "tag2"}),
		InstanceRole:   new("instance-role"),
		InstanceType:   new("instance-type"),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: false},
		}),
		VirtType:         new("virt-type"),
		Zones:            new([]string{"zone1", "zone2"}),
		AllocatePublicIP: new(true),
	}
	modelConstraints := constraints.Constraints{}
	unitConstraints := appConstraints

	s.validator.EXPECT().Merge(constraints.EncodeConstraints(modelConstraints), constraints.EncodeConstraints(appConstraints)).
		Return(constraints.EncodeConstraints(unitConstraints), nil)

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.state.EXPECT().GetApplicationConstraints(gomock.Any(), appUUID).Return(appConstraints, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(modelConstraints, nil)
}

func (s *providerServiceSuite) expectModelConstraints(appUUID coreapplication.UUID) {
	modelConstraints := constraints.Constraints{
		Arch:           new("amd64"),
		Container:      new(instance.LXD),
		CpuCores:       new(uint64(4)),
		Mem:            new(uint64(1024)),
		RootDisk:       new(uint64(1024)),
		RootDiskSource: new("root-disk-source"),
		Tags:           new([]string{"tag1", "tag2"}),
		InstanceRole:   new("instance-role"),
		InstanceType:   new("instance-type"),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: false},
		}),
		VirtType:         new("virt-type"),
		Zones:            new([]string{"zone1", "zone2"}),
		AllocatePublicIP: new(true),
	}
	appConstraints := constraints.Constraints{}
	unitConstraints := modelConstraints

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.state.EXPECT().GetApplicationConstraints(gomock.Any(), appUUID).Return(appConstraints, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(modelConstraints, nil)

	s.validator.EXPECT().Merge(constraints.EncodeConstraints(modelConstraints), constraints.EncodeConstraints(appConstraints)).Return(constraints.EncodeConstraints(unitConstraints), nil)
}

func (s *providerServiceSuite) expectFullConstraints(c *tc.C, unitUUID coreunit.UUID, appUUID coreapplication.UUID) {
	modelConstraints := constraints.Constraints{
		CpuCores: new(uint64(4)),
	}
	appConstraints := constraints.Constraints{
		CpuPower: new(uint64(75)),
	}
	unitConstraints := constraints.Constraints{
		CpuCores: new(uint64(4)),
		CpuPower: new(uint64(75)),
	}

	s.provider.EXPECT().ConstraintsValidator(gomock.Any()).Return(s.validator, nil)

	s.validator.EXPECT().Merge(constraints.EncodeConstraints(modelConstraints), constraints.EncodeConstraints(appConstraints)).Return(constraints.EncodeConstraints(unitConstraints), nil)

	s.state.EXPECT().GetApplicationConstraints(gomock.Any(), appUUID).Return(appConstraints, nil)
	s.state.EXPECT().GetModelConstraints(gomock.Any()).Return(modelConstraints, nil)
}

func (s *providerServiceSuite) TestAddStorageForIAASUnitNotFound(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{}, applicationerrors.UnitNotFound)

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "pgdata", unitUUID, 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *providerServiceSuite) TestAddStorageForIAASUnitInvalidUUID(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), coreunit.UUID("!!!"), corestorage.Name("pgdata")).
		Return(internal.StorageDirective{}, coreerrors.NotValid)

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "pgdata", "!!!", 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *providerServiceSuite) TestAddStorageForIAASUnitInvalidName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("!!!")).
		Return(internal.StorageDirective{}, corestorage.InvalidStorageName)

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "!!!", unitUUID, 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, corestorage.InvalidStorageName)
}

func (s *providerServiceSuite) TestAddStorageForIAASUnitValidates(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}
	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(
		gomock.Any(),
		map[string]internal.CharmStorageDefinitionForValidation{
			"pgdata": {
				Name:        "pgdata",
				Type:        applicationcharm.StorageFilesystem,
				CountMin:    1,
				CountMax:    666,
				MinimumSize: 10,
			},
		}, map[string]storageservice.StorageDirectiveOverride{
			"pgdata": {
				Count:    new(uint32(76)),
				PoolUUID: new(poolUUID),
				Size:     new(uint64(6)),
			},
		}).Return(applicationerrors.StorageCountLimitExceeded{})

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "pgdata", unitUUID, 10, application.AddUnitStorageOverride{
		SizeMiB:         new(uint64(6)),
		StoragePoolUUID: new(poolUUID),
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.StorageCountLimitExceeded{})
}

func (s *providerServiceSuite) TestAddStorageForIAASUnit(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(gomock.Any(), map[string]internal.CharmStorageDefinitionForValidation{
		"pgdata": charmStorageDef,
	}, map[string]storageservice.StorageDirectiveOverride{
		"pgdata": {
			Count:    new(uint32(76)),
			PoolUUID: new(poolUUID),
			Size:     new(uint64(6)),
		},
	})
	unitStorageArgs := domainstorage.UnitAddStorageArg{
		StorageInstances: []domainstorage.CreateUnitStorageInstanceArg{{
			Name: "pgdata",
		}},
		CountLessThanEqual: 656,
	}
	fsToOwn := []domainstorage.FilesystemUUID{tc.Must(c, domainstorage.NewFilesystemUUID)}
	volToOwn := []domainstorage.VolumeUUID{tc.Must(c, domainstorage.NewVolumeUUID)}

	s.storageService.EXPECT().MakeUnitAddStorageArgs(gomock.Any(), unitUUID, uint32(10), internal.StorageDirective{
		Name:             "pgdata",
		CharmStorageType: applicationcharm.StorageFilesystem,
		Count:            1,
		MaxCount:         666,
		PoolUUID:         poolUUID,
		Size:             uint64(6),
	}).
		Return(unitStorageArgs, nil)
	s.storageService.EXPECT().MakeIAASUnitStorageArgs(gomock.Any(), unitStorageArgs.StorageInstances).
		Return(domainstorage.CreateIAASUnitStorageArg{
			FilesystemsToOwn: fsToOwn,
			VolumesToOwn:     volToOwn,
		}, nil)

	s.state.EXPECT().AddStorageForIAASUnit(gomock.Any(), unitUUID, corestorage.Name("pgdata"), domainstorage.IAASUnitAddStorageArg{
		UnitAddStorageArg: unitStorageArgs,
		FilesystemsToOwn:  fsToOwn,
		VolumesToOwn:      volToOwn,
	})

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "pgdata", unitUUID, uint32(10), application.AddUnitStorageOverride{
		SizeMiB:         new(uint64(6)),
		StoragePoolUUID: new(poolUUID),
	})
	c.Assert(err, tc.ErrorIs, nil)
}

// TestAddStorageForIAASUnitZeroSizeOverride verifies that adding storage
// without an explicit size (the add-storage command sends a zero size in that
// case) keeps the size recorded on the unit storage directive, rather than
// provisioning a zero-sized volume.
func (s *providerServiceSuite) TestAddStorageForIAASUnitZeroSizeOverride(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)

	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
			PoolUUID:         poolUUID,
			Size:             1024,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(gomock.Any(), map[string]internal.CharmStorageDefinitionForValidation{
		"pgdata": charmStorageDef,
	}, map[string]storageservice.StorageDirectiveOverride{
		"pgdata": {
			Count:    new(uint32(76)),
			PoolUUID: new(poolUUID),
			Size:     new(uint64(1024)),
		},
	})
	unitStorageArgs := domainstorage.UnitAddStorageArg{
		StorageInstances: []domainstorage.CreateUnitStorageInstanceArg{{
			Name: "pgdata",
		}},
		CountLessThanEqual: 656,
	}
	fsToOwn := []domainstorage.FilesystemUUID{tc.Must(c, domainstorage.NewFilesystemUUID)}
	volToOwn := []domainstorage.VolumeUUID{tc.Must(c, domainstorage.NewVolumeUUID)}

	s.storageService.EXPECT().MakeUnitAddStorageArgs(gomock.Any(), unitUUID, uint32(10), internal.StorageDirective{
		Name:             "pgdata",
		CharmStorageType: applicationcharm.StorageFilesystem,
		Count:            1,
		MaxCount:         666,
		PoolUUID:         poolUUID,
		Size:             1024,
	}).
		Return(unitStorageArgs, nil)
	s.storageService.EXPECT().MakeIAASUnitStorageArgs(gomock.Any(), unitStorageArgs.StorageInstances).
		Return(domainstorage.CreateIAASUnitStorageArg{
			FilesystemsToOwn: fsToOwn,
			VolumesToOwn:     volToOwn,
		}, nil)

	s.state.EXPECT().AddStorageForIAASUnit(gomock.Any(), unitUUID, corestorage.Name("pgdata"), domainstorage.IAASUnitAddStorageArg{
		UnitAddStorageArg: unitStorageArgs,
		FilesystemsToOwn:  fsToOwn,
		VolumesToOwn:      volToOwn,
	})

	_, err := s.service.AddStorageForIAASUnit(c.Context(), "pgdata", unitUUID, uint32(10), application.AddUnitStorageOverride{
		SizeMiB: new(uint64(0)),
	})
	c.Assert(err, tc.ErrorIsNil)
}

// TestAddStorageForCAASUnitZeroSizeOverride verifies that adding storage
// without an explicit size (the add-storage command sends a zero size in that
// case) keeps the size recorded on the unit storage directive for CAAS units,
// rather than provisioning a zero-sized volume.
func (s *providerServiceSuite) TestAddStorageForCAASUnitZeroSizeOverride(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)

	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
			PoolUUID:         poolUUID,
			Size:             1024,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(
		gomock.Any(),
		map[string]internal.CharmStorageDefinitionForValidation{
			"pgdata": charmStorageDef,
		},
		map[string]storageservice.StorageDirectiveOverride{
			"pgdata": {
				Count:    new(uint32(76)),
				PoolUUID: new(poolUUID),
				Size:     new(uint64(1024)),
			},
		},
	)
	unitStorageArgs := domainstorage.UnitAddStorageArg{
		StorageInstances: []domainstorage.CreateUnitStorageInstanceArg{{
			Name: "pgdata",
		}},
		CountLessThanEqual: 656,
	}

	s.storageService.EXPECT().MakeUnitAddStorageArgs(gomock.Any(), unitUUID, uint32(10), internal.StorageDirective{
		Name:             "pgdata",
		CharmStorageType: applicationcharm.StorageFilesystem,
		Count:            1,
		MaxCount:         666,
		PoolUUID:         poolUUID,
		Size:             1024,
	}).Return(unitStorageArgs, nil)

	s.state.EXPECT().AddStorageForCAASUnit(gomock.Any(), unitUUID, corestorage.Name("pgdata"), unitStorageArgs)

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "pgdata", unitUUID, uint32(10), application.AddUnitStorageOverride{
		SizeMiB: new(uint64(0)),
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *providerServiceSuite) TestAddStorageForCAASUnitNotFound(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{}, applicationerrors.UnitNotFound)

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "pgdata", unitUUID, 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *providerServiceSuite) TestAddStorageForCAASUnitInvalidUUID(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), coreunit.UUID("!!!"), corestorage.Name("pgdata")).
		Return(internal.StorageDirective{}, coreerrors.NotValid)

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "pgdata", "!!!", 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *providerServiceSuite) TestAddStorageForCAASUnitInvalidName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("!!!")).
		Return(internal.StorageDirective{}, corestorage.InvalidStorageName)

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "!!!", unitUUID, 1, application.AddUnitStorageOverride{})
	c.Assert(err, tc.ErrorIs, corestorage.InvalidStorageName)
}

func (s *providerServiceSuite) TestAddStorageForCAASUnitValidates(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(
		gomock.Any(),
		map[string]internal.CharmStorageDefinitionForValidation{
			"pgdata": {
				Name:        "pgdata",
				Type:        applicationcharm.StorageFilesystem,
				CountMin:    1,
				CountMax:    666,
				MinimumSize: 10,
			},
		}, map[string]storageservice.StorageDirectiveOverride{
			"pgdata": {
				Count:    new(uint32(76)),
				PoolUUID: new(poolUUID),
				Size:     new(uint64(6)),
			},
		}).Return(applicationerrors.StorageCountLimitExceeded{})

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "pgdata", unitUUID, 10, application.AddUnitStorageOverride{
		SizeMiB:         new(uint64(6)),
		StoragePoolUUID: new(poolUUID),
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.StorageCountLimitExceeded{})
}

func (s *providerServiceSuite) TestAddStorageForCAASUnit(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 10,
		CountMin:    1,
		CountMax:    666,
	}

	s.storageService.EXPECT().GetUnitStorageDirectiveByName(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageDirective{
			Name:             "pgdata",
			CharmStorageType: applicationcharm.StorageFilesystem,
			Count:            1,
			MaxCount:         666,
		}, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(gomock.Any(), unitUUID, corestorage.Name("pgdata")).
		Return(internal.StorageInfoForAdd{
			CharmStorageDefinitionForValidation: charmStorageDef,
			AlreadyAttachedCount:                66,
		}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(
		gomock.Any(),
		map[string]internal.CharmStorageDefinitionForValidation{
			"pgdata": charmStorageDef,
		},
		map[string]storageservice.StorageDirectiveOverride{
			"pgdata": {
				Count:    new(uint32(76)),
				PoolUUID: new(poolUUID),
				Size:     new(uint64(6)),
			},
		})
	unitStorageArgs := domainstorage.UnitAddStorageArg{
		StorageInstances: []domainstorage.CreateUnitStorageInstanceArg{{
			Name: "pgdata",
		}},
		CountLessThanEqual: 656,
	}

	s.storageService.EXPECT().MakeUnitAddStorageArgs(gomock.Any(), unitUUID, uint32(10), internal.StorageDirective{
		Name:             "pgdata",
		CharmStorageType: applicationcharm.StorageFilesystem,
		Count:            1,
		MaxCount:         666,
		PoolUUID:         poolUUID,
		Size:             uint64(6),
	}).Return(unitStorageArgs, nil)

	s.state.EXPECT().AddStorageForCAASUnit(gomock.Any(), unitUUID, corestorage.Name("pgdata"), unitStorageArgs)

	_, err := s.service.AddStorageForCAASUnit(c.Context(), "pgdata", unitUUID, 10, application.AddUnitStorageOverride{
		SizeMiB:         new(uint64(6)),
		StoragePoolUUID: new(poolUUID),
	})
	c.Assert(err, tc.ErrorIs, nil)
}
func (s *providerServiceSuite) TestPrepareUnitAddStorage(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	directive := internal.StorageDirective{
		Name:             "pgdata",
		CharmStorageType: applicationcharm.StorageFilesystem,
		Count:            1,
		MaxCount:         10,
		PoolUUID:         poolUUID,
		Size:             1024,
	}
	charmStorageDef := internal.CharmStorageDefinitionForValidation{
		Name:        "pgdata",
		Type:        applicationcharm.StorageFilesystem,
		MinimumSize: 512,
		CountMin:    1,
		CountMax:    10,
	}

	s.state.EXPECT().GetModelType(gomock.Any()).Return(model.IAAS, nil)
	s.storageService.EXPECT().GetUnitStorageDirectiveByName(
		gomock.Any(), unitUUID, corestorage.Name("pgdata"),
	).Return(directive, nil)
	s.state.EXPECT().GetStorageAddInfoByUnitUUID(
		gomock.Any(), unitUUID, corestorage.Name("pgdata"),
	).Return(internal.StorageInfoForAdd{
		CharmStorageDefinitionForValidation: charmStorageDef,
		AlreadyAttachedCount:                2,
	}, nil)
	s.storageService.EXPECT().ValidateApplicationStorageDirectiveOverrides(
		gomock.Any(),
		map[string]internal.CharmStorageDefinitionForValidation{
			"pgdata": charmStorageDef,
		},
		map[string]storageservice.StorageDirectiveOverride{
			"pgdata": {
				Count:    new(uint32(5)),
				PoolUUID: new(poolUUID),
				Size:     new(uint64(1024)),
			},
		},
	).Return(nil)

	unitStorageArgs := domainstorage.UnitAddStorageArg{
		StorageInstances: []domainstorage.CreateUnitStorageInstanceArg{{
			Name: "pgdata",
		}},
		// CountLessThanEqual is set to CountMax-addCount.
		CountLessThanEqual: 7,
	}
	fsToOwn := []domainstorage.FilesystemUUID{tc.Must(c, domainstorage.NewFilesystemUUID)}
	volToOwn := []domainstorage.VolumeUUID{tc.Must(c, domainstorage.NewVolumeUUID)}

	s.storageService.EXPECT().MakeUnitAddStorageArgs(
		gomock.Any(), unitUUID, uint32(3), directive,
	).Return(unitStorageArgs, nil)
	s.storageService.EXPECT().MakeIAASUnitStorageArgs(
		gomock.Any(), unitStorageArgs.StorageInstances,
	).Return(domainstorage.CreateIAASUnitStorageArg{
		FilesystemsToOwn: fsToOwn,
		VolumesToOwn:     volToOwn,
	}, nil)

	got, err := s.service.PrepareUnitAddStorage(
		c.Context(), "pgdata", unitUUID, 3,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, domainstorage.IAASUnitAddStorageArg{
		UnitAddStorageArg: unitStorageArgs,
		FilesystemsToOwn:  fsToOwn,
		VolumesToOwn:      volToOwn,
	})
}

func (s *providerServiceSuite) TestPrepareUnitAddStorageCAASNotSupported(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	unitUUID := tc.Must(c, coreunit.NewUUID)

	s.state.EXPECT().GetModelType(gomock.Any()).Return(model.CAAS, nil)

	_, err := s.service.PrepareUnitAddStorage(
		c.Context(), "pgdata", unitUUID, 3,
	)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *providerServiceSuite) TestGetApplicationStorageDirectives(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	expected := []application.ApplicationStorageDirective{
		{
			Name:     "pgdata",
			PoolUUID: poolUUID,
			PoolName: "ebs",
			SizeMiB:  2048,
			Count:    0,
		},
	}

	s.storageService.EXPECT().GetApplicationStorageDirectivesInfo(
		gomock.Any(), appUUID,
	).Return(expected, nil)

	got, err := s.service.GetApplicationStorageDirectives(c.Context(), appUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *providerServiceSuite) TestGetApplicationStorageDirectivesInvalidUUID(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	_, err := s.service.GetApplicationStorageDirectives(c.Context(), "invalid")
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *providerServiceSuite) TestGetApplicationStorageDirectiveByNameInvalid(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	_, err := s.service.GetApplicationStorageDirectiveByName(
		c.Context(), "invalid", "pgdata",
	)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)

	_, err = s.service.GetApplicationStorageDirectiveByName(
		c.Context(), appUUID, "pgdata/0",
	)
	c.Check(err, tc.ErrorIs, corestorage.InvalidStorageName)
}

func (s *providerServiceSuite) TestGetApplicationStorageDirectiveByName(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	expected := application.ApplicationStorageDirective{
		Name:     "pgdata",
		PoolUUID: poolUUID,
		PoolName: "ebs",
		SizeMiB:  4096,
		Count:    2,
	}

	s.storageService.EXPECT().GetApplicationStorageDirectiveInfoByName(
		gomock.Any(), appUUID, corestorage.Name("pgdata"),
	).Return(expected, nil)

	got, err := s.service.GetApplicationStorageDirectiveByName(
		c.Context(), appUUID, "pgdata",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

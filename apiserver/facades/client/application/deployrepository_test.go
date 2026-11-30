// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"errors"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	coreassumes "github.com/juju/juju/core/assumes"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/instance"
	coremodel "github.com/juju/juju/core/model"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	domainconstraints "github.com/juju/juju/domain/constraints"
	"github.com/juju/juju/domain/deployment/charm"
	charmassumes "github.com/juju/juju/domain/deployment/charm/assumes"
	"github.com/juju/juju/domain/deployment/charm/repository"
	"github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/config"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/rpc/params"
)

// virtualCharmAssumesTree returns an assumes expression tree that asserts the
// virtual-charm feature.
func virtualCharmAssumesTree() *charmassumes.ExpressionTree {
	return &charmassumes.ExpressionTree{
		Expression: charmassumes.CompositeExpression{
			ExprType: charmassumes.AllOfExpression,
			SubExpressions: []charmassumes.Expression{
				charmassumes.FeatureExpression{Name: "virtual-charm"},
			},
		},
	}
}

type deployRepositorySuite struct {
	baseSuite
}

func TestDeployRepositorySuite(t *testing.T) {
	tc.Run(t, &deployRepositorySuite{})
}

func (s *deployRepositorySuite) TestResolveResourcesNoResourcesOverride(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Arrange
	resMeta := map[string]resource.Meta{
		"resource1": {Name: "resource1"},
		"resource2": {Name: "resource2"},
	}
	mockRepoExpectedInput := []resource.Resource{
		{Meta: resource.Meta{Name: "resource1"}, Origin: resource.OriginStore, Revision: -1},
		{Meta: resource.Meta{Name: "resource2"}, Origin: resource.OriginStore, Revision: -1},
	}
	mockRepoResult := []resource.Resource{
		{Meta: resource.Meta{Name: "resource1"}, Origin: resource.OriginStore, Revision: 2},
		{Meta: resource.Meta{Name: "resource2"}, Origin: resource.OriginStore, Revision: 3},
	}
	expectedResult := applicationservice.ResolvedResources{
		{Name: "resource1", Origin: resource.OriginStore, Revision: new(2)},
		{Name: "resource2", Origin: resource.OriginStore, Revision: new(3)},
	}
	charmURL := charm.MustParseURL("ch:ubuntu-0")
	origin := corecharm.Origin{
		Source: corecharm.CharmHub,
	}
	s.charmRepository.EXPECT().ResolveResources(gomock.Any(), gomock.InAnyOrder(mockRepoExpectedInput), corecharm.CharmID{
		URL:    charmURL,
		Origin: origin,
	}).Return(mockRepoResult, nil)
	validator := s.expectValidator(1)

	// Act
	result, resourceToUpload, err := validator.resolveResources(
		c.Context(),
		charmURL,
		origin,
		nil,
		map[string]string{},
		resMeta,
	)
	c.Assert(err, tc.IsNil, tc.Commentf("(Act) unexpected error occurred"))

	// Assert
	c.Check(result, tc.DeepEquals, expectedResult, tc.Commentf("(Assert) expected result did not match"))
	c.Check(resourceToUpload, tc.IsNil, tc.Commentf("(Assert) expected resourcesToUpload did not match"))
}

func (s *deployRepositorySuite) TestResolveResourcesWithResourcesWithOverride(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Arrange
	resMeta := map[string]resource.Meta{
		"override-revision-to-2":         {Name: "override-revision-to-2", Type: resource.TypeFile},
		"no-override":                    {Name: "no-override", Type: resource.TypeFile},
		"override-revision-to-file":      {Name: "override-revision-to-file", Type: resource.TypeFile},
		"override-revision-to-container": {Name: "override-revision-to-container", Type: resource.TypeContainerImage},
	}
	deployResArg := map[string]string{
		"override-revision-to-2":         "2",
		"override-revision-to-file":      "./toad.txt",
		"override-revision-to-container": "public.repo.com/a/b:latest",
	}
	mockRepoExpectedInput := []resource.Resource{
		{Meta: resource.Meta{Name: "override-revision-to-2", Type: resource.TypeFile}, Origin: resource.OriginStore, Revision: 2},
		{Meta: resource.Meta{Name: "no-override", Type: resource.TypeFile}, Origin: resource.OriginStore, Revision: -1},
		{Meta: resource.Meta{Name: "override-revision-to-file", Type: resource.TypeFile}, Origin: resource.OriginUpload, Revision: -1},
		{Meta: resource.Meta{Name: "override-revision-to-container", Type: resource.TypeContainerImage}, Origin: resource.OriginUpload, Revision: -1},
	}
	mockRepoResult := []resource.Resource{
		{Meta: resource.Meta{Name: "override-revision-to-2"}, Origin: resource.OriginStore, Revision: 2},
		{Meta: resource.Meta{Name: "no-override"}, Origin: resource.OriginStore, Revision: 1},
		{Meta: resource.Meta{Name: "override-revision-to-file"}, Origin: resource.OriginUpload, Revision: -1},
		{Meta: resource.Meta{Name: "override-revision-to-container"}, Origin: resource.OriginUpload, Revision: -1},
	}
	expectedResult := applicationservice.ResolvedResources{
		{Name: "no-override", Origin: resource.OriginStore, Revision: new(1)},
		{Name: "override-revision-to-2", Origin: resource.OriginStore, Revision: new(2)},
		{Name: "override-revision-to-container", Origin: resource.OriginUpload, Revision: nil},
		{Name: "override-revision-to-file", Origin: resource.OriginUpload, Revision: nil},
	}
	expectedResourcesToUpload := []*params.PendingResourceUpload{
		{Name: "override-revision-to-file", Filename: "./toad.txt", Type: "file"},
		{Name: "override-revision-to-container", Filename: "public.repo.com/a/b:latest", Type: "oci-image"},
	}
	charmURL := charm.MustParseURL("ch:ubuntu-0")
	origin := corecharm.Origin{
		Source: corecharm.CharmHub,
	}

	s.charmRepository.EXPECT().ResolveResources(gomock.Any(), gomock.InAnyOrder(mockRepoExpectedInput), corecharm.CharmID{
		URL:    charmURL,
		Origin: origin,
	}).Return(mockRepoResult, nil)
	validator := s.expectValidator(1)

	// Act
	result, resourcesToUpload, err := validator.resolveResources(
		c.Context(),
		charmURL,
		origin,
		nil,
		deployResArg,
		resMeta,
	)
	c.Assert(err, tc.IsNil, tc.Commentf("(Act) unexpected error occurred"))

	// Assert
	c.Check(result, tc.DeepEquals, expectedResult, tc.Commentf("(Assert) expected result did not match"))
	c.Check(resourcesToUpload, tc.SameContents, expectedResourcesToUpload, tc.Commentf("(Assert) expected resourceToUpload did not match"))
}

func (s *deployRepositorySuite) TestResolveResourcesWithResourcesErrorWhileCharmRepositoryResolve(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Arrange
	resMeta := map[string]resource.Meta{
		"no-override": {Name: "no-override"},
	}
	mockRepoError := errors.New("not supported: test")
	charmURL := charm.MustParseURL("ch:ubuntu-0")
	origin := corecharm.Origin{
		Source: corecharm.CharmHub,
	}

	s.charmRepository.EXPECT().ResolveResources(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, mockRepoError)
	validator := s.expectValidator(1)

	// Act
	_, _, err := validator.resolveResources(c.Context(), charmURL, origin, nil, map[string]string{}, resMeta)

	// Assert
	c.Check(err, tc.ErrorIs, mockRepoError,
		tc.Commentf("(Assert) should return the same error as returned when resolving resources on charm repository"))
}

func (s *deployRepositorySuite) TestResolveResourcesUsesDefaultRepoResources(c *tc.C) {
	defer s.setupMocks(c).Finish()

	resMeta := map[string]resource.Meta{
		"resource1": {Name: "resource1"},
		"resource2": {Name: "resource2"},
	}
	defaultRepositoryResources := map[string]resource.Resource{
		"resource1": {Meta: resource.Meta{Name: "resource1"}, Origin: resource.OriginStore, Revision: 2},
		"resource2": {Meta: resource.Meta{Name: "resource2"}, Origin: resource.OriginStore, Revision: 3},
	}
	expectedResult := applicationservice.ResolvedResources{
		{Name: "resource1", Origin: resource.OriginStore, Revision: new(2)},
		{Name: "resource2", Origin: resource.OriginStore, Revision: new(3)},
	}
	charmURL := charm.MustParseURL("ch:ubuntu-0")
	origin := corecharm.Origin{Source: corecharm.CharmHub}
	validator := s.expectValidator(0)

	result, resourcesToUpload, err := validator.resolveResources(
		c.Context(),
		charmURL,
		origin,
		defaultRepositoryResources,
		map[string]string{},
		resMeta,
	)
	c.Assert(err, tc.IsNil)
	c.Check(result, tc.DeepEquals, expectedResult)
	c.Check(resourcesToUpload, tc.IsNil)
}

func (s *deployRepositorySuite) TestResolveResourcesAllowsOverrides(c *tc.C) {
	defer s.setupMocks(c).Finish()

	resMeta := map[string]resource.Meta{
		"resource1": {Name: "resource1", Type: resource.TypeFile},
		"resource2": {Name: "resource2", Type: resource.TypeFile},
	}
	defaultRepositoryResources := map[string]resource.Resource{
		"resource1": {Meta: resource.Meta{Name: "resource1"}, Origin: resource.OriginStore, Revision: 2},
		"resource2": {Meta: resource.Meta{Name: "resource2"}, Origin: resource.OriginStore, Revision: 3},
	}
	deployResArg := map[string]string{
		"resource1": "5",
	}
	mockRepoExpectedInput := []resource.Resource{{Meta: resource.Meta{Name: "resource1", Type: resource.TypeFile}, Origin: resource.OriginStore, Revision: 5}}
	mockRepoResult := []resource.Resource{{Meta: resource.Meta{Name: "resource1"}, Origin: resource.OriginStore, Revision: 5}}
	expectedResult := applicationservice.ResolvedResources{
		{Name: "resource1", Origin: resource.OriginStore, Revision: new(5)},
		{Name: "resource2", Origin: resource.OriginStore, Revision: new(3)},
	}
	charmURL := charm.MustParseURL("ch:ubuntu-0")
	origin := corecharm.Origin{Source: corecharm.CharmHub}
	s.charmRepository.EXPECT().ResolveResources(gomock.Any(), gomock.InAnyOrder(mockRepoExpectedInput), corecharm.CharmID{URL: charmURL, Origin: origin}).Return(mockRepoResult, nil)
	validator := s.expectValidator(1)

	result, resourcesToUpload, err := validator.resolveResources(
		c.Context(),
		charmURL,
		origin,
		defaultRepositoryResources,
		deployResArg,
		resMeta,
	)
	c.Assert(err, tc.IsNil)
	c.Check(result, tc.DeepEquals, expectedResult)
	c.Check(resourcesToUpload, tc.IsNil)
}

// expectValidator sets up a mock deployFromRepositoryValidator with predefined expectations for testing purposes.
func (s *deployRepositorySuite) expectValidator(expectedModelConfigCalls int) deployFromRepositoryValidator {
	s.modelConfigService.EXPECT().ModelConfig(gomock.Any()).Return(&config.Config{}, nil).Times(expectedModelConfigCalls)
	validator := deployFromRepositoryValidator{
		modelConfigService: s.modelConfigService,
		newCharmHubRepository: func(repositoryConfig repository.CharmHubRepositoryConfig) (corecharm.Repository, error) {
			return s.charmRepository, nil
		},
	}
	return validator
}

func (s *deployRepositorySuite) TestModelTypeMismatchK8sCharmOnMachineModel(c *tc.C) {
	v := deployFromRepositoryValidator{
		modelInfo: coremodel.ModelInfo{Type: coremodel.IAAS, Name: "machinemodel"},
		logger:    loggertesting.WrapCheckLog(c),
	}
	// A sidecar charm on a machine model is unambiguous: error.
	meta := &charm.Meta{Name: "redis-k8s", Containers: map[string]charm.Container{"redis": {}}}
	warning, err := v.modelTypeMismatch(c.Context(), meta)

	c.Check(warning, tc.Equals, "")
	c.Check(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *deployRepositorySuite) TestModelTypeMismatchMachineCharmOnK8sModel(c *tc.C) {
	v := deployFromRepositoryValidator{
		modelInfo: coremodel.ModelInfo{Type: coremodel.CAAS, Name: "k8smodel"},
		logger:    loggertesting.WrapCheckLog(c),
	}
	// A charm with no containers on a Kubernetes model: warn only.
	meta := &charm.Meta{Name: "mysql"}
	warning, err := v.modelTypeMismatch(c.Context(), meta)

	c.Assert(err, tc.ErrorIsNil)
	c.Check(warning, tc.Equals,
		`"mysql" declares no containers but "k8smodel" is a Kubernetes model; it has no workload to run there`)
}

func (s *deployRepositorySuite) TestModelTypeMismatchNilMeta(c *tc.C) {
	v := deployFromRepositoryValidator{
		modelInfo: coremodel.ModelInfo{Type: coremodel.CAAS, Name: "k8smodel"},
		logger:    loggertesting.WrapCheckLog(c),
	}
	warning, err := v.modelTypeMismatch(c.Context(), nil)

	c.Assert(err, tc.ErrorIsNil)
	c.Check(warning, tc.Equals, "")
}

func (s *deployRepositorySuite) TestModelTypeMismatchConsistent(c *tc.C) {
	v := deployFromRepositoryValidator{
		modelInfo: coremodel.ModelInfo{Type: coremodel.CAAS, Name: "k8smodel"},
		logger:    loggertesting.WrapCheckLog(c),
	}
	// A sidecar charm on a Kubernetes model is consistent: no warning, no error.
	meta := &charm.Meta{Name: "redis-k8s", Containers: map[string]charm.Container{"redis": {}}}
	warning, err := v.modelTypeMismatch(c.Context(), meta)

	c.Assert(err, tc.ErrorIsNil)
	c.Check(warning, tc.Equals, "")
}

func (s *deployRepositorySuite) TestGetCharmFailsWithControllerCharmPackages(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The controller charm publishes as the juju-controller and
	// juju-controller-k8s Charmhub packages; deploying either is
	// rejected on the requested package name, before any charm
	// resolution or application state is touched.
	s.applicationService.EXPECT().ResolveApplicationConstraints(gomock.Any(), gomock.Any()).
		Return(domainconstraints.Constraints{}, nil).Times(2)

	v := s.newGetCharmValidator(c)
	for _, name := range []string{bootstrap.ControllerCharmName, bootstrap.ControllerCharmNameK8s} {
		_, err := v.getCharm(c.Context(), params.DeployFromRepositoryArg{
			CharmName: name,
			Base:      &params.Base{Name: "ubuntu", Channel: "22.04"},
		})
		c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
		c.Assert(err, tc.ErrorMatches, "manual deploy of the controller charm not supported")
	}
}

func (s *deployRepositorySuite) TestGetCharmAllowsCharmWithControllerMetadataName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// A charm from an unrelated package that happens to carry the
	// controller charm's metadata name is not the controller charm;
	// the guard blocks the controller packages, not the name, so
	// resolution proceeds to the charm lookup like any other charm.
	s.expectGetCharmResolution("obscura", bootstrap.ControllerApplicationName)
	s.applicationService.EXPECT().GetCharm(gomock.Any(), gomock.Any()).Return(
		nil, applicationcharm.CharmLocator{}, false, applicationerrors.CharmNotFound,
	)

	v := s.newGetCharmValidator(c)
	result, err := v.getCharm(c.Context(), params.DeployFromRepositoryArg{
		CharmName: "obscura",
		Base:      &params.Base{Name: "ubuntu", Channel: "22.04"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result.CharmURL.String(), tc.Equals, "ch:amd64/obscura-1")
	c.Check(result.Charm.Meta().Name, tc.Equals, bootstrap.ControllerApplicationName)
}

// expectGetCharmResolution sets up the mock expectations required for
// getCharm to resolve the named Charmhub package. The charm metadata
// name carried by the resolved essential metadata is set to
// metadataName, allowing tests to distinguish the package name from
// the metadata name.
func (s *deployRepositorySuite) expectGetCharmResolution(charmName, metadataName string) {
	s.applicationService.EXPECT().ResolveApplicationConstraints(gomock.Any(), gomock.Any()).
		Return(domainconstraints.Constraints{}, nil)
	s.modelConfigService.EXPECT().ModelConfig(gomock.Any()).Return(&config.Config{}, nil).Times(2)
	s.charmRepository.EXPECT().ResolveForDeploy(gomock.Any(), gomock.Any()).Return(corecharm.ResolvedDataForDeploy{
		URL: charm.MustParseURL("ch:amd64/" + charmName + "-1"),
		EssentialMetadata: corecharm.EssentialMetadata{
			ResolvedOrigin: corecharm.Origin{
				Source:  corecharm.CharmHub,
				Type:    "charm",
				Channel: &charm.Channel{Risk: "stable"},
				Platform: corecharm.Platform{
					Architecture: "amd64",
					OS:           "ubuntu",
					Channel:      "22.04",
				},
			},
			Meta: &charm.Meta{Name: metadataName},
			Manifest: &charm.Manifest{Bases: []charm.Base{{
				Name:          "ubuntu",
				Channel:       charm.Channel{Track: "22.04", Risk: "stable"},
				Architectures: []string{"amd64"},
			}}},
			Config:  &charm.ConfigSpec{},
			Actions: &charm.Actions{},
		},
	}, nil)
}

// newGetCharmValidator returns a validator wired to resolve charms from
// the suite's mock charm repository.
func (s *deployRepositorySuite) newGetCharmValidator(c *tc.C) deployFromRepositoryValidator {
	return deployFromRepositoryValidator{
		modelConfigService: s.modelConfigService,
		applicationService: s.applicationService,
		newCharmHubRepository: func(repository.CharmHubRepositoryConfig) (corecharm.Repository, error) {
			return s.charmRepository, nil
		},
		logger: loggertesting.WrapCheckLog(c),
	}
}

func (s *deployRepositorySuite) newUnitlessCharmValidator(c *tc.C, ctrl *gomock.Controller) (deployFromRepositoryValidator, *MockCharm) {
	fs := coreassumes.FeatureSet{}
	fs.Add(coreassumes.VirtualCharmFeature())
	s.applicationService.EXPECT().GetSupportedFeatures(gomock.Any()).Return(fs, nil).AnyTimes()

	ch := NewMockCharm(ctrl)
	ch.EXPECT().Meta().Return(&charm.Meta{
		Name:     "unitless",
		Unitless: true,
		Assumes:  virtualCharmAssumesTree(),
	}).MinTimes(1)

	return deployFromRepositoryValidator{
		modelInfo:          coremodel.ModelInfo{Type: coremodel.IAAS, Name: "model"},
		applicationService: s.applicationService,
		logger:             loggertesting.WrapCheckLog(c),
	}, ch
}

func (s *deployRepositorySuite) TestResolvedCharmValidationUnitlessCharm(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	v, ch := s.newUnitlessCharmValidator(c, ctrl)

	// The juju client defaults num units to 1; a unitless application is
	// deployed without units instead.
	defaultNumUnits := 1
	dt, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "unitless",
		NumUnits:  &defaultNumUnits,
	})
	c.Check(errs, tc.HasLen, 0)
	c.Check(dt.numUnits, tc.Equals, 0)
}

func (s *deployRepositorySuite) TestResolvedCharmValidationFeatureCheckDoesNotRequireUnitless(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	fs := coreassumes.FeatureSet{}
	fs.Add(coreassumes.VirtualCharmFeature())
	s.applicationService.EXPECT().GetSupportedFeatures(gomock.Any()).Return(fs, nil)
	ch := NewMockCharm(ctrl)
	ch.EXPECT().Meta().Return(&charm.Meta{
		Name:    "ordinary",
		Assumes: virtualCharmAssumesTree(),
	}).MinTimes(1)
	ch.EXPECT().Manifest().Return(&charm.Manifest{Bases: []charm.Base{{Architectures: []string{"amd64"}}}})
	v := deployFromRepositoryValidator{
		modelInfo:          coremodel.ModelInfo{Type: coremodel.IAAS, Name: "model"},
		applicationService: s.applicationService,
		logger:             loggertesting.WrapCheckLog(c),
	}

	numUnits := 3
	dt, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "ordinary",
		NumUnits:  &numUnits,
	})
	c.Check(errs, tc.HasLen, 0)
	c.Check(dt.numUnits, tc.Equals, 3)
}

func (s *deployRepositorySuite) TestResolvedCharmValidationUnitlessCharmNoNumUnits(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	v, ch := s.newUnitlessCharmValidator(c, ctrl)

	// Clients that do not specify num units are also deployed without units.
	dt, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "unitless",
	})
	c.Check(errs, tc.HasLen, 0)
	c.Check(dt.numUnits, tc.Equals, 0)
}

func (s *deployRepositorySuite) TestResolvedCharmValidationUnitlessCharmExplicitUnits(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	v, ch := s.newUnitlessCharmValidator(c, ctrl)

	numUnits := 3
	_, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "unitless",
		NumUnits:  &numUnits,
	})
	c.Assert(errs, tc.HasLen, 1)
	c.Check(errs[0], tc.ErrorMatches, "cannot use --num-units or --to with unitless application")
}

func (s *deployRepositorySuite) TestResolvedCharmValidationUnitlessCharmPlacement(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	v, ch := s.newUnitlessCharmValidator(c, ctrl)

	numUnits := 1
	_, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "unitless",
		NumUnits:  &numUnits,
		Placement: []*instance.Placement{instance.MustParsePlacement("1")},
	})
	c.Assert(errs, tc.HasLen, 1)
	c.Check(errs[0], tc.ErrorMatches, "cannot use --num-units or --to with unitless application")
}

func (s *deployRepositorySuite) TestResolvedCharmValidationUnitlessCharmConstraints(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	v, ch := s.newUnitlessCharmValidator(c, ctrl)

	numUnits := 1
	_, errs := v.resolvedCharmValidation(c.Context(), ch, params.DeployFromRepositoryArg{
		CharmName: "unitless",
		NumUnits:  &numUnits,
		Cons:      constraints.MustParse("arch=amd64"),
	})
	c.Assert(errs, tc.HasLen, 1)
	c.Check(errs[0], tc.ErrorMatches, `unitless application must be deployed without constraints, not "arch=amd64"`)
}

// TestDeployFromRepositoryReturnsWarningsOnError checks that advisory warnings
// (e.g. a charm/model-type mismatch) are returned to the client in the result
// Info even when the deploy is rejected with errors, so they reach the terminal.
func (s *deployRepositorySuite) TestDeployFromRepositoryReturnsWarningsOnError(c *tc.C) {
	defer s.setupMocks(c).Finish()
	s.expectAuthClient()
	s.expectHasWritePermission()
	s.expectAnyChangeOrRemoval()
	s.newCAASAPI(c)

	info := params.DeployFromRepositoryInfo{Warnings: []string{"a charm/model mismatch warning"}}
	s.deployFromRepo.EXPECT().DeployFromRepository(gomock.Any(), gomock.Any()).
		Return(info, nil, []error{errors.New("rejected")})

	res, err := s.api.DeployFromRepository(c.Context(), params.DeployFromRepositoryArgs{
		Args: []params.DeployFromRepositoryArg{{CharmName: "x"}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.Results, tc.HasLen, 1)
	c.Check(res.Results[0].Errors, tc.HasLen, 1)
	c.Check(res.Results[0].Info.Warnings, tc.DeepEquals, []string{"a charm/model mismatch warning"})
}

// stubValidator returns preset results, letting us drive the inner
// DeployFromRepositoryAPI.DeployFromRepository directly.
type stubValidator struct {
	dt   deployTemplate
	errs []error
}

func (v stubValidator) ValidateArg(context.Context, params.DeployFromRepositoryArg) (deployTemplate, []error) {
	return v.dt, v.errs
}

// TestDeployFromRepositoryWarningsSurviveValidationError checks the inner
// early-return path: when ValidateArg fails, the warnings accumulated on the
// deployTemplate are still returned in the result Info.
func (s *deployRepositorySuite) TestDeployFromRepositoryWarningsSurviveValidationError(c *tc.C) {
	api := &DeployFromRepositoryAPI{
		validator: stubValidator{
			dt:   deployTemplate{warnings: []string{"a charm/model mismatch warning"}},
			errs: []error{errors.New("validation failed")},
		},
		logger: loggertesting.WrapCheckLog(c),
	}

	info, _, errs := api.DeployFromRepository(c.Context(), params.DeployFromRepositoryArg{})

	c.Assert(errs, tc.HasLen, 1)
	c.Check(info.Warnings, tc.DeepEquals, []string{"a charm/model mismatch warning"})
}

// TestDeployFromRepositoryWarningsSurvivePostValidationError checks that
// warnings are returned when the deploy fails after validation has already
// succeeded, e.g. the Kubernetes attach-storage rejection.
func (s *deployRepositorySuite) TestDeployFromRepositoryWarningsSurvivePostValidationError(c *tc.C) {
	api := &DeployFromRepositoryAPI{
		modelType: coremodel.CAAS,
		validator: stubValidator{
			dt: deployTemplate{
				charmURL:      charm.MustParseURL("ch:ubuntu-0"),
				origin:        corecharm.Origin{Channel: &charm.Channel{Risk: charm.Stable}},
				attachStorage: []names.StorageTag{names.NewStorageTag("data/0")},
				warnings:      []string{"a charm/model mismatch warning"},
			},
		},
		logger: loggertesting.WrapCheckLog(c),
	}

	info, _, errs := api.DeployFromRepository(c.Context(), params.DeployFromRepositoryArg{})

	c.Assert(errs, tc.HasLen, 1)
	c.Check(info.Warnings, tc.DeepEquals, []string{"a charm/model mismatch warning"})
}

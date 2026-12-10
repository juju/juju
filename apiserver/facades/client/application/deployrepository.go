// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/kr/pretty"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/instance"
	corelogger "github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/core/status"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/deployment/charm/repository"
	"github.com/juju/juju/domain/deployment/charm/resource"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	domainstorage "github.com/juju/juju/domain/storage"
	storageerrors "github.com/juju/juju/domain/storage/errors"
	"github.com/juju/juju/environs/bootstrap"
	internalerrors "github.com/juju/juju/internal/errors"
	"github.com/juju/juju/rpc/params"
)

// DeployFromRepositoryValidator defines an deploy config validator.
type DeployFromRepositoryValidator interface {
	ValidateArg(context.Context, params.DeployFromRepositoryArg) (deployTemplate, []error)
}

// DeployFromRepository defines an interface for deploying a charm
// from a repository.
type DeployFromRepository interface {
	DeployFromRepository(context.Context, params.DeployFromRepositoryArg) (params.DeployFromRepositoryInfo, []*params.PendingResourceUpload, []error)
}

// DeployFromRepositoryAPI provides the deploy from repository
// API facade for any given version. It is expected that any API
// parameter changes should be performed before entering the API.
type DeployFromRepositoryAPI struct {
	modelType          coremodel.ModelType
	store              objectstore.ObjectStore
	validator          DeployFromRepositoryValidator
	applicationService ApplicationService
	storageService     StorageService
	logger             corelogger.Logger
	clock              clock.Clock
}

// NewDeployFromRepositoryAPI creates a new DeployFromRepositoryAPI.
func NewDeployFromRepositoryAPI(
	modelType coremodel.ModelType,
	applicationService ApplicationService,
	storageService StorageService,
	store objectstore.ObjectStore,
	validator DeployFromRepositoryValidator,
	logger corelogger.Logger,
	clock clock.Clock,
) DeployFromRepository {
	return &DeployFromRepositoryAPI{
		modelType:          modelType,
		store:              store,
		validator:          validator,
		applicationService: applicationService,
		storageService:     storageService,
		logger:             logger,
		clock:              clock,
	}
}

func (api *DeployFromRepositoryAPI) DeployFromRepository(
	ctx context.Context,
	arg params.DeployFromRepositoryArg,
) (params.DeployFromRepositoryInfo, []*params.PendingResourceUpload, []error) {
	api.logger.Tracef(ctx, "deployOneFromRepository(%s)", pretty.Sprint(arg))
	// Validate the args.
	dt, errs := api.validator.ValidateArg(ctx, arg)

	if len(errs) > 0 {
		// Surface advisory warnings (e.g. charm/model-type mismatch) even when
		// the deploy is rejected, so the user sees the context alongside the error.
		return params.DeployFromRepositoryInfo{Warnings: dt.warnings}, nil, errs
	}

	info := params.DeployFromRepositoryInfo{
		Architecture: dt.origin.Platform.Architecture,
		Base: params.Base{
			Name:    dt.origin.Platform.OS,
			Channel: dt.origin.Platform.Channel,
		},
		Channel:          dt.origin.Channel.String(),
		EffectiveChannel: nil,
		Name:             dt.applicationName,
		Revision:         dt.charmURL.Revision,
		Warnings:         dt.warnings,
	}
	if dt.dryRun {
		return info, nil, nil
	}

	// We don't yet currently support attaching storage to CAAS units.
	if api.modelType == coremodel.CAAS && len(dt.attachStorage) > 0 {
		err := apiservererrors.ParamsErrorf(
			params.CodeNotSupported,
			"attaching storage to CAAS units is not supported",
		)
		return info, nil, []error{err}
	}

	if len(dt.attachStorage) > 0 && dt.numUnits != 1 {
		err := apiservererrors.ParamsErrorf(
			params.CodeNotFound,
			"attaching existing storage can only be done when the number of units is 1",
		)
		return info, nil, []error{err}
	}

	// Dedupe the supplied input to avoid repeated work.
	storageTagsToAttach := slices.SortedFunc(
		slices.Values(dt.attachStorage),
		func(a, b names.StorageTag) int {
			return strings.Compare(a.String(), b.String())
		},
	)
	storageTagsToAttach = slices.Compact(storageTagsToAttach)

	// Storage UUIDs to attach to the new deployment's first unit.
	storageUUIDsToAttach := make(
		[]domainstorage.StorageInstanceUUID,
		0,
		len(storageTagsToAttach),
	)
	for _, storageTag := range storageTagsToAttach {
		storageUUID, err := api.storageService.GetStorageInstanceUUIDForID(
			ctx, storageTag.Id(),
		)

		if errors.Is(err, storageerrors.StorageInstanceNotFound) {
			err := apiservererrors.ParamsErrorf(
				params.CodeNotFound,
				"storage instance %q does not exist",
				storageTag.Id(),
			)
			return info, nil, []error{err}
		} else if err != nil {
			// Log the error instead of reporting verbatim to client
			api.logger.Warningf(
				ctx,
				"getting storage instance uuid for id %q during deploying application %q from repository: %s",
				arg.ApplicationName,
				err.Error(),
			)
			err = errors.Errorf(
				"getting information for storage instance %q", storageTag.Id(),
			)
			return info, nil, []error{err}
		}

		storageUUIDsToAttach = append(storageUUIDsToAttach, storageUUID)
	}

	applicationArg := applicationservice.AddApplicationArgs{
		ReferenceName: dt.charmURL.Name,
		// We always have download info for a charm from the charmhub store.
		DownloadInfo: &applicationcharm.DownloadInfo{
			Provenance:         applicationcharm.ProvenanceDownload,
			CharmhubIdentifier: dt.downloadInfo.CharmhubIdentifier,
			DownloadURL:        dt.downloadInfo.DownloadURL,
			DownloadSize:       dt.downloadInfo.DownloadSize,
		},
		ResolvedResources: dt.resolvedResources,
		EndpointBindings:  dt.endpoints,
		Devices:           arg.Devices,
		ApplicationStatus: &status.StatusInfo{
			Status: status.Unset,
			Since:  new(api.clock.Now()),
		},
		ApplicationConfig: dt.applicationConfig,
		ApplicationSettings: application.ApplicationSettings{
			Trust: dt.trust,
		},
		Constraints:               dt.constraints,
		StorageDirectiveOverrides: dt.storage,
	}

	var err error
	if api.modelType == coremodel.IAAS {
		unitArgs := api.makeIAASUnitArgs(dt, storageUUIDsToAttach)
		_, err = api.applicationService.CreateIAASApplication(
			ctx,
			dt.applicationName,
			dt.charm,
			dt.origin,
			applicationArg,
			unitArgs...,
		)
	} else {
		unitArgs := api.makeCAASunitArgs(dt, storageUUIDsToAttach)
		_, err = api.applicationService.CreateCAASApplication(
			ctx,
			dt.applicationName,
			dt.charm,
			dt.origin,
			applicationArg,
			unitArgs...,
		)
	}
	if err != nil {
		return info, nil, []error{
			handleApplicationDomainDeployError(errors.Trace(err)),
		}
	}

	return info, dt.resourcesToUpload, nil
}

func (v *DeployFromRepositoryAPI) makeIAASUnitArgs(
	dt deployTemplate,
	storageUUIDsToAttach []domainstorage.StorageInstanceUUID,
) []applicationservice.AddIAASUnitArg {
	unitArgs := make([]applicationservice.AddIAASUnitArg, 0, dt.numUnits)
	for i := range dt.numUnits {
		var unitPlacement *instance.Placement
		if i < len(dt.placement) {
			unitPlacement = dt.placement[i]
		}
		unitArg := applicationservice.AddIAASUnitArg{
			AddUnitArg: applicationservice.AddUnitArg{
				Placement: unitPlacement,
			},
		}

		if i == 0 {
			// We only support attaching storage when exactly 1 unit is being
			// created. This is due to the constraints faced in our facade
			// params. There is a check before this call which ensures that
			// exactly 1 unit is being created.
			//
			// Should we ever update our facade params we can support better
			// combinations and unit assignment.
			unitArg.StorageInstancesToAttach = storageUUIDsToAttach
		}
		unitArgs = append(unitArgs, unitArg)
	}

	return unitArgs
}

func (v *DeployFromRepositoryAPI) makeCAASunitArgs(
	dt deployTemplate,
	storageUUIDsToAttach []domainstorage.StorageInstanceUUID,
) []applicationservice.AddUnitArg {
	unitArgs := make([]applicationservice.AddUnitArg, 0, dt.numUnits)
	for i := range dt.numUnits {
		var unitPlacement *instance.Placement
		if i < len(dt.placement) {
			unitPlacement = dt.placement[i]
		}
		unitArg := applicationservice.AddUnitArg{
			Placement: unitPlacement,
		}

		if i == 0 {
			// We only support attaching storage when exactly 1 unit is being
			// created. This is due to the constraints faced in our facade
			// params. There is a check before this call which ensures that
			// exactly 1 unit is being created.
			//
			// Should we ever update our facade params we can support better
			// combinations and unit assignment.
			unitArg.StorageInstancesToAttach = storageUUIDsToAttach
		}
		unitArgs = append(unitArgs, unitArg)
	}

	return unitArgs
}

// resolveResources resolves and maps resources for deployment, handling input
// resource revisions or files. It validates existence in the charm repository
// and returns resolved resource details or an error.  Errors are not terminal,
// and will be collected and returned altogether.
func (v *deployFromRepositoryValidator) resolveResources(
	ctx context.Context,
	curl *charm.URL,
	origin corecharm.Origin,
	defaultRepositoryResources map[string]resource.Resource,
	deployResArg map[string]string,
	resMeta map[string]resource.Meta,
) (applicationservice.ResolvedResources, []*params.PendingResourceUpload, error) {
	var resourcesToUpload []*params.PendingResourceUpload
	// resourcesNeedingResolution contains resources that cannot be satisfied
	// directly from the resolved charm revision. This includes:
	//   - explicit CLI overrides, either as a revision or a local file
	//   - resources missing from defaultRepositoryResources
	var resourcesNeedingResolution []resource.Resource
	// resolvedResourcesByName holds the final resource choice keyed by name so
	// we can merge defaults and overrides, then emit results in stable order.
	resolvedResourcesByName := make(map[string]resource.Resource, len(resMeta))

	// Preserve a deterministic output order for callers and tests.
	resourceNames := make([]string, 0, len(resMeta))
	for name := range resMeta {
		resourceNames = append(resourceNames, name)
	}
	sort.Strings(resourceNames)

	// Walk the charm metadata and decide, per resource, whether we can reuse the
	// resolved charm revision's co-released resource, or whether we need the
	// repository to resolve an explicit override.
	for _, name := range resourceNames {
		meta := resMeta[name]
		resourceToResolve := resource.Resource{
			Meta:     meta,
			Origin:   resource.OriginStore,
			Revision: -1,
		}
		if deployValue, ok := deployResArg[name]; ok {
			// Resource flag is used on the cli, either a resource revision, or a filename.
			providedRev, err := strconv.Atoi(deployValue)
			if err != nil {
				// A file is coming from the client.
				resourceToResolve.Origin = resource.OriginUpload

				// Record resources that the client needs to upload.
				resourcesToUpload = append(resourcesToUpload, &params.PendingResourceUpload{
					Name:     meta.Name,
					Type:     meta.Type.String(),
					Filename: deployValue,
				})
			} else {
				// A specific store revision is requested by the client.
				resourceToResolve.Revision = providedRev
			}
			resourcesNeedingResolution = append(resourcesNeedingResolution, resourceToResolve)
			continue
		}

		if res, ok := defaultRepositoryResources[name]; ok {
			// ResolveForDeploy already gave us the co-released resource for the
			// resolved charm revision, so reuse it directly.
			resolvedResourcesByName[name] = res
			continue
		}

		// No explicit override and no co-released resource available: ask the
		// repository to determine the best matching resource revision.
		resourcesNeedingResolution = append(resourcesNeedingResolution, resourceToResolve)
	}

	if len(resourcesNeedingResolution) > 0 {
		// Resolve any outstanding resource selections against the repository.
		repo, err := v.getCharmRepository(ctx)
		if err != nil {
			return nil, nil, errors.Trace(err)
		}
		resolvedResources, resolveErr := repo.ResolveResources(ctx, resourcesNeedingResolution, corecharm.CharmID{URL: curl, Origin: origin})
		if resolveErr != nil {
			return nil, nil, resolveErr
		}
		for _, res := range resolvedResources {
			resolvedResourcesByName[res.Name] = res
		}
	}

	// Convert the selected resources into the format expected by the
	// application service, preserving deterministic ordering.
	result := make(applicationservice.ResolvedResources, 0, len(resourceNames))
	for _, name := range resourceNames {
		res, ok := resolvedResourcesByName[name]
		if !ok {
			continue
		}
		var revision *int
		if res.Revision >= 0 {
			revision = &res.Revision
		}
		result = append(result, applicationservice.ResolvedResource{
			Name:     res.Name,
			Origin:   res.Origin,
			Revision: revision,
		})
	}
	return result, resourcesToUpload, nil
}

type deployTemplate struct {
	trust             bool
	applicationName   string
	attachStorage     []names.StorageTag
	charm             charm.Charm
	applicationConfig charm.Config
	charmURL          *charm.URL
	constraints       constraints.Value
	endpoints         map[string]network.SpaceName
	dryRun            bool
	force             bool
	numUnits          int
	origin            corecharm.Origin
	placement         []*instance.Placement
	resources         map[string]string
	storage           map[string]applicationservice.StorageDirectiveOverrides
	resourcesToUpload []*params.PendingResourceUpload
	resolvedResources applicationservice.ResolvedResources
	downloadInfo      corecharm.DownloadInfo
	warnings          []string
}

type validatorConfig struct {
	charmhubHTTPClient facade.HTTPClient
	caasBroker         CaasBrokerInterface
	modelInfo          coremodel.ModelInfo
	modelConfigService ModelConfigService
	applicationService ApplicationService
	machineService     MachineService
	storageService     StorageService
	logger             corelogger.Logger
}

func makeDeployFromRepositoryValidator(ctx context.Context, cfg validatorConfig) DeployFromRepositoryValidator {
	v := &deployFromRepositoryValidator{
		charmhubHTTPClient: cfg.charmhubHTTPClient,
		modelInfo:          cfg.modelInfo,
		modelConfigService: cfg.modelConfigService,
		applicationService: cfg.applicationService,
		machineService:     cfg.machineService,
		storageService:     cfg.storageService,
		newCharmHubRepository: func(cfg repository.CharmHubRepositoryConfig) (corecharm.Repository, error) {
			return repository.NewCharmHubRepository(cfg)
		},
		logger: cfg.logger,
	}
	if cfg.modelInfo.Type == coremodel.CAAS {
		return &caasDeployFromRepositoryValidator{
			caasBroker:     cfg.caasBroker,
			storageService: cfg.storageService,
			validator:      v,
			caasPrecheckFunc: func(dt deployTemplate) error {
				attachStorage := make([]string, len(dt.attachStorage))
				for i, tag := range dt.attachStorage {
					attachStorage[i] = tag.Id()
				}
				cdp := caasDeployParams{
					applicationName: dt.applicationName,
					attachStorage:   attachStorage,
					charm:           dt.charm,
					placement:       dt.placement,
				}
				return cdp.precheck(ctx, v.modelConfigService, cfg.storageService, cfg.caasBroker)
			},
		}
	}
	return &iaasDeployFromRepositoryValidator{
		validator: v,
	}
}

type deployFromRepositoryValidator struct {
	modelInfo          coremodel.ModelInfo
	modelConfigService ModelConfigService
	applicationService ApplicationService
	machineService     MachineService
	storageService     StorageService

	// For testing using mocks.
	newCharmHubRepository func(repository.CharmHubRepositoryConfig) (corecharm.Repository, error)
	charmhubHTTPClient    facade.HTTPClient

	logger corelogger.Logger
}

// Validating arguments to deploy a charm.
// General (see deployFromRepositoryValidator)
//   - Resolve the charm and ensure it exists in a repository
//   - Ensure supplied resources exist
//   - Find repository resources to be used.
//   - Check machine placement against current deployment - does not include
//     the caas check below.
//   - Find a charm to match the provided name and architecture at a minimum,
//     and base, revision, and channel if provided.
//   - Does the charm already exist in juju? If so use it, rather than
//     attempting downloading.
//   - Check endpoint bindings against existing
//   - Subordinates may not have constraints nor numunits specified
//   - Supplied charm config must validate against config defined in the charm.
//   - Check charm assumptions against the controller config, defined in core
//     assumes featureset.
//   - Check minimum juju version against current as defined in charm.
//   - NumUnits must be 1 if AttachedStorage used
//   - CharmOrigin validation, see common.ValidateCharmOrigin
//   - Manual deploy of the controller charm (juju-controller or
//     juju-controller-k8s) not allowed.
//
// IAAS specific (see iaasDeployFromRepositoryValidator)
// CAAS specific (see caasDeployFromRepositoryValidator)
//
// validateDeployFromRepositoryArgs does validation of all provided
// arguments. Returned is a deployTemplate which contains validated
// data necessary to deploy the application.
// Where possible, errors will be grouped and returned as a list.
//
// TODO(juju 5): Push this into the service layer
func (v *deployFromRepositoryValidator) validate(ctx context.Context, arg params.DeployFromRepositoryArg) (deployTemplate, []error) {
	errs := make([]error, 0)

	if err := checkMachinePlacement(arg.Placement); err != nil {
		errs = append(errs, err)
	}

	// get the charm data to validate against, either a previously deployed
	// charm or the essential metadata from a charm to be async downloaded.
	charmResult, err := v.getCharm(ctx, arg)
	if err != nil {
		// return any errors here, there is no need to continue with
		// validation if we cannot find the charm.
		return deployTemplate{}, append(errs, err)
	}

	// Various checks of the resolved charm against the arg provided.
	dt, rcErrs := v.resolvedCharmValidation(ctx, charmResult.Charm, arg)
	if len(rcErrs) > 0 {
		errs = append(errs, rcErrs...)
	}

	dt.charmURL = charmResult.CharmURL
	dt.dryRun = arg.DryRun
	dt.force = arg.Force
	dt.origin = charmResult.Origin
	dt.placement = arg.Placement
	if len(arg.EndpointBindings) > 0 {
		dt.endpoints = transformBindings(arg.EndpointBindings)
	}

	dt.storage, err = storageDirectives(ctx, v.storageService, arg.Storage)
	if err != nil {
		errs = append(errs, err)
	}

	// Resolve resources and validate against the charm metadata.
	resources, resourcesToUpload, resolveResErr := v.resolveResources(ctx, dt.charmURL, dt.origin, charmResult.RepositoryResources, dt.resources, charmResult.Charm.Meta().Resources)
	if resolveResErr != nil {
		errs = append(errs, resolveResErr)
	}
	dt.resourcesToUpload = resourcesToUpload
	dt.resolvedResources = resources

	dt.downloadInfo = charmResult.DownloadInfo

	if v.logger.IsLevelEnabled(corelogger.TRACE) {
		v.logger.Tracef(ctx, "validateDeployFromRepositoryArgs returning: %s", pretty.Sprint(dt))
	}
	return dt, errs
}

func validateAndParseAttachStorage(input []string, numUnits int) ([]names.StorageTag, []error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > 0 && numUnits != 1 {
		return nil, []error{errors.Errorf("AttachStorage is non-empty, but NumUnits is %d", numUnits)}
	}
	// Parse storage tags in AttachStorage.
	attachStorage := make([]names.StorageTag, len(input))
	errs := make([]error, 0)
	for i, stor := range input {
		if names.IsValidStorage(stor) {
			attachStorage[i] = names.NewStorageTag(stor)
		} else {
			errs = append(errs, errors.NotValidf("storage name %q", stor))
		}
	}
	return attachStorage, errs
}

// modelTypeMismatch checks the charm's type against the model type: a
// Kubernetes charm on a machine model is rejected with an error, while a
// charm declaring no containers on a Kubernetes model only yields an advisory
// warning, which is also logged for clients that do not render result
// warnings.
func (v *deployFromRepositoryValidator) modelTypeMismatch(ctx context.Context, meta *charm.Meta) (string, error) {
	if meta == nil {
		return "", nil
	}
	warning, err := meta.ModelMismatch(v.modelInfo.Type == coremodel.CAAS, v.modelInfo.Name)
	if warning != "" {
		v.logger.Warningf(ctx, "%s", warning)
	}
	return warning, err
}

func (v *deployFromRepositoryValidator) resolvedCharmValidation(ctx context.Context, resolvedCharm charm.Charm, arg params.DeployFromRepositoryArg) (deployTemplate, []error) {
	errs := make([]error, 0)

	var cons constraints.Value
	var numUnits int
	if resolvedCharm.Meta().Subordinate {
		if arg.NumUnits != nil && *arg.NumUnits != 0 && constraints.IsEmpty(&arg.Cons) {
			numUnits = 0
		}
		if !constraints.IsEmpty(&arg.Cons) {
			errs = append(
				errs,
				internalerrors.Errorf(
					"subordinate application must be deployed without constraints, not %q",
					arg.Cons),
			)
		}
	} else if resolvedCharm.Meta().Unitless {
		// Unitless-only charms run controller-side scriptlets instead of
		// unit hooks, so they are deployed without units. The juju client
		// defaults num units to 1, so a request for a single unit without
		// placement is the default and is deployed without units.
		if (arg.NumUnits != nil && *arg.NumUnits > 1) || len(arg.Placement) > 0 {
			errs = append(
				errs,
				internalerrors.New(
					"cannot use --num-units or --to with unitless application"),
			)
		}
		if !constraints.IsEmpty(&arg.Cons) {
			errs = append(
				errs,
				internalerrors.Errorf(
					"unitless application must be deployed without constraints, not %q",
					arg.Cons),
			)
		}
		numUnits = 0
	} else {
		cons = arg.Cons

		// If the charm specifies a unique architecture, ensure that is set in
		// the constraints. Charmhub handles any existing arch constraints.
		if !cons.HasArch() {
			arches := set.NewStrings()
			for _, base := range resolvedCharm.Manifest().Bases {
				for _, arch := range base.Architectures {
					arches.Add(arch)
				}
			}
			if arches.Size() == 1 {
				cons.Arch = &arches.Values()[0]
			} else {
				v.logger.Warningf(ctx, "charm supports multiple architectures, unable to determine which to deploy to")
			}
		}

		if arg.NumUnits != nil {
			numUnits = *arg.NumUnits
		} else {
			// The juju client defaults num units to 1. Ensure that a
			// charm deployed by any client has at least one if no
			// number provided.
			numUnits = 1
		}
	}

	// appNameForConfig is the application name used in a config file.
	// It is based on user knowledge and either the charm or application
	// name from the cli.
	appNameForConfig := arg.CharmName
	if arg.ApplicationName != "" {
		appNameForConfig = arg.ApplicationName
	}
	trustFromYAML, applicationConfig, err := parseApplicationConfig(appNameForConfig, nil, arg.ConfigYAML)
	if err != nil {
		errs = append(errs, err)
	}

	if err := jujuversion.CheckJujuMinVersion(resolvedCharm.Meta().MinJujuVersion, jujuversion.Current); err != nil {
		errs = append(errs, err)
	}

	// The appName is subtly different from the application config name.
	// The charm name in the metadata can be different from the charm
	// name used to deploy a charm.
	appName := resolvedCharm.Meta().Name
	if arg.ApplicationName != "" {
		appName = arg.ApplicationName
	}

	// Enforce "assumes" requirements if the feature flag is enabled.
	if err := assertCharmAssumptions(ctx, v.applicationService, resolvedCharm.Meta().Assumes); err != nil {
		if !errors.Is(err, errors.NotSupported) || !arg.Force {
			errs = append(errs, err)
		}
		v.logger.Warningf(ctx, "proceeding with deployment of application even though the charm feature requirements could not be met as --force was specified")
	}

	// A Kubernetes charm can never run its workload on a machine model, so it
	// is rejected outright unless --force is given; the inverse direction
	// cannot be determined with certainty, so it only warns.
	warning, mismatchErr := v.modelTypeMismatch(ctx, resolvedCharm.Meta())
	if mismatchErr != nil {
		if !arg.Force {
			errs = append(errs, mismatchErr)
		} else {
			v.logger.Warningf(ctx, "proceeding with deployment of application even though the charm and model types do not match as --force was specified")
		}
	}
	var warnings []string
	if warning != "" {
		warnings = []string{warning}
	}

	dt := deployTemplate{
		trust:             arg.Trust || trustFromYAML,
		applicationName:   appName,
		charm:             resolvedCharm,
		applicationConfig: applicationConfig,
		constraints:       cons,
		numUnits:          numUnits,
		resources:         arg.Resources,
		warnings:          warnings,
	}

	return dt, errs
}

type caasDeployFromRepositoryValidator struct {
	validator *deployFromRepositoryValidator

	caasBroker     CaasBrokerInterface
	storageService StorageService

	// Needed for testing. caasDeployTemplate precheck functionality tested
	// elsewhere
	caasPrecheckFunc func(deployTemplate) error
}

// ValidateArg performs CAAS specific validation of arguments to deploy a charm
//   - Storage is not allowed
//   - Only 1 value placement allowed
//   - Block storage is not allowed
//   - Check the ServiceTypeConfigKey value is valid and find a translation
//     of types
//   - Check kubernetes model config values against the kubernetes cluster
//     in use
//   - Check the charm's min version against the caasVersion
func (v caasDeployFromRepositoryValidator) ValidateArg(ctx context.Context, arg params.DeployFromRepositoryArg) (deployTemplate, []error) {
	dt, errs := v.validator.validate(ctx, arg)
	if len(errs) > 0 {
		return dt, errs
	}
	if charm.MetaFormat(dt.charm) == charm.FormatV1 {
		errs = append(errs, errors.NotSupportedf("deploying format v1 charm %q", arg.CharmName))
	}
	// TODO
	// Convert dt.applicationConfig from Config to a map[string]string.
	// Config across the wire as a map[string]string no longer exists for
	// deploy. How to get the caas provider config here?
	if err := v.caasPrecheckFunc(dt); err != nil {
		errs = append(errs, err)
	}

	attachStorage, attachStorageErrs := validateAndParseAttachStorage(arg.AttachStorage, dt.numUnits)
	if len(attachStorageErrs) > 0 {
		errs = append(errs, attachStorageErrs...)
	}
	dt.attachStorage = attachStorage
	return dt, errs
}

type iaasDeployFromRepositoryValidator struct {
	validator *deployFromRepositoryValidator
}

// ValidateArg validates DeployFromRepositoryArg from an iaas perspective.
// First checking the common validation, then any validation specific to
// iaas charms.
func (v iaasDeployFromRepositoryValidator) ValidateArg(ctx context.Context, arg params.DeployFromRepositoryArg) (deployTemplate, []error) {
	dt, errs := v.validator.validate(ctx, arg)
	if len(errs) > 0 {
		return dt, errs
	}
	attachStorage, attachStorageErrs := validateAndParseAttachStorage(arg.AttachStorage, dt.numUnits)
	if len(attachStorageErrs) > 0 {
		errs = append(errs, attachStorageErrs...)
	}
	dt.attachStorage = attachStorage
	return dt, errs
}

func (v *deployFromRepositoryValidator) createOrigin(ctx context.Context, arg params.DeployFromRepositoryArg) (*charm.URL, corecharm.Origin, bool, error) {
	path, err := charm.EnsureSchema(arg.CharmName, charm.CharmHub)
	if err != nil {
		return nil, corecharm.Origin{}, false, err
	}
	curl, err := charm.ParseURL(path)
	if err != nil {
		return nil, corecharm.Origin{}, false, err
	}
	if arg.Revision != nil {
		curl = curl.WithRevision(*arg.Revision)
	}
	if !charm.CharmHub.Matches(curl.Schema) {
		return nil, corecharm.Origin{}, false, errors.Errorf("unknown schema for charm URL %q", curl.String())
	}
	channelStr := corecharm.DefaultChannelString
	if arg.Channel != nil && *arg.Channel != "" {
		channelStr = *arg.Channel
	}
	channel, err := charm.ParseChannelNormalize(channelStr)
	if err != nil {
		return nil, corecharm.Origin{}, false, err
	}

	plat, usedModelDefaultBase, err := v.deducePlatform(ctx, arg)
	if err != nil {
		return nil, corecharm.Origin{}, false, err
	}

	origin := corecharm.Origin{
		Channel:  &channel,
		Platform: plat,
		Revision: arg.Revision,
		Source:   corecharm.CharmHub,
	}
	return curl, origin, usedModelDefaultBase, nil
}

// deducePlatform returns a platform for initial resolveCharm call.
// At minimum, it must contain an architecture.
// Platform is determined by the args: architecture constraint and provided
// base. Or from the model default architecture and base.
// - If no base provided, use model default base.
// - If no model default base, will be determined later.
// - If no architecture provided, use model default. Fallback
// to DefaultArchitecture.
//
// Then check for the platform of any machine scoped placement directives.
// Use that for the platform if no base provided by the user.
// Return an error if the placement platform and user provided base do not
// match.
func (v *deployFromRepositoryValidator) deducePlatform(ctx context.Context, arg params.DeployFromRepositoryArg) (corecharm.Platform, bool, error) {
	argBase := arg.Base
	var usedModelDefaultBase bool

	// ResolveApplicationConstraints handles falling back to the model
	// constraints.
	// This isn't ideal, because we resolve the constraints later within the
	// service, but we need to calculate the arch here correctly to ensure we
	// resolve the correct charm from charmhub. Ideally, this whole package
	// would be pushed into the service layer.
	resolvedCons, err := v.applicationService.ResolveApplicationConstraints(ctx, arg.Cons)
	if err != nil {
		return corecharm.Platform{}, usedModelDefaultBase, internalerrors.Errorf("resolving application constraints: %w", err)
	}
	platform := corecharm.Platform{}
	if resolvedCons.Arch != nil {
		platform.Architecture = *resolvedCons.Arch
	}

	if argBase != nil {
		base, err := corebase.ParseBase(argBase.Name, argBase.Channel)
		if err != nil {
			return corecharm.Platform{}, usedModelDefaultBase, err
		}
		platform.OS = base.OS
		platform.Channel = base.Channel.String()
	}

	placementPlatform, placementsMatch, err := v.platformFromPlacement(ctx, arg.Placement)
	if err != nil {
		return corecharm.Platform{}, usedModelDefaultBase, err
	}
	// No machine scoped placement to match, return after checking
	// if using default model base.
	if placementPlatform == nil {
		return v.modelDefaultBase(ctx, platform)
	}
	// There can be only 1 platform.
	if !placementsMatch {
		return corecharm.Platform{}, usedModelDefaultBase, errors.BadRequestf("bases of existing placement machines do not match each other")
	}

	// No base args provided. Use the placement platform to deploy.
	if argBase == nil {
		v.logger.Tracef(ctx, "using placement platform %q to deploy", placementPlatform.String())
		return *placementPlatform, usedModelDefaultBase, nil
	}

	// Check that the placement platform and the derived platform match
	// when a base is supplied. There is no guarantee that all placement
	// directives are machine scoped.
	if (platform.OS == "" || platform.OS == placementPlatform.OS) &&
		(platform.Channel == "" || platform.Channel == placementPlatform.Channel) &&
		(platform.Architecture == "" || platform.Architecture == placementPlatform.Architecture) {
		return *placementPlatform, usedModelDefaultBase, nil
	}

	if usedModelDefaultBase {
		err = fmt.Errorf("base from placements, %q, does not match model default base %q", placementPlatform.String(), platform.String())
	} else {
		err = fmt.Errorf("base from placements, %q, does not match requested base %q", placementPlatform.String(), platform.String())
	}
	return corecharm.Platform{}, usedModelDefaultBase, err

}

func (v *deployFromRepositoryValidator) modelDefaultBase(ctx context.Context, p corecharm.Platform) (corecharm.Platform, bool, error) {
	// No provided platform channel, check model defaults.
	if p.Channel != "" {
		return p, false, nil
	}
	mCfg, err := v.modelConfigService.ModelConfig(ctx)
	if err != nil {
		return p, false, nil
	}
	db, ok := mCfg.DefaultBase()
	if !ok {
		return p, false, nil
	}
	defaultBase, err := corebase.ParseBaseFromString(db)
	if err != nil {
		return corecharm.Platform{}, false, err
	}
	p.OS = defaultBase.OS
	p.Channel = defaultBase.Channel.String()
	return p, true, nil
}

// platformFromPlacement attempts to choose a platform to deploy with based on the
// machine scoped placement values provided by the user. The platform for all provided
// machines much match.
func (v *deployFromRepositoryValidator) platformFromPlacement(ctx context.Context, placements []*instance.Placement) (*corecharm.Platform, bool, error) {
	if len(placements) == 0 {
		return nil, false, nil
	}

	machines := make(map[machine.Name]machine.UUID, 0)
	var machineScopeCnt int
	// Find which machines in placement actually exist.
	for _, placement := range placements {
		if placement.Scope != instance.MachineScope {
			continue
		}
		machineScopeCnt += 1

		machineName := machine.Name(placement.Directive)
		machineUUID, err := v.machineService.GetMachineUUID(ctx, machineName)
		if errors.Is(err, machineerrors.MachineNotFound) {
			return nil, false, fmt.Errorf("machine %q not started, please retry when started", machineName)
		} else if err != nil {
			return nil, false, err
		}

		machines[machineName] = machineUUID
	}

	if machineScopeCnt == 0 {
		// Not all placements refer to actual machines, no need to continue.
		v.logger.Tracef(ctx, "no machine scoped directives found in placements")
		return nil, false, nil
	}

	// Gather platforms for existing machines
	var platform corecharm.Platform
	// Use a set to determine if all the machines have the same platform.
	platStrings := set.NewStrings()
	for machineName, machineUUID := range machines {
		hc, err := v.machineService.GetHardwareCharacteristics(ctx, machineUUID)
		if err != nil {
			return nil, false, err
		}
		mArch := hc.Arch
		if mArch == nil {
			return nil, false, fmt.Errorf("machine %q has no saved architecture", machineName)
		}

		machineBase, err := v.machineService.GetMachineBase(ctx, machineName)
		if err != nil {
			return nil, false, err
		}

		platString := fmt.Sprintf("%s/%s/%s", *mArch, machineBase.OS, machineBase.Channel)
		p, err := corecharm.ParsePlatformNormalize(platString)
		if err != nil {
			return nil, false, err
		}
		platform = p
		platStrings.Add(p.String())
	}
	if platStrings.Size() != 1 {
		v.logger.Errorf(ctx, "mismatched platforms for machine scoped placements %s", platStrings.SortedValues())
	}

	return &platform, platStrings.Size() == 1, nil
}

func (v *deployFromRepositoryValidator) resolveCharm(ctx context.Context, curl *charm.URL, requestedOrigin corecharm.Origin, force, usedModelDefaultBase bool, cons constraints.Value) (corecharm.ResolvedDataForDeploy, error) {
	repo, err := v.getCharmRepository(ctx)
	if err != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
	}

	// ResolveForDeploy returns the resources co-released with the resolved
	// charm revision in resolvedData.Resources. These are threaded through
	// charmResult.RepositoryResources into resolveResources, where they are
	// used directly when the caller supplies no resource overrides — avoiding
	// a separate ResolveResources call and ensuring the resource revisions
	// match the charm revision rather than the channel tip.
	resolvedData, resolveErr := repo.ResolveForDeploy(ctx, corecharm.CharmID{URL: curl, Origin: requestedOrigin})
	if corecharm.IsUnsupportedBaseError(resolveErr) {
		if !force {
			msg := fmt.Sprintf("%v. Use --force to deploy the charm anyway.", resolveErr)
			if usedModelDefaultBase {
				msg += " Used the default-base."
			}
			return corecharm.ResolvedDataForDeploy{}, errors.New(msg)
		}
	} else if resolveErr != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(resolveErr)
	}
	resolvedOrigin := &resolvedData.EssentialMetadata.ResolvedOrigin

	// TODO(CodingCookieRookie): Retrieve model constraints to be used later

	// The charmhub API can return "all" for architecture as it's not a real
	// arch we don't know how to correctly model it. "all " doesn't mean use the
	// default arch, it means use any arch which isn't quite the same. So if we
	// do get "all" we should see if there is a clean way to resolve it.
	if resolvedOrigin.Platform.Architecture == "all" {
		// TODO(CodingCookieRookie): Retrieve the model constraint architecture from dqlite and use it
		// as the first arg in constraints.ArchOrDefault instead of DefaultArchitecture
		resolvedOrigin.Platform.Architecture = arch.DefaultArchitecture
	}

	var requestedBase corebase.Base
	if requestedOrigin.Platform.OS != "" {
		// The requested base has either been specified directly as a
		// base argument, or via model config DefaultBase, to be
		// part of the requestedOrigin.
		var err error
		requestedBase, err = corebase.ParseBase(requestedOrigin.Platform.OS, requestedOrigin.Platform.Channel)
		if err != nil {
			return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
		}
	}

	modelCfg, err := v.modelConfigService.ModelConfig(ctx)
	if err != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
	}
	supportedBases, err := corebase.ParseManifestBases(resolvedData.EssentialMetadata.Manifest.Bases)
	if err != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
	}
	bsCfg := corecharm.SelectorConfig{
		Config:              modelCfg,
		Force:               force,
		Logger:              v.logger,
		RequestedBase:       requestedBase,
		SupportedCharmBases: supportedBases,
		WorkloadBases:       corebase.WorkloadBases(),
		// TODO(CodingCookieRookie): Refactor UsingImageID to depend on model constraints HasImageID attribute as well
		UsingImageID: cons.HasImageID(),
	}
	selector, err := corecharm.ConfigureBaseSelector(bsCfg)
	if err != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
	}
	// Get the base to use.
	base, err := selector.CharmBase()
	if corecharm.IsUnsupportedBaseError(err) {
		msg := fmt.Sprintf("%v. Use --force to deploy the charm anyway.", err)
		if usedModelDefaultBase {
			msg += " Used the default-base."
		}
		return corecharm.ResolvedDataForDeploy{}, errors.New(msg)
	} else if err != nil {
		return corecharm.ResolvedDataForDeploy{}, errors.Trace(err)
	}
	v.logger.Tracef(ctx, "Using base %q from %v to deploy %v", base, supportedBases, curl)

	resolvedOrigin.Platform.OS = base.OS
	// Avoid using Channel.String() here instead of Channel.Track for the Platform.Channel,
	// because String() will return "track/risk" if the channel's risk is non-empty
	resolvedOrigin.Platform.Channel = base.Channel.Track

	return resolvedData, nil
}

type charmResult struct {
	CharmURL     *charm.URL
	Origin       corecharm.Origin
	Charm        charm.Charm
	DownloadInfo corecharm.DownloadInfo
	// RepositoryResources is a map of resource name to resource.Resource
	// for all resources defined in the charm's metadata.
	RepositoryResources map[string]resource.Resource
}

// getCharm returns the charm being deployed. Either it already has been
// used once, and we get the data from state. Or we get the essential metadata.
func (v *deployFromRepositoryValidator) getCharm(ctx context.Context, arg params.DeployFromRepositoryArg) (charmResult, error) {
	initialCurl, requestedOrigin, usedModelDefaultBase, err := v.createOrigin(ctx, arg)
	if err != nil {
		return charmResult{}, errors.Trace(err)
	}
	v.logger.Tracef(ctx, "from createOrigin: %s, %s", initialCurl, pretty.Sprint(requestedOrigin))

	// The controller charm publishes as the juju-controller and
	// juju-controller-k8s Charmhub packages; neither may be deployed
	// manually. Blocking the requested package, rather than any charm
	// carrying the controller charm's metadata name, leaves unrelated
	// charms named "controller" deployable.
	if initialCurl.Name == bootstrap.ControllerCharmName ||
		initialCurl.Name == bootstrap.ControllerCharmNameK8s {
		return charmResult{}, errors.NotSupportedf("manual deploy of the controller charm")
	}

	// Fetch the essential metadata that we require to deploy the charm
	// without downloading the full archive. The remaining metadata will
	// be populated once the charm gets downloaded.
	resolvedData, err := v.resolveCharm(ctx, initialCurl, requestedOrigin, arg.Force, usedModelDefaultBase, arg.Cons)
	if err != nil {
		return charmResult{}, errors.Trace(err)
	}
	essentialMetadata := resolvedData.EssentialMetadata
	resolvedOrigin := essentialMetadata.ResolvedOrigin
	v.logger.Tracef(ctx, "from resolveCharm: %s, %s", resolvedData.URL, pretty.Sprint(resolvedOrigin))
	if resolvedOrigin.Type != "charm" {
		return charmResult{}, errors.BadRequestf("%q is not a charm", arg.CharmName)
	}

	resolvedCharm := corecharm.NewCharmInfoAdaptor(essentialMetadata)

	// Check if a charm already exists for this charm URL. If so, the
	// charm has already been queued for download so this is a no-op. We
	// still need to resolve and return back a suitable origin as charmhub
	// may refer to the same blob using the same revision in different
	// channels.
	charmSource, err := applicationcharm.ParseCharmSchema(charm.Schema(resolvedData.URL.Schema))
	if err != nil {
		return charmResult{}, errors.Trace(err)
	}
	deployedCharm, _, _, err := v.applicationService.GetCharm(ctx, applicationcharm.CharmLocator{
		Name:     resolvedData.URL.Name,
		Revision: resolvedData.URL.Revision,
		Source:   charmSource,
	})
	if errors.Is(err, applicationerrors.CharmNotFound) {
		return charmResult{
			CharmURL:            resolvedData.URL,
			Origin:              resolvedOrigin,
			Charm:               resolvedCharm,
			DownloadInfo:        essentialMetadata.DownloadInfo,
			RepositoryResources: resolvedData.Resources,
		}, nil
	} else if err != nil {
		return charmResult{}, errors.Trace(err)
	}
	return charmResult{
		CharmURL:            resolvedData.URL,
		Origin:              resolvedOrigin,
		Charm:               deployedCharm,
		DownloadInfo:        essentialMetadata.DownloadInfo,
		RepositoryResources: resolvedData.Resources,
	}, nil

}

func (v *deployFromRepositoryValidator) getCharmRepository(ctx context.Context) (corecharm.Repository, error) {
	modelCfg, err := v.modelConfigService.ModelConfig(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}
	charmhubURL, _ := modelCfg.CharmHubURL()

	return v.newCharmHubRepository(repository.CharmHubRepositoryConfig{
		Logger:             v.logger,
		CharmhubHTTPClient: v.charmhubHTTPClient,
		CharmhubURL:        charmhubURL,
	})
}

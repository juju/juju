// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelmanager

import (
	"context"
	"fmt"
	"maps"
	"time"

	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"gopkg.in/yaml.v2"

	"github.com/juju/juju/apiserver/authentication"
	commonmodel "github.com/juju/juju/apiserver/common/model"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	"github.com/juju/juju/cloud"
	coreagentbinary "github.com/juju/juju/core/agentbinary"
	"github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/core/semversion"
	corestatus "github.com/juju/juju/core/status"
	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/domain/access"
	accesserrors "github.com/juju/juju/domain/access/errors"
	clouderrors "github.com/juju/juju/domain/cloud/errors"
	credentialerrors "github.com/juju/juju/domain/credential/errors"
	"github.com/juju/juju/domain/model"
	modelerrors "github.com/juju/juju/domain/model/errors"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/environs/config"
	internalerrors "github.com/juju/juju/internal/errors"
	internallogger "github.com/juju/juju/internal/logger"
	"github.com/juju/juju/internal/secrets/provider/kubernetes"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/rpc/params"
)

var (
	logger = internallogger.GetLogger("juju.apiserver.modelmanager")
)

// ModelStatusAPI is the interface for the model status API.
type ModelStatusAPI interface {
	ModelStatus(ctx context.Context, req params.Entities) (params.ModelStatusResults, error)
}

// ModelManagerAPIV10 implements the model manager V10.
type ModelManagerAPIV10 struct {
	*ModelManagerAPI
}

// ModelManagerAPI implements the model manager interface and is
// the concrete implementation of the api end point.
type ModelManagerAPI struct {
	ModelStatusAPI

	// Access control.
	authorizer facade.Authorizer
	isAdmin    bool
	apiUser    names.UserTag

	getBlockChecker BlockCheckerGetter

	// Services required by the model manager.
	accessService            AccessService
	domainServicesGetter     DomainServicesGetter
	applicationService       ApplicationService
	credentialService        CredentialService
	cloudService             CloudService
	ephemeralProviderFactory providertracker.EphemeralProviderFactory
	modelService             ModelService
	modelDefaultsService     ModelDefaultsService
	secretBackendService     SecretBackendService
	removalService           RemovalService

	store objectstore.ObjectStore

	controllerUUID      uuid.UUID
	controllerModelUUID coremodel.UUID
}

// NewModelManagerAPI creates a new api server endpoint for managing
// models.
func NewModelManagerAPI(
	isAdmin bool,
	apiUser names.UserTag,
	modelStatusAPI ModelStatusAPI,
	controllerUUID uuid.UUID,
	controllerModelUUID coremodel.UUID,
	services Services,
	blockChecker BlockCheckerGetter,
	authorizer facade.Authorizer,
) *ModelManagerAPI {

	return &ModelManagerAPI{
		ModelStatusAPI: modelStatusAPI,

		getBlockChecker: blockChecker,
		authorizer:      authorizer,
		apiUser:         apiUser,
		isAdmin:         isAdmin,

		domainServicesGetter:     services.DomainServicesGetter,
		credentialService:        services.CredentialService,
		cloudService:             services.CloudService,
		ephemeralProviderFactory: services.EphemeralProviderFactory,
		modelService:             services.ModelService,
		modelDefaultsService:     services.ModelDefaultsService,
		accessService:            services.AccessService,
		secretBackendService:     services.SecretBackendService,
		removalService:           services.RemovalService,
		applicationService:       services.ApplicationService,
		store:                    services.ObjectStore,

		controllerUUID:      controllerUUID,
		controllerModelUUID: controllerModelUUID,
	}
}

// authCheck checks if the user is acting on their own behalf, or if they
// are an administrator acting on behalf of another user.
func (m *ModelManagerAPI) authCheck(ctx context.Context, user names.UserTag) error {
	if m.isAdmin {
		logger.Tracef(ctx, "%q is a controller admin", m.apiUser.Id())
		return nil
	}

	// We can't just compare the UserTags themselves as the provider part
	// may be unset, and gets replaced with 'local'. We must compare against
	// the Canonical value of the user tag.
	if m.apiUser == user {
		return nil
	}
	return apiservererrors.ErrPerm
}

// ConfigSource describes a type that is able to provide config.
// Abstracted primarily for testing.
type ConfigSource interface {
	Config() (*config.Config, error)
}

func (m *ModelManagerAPI) checkAddModelPermission(ctx context.Context, cloudTag names.CloudTag) (bool, error) {
	if err := m.authorizer.HasPermission(ctx, permission.AddModelAccess, cloudTag); !m.isAdmin && err != nil {
		return false, errors.Trace(err)
	}
	return true, nil
}

// reloadSpaces wraps the call to ReloadSpaces and its returned errors.
func reloadSpaces(ctx context.Context, modelNetworkService NetworkService) error {
	if err := modelNetworkService.ReloadSpaces(ctx); err != nil {
		if errors.Is(err, errors.NotSupported) {
			logger.Debugf(ctx, "Not performing spaces load on a non-networking environment")
		} else {
			return errors.Annotate(err, "Failed to perform spaces discovery")
		}
	}
	return nil
}

// CreateModel creates a new model using the account and
// model config specified in the args.
func (m *ModelManagerAPI) CreateModel(ctx context.Context, args params.ModelCreateArgs) (params.ModelInfo, error) {
	result := params.ModelInfo{}

	if args.TargetController != "" {
		return result, errors.NewNotSupported(nil, "target-controller parameter is only supported on JAAS")
	}

	// We need to get the controller's default cloud and credential. To help
	// Juju users when creating their first models we allow them to omit this
	// information from the model creation args. If they have done exactly this
	// we will try and apply the defaults where authorisation allows us to.
	defaultCloudName, defaultCloudRegion, err := m.modelService.DefaultModelCloudInfo(ctx)
	if err != nil {
		logger.Warningf(ctx, "failed to get default model cloud info: %v", err)
		return result, internalerrors.Errorf("cannot find default model cloud and credential")
	}

	var cloudTag names.CloudTag
	if args.CloudTag != "" {
		var err error
		cloudTag, err = names.ParseCloudTag(args.CloudTag)
		if err != nil {
			return result, errors.Trace(err)
		}
	} else {
		cloudTag = names.NewCloudTag(defaultCloudName)
	}
	// We only set a cloud region default if the user has not supplied one and
	// the cloud to use is the same as that of defaultCloudName.
	if args.CloudRegion == "" && cloudTag.Id() == defaultCloudName {
		args.CloudRegion = defaultCloudRegion
	}

	if !m.isAdmin {
		canAddModel, err := m.checkAddModelPermission(ctx, cloudTag)
		if err != nil {
			return result, errors.Trace(err)
		}
		if !canAddModel {
			return result, apiservererrors.ErrPerm
		}
	}

	qualifier := coremodel.Qualifier(args.Qualifier)
	if err := qualifier.Validate(); err != nil {
		return result, internalerrors.New(
			"cannot create model with invalid qualifier",
		).Add(coreerrors.NotValid)
	}

	// For now, if logged in user is not admin,
	// the only allowed qualifier must correspond to
	// the logged in user to retain expected behaviour.
	if !m.isAdmin && qualifier != coremodel.QualifierFromUserTag(m.apiUser) {
		return result, internalerrors.Errorf(
			"cannot create model with qualifier %q", qualifier,
		).Add(coreerrors.NotValid)
	}

	// TODO (stickupkid): We need to create a saga (pattern) coordinator here,
	// to ensure that anything written to both databases are at least rollback
	// if there was an error. If a failure to rollback occurs, then the endpoint
	// should at least be somewhat idempotent.
	creationArgs := model.GlobalModelCreationArgs{
		CloudRegion: args.CloudRegion,
		Name:        args.Name,
		Qualifier:   qualifier,
		Cloud:       cloudTag.Id(),
	}
	if args.CloudCredentialTag != "" {
		cloudCredentialTag, err := names.ParseCloudCredentialTag(args.CloudCredentialTag)
		if err != nil {
			return result, errors.Trace(err)
		}
		// If the user is not a superuser and the credential belongs to another user, deny permission.
		if !m.isAdmin && qualifier != coremodel.QualifierFromUserTag(cloudCredentialTag.Owner()) {
			return result, errors.Annotatef(apiservererrors.ErrPerm, "cloud credential not found")
		}

		creationArgs.Credential = credential.KeyFromTag(cloudCredentialTag)
	} else {
		// we're looking up credentials for the apiUser - what if JIMM is creating a model on behalf of another user (JIMM always
		// specifies the credential, so we should be fine)
		credKey, err := m.modelService.DefaultCloudCredentialKeyForOwner(ctx, coreuser.NameFromTag(m.apiUser), cloudTag.Id())
		if err != nil {
			// if we cannot find the default credential key, we continue as some clouds may allow model creation without
			// credentials, so we error out only if this is NOT a NotFound error
			if !errors.Is(err, credentialerrors.NotFound) {
				return result, errors.Trace(err)
			}
		}
		creationArgs.Credential = credKey
	}

	userUUID, err := m.accessService.GetUserUUIDByName(ctx, coreuser.NameFromTag(m.apiUser))
	switch {
	case errors.Is(err, accesserrors.UserNotFound):
		return result, internalerrors.Errorf(
			"creator %q for model does not exist", m.apiUser.Name(),
		).Add(coreerrors.NotFound)
	case errors.Is(err, accesserrors.UserNameNotValid):
		return result, internalerrors.New(
			"cannot create model with invalid administrator",
		).Add(coreerrors.NotValid)
	case err != nil:
		return result, internalerrors.Errorf(
			"retrieving user %q for new model %q creator: %w",
			m.apiUser.Name(), args.Name, err,
		)
	}
	creationArgs.AdminUsers = []coreuser.UUID{userUUID}

	if err := m.preflightModelProvider(ctx, args, creationArgs); err != nil {
		return result, internalerrors.Errorf(
			"opening provider for new model %s/%s: %w",
			qualifier, args.Name, err,
		)
	}

	// Create the model in the controller database.
	modelUUID, activator, err := m.modelService.CreateModel(ctx, creationArgs)
	switch {
	case errors.Is(err, modelerrors.AlreadyExists):
		return result, internalerrors.Errorf(
			"model %s/%s already exists", args.Qualifier, args.Name,
		).Add(coreerrors.AlreadyExists)
	case errors.Is(err, modelerrors.CredentialNotValid):
		return result, internalerrors.Errorf(
			"cloud credential for new model is not valid",
		).Add(coreerrors.NotFound)
	case err != nil:
		return result, internalerrors.Errorf(
			"creating new model %s/%s: %w",
			args.Qualifier, args.Name, err,
		)
	}

	modelDomainServices, err := m.domainServicesGetter.DomainServicesForModel(ctx, modelUUID)
	if err != nil {
		return result, errors.Trace(err)
	}

	// TODO: move SetModelConfig and activator after createModelInfo.
	modelConfigService := modelDomainServices.Config()
	if err := modelConfigService.SetModelConfig(ctx, args.Config); err != nil {
		return result, errors.Annotatef(err, "setting model config for model %q", creationArgs.Name)
	}

	if err := activator(ctx); err != nil {
		return result, errors.Annotatef(err, "finalising model %q", creationArgs.Name)
	}

	// Create the model information in the model database.
	// modelInfoCreate will be calling one of the Create* funcs on the model
	// info service. When handling the error we need to handle the total set of
	// possibilities.
	err = m.createModelInfo(ctx, args.Config, modelUUID, modelDomainServices.ModelInfo())
	switch {
	case errors.Is(err, modelerrors.AlreadyExists):
		return result, apiservererrors.ParamsErrorf(
			params.CodeAlreadyExists,
			"model %s/%s already exists in model database",
			args.Qualifier, creationArgs.Name,
		)
	case errors.Is(err, modelerrors.AgentVersionNotSupported):
		return result, apiservererrors.ParamsErrorf(
			params.CodeNotValid,
			"supplied agent version for new model %q is not supported: %s",
			creationArgs.Name, err.Error(),
		)
	case errors.Is(err, coreerrors.NotValid):
		return result, apiservererrors.ParamsErrorf(
			params.CodeNotValid,
			"supplied agent stream for new model %q is not supported: %s",
			creationArgs.Name, err.Error(),
		)
	case err != nil:
		return result, internalerrors.Errorf(
			"creating information records for new model %q: %w",
			creationArgs.Name, err,
		)
	}

	// Reload the substrate spaces for the newly created model.
	if err := reloadSpaces(ctx, modelDomainServices.Network()); err != nil {
		return result, errors.Annotatef(err, "reloading spaces for model %q", creationArgs.Name)
	}

	modelInfo, err := m.getModelInfo(ctx, modelUUID, modelDomainServices)
	if err != nil {
		return result, err
	}

	return modelInfo, nil
}

func (m *ModelManagerAPI) preflightModelProvider(
	ctx context.Context,
	args params.ModelCreateArgs,
	creationArgs model.GlobalModelCreationArgs,
) error {
	cloudInfo, err := m.cloudService.Cloud(ctx, creationArgs.Cloud)
	if err != nil {
		return errors.Trace(err)
	}
	if cloudInfo == nil {
		return errors.NotValidf("nil cloud %q", creationArgs.Cloud)
	}

	var cloudCredential *cloud.Credential
	if !creationArgs.Credential.IsZero() {
		cred, err := m.credentialService.CloudCredential(ctx, creationArgs.Credential)
		if err != nil {
			return errors.Trace(err)
		}
		cloudCredential = &cred
	}

	cloudSpec, err := cloudspec.MakeCloudSpec(
		*cloudInfo, creationArgs.CloudRegion, cloudCredential,
	)
	if err != nil {
		return errors.Trace(err)
	}

	modelUUID, err := coremodel.NewUUID()
	if err != nil {
		return errors.Trace(err)
	}
	modelConfigAttrs := make(map[string]any, len(args.Config)+3)
	maps.Copy(modelConfigAttrs, args.Config)
	modelConfigAttrs[config.NameKey] = args.Name
	modelConfigAttrs[config.UUIDKey] = modelUUID.String()
	modelConfigAttrs[config.TypeKey] = cloudInfo.Type
	modelConfig, err := config.New(config.UseDefaults, modelConfigAttrs)
	if err != nil {
		return errors.Annotate(err, "creating model config for provider preflight")
	}

	modelType := coremodel.IAAS
	if cloud.CloudTypeIsCAAS(cloudInfo.Type) {
		modelType = coremodel.CAAS
	}
	_, err = m.ephemeralProviderFactory.EphemeralProviderFromConfig(
		ctx, providertracker.EphemeralProviderConfig{
			ModelType:      modelType,
			ModelConfig:    modelConfig,
			CloudSpec:      cloudSpec,
			ControllerUUID: m.controllerUUID,
		},
	)
	return errors.Trace(err)
}

// createModelInfo establishes a new model within the model database.
// This is required when creating new models as it seeds the model's controller
// information to the model database and also establishes any provider resources
// required by the model.
func (m *ModelManagerAPI) createModelInfo(
	ctx context.Context,
	configArgs map[string]any,
	modelUUID coremodel.UUID,
	modelInfoService ModelInfoService,
) error {
	suppliedAgentVersion := semversion.Zero
	if agentVersionVal, exists := configArgs[config.AgentVersionKey]; exists {
		agentVersionStr, isStr := agentVersionVal.(string)
		if !isStr {
			return internalerrors.New(
				"cannot understand agent version value for new model",
			).Add(coreerrors.NotValid)
		}
		var err error
		suppliedAgentVersion, err = semversion.Parse(agentVersionStr)
		if err != nil {
			return internalerrors.Errorf(
				"parsing agent version value for new model: %w", err,
			)
		}
		delete(configArgs, config.AgentVersionKey)
	}

	suppliedAgentStream := coreagentbinary.AgentStreamZero
	if agentStreamVal, exists := configArgs[config.AgentStreamKey]; exists {
		agentStreamStr, isStr := agentStreamVal.(string)
		if !isStr {
			return internalerrors.New(
				"cannot understand agent stream value for new model",
			).Add(coreerrors.NotValid)
		}
		suppliedAgentStream = coreagentbinary.AgentStream(agentStreamStr)
		delete(configArgs, config.AgentStreamKey)
	}

	// If the user has not supplied an agent stream, check the model
	// defaults for one.
	if suppliedAgentStream.IsZero() {
		modelDefaultStream, err := m.agentStreamFromModelDefaults(ctx, modelUUID)
		if err != nil {
			return err
		}
		suppliedAgentStream = modelDefaultStream
	}

	// Defaults for the zero case are resolved in the domain service
	// implementation, which also seeds provider resources and default
	// storage pools.
	return modelInfoService.CreateModel(ctx, suppliedAgentVersion, suppliedAgentStream)
}

// agentStreamFromModelDefaults reads the model defaults for the given model
// and returns the agent stream value if one is set. The region default
// takes priority over the cloud-level (controller) default, which in turn
// takes priority over the schema default. If no default is set, an empty
// stream is returned.
func (m *ModelManagerAPI) agentStreamFromModelDefaults(
	ctx context.Context,
	modelUUID coremodel.UUID,
) (coreagentbinary.AgentStream, error) {
	defaults, err := m.modelDefaultsService.ModelDefaults(ctx, modelUUID)
	if err != nil {
		return "", internalerrors.Capture(err)
	}

	attr, ok := defaults[config.AgentStreamKey]
	if !ok {
		return coreagentbinary.AgentStreamZero, nil
	}

	if streamStr, ok := attr.Value().(string); ok && streamStr != "" {
		return coreagentbinary.AgentStream(streamStr), nil
	}

	return coreagentbinary.AgentStreamZero, nil
}

func (m *ModelManagerAPI) dumpModel(ctx context.Context, args params.Entity) ([]byte, error) {
	modelTag, err := names.ParseModelTag(args.Tag)
	if err != nil {
		return nil, errors.Trace(err)
	}

	if !m.isAdmin {
		if err := m.authorizer.HasPermission(ctx, permission.AdminAccess, modelTag); err != nil {
			return nil, err
		}
	}

	modelUUID := coremodel.UUID(modelTag.Id())
	if err := modelUUID.Validate(); err != nil {
		return nil, errors.Trace(err)
	}

	modelDomainServices, err := m.domainServicesGetter.DomainServicesForModel(ctx, modelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}

	modelExport, err := modelDomainServices.Export().Export(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}

	bytes, err := yaml.Marshal(modelExport)
	if err != nil {
		return nil, internalerrors.Errorf("marshalling model export: %w", err)
	}
	return bytes, nil
}

// DumpModels will export the models into the database agnostic
// representation. The user needs to either be a controller admin, or have
// admin privileges on the model itself.
func (m *ModelManagerAPI) DumpModels(ctx context.Context, args params.DumpModelRequest) params.StringResults {
	results := params.StringResults{
		Results: make([]params.StringResult, len(args.Entities)),
	}
	for i, entity := range args.Entities {
		if args.Simplified {
			results.Results[i].Error = apiservererrors.ServerError(errors.NotSupportedf("simplified model dump"))
			continue
		}

		bytes, err := m.dumpModel(ctx, entity)
		if err != nil {
			results.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
		// We know here that the bytes are valid YAML.
		results.Results[i].Result = string(bytes)
	}
	return results
}

// DumpModelsDB will gather all documents from all model collections
// for the specified model. The map result contains a map of collection
// names to lists of documents represented as maps.
func (m *ModelManagerAPI) DumpModelsDB(ctx context.Context, args params.Entities) params.MapResults {
	results := params.MapResults{
		Results: make([]params.MapResult, len(args.Entities)),
	}
	for i := range args.Entities {
		results.Results[i].Error = apiservererrors.ServerError(errors.NotImplementedf("DumpModelsDB"))
	}
	return results
}

// ListModelSummaries returns models that the specified user
// has access to in the current server.  Controller admins (superuser)
// can list models for any user.  Other users
// can only ask about their own models.
func (m *ModelManagerAPI) ListModelSummaries(
	ctx context.Context, req params.ModelSummariesRequest,
) (params.ModelSummaryResults, error) {
	userTag, err := names.ParseUserTag(req.UserTag)
	if err != nil {
		return params.ModelSummaryResults{}, errors.Trace(err)
	}

	err = m.authCheck(ctx, userTag)
	if err != nil {
		return params.ModelSummaryResults{}, errors.Trace(err)
	}

	if req.All {
		if !m.isAdmin {
			return params.ModelSummaryResults{}, fmt.Errorf(
				"%w: cannot list all models as non-admin user", apiservererrors.ErrPerm,
			)
		}
		return m.listAllModelSummaries(ctx)
	} else {
		return m.listModelSummariesForUser(ctx, userTag)
	}
}

// listAllModelSummaries returns the model summary results containing summaries
// for all the models known to the controller.
func (m *ModelManagerAPI) listAllModelSummaries(ctx context.Context) (params.ModelSummaryResults, error) {
	result := params.ModelSummaryResults{}
	modelUUIDs, err := m.modelService.GetModelUUIDs(ctx)
	if err != nil {
		return result, apiservererrors.ServerError(err)
	}

	result.Results = make([]params.ModelSummaryResult, 0, len(modelUUIDs))
	for _, modelUUID := range modelUUIDs {
		services, err := m.domainServicesGetter.DomainServicesForModel(ctx, modelUUID)
		if errors.Is(err, modelerrors.NotFound) {
			logger.Debugf(
				ctx,
				"model %q was removed while compiling model summaries",
				modelUUID,
			)
			continue
		} else if err != nil {
			return result, errors.Trace(err)
		}

		summary, err := services.ModelInfo().GetModelSummary(ctx)
		if errors.Is(err, modelerrors.NotFound) {
			logger.Debugf(
				ctx,
				"model %q was removed while compiling model summaries",
				modelUUID,
			)
			continue
		} else if err != nil {
			return result, errors.Trace(err)
		}

		paramsSummary, err := makeModelSummary(summary)
		if err != nil {
			result.Results = append(
				result.Results,
				params.ModelSummaryResult{Error: apiservererrors.ServerError(err)},
			)
		} else {
			result.Results = append(
				result.Results,
				params.ModelSummaryResult{Result: paramsSummary},
			)
		}
	}
	return result, nil
}

// listModelSummariesForUser returns the model summary results containing
// summaries for all the models known to the user.
func (m *ModelManagerAPI) listModelSummariesForUser(
	ctx context.Context, tag names.UserTag,
) (params.ModelSummaryResults, error) {
	makeErrorReturn := func(err error) error {
		switch {
		case errors.Is(err, accesserrors.UserNotFound):
			return apiservererrors.ParamsErrorf(
				params.CodeNotFound, "user %q does not exist", tag.Id(),
			)
		case errors.Is(err, accesserrors.UserNameNotValid):
			return apiservererrors.ParamsErrorf(
				params.CodeNotValid,
				"user name is not valid",
			)
		}

		return internalerrors.Errorf(
			"listing model summaries for user %q: %w", tag.Id(), err,
		)
	}
	result := params.ModelSummaryResults{}
	userUUID, err := m.accessService.GetUserUUIDByName(ctx, coreuser.NameFromTag(tag))
	if err != nil {
		return result, makeErrorReturn(err)
	}

	userModelUUIDs, err := m.modelService.ListModelUUIDsForUser(ctx, userUUID)
	if err != nil {
		return result, makeErrorReturn(err)
	}

	result.Results = make([]params.ModelSummaryResult, 0, len(userModelUUIDs))
	for _, modelUUID := range userModelUUIDs {
		services, err := m.domainServicesGetter.DomainServicesForModel(ctx, modelUUID)
		if errors.Is(err, modelerrors.NotFound) {
			logger.Debugf(
				ctx,
				"model %q was removed while compiling user %q model summaries",
				modelUUID, tag.Id(),
			)
			continue
		} else if err != nil {
			return result, errors.Trace(err)
		}

		modelSummary, err := services.ModelInfo().GetUserModelSummary(ctx, userUUID)
		switch {
		// For these errors it indicates that the state of the controller has
		// changed since retrieving the list of model's for the user. That is OK
		// and we can safely ignore them.
		case errors.Is(err, modelerrors.NotFound):
			logger.Debugf(
				ctx,
				"model %q was removed while compiling user %q model summaries",
				modelUUID, tag.Id(),
			)
		case errors.Is(err, accesserrors.AccessNotFound):
			logger.Debugf(
				ctx,
				"user %q has had their access to model %q removed while compiling summaries",
				tag.Id(), modelUUID,
			)
		case err != nil:
			return result, makeErrorReturn(err)
		}

		paramsSummary, err := makeUserModelSummary(modelSummary)
		if err != nil {
			result.Results = append(
				result.Results,
				params.ModelSummaryResult{
					Error: apiservererrors.ServerError(err),
				},
			)
			continue
		}
		result.Results = append(result.Results, params.ModelSummaryResult{
			Result: paramsSummary,
		})
	}
	return result, nil
}

func makeUserModelSummary(mi coremodel.UserModelSummary) (*params.ModelSummary, error) {
	userAccess, err := commonmodel.EncodeAccess(mi.UserAccess)
	if err != nil && !errors.Is(err, errors.NotValid) {
		return nil, errors.Trace(err)
	}
	ms, err := makeModelSummary(mi.ModelSummary)
	if err != nil {
		return nil, errors.Trace(err)
	}
	ms.UserAccess = userAccess
	ms.UserLastConnection = mi.UserLastConnection
	return ms, nil
}

func makeModelSummary(mi coremodel.ModelSummary) (*params.ModelSummary, error) {
	credTag, err := mi.CloudCredentialKey.Tag()
	if err != nil {
		return nil, errors.Trace(err)
	}
	// These should never be invalid since it has come from our database. We
	// have to check anyway since the names package will panic if they are
	// somehow not.
	if !names.IsValidCloud(mi.CloudName) {
		return nil, apiservererrors.ServerError(
			fmt.Errorf("invalid cloud name %q", mi.CloudName),
		)
	}
	cloudTag := names.NewCloudTag(mi.CloudName)

	summary := &params.ModelSummary{
		Name:           mi.Name,
		UUID:           mi.UUID.String(),
		Type:           mi.ModelType.String(),
		Qualifier:      mi.Qualifier.String(),
		ControllerUUID: mi.ControllerUUID,
		IsController:   mi.IsController,
		Life:           mi.Life,

		CloudTag:    cloudTag.String(),
		CloudRegion: mi.CloudRegion,

		CloudCredentialTag: credTag.String(),

		ProviderType: mi.CloudType,
		AgentVersion: &mi.AgentVersion,

		Status: params.EntityStatus{
			Status: mi.Status.Status,
			Info:   mi.Status.Message,
			Data:   mi.Status.Data,
			Since:  mi.Status.Since,
		},
		Counts: []params.ModelEntityCount{},
	}
	if mi.MachineCount > 0 {
		summary.Counts = append(summary.Counts, params.ModelEntityCount{Entity: params.Machines, Count: mi.MachineCount})
	}

	if mi.CoreCount > 0 {
		summary.Counts = append(summary.Counts, params.ModelEntityCount{Entity: params.Cores, Count: mi.CoreCount})
	}

	if mi.UnitCount > 0 {
		summary.Counts = append(summary.Counts, params.ModelEntityCount{Entity: params.Units, Count: mi.UnitCount})
	}

	if mi.Migration != nil {
		summary.Migration = &params.ModelMigrationStatus{
			Status: mi.Migration.Status,
			Start:  mi.Migration.Start,
			End:    mi.Migration.End,
		}
	}

	return summary, nil
}

// ListModels returns the models that the specified user
// has access to in the current server.  Controller admins (superuser)
// can list models for any user.  Other users
// can only ask about their own models.
func (m *ModelManagerAPI) ListModels(ctx context.Context, userEntity params.Entity) (params.UserModelList, error) {
	result := params.UserModelList{}

	userTag, err := names.ParseUserTag(userEntity.Tag)
	if err != nil {
		return result, errors.Trace(err)
	}

	err = m.authCheck(ctx, userTag)
	if err != nil {
		return result, errors.Trace(err)
	}

	userUUID, err := m.accessService.GetUserUUIDByName(ctx, coreuser.NameFromTag(userTag))
	if err != nil {
		return result, errors.Trace(err)
	}

	var models []coremodel.Model
	// If the currently logged in user is an admin we list all models in the
	// controller.
	if m.isAdmin {
		models, err = m.modelService.GetAllModels(ctx)
	} else {
		models, err = m.modelService.ListModelsForUser(ctx, userUUID)
	}

	if err != nil {
		return result, errors.Trace(err)
	}

	modelUUIDs := make([]coremodel.UUID, len(models))
	for i, mi := range models {
		modelUUIDs[i] = mi.UUID
	}

	lastConnections, err := m.accessService.LastModelLogins(ctx, coreuser.NameFromTag(userTag), modelUUIDs)
	if err != nil {
		return result, errors.Annotatef(
			err, "getting last login times for user %q", userTag.Name())
	}

	for _, mi := range models {
		var lastConnection *time.Time
		if lc, ok := lastConnections[mi.UUID]; ok {
			lastConnection = &lc
		}

		result.UserModels = append(result.UserModels, params.UserModel{
			Model: params.Model{
				Name:      mi.Name,
				UUID:      mi.UUID.String(),
				Type:      mi.ModelType.String(),
				Qualifier: mi.Qualifier.String(),
			},
			LastConnection: lastConnection,
		})
	}
	return result, nil
}

// DestroyModels will try to destroy the specified models. If there is a block
// on destruction, this method will return an error.
func (m *ModelManagerAPI) DestroyModels(
	ctx context.Context, args params.DestroyModelsParams,
) (params.ErrorResults, error) {
	results := params.ErrorResults{
		Results: make([]params.ErrorResult, len(args.Models)),
	}

	destroyModel := func(modelUUID string, destroyStorage, force *bool, maxWait *time.Duration) error {
		modelTag := names.NewModelTag(modelUUID)
		if !m.isAdmin {
			if err := m.authorizer.HasPermission(ctx, permission.AdminAccess, modelTag); err != nil {
				return err
			}
		}

		check, err := m.getBlockChecker(ctx, coremodel.UUID(modelUUID))
		if err != nil {
			return errors.Trace(err)
		}

		if err := check.DestroyAllowed(ctx); err != nil {
			return errors.Trace(err)
		}

		var argForce bool
		if force != nil {
			argForce = *force
		}
		var argMaxWait time.Duration
		if maxWait != nil {
			argMaxWait = *maxWait
		}

		mUUID := coremodel.UUID(modelUUID)
		modelDomainServices, err := m.domainServicesGetter.DomainServicesForModel(ctx, mUUID)
		if err != nil {
			return errors.Trace(err)
		}
		_, err = modelDomainServices.Removal().RemoveModel(ctx, mUUID, argForce, argMaxWait, destroyStorage)
		// PersistentStorage mapping is mirrored in
		// controller.ControllerAPI.DestroyController.
		if errors.Is(err, removalerrors.PersistentStorage) {
			return apiservererrors.ParamsErrorf(params.CodeHasPersistentStorage, "model %q has persistent storage", modelUUID)
		}
		if err != nil && !errors.Is(err, modelerrors.NotFound) {
			return errors.Annotatef(err, "removing model %q", modelUUID)
		}

		return nil
	}

	for i, arg := range args.Models {
		tag, err := names.ParseModelTag(arg.ModelTag)
		if err != nil {
			results.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
		if err := destroyModel(tag.Id(), arg.DestroyStorage, arg.Force, arg.MaxWait); err != nil {
			if errors.Is(err, database.ErrDBDead) || errors.Is(err, database.ErrDBNotFound) {
				err = errors.NewNotFound(err, "")
			}
			results.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
	}
	return results, nil
}

// ModelInfo returns information about the specified models.
func (m *ModelManagerAPI) ModelInfo(ctx context.Context, args params.Entities) (params.ModelInfoResults, error) {
	results := params.ModelInfoResults{
		Results: make([]params.ModelInfoResult, len(args.Entities)),
	}

	checkWritePermission := func(tag names.ModelTag) bool {
		if m.isAdmin {
			return true
		}
		if err := m.authorizer.HasPermission(ctx, permission.AdminAccess, tag); err == nil {
			return true
		}
		if err := m.authorizer.HasPermission(ctx, permission.WriteAccess, tag); err == nil {
			return true
		}
		return false
	}

	getModelInfo := func(arg params.Entity) (params.ModelInfo, error) {
		tag, err := names.ParseModelTag(arg.Tag)
		if err != nil {
			return params.ModelInfo{}, errors.Trace(err)
		}
		canWrite := checkWritePermission(tag)
		if !canWrite {
			// If the logged in user does not have at least read permission, we return an error.
			if err := m.authorizer.HasPermission(ctx, permission.ReadAccess, tag); err != nil {
				return params.ModelInfo{}, errors.Trace(apiservererrors.ErrPerm)
			}
		}

		modelUUID := coremodel.UUID(tag.Id())
		// Check for a redirect first so clients can follow a migrated model.
		if err := m.redirectErrorForMigratedModel(ctx, modelUUID); err != nil {
			return params.ModelInfo{}, errors.Trace(err)
		}

		modelDomainServices, err := m.domainServicesGetter.DomainServicesForModel(ctx, modelUUID)
		if err != nil {
			return params.ModelInfo{}, errors.Trace(err)
		}

		modelInfo, err := m.getModelInfo(ctx, modelUUID, modelDomainServices)
		if err != nil {
			return params.ModelInfo{}, errors.Trace(err)
		}
		if modelInfo.CloudCredentialTag != "" {
			credentialTag, err := names.ParseCloudCredentialTag(modelInfo.CloudCredentialTag)
			if err != nil {
				return params.ModelInfo{}, errors.Trace(err)
			}
			cred, err := m.credentialService.CloudCredential(ctx, credential.KeyFromTag(credentialTag))
			if err != nil {
				return params.ModelInfo{}, errors.Trace(err)
			}
			modelInfo.CloudCredentialValidity = new(!cred.Invalid)
		}
		if !canWrite {
			return modelInfo, nil
		}

		if modelInfo.Machines, err = commonmodel.ModelMachineInfo(
			ctx, modelDomainServices.Machine(), modelDomainServices.Status()); err != nil {
			return params.ModelInfo{}, err
		}

		secretBackends, err := m.secretBackendService.BackendSummaryInfoForModel(ctx, modelUUID)
		if err != nil {
			return params.ModelInfo{}, errors.Trace(err)
		}
		for _, backend := range secretBackends {
			name := backend.Name
			if name == kubernetes.BackendName {
				name = kubernetes.BuiltInName(modelInfo.Name)
			}
			modelInfo.SecretBackends = append(modelInfo.SecretBackends, params.SecretBackendResult{
				// Don't expose the ID.
				NumSecrets: backend.NumSecrets,
				Status:     backend.Status,
				Message:    backend.Message,
				Result: params.SecretBackend{
					Name:                name,
					BackendType:         backend.BackendType,
					TokenRotateInterval: backend.TokenRotateInterval,
					Config:              backend.Config,
				},
			})
		}
		return modelInfo, nil
	}

	for i, arg := range args.Entities {
		modelInfo, err := getModelInfo(arg)
		if err != nil {
			// If a model is removed during this call, we can fail to retrieve
			// the model's database.
			// In that event, or if we get a domain error indicating the model
			// is not found, we need to meet client compatibility expectations,
			// and return the plain NotFound error.
			if errors.Is(err, database.ErrDBDead) ||
				errors.Is(err, database.ErrDBNotFound) ||
				errors.Is(err, modelerrors.NotFound) {
				err = errors.NewNotFound(err, "")
			}
			results.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
		results.Results[i].Result = &modelInfo
	}
	return results, nil
}

// redirectErrorForMigratedModel returns a RedirectError if the model
// has migrated away from this controller and nil otherwise.
func (m *ModelManagerAPI) redirectErrorForMigratedModel(ctx context.Context, modelUUID coremodel.UUID) error {
	redirection, err := m.modelService.ModelRedirection(ctx, modelUUID)
	if errors.Is(err, modelerrors.ModelNotRedirected) {
		return nil
	} else if err != nil {
		return errors.Trace(err)
	}

	hps, err := network.ParseProviderHostPorts(redirection.Addresses...)
	if err != nil {
		return errors.Trace(err)
	}
	return &apiservererrors.RedirectError{
		Servers:         []network.ProviderHostPorts{hps},
		CACert:          redirection.CACert,
		ControllerTag:   names.NewControllerTag(redirection.ControllerUUID),
		ControllerAlias: redirection.ControllerAlias,
	}
}

func (m *ModelManagerAPI) getModelInfo(
	ctx context.Context,
	modelUUID coremodel.UUID,
	modelDomainServices ModelDomainServices,
) (params.ModelInfo, error) {
	modelTag := names.NewModelTag(modelUUID.String())
	modelInfoService := modelDomainServices.ModelInfo()
	modelInfo, err := modelInfoService.GetModelInfo(ctx)
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}

	model, err := m.modelService.Model(ctx, modelUUID)
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}

	// At this point, if the user does not have write access, they must have
	// read access otherwise we would've returned on the initial check at the
	// beginning of this method.

	info := params.ModelInfo{
		Name:           model.Name,
		Type:           model.ModelType.String(),
		UUID:           modelUUID.String(),
		ControllerUUID: m.controllerUUID.String(),
		IsController:   modelInfo.IsControllerModel,
		Qualifier:      model.Qualifier.String(),
		Life:           model.Life,
		CloudTag:       names.NewCloudTag(model.Cloud).String(),
		CloudRegion:    model.CloudRegion,
		ProviderType:   model.CloudType,
	}

	cloudCredentialTag, err := model.Credential.Tag()
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}
	if !cloudCredentialTag.IsZero() {
		info.CloudCredentialTag = cloudCredentialTag.String()
	}

	modelAgentService := modelDomainServices.Agent()
	agentVersion, err := modelAgentService.GetModelTargetAgentVersion(ctx)
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}
	info.AgentVersion = &agentVersion

	statusService := modelDomainServices.Status()
	status, err := statusService.GetModelStatus(ctx)
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}
	// Translate domain model status to params entity status. We put reason
	// into the data map as this is where the contract to the client expects
	// this value at the moment.
	info.Status = params.EntityStatus{
		Status: status.Status,
		Info:   status.Message,
		Data:   status.Data,
		Since:  status.Since,
	}

	if status.Status == corestatus.Busy {
		info.Migration = &params.ModelMigrationStatus{
			Status: status.Message,
			Start:  status.Since,
		}
	}

	info.Users, err = commonmodel.ModelUserInfo(ctx, m.modelService, modelTag, coreuser.NameFromTag(m.apiUser), m.isAdmin)
	if err != nil {
		return params.ModelInfo{}, errors.Annotate(err, "getting model user info")
	}

	fs, err := m.applicationService.GetSupportedFeatures(ctx)
	if err != nil {
		return params.ModelInfo{}, errors.Trace(err)
	}
	for _, feat := range fs.AsList() {
		mappedFeat := params.SupportedFeature{
			Name:        feat.Name,
			Description: feat.Description,
		}

		if feat.Version != nil {
			mappedFeat.Version = feat.Version.String()
		}

		info.SupportedFeatures = append(info.SupportedFeatures, mappedFeat)
	}
	return info, nil
}

// ModifyModelAccess changes the model access granted to users.
func (m *ModelManagerAPI) ModifyModelAccess(
	ctx context.Context, args params.ModifyModelAccessRequest,
) (result params.ErrorResults, _ error) {
	result = params.ErrorResults{
		Results: make([]params.ErrorResult, len(args.Changes)),
	}

	err := m.authorizer.HasPermission(ctx, permission.SuperuserAccess, names.NewControllerTag(m.controllerUUID.String()))
	if err != nil && !errors.Is(err, authentication.ErrorEntityMissingPermission) {
		return result, errors.Trace(err)
	}
	canModifyController := err == nil

	if len(args.Changes) == 0 {
		return result, nil
	}

	for i, arg := range args.Changes {
		modelAccess := permission.Access(arg.Access)

		modelTag, err := names.ParseModelTag(arg.ModelTag)
		if err != nil {
			result.Results[i].Error = apiservererrors.ServerError(errors.Annotate(err, "could not modify model access"))
			continue
		}
		err = m.authorizer.HasPermission(ctx, permission.AdminAccess, modelTag)
		if err != nil && !errors.Is(err, authentication.ErrorEntityMissingPermission) {
			return result, errors.Trace(err)
		}
		canModify := err == nil || canModifyController

		if !canModify {
			result.Results[i].Error = apiservererrors.ServerError(apiservererrors.ErrPerm)
			continue
		}

		targetUserTag, err := names.ParseUserTag(arg.UserTag)
		if err != nil {
			result.Results[i].Error = apiservererrors.ServerError(errors.Annotate(err, "could not modify model access"))
			continue
		}
		err = m.accessService.UpdatePermission(ctx, access.UpdatePermissionArgs{
			AccessSpec: permission.AccessSpec{
				Target: permission.ID{
					ObjectType: permission.Model,
					Key:        modelTag.Id(),
				},
				Access: modelAccess,
			},
			Change:  permission.AccessChange(arg.Action),
			Subject: coreuser.NameFromTag(targetUserTag),
		})

		result.Results[i].Error = apiservererrors.ServerError(err)
	}
	return result, nil
}

// ModelDefaultsForClouds returns the default config values for the specified
// clouds.
func (m *ModelManagerAPI) ModelDefaultsForClouds(ctx context.Context, args params.Entities) (params.ModelDefaultsResults, error) {
	result := params.ModelDefaultsResults{}
	if !m.isAdmin {
		return result, apiservererrors.ErrPerm
	}
	result.Results = make([]params.ModelDefaultsResult, len(args.Entities))
	for i, entity := range args.Entities {
		cloudTag, err := names.ParseCloudTag(entity.Tag)
		if err != nil {
			result.Results[i].Error = apiservererrors.ServerError(err)
			continue
		}
		result.Results[i] = m.modelDefaults(ctx, cloudTag.Id())
	}
	return result, nil
}

func (m *ModelManagerAPI) modelDefaults(ctx context.Context, cloud string) params.ModelDefaultsResult {
	result := params.ModelDefaultsResult{}
	modelDefaults, err := m.modelDefaultsService.CloudDefaults(ctx, cloud)
	if err != nil {
		if errors.Is(err, clouderrors.NotFound) {
			err = errors.NotFoundf("cloud %q", cloud)
		}
		result.Error = apiservererrors.ServerError(err)
		return result
	}
	result.Config = make(map[string]params.ModelDefaults, len(modelDefaults))
	for attr, val := range modelDefaults {
		settings := params.ModelDefaults{
			Controller: val.Controller,
			Default:    val.Default,
		}
		for _, v := range val.Regions {
			settings.Regions = append(
				settings.Regions, params.RegionDefaults{
					RegionName: v.Name,
					Value:      v.Value})
		}
		result.Config[attr] = settings
	}
	return result
}

// SetModelDefaults writes new values for the specified default model settings.
func (m *ModelManagerAPI) SetModelDefaults(ctx context.Context, args params.SetModelDefaults) (params.ErrorResults, error) {
	results := params.ErrorResults{Results: make([]params.ErrorResult, len(args.Config))}
	if !m.isAdmin {
		return results, apiservererrors.ErrPerm
	}

	check, err := m.getBlockChecker(ctx, m.controllerModelUUID)
	if err != nil {
		return results, errors.Trace(err)
	}

	if err := check.ChangeAllowed(ctx); err != nil {
		return results, errors.Trace(err)
	}

	for i, arg := range args.Config {
		results.Results[i].Error = apiservererrors.ServerError(
			m.setModelDefaults(ctx, arg),
		)
	}
	return results, nil
}

func (m *ModelManagerAPI) setModelDefaults(ctx context.Context, args params.ModelDefaultValues) error {
	if args.CloudTag == "" {
		return errors.New("missing cloud name")
	}
	cTag, err := names.ParseCloudTag(args.CloudTag)
	if err != nil {
		return errors.NewNotValid(err, fmt.Sprintf("cloud tag %q not valid", args.CloudTag))
	}
	if args.CloudRegion == "" {
		err := m.modelDefaultsService.UpdateCloudDefaults(ctx, cTag.Id(), args.Config)
		if errors.Is(err, clouderrors.NotFound) {
			return errors.NotFoundf("cloud %q", cTag.Id())
		}
		return err
	}

	err = m.modelDefaultsService.UpdateCloudRegionDefaults(ctx, cTag.Id(), args.CloudRegion, args.Config)
	if errors.Is(err, clouderrors.NotFound) {
		return errors.NotFoundf("cloud %q region %q", cTag.Id(), args.CloudRegion)
	}
	return err
}

// UnsetModelDefaults removes the specified default model settings.
func (m *ModelManagerAPI) UnsetModelDefaults(
	ctx context.Context, args params.UnsetModelDefaults,
) (params.ErrorResults, error) {
	results := params.ErrorResults{Results: make([]params.ErrorResult, len(args.Keys))}
	if !m.isAdmin {
		return results, apiservererrors.ErrPerm
	}

	check, err := m.getBlockChecker(ctx, m.controllerModelUUID)
	if err != nil {
		return results, errors.Trace(err)
	}

	if err := check.ChangeAllowed(ctx); err != nil {
		return results, errors.Trace(err)
	}

	for i, arg := range args.Keys {
		results.Results[i].Error = apiservererrors.ServerError(
			m.unsetModelDefaults(ctx, arg),
		)
	}
	return results, nil
}

func (m *ModelManagerAPI) unsetModelDefaults(ctx context.Context, arg params.ModelUnsetKeys) error {
	if arg.CloudTag == "" {
		return errors.New("missing cloud name")
	}

	cTag, err := names.ParseCloudTag(arg.CloudTag)
	if err != nil {
		return errors.NewNotValid(err, fmt.Sprintf("cloud tag %q not valid", arg.CloudTag))
	}
	if arg.CloudRegion == "" {
		err := m.modelDefaultsService.RemoveCloudDefaults(ctx, cTag.Id(), arg.Keys)
		if errors.Is(err, clouderrors.NotFound) {
			return errors.NotFoundf("cloud %q", cTag.Id())
		}
		return err
	}
	err = m.modelDefaultsService.RemoveCloudRegionDefaults(ctx, cTag.Id(), arg.CloudRegion, arg.Keys)
	if errors.Is(err, clouderrors.NotFound) {
		return errors.NotFoundf("cloud %q region %q", cTag.Id(), arg.CloudRegion)
	}
	return err
}

// ChangeModelCredential changes cloud credential reference for models.
// These new cloud credentials must already exist on the controller.
func (m *ModelManagerAPI) ChangeModelCredential(
	ctx context.Context, args params.ChangeModelCredentialsParams,
) (params.ErrorResults, error) {
	err := m.authorizer.HasPermission(ctx, permission.SuperuserAccess,
		names.NewControllerTag(m.controllerUUID.String()))
	if err != nil && !errors.Is(err, authentication.ErrorEntityMissingPermission) {
		return params.ErrorResults{}, errors.Trace(err)
	}
	controllerAdmin := err == nil
	// Only controller or model admin can change cloud credential on a model.
	checkModelAccess := func(tag names.ModelTag) error {
		if controllerAdmin {
			return nil
		}
		return m.authorizer.HasPermission(ctx, permission.AdminAccess, tag)
	}

	replaceModelCredential := func(arg params.ChangeModelCredentialParams) error {
		modelTag, err := names.ParseModelTag(arg.ModelTag)
		if err != nil {
			return errors.Trace(err)
		}

		check, err := m.getBlockChecker(ctx, coremodel.UUID(modelTag.Id()))
		if err != nil {
			return errors.Trace(err)
		}
		if err := check.ChangeAllowed(ctx); err != nil {
			return errors.Trace(err)
		}
		if err := checkModelAccess(modelTag); err != nil {
			return errors.Trace(err)
		}
		credentialTag, err := names.ParseCloudCredentialTag(arg.CloudCredentialTag)
		if err != nil {
			return errors.Trace(err)
		}
		credentialKey := credential.KeyFromTag(credentialTag)
		if err := m.modelService.UpdateCredential(ctx, coremodel.UUID(modelTag.Id()), credentialKey); err != nil {
			return errors.Trace(err)
		}
		return nil
	}

	results := make([]params.ErrorResult, len(args.Models))
	for i, arg := range args.Models {
		if err := replaceModelCredential(arg); err != nil {
			results[i].Error = apiservererrors.ServerError(err)
		}
	}
	return params.ErrorResults{Results: results}, nil
}

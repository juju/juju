// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration

import (
	"context"

	"github.com/juju/names/v6"

	commonmodel "github.com/juju/juju/apiserver/common/model"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	coremodel "github.com/juju/juju/core/model"
	coreuser "github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/rpc/params"
)

// ModelGenerationAPI implements the ModelGeneration client facade.
type ModelGenerationAPI struct {
	authorizer        facade.Authorizer
	apiUser           names.UserTag
	controllerUUID    string
	modelUUID         coremodel.UUID
	generationService GenerationService
	accessService     AccessService
}

// NewModelGenerationAPI returns a new ModelGenerationAPI facade.
func NewModelGenerationAPI(
	auth facade.Authorizer,
	apiUser names.UserTag,
	controllerUUID string,
	modelUUID coremodel.UUID,
	generationService GenerationService,
	accessService AccessService,
) *ModelGenerationAPI {
	return &ModelGenerationAPI{
		authorizer:        auth,
		apiUser:           apiUser,
		controllerUUID:    controllerUUID,
		modelUUID:         modelUUID,
		generationService: generationService,
		accessService:     accessService,
	}
}

// AddGeneration adds a new in-flight generation to the model.
func (api *ModelGenerationAPI) AddGeneration(
	ctx context.Context, arg params.AddGenerationArg,
) (params.AddGenerationResult, error) {
	if err := api.checkCanAdmin(ctx); err != nil {
		return params.AddGenerationResult{}, errors.Capture(err)
	}

	createdByName := coreuser.NameFromTag(api.apiUser)
	createdByUUID, err := api.accessService.GetUserUUIDByName(ctx, createdByName)
	switch {
	case errors.Is(err, accesserrors.UserNotFound):
		return params.AddGenerationResult{}, apiservererrors.ParamsErrorf(
			params.CodeNotFound,
			"creator %q does not exist", createdByName,
		)
	case errors.Is(err, accesserrors.UserNameNotValid):
		return params.AddGenerationResult{}, apiservererrors.ParamsErrorf(
			params.CodeNotValid,
			"creator name %q is not valid", createdByName,
		)
	case err != nil:
		return params.AddGenerationResult{}, errors.Errorf(
			"retrieving user %q for generation %q: %w",
			createdByName, arg.Name, err,
		)
	}

	gen, err := api.generationService.AddGeneration(ctx, generation.AddGenerationParams{
		Name:          arg.Name,
		CreatedByUUID: createdByUUID,
		CreatedByName: createdByName,
	})
	switch {
	case errors.Is(err, generationerrors.GenerationNameNotValid):
		return params.AddGenerationResult{}, apiservererrors.ParamsErrorf(
			params.CodeNotValid, "%s", err.Error(),
		)
	case errors.Is(err, generationerrors.GenerationAlreadyExists):
		return params.AddGenerationResult{}, apiservererrors.ParamsErrorf(
			params.CodeAlreadyExists,
			"generation %q already exists", arg.Name,
		)
	case err != nil:
		return params.AddGenerationResult{}, errors.Capture(err)
	}

	return params.AddGenerationResult{
		UUID:      gen.UUID.String(),
		ID:        gen.ID,
		Name:      gen.Name,
		CreatedBy: gen.CreatedByName.String(),
		CreatedAt: gen.CreatedAt,
	}, nil
}

func (api *ModelGenerationAPI) checkCanAdmin(ctx context.Context) error {
	isAdmin, err := commonmodel.HasModelAdmin(
		ctx, api.authorizer,
		names.NewControllerTag(api.controllerUUID),
		names.NewModelTag(api.modelUUID.String()),
	)
	if err != nil {
		return errors.Capture(err)
	}
	if !isAdmin {
		return errors.Capture(apiservererrors.ErrPerm)
	}
	return nil
}

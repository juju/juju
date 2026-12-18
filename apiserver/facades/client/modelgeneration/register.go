// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration

import (
	"context"
	"reflect"

	"github.com/juju/names/v6"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	"github.com/juju/juju/internal/errors"
)

// Register exposes the ModelGeneration facade on the supplied registry.
func Register(registry facade.FacadeRegistry) {
	registry.MustRegister("ModelGeneration", 5, func(_ context.Context, ctx facade.ModelContext) (facade.Facade, error) {
		return makeFacade(ctx)
	}, reflect.TypeFor[*ModelGenerationAPI]())
}

func makeFacade(ctx facade.ModelContext) (*ModelGenerationAPI, error) {
	auth := ctx.Auth()
	if !auth.AuthClient() {
		return nil, errors.Capture(apiservererrors.ErrPerm)
	}
	apiUser, ok := auth.GetAuthTag().(names.UserTag)
	if !ok {
		return nil, errors.Capture(apiservererrors.ErrPerm)
	}

	services := ctx.DomainServices()
	return NewModelGenerationAPI(
		auth,
		apiUser,
		ctx.ControllerUUID(),
		ctx.ModelUUID(),
		services.Generation(),
		services.Access(),
	), nil
}

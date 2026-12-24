// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"context"
	"math"

	"github.com/juju/errors"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/core/storage"
	"github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/rpc/params"
)

// GetApplicationStorageDirectives returns the persisted storage directives for
// the queried applications, and optional storage names, in input order.
func (api *APIBase) GetApplicationStorageDirectives(
	ctx context.Context,
	args params.ApplicationStorageDirectivesArgs,
) (params.ApplicationStorageDirectivesResults, error) {
	if err := api.checkCanRead(ctx); err != nil {
		return params.ApplicationStorageDirectivesResults{}, errors.Trace(err)
	}

	results := make([]params.ApplicationStorageDirectivesResult, len(args.Args))
	for i, query := range args.Args {
		directives, err := api.getOneApplicationStorageDirectives(ctx, query)
		if err != nil {
			results[i].Error = err
			continue
		}
		results[i].Directives = directives
	}

	return params.ApplicationStorageDirectivesResults{
		Results: results,
	}, nil
}

// GetApplicationStorageDirectives isn't on the v22 API.
func (api *APIv22) GetApplicationStorageDirectives(_, _ struct{}) {}

func (api *APIBase) getOneApplicationStorageDirectives(
	ctx context.Context,
	query params.ApplicationStorageDirectivesQuery,
) ([]params.ApplicationStorageDirective, *params.Error) {
	var (
		storageName    storage.Name
		hasStorageName bool
	)
	if query.StorageName != "" {
		var err error
		storageName, err = storage.ParseName(query.StorageName)
		if err != nil {
			return nil, apiservererrors.ParamsErrorf(
				params.CodeNotValid,
				"storage name %q is not valid",
				query.StorageName,
			)
		}
		hasStorageName = true
	}

	appUUID, err := api.applicationService.GetApplicationUUIDByName(
		ctx, query.ApplicationName,
	)
	switch {
	case errors.Is(err, applicationerrors.ApplicationNameNotValid):
		return nil, apiservererrors.ParamsErrorf(
			params.CodeNotValid,
			"application name %q is not valid",
			query.ApplicationName,
		)
	case errors.Is(err, applicationerrors.ApplicationNotFound):
		return nil, apiservererrors.ParamsErrorf(
			params.CodeNotFound,
			"application %q not found",
			query.ApplicationName,
		)
	case err != nil:
		return nil, apiservererrors.ServerError(err)
	}

	if hasStorageName {
		directive, err := api.applicationService.GetApplicationStorageDirectiveByName(
			ctx, appUUID, storageName,
		)
		switch {
		case errors.Is(err, storage.InvalidStorageName):
			return nil, apiservererrors.ParamsErrorf(
				params.CodeNotValid,
				"storage name %q is not valid",
				query.StorageName,
			)
		case errors.Is(err, applicationerrors.ApplicationNotFound):
			return nil, apiservererrors.ParamsErrorf(
				params.CodeNotFound,
				"application %q not found",
				query.ApplicationName,
			)
		case errors.Is(err, applicationerrors.StorageNameNotSupported):
			return nil, apiservererrors.ParamsErrorf(
				params.CodeNotFound,
				"storage directive %q not found for application %q",
				query.StorageName,
				query.ApplicationName,
			)
		case err != nil:
			return nil, apiservererrors.ServerError(err)
		}

		return []params.ApplicationStorageDirective{
			encodeApplicationStorageDirective(directive),
		}, nil
	}

	directives, err := api.applicationService.GetApplicationStorageDirectives(
		ctx, appUUID,
	)
	switch {
	case errors.Is(err, applicationerrors.ApplicationNotFound):
		return nil, apiservererrors.ParamsErrorf(
			params.CodeNotFound,
			"application %q not found",
			query.ApplicationName,
		)
	case err != nil:
		return nil, apiservererrors.ServerError(err)
	}

	out := make([]params.ApplicationStorageDirective, len(directives))
	for i, directive := range directives {
		out[i] = encodeApplicationStorageDirective(directive)
	}
	return out, nil
}

func encodeApplicationStorageDirective(
	directive application.ApplicationStorageDirective,
) params.ApplicationStorageDirective {
	return params.ApplicationStorageDirective{
		Name:    directive.Name.String(),
		Pool:    directive.PoolName,
		SizeMiB: directive.SizeMiB,
		Count:   directive.Count,
	}
}

// storageDirectives validates storage directives to override an applications
// storage directives.
func storageDirectives(
	ctx context.Context,
	storageService StorageService,
	storage map[string]storage.Directive,
) (map[string]applicationservice.StorageDirectiveOverrides, error) {
	res := map[string]applicationservice.StorageDirectiveOverrides{}
	for storageName, storageDirective := range storage {
		sdo := applicationservice.StorageDirectiveOverrides{}
		if storageDirective.Count != 0 {
			if storageDirective.Count > math.MaxUint32 {
				return nil, errors.NotValidf(
					"storage directive %s count too large", storageName,
				)
			}
			count := uint32(storageDirective.Count)
			sdo.Count = &count
		}
		if storageDirective.Size != 0 {
			sdo.Size = &storageDirective.Size
		}
		if storageDirective.Pool != "" {
			poolUUID, err := storageService.GetStoragePoolUUID(
				ctx,
				storageDirective.Pool,
			)
			if err != nil {
				return nil, errors.Annotatef(err, "storage directive %s pool",
					storageName)
			}
			sdo.PoolUUID = &poolUUID
		}
		res[storageName] = sdo
	}
	return res, nil
}

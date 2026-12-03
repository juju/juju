// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usersecretsdrain

import (
	"context"

	"github.com/juju/errors"

	commonsecrets "github.com/juju/juju/apiserver/common/secrets"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/core/model"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	internallogger "github.com/juju/juju/internal/logger"
	"github.com/juju/juju/internal/secrets"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/rpc/params"
)

var logger = internallogger.GetLogger("juju.apiserver.usersecretsdrain")

// SecretsDrainAPI is the implementation for the SecretsDrain facade.
type SecretsDrainAPI struct {
	*commonsecrets.SecretsDrainAPI

	modelUUID            model.UUID
	secretBackendService SecretBackendService
	secretService        SecretService
}

// GetSecretBackendConfigs gets the config needed to create a client to secret backends for the drain worker.
func (s *SecretsDrainAPI) GetSecretBackendConfigs(ctx context.Context, arg params.SecretBackendArgs) (params.SecretBackendConfigResults, error) {
	if len(arg.BackendIDs) > 1 {
		return params.SecretBackendConfigResults{}, errors.Errorf("Maximumly only one backend ID can be specified for drain")
	}
	var backendID string
	if len(arg.BackendIDs) == 1 {
		backendID = arg.BackendIDs[0]
	}
	results := params.SecretBackendConfigResults{
		Results: make(map[string]params.SecretBackendConfigResult, 1),
	}
	cfgInfo, err := s.secretBackendService.DrainBackendConfigInfo(ctx, secretbackendservice.DrainBackendConfigParams{
		GrantedSecretsForDrainGetter: s.secretService.ListGrantedSecretsForDrain,
		Accessor: secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   s.modelUUID.String(),
		},
		ModelUUID:           s.modelUUID,
		BackendID:           backendID,
		IssuedTokenRecorder: s.secretService.CreateSecretBackendIssuedToken,
	})
	if err != nil {
		if errors.Is(err, secretbackenderrors.NotFound) {
			return results, apiservererrors.ParamsErrorf(
				params.CodeSecretBackendNotFound,
				"getting drain config for secret backend %q: %s", backendID, err.Error(),
			)
		}
		return results, errors.Trace(err)
	}
	if len(cfgInfo.Configs) == 0 {
		return results, errors.NotFoundf("no secret backends available")
	}
	results.ActiveID = cfgInfo.ActiveID
	for id, cfg := range cfgInfo.Configs {
		results.Results[id] = params.SecretBackendConfigResult{
			ControllerUUID: cfg.ControllerUUID,
			ModelUUID:      cfg.ModelUUID,
			ModelName:      cfg.ModelName,
			Draining:       true,
			Config: params.SecretBackendConfig{
				BackendType: cfg.BackendType,
				Params:      cfg.Config,
			},
		}
	}
	return results, nil
}

// GetSecretContentInfo returns the secret values for the specified secrets.
func (s *SecretsDrainAPI) GetSecretContentInfo(ctx context.Context, args params.GetSecretContentArgs) (params.SecretContentResults, error) {
	result := params.SecretContentResults{
		Results: make([]params.SecretContentResult, len(args.Args)),
	}
	for i, arg := range args.Args {
		content, backend, draining, err := s.getSecretContent(ctx, arg)
		if err != nil {
			// getSecretContent looks up the secret metadata, reads the
			// revision value and, for external secrets, resolves the
			// backend config, so every sentinel those three can return
			// needs translating here.
			switch {
			case errors.Is(err, secreterrors.SecretNotFound):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeSecretNotFound,
					"getting content for secret %q: %s", arg.URI, err.Error(),
				)
			case errors.Is(err, secreterrors.SecretRevisionNotFound):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeSecretRevisionNotFound,
					"getting content for secret %q: %s", arg.URI, err.Error(),
				)
			case errors.Is(err, secreterrors.PermissionDenied):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeUnauthorized,
					"cannot read secret %q: %s", arg.URI, err.Error(),
				)
			case errors.Is(err, secretbackenderrors.NotFound):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeSecretBackendNotFound,
					"getting content for secret %q: %s", arg.URI, err.Error(),
				)
			default:
				result.Results[i].Error = apiservererrors.ServerError(err)
			}
			continue
		}
		contentParams := params.SecretContentParams{}
		if content.ValueRef != nil {
			contentParams.ValueRef = &params.SecretValueRef{
				BackendID:  content.ValueRef.BackendID,
				RevisionID: content.ValueRef.RevisionID,
			}
		}
		if content.SecretValue != nil {
			contentParams.Data = content.SecretValue.EncodedValues()
		}
		result.Results[i].Content = contentParams
		if backend != nil {
			result.Results[i].BackendConfig = &params.SecretBackendConfigResult{
				ControllerUUID: backend.ControllerUUID,
				ModelUUID:      backend.ModelUUID,
				ModelName:      backend.ModelName,
				Draining:       draining,
				Config: params.SecretBackendConfig{
					BackendType: backend.BackendType,
					Params:      backend.Config,
				},
			}
		}
	}
	return result, nil
}

func (s *SecretsDrainAPI) getSecretContent(ctx context.Context, arg params.GetSecretContentArg) (
	*secrets.ContentParams, *provider.ModelBackendConfig, bool, error,
) {
	if arg.URI == "" {
		return nil, nil, false, errors.NewNotValid(nil, "empty URI")
	}

	uri, err := coresecrets.ParseURI(arg.URI)
	if err != nil {
		return nil, nil, false, errors.Trace(err)
	}
	logger.Debugf(ctx, "getting secret content for: %s", uri)

	md, err := s.secretService.GetSecret(ctx, uri)
	if err != nil {
		return nil, nil, false, errors.Trace(err)
	}

	val, valueRef, err := s.secretService.GetSecretValue(ctx, md.URI, md.LatestRevision, secret.SecretAccessor{
		Kind: secret.ModelAccessor,
		ID:   s.modelUUID.String(),
	})
	if err != nil {
		return nil, nil, false, errors.Trace(err)
	}
	content := &secrets.ContentParams{SecretValue: val, ValueRef: valueRef}
	if content.ValueRef == nil {
		// Internal secret.
		return content, nil, false, errors.Trace(err)
	}
	// Get backend config for external secret.
	backend, draining, err := s.getBackend(ctx, content.ValueRef.BackendID)
	return content, backend, draining, errors.Trace(err)
}

func (s *SecretsDrainAPI) getBackend(ctx context.Context, backendID string) (*provider.ModelBackendConfig, bool, error) {
	cfgInfo, err := s.secretBackendService.BackendConfigInfo(ctx, secretbackendservice.BackendConfigParams{
		GrantedSecretsGetter: s.secretService.ListGrantedSecretsForBackend,
		Accessor: secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   s.modelUUID.String(),
		},
		ModelUUID:           s.modelUUID,
		BackendIDs:          []string{backendID},
		SameController:      true,
		IssuedTokenRecorder: s.secretService.CreateSecretBackendIssuedToken,
	})
	if err != nil {
		return nil, false, errors.Trace(err)
	}
	cfg, ok := cfgInfo.Configs[backendID]
	if ok {
		return &provider.ModelBackendConfig{
			ControllerUUID: cfg.ControllerUUID,
			ModelUUID:      cfg.ModelUUID,
			ModelName:      cfg.ModelName,
			BackendConfig: provider.BackendConfig{
				BackendType: cfg.BackendType,
				Config:      cfg.Config,
			},
		}, backendID != cfgInfo.ActiveID, nil
	}
	return nil, false, errors.NotFoundf("secret backend %q", backendID)
}

// GetSecretRevisionContentInfo returns the secret values for the specified secret revisions.
func (s *SecretsDrainAPI) GetSecretRevisionContentInfo(ctx context.Context, arg params.SecretRevisionArg) (params.SecretContentResults, error) {
	result := params.SecretContentResults{
		Results: make([]params.SecretContentResult, len(arg.Revisions)),
	}
	uri, err := coresecrets.ParseURI(arg.URI)
	if err != nil {
		return params.SecretContentResults{}, errors.Trace(err)
	}

	for i, rev := range arg.Revisions {
		val, valueRef, err := s.secretService.GetSecretValue(ctx, uri, rev, secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   s.modelUUID.String(),
		})
		if err != nil {
			// GetSecretValue checks read access before reading the
			// revision, so it can fail with any of these three.
			switch {
			case errors.Is(err, secreterrors.SecretNotFound):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeSecretNotFound,
					"secret %q not found", arg.URI,
				)
			case errors.Is(err, secreterrors.SecretRevisionNotFound):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeSecretRevisionNotFound,
					"getting revision %d of secret %q: %s", rev, arg.URI, err.Error(),
				)
			case errors.Is(err, secreterrors.PermissionDenied):
				result.Results[i].Error = apiservererrors.ParamsErrorf(
					params.CodeUnauthorized,
					"cannot read secret %q: %s", arg.URI, err.Error(),
				)
			default:
				result.Results[i].Error = apiservererrors.ServerError(err)
			}
			continue
		}
		contentParams := params.SecretContentParams{}
		if valueRef != nil {
			contentParams.ValueRef = &params.SecretValueRef{
				BackendID:  valueRef.BackendID,
				RevisionID: valueRef.RevisionID,
			}
			backend, draining, err := s.getBackend(ctx, valueRef.BackendID)
			if err != nil {
				if errors.Is(err, secretbackenderrors.NotFound) {
					result.Results[i].Error = apiservererrors.ParamsErrorf(
						params.CodeSecretBackendNotFound,
						"getting backend %q for secret %q: %s",
						valueRef.BackendID, arg.URI, err.Error(),
					)
				} else {
					result.Results[i].Error = apiservererrors.ServerError(err)
				}
				continue
			}
			result.Results[i].BackendConfig = &params.SecretBackendConfigResult{
				ControllerUUID: backend.ControllerUUID,
				ModelUUID:      backend.ModelUUID,
				ModelName:      backend.ModelName,
				Draining:       draining,
				Config: params.SecretBackendConfig{
					BackendType: backend.BackendType,
					Params:      backend.Config,
				},
			}
		}
		if val != nil {
			contentParams.Data = val.EncodedValues()
		}
		result.Results[i].Content = contentParams
	}
	return result, nil
}

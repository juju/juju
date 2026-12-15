// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secrets

import (
	"github.com/juju/names/v6"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	coretesting "github.com/juju/juju/internal/testing"
)

//go:generate go run github.com/canonical/gomock/mockgen -package mocks -destination mocks/secretservice.go github.com/juju/juju/apiserver/facades/client/secrets SecretService,SecretBackendService,UserSecretBackendService

func NewTestAPI(
	authTag names.Tag,
	authorizer facade.Authorizer,
	secretService SecretService,
	secretBackendService SecretBackendService,
	userSecretBackendService UserSecretBackendService,
	modelName string,
) (*SecretsAPI, error) {
	if !authorizer.AuthClient() {
		return nil, apiservererrors.ErrPerm
	}

	return &SecretsAPI{
		authTag:                  authTag,
		authorizer:               authorizer,
		controllerUUID:           coretesting.ControllerTag.Id(),
		modelUUID:                coretesting.ModelTag.Id(),
		modelName:                modelName,
		secretService:            secretService,
		secretBackendService:     secretBackendService,
		userSecretBackendService: userSecretBackendService,
	}, nil
}

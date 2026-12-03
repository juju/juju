// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usersecretsdrain

import (
	"context"

	"github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/secret"
	secretservice "github.com/juju/juju/domain/secret/service"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	"github.com/juju/juju/internal/secrets/provider"
)

// SecretService provides access to the secret service.
type SecretService interface {
	GetSecret(ctx context.Context, uri *secrets.URI) (*secrets.SecretMetadata, error)
	GetSecretValue(context.Context, *secrets.URI, int, secret.SecretAccessor) (secrets.SecretValue, *secrets.ValueRef, error)
	ListGrantedSecretsForBackend(
		ctx context.Context, backendID string, role secrets.SecretRole, consumers ...secret.SecretAccessor,
	) ([]*secrets.SecretRevisionRef, error)
	ListGrantedSecretsForDrain(
		ctx context.Context, role secrets.SecretRole, consumers ...secret.SecretAccessor,
	) ([]*secrets.SecretRevisionRef, error)

	// CreateSecretBackendIssuedToken generates an issued-token UUID and
	// records a credential issued on behalf of a workload for an external
	// secret backend, returning the token UUID to embed in the credential.
	CreateSecretBackendIssuedToken(ctx context.Context, token secretservice.SecretBackendIssuedToken) (string, error)
}

// SecretBackendService provides access to the secret backend service,
type SecretBackendService interface {
	DrainBackendConfigInfo(
		ctx context.Context, p secretbackendservice.DrainBackendConfigParams,
	) (*provider.ModelBackendConfigInfo, error)
	BackendConfigInfo(
		ctx context.Context, p secretbackendservice.BackendConfigParams,
	) (*provider.ModelBackendConfigInfo, error)
}

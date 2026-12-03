// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usersecretsdrain

import (
	"context"

	"github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/secret"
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

	// CreateSecretBackendIssuedToken records a credential issued on
	// behalf of a workload for an external secret backend, or extends
	// the expiry of an existing record. Reusing a token UUID for a
	// different consumer, backend or access scope is refused.
	CreateSecretBackendIssuedToken(ctx context.Context, token secret.SecretBackendIssuedToken) error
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

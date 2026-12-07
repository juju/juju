// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secrets

import (
	"context"

	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/secrets"
	domainsecret "github.com/juju/juju/domain/secret"
	secretservice "github.com/juju/juju/domain/secret/service"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	"github.com/juju/juju/internal/secrets/provider"
)

// SecretService instances provide secret apis.
type SecretService interface {
	// Create and update secrets.

	CreateUserSecret(context.Context, *secrets.URI, secretservice.CreateUserSecretParams) error
	UpdateUserSecret(context.Context, *secrets.URI, secretservice.UpdateUserSecretParams) error
	ListGrantedSecretsForBackend(
		context.Context, string, secrets.SecretRole, ...domainsecret.SecretAccessor,
	) ([]*secrets.SecretRevisionRef, error)

	// View and fetch secrets.

	GetUserSecretURIByLabel(ctx context.Context, label string) (*secrets.URI, error)
	GetSecretContentFromBackend(
		ctx context.Context, uri *secrets.URI, rev int,
		getBackends secretservice.ModelBackendsGetter,
	) (secrets.SecretValue, error)
	ListSecrets(ctx context.Context, uri *secrets.URI,
		revision *int,
		labels domainsecret.Labels,
	) ([]*secrets.SecretMetadata, [][]*secrets.SecretRevisionMetadata, error)
	ListCharmSecrets(ctx context.Context, owners ...domainsecret.CharmSecretOwner) ([]*secrets.SecretMetadata, [][]*secrets.SecretRevisionMetadata, error)

	// Delete secrets.

	DeleteSecret(ctx context.Context, uri *secrets.URI, params domainsecret.DeleteSecretParams) error

	// Grant/revoke secret access.

	GetSecretGrants(ctx context.Context, uri *secrets.URI, role secrets.SecretRole) ([]secretservice.SecretAccess, error)
	GrantSecretAccess(ctx context.Context, uri *secrets.URI, p domainsecret.SecretAccessParams) error
	RevokeSecretAccess(ctx context.Context, uri *secrets.URI, p domainsecret.SecretAccessParams) error
}

// SecretBackendService provides access to the secret backend service,
type SecretBackendService interface {
	// GetBackendForUserSecrets returns a backend client restricted to
	// the user secrets the accessor may manage, and the ID of that
	// backend.
	GetBackendForUserSecrets(
		context.Context, secretbackendservice.UserSecretBackendParams,
	) (provider.SecretsBackend, string, error)
	// GetSecretBackendNames returns the names of all secret backends keyed
	// by backend UUID.
	GetSecretBackendNames(context.Context) (map[string]string, error)
	// GetModelSecretBackends returns the ID of the model's active secret
	// backend and clients for the model's secret backends, keyed by ID.
	GetModelSecretBackends(
		context.Context, coremodel.UUID,
	) (string, map[string]provider.SecretsBackend, error)
}

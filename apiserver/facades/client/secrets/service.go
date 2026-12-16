// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secrets

import (
	"context"

	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/secrets"
	domainsecret "github.com/juju/juju/domain/secret"
	secretservice "github.com/juju/juju/domain/secret/service"
	"github.com/juju/juju/internal/secrets/provider"
)

// SecretService instances provide secret apis.
type SecretService interface {
	// Create and update secrets.

	CreateUserSecret(context.Context, *secrets.URI, secretservice.CreateUserSecretParams) error
	UpdateUserSecret(context.Context, *secrets.URI, secretservice.UpdateUserSecretParams) error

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
	// GetSecretBackendNames returns the names of all secret backends keyed
	// by backend UUID.
	GetSecretBackendNames(context.Context) (map[string]string, error)
	// GetModelSecretBackends returns the ID of the model's active secret
	// backend and clients for the model's secret backends, keyed by ID.
	GetModelSecretBackends(
		context.Context, coremodel.UUID,
	) (string, map[string]provider.SecretsBackend, error)
}

// UserSecretBackendService provides backend clients for managing the model's
// user secrets.
type UserSecretBackendService interface {
	// GetBackendForUserSecrets returns a client for the model's active
	// secret backend, restricted to the user secrets the accessor may
	// manage, and the ID of that backend.
	GetBackendForUserSecrets(
		ctx context.Context, accessor domainsecret.SecretAccessor,
		newSecretIDs ...string,
	) (provider.SecretsBackend, string, error)
}

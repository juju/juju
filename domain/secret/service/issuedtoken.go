// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"time"

	coreerrors "github.com/juju/juju/core/errors"
	domainsecret "github.com/juju/juju/domain/secret"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/uuid"
)

// SecretBackendIssuedToken identifies a credential issued on behalf of a
// workload for an external secret backend (Vault or Kubernetes).
type SecretBackendIssuedToken struct {
	// BackendUUID is the UUID of the controller secret backend the
	// credential was issued against.
	BackendUUID uuid.UUID
	// ConsumerKind is the kind of entity the credential was issued to.
	ConsumerKind domainsecret.SecretAccessorKind
	// ConsumerID is the identifying name of the entity the credential was
	// issued to.
	ConsumerID string
	ExpireTime time.Time
	// ScopeHash is a deterministic hash of the access scope the credential
	// was issued for.
	ScopeHash string
}

// Validate checks that the token identifies a backend, a supported consumer
// and a non-zero expiry and scope.
func (t SecretBackendIssuedToken) Validate() error {
	if t.BackendUUID == (uuid.UUID{}) {
		return errors.Errorf("backend UUID is zero: %w", coreerrors.NotValid)
	}
	switch t.ConsumerKind {
	case domainsecret.ApplicationAccessor, domainsecret.UnitAccessor, domainsecret.ModelAccessor:
	default:
		return errors.Errorf("consumer kind %q is not valid: %w", t.ConsumerKind, coreerrors.NotValid)
	}
	if t.ConsumerID == "" {
		return errors.Errorf("consumer ID is empty: %w", coreerrors.NotValid)
	}
	if t.ExpireTime.IsZero() {
		return errors.Errorf("expiry time is zero: %w", coreerrors.NotValid)
	}
	if t.ScopeHash == "" {
		return errors.Errorf("scope hash is empty: %w", coreerrors.NotValid)
	}
	return nil
}

// IssuedTokenRecorder mints and records a credential issued on behalf of a
// workload for an external secret backend, returning the UUID that
// identifies the new issued token. The record must be written before the
// credential itself is handed to its consumer, so the consumer can be
// attributed, and the credential revoked, from the moment it is usable.
type IssuedTokenRecorder func(
	ctx context.Context, token SecretBackendIssuedToken,
) (string, error)

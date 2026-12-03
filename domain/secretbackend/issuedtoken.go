// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secretbackend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"slices"
	"time"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/domain/secret"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/uuid"
)

// SecretBackendIssuedToken records a credential issued on behalf of a
// workload so it can access an external secret backend (Vault or
// Kubernetes).
//
// The credential itself is short-lived and its lifetime is enforced by the
// backend. The record is bookkeeping only: it holds no credential material
// and grants no access. It exists so the backend permission objects the
// credential is bound to can be attributed, reused, revoked and cleaned up.
type SecretBackendIssuedToken struct {
	// TokenUUID identifies the issued credential.
	TokenUUID string
	// BackendUUID is the UUID of the controller secret backend the
	// credential was issued against.
	BackendUUID string
	// ConsumerKind is the kind of entity the credential was issued to.
	ConsumerKind secret.SecretAccessorKind
	// ConsumerID is the identifying name of the entity the credential was
	// issued to.
	ConsumerID string
	ExpireTime time.Time
	// ScopeHash is a deterministic hash of the access scope the credential
	// was issued for.
	ScopeHash string
}

// Validate checks that the issued-token record has all required identifiers,
// a supported consumer kind and a non-zero expiry.
func (t SecretBackendIssuedToken) Validate() error {
	if _, err := uuid.UUIDFromString(t.TokenUUID); err != nil {
		return errors.Errorf("token UUID %q is not valid: %w", t.TokenUUID, coreerrors.NotValid)
	}
	if _, err := uuid.UUIDFromString(t.BackendUUID); err != nil {
		return errors.Errorf("backend UUID %q is not valid: %w", t.BackendUUID, coreerrors.NotValid)
	}
	switch t.ConsumerKind {
	case secret.ApplicationAccessor, secret.UnitAccessor, secret.ModelAccessor:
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

// SecretBackendIssuedTokenScopeHash returns a deterministic hash of the
// access scope a credential is issued for: the drain flag, the owned secret
// IDs and the owned and readable revision IDs.
//
// The hash is the equality key for deciding whether an existing issued token
// can be reused for a later request. Each input is sorted and deduplicated so
// the hash is independent of the order the scope was assembled in and of
// repeated identifiers, which are semantically the same scope.
//
// The encoding/json v2 field names and order and the SHA-256 algorithm form
// a persistence format for stored scope hashes. Changing them requires a
// data migration.
func SecretBackendIssuedTokenScopeHash(
	forDrain bool, ownedSecretIDs []string, ownedRevisionIDs []string, readRevisionIDs []string,
) (string, error) {
	sortedOwnedIDs := append([]string(nil), ownedSecretIDs...)
	slices.Sort(sortedOwnedIDs)
	sortedOwnedIDs = slices.Compact(sortedOwnedIDs)
	sortedOwnedRevisionIDs := append([]string(nil), ownedRevisionIDs...)
	slices.Sort(sortedOwnedRevisionIDs)
	sortedOwnedRevisionIDs = slices.Compact(sortedOwnedRevisionIDs)
	sortedReadRevisionIDs := append([]string(nil), readRevisionIDs...)
	slices.Sort(sortedReadRevisionIDs)
	sortedReadRevisionIDs = slices.Compact(sortedReadRevisionIDs)

	payload := struct {
		ForDrain  bool     `json:"for-drain"`
		OwnedIDs  []string `json:"owned-ids"`
		OwnedRevs []string `json:"owned-revs"`
		ReadRevs  []string `json:"read-revs"`
	}{
		ForDrain:  forDrain,
		OwnedIDs:  sortedOwnedIDs,
		OwnedRevs: sortedOwnedRevisionIDs,
		ReadRevs:  sortedReadRevisionIDs,
	}
	h := sha256.New()
	if err := json.MarshalWrite(h, payload, json.DefaultOptionsV2()); err != nil {
		return "", errors.Errorf("encoding issued token scope: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

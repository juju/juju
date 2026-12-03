// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"time"

	"github.com/canonical/sqlair"

	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/watcher/eventsource"
	domainsecret "github.com/juju/juju/domain/secret"
	"github.com/juju/juju/domain/secretbackend"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/internal/errors"
)

// secretBackendIssuedToken is the state representation of a row in the
// secret_backend_issued_token table.
type secretBackendIssuedToken struct {
	TokenUUID    string    `db:"token_uuid"`
	BackendUUID  string    `db:"backend_uuid"`
	ConsumerKind string    `db:"consumer_kind"`
	ConsumerID   string    `db:"consumer_id"`
	ExpireTime   time.Time `db:"expire_time"`
	ScopeHash    string    `db:"scope_hash"`
}

func (t secretBackendIssuedToken) toDomain() secretbackend.SecretBackendIssuedToken {
	return secretbackend.SecretBackendIssuedToken{
		TokenUUID:    t.TokenUUID,
		BackendUUID:  t.BackendUUID,
		ConsumerKind: domainsecret.SecretAccessorKind(t.ConsumerKind),
		ConsumerID:   t.ConsumerID,
		ExpireTime:   t.ExpireTime.UTC(),
		ScopeHash:    t.ScopeHash,
	}
}

type (
	secretBackendIssuedTokens        []secretBackendIssuedToken
	secretBackendIssuedTokenUUIDs    []string
	secretBackendIssuedTokenExpiries []secretBackendIssuedTokenExpiry
)

type secretBackendIssuedTokenExpiry struct {
	ExpireTime time.Time `db:"expire_time"`
}

// CreateSecretBackendIssuedToken records a credential issued on behalf of a
// workload, or extends the expiry of an existing record.
//
// The operation is an idempotent upsert keyed on the token UUID. Reusing a
// token UUID for a different consumer, backend or access scope is refused
// with an error satisfying
// [secretbackenderrors.SecretBackendIssuedTokenConflict].
func (s *ModelState) CreateSecretBackendIssuedToken(
	ctx context.Context, token secretbackend.SecretBackendIssuedToken,
) error {
	if err := token.Validate(); err != nil {
		return errors.Capture(err)
	}
	db, err := s.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	row := secretBackendIssuedToken{
		TokenUUID:    token.TokenUUID,
		BackendUUID:  token.BackendUUID,
		ConsumerKind: string(token.ConsumerKind),
		ConsumerID:   token.ConsumerID,
		ExpireTime:   token.ExpireTime.UTC().Truncate(time.Second),
		ScopeHash:    token.ScopeHash,
	}

	selectStmt, err := s.Prepare(`
SELECT &secretBackendIssuedToken.*
FROM   secret_backend_issued_token
WHERE  token_uuid = $secretBackendIssuedToken.token_uuid`, row)
	if err != nil {
		return errors.Capture(err)
	}
	insertStmt, err := s.Prepare(`
INSERT INTO secret_backend_issued_token (*)
VALUES ($secretBackendIssuedToken.*)`, row)
	if err != nil {
		return errors.Capture(err)
	}
	extendStmt, err := s.Prepare(`
UPDATE secret_backend_issued_token
SET    expire_time = $secretBackendIssuedToken.expire_time
WHERE  token_uuid = $secretBackendIssuedToken.token_uuid`, row)
	if err != nil {
		return errors.Capture(err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var existing secretBackendIssuedToken
		err := tx.Query(ctx, selectStmt, row).Get(&existing)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Capture(tx.Query(ctx, insertStmt, row).Run())
		}
		if err != nil {
			return errors.Errorf("querying issued token %q: %w", row.TokenUUID, err)
		}
		if existing.ConsumerKind != row.ConsumerKind ||
			existing.ConsumerID != row.ConsumerID {
			return errors.Errorf(
				"issued token %q already exists for consumer %q/%q; cannot reuse it for consumer %q/%q",
				row.TokenUUID,
				existing.ConsumerKind, existing.ConsumerID,
				row.ConsumerKind, row.ConsumerID,
			).Add(secretbackenderrors.SecretBackendIssuedTokenConflict)
		}
		if existing.BackendUUID != row.BackendUUID {
			return errors.Errorf(
				"issued token %q already exists on backend %q; cannot reuse it on backend %q",
				row.TokenUUID, existing.BackendUUID, row.BackendUUID,
			).Add(secretbackenderrors.SecretBackendIssuedTokenConflict)
		}
		if existing.ScopeHash != row.ScopeHash {
			// Token UUID names one backend permission-object set for one
			// scope, so it must never be reused for a different scope. The
			// caller mints a new token instead.
			return errors.Errorf(
				"issued token %q already exists for a different access scope; mint a new token",
				row.TokenUUID,
			).Add(secretbackenderrors.SecretBackendIssuedTokenConflict)
		}
		if !row.ExpireTime.After(existing.ExpireTime) {
			return nil
		}
		return errors.Capture(tx.Query(ctx, extendStmt, row).Run())
	}))
}

// GetSecretBackendIssuedTokens returns every recorded issued token, oldest
// expiry first. It is used by model teardown, which must revoke unexpired
// tokens as well as due ones.
func (s *ModelState) GetSecretBackendIssuedTokens(ctx context.Context) ([]secretbackend.SecretBackendIssuedToken, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	stmt, err := s.Prepare(`
SELECT &secretBackendIssuedToken.*
FROM   secret_backend_issued_token
ORDER BY expire_time`, secretBackendIssuedToken{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows secretBackendIssuedTokens
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting issued tokens: %w", err)
	}
	return rows.toDomain(), nil
}

// GetSecretBackendIssuedTokensUntil returns the issued tokens that expire at
// or before the given time, oldest first. It is used by revocation to find
// the tokens that are due to be cleaned up.
func (s *ModelState) GetSecretBackendIssuedTokensUntil(
	ctx context.Context, until time.Time,
) ([]secretbackend.SecretBackendIssuedToken, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	input := secretBackendIssuedToken{ExpireTime: until.UTC()}
	stmt, err := s.Prepare(`
SELECT &secretBackendIssuedToken.*
FROM   secret_backend_issued_token
WHERE  expire_time <= $secretBackendIssuedToken.expire_time
ORDER BY expire_time`, input)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows secretBackendIssuedTokens
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, input).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting issued tokens until %s: %w", until, err)
	}
	return rows.toDomain(), nil
}

// GetSecretBackendIssuedTokensForConsumer returns all issued tokens held by
// the given consumer, oldest first. It is used to decide whether a request
// can reuse an existing record.
func (s *ModelState) GetSecretBackendIssuedTokensForConsumer(
	ctx context.Context, consumerKind domainsecret.SecretAccessorKind, consumerID string,
) ([]secretbackend.SecretBackendIssuedToken, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	input := secretBackendIssuedToken{
		ConsumerKind: string(consumerKind),
		ConsumerID:   consumerID,
	}
	stmt, err := s.Prepare(`
SELECT &secretBackendIssuedToken.*
FROM   secret_backend_issued_token
WHERE  consumer_kind = $secretBackendIssuedToken.consumer_kind
AND    consumer_id = $secretBackendIssuedToken.consumer_id
ORDER BY expire_time`, input)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows secretBackendIssuedTokens
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, input).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting issued tokens for consumer %q/%q: %w", consumerKind, consumerID, err)
	}
	return rows.toDomain(), nil
}

// DeleteSecretBackendIssuedTokens removes the issued token records with the
// given UUIDs. It is used after the backend permission objects have been
// revoked.
func (s *ModelState) DeleteSecretBackendIssuedTokens(ctx context.Context, tokenUUIDs ...string) error {
	if len(tokenUUIDs) == 0 {
		return nil
	}
	db, err := s.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	input := secretBackendIssuedTokenUUIDs(tokenUUIDs)
	stmt, err := s.Prepare(`
DELETE FROM secret_backend_issued_token
WHERE  token_uuid IN ($secretBackendIssuedTokenUUIDs[:])`, input)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(tx.Query(ctx, stmt, input).Run())
	})
	if err != nil {
		return errors.Errorf("deleting issued tokens: %w", err)
	}
	return nil
}

// GetNextSecretBackendIssuedTokenExpiry returns the earliest expiry time of
// any recorded issued token as a UTC timestamp, or nil if there are no
// records. Expiry times are persisted with whole-second precision, so the
// returned time carries that precision without further truncation on read.
func (s *ModelState) GetNextSecretBackendIssuedTokenExpiry(ctx context.Context) (*time.Time, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	stmt, err := s.Prepare(`
SELECT &secretBackendIssuedToken.expire_time
FROM   secret_backend_issued_token
ORDER BY expire_time
LIMIT 1`, secretBackendIssuedToken{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var result secretBackendIssuedToken
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		result = secretBackendIssuedToken{}
		err := tx.Query(ctx, stmt).Get(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting next issued token expiry: %w", err)
	}
	if result.ExpireTime.IsZero() {
		return nil, nil
	}
	expireTime := result.ExpireTime.UTC()
	return &expireTime, nil
}

// SecretBackendIssuedTokenCreatedNamespace is the change-log namespace
// emitted when a secret backend issued token is recorded. It fires only on insert.
const SecretBackendIssuedTokenCreatedNamespace = "custom_secret_backend_issued_token_created"

// InitialWatchStatementForSecretBackendIssuedTokenExpiry returns the
// namespace and initial query for watching issued token creation.
func (s *ModelState) InitialWatchStatementForSecretBackendIssuedTokenExpiry() (string, eventsource.NamespaceQuery) {
	query := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		return s.getSecretBackendIssuedTokenExpiries(ctx, runner)
	}
	return SecretBackendIssuedTokenCreatedNamespace, query
}

func (s *ModelState) getSecretBackendIssuedTokenExpiries(
	ctx context.Context, runner coredatabase.TxnRunner,
) ([]string, error) {
	stmt, err := s.Prepare(`
SELECT DISTINCT expire_time AS &secretBackendIssuedTokenExpiry.expire_time
FROM   secret_backend_issued_token
ORDER BY expire_time`, secretBackendIssuedTokenExpiry{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows secretBackendIssuedTokenExpiries
	err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting issued token expiries: %w", err)
	}
	result := make([]string, len(rows))
	for i, row := range rows {
		result[i] = row.ExpireTime.UTC().Format(time.RFC3339)
	}
	return result, nil
}

func (rows secretBackendIssuedTokens) toDomain() []secretbackend.SecretBackendIssuedToken {
	result := make([]secretbackend.SecretBackendIssuedToken, len(rows))
	for i, row := range rows {
		result[i] = row.toDomain()
	}
	return result
}

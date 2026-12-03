// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	stdtesting "testing"
	"time"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	schematesting "github.com/juju/juju/domain/schema/testing"
	domainsecret "github.com/juju/juju/domain/secret"
	"github.com/juju/juju/domain/secretbackend"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/internal/uuid"
)

type issuedTokenSuite struct {
	schematesting.ModelSuite

	state *ModelState
}

func TestIssuedTokenSuite(t *stdtesting.T) {
	tc.Run(t, &issuedTokenSuite{})
}

func (s *issuedTokenSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)
	s.state = NewModelState(s.TxnRunnerFactory())
}

var testBaseTime = time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)

func (s *issuedTokenSuite) newToken(
	consumerKind domainsecret.SecretAccessorKind,
	consumerID string,
	expireTime time.Time,
	scopeHash string,
) secretbackend.SecretBackendIssuedToken {
	return secretbackend.SecretBackendIssuedToken{
		TokenUUID:    uuid.MustNewUUID().String(),
		BackendUUID:  uuid.MustNewUUID().String(),
		ConsumerKind: consumerKind,
		ConsumerID:   consumerID,
		ExpireTime:   expireTime,
		ScopeHash:    scopeHash,
	}
}

func (s *issuedTokenSuite) getAllTokens(c *tc.C) []secretbackend.SecretBackendIssuedToken {
	got, err := s.state.GetSecretBackendIssuedTokens(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	return got
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedToken(c *tc.C) {
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(c.Context(), token)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.getAllTokens(c), tc.DeepEquals, []secretbackend.SecretBackendIssuedToken{token})
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenValidates(c *tc.C) {
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime, "scope-1")
	token.ScopeHash = ""

	err := s.state.CreateSecretBackendIssuedToken(c.Context(), token)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(s.getAllTokens(c), tc.HasLen, 0)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenExtendsExpiry(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	// Reusing the same token with the same consumer and scope extends its
	// expiry rather than creating a second record.
	token.ExpireTime = testBaseTime.Add(20 * time.Minute)
	err = s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0].ExpireTime.UTC(), tc.Equals, testBaseTime.Add(20*time.Minute))
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenDoesNotReduceExpiry(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(20*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	// An older retry must not move the expiry backwards.
	token.ExpireTime = testBaseTime.Add(10 * time.Minute)
	err = s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0].ExpireTime.UTC(), tc.Equals, testBaseTime.Add(20*time.Minute))
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenTruncatesExpiryToSeconds(c *tc.C) {
	token := s.newToken(domainsecret.UnitAccessor, "app/0",
		testBaseTime.Add(123456789*time.Nanosecond), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(c.Context(), token)
	c.Assert(err, tc.ErrorIsNil)

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0].ExpireTime.UTC(), tc.Equals, testBaseTime)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenStoresUTC(c *tc.C) {
	zone := time.FixedZone("plus-two", 2*60*60)
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.In(zone), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(c.Context(), token)
	c.Assert(err, tc.ErrorIsNil)

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0].ExpireTime.Equal(testBaseTime), tc.IsTrue)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenRejectsDifferentConsumer(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	// The same UUID may not be reused for a different consumer.
	token.ConsumerID = "app/1"
	err = s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIs, secretbackenderrors.SecretBackendIssuedTokenConflict)
	c.Check(s.getAllTokens(c), tc.HasLen, 1)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenRejectsDifferentConsumerKind(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	token.ConsumerKind = domainsecret.ApplicationAccessor
	err = s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIs, secretbackenderrors.SecretBackendIssuedTokenConflict)
	c.Check(s.getAllTokens(c), tc.HasLen, 1)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenRejectsDifferentBackend(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIsNil)

	token.BackendUUID = uuid.MustNewUUID().String()
	err = s.state.CreateSecretBackendIssuedToken(ctx, token)
	c.Assert(err, tc.ErrorIs, secretbackenderrors.SecretBackendIssuedTokenConflict)
	c.Check(s.getAllTokens(c), tc.HasLen, 1)
}

func (s *issuedTokenSuite) TestCreateSecretBackendIssuedTokenRejectsDifferentScope(c *tc.C) {
	ctx := c.Context()
	original := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	err := s.state.CreateSecretBackendIssuedToken(ctx, original)
	c.Assert(err, tc.ErrorIsNil)

	conflicting := original
	conflicting.ScopeHash = "scope-2"
	err = s.state.CreateSecretBackendIssuedToken(ctx, conflicting)
	c.Assert(err, tc.ErrorIs, secretbackenderrors.SecretBackendIssuedTokenConflict)
	c.Check(s.getAllTokens(c), tc.HasLen, 1)
}

func (s *issuedTokenSuite) TestGetSecretBackendIssuedTokens(c *tc.C) {
	ctx := c.Context()

	empty := s.getAllTokens(c)
	c.Assert(empty, tc.HasLen, 0)

	first := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")
	second := s.newToken(domainsecret.ApplicationAccessor, "app", testBaseTime.Add(-time.Minute), "scope-2")
	for _, token := range []secretbackend.SecretBackendIssuedToken{first, second} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 2)
	// Oldest expiry first.
	c.Check(got[0].TokenUUID, tc.Equals, second.TokenUUID)
	c.Check(got[1].TokenUUID, tc.Equals, first.TokenUUID)
}

func (s *issuedTokenSuite) TestGetSecretBackendIssuedTokensUntil(c *tc.C) {
	ctx := c.Context()

	due := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(-time.Minute), "scope-1")
	alsoDue := s.newToken(domainsecret.ApplicationAccessor, "app", testBaseTime, "scope-2")
	notDue := s.newToken(domainsecret.ModelAccessor, s.ModelUUID(), testBaseTime.Add(time.Minute), "scope-3")
	for _, token := range []secretbackend.SecretBackendIssuedToken{due, alsoDue, notDue} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	got, err := s.state.GetSecretBackendIssuedTokensUntil(ctx, testBaseTime)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 2)
	// Oldest expiry first.
	c.Check(got[0].TokenUUID, tc.Equals, due.TokenUUID)
	c.Check(got[1].TokenUUID, tc.Equals, alsoDue.TokenUUID)
}

func (s *issuedTokenSuite) TestGetSecretBackendIssuedTokensForConsumer(c *tc.C) {
	ctx := c.Context()

	first := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")
	second := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(20*time.Minute), "scope-2")
	otherUnit := s.newToken(domainsecret.UnitAccessor, "app/1", testBaseTime.Add(10*time.Minute), "scope-1")
	// An application accessor with the same ID is a different consumer.
	otherKind := s.newToken(domainsecret.ApplicationAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")
	for _, token := range []secretbackend.SecretBackendIssuedToken{first, second, otherUnit, otherKind} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	got, err := s.state.GetSecretBackendIssuedTokensForConsumer(ctx, domainsecret.UnitAccessor, "app/0")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 2)
	// Oldest expiry first.
	c.Check(got[0].TokenUUID, tc.Equals, first.TokenUUID)
	c.Check(got[1].TokenUUID, tc.Equals, second.TokenUUID)
}

func (s *issuedTokenSuite) TestDeleteSecretBackendIssuedTokens(c *tc.C) {
	ctx := c.Context()

	first := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")
	second := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(20*time.Minute), "scope-2")
	third := s.newToken(domainsecret.UnitAccessor, "app/1", testBaseTime.Add(30*time.Minute), "scope-3")
	for _, token := range []secretbackend.SecretBackendIssuedToken{first, second, third} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	// Single deletion.
	err := s.state.DeleteSecretBackendIssuedTokens(ctx, first.TokenUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Multiple deletion, tolerating an unknown UUID.
	err = s.state.DeleteSecretBackendIssuedTokens(ctx, third.TokenUUID, uuid.MustNewUUID().String())
	c.Assert(err, tc.ErrorIsNil)

	got := s.getAllTokens(c)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0].TokenUUID, tc.Equals, second.TokenUUID)
}

func (s *issuedTokenSuite) TestDeleteSecretBackendIssuedTokensNoIDs(c *tc.C) {
	err := s.state.DeleteSecretBackendIssuedTokens(c.Context())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *issuedTokenSuite) TestGetNextSecretBackendIssuedTokenExpiryNoTokens(c *tc.C) {
	got, err := s.state.GetNextSecretBackendIssuedTokenExpiry(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.IsNil)
}

func (s *issuedTokenSuite) TestGetNextSecretBackendIssuedTokenExpiry(c *tc.C) {
	ctx := c.Context()

	early := testBaseTime.Add(5 * time.Minute)
	late := testBaseTime.Add(30 * time.Minute)
	for _, token := range []secretbackend.SecretBackendIssuedToken{
		s.newToken(domainsecret.UnitAccessor, "app/0", late, "scope-1"),
		s.newToken(domainsecret.UnitAccessor, "app/1", early, "scope-2"),
	} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	got, err := s.state.GetNextSecretBackendIssuedTokenExpiry(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.NotNil)
	c.Check(got.UTC(), tc.Equals, early)
}

func (s *issuedTokenSuite) TestSecretBackendIssuedTokenWatchIsInsertOnly(c *tc.C) {
	ctx := c.Context()
	token := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")

	// Recording a token fires the watch once with its expiry.
	c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	changes := s.watchChanges(c)
	c.Assert(changes, tc.HasLen, 1)
	c.Check(changes[0], tc.Equals, token.ExpireTime.UTC().Format(time.RFC3339))

	// Extending a record is an update, not an insertion, so it does not fire
	// the insert-only watch.
	token.ExpireTime = token.ExpireTime.Add(10 * time.Minute)
	c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	c.Check(s.watchChanges(c), tc.HasLen, 1)

	// Deleting a token must not fire the watch again.
	c.Assert(s.state.DeleteSecretBackendIssuedTokens(ctx, token.TokenUUID), tc.ErrorIsNil)
	c.Check(s.watchChanges(c), tc.HasLen, 1)
}

func (s *issuedTokenSuite) TestInitialWatchStatementForSecretBackendIssuedTokenExpiry(c *tc.C) {
	ctx := c.Context()

	table, query := s.state.InitialWatchStatementForSecretBackendIssuedTokenExpiry()
	c.Check(table, tc.Equals, SecretBackendIssuedTokenCreatedNamespace)

	initial, err := query(ctx, s.ModelTxnRunner())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initial, tc.HasLen, 0)

	first := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(10*time.Minute), "scope-1")
	second := s.newToken(domainsecret.UnitAccessor, "app/1", testBaseTime.Add(20*time.Minute), "scope-2")
	c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, first), tc.ErrorIsNil)
	c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, second), tc.ErrorIsNil)

	initial, err = query(ctx, s.ModelTxnRunner())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initial, tc.SameContents, []string{
		first.ExpireTime.UTC().Format(time.RFC3339),
		second.ExpireTime.UTC().Format(time.RFC3339),
	})
}

func (s *issuedTokenSuite) TestInitialWatchStatementDistinctOrderedExpiries(c *tc.C) {
	ctx := c.Context()

	late := s.newToken(domainsecret.UnitAccessor, "app/0", testBaseTime.Add(20*time.Minute), "scope-1")
	earlyA := s.newToken(domainsecret.UnitAccessor, "app/1", testBaseTime.Add(5*time.Minute), "scope-2")
	earlyB := s.newToken(domainsecret.ModelAccessor, s.ModelUUID(), testBaseTime.Add(5*time.Minute), "scope-3")
	for _, token := range []secretbackend.SecretBackendIssuedToken{late, earlyA, earlyB} {
		c.Assert(s.state.CreateSecretBackendIssuedToken(ctx, token), tc.ErrorIsNil)
	}

	_, query := s.state.InitialWatchStatementForSecretBackendIssuedTokenExpiry()
	initial, err := query(ctx, s.ModelTxnRunner())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initial, tc.DeepEquals, []string{
		testBaseTime.Add(5 * time.Minute).Format(time.RFC3339),
		testBaseTime.Add(20 * time.Minute).Format(time.RFC3339),
	})
}

// watchChanges returns the change log entries for the insert-only issued
// token namespace.
func (s *issuedTokenSuite) watchChanges(c *tc.C) []string {
	var changes []string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		changes = nil
		rows, err := tx.QueryContext(ctx, `
SELECT cl.changed
FROM   change_log cl
JOIN   change_log_namespace n ON n.id = cl.namespace_id
WHERE  n.namespace = ?`, SecretBackendIssuedTokenCreatedNamespace)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var changed string
			if err := rows.Scan(&changed); err != nil {
				return err
			}
			changes = append(changes, changed)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	return changes
}

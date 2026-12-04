// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secret

import (
	"context"
	stdtesting "testing"
	"time"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

type issuedTokenSuite struct {
	coretesting.BaseSuite
}

type issuedTokenRecorderFunc func(context.Context, SecretBackendIssuedToken) error

func (f issuedTokenRecorderFunc) CreateSecretBackendIssuedToken(
	ctx context.Context, token SecretBackendIssuedToken,
) error {
	return f(ctx, token)
}

func TestIssuedTokenSuite(t *stdtesting.T) {
	tc.Run(t, &issuedTokenSuite{})
}

func (s *issuedTokenSuite) validToken() SecretBackendIssuedToken {
	return SecretBackendIssuedToken{
		TokenUUID:    uuid.MustNewUUID().String(),
		BackendUUID:  uuid.MustNewUUID().String(),
		ConsumerKind: UnitAccessor,
		ConsumerID:   "app/0",
		ExpireTime:   time.Now().Add(time.Minute),
		ScopeHash:    "scope-hash",
	}
}

func (s *issuedTokenSuite) TestValidateConsumerKindsAccepted(c *tc.C) {
	for _, kind := range []SecretAccessorKind{ApplicationAccessor, UnitAccessor, ModelAccessor} {
		token := s.validToken()
		token.ConsumerKind = kind
		err := token.Validate()
		c.Check(err, tc.ErrorIsNil, tc.Commentf("kind %q", kind))
	}
}

func (s *issuedTokenSuite) TestValidateTokenUUID(c *tc.C) {
	token := s.validToken()
	token.TokenUUID = "not-a-uuid"
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestValidateBackendUUID(c *tc.C) {
	token := s.validToken()
	token.BackendUUID = "not-a-uuid"
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestValidateConsumerKind(c *tc.C) {
	token := s.validToken()
	token.ConsumerKind = "machine"
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestValidateConsumerID(c *tc.C) {
	token := s.validToken()
	token.ConsumerID = ""
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestValidateExpireTime(c *tc.C) {
	token := s.validToken()
	token.ExpireTime = time.Time{}
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestValidateScopeHash(c *tc.C) {
	token := s.validToken()
	token.ScopeHash = ""
	err := token.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *issuedTokenSuite) TestRecordNewSecretBackendIssuedToken(c *tc.C) {
	tokenUUID := uuid.MustNewUUID()
	backendUUID := uuid.MustNewUUID().String()
	expireTime := time.Now().Add(10 * time.Minute)
	var recorded SecretBackendIssuedToken

	got, err := RecordNewSecretBackendIssuedToken(
		c.Context(),
		issuedTokenRecorderFunc(func(_ context.Context, token SecretBackendIssuedToken) error {
			recorded = token
			return nil
		}),
		RecordNewSecretBackendIssuedTokenParams{
			BackendUUID:      backendUUID,
			ConsumerKind:     UnitAccessor,
			ConsumerID:       "app/0",
			ExpireTime:       expireTime,
			ForDrain:         true,
			OwnedSecretIDs:   []string{"secret-1"},
			OwnedRevisionIDs: []string{"owned-1"},
			ReadRevisionIDs:  []string{"read-1"},
			UUIDGenerator: func() (uuid.UUID, error) {
				return tokenUUID, nil
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.Equals, tokenUUID.String())
	c.Check(recorded, tc.DeepEquals, SecretBackendIssuedToken{
		TokenUUID:    tokenUUID.String(),
		BackendUUID:  backendUUID,
		ConsumerKind: UnitAccessor,
		ConsumerID:   "app/0",
		ExpireTime:   expireTime,
		ScopeHash: SecretBackendIssuedTokenScopeHash(
			true, []string{"secret-1"}, []string{"owned-1"}, []string{"read-1"},
		),
	})
}

func (s *issuedTokenSuite) TestRecordNewSecretBackendIssuedTokenUUIDError(c *tc.C) {
	recorderCalled := false
	_, err := RecordNewSecretBackendIssuedToken(
		c.Context(),
		issuedTokenRecorderFunc(func(context.Context, SecretBackendIssuedToken) error {
			recorderCalled = true
			return nil
		}),
		RecordNewSecretBackendIssuedTokenParams{
			UUIDGenerator: func() (uuid.UUID, error) {
				return uuid.UUID{}, errors.New("boom")
			},
		},
	)
	c.Assert(err, tc.ErrorMatches, "generating issued token uuid: boom")
	c.Check(recorderCalled, tc.IsFalse)
}

func (s *issuedTokenSuite) TestRecordNewSecretBackendIssuedTokenRecordError(c *tc.C) {
	tokenUUID := uuid.MustNewUUID()
	_, err := RecordNewSecretBackendIssuedToken(
		c.Context(),
		issuedTokenRecorderFunc(func(context.Context, SecretBackendIssuedToken) error {
			return errors.New("boom")
		}),
		RecordNewSecretBackendIssuedTokenParams{
			UUIDGenerator: func() (uuid.UUID, error) {
				return tokenUUID, nil
			},
		},
	)
	c.Assert(err, tc.ErrorMatches, `recording issued token "`+tokenUUID.String()+`": boom`)
}

func (s *issuedTokenSuite) TestScopeHashGolden(c *tc.C) {
	got := SecretBackendIssuedTokenScopeHash(
		false, []string{"secret-b", "secret-a"}, nil, []string{"rev-1"},
	)
	c.Check(got, tc.Equals, "02e8d6dc9a6cb7d1eff1a7301807d9d85b6f069442832e5b38db26f74d734e4e")
}

func (s *issuedTokenSuite) TestScopeHashOwnedIDsOrderIndependent(c *tc.C) {
	first := SecretBackendIssuedTokenScopeHash(false, []string{"a", "b"}, []string{"r1"}, nil)
	second := SecretBackendIssuedTokenScopeHash(false, []string{"b", "a"}, []string{"r1"}, nil)
	c.Check(first, tc.Equals, second)
}

func (s *issuedTokenSuite) TestScopeHashDuplicatesCompacted(c *tc.C) {
	withDuplicates := SecretBackendIssuedTokenScopeHash(
		false, []string{"a", "a", "b"}, []string{"r1", "r1"}, []string{"r2", "r2"})
	without := SecretBackendIssuedTokenScopeHash(
		false, []string{"a", "b"}, []string{"r1"}, []string{"r2"})
	c.Check(withDuplicates, tc.Equals, without)
}

func (s *issuedTokenSuite) TestScopeHashDrainChangesHash(c *tc.C) {
	plain := SecretBackendIssuedTokenScopeHash(false, []string{"a"}, nil, nil)
	drain := SecretBackendIssuedTokenScopeHash(true, []string{"a"}, nil, nil)
	c.Check(plain != drain, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashOwnedRevisionsChangeHash(c *tc.C) {
	first := SecretBackendIssuedTokenScopeHash(false, []string{"a"}, []string{"r1"}, nil)
	second := SecretBackendIssuedTokenScopeHash(false, []string{"a"}, []string{"r2"}, nil)
	c.Check(first != second, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashReadRevisionsChangeHash(c *tc.C) {
	first := SecretBackendIssuedTokenScopeHash(false, []string{"a"}, nil, []string{"r1"})
	second := SecretBackendIssuedTokenScopeHash(false, []string{"a"}, nil, []string{"r2"})
	c.Check(first != second, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashRevisionOrderIndependent(c *tc.C) {
	first := SecretBackendIssuedTokenScopeHash(
		false, []string{"a"}, []string{"owned-1", "owned-2"}, []string{"read-1", "read-2"})
	second := SecretBackendIssuedTokenScopeHash(
		false, []string{"a"}, []string{"owned-2", "owned-1"}, []string{"read-2", "read-1"})
	c.Check(first, tc.Equals, second)
}

func (s *issuedTokenSuite) TestScopeHashEmptyDeterministic(c *tc.C) {
	nilSlices := SecretBackendIssuedTokenScopeHash(false, nil, nil, nil)
	emptySlices := SecretBackendIssuedTokenScopeHash(false, []string{}, []string{}, []string{})
	c.Check(nilSlices, tc.Equals, emptySlices)
}

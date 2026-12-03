// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secretbackend

import (
	stdtesting "testing"
	"time"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/domain/secret"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

type issuedTokenSuite struct {
	coretesting.BaseSuite
}

func TestIssuedTokenSuite(t *stdtesting.T) {
	tc.Run(t, &issuedTokenSuite{})
}

func (s *issuedTokenSuite) validToken() SecretBackendIssuedToken {
	return SecretBackendIssuedToken{
		TokenUUID:    uuid.MustNewUUID().String(),
		BackendUUID:  uuid.MustNewUUID().String(),
		ConsumerKind: secret.UnitAccessor,
		ConsumerID:   "app/0",
		ExpireTime:   time.Now().Add(time.Minute),
		ScopeHash:    "scope-hash",
	}
}

func (s *issuedTokenSuite) TestValidateConsumerKindsAccepted(c *tc.C) {
	for _, kind := range []secret.SecretAccessorKind{secret.ApplicationAccessor, secret.UnitAccessor, secret.ModelAccessor} {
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

func (s *issuedTokenSuite) scopeHash(
	c *tc.C, forDrain bool,
	ownedSecretIDs, ownedRevisionIDs, readRevisionIDs []string,
) string {
	hash, err := SecretBackendIssuedTokenScopeHash(
		forDrain, ownedSecretIDs, ownedRevisionIDs, readRevisionIDs,
	)
	c.Assert(err, tc.ErrorIsNil)
	return hash
}

func (s *issuedTokenSuite) TestScopeHashGolden(c *tc.C) {
	got := s.scopeHash(c,
		false, []string{"secret-b", "secret-a"}, nil, []string{"rev-1"},
	)
	c.Check(got, tc.Equals, "2b6502c82b308aca0fc18e80b236643c2abf53af92edabc529f8d4eff5bed70b")
}

func (s *issuedTokenSuite) TestScopeHashOwnedIDsOrderIndependent(c *tc.C) {
	first := s.scopeHash(c, false, []string{"a", "b"}, []string{"r1"}, nil)
	second := s.scopeHash(c, false, []string{"b", "a"}, []string{"r1"}, nil)
	c.Check(first, tc.Equals, second)
}

func (s *issuedTokenSuite) TestScopeHashDuplicatesCompacted(c *tc.C) {
	withDuplicates := s.scopeHash(c,
		false, []string{"a", "a", "b"}, []string{"r1", "r1"}, []string{"r2", "r2"})
	without := s.scopeHash(c,
		false, []string{"a", "b"}, []string{"r1"}, []string{"r2"})
	c.Check(withDuplicates, tc.Equals, without)
}

func (s *issuedTokenSuite) TestScopeHashDrainChangesHash(c *tc.C) {
	plain := s.scopeHash(c, false, []string{"a"}, nil, nil)
	drain := s.scopeHash(c, true, []string{"a"}, nil, nil)
	c.Check(plain != drain, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashOwnedRevisionsChangeHash(c *tc.C) {
	first := s.scopeHash(c, false, []string{"a"}, []string{"r1"}, nil)
	second := s.scopeHash(c, false, []string{"a"}, []string{"r2"}, nil)
	c.Check(first != second, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashReadRevisionsChangeHash(c *tc.C) {
	first := s.scopeHash(c, false, []string{"a"}, nil, []string{"r1"})
	second := s.scopeHash(c, false, []string{"a"}, nil, []string{"r2"})
	c.Check(first != second, tc.IsTrue)
}

func (s *issuedTokenSuite) TestScopeHashRevisionOrderIndependent(c *tc.C) {
	first := s.scopeHash(c,
		false, []string{"a"}, []string{"owned-1", "owned-2"}, []string{"read-1", "read-2"})
	second := s.scopeHash(c,
		false, []string{"a"}, []string{"owned-2", "owned-1"}, []string{"read-2", "read-1"})
	c.Check(first, tc.Equals, second)
}

func (s *issuedTokenSuite) TestScopeHashEmptyDeterministic(c *tc.C) {
	nilSlices := s.scopeHash(c, false, nil, nil, nil)
	emptySlices := s.scopeHash(c, false, []string{}, []string{}, []string{})
	c.Check(nilSlices, tc.Equals, emptySlices)
}

func (s *issuedTokenSuite) TestScopeHashInvalidUTF8(c *tc.C) {
	for _, ids := range []struct {
		ownedSecretIDs   []string
		ownedRevisionIDs []string
		readRevisionIDs  []string
	}{
		{ownedSecretIDs: []string{"\xff"}},
		{ownedRevisionIDs: []string{"\xff"}},
		{readRevisionIDs: []string{"\xff"}},
	} {
		hash, err := SecretBackendIssuedTokenScopeHash(
			false, ids.ownedSecretIDs, ids.ownedRevisionIDs, ids.readRevisionIDs,
		)
		c.Check(err, tc.ErrorMatches, `(?s)encoding issued token scope: .*invalid UTF-8.*`)
		c.Check(hash, tc.Equals, "")
	}
}

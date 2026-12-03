// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secret

import (
	stdtesting "testing"
	"time"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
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

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state_test

import (
	"context"
	"time"

	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	jc "github.com/juju/testing/checkers"
	gc "gopkg.in/check.v1"

	statetesting "github.com/juju/juju/state/testing"
)

type bakeryRootKeyIsolationSuite struct {
	statetesting.StateSuite
}

var _ = gc.Suite(&bakeryRootKeyIsolationSuite{})

func (s *bakeryRootKeyIsolationSuite) TestUserAndCMRRootKeysAreIndependent(c *gc.C) {
	ctx := context.Background()
	cmr, err := s.State.NewCMRBakeryStorage()
	c.Assert(err, jc.ErrorIsNil)
	user, err := s.State.NewUserBakeryStorage()
	c.Assert(err, jc.ErrorIsNil)

	// Keep keys valid throughout the isolation checks; the default TTL is zero.
	cmr = cmr.ExpireAfter(time.Hour)
	user = user.ExpireAfter(time.Hour)

	cmrKey, cmrID, err := cmr.RootKey(ctx)
	c.Assert(err, jc.ErrorIsNil)
	userKey, userID, err := user.RootKey(ctx)
	c.Assert(err, jc.ErrorIsNil)

	_, err = user.Get(ctx, cmrID)
	c.Assert(err, gc.Equals, bakery.ErrNotFound)
	_, err = cmr.Get(ctx, userID)
	c.Assert(err, gc.Equals, bakery.ErrNotFound)

	// A new store instance must still read keys from its own collection.
	otherCMR, err := s.State.NewCMRBakeryStorage()
	c.Assert(err, jc.ErrorIsNil)
	otherUser, err := s.State.NewUserBakeryStorage()
	c.Assert(err, jc.ErrorIsNil)
	got, err := otherCMR.Get(ctx, cmrID)
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(got, jc.DeepEquals, cmrKey)
	got, err = otherUser.Get(ctx, userID)
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(got, jc.DeepEquals, userKey)
}

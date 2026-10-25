// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package apiserver

import (
	"context"

	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/juju/names/v5"
	jc "github.com/juju/testing/checkers"
	gc "gopkg.in/check.v1"

	"github.com/juju/juju/rpc/params"
	statetesting "github.com/juju/juju/state/testing"
)

type offerRootKeyStoreSuite struct {
	statetesting.StateSuite
}

var _ = gc.Suite(&offerRootKeyStoreSuite{})

func (s *offerRootKeyStoreSuite) TestOfferAuthenticationUsesCMRRootKeyStore(c *gc.C) {
	auth, err := newOfferAuthcontext(s.StatePool)
	c.Assert(err, jc.ErrorIsNil)
	_, err = auth.CreateConsumeOfferMacaroon(context.Background(), &params.ApplicationOfferDetailsV5{
		SourceModelTag: names.NewModelTag(s.State.ModelUUID()).String(),
		OfferUUID:      "offer-uuid",
	}, "admin", bakery.LatestVersion)
	c.Assert(err, jc.ErrorIsNil)
	cmrKeys, err := s.Session.DB("juju").C("bakeryStorageItems").Count()
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(cmrKeys, gc.Equals, 1)
	loginKeys, err := s.Session.DB("juju").C("userBakeryStorageItems").Count()
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(loginKeys, gc.Equals, 0)
}

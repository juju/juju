// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation_test

import (
	"testing"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/domain/generation"
	coretesting "github.com/juju/juju/internal/testing"
)

type uuidSuite struct {
	coretesting.BaseSuite
}

func TestUUIDSuite(t *testing.T) {
	tc.Run(t, &uuidSuite{})
}

func (s *uuidSuite) TestNewUUID(c *tc.C) {
	first, err := generation.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(first.Validate(), tc.ErrorIsNil)
	c.Check(first.String(), tc.Not(tc.Equals), "")

	second, err := generation.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(second.Validate(), tc.ErrorIsNil)
	c.Check(second, tc.Not(tc.Equals), first)
}

func (s *uuidSuite) TestUUIDValidate(c *tc.C) {
	valid := tc.Must(c, generation.NewUUID)
	c.Check(valid.Validate(), tc.ErrorIsNil)

	c.Check(generation.UUID("").Validate(), tc.ErrorIs, coreerrors.NotValid)
	c.Check(generation.UUID("not-a-uuid").Validate(), tc.ErrorIs, coreerrors.NotValid)
}

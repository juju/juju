// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package authorisation

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/juju/tc"
)

type modelSuite struct{}

func TestModelSuite(t *testing.T) {
	tc.Run(t, &modelSuite{})
}

func (s *modelSuite) TestModelV1DoesNotChange(c *tc.C) {
	const digest = "931ca924503f6a644d118746882e76f245546d5cd58a5ea116977a0b13b36abc"
	model, err := ModelV1JSON()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(fmt.Sprintf("%x", sha256.Sum256([]byte(model))), tc.Equals, digest,
		tc.Commentf("add a new model version and patch instead of replacing v1"))
}

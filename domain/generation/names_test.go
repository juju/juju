// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation_test

import (
	"strings"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	coretesting "github.com/juju/juju/internal/testing"
)

type namesSuite struct {
	coretesting.BaseSuite
}

func TestNamesSuite(t *testing.T) {
	tc.Run(t, &namesSuite{})
}

func (s *namesSuite) TestValidateNameValid(c *tc.C) {
	validNames := []string{
		"a",
		"test",
		"test2",
		"test-1",
		"my-canary-2",
		"rollout-2026-q1",
		strings.Repeat("a", generation.MaxNameLength),
	}

	for _, name := range validNames {
		c.Check(generation.ValidateName(name), tc.ErrorIsNil, tc.Commentf("name: %q", name))
	}
}

func (s *namesSuite) TestValidateNameReserved(c *tc.C) {
	err := generation.ValidateName(generation.MainName)
	c.Assert(err, tc.ErrorIs, generationerrors.GenerationNameNotValid)
	c.Check(err, tc.ErrorMatches, `generation name "main" is reserved`)
}

func (s *namesSuite) TestValidateNameTooLong(c *tc.C) {
	err := generation.ValidateName(strings.Repeat("a", generation.MaxNameLength+1))
	c.Assert(err, tc.ErrorIs, generationerrors.GenerationNameNotValid)
	c.Check(err, tc.ErrorMatches, `generation name cannot exceed 50 characters`)
}

func (s *namesSuite) TestValidateNameInvalid(c *tc.C) {
	invalidNames := []string{
		"",
		"   ",
		" test ",
		" main ",
		"my gen",
		"Test",
		"MAIN",
		"1test",
		"-test",
		"test-",
		"test--1",
		"test_1",
		"test.1",
		"#3",
	}

	for _, name := range invalidNames {
		err := generation.ValidateName(name)
		c.Check(err, tc.ErrorIs, generationerrors.GenerationNameNotValid, tc.Commentf("name: %q", name))
	}
}

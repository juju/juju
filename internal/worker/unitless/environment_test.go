// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"slices"
	"testing"

	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/semversion"
	domainunitless "github.com/juju/juju/domain/unitless"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
)

type environmentSuite struct {
	coretesting.BaseSuite
}

func TestEnvironmentSuite(t *testing.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *testing.T) {
		tc.Run(t, &environmentSuite{})
	})
}

func (s *environmentSuite) TestGlobalEnvContainsCommonBuiltins(c *tc.C) {
	registry := globalEnv()
	app := registry.App()
	names := make([]string, 0, len(app.Methods))
	for _, method := range app.Methods {
		names = append(names, method.Name())
	}
	c.Check(app.Name, tc.Equals, "juju")

	// One representative builtin per package contributing RegisterEnv.
	c.Check(slices.Contains(names, "set_status"), tc.IsTrue)
}

func (s *environmentSuite) TestGlobalEnvDeclaresEvents(c *tc.C) {
	// Events are declared by the packages that emit them; the registry
	// validates their version bounds at init.
	err := globalEnv().CheckObservedEvents(
		[]string{domainunitless.EventConfigChanged.String()},
		semversion.MustParse("4.2.0"),
	)
	c.Assert(err, tc.ErrorIsNil)

	// The declared event is not supported before its minimum version.
	err = globalEnv().CheckObservedEvents(
		[]string{domainunitless.EventConfigChanged.String()},
		semversion.MustParse("4.1.0"),
	)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *environmentSuite) TestGlobalEnvReturnsSameRegistry(c *tc.C) {
	first := globalEnv()
	second := globalEnv()
	c.Check(first, tc.NotNil)
	c.Check(second, tc.Equals, first)
}

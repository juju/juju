// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/internal/testhelpers"
)

type deployerConfigSuite struct {
	testhelpers.IsolationSuite
}

func TestDeployerConfigSuite(t *testing.T) {
	tc.Run(t, &deployerConfigSuite{})
}

func (s *deployerConfigSuite) TestMakeBaseDeployerConfigForwardsControllerCharmPath(c *tc.C) {
	// The worker forwards the raw --controller-charm-path value to the
	// bootstrap deployer unchanged; the deployer interprets it.
	cfg := ControllerCharmDeployerConfig{
		ControllerCharmPath: "ch:juju-controller-obscura",
	}

	got := makeBaseDeployerConfig(cfg)

	c.Check(got.ControllerCharmPath, tc.Equals, "ch:juju-controller-obscura")
}

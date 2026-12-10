// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package authorisation

import (
	"testing"

	"github.com/juju/tc"
)

type modelSuite struct{}

func TestModelSuite(t *testing.T) {
	tc.Run(t, &modelSuite{})
}

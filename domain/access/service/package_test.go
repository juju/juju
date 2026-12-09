// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"github.com/juju/tc"

	"github.com/juju/juju/core/user"
)

//go:generate go run github.com/canonical/gomock/mockgen -package service -destination state_mock_test.go github.com/juju/juju/domain/access/service State,AuthorizationState

func newUUID(c *tc.C) user.UUID {
	uuid, err := user.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	return uuid
}

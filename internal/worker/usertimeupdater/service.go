// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"

	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
)

// AccessService supplies the controller's user login persistence operations.
type AccessService interface {
	// UpdateLastModelLogin updates the last login time for the user in the model.
	UpdateLastModelLogin(context.Context, user.Name, model.UUID) error
}

// UserTimeUpdater is the output of the usertimeupdater manifold.
type UserTimeUpdater interface {
	// UpdateLastModelLogin updates the last login time for the user in the model.
	// It waits for the access service to complete and returns its error. Calls
	// are serialised, and cancellation may return before persistence completes.
	// Worker shutdown cancels in-flight updates and returns worker.ErrDead to
	// callers. Failed updates are not retried by this worker.
	UpdateLastModelLogin(context.Context, user.Name, model.UUID) error
}

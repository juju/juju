// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"
	"time"

	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	"github.com/juju/juju/domain/access"
)

// AccessService supplies the controller's user login persistence operations.
type AccessService interface {
	// UpdateLastModelLogin identifies committed and dropped entries in a single
	// slice. Entries absent from the results remain pending.
	UpdateLastModelLogin(context.Context, map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error)
}

// UserTimeUpdater is the output of the usertimeupdater manifold.
type UserTimeUpdater interface {
	// UpdateLastModelLogin queues the current login time and returns without
	// waiting for persistence. Entries remain pending until committed or dropped
	// by the access service. Failed batches are attempted on the next timer tick.
	// Newer queued logins survive commits but are discarded for dropped results.
	// Calls after shutdown return worker.ErrDead.
	UpdateLastModelLogin(context.Context, user.Name, model.UUID) error
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	"time"

	coreuser "github.com/juju/juju/core/user"
)

type AddGenerationParams struct {
	UUID          string
	Name          string
	CreatedByUUID coreuser.UUID
	CreatedAt     time.Time
}

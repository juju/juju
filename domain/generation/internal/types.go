// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package internal

import "time"

// AddGenerationParams holds the values persisted when adding a generation.
type AddGenerationParams struct {
	UUID          string
	Name          string
	CreatedByUUID string
	CreatedByName string
	CreatedAt     time.Time
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import "time"

// addGeneration represents a row of the generation table to be inserted.
type addGeneration struct {
	UUID          string    `db:"uuid"`
	GenerationID  uint64    `db:"generation_id"`
	Name          string    `db:"name"`
	CreatedByUUID string    `db:"created_by_uuid"`
	CreatedAt     time.Time `db:"created_at"`
}

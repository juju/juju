// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import "time"

// existsByUUIDOrName is used to check for an in-flight generation by UUID or
// name.
type existsByUUIDOrName struct {
	UUID string `db:"uuid"`
	Name string `db:"name"`
}

// addGeneration represents a row of the generation table to be inserted.
type addGeneration struct {
	UUID          string    `db:"uuid"`
	GenerationID  uint64    `db:"generation_id"`
	Name          string    `db:"name"`
	CreatedByUUID string    `db:"created_by_uuid"`
	CreatedByName string    `db:"created_by_name"`
	CreatedAt     time.Time `db:"created_at"`
}

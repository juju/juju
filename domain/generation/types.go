// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	"time"

	coreuser "github.com/juju/juju/core/user"
)

// Generation represents an in-flight generation.
type Generation struct {
	// UUID is the stable identity of the generation.
	UUID UUID

	// ID is the human facing identifier of the generation.
	ID uint64

	// Name is the name of the generation, unique among in-flight generations.
	Name string

	// CreatedByUUID is the UUID of the user that created the generation.
	CreatedByUUID coreuser.UUID

	// CreatedByName is the name of the user that created the generation.
	CreatedByName coreuser.Name

	// CreatedAt is the time the generation was created at.
	CreatedAt time.Time
}

// AddGenerationParams holds the values supplied by the caller to add a
// generation. The UUID and creation time are assigned by the service.
type AddGenerationParams struct {
	// Name is the name of the new generation.
	Name string

	// CreatedByUUID is the UUID of the user creating the generation.
	CreatedByUUID coreuser.UUID

	// CreatedByName is the name of the user creating the generation.
	CreatedByName coreuser.Name
}

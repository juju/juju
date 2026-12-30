// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package params

import "time"

// AddGenerationArg holds the arguments for adding an in-flight model
// generation.
type AddGenerationArg struct {
	// Name is the human-facing name of the generation to add.
	Name string `json:"name"`
}

// AddGenerationResult holds the result of adding an in-flight model
// generation.
type AddGenerationResult struct {
	// UUID is the stable unique identifier of the added generation.
	UUID string `json:"uuid"`

	// ID is the human-facing numeric identifier of the added generation.
	ID uint64 `json:"id"`

	// Name is the human-facing name of the added generation.
	Name string `json:"name"`

	// CreatedBy is the name of the user that created the generation.
	CreatedBy string `json:"created-by"`

	// CreatedAt is the time the generation was created.
	CreatedAt time.Time `json:"created-at"`
}

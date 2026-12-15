// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration

import (
	"context"

	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/domain/generation"
)

// GenerationService defines the generation domain operations required by the
// ModelGeneration facade.
type GenerationService interface {
	// AddGeneration adds a new in-flight generation to the model.
	AddGeneration(
		ctx context.Context,
		params generation.AddGenerationParams,
	) (generation.Generation, error)
}

// AccessService defines the access domain operations required by the
// ModelGeneration facade.
type AccessService interface {
	// GetUserUUIDByName returns the UUID of the user with the given name.
	GetUserUUIDByName(context.Context, coreuser.Name) (coreuser.UUID, error)
}

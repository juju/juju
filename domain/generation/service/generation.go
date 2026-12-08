// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/domain/generation"
	"github.com/juju/juju/domain/generation/internal"
	"github.com/juju/juju/internal/errors"
)

// AddGeneration adds a new in-flight generation to the model.
//
// The following errors may be returned:
//   - [generationerrors.GenerationNameNotValid] if the name is empty, reserved
//     or not a valid generation name.
//   - [coreerrors.NotValid] if the creator UUID is not valid.
//   - [generationerrors.GenerationAlreadyExists] if an in-flight generation
//     with the same name already exists.
func (s *Service) AddGeneration(
	ctx context.Context, params generation.AddGenerationParams,
) (generation.Generation, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := generation.ValidateName(params.Name); err != nil {
		return generation.Generation{}, errors.Capture(err)
	}
	if err := params.CreatedByUUID.Validate(); err != nil {
		return generation.Generation{}, errors.Errorf("created by uuid: %w", err)
	}

	uuid, err := generation.NewUUID()
	if err != nil {
		return generation.Generation{}, errors.Errorf("generating generation uuid: %w", err)
	}
	createdAt := s.clock.Now().UTC()

	id, err := s.st.AddGeneration(ctx, internal.AddGenerationParams{
		UUID:          uuid.String(),
		Name:          params.Name,
		CreatedByUUID: params.CreatedByUUID.String(),
		CreatedAt:     createdAt,
	})
	if err != nil {
		return generation.Generation{}, errors.Errorf(
			"adding generation %q: %w", params.Name, err,
		)
	}

	return generation.Generation{
		UUID:          uuid,
		ID:            id,
		Name:          params.Name,
		CreatedByUUID: params.CreatedByUUID,
		CreatedAt:     createdAt,
	}, nil
}

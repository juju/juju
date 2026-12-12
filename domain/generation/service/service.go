// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/clock"

	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/trace"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/generation"
	"github.com/juju/juju/domain/generation/internal"
	"github.com/juju/juju/internal/errors"
)

// State describes the persistence operations required by the generation
// service.
type State interface {
	// AddGeneration adds a new in-flight generation and returns the human
	// facing identifier allocated for it.
	AddGeneration(ctx context.Context, args internal.AddGenerationParams) (uint64, error)
}

// Service provides the business logic for model generations.
type Service struct {
	st State

	clock  clock.Clock
	logger logger.Logger
}

// NewService returns a new generation service.
func NewService(st State, clock clock.Clock, logger logger.Logger) *Service {
	return &Service{
		st:     st,
		clock:  clock,
		logger: logger,
	}
}

// AddGeneration adds a new in-flight generation to the model.
//
// The following errors may be returned:
//   - [generationerrors.GenerationNameNotValid] if the name is empty, reserved,
//     exceeds the maximum length or is not a valid generation name.
//   - [coreerrors.NotValid] if the creator UUID is not valid.
//   - [accesserrors.UserNameNotValid] if the creator name is empty.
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
	if params.CreatedByName.IsZero() {
		return generation.Generation{}, errors.New("created by name is empty").Add(
			accesserrors.UserNameNotValid,
		)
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
		CreatedByName: params.CreatedByName.String(),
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
		CreatedByName: params.CreatedByName,
		CreatedAt:     createdAt,
	}, nil
}

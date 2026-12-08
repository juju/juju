// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/clock"

	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/domain/generation/internal"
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

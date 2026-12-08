// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/juju/domain/generation"
)

type State interface {
	AddGeneration(ctx context.Context, args generation.AddGenerationParams) error
}

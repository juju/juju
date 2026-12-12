// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package services

import (
	"context"

	recoveryservice "github.com/juju/juju/domain/recovery/service"
	recoverystate "github.com/juju/juju/domain/recovery/state"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
)

// NewRecoveryService wires recovery persistence without starting workers or
// watchers. The caller's exclusive database session applies the model schema
// when opening a namespace and closes it as soon as its load returns.
func NewRecoveryService(
	controller *txn.RecoveryRunner,
	withModelDatabase func(context.Context, string, func(*txn.RecoveryRunner) error) error,
) (*recoveryservice.Service, error) {
	if controller == nil || withModelDatabase == nil {
		return nil, errors.New("recovery requires a controller database and a model database factory")
	}
	return recoveryservice.NewService(
		recoverystate.NewState(controller),
		func(ctx context.Context, model string, load func(recoveryservice.State) error) error {
			return withModelDatabase(ctx, model, func(runner *txn.RecoveryRunner) error {
				if runner == nil {
					return errors.New("model database factory returned nil runner")
				}
				return load(recoverystate.NewState(runner))
			})
		},
	)
}

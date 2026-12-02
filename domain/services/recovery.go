// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package services

import (
	"context"

	"github.com/juju/juju/core/database"
	recoveryservice "github.com/juju/juju/domain/recovery/service"
	recoverystate "github.com/juju/juju/domain/recovery/state"
	"github.com/juju/juju/internal/errors"
)

// NewRecoveryService wires recovery persistence without starting workers or
// watchers. The caller's exclusive database session applies the model schema
// when opening a namespace and closes it as soon as its load returns.
func NewRecoveryService(
	controller database.TxnRunner,
	withModelDatabase func(context.Context, string, func(database.TxnRunner) error) error,
) (*recoveryservice.Service, error) {
	if controller == nil || withModelDatabase == nil {
		return nil, errors.New("recovery requires a controller database and a model database factory")
	}
	newState := func(runner database.TxnRunner) *recoverystate.State {
		return recoverystate.NewState(func(context.Context) (database.TxnRunner, error) {
			return runner, nil
		})
	}
	return recoveryservice.NewService(
		newState(controller),
		func(ctx context.Context, model string, load func(recoveryservice.State) error) error {
			return withModelDatabase(ctx, model, func(runner database.TxnRunner) error {
				if runner == nil {
					return errors.New("model database factory returned nil runner")
				}
				return load(newState(runner))
			})
		},
	)
}

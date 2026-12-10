// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package services

import (
	"context"

	"github.com/juju/clock"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	accessservice "github.com/juju/juju/domain/access/service"
	accessstate "github.com/juju/juju/domain/access/state"
	agentpasswordservice "github.com/juju/juju/domain/agentpassword/service"
	agentpasswordstate "github.com/juju/juju/domain/agentpassword/state"
	applicationservice "github.com/juju/juju/domain/application/service"
	applicationstate "github.com/juju/juju/domain/application/state"
	credentialservice "github.com/juju/juju/domain/credential/service"
	credentialstate "github.com/juju/juju/domain/credential/state"
	machineservice "github.com/juju/juju/domain/machine/service"
	machinestate "github.com/juju/juju/domain/machine/state"
	recoveryservice "github.com/juju/juju/domain/recovery/service"
	recoverystate "github.com/juju/juju/domain/recovery/state"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
)

// RecoveryModelServices are scoped to one model database opened during
// recovery object restoration or reconciliation.
type RecoveryModelServices struct {
	Machine        *machineservice.RecoveryService
	Application    *applicationservice.RecoveryService
	AgentPasswords *agentpasswordservice.Service
	ObjectStore    *recoveryservice.ObjectStoreService
}

// RecoveryServices are scoped to one exclusive controller recovery session.
type RecoveryServices struct {
	Recovery    *recoveryservice.Service
	ObjectStore *recoveryservice.ObjectStoreService
	Access      *accessservice.Service
	Credentials *credentialservice.Service

	agentPasswordState *agentpasswordstate.ControllerState
	withModelDatabase  func(context.Context, string, func(*txn.SingularRunner) error) error
	log                logger.Logger
}

// WithModel opens the named model database for the duration of fn and wires
// the domain services needed for recovery on that model.
// Passing a nil callback is a programming error and panics.
func (s *RecoveryServices) WithModel(
	ctx context.Context,
	modelUUID coremodel.UUID,
	fn func(RecoveryModelServices) error,
) error {
	if fn == nil {
		panic("recovery model callback is required")
	}
	if err := modelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	return s.withModelDatabase(ctx, modelUUID.String(), func(runner *txn.SingularRunner) error {
		objectStore, err := recoveryservice.NewObjectStoreService(recoverystate.NewState(runner))
		if err != nil {
			return errors.Capture(err)
		}
		factory := func(context.Context) (database.TxnRunner, error) {
			return runner, nil
		}
		machineLog := s.log.Child("machine")
		appLog := s.log.Child("application")
		return fn(RecoveryModelServices{
			AgentPasswords: agentpasswordservice.NewService(agentpasswordstate.NewModelState(factory), s.agentPasswordState),
			Machine: machineservice.NewRecoveryService(
				machinestate.NewState(factory, clock.WallClock, machineLog),
			),
			Application: applicationservice.NewRecoveryService(
				applicationstate.NewState(factory, modelUUID, clock.WallClock, appLog),
			),
			ObjectStore: objectStore,
		})
	})
}

// RecoveryServicesConfig supplies databases scoped to an exclusive session.
type RecoveryServicesConfig struct {
	Controller *txn.SingularRunner
	// WithModelDatabase calls its callback with a live runner for that model.
	WithModelDatabase func(context.Context, string, func(*txn.SingularRunner) error) error
	Logger            logger.Logger
}

// Validate checks the dependencies needed to construct recovery services.
func (cfg RecoveryServicesConfig) Validate() error {
	if cfg.Controller == nil || cfg.WithModelDatabase == nil {
		return errors.New("recovery requires a controller database and a model database factory")
	}
	if cfg.Logger == nil {
		return errors.New("recovery requires a logger")
	}
	return nil
}

// NewRecoveryServices wires the services used to restore archived databases
// and reconcile the controller. Each model opens for the duration of a call.
func NewRecoveryServices(cfg RecoveryServicesConfig) (*RecoveryServices, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	withModelDatabase := func(ctx context.Context, model string, fn func(*txn.SingularRunner) error) error {
		return cfg.WithModelDatabase(ctx, model, func(runner *txn.SingularRunner) error {
			if runner == nil {
				panic("model database factory returned nil runner")
			}
			return fn(runner)
		})
	}
	recovery, err := recoveryservice.NewService(
		recoverystate.NewState(cfg.Controller),
		func(ctx context.Context, model string, load func(recoveryservice.State) error) error {
			return withModelDatabase(ctx, model, func(runner *txn.SingularRunner) error {
				return load(recoverystate.NewState(runner))
			})
		},
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	objectStore, err := recoveryservice.NewObjectStoreService(recoverystate.NewState(cfg.Controller))
	if err != nil {
		return nil, errors.Capture(err)
	}
	controllerFactory := func(context.Context) (database.TxnRunner, error) {
		return cfg.Controller, nil
	}
	accessState := accessstate.NewState(controllerFactory, clock.WallClock, cfg.Logger.Child("access"))
	credState := credentialstate.NewState(controllerFactory)
	return &RecoveryServices{
		Recovery:           recovery,
		ObjectStore:        objectStore,
		agentPasswordState: agentpasswordstate.NewControllerState(controllerFactory),
		Access:             accessservice.NewService(accessState, clock.WallClock),
		Credentials:        credentialservice.NewService(credState, cfg.Logger.Child("credential")),
		withModelDatabase:  withModelDatabase,
		log:                cfg.Logger,
	}, nil
}

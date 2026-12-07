// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package services

import (
	"context"

	"github.com/juju/clock"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/logger"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	coreunit "github.com/juju/juju/core/unit"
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

// RecoveryMachineService exposes the machine domain operations supported during
// controller recovery reconciliation.
type RecoveryMachineService interface {
	// RebindMachineCloudInstance updates a live machine's cloud instance,
	// hardware characteristics and nonce in one transaction while clearing
	// stale runtime identity, host keys and network observations.
	RebindMachineCloudInstance(
		ctx context.Context,
		machineName coremachine.Name,
		instanceID instance.Id,
		displayName, nonce string,
		hardwareCharacteristics *instance.HardwareCharacteristics,
	) error
}

// RecoveryApplicationService exposes the application domain operations
// supported during controller recovery reconciliation.
type RecoveryApplicationService interface {
	// ReplaceControllerUnitFQDN replaces the named live controller unit's
	// archived addresses, link-layer devices and pod provider ID with the
	// replacement pod's cloud-local DNS name.
	ReplaceControllerUnitFQDN(
		ctx context.Context,
		unitName coreunit.Name,
		podProviderID, fqdn string,
	) error

	// GetApplicationUUIDByName identifies the controller application whose
	// pod introduction password must be replaced.
	GetApplicationUUIDByName(context.Context, string) (coreapplication.UUID, error)

	// UpdateK8sService records the live Service UID and its address snapshot.
	UpdateK8sService(context.Context, string, string, network.ProviderAddresses) error
}

// RecoveryModelServices are scoped to one model database opened during
// recovery reconciliation.
type RecoveryModelServices struct {
	Machine        RecoveryMachineService
	Application    RecoveryApplicationService
	AgentPasswords *agentpasswordservice.Service
}

// recoveryMachineService restricts a machine service to its recovery-safe
// subset so callers cannot reach methods that rely on unwired collaborators.
type recoveryMachineService struct {
	RecoveryMachineService
}

// recoveryApplicationService restricts an application service to its
// recovery-safe subset so callers cannot reach methods that rely on unwired
// collaborators.
type recoveryApplicationService struct {
	RecoveryApplicationService
}

// RecoveryServices are scoped to one exclusive controller recovery session.
type RecoveryServices struct {
	Recovery    *recoveryservice.Service
	Access      *accessservice.Service
	Credentials *credentialservice.Service

	agentPasswordState *agentpasswordstate.ControllerState
	withModelDatabase  func(context.Context, string, func(*txn.RecoveryRunner) error) error
	log                logger.Logger
}

// WithModel opens the named model database for the duration of fn and wires
// the domain services needed for recovery reconciliation on that model.
func (s *RecoveryServices) WithModel(
	ctx context.Context,
	modelUUID coremodel.UUID,
	fn func(RecoveryModelServices) error,
) error {
	if err := modelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	if fn == nil {
		return errors.New("recovery model callback is required")
	}
	return s.withModelDatabase(ctx, modelUUID.String(), func(runner *txn.RecoveryRunner) error {
		if runner == nil {
			return errors.New("model database factory returned nil runner")
		}
		factory := func(context.Context) (database.TxnRunner, error) {
			return runner, nil
		}
		machineLog := s.log.Child("machine")
		appLog := s.log.Child("application")
		return fn(RecoveryModelServices{
			AgentPasswords: agentpasswordservice.NewService(agentpasswordstate.NewModelState(factory), s.agentPasswordState),
			Machine: recoveryMachineService{
				RecoveryMachineService: machineservice.NewService(
					machinestate.NewState(factory, clock.WallClock, machineLog),
					nil,
					clock.WallClock,
					machineLog,
				),
			},
			Application: recoveryApplicationService{
				RecoveryApplicationService: applicationservice.NewService(
					applicationstate.NewState(factory, modelUUID, clock.WallClock, appLog),
					nil,
					nil,
					nil,
					modelUUID,
					clock.WallClock,
					appLog,
				),
			},
		})
	})
}

// NewRecoveryServices wires the services used to restore archived databases
// and reconcile the controller. Each model opens for the duration of a call.
func NewRecoveryServices(
	controller *txn.RecoveryRunner,
	withModelDatabase func(context.Context, string, func(*txn.RecoveryRunner) error) error,
	log logger.Logger,
) (*RecoveryServices, error) {
	if controller == nil || withModelDatabase == nil {
		return nil, errors.New("recovery requires a controller database and a model database factory")
	}
	if log == nil {
		return nil, errors.New("recovery requires a logger")
	}
	recovery, err := recoveryservice.NewService(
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
	if err != nil {
		return nil, errors.Capture(err)
	}
	controllerFactory := func(context.Context) (database.TxnRunner, error) {
		return controller, nil
	}
	accessState := accessstate.NewState(controllerFactory, clock.WallClock, log.Child("access"))
	credState := credentialstate.NewState(controllerFactory)
	return &RecoveryServices{
		Recovery:           recovery,
		agentPasswordState: agentpasswordstate.NewControllerState(controllerFactory),
		Access:             accessservice.NewService(accessState, clock.WallClock),
		Credentials:        credentialservice.NewService(credState, log.Child("credential")),
		withModelDatabase:  withModelDatabase,
		log:                log,
	}, nil
}

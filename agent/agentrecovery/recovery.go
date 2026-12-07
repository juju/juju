// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/cloud"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	"github.com/juju/juju/domain/services"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/recovery"
)

// DqliteInitialiserFunc opens the replacement controller's Dqlite database,
// records its controller node row and replays the dumps in that session.
// A nil result means all replay transactions committed.
type DqliteInitialiserFunc func(
	ctx context.Context,
	mgr database.BootstrapNodeManager,
	bindAddress string,
	machineName string,
	log logger.Logger,
	replay database.ReplayFunc,
) error

// Initialise opens the replacement controller database, adds the controller
// node row, replays the archived databases and reconciles the replacement.
// Recovery owns the data directory until the function returns.
func Initialise(
	ctx context.Context,
	config agent.Config,
	contents *recovery.ArchiveContents,
	params recovery.Params,
	podFQDN string,
	bindAddress string,
	recoverDqlite DqliteInitialiserFunc,
	log logger.Logger,
) error {
	if recoverDqlite == nil {
		return errors.New("missing Dqlite recovery initialiser")
	}
	certs, ok := config.ControllerAgentInfo()
	if !ok {
		return errors.New("missing controller agent information")
	}
	if config.OldPassword() == "" {
		return errors.New("missing recovery admin password")
	}
	replacement := reconciliationParams(config, params, podFQDN)
	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              config.DataDir(),
		CACert:               config.CACert(),
		ControllerCert:       certs.Cert,
		ControllerPrivateKey: certs.PrivateKey,
	}, log, coredatabase.NoopSlowQueryLogger{})

	return errors.Capture(recoverDqlite(
		ctx, mgr, bindAddress, params.MachineName, log,
		func(
			ctx context.Context,
			session *database.DqliteSession,
			controllerRunner *txn.RecoveryRunner,
		) error {
			svc, err := services.NewRecoveryServices(controllerRunner, session.WithRecoveryModelDatabase, log)
			if err != nil {
				return errors.Capture(err)
			}
			if err := recovery.Load(ctx, svc.Recovery, contents, log); err != nil {
				return errors.Capture(err)
			}
			if err := recovery.Reconcile(ctx, recoveryReconciler{svc: svc}, replacement); err != nil {
				return errors.Capture(err)
			}
			if err := ensureAdminAuthenticationEnabled(ctx, svc.Users, log); err != nil {
				return errors.Capture(err)
			}
			password := auth.NewPassword(config.OldPassword())
			defer password.Destroy()
			return errors.Capture(svc.Users.SetPassword(ctx, user.AdminUserName, password))
		},
	))
}

type recoveryReconciler struct {
	svc *services.RecoveryServices
}

func (r recoveryReconciler) Credentials() recovery.CredentialReconciler {
	return r.svc.Credentials
}

func (r recoveryReconciler) WithModel(
	ctx context.Context,
	modelUUID coremodel.UUID,
	fn func(recovery.MachineReconciler, recovery.ApplicationReconciler) error,
) error {
	return r.svc.WithModel(ctx, modelUUID, func(model services.RecoveryModelServices) error {
		return fn(model.Machine, model.Application)
	})
}

type adminUserEnabler interface {
	// GetUserByName returns the named user's record, including whether
	// authentication is currently disabled.
	GetUserByName(context.Context, user.Name) (user.User, error)

	// EnableUserAuthentication clears the disabled flag for the named user.
	EnableUserAuthentication(context.Context, user.Name) error
}

func ensureAdminAuthenticationEnabled(
	ctx context.Context,
	users adminUserEnabler,
	log logger.Logger,
) error {
	admin, err := users.GetUserByName(ctx, user.AdminUserName)
	if err != nil {
		return errors.Errorf("loading archived admin user: %w", err)
	}
	if !admin.Disabled {
		return nil
	}
	log.Warningf(ctx, "archived admin user was disabled; re-enabling authentication for recovery")
	return errors.Capture(users.EnableUserAuthentication(ctx, user.AdminUserName))
}

func reconciliationParams(config agent.Config, params recovery.Params, podFQDN string) recovery.ReconcileParams {
	result := recovery.ReconcileParams{
		ControllerID:        params.MachineName,
		ControllerModelUUID: coremodel.UUID(config.Model().Id()),
		DataDir:             config.DataDir(),
	}
	if credential := params.Node.ControllerCloudCredential; credential != nil {
		cred := *credential
		result.ControllerCredential = &cred
	}
	if params.Node.ControllerCloud.Type == cloud.CloudTypeKubernetes {
		result.ControllerUnitPatch = &recovery.ControllerUnitPatch{
			UnitName:      recovery.ControllerUnitName(params.MachineName),
			PodProviderID: recovery.ControllerPodName(params.MachineName),
			FQDN:          podFQDN,
		}
		return result
	}
	result.MachinePatch = &recovery.MachinePatch{
		MachineName:             coremachine.Name(params.MachineName),
		InstanceID:              params.Node.BootstrapMachineInstanceId,
		DisplayName:             params.Node.BootstrapMachineDisplayName,
		Nonce:                   config.Nonce(),
		HardwareCharacteristics: params.Node.BootstrapMachineHardwareCharacteristics,
	}
	return result
}

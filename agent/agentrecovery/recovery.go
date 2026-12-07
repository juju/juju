// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	coreapplication "github.com/juju/juju/core/application"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	accessservice "github.com/juju/juju/domain/access/service"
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

// InitialiseParams pairs the restored logical identity with the observations
// and credentials provisioned on this replacement.
type InitialiseParams struct {
	Config        agent.Config
	Contents      *recovery.ArchiveContents
	Recovery      recovery.Params
	BindAddress   string
	AgentPassword string
	K8s           *K8sReplacement
}

// K8sReplacement contains the pod's seeded credentials and the live API
// Service. The pod FQDN is the Dqlite identity.
type K8sReplacement struct {
	PodFQDN             string
	APIService          caas.Service
	UnitPassword        string
	ApplicationPassword string
	IntroductionNonce   string
}

// Initialise opens the replacement controller database, adds the controller
// node row, replays the archived databases and reconciles the replacement.
// Recovery owns the data directory until the function returns.
func Initialise(
	ctx context.Context,
	params InitialiseParams,
	recoverDqlite DqliteInitialiserFunc,
	log logger.Logger,
) error {
	if recoverDqlite == nil {
		return errors.New("missing Dqlite recovery initialiser")
	}
	config := params.Config
	if config == nil {
		return errors.New("missing replacement agent config")
	}
	certs, ok := config.ControllerAgentInfo()
	if !ok {
		return errors.New("missing controller agent information")
	}
	if config.OldPassword() == "" {
		return errors.New("missing recovery admin password")
	}
	if params.AgentPassword == "" {
		return errors.New("missing replacement agent password")
	}
	if (params.K8s != nil) != (params.Recovery.Node.ControllerCloud.Type == cloud.CloudTypeKubernetes) {
		return errors.New("Kubernetes replacement details must match the controller cloud type")
	}
	replacement := reconciliationParams(config, params.Recovery, params.K8s)
	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              config.DataDir(),
		CACert:               config.CACert(),
		ControllerCert:       certs.Cert,
		ControllerPrivateKey: certs.PrivateKey,
	}, log, coredatabase.NoopSlowQueryLogger{})

	return errors.Capture(recoverDqlite(
		ctx, mgr, params.BindAddress, params.Recovery.MachineName, log,
		func(
			ctx context.Context,
			session *database.DqliteSession,
			controllerRunner *txn.RecoveryRunner,
		) error {
			svc, err := services.NewRecoveryServices(controllerRunner, session.WithRecoveryModelDatabase, log)
			if err != nil {
				return errors.Capture(err)
			}
			if err := recovery.Load(ctx, svc.Recovery, params.Contents, log); err != nil {
				return errors.Capture(err)
			}
			if err := reconcileAdmin(ctx, svc.Access, config, log); err != nil {
				return errors.Capture(err)
			}
			return svc.WithModel(ctx, replacement.ControllerModelUUID, func(model services.RecoveryModelServices) error {
				reconciler := recoveryReconciler{
					MachineReconciler:     model.Machine,
					ApplicationReconciler: model.Application,
					CredentialReconciler:  svc.Credentials,
				}
				if err := recovery.Reconcile(ctx, reconciler, replacement); err != nil {
					return errors.Capture(err)
				}
				if params.K8s != nil {
					return reconcileK8sController(ctx, model, replacement, params.AgentPassword, params.K8s)
				}
				return model.AgentPasswords.SetMachinePassword(ctx, replacement.MachinePatch.MachineName, params.AgentPassword)
			})
		},
	))
}

type recoveryReconciler struct {
	recovery.MachineReconciler
	recovery.ApplicationReconciler
	recovery.CredentialReconciler
}

func reconcileK8sController(
	ctx context.Context,
	model services.RecoveryModelServices,
	replacement recovery.ReconcileParams,
	agentPassword string,
	k8s *K8sReplacement,
) error {
	const app = coreapplication.ControllerApplicationName
	if err := model.Application.UpdateK8sService(ctx, app, k8s.APIService.Id, k8s.APIService.Addresses); err != nil {
		return errors.Errorf("recording replacement controller Service: %w", err)
	}
	if err := model.AgentPasswords.SetControllerNodePassword(ctx, replacement.ControllerID, agentPassword); err != nil {
		return errors.Errorf("setting controller node password: %w", err)
	}
	if err := model.AgentPasswords.SetUnitPassword(ctx, replacement.ControllerUnitPatch.UnitName, k8s.UnitPassword); err != nil {
		return errors.Errorf("setting controller unit password: %w", err)
	}
	appUUID, err := model.Application.GetApplicationUUIDByName(ctx, app)
	if err != nil {
		return errors.Capture(err)
	}
	if err := model.AgentPasswords.SetApplicationPassword(ctx, appUUID, k8s.ApplicationPassword); err != nil {
		return errors.Errorf("setting controller application introduction password: %w", err)
	}
	nonce, err := model.AgentPasswords.EnsureControllerNodeNonce(ctx, replacement.ControllerID, k8s.IntroductionNonce)
	if err != nil {
		return errors.Errorf("setting controller introduction nonce: %w", err)
	}
	if nonce != k8s.IntroductionNonce {
		return errors.New("persisted controller introduction nonce differs from the replacement pod's nonce")
	}
	return nil
}

func reconcileAdmin(ctx context.Context, access *accessservice.Service, config agent.Config, log logger.Logger) error {
	if err := ensureAdminAuthenticationEnabled(ctx, access, log); err != nil {
		return errors.Capture(err)
	}
	controller := permission.ID{ObjectType: permission.Controller, Key: config.Controller().Id()}
	level, err := access.ReadUserAccessLevelForTarget(ctx, user.AdminUserName, controller)
	if err != nil && !errors.Is(err, accesserrors.AccessNotFound) {
		return errors.Errorf("checking archived admin controller access: %w", err)
	}
	if !level.EqualOrGreaterControllerAccessThan(permission.LoginAccess) {
		return errors.Errorf("archived admin lacks controller login access on %q; use a backup with an admin login grant", controller.Key)
	}
	password := auth.NewPassword(config.OldPassword())
	defer password.Destroy()
	return errors.Capture(access.SetPassword(ctx, user.AdminUserName, password))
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

func reconciliationParams(config agent.Config, params recovery.Params, k8s *K8sReplacement) recovery.ReconcileParams {
	result := recovery.ReconcileParams{
		ControllerID:        params.MachineName,
		ControllerModelUUID: coremodel.UUID(config.Model().Id()),
		DataDir:             config.DataDir(),
	}
	if credential := params.Node.ControllerCloudCredential; credential != nil {
		cred := *credential
		result.ControllerCredential = &cred
	}
	if k8s != nil {
		result.ControllerUnitPatch = &recovery.ControllerUnitPatch{
			UnitName:      recovery.ControllerUnitName(params.MachineName),
			PodProviderID: recovery.ControllerPodName(params.MachineName),
			FQDN:          k8s.PodFQDN,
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

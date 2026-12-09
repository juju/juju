// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"
	"time"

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

// DqliteRunner opens the configured replacement database for replay.
type DqliteRunner interface {
	// Run records the replacement node and calls replay in the same session.
	Run(context.Context, database.ReplayFunc) error
}

// InitialiseConfig pairs the archived identity with the replacement's
// observations, credentials and database runner.
type InitialiseConfig struct {
	AgentConfig     agent.Config
	Contents        *recovery.ArchiveContents
	Recovery        recovery.Params
	BindAddress     string
	AgentPassword   string
	K8s             *K8sReplacement
	NewDqliteRunner func(database.DqliteRecoveryConfig) DqliteRunner
	Logger          logger.Logger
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

// Validate checks the inputs required before claiming the replacement.
func (cfg InitialiseConfig) Validate() error {
	if cfg.NewDqliteRunner == nil {
		return errors.New("missing Dqlite recovery runner factory")
	}
	if cfg.AgentConfig == nil {
		return errors.New("missing replacement agent config")
	}
	if _, ok := cfg.AgentConfig.ControllerAgentInfo(); !ok {
		return errors.New("missing controller agent information")
	}
	if cfg.AgentConfig.OldPassword() == "" {
		return errors.New("missing recovery admin password")
	}
	if cfg.AgentPassword == "" {
		return errors.New("missing replacement agent password")
	}
	if (cfg.K8s != nil) != (cfg.Recovery.Node.ControllerCloud.Type == cloud.CloudTypeKubernetes) {
		return errors.New("Kubernetes replacement details must match the controller cloud type")
	}
	if cfg.Contents == nil {
		return errors.New("missing staged archive contents")
	}
	if cfg.BindAddress == "" {
		return errors.New("missing Dqlite bind address")
	}
	if cfg.Logger == nil {
		return errors.New("missing recovery logger")
	}
	return nil
}

// Initialiser replays the archived databases and reconciles the replacement.
type Initialiser struct {
	config     InitialiseConfig
	runner     DqliteRunner
	reconciler *recovery.Reconciler
}

// NewInitialiser configures the Dqlite runner and selects the substrate patch
// before recovery claims the data directory.
func NewInitialiser(cfg InitialiseConfig) (*Initialiser, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	reconciler, err := recovery.NewReconciler(cfg.reconciliationConfig())
	if err != nil {
		return nil, errors.Capture(err)
	}
	certs, _ := cfg.AgentConfig.ControllerAgentInfo()
	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              cfg.AgentConfig.DataDir(),
		CACert:               cfg.AgentConfig.CACert(),
		ControllerCert:       certs.Cert,
		ControllerPrivateKey: certs.PrivateKey,
	}, cfg.Logger, coredatabase.NoopSlowQueryLogger{})
	runner := cfg.NewDqliteRunner(database.DqliteRecoveryConfig{
		NodeManager:  mgr,
		BindAddress:  cfg.BindAddress,
		ControllerID: cfg.Recovery.ControllerID,
		Logger:       cfg.Logger,
	})
	return &Initialiser{config: cfg, runner: runner, reconciler: reconciler}, nil
}

// Run restores the controller under the caller's exclusive initialisation claim.
func (i *Initialiser) Run(ctx context.Context) error {
	return errors.Capture(i.runner.Run(ctx, i.replay))
}

func (i *Initialiser) replay(ctx context.Context, session *database.DqliteSession, controller *txn.SingularRunner) error {
	cfg := i.config
	svc, err := services.NewRecoveryServices(services.RecoveryServicesConfig{
		Controller:        controller,
		WithModelDatabase: session.WithModelDatabase,
		Logger:            cfg.Logger,
	})
	if err != nil {
		return errors.Capture(err)
	}
	replayStart := time.Now()
	if err := recovery.Load(ctx, svc.Recovery, cfg.Contents, cfg.Logger); err != nil {
		cfg.Logger.Warningf(ctx, "database dump replay failed after %s", time.Since(replayStart))
		return errors.Capture(err)
	}
	cfg.Logger.Infof(ctx, "replayed database dumps in %s", time.Since(replayStart))

	restoreStart := time.Now()
	installed, err := cfg.Contents.RestoreObjectStore(ctx, objectStoreServices{services: svc}, cfg.AgentConfig.DataDir(), cfg.Recovery.ControllerID)
	if err != nil {
		cfg.Logger.Warningf(ctx, "object store restoration failed after %s", time.Since(restoreStart))
		return errors.Capture(err)
	}
	cfg.Logger.Infof(ctx, "installed %d object store blobs in %s", installed, time.Since(restoreStart))
	if err := i.reconcileAdmin(ctx, svc.Access); err != nil {
		return errors.Capture(err)
	}
	reconcileAgents := i.reconcileMachineAgent
	if cfg.K8s != nil {
		reconcileAgents = i.reconcileK8sController
	}
	modelUUID := coremodel.UUID(cfg.AgentConfig.Model().Id())
	return svc.WithModel(ctx, modelUUID, func(model services.RecoveryModelServices) error {
		domains := reconcileServices{
			MachineReconciler:     model.Machine,
			ApplicationReconciler: model.Application,
			CredentialReconciler:  svc.Credentials,
		}
		if err := i.reconciler.Run(ctx, domains); err != nil {
			return errors.Capture(err)
		}
		return reconcileAgents(ctx, model)
	})
}

func (i *Initialiser) reconcileMachineAgent(ctx context.Context, model services.RecoveryModelServices) error {
	return model.AgentPasswords.SetMachinePassword(ctx, coremachine.Name(i.config.Recovery.ControllerID), i.config.AgentPassword)
}

type objectStoreServices struct {
	services *services.RecoveryServices
}

func (s objectStoreServices) ControllerObjectStore() recovery.ObjectStoreService {
	return s.services.ObjectStore
}

func (s objectStoreServices) WithModelObjectStore(
	ctx context.Context,
	model coremodel.UUID,
	fn func(recovery.ObjectStoreService) error,
) error {
	return s.services.WithModel(ctx, model, func(m services.RecoveryModelServices) error {
		return fn(m.ObjectStore)
	})
}

type reconcileServices struct {
	recovery.MachineReconciler
	recovery.ApplicationReconciler
	recovery.CredentialReconciler
}

func (i *Initialiser) reconcileK8sController(ctx context.Context, model services.RecoveryModelServices) error {
	controllerID := i.config.Recovery.ControllerID
	k8s := i.config.K8s
	const app = coreapplication.ControllerApplicationName
	if err := model.Application.UpdateK8sService(ctx, app, k8s.APIService.Id, k8s.APIService.Addresses); err != nil {
		return errors.Errorf("recording replacement controller Service: %w", err)
	}
	if err := model.AgentPasswords.SetControllerNodePassword(ctx, controllerID, i.config.AgentPassword); err != nil {
		return errors.Errorf("setting controller node password: %w", err)
	}
	if err := model.AgentPasswords.SetUnitPassword(ctx, recovery.ControllerUnitName(controllerID), k8s.UnitPassword); err != nil {
		return errors.Errorf("setting controller unit password: %w", err)
	}
	appUUID, err := model.Application.GetApplicationUUIDByName(ctx, app)
	if err != nil {
		return errors.Capture(err)
	}
	if err := model.AgentPasswords.SetApplicationPassword(ctx, appUUID, k8s.ApplicationPassword); err != nil {
		return errors.Errorf("setting controller application introduction password: %w", err)
	}
	nonce, err := model.AgentPasswords.EnsureControllerNodeNonce(ctx, controllerID, k8s.IntroductionNonce)
	if err != nil {
		return errors.Errorf("setting controller introduction nonce: %w", err)
	}
	if nonce != k8s.IntroductionNonce {
		return errors.New("persisted controller introduction nonce differs from the replacement pod's nonce")
	}
	return nil
}

func (i *Initialiser) reconcileAdmin(ctx context.Context, access *accessservice.Service) error {
	config := i.config.AgentConfig
	if err := ensureAdminAuthenticationEnabled(ctx, access, i.config.Logger); err != nil {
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

func (cfg InitialiseConfig) reconciliationConfig() recovery.ReconcileConfig {
	params := cfg.Recovery
	result := recovery.ReconcileConfig{
		ControllerID:        params.ControllerID,
		ControllerModelUUID: coremodel.UUID(cfg.AgentConfig.Model().Id()),
		DataDir:             cfg.AgentConfig.DataDir(),
	}
	if credential := params.Node.ControllerCloudCredential; credential != nil {
		cred := *credential
		result.ControllerCredential = &cred
	}
	if cfg.K8s != nil {
		result.ControllerUnitPatch = &recovery.ControllerUnitPatch{
			UnitName:      recovery.ControllerUnitName(params.ControllerID),
			PodProviderID: recovery.ControllerPodName(params.ControllerID),
			FQDN:          cfg.K8s.PodFQDN,
		}
		return result
	}
	result.MachinePatch = &recovery.MachinePatch{
		MachineName:             coremachine.Name(params.ControllerID),
		InstanceID:              params.Node.BootstrapMachineInstanceId,
		DisplayName:             params.Node.BootstrapMachineDisplayName,
		Nonce:                   cfg.AgentConfig.Nonce(),
		HardwareCharacteristics: params.Node.BootstrapMachineHardwareCharacteristics,
	}
	return result
}

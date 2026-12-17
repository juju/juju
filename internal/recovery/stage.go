// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/juju/juju/cloud"
	coreapplication "github.com/juju/juju/core/application"
	corecredential "github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/logger"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	coreunit "github.com/juju/juju/core/unit"
	credentialerrors "github.com/juju/juju/domain/credential/errors"
	"github.com/juju/juju/internal/errors"
)

// RecoveryService provides persistence behind the domain service boundary.
// It operates within an exclusive bootstrap database session. Loads commit
// independently. A later failure requires discarding the target. Each reader
// is valid for the duration of its load.
type RecoveryService interface {
	// LoadControllerDump validates native YAML before replacing controller
	// data in a single transaction.
	LoadControllerDump(context.Context, io.Reader) error

	// LoadModelDump validates native YAML before opening and replacing model data.
	LoadModelDump(context.Context, coremodel.UUID, io.Reader) error
}

// Load replays the validated, staged dumps within the exclusive recovery
// session. The caller owns the archive contents until replay completes.
func Load(ctx context.Context, service RecoveryService, contents *ArchiveContents, log logger.Logger) error {
	if service == nil || contents == nil || log == nil {
		return errors.New("database replay requires a recovery service, staged archive contents and a logger")
	}
	if err := loadStagedDump(ctx, contents.ControllerDumpPath, service.LoadControllerDump); err != nil {
		return errors.Errorf("loading controller dump: %w", err)
	}

	for _, modelUUID := range contents.modelUUIDs() {
		if err := ctx.Err(); err != nil {
			return errors.Capture(err)
		}
		err := loadStagedDump(ctx, contents.ModelDumps[modelUUID.String()], func(ctx context.Context, r io.Reader) error {
			return service.LoadModelDump(ctx, modelUUID, r)
		})
		if err != nil {
			return errors.Errorf("loading dump for model %q: %w", modelUUID, err)
		}
		log.Tracef(ctx, "loaded database for model %s", modelUUID)
	}
	return nil
}

func (c *ArchiveContents) modelUUIDs() []coremodel.UUID {
	models := make([]coremodel.UUID, 0, len(c.ModelDumps))
	for id := range c.ModelDumps {
		models = append(models, coremodel.UUID(id))
	}
	slices.Sort(models)
	return models
}

// loadStagedDump owns the file until its synchronous load returns.
func loadStagedDump(ctx context.Context, filename string, load func(context.Context, io.Reader) error) error {
	file, err := os.Open(filename)
	if err != nil {
		return errors.Capture(err)
	}
	defer func() { _ = file.Close() }()
	return load(ctx, contextReader{ctx: ctx, reader: file})
}

// MachineReconciler rebinds an archived controller machine to its physical
// replacement.
type MachineReconciler interface {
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

// ApplicationReconciler rebinds an archived Kubernetes controller unit to its
// replacement pod.
type ApplicationReconciler interface {
	// SetControllerUnitFQDN replaces the live controller unit's archived
	// network observations with the new pod's DNS name and provider ID.
	SetControllerUnitFQDN(
		ctx context.Context,
		unitName coreunit.Name,
		podProviderID, fqdn string,
	) error
}

// CredentialReconciler rebinds the controller model's cloud credential.
type CredentialReconciler interface {
	// GetModelCredentialStatus returns the credential key in use by the model
	// and whether it is valid, or [credentialerrors.ModelCredentialNotSet]
	// when the model has no credential.
	GetModelCredentialStatus(ctx context.Context, modelUUID coremodel.UUID) (corecredential.Key, bool, error)

	// UpdateCloudCredential updates the cloud credential identified by key
	// in place, validating its auth type and replacing its attributes.
	UpdateCloudCredential(ctx context.Context, key corecredential.Key, cred cloud.Credential) error
}

// ReconcileServices operate on the controller and its open model database.
type ReconcileServices interface {
	MachineReconciler
	ApplicationReconciler
	CredentialReconciler
}

// MachinePatch carries the replacement machine's physical facts applied to
// the archived controller machine during recovery.
type MachinePatch struct {
	MachineName             coremachine.Name
	InstanceID              instance.Id
	DisplayName             string
	Nonce                   string
	HardwareCharacteristics *instance.HardwareCharacteristics
}

// ControllerUnitPatch carries the replacement Kubernetes controller pod's
// identity and DNS name applied to the archived controller unit.
type ControllerUnitPatch struct {
	UnitName      coreunit.Name
	PodProviderID string
	FQDN          string
}

// ReconcileConfig identifies the controller and its replacement observations.
type ReconcileConfig struct {
	ControllerID        string
	ControllerModelUUID coremodel.UUID
	DataDir             string
	// ControllerCredential is optional for clouds that require no credentials.
	ControllerCredential *cloud.Credential
	MachinePatch         *MachinePatch
	ControllerUnitPatch  *ControllerUnitPatch
}

// ControllerUnitName returns the controller unit name for a Kubernetes
// controller ordinal (e.g. "0" -> "controller/0").
func ControllerUnitName(controllerID string) coreunit.Name {
	return coreunit.Name(coreapplication.ControllerApplicationName + "/" + controllerID)
}

// ControllerPodName returns the Kubernetes StatefulSet pod name for a
// controller ordinal (e.g. "0" -> "controller-0").
func ControllerPodName(controllerID string) string {
	return coreapplication.ControllerApplicationName + "-" + controllerID
}

// Validate checks the replacement identity and the selected substrate's data.
func (cfg ReconcileConfig) Validate() error {
	if cfg.ControllerID == "" || cfg.DataDir == "" {
		return errors.New("missing replacement controller ID or data directory")
	}
	if err := cfg.ControllerModelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	if (cfg.MachinePatch == nil) == (cfg.ControllerUnitPatch == nil) {
		return errors.New("reconciliation requires exactly one of MachinePatch or ControllerUnitPatch")
	}
	if cfg.MachinePatch != nil {
		if err := cfg.MachinePatch.MachineName.Validate(); err != nil {
			return errors.Capture(err)
		}
		if cfg.MachinePatch.InstanceID == "" {
			return errors.New("missing replacement machine instance ID")
		}
	} else {
		if err := cfg.ControllerUnitPatch.UnitName.Validate(); err != nil {
			return errors.Capture(err)
		}
		if cfg.ControllerUnitPatch.FQDN == "" {
			return errors.New("missing controller pod DNS name")
		}
	}
	return nil
}

// Reconciler updates the restored controller and prepares the charm config.
type Reconciler struct {
	config ReconcileConfig
	patch  func(context.Context, ReconcileServices) error
}

// NewReconciler selects the replacement's patch before any database is opened.
func NewReconciler(cfg ReconcileConfig) (*Reconciler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	r := &Reconciler{config: cfg}
	if cfg.MachinePatch != nil {
		r.patch = cfg.MachinePatch.apply
	} else {
		r.patch = cfg.ControllerUnitPatch.apply
	}
	return r, nil
}

// Run reconciles the replacement using the already-open controller model.
func (r *Reconciler) Run(ctx context.Context, services ReconcileServices) error {
	if services == nil {
		return errors.New("reconciliation requires domain services")
	}
	if err := r.patch(ctx, services); err != nil {
		return errors.Capture(err)
	}
	if err := r.reconcileControllerCredential(ctx, services); err != nil {
		return errors.Capture(err)
	}
	if err := r.writeControllerCharmConfig(); err != nil {
		return errors.Errorf("creating controller charm config: %w", err)
	}
	return nil
}

func (p MachinePatch) apply(ctx context.Context, services ReconcileServices) error {
	return services.RebindMachineCloudInstance(ctx, p.MachineName, p.InstanceID,
		p.DisplayName, p.Nonce, p.HardwareCharacteristics)
}

func (p ControllerUnitPatch) apply(ctx context.Context, services ReconcileServices) error {
	return services.SetControllerUnitFQDN(ctx, p.UnitName, p.PodProviderID, p.FQDN)
}

func (r *Reconciler) reconcileControllerCredential(ctx context.Context, credentials CredentialReconciler) error {
	replacement := r.config.ControllerCredential
	if replacement == nil {
		return nil
	}
	key, _, err := credentials.GetModelCredentialStatus(ctx, r.config.ControllerModelUUID)
	if errors.Is(err, credentialerrors.ModelCredentialNotSet) {
		return nil
	}
	if err != nil {
		return errors.Errorf("finding controller model credential: %w", err)
	}
	updated := cloud.NewNamedCredential(key.Name, replacement.AuthType(), replacement.Attributes(), false)
	return errors.Capture(credentials.UpdateCloudCredential(ctx, key, updated))
}

// The controller charm's install hook creates an empty controller.conf for its
// Dqlite peer-relation hooks. A recovered unit resumes past the install hook.
func (r *Reconciler) writeControllerCharmConfig() error {
	filename := filepath.Join(r.config.DataDir, "agents", "controller-"+r.config.ControllerID, "controller.conf")
	dirPath := filepath.Dir(filename)
	if err := os.MkdirAll(dirPath, 0o700); err != nil {
		return errors.Capture(err)
	}
	tmp, err := os.CreateTemp(dirPath, ".controller-conf-*")
	if err != nil {
		return errors.Capture(err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return errors.Capture(err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return errors.Capture(err)
	}
	if err := tmp.Close(); err != nil {
		return errors.Capture(err)
	}
	if err := os.Rename(tmpName, filename); err != nil {
		return errors.Capture(err)
	}
	cleanup = false
	dir, err := os.Open(dirPath)
	if err != nil {
		return errors.Capture(err)
	}
	defer dir.Close()
	return errors.Capture(dir.Sync())
}

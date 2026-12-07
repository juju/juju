// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sort"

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

	modelUUIDs := make([]string, 0, len(contents.ModelDumps))
	for modelUUID := range contents.ModelDumps {
		modelUUIDs = append(modelUUIDs, modelUUID)
	}
	sort.Strings(modelUUIDs)

	for _, modelUUID := range modelUUIDs {
		if err := ctx.Err(); err != nil {
			return errors.Capture(err)
		}
		err := loadStagedDump(ctx, contents.ModelDumps[modelUUID], func(ctx context.Context, r io.Reader) error {
			return service.LoadModelDump(ctx, coremodel.UUID(modelUUID), r)
		})
		if err != nil {
			return errors.Errorf("loading dump for model %q: %w", modelUUID, err)
		}
		log.Tracef(ctx, "loaded database for model %s", modelUUID)
	}
	return nil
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
	// ReplaceControllerUnitFQDN replaces the named live controller unit's
	// archived addresses, link-layer devices and pod provider ID with the
	// replacement pod's cloud-local DNS name.
	ReplaceControllerUnitFQDN(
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

// Reconciler supplies the domain services required to reconcile the replayed
// controller and controller-model databases.
type Reconciler interface {
	// Credentials returns the credential reconciler scoped to the controller
	// database.
	Credentials() CredentialReconciler

	// WithModel opens the named model database for the duration of fn and
	// supplies its machine and application reconcilers.
	WithModel(
		ctx context.Context,
		modelUUID coremodel.UUID,
		fn func(MachineReconciler, ApplicationReconciler) error,
	) error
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

// ReconcileParams identifies the controller and its replacement observations.
type ReconcileParams struct {
	ControllerID         string
	ControllerModelUUID  coremodel.UUID
	DataDir              string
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

// Reconcile updates the restored controller state while recovery still owns
// the databases. A failure leaves the initialisation claim in place.
func Reconcile(ctx context.Context, reconciler Reconciler, params ReconcileParams) error {
	if reconciler == nil {
		return errors.New("reconciliation requires a reconciler")
	}
	if params.ControllerID == "" || params.DataDir == "" {
		return errors.New("missing replacement controller ID or data directory")
	}
	if err := params.ControllerModelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	if (params.MachinePatch == nil) == (params.ControllerUnitPatch == nil) {
		return errors.New("reconciliation requires exactly one of MachinePatch or ControllerUnitPatch")
	}
	if params.MachinePatch != nil {
		if err := params.MachinePatch.MachineName.Validate(); err != nil {
			return errors.Capture(err)
		}
		if params.MachinePatch.InstanceID == "" {
			return errors.New("missing replacement machine instance ID")
		}
	} else {
		if err := params.ControllerUnitPatch.UnitName.Validate(); err != nil {
			return errors.Capture(err)
		}
		if params.ControllerUnitPatch.FQDN == "" {
			return errors.New("missing controller pod DNS name")
		}
	}

	if err := reconciler.WithModel(ctx, params.ControllerModelUUID,
		func(machines MachineReconciler, applications ApplicationReconciler) error {
			if params.MachinePatch != nil {
				patch := params.MachinePatch
				return errors.Capture(machines.RebindMachineCloudInstance(
					ctx,
					patch.MachineName,
					patch.InstanceID,
					patch.DisplayName,
					patch.Nonce,
					patch.HardwareCharacteristics,
				))
			}
			patch := params.ControllerUnitPatch
			return errors.Capture(applications.ReplaceControllerUnitFQDN(
				ctx,
				patch.UnitName,
				patch.PodProviderID,
				patch.FQDN,
			))
		},
	); err != nil {
		return errors.Capture(err)
	}

	if params.ControllerCredential != nil {
		if err := reconcileControllerCredential(
			ctx, reconciler.Credentials(), params.ControllerModelUUID, *params.ControllerCredential,
		); err != nil {
			return errors.Capture(err)
		}
	}

	// The controller charm's install hook creates an empty controller.conf
	// that its Dqlite peer-relation hooks maintain. A recovered unit resumes
	// from archived hook state and skips the install hook.
	charmConfPath := filepath.Join(params.DataDir,
		"agents", "controller-"+params.ControllerID, "controller.conf")
	if err := writeEmptyFileAtomically(charmConfPath); err != nil {
		return errors.Errorf("creating controller charm config: %w", err)
	}
	return nil
}

func reconcileControllerCredential(
	ctx context.Context,
	credentials CredentialReconciler,
	modelUUID coremodel.UUID,
	replacement cloud.Credential,
) error {
	if credentials == nil {
		return errors.New("reconciliation requires a credential reconciler")
	}
	key, _, err := credentials.GetModelCredentialStatus(ctx, modelUUID)
	if errors.Is(err, credentialerrors.ModelCredentialNotSet) {
		return nil
	}
	if err != nil {
		return errors.Errorf("finding controller model credential: %w", err)
	}
	updated := cloud.NewNamedCredential(key.Name, replacement.AuthType(), replacement.Attributes(), false)
	return errors.Capture(credentials.UpdateCloudCredential(ctx, key, updated))
}

func writeEmptyFileAtomically(filename string) error {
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

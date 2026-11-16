// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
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
	if err := loadStagedDump(ctx, "controller", contents.ControllerDumpPath, service.LoadControllerDump); err != nil {
		return errors.Capture(err)
	}

	for _, modelUUID := range contents.modelUUIDs() {
		if err := ctx.Err(); err != nil {
			return errors.Capture(err)
		}
		err := loadStagedDump(ctx, modelUUID.String(), contents.ModelDumps[modelUUID.String()], func(ctx context.Context, r io.Reader) error {
			return service.LoadModelDump(ctx, modelUUID, r)
		})
		if err != nil {
			return errors.Capture(err)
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
func loadStagedDump(ctx context.Context, namespace, filename string, load func(context.Context, io.Reader) error) error {
	file, err := os.Open(filename)
	if err != nil {
		return errors.Errorf("opening dump for database %q: %w", namespace, err)
	}
	defer func() { _ = file.Close() }()
	return load(ctx, contextReader{ctx: ctx, reader: file})
}

// ReconciliationService applies replacement facts to the replayed databases.
type ReconciliationService interface {
	// PatchControllerMachine resolves the live archived machine and applies
	// the replacement's physical facts, returning the chosen machine name.
	PatchControllerMachine(context.Context, coremodel.UUID, domainrecovery.MachinePatch) (string, error)

	// PatchControllerUnitAddresses replaces the controller unit's IP and DNS
	// observations: the unit on the named machine, or the lowest-named live
	// controller unit when the name is empty.
	PatchControllerUnitAddresses(context.Context, coremodel.UUID, string, []string) error

	PatchControllerCredential(context.Context, coremodel.UUID, string, map[string]string) error
}

// CredentialPatch carries the replacement authentication for an archived
// credential: its identity is retained while the auth type and attributes
// are rebound.
type CredentialPatch struct {
	AuthType   string
	Attributes map[string]string
}

// ReconcileParams identifies the controller and its replacement observations.
type ReconcileParams struct {
	ControllerID            string
	ControllerModelUUID     coremodel.UUID
	DataDir                 string
	ControllerCredential    *CredentialPatch
	ControllerUnitAddresses []string
	MachinePatch            *domainrecovery.MachinePatch
}

// Reconcile updates the restored controller state while recovery still owns
// the databases. A failure leaves the initialisation claim in place.
func Reconcile(ctx context.Context, service ReconciliationService, params ReconcileParams) error {
	if params.ControllerID == "" || params.DataDir == "" {
		return errors.New("missing replacement controller ID or data directory")
	}
	if err := params.ControllerModelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	// patchTarget is the archived machine the replacement maps onto: the
	// live controller machine resolved from the loaded dump, never an
	// assumed name.
	var patchTarget string
	var err error
	if params.MachinePatch != nil {
		if params.MachinePatch.InstanceID == "" {
			return errors.New("missing replacement machine instance ID")
		}
		patchTarget, err = service.PatchControllerMachine(ctx,
			params.ControllerModelUUID, *params.MachinePatch)
		if err != nil {
			return errors.Capture(err)
		}
	}

	if len(params.ControllerUnitAddresses) > 0 {
		// Synchronise the unit's IP and DNS observations with the
		// replacement before workers can publish them.
		if err := service.PatchControllerUnitAddresses(ctx,
			params.ControllerModelUUID, patchTarget,
			params.ControllerUnitAddresses); err != nil {
			return errors.Capture(err)
		}
	}

	if params.ControllerCredential != nil {
		patch := params.ControllerCredential
		if err := service.PatchControllerCredential(ctx,
			params.ControllerModelUUID, patch.AuthType, patch.Attributes); err != nil {
			return errors.Capture(err)
		}
	}

	// The controller charm's install hook creates an empty controller.conf
	// that its Dqlite peer-relation hooks maintain. A recovered unit resumes
	// from archived hook state and skips the install hook.
	charmConfPath := filepath.Join(params.DataDir,
		"agents", "controller-"+params.ControllerID, "controller.conf")
	if err := os.MkdirAll(filepath.Dir(charmConfPath), 0o700); err != nil {
		return errors.Errorf("creating controller charm config directory: %w", err)
	}
	if err := os.WriteFile(charmConfPath, nil, 0o600); err != nil {
		return errors.Errorf("creating controller charm config: %w", err)
	}
	return nil
}

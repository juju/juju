// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"io"
	"os"
	"sort"

	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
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

	modelUUIDs := make([]string, 0, len(contents.ModelDumps))
	for modelUUID := range contents.ModelDumps {
		modelUUIDs = append(modelUUIDs, modelUUID)
	}
	sort.Strings(modelUUIDs)

	for _, modelUUID := range modelUUIDs {
		if err := ctx.Err(); err != nil {
			return errors.Capture(err)
		}
		err := loadStagedDump(ctx, modelUUID, contents.ModelDumps[modelUUID], func(ctx context.Context, r io.Reader) error {
			return service.LoadModelDump(ctx, coremodel.UUID(modelUUID), r)
		})
		if err != nil {
			return errors.Capture(err)
		}
		log.Tracef(ctx, "loaded database for model %s", modelUUID)
	}
	return nil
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

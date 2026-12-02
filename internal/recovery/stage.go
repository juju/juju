// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"sort"

	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/internal/errors"
)

// RecoveryService provides persistence behind the domain service boundary.
// It operates within an exclusive bootstrap database session. Loads commit
// independently; a later failure requires discarding the target.
type RecoveryService interface {
	// LoadControllerDump validates native YAML before replacing controller
	// data in a single transaction.
	LoadControllerDump(context.Context, []byte) error

	// LoadModelDump validates native YAML before opening and replacing model data.
	LoadModelDump(context.Context, coremodel.UUID, []byte) error
}

// Load replays the validated, staged dumps within the exclusive recovery
// session. The caller owns the archive contents until replay completes.
func Load(ctx context.Context, service RecoveryService, contents *ArchiveContents, log logger.Logger) error {
	if service == nil || contents == nil || log == nil {
		return errors.New("database replay requires a recovery service, staged archive contents and a logger")
	}
	if err := service.LoadControllerDump(ctx, contents.ControllerDump); err != nil {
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
		data, err := os.ReadFile(contents.ModelDumps[modelUUID])
		if err != nil {
			return errors.Errorf("reading dump for model %q: %w", modelUUID, err)
		}
		if err := service.LoadModelDump(ctx, coremodel.UUID(modelUUID), data); err != nil {
			return errors.Capture(err)
		}
		log.Tracef(ctx, "loaded database for model %s", modelUUID)
	}
	return nil
}

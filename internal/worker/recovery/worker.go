// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"

	"github.com/juju/worker/v5"
	"gopkg.in/tomb.v2"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/flags"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/internal/errors"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/worker/gate"
)

// FlagService records bootstrap completion in the recovered controller.
type FlagService interface {
	SetFlag(context.Context, string, bool, string) error
}

// Finaliser updates the recovered controller for its replacement substrate.
// Implementations must be idempotent so the worker can retry after failure.
type Finaliser interface {
	Finalise(context.Context) error
}

// WorkerConfig supplies the dependencies for recovery finalisation. The
// completion marker is local to the replacement controller.
type WorkerConfig struct {
	DataDir     string
	ArchivePath string
	Checksum    string
	Finaliser   Finaliser
	FlagService FlagService
	Unlocker    gate.Unlocker
	Logger      logger.Logger
}

// Validate checks dependencies before the worker starts.
func (cfg WorkerConfig) Validate() error {
	switch {
	case cfg.DataDir == "":
		return errors.Errorf("empty DataDir %w", coreerrors.NotValid)
	case cfg.Checksum == "":
		return errors.Errorf("empty Checksum %w", coreerrors.NotValid)
	case cfg.Finaliser == nil:
		return errors.Errorf("nil Finaliser %w", coreerrors.NotValid)
	case cfg.FlagService == nil:
		return errors.Errorf("nil FlagService %w", coreerrors.NotValid)
	case cfg.Unlocker == nil:
		return errors.Errorf("nil Unlocker %w", coreerrors.NotValid)
	case cfg.Logger == nil:
		return errors.Errorf("nil Logger %w", coreerrors.NotValid)
	}
	return nil
}

type recoveryWorker struct {
	cfg    WorkerConfig
	logger logger.Logger
	tomb   tomb.Tomb
}

// NewWorker starts finalisation in the background. Any failure closes the
// tomb without unlocking the bootstrap gate, so the engine retries the whole
// operation on the next engine start.
func NewWorker(cfg WorkerConfig) (worker.Worker, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	w := &recoveryWorker{cfg: cfg, logger: cfg.Logger.Child("worker")}
	w.tomb.Go(w.loop)
	return w, nil
}

// Kill implements worker.Worker.
func (w *recoveryWorker) Kill() { w.tomb.Kill(nil) }

// Wait implements worker.Worker.
func (w *recoveryWorker) Wait() error { return w.tomb.Wait() }

func (w *recoveryWorker) loop() error {
	ctx, cancel := context.WithCancel(w.tomb.Context(context.Background()))
	defer cancel()

	initialised, err := internalrecovery.HasMarker(w.cfg.DataDir, internalrecovery.InitialisedFile, w.cfg.Checksum)
	if err != nil {
		return errors.Capture(err)
	}
	if !initialised {
		return errors.New("recovery database initialisation has not completed")
	}
	complete, err := internalrecovery.HasMarker(w.cfg.DataDir, internalrecovery.CompletedFile, w.cfg.Checksum)
	if err != nil {
		return errors.Capture(err)
	}
	if complete {
		w.logger.Infof(ctx, "recovery finalisation already complete; unlocking bootstrap gate")
	} else {
		w.logger.Infof(ctx, "starting recovery finalisation")
		if err := w.cfg.Finaliser.Finalise(ctx); err != nil {
			w.logger.Errorf(ctx, "recovery finalisation failed: %v", err)
			return errors.Capture(err)
		}
		if err := w.cfg.FlagService.SetFlag(ctx, flags.BootstrapFlag, true, flags.BootstrapFlagDescription); err != nil {
			w.logger.Errorf(ctx, "recording bootstrap flag: %v", err)
			return errors.Capture(err)
		}
		// TODO(recovery): this marker records the finaliser returning
		// nil; under snap confinement its wired SSH key removal is a
		// no-op, so bootstrap-only SSH keys may still grant host
		// access. Record the host-side key cleanup as pending until a
		// later recovery port implements and verifies it.
		if err := internalrecovery.WriteMarker(w.cfg.DataDir, internalrecovery.CompletedFile, w.cfg.Checksum); err != nil {
			w.logger.Errorf(ctx, "writing recovery completion marker: %v", err)
			return errors.Capture(err)
		}
		w.logger.Infof(ctx, "recovery finalisation complete")
	}
	// The staged archive is sensitive provisioning data with no further
	// use; parameters and completion markers survive restarts. Once
	// completion is persisted, warn rather than wedging the bootstrap gate.
	if archivePath := w.archivePath(); archivePath != "" {
		if err := os.Remove(archivePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			w.logger.Warningf(ctx, "removing staged recovery archive %q: %v", archivePath, err)
		}
	}
	w.cfg.Unlocker.Unlock()
	return nil
}

func (w *recoveryWorker) archivePath() string {
	if w.cfg.ArchivePath == "" || filepath.IsAbs(w.cfg.ArchivePath) {
		return w.cfg.ArchivePath
	}
	return filepath.Join(w.cfg.DataDir, w.cfg.ArchivePath)
}

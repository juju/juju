// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/juju/clock"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/internal/errors"
)

const defaultFlushInterval = 10 * time.Second

// Config holds the dependencies for the usertimeupdater worker.
type Config struct {
	// AccessService persists last model login times in the controller domain.
	AccessService AccessService

	// Clock supplies login timestamps and the flush timer.
	Clock clock.Clock

	// FlushInterval is the interval between batches of login updates.
	FlushInterval time.Duration

	// Logger logs batch persistence errors.
	Logger logger.Logger
}

// Validate checks that the worker can be started.
func (config Config) Validate() error {
	if config.AccessService == nil {
		return errors.New("nil AccessService not valid").Add(coreerrors.NotValid)
	}
	if config.Clock == nil {
		return errors.New("nil Clock not valid").Add(coreerrors.NotValid)
	}
	if config.FlushInterval <= 0 {
		return errors.New("non-positive FlushInterval not valid").Add(coreerrors.NotValid)
	}
	if config.Logger == nil {
		return errors.New("nil Logger not valid").Add(coreerrors.NotValid)
	}
	return nil
}

type userTimeUpdaterWorker struct {
	catacomb catacomb.Catacomb
	config   Config
	clock    clock.Clock

	mu      sync.Mutex
	pending map[model.UUID]map[user.Name]time.Time
}

// NewWorker returns a worker that batches users' last model login times.
func NewWorker(config Config) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	w := &userTimeUpdaterWorker{
		config:  config,
		clock:   config.Clock,
		pending: make(map[model.UUID]map[user.Name]time.Time),
	}
	if err := catacomb.Invoke(catacomb.Plan{
		Name: "usertimeupdater",
		Site: &w.catacomb,
		Work: w.loop,
	}); err != nil {
		return nil, errors.Capture(err)
	}
	return w, nil
}

// Kill is part of the worker.Worker interface.
func (w *userTimeUpdaterWorker) Kill() {
	w.catacomb.Kill(nil)
}

// Wait is part of the worker.Worker interface.
func (w *userTimeUpdaterWorker) Wait() error {
	return w.catacomb.Wait()
}

// UpdateLastModelLogin queues a login time without waiting for persistence.
func (w *userTimeUpdaterWorker) UpdateLastModelLogin(ctx context.Context, name user.Name, modelUUID model.UUID) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	if name.IsZero() {
		return accesserrors.UserNameNotValid
	}
	if err := modelUUID.Validate(); err != nil {
		return errors.Capture(err)
	}

	select {
	case <-w.catacomb.Dying():
		return worker.ErrDead
	default:
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending[modelUUID] == nil {
		w.pending[modelUUID] = make(map[user.Name]time.Time)
	}
	w.pending[modelUUID][name] = w.clock.Now().UTC()

	return nil
}

func (w *userTimeUpdaterWorker) loop() error {
	ctx := w.catacomb.Context(context.Background())

	timer := w.clock.NewTimer(w.config.FlushInterval)
	defer timer.Stop()

	for {
		select {
		case <-w.catacomb.Dying():
			return w.catacomb.ErrDying()

		case <-timer.Chan():
			w.flush(ctx)
			timer.Reset(w.config.FlushInterval)
		}
	}
}

func (w *userTimeUpdaterWorker) flush(ctx context.Context) {
	w.mu.Lock()
	logins := make(map[model.UUID]map[user.Name]time.Time, len(w.pending))
	for modelUUID, users := range w.pending {
		logins[modelUUID] = maps.Clone(users)
	}
	w.mu.Unlock()

	// Nothing to flush.
	if len(logins) == 0 {
		return
	}

	results, err := w.config.AccessService.UpdateLastModelLogin(ctx, logins)
	if err != nil {
		w.config.Logger.Warningf(ctx, "updating last model login times: %v", err)
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	for _, login := range results {
		// Compare with the flushed timestamp to retain newer queued logins.
		loginTime := logins[login.ModelUUID][login.UserName]
		if login.Dropped {
			// The user or model is unavailable, including for newer logins.
			delete(w.pending[login.ModelUUID], login.UserName)
		} else if pendingTime, ok := w.pending[login.ModelUUID][login.UserName]; ok && pendingTime.Equal(loginTime) {
			delete(w.pending[login.ModelUUID], login.UserName)
		}
		if len(w.pending[login.ModelUUID]) == 0 {
			delete(w.pending, login.ModelUUID)
		}
	}
}

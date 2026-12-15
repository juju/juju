// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"

	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	"github.com/juju/juju/internal/errors"
)

// Config holds the dependencies for the usertimeupdater worker.
type Config struct {
	// AccessService persists last model login times in the controller domain.
	AccessService AccessService
}

// Validate checks that the worker can be started.
func (config Config) Validate() error {
	if config.AccessService == nil {
		return errors.New("nil AccessService not valid").Add(coreerrors.NotValid)
	}
	return nil
}

type loginRequest struct {
	ctx       context.Context
	name      user.Name
	modelUUID model.UUID
	done      chan error
}

type userTimeUpdaterWorker struct {
	catacomb catacomb.Catacomb
	config   Config
	requests chan loginRequest
}

// NewWorker returns a worker that updates users' last model login times.
func NewWorker(config Config) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Capture(err)
	}

	w := &userTimeUpdaterWorker{
		config:   config,
		requests: make(chan loginRequest),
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

// UpdateLastModelLogin is part of the UserTimeUpdater interface.
func (w *userTimeUpdaterWorker) UpdateLastModelLogin(ctx context.Context, name user.Name, modelUUID model.UUID) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}

	req := loginRequest{
		ctx:       ctx,
		name:      name,
		modelUUID: modelUUID,
		// Buffer the result so cancellation cannot block the worker loop.
		done: make(chan error, 1),
	}
	select {
	case <-w.catacomb.Dying():
		return worker.ErrDead
	case <-ctx.Done():
		return errors.Capture(ctx.Err())
	case w.requests <- req:
	}

	select {
	case <-w.catacomb.Dying():
		return worker.ErrDead
	case <-ctx.Done():
		return errors.Capture(ctx.Err())
	case err := <-req.done:
		select {
		case <-w.catacomb.Dying():
			return worker.ErrDead
		default:
		}
		return errors.Capture(err)
	}
}

func (w *userTimeUpdaterWorker) loop() error {
	for {
		select {
		case <-w.catacomb.Dying():
			return w.catacomb.ErrDying()
		case req := <-w.requests:
			req.done <- w.updateLastModelLogin(req)
		}
	}
}

func (w *userTimeUpdaterWorker) updateLastModelLogin(req loginRequest) error {
	// Release the combined context after each request, rather than retaining
	// it until the caller's context or the worker is cancelled.
	ctx, cancel := context.WithCancel(req.ctx)
	defer cancel()
	ctx = w.catacomb.Context(ctx)
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	return w.config.AccessService.UpdateLastModelLogin(ctx, req.name, req.modelUUID)
}

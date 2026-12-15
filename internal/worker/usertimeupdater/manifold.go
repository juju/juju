// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"

	"github.com/juju/clock"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/services"
)

// ManifoldConfig contains the configuration used to start the usertimeupdater
// worker from a dependency engine.
type ManifoldConfig struct {
	// DomainServicesName is the controller domain services dependency.
	DomainServicesName string

	// GetAccessService extracts the access service from controller services.
	GetAccessService func(dependency.Getter, string) (AccessService, error)

	// NewWorker creates the usertimeupdater worker.
	NewWorker func(Config) (worker.Worker, error)

	// Clock supplies login timestamps and the flush timer.
	Clock clock.Clock

	// Logger logs batch persistence errors.
	Logger logger.Logger
}

// Validate checks that the manifold can start a worker.
func (config ManifoldConfig) Validate() error {
	if config.DomainServicesName == "" {
		return errors.New("empty DomainServicesName not valid").Add(coreerrors.NotValid)
	}
	if config.GetAccessService == nil {
		return errors.New("nil GetAccessService not valid").Add(coreerrors.NotValid)
	}
	if config.NewWorker == nil {
		return errors.New("nil NewWorker not valid").Add(coreerrors.NotValid)
	}
	if config.Clock == nil {
		return errors.New("nil Clock not valid").Add(coreerrors.NotValid)
	}
	if config.Logger == nil {
		return errors.New("nil Logger not valid").Add(coreerrors.NotValid)
	}
	return nil
}

// Manifold returns a dependency manifold that outputs a UserTimeUpdater.
func Manifold(config ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{config.DomainServicesName},
		Start:  config.start,
		Output: output,
	}
}

func (config ManifoldConfig) start(_ context.Context, getter dependency.Getter) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Capture(err)
	}

	accessService, err := config.GetAccessService(getter, config.DomainServicesName)
	if err != nil {
		return nil, errors.Capture(err)
	}
	w, err := config.NewWorker(Config{
		AccessService: accessService,
		FlushInterval: defaultFlushInterval,
		Clock:         config.Clock,
		Logger:        config.Logger,
	})
	if err != nil {
		return nil, errors.Errorf("creating usertimeupdater worker: %w", err)
	}
	return w, nil
}

func output(in worker.Worker, out any) error {
	w, ok := in.(*userTimeUpdaterWorker)
	if !ok || w == nil {
		return errors.Errorf("expected input of userTimeUpdaterWorker, got %T", in)
	}
	target, ok := out.(*UserTimeUpdater)
	if !ok || target == nil {
		return errors.Errorf("expected output of UserTimeUpdater, got %T", out)
	}
	*target = w
	return nil
}

// GetAccessService extracts the access service from controller domain services.
func GetAccessService(getter dependency.Getter, name string) (AccessService, error) {
	var domainServices services.ControllerDomainServices
	if err := getter.Get(name, &domainServices); err != nil {
		return nil, errors.Capture(err)
	}
	if domainServices == nil {
		return nil, errors.New("nil controller domain services not valid").Add(coreerrors.NotValid)
	}
	accessService := domainServices.Access()
	if accessService == nil {
		return nil, errors.New("nil AccessService not valid").Add(coreerrors.NotValid)
	}
	return accessService, nil
}

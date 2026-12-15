// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package httpserverargs

import (
	"context"
	"reflect"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"

	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/apiserver/authentication/macaroon"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/worker/common"
	"github.com/juju/juju/internal/worker/usertimeupdater"
)

// ManifoldConfig holds the resources needed to run an httpserverargs
// worker.
type ManifoldConfig struct {
	Clock               clock.Clock
	DomainServicesName  string
	UserTimeUpdaterName string

	NewStateAuthenticator NewStateAuthenticatorFunc
}

// Validate checks that we have all of the things we need.
func (config ManifoldConfig) Validate() error {
	if config.Clock == nil {
		return errors.NotValidf("nil Clock")
	}
	if config.DomainServicesName == "" {
		return errors.NotValidf("empty DomainServicesName")
	}
	if config.UserTimeUpdaterName == "" {
		return errors.NotValidf("empty UserTimeUpdaterName")
	}
	if config.NewStateAuthenticator == nil {
		return errors.NotValidf("nil NewStateAuthenticator")
	}
	return nil
}

func (config ManifoldConfig) start(context context.Context, getter dependency.Getter) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Trace(err)
	}

	var controllerDomainServices services.ControllerDomainServices
	if err := getter.Get(config.DomainServicesName, &controllerDomainServices); err != nil {
		return nil, errors.Trace(err)
	}

	var domainServicesGetter services.DomainServicesGetter
	if err := getter.Get(config.DomainServicesName, &domainServicesGetter); err != nil {
		return nil, errors.Trace(err)
	}

	var userTimeUpdater usertimeupdater.UserTimeUpdater
	if err := getter.Get(config.UserTimeUpdaterName, &userTimeUpdater); err != nil {
		return nil, errors.Trace(err)
	}

	w, err := newWorker(workerConfig{
		domainServicesGetter:    domainServicesGetter,
		controllerConfigService: controllerDomainServices.ControllerConfig(),
		accessService:           controllerDomainServices.Access(),
		userTimeUpdater:         userTimeUpdater,
		macaroonService:         controllerDomainServices.Macaroon(),
		modelService:            controllerDomainServices.Model(),
		mux:                     apiserverhttp.NewMux(),
		clock:                   config.Clock,
		newStateAuthenticatorFn: config.NewStateAuthenticator,
	})
	return w, errors.Trace(err)
}

// Manifold returns a dependency.Manifold to run a worker to hold the
// http server mux and authenticator. This means that we can ensure
// that all workers that need to register with them can be finished
// starting up before the httpserver responds to connections.
func Manifold(config ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{
			config.DomainServicesName,
			config.UserTimeUpdaterName,
		},
		Start:  config.start,
		Output: manifoldOutput,
	}
}

var (
	muxType           = reflect.TypeFor[*apiserverhttp.Mux]()
	authenticatorType = reflect.TypeFor[macaroon.LocalMacaroonAuthenticator]()
)

func manifoldOutput(in worker.Worker, out any) error {
	if w, ok := in.(*common.CleanupWorker); ok {
		in = w.Worker
	}
	w, ok := in.(*argsWorker)
	if !ok {
		return errors.Errorf("expected worker of type *argsWorker, got %T", in)
	}
	rv := reflect.ValueOf(out)
	if rt := rv.Type(); rt.Kind() == reflect.Ptr {
		elemType := rt.Elem()
		switch {
		case muxType.AssignableTo(elemType):
			rv.Elem().Set(reflect.ValueOf(w.cfg.mux))
			return nil
		case authenticatorType.AssignableTo(elemType):
			rv.Elem().Set(reflect.ValueOf(w.authenticator))
			return nil
		}
	}
	return errors.Errorf("unexpected output type %T", out)
}

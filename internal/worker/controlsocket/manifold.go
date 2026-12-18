// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package controlsocket

import (
	"context"
	"os"

	"github.com/juju/errors"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	"github.com/prometheus/client_golang/prometheus"

	coredependency "github.com/juju/juju/core/dependency"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	domainobjectstore "github.com/juju/juju/domain/objectstore"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/socketlistener"
	"github.com/juju/juju/internal/worker/common"
)

// ControllerObjectStoreService describes the subset of the object store service
// that is required by the controlsocket worker.
type ControllerObjectStoreService interface {
	// TransitionBackendToS3 sets the object store to use S3 with the provided
	// credentials. This is used to update the object store information when the
	// object store is set to use S3 as the backend.
	TransitionBackendToS3(ctx context.Context, credential domainobjectstore.S3Credentials) error
}

// ControllerServices is the narrow interface over the controller domain
// services consumed by the controlsocket manifold and worker.
type ControllerServices interface {
	// Access returns the access service used by the metrics-users
	// endpoints.
	Access() AccessService

	// Tracing returns the tracing service used by the tracing-config
	// endpoints.
	Tracing() TracingService

	// Logging returns the logging service used by the loki-endpoint
	// endpoint.
	Logging() LoggingService

	// ControllerSSH returns the SSH server service used by the
	// ssh-server-port endpoint.
	ControllerSSH() SSHServerService

	// Controller returns the controller info service used by the
	// controller-bootstrap-info endpoint.
	Controller() ControllerInfoService

	// ControllerNode returns the controller node service used by the
	// controller-node-admission endpoint.
	ControllerNode() ControllerNodeService
}

// ModelServices is the narrow interface over the controller model's
// domain services consumed by the controlsocket manifold.
type ModelServices interface {
	// AgentPassword returns the agent password service used by the
	// controller-node-admission endpoint.
	AgentPassword() AgentPasswordService
}

// GetControllerDomainServicesFunc is a function that retrieves the
// controller domain services from the dependency getter.
type GetControllerDomainServicesFunc func(dependency.Getter, string) (ControllerServices, error)

// GetModelServicesFunc is a function that retrieves the controller model's
// domain services from the dependency getter.
type GetModelServicesFunc func(ctx context.Context, getter dependency.Getter, name string, controllerModelUUID model.UUID) (ModelServices, error)

// GetControllerObjectStoreServiceFunc is a function that retrieves the
// controller object store service from the dependency getter.
type GetControllerObjectStoreServiceFunc func(dependency.Getter, string) (ControllerObjectStoreService, error)

// ManifoldConfig describes the dependencies required by the controlsocket worker.
type ManifoldConfig struct {
	DomainServicesName      string
	ObjectStoreServicesName string

	Logger            logger.Logger
	NewWorker         func(Config) (worker.Worker, error)
	NewSocketListener func(socketlistener.Config) (SocketListener, error)
	SocketName        string
	// SocketFileMode is the file mode to apply to the created Unix socket.
	// A zero value means the default 0700 (owner-only) is used.
	SocketFileMode os.FileMode

	GetControllerDomainServices     GetControllerDomainServicesFunc
	GetModelServices                GetModelServicesFunc
	GetControllerObjectStoreService GetControllerObjectStoreServiceFunc
	PrometheusRegisterer            prometheus.Registerer
	NewMetricsCollector             func() *Collector
}

// Manifold returns a Manifold that encapsulates the controlsocket worker.
func Manifold(config ManifoldConfig) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{
			config.DomainServicesName,
			config.ObjectStoreServicesName,
		},
		Start: config.start,
	}
}

// Validate is called by start to check for bad configuration.
func (cfg ManifoldConfig) Validate() error {
	if cfg.DomainServicesName == "" {
		return errors.NotValidf("empty DomainServicesName")
	}
	if cfg.ObjectStoreServicesName == "" {
		return errors.NotValidf("empty ObjectStoreServicesName")
	}
	if cfg.Logger == nil {
		return errors.NotValidf("nil Logger")
	}
	if cfg.NewWorker == nil {
		return errors.NotValidf("nil NewWorker func")
	}
	if cfg.NewSocketListener == nil {
		return errors.NotValidf("nil NewSocketListener func")
	}
	if cfg.SocketName == "" {
		return errors.NotValidf("empty SocketName")
	}
	if cfg.GetControllerDomainServices == nil {
		return errors.NotValidf("nil GetControllerDomainServices func")
	}
	if cfg.GetModelServices == nil {
		return errors.NotValidf("nil GetModelServices func")
	}
	if cfg.GetControllerObjectStoreService == nil {
		return errors.NotValidf("nil GetControllerObjectStoreService func")
	}
	if cfg.PrometheusRegisterer == nil {
		return errors.NotValidf("nil PrometheusRegisterer")
	}
	if cfg.NewMetricsCollector == nil {
		return errors.NotValidf("nil NewMetricsCollector")
	}
	return nil
}

// start is a StartFunc for a Worker manifold.
func (cfg ManifoldConfig) start(ctx context.Context, getter dependency.Getter) (_ worker.Worker, err error) {
	if err = cfg.Validate(); err != nil {
		return nil, errors.Trace(err)
	}

	controllerDomainServices, err := cfg.GetControllerDomainServices(getter, cfg.DomainServicesName)
	if err != nil {
		return nil, errors.Trace(err)
	}

	controllerObjectStoreService, err := cfg.GetControllerObjectStoreService(getter, cfg.ObjectStoreServicesName)
	if err != nil {
		return nil, errors.Trace(err)
	}

	controllerInfoService := controllerDomainServices.Controller()
	controllerNodeService := controllerDomainServices.ControllerNode()

	// The controller model UUID selects the model-scoped domain services
	// that own the controller-node credential hash.
	controllerModelUUID, err := controllerInfoService.ControllerModelUUID(ctx)
	if err != nil {
		return nil, errors.Trace(err)
	}

	modelServices, err := cfg.GetModelServices(ctx, getter, cfg.DomainServicesName, controllerModelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}
	agentPasswordService := modelServices.AgentPassword()

	metricsCollector := cfg.NewMetricsCollector()
	if err := cfg.PrometheusRegisterer.Register(metricsCollector); err != nil {
		return nil, errors.Trace(err)
	}

	var w worker.Worker
	w, err = cfg.NewWorker(Config{
		AccessService:         controllerDomainServices.Access(),
		TracingService:        controllerDomainServices.Tracing(),
		LoggingService:        controllerDomainServices.Logging(),
		ObjectStoreService:    controllerObjectStoreService,
		SSHServerService:      controllerDomainServices.ControllerSSH(),
		ControllerInfoService: controllerInfoService,
		ControllerNodeService: controllerNodeService,
		AgentPasswordService:  agentPasswordService,
		Logger:                cfg.Logger,
		SocketName:            cfg.SocketName,
		SocketFileMode:        cfg.SocketFileMode,
		NewSocketListener:     cfg.NewSocketListener,
		ControllerModelUUID:   controllerModelUUID,
		MetricsCollector:      metricsCollector,
	})
	if err != nil {
		cfg.PrometheusRegisterer.Unregister(metricsCollector)
		return nil, errors.Trace(err)
	}
	return common.NewCleanupWorker(w, func() {
		cfg.PrometheusRegisterer.Unregister(metricsCollector)
	}), nil
}

// SocketListener describes a worker that listens on a unix socket.
type SocketListener interface {
	worker.Worker
}

// NewSocketListener is a function that creates a new socket listener.
func NewSocketListener(config socketlistener.Config) (SocketListener, error) {
	return socketlistener.NewSocketListener(config)
}

// GetControllerDomainServices retrieves the controller domain services from
// the dependency getter, narrowed to the services this package consumes.
func GetControllerDomainServices(getter dependency.Getter, name string) (ControllerServices, error) {
	return coredependency.GetDependencyByName(getter, name, func(s services.ControllerDomainServices) ControllerServices {
		return controllerServices{
			accessService:         s.Access(),
			tracingService:        s.Tracing(),
			loggingService:        s.Logging(),
			sshServerService:      s.ControllerSSH(),
			controllerInfoService: s.Controller(),
			controllerNodeService: s.ControllerNode(),
		}
	})
}

// controllerServices adapts the controller domain services to the narrow
// ControllerServices interface consumed by this package.
type controllerServices struct {
	accessService         AccessService
	tracingService        TracingService
	loggingService        LoggingService
	sshServerService      SSHServerService
	controllerInfoService ControllerInfoService
	controllerNodeService ControllerNodeService
}

// Access returns the access service.
func (s controllerServices) Access() AccessService {
	return s.accessService
}

// Tracing returns the tracing service.
func (s controllerServices) Tracing() TracingService {
	return s.tracingService
}

// Logging returns the logging service.
func (s controllerServices) Logging() LoggingService {
	return s.loggingService
}

// ControllerSSH returns the SSH server service.
func (s controllerServices) ControllerSSH() SSHServerService {
	return s.sshServerService
}

// Controller returns the controller info service.
func (s controllerServices) Controller() ControllerInfoService {
	return s.controllerInfoService
}

// ControllerNode returns the controller node service.
func (s controllerServices) ControllerNode() ControllerNodeService {
	return s.controllerNodeService
}

// GetModelServices retrieves the controller model's domain services from
// the dependency getter, narrowed to the agent password service consumed
// by this package. The controller model UUID selects the model-scoped
// services that own the controller-node credential hash.
func GetModelServices(ctx context.Context, getter dependency.Getter, name string, controllerModelUUID model.UUID) (ModelServices, error) {
	domainServicesGetter, err := coredependency.GetDependencyByName(getter, name, func(s services.DomainServicesGetter) services.DomainServicesGetter {
		return s
	})
	if err != nil {
		return nil, errors.Trace(err)
	}
	modelServices, err := domainServicesGetter.ServicesForModel(ctx, controllerModelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return modelDomainServices{
		agentPasswordService: modelServices.AgentPassword(),
	}, nil
}

// modelDomainServices adapts the controller model's domain services to the
// narrow ModelServices interface consumed by this package.
type modelDomainServices struct {
	agentPasswordService AgentPasswordService
}

// AgentPassword returns the agent password service.
func (s modelDomainServices) AgentPassword() AgentPasswordService {
	return s.agentPasswordService
}

// GetControllerObjectStoreService retrieves the controller object store service
// from the dependency getter.
func GetControllerObjectStoreService(getter dependency.Getter, name string) (ControllerObjectStoreService, error) {
	var services services.ControllerObjectStoreServices
	if err := getter.Get(name, &services); err != nil {
		return nil, errors.Trace(err)
	}
	return services.AgentObjectStore(), nil
}

// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

//go:build linux

package controlsocket

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"

	"github.com/juju/juju/controller"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/user"
	usererrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/service"
	domaincontroller "github.com/juju/juju/domain/controller"
	"github.com/juju/juju/domain/logging"
	domainobjectstore "github.com/juju/juju/domain/objectstore"
	tracingservice "github.com/juju/juju/domain/tracing/service"
	"github.com/juju/juju/internal/auth"
	internalerrors "github.com/juju/juju/internal/errors"
	internalpassword "github.com/juju/juju/internal/password"
	"github.com/juju/juju/internal/socketlistener"
)

const (
	// jujuMetricsUserPrefix defines the "namespace" in which this worker is
	// allowed to create/remove users.
	jujuMetricsUserPrefix = "juju-metrics-"

	// userCreator is the listed "creator" of metrics users in state.
	// This user CANNOT be a local user (it must have a domain), otherwise the
	// model addUser code will complain about the user not existing.
	userCreator = "juju-metrics"

	// maxPayloadBytes is the maximum size of any payload.
	maxPayloadBytes = 1 << 20 // 1MiB
)

// AccessService is the interface for the access service.
type AccessService interface {
	// AddUser will add a new user to the database and return the UUID of the
	// user if successful. If no password is set in the incoming argument,
	// the user will be added with an activation key.
	// The following error types are possible from this function:
	//   - usererrors.UserNameNotValid: When the username supplied is not valid.
	//   - usererrors.AlreadyExists: If a user with the supplied name already exists.
	//   - usererrors.CreatorUUIDNotFound: If a creator has been supplied for the user
	//     and the creator does not exist.
	//   - auth.ErrPasswordNotValid: If the password supplied is not valid.
	AddUser(ctx context.Context, arg service.AddUserArg) (user.UUID, []byte, error)

	// GetUserByName will find and return the user associated with name. If there is no
	// user for the user name then an error that satisfies usererrors.NotFound will
	// be returned. If supplied with an invalid user name then an error that satisfies
	// usererrors.UserNameNotValid will be returned.
	//
	// GetUserByName will not return users that have been previously removed.
	GetUserByName(ctx context.Context, name user.Name) (user.User, error)

	// GetUserByAuth will find and return the user with UUID. If there is no
	// user for the name and password, then an error that satisfies
	// usererrors.NotFound will be returned. If supplied with an invalid user name
	// then an error that satisfies usererrors.UserNameNotValid will be returned.
	// It will not return users that have been previously removed.
	GetUserByAuth(ctx context.Context, name user.Name, password auth.Password) (user.User, error)

	// RemoveUser marks the user as removed and removes any credentials or
	// activation codes for the current users. Once a user is removed they are no
	// longer usable in Juju and should never be un removed.
	// The following error types are possible from this function:
	// - usererrors.UserNameNotValid: When the username supplied is not valid.
	// - usererrors.NotFound: If no user by the given UUID exists.
	RemoveUser(ctx context.Context, name user.Name) error

	// ReadUserAccessLevelForTarget returns the user access level for the
	// given user on the given target. A NotValid error is returned if the
	// subject (user) string is empty, or the target is not valid. Any errors
	// from the state layer are passed through.
	// If the access level of a user cannot be found then
	// [accesserrors.AccessNotFound] is returned.
	ReadUserAccessLevelForTarget(ctx context.Context, subject user.Name, target permission.ID) (permission.Access, error)
}

// PermissionService is the interface for the permission service.
type PermissionService interface {
	// AddUserPermission adds a user to the model with the given access.
	// If the user already has the given access, this is a no-op.
	AddUserPermission(ctx context.Context, username user.Name, access permission.Access) error
}

// TracingService is the interface for the tracing service.
type TracingService interface {
	// SetCharmTracingConfig sets the charm tracing configuration to the provided values.
	SetCharmTracingConfig(ctx context.Context, config tracingservice.CharmTracingConfig) error

	// SetWorkloadTracingConfig sets the workload tracing configuration to the
	// provided values.
	SetWorkloadTracingConfig(ctx context.Context, config tracingservice.WorkloadTracingConfig) error
}

// LoggingService is the interface for the logging service.
type LoggingService interface {
	// SetLokiConfig sets the Loki push API endpoint and CA certificate.
	SetLokiConfig(ctx context.Context, config logging.LokiConfig) error

	// DeleteLokiConfig removes the configured Loki push API config.
	DeleteLokiConfig(ctx context.Context) error
}

// SSHServerService is the interface for managing the controller SSH server
// configuration.
type SSHServerService interface {
	// SetSSHServerPort sets the port the controller SSH jump server listens on.
	// An error satisfying [coreerrors.NotValid] is returned if the port is not
	// a valid TCP port.
	SetSSHServerPort(ctx context.Context, port int) error
}

// ControllerInfoService is the interface for the controller domain
// service reads consumed by this package. The manifold resolves the
// controller model UUID through it; the bootstrap-info endpoint assembles
// its response through it.
type ControllerInfoService interface {
	// GetControllerInfo returns the controller identity and CA certificate,
	// along with client-selected API addresses that this package must not
	// export.
	GetControllerInfo(ctx context.Context) (domaincontroller.ControllerInfo, error)

	// GetControllerAgentInfo returns the controller agent information
	// holding the API port and the shared controller TLS keys.
	GetControllerAgentInfo(ctx context.Context) (controller.ControllerAgentInfo, error)

	// ControllerModelUUID returns the UUID of the controller model.
	ControllerModelUUID(ctx context.Context) (model.UUID, error)
}

// ControllerNodeService is the interface for the controller node service
// methods consumed by the controller-node-admission endpoint.
type ControllerNodeService interface {
	// AddDqliteNodeID ensures a controller node exists for the supplied ID.
	// It is idempotent for an alive node and rejects a dead or dying node.
	AddDqliteNodeID(ctx context.Context, controllerID string) error
}

// AgentPasswordService is the interface for the agent password service
// methods consumed by the controller-node-admission endpoint. The
// replacing password setter is deliberately excluded: admission never
// replaces an existing controller-node password hash.
type AgentPasswordService interface {
	// SetControllerNodePasswordIfAbsent sets the password hash for the
	// given controller node only if it does not already have one. It
	// returns true when the hash was set.
	SetControllerNodePasswordIfAbsent(ctx context.Context, id string, password string) (bool, error)

	// MatchesControllerNodePasswordHash reports whether the password
	// matches the password hash stored for the controller node.
	MatchesControllerNodePasswordHash(ctx context.Context, id, password string) (bool, error)
}

// Config represents configuration for the controlsocket worker.
type Config struct {
	// AccessService is the user access service for the model.
	AccessService AccessService
	// TracingService is the tracing service for the model.
	TracingService TracingService
	// LoggingService is the logging service for the controller.
	LoggingService LoggingService
	// ObjectStoreService is the object store service for the controller.
	ObjectStoreService ControllerObjectStoreService
	// SSHServerService is the SSH server service, used to persist the SSH
	// server port pushed by the controller charm.
	SSHServerService SSHServerService
	// ControllerInfoService is the controller domain service used to
	// assemble the bootstrap info export.
	ControllerInfoService ControllerInfoService
	// ControllerNodeService is the controller node service used to ensure
	// a controller node exists during admission.
	ControllerNodeService ControllerNodeService
	// AgentPasswordService is the controller model's agent password
	// service used for the immutable controller-node credential hash.
	AgentPasswordService AgentPasswordService
	// SocketName is the socket file descriptor.
	SocketName string
	// SocketFileMode is the file mode to apply to the created Unix socket.
	// A zero value means the default 0700 (owner-only) is used.
	SocketFileMode os.FileMode
	// NewSocketListener is the function that creates a new socket listener.
	NewSocketListener func(socketlistener.Config) (SocketListener, error)
	// Logger is the logger used by the worker.
	Logger logger.Logger
	// ControllerModelUUID is the uuid of the controller model.
	ControllerModelUUID model.UUID
	// MetricsCollector is the collector used by the worker to record request
	// metrics.
	MetricsCollector *Collector
}

// Validate returns an error if config cannot drive the Worker.
func (config Config) Validate() error {
	if config.AccessService == nil {
		return internalerrors.New("nil AccessService").Add(coreerrors.NotValid)
	}
	if config.ObjectStoreService == nil {
		return internalerrors.New("nil ObjectStoreService").Add(coreerrors.NotValid)
	}
	if config.SSHServerService == nil {
		return internalerrors.New("nil SSHServerService").Add(coreerrors.NotValid)
	}
	if config.ControllerInfoService == nil {
		return internalerrors.New("nil ControllerInfoService").Add(coreerrors.NotValid)
	}
	if config.ControllerNodeService == nil {
		return internalerrors.New("nil ControllerNodeService").Add(coreerrors.NotValid)
	}
	if config.AgentPasswordService == nil {
		return internalerrors.New("nil AgentPasswordService").Add(coreerrors.NotValid)
	}
	if config.ControllerModelUUID == "" {
		return internalerrors.New("empty ControllerModelUUID").Add(coreerrors.NotValid)
	}
	if config.SocketName == "" {
		return internalerrors.New("empty SocketName").Add(coreerrors.NotValid)
	}
	if config.NewSocketListener == nil {
		return internalerrors.New("nil NewSocketListener func").Add(coreerrors.NotValid)
	}
	if config.Logger == nil {
		return internalerrors.New("nil Logger").Add(coreerrors.NotValid)
	}
	if config.MetricsCollector == nil {
		return internalerrors.New("nil MetricsCollector").Add(coreerrors.NotValid)
	}
	return nil
}

// Worker is a controlsocket worker.
type Worker struct {
	catacomb catacomb.Catacomb

	accessService         AccessService
	tracingService        TracingService
	loggingService        LoggingService
	objectStoreService    ControllerObjectStoreService
	sshServerService      SSHServerService
	controllerInfoService ControllerInfoService
	controllerNodeService ControllerNodeService
	agentPasswordService  AgentPasswordService

	controllerModelUUID model.UUID
	userCreatorName     user.Name

	logger  logger.Logger
	metrics *Collector
}

// NewWorker returns a controlsocket worker with the given config.
func NewWorker(config Config) (worker.Worker, error) {
	if err := config.Validate(); err != nil {
		return nil, internalerrors.Capture(err)
	}

	userCreatorName, err := user.NewName(userCreator)
	if err != nil {
		return nil, internalerrors.Errorf("invalid user creator name %q: %w", userCreator, err)
	}

	w := &Worker{
		accessService:         config.AccessService,
		tracingService:        config.TracingService,
		loggingService:        config.LoggingService,
		objectStoreService:    config.ObjectStoreService,
		sshServerService:      config.SSHServerService,
		controllerInfoService: config.ControllerInfoService,
		controllerNodeService: config.ControllerNodeService,
		agentPasswordService:  config.AgentPasswordService,
		controllerModelUUID:   config.ControllerModelUUID,
		userCreatorName:       userCreatorName,

		logger:  config.Logger,
		metrics: config.MetricsCollector,
	}

	sl, err := config.NewSocketListener(socketlistener.Config{
		Logger:           config.Logger,
		SocketName:       config.SocketName,
		RegisterHandlers: w.registerHandlers,
		ShutdownTimeout:  500 * time.Millisecond,
		SocketFileMode:   config.SocketFileMode,
	})
	if err != nil {
		return nil, internalerrors.Errorf("control socket listener: %w", err)
	}

	err = catacomb.Invoke(catacomb.Plan{
		Name: "control-socket",
		Site: &w.catacomb,
		Work: w.loop,
		Init: []worker.Worker{sl},
	})
	if err != nil {
		return nil, internalerrors.Capture(err)
	}
	return w, nil
}

// Kill stops the worker.
func (w *Worker) Kill() {
	w.catacomb.Kill(nil)
}

// Wait waits for the worker to stop and returns any error that caused it to
// stop.
func (w *Worker) Wait() error {
	return w.catacomb.Wait()
}

func (w *Worker) loop() error {
	<-w.catacomb.Dying()
	return w.catacomb.ErrDying()
}

func (w *Worker) registerHandlers(r *mux.Router) {
	// metrics-users endpoint for managing users that can access metrics. This
	// is a POST endpoint that accepts a JSON body with the following format:
	//
	// {
	//   "username": <string>,
	//   "password": <string>,
	// }
	//
	// The username must have the prefix "juju-metrics-", and the worker will
	// create a user with read access to the controller model. If a user with
	// the given name already exists, it will be reused if it has the expected
	// permissions and was created by this worker, and otherwise an error will
	// be returned.
	//
	// A user created by this endpoint can be removed by sending a DELETE
	// request to the /metrics-users/{username} endpoint.
	r.Handle("/metrics-users", w.withMetrics("/metrics-users", w.handleJSONPost(w.handleAddMetricsUser))).
		Methods(http.MethodPost)
	r.Handle("/metrics-users/{username}", w.withMetrics("/metrics-users/{username}", http.HandlerFunc(w.handleRemoveMetricsUser))).
		Methods(http.MethodDelete)

	// charm-tracing-config endpoint for managing charm tracing configuration.
	// This is a POST endpoint that accepts a JSON body with the following
	// format:
	//
	// {
	//   "http_endpoint": <string>,
	//   "grpc_endpoint": <string>,
	//   "ca_cert": <string>,
	// }
	//
	// The worker will update the charm tracing configuration with the provided
	// values. Any field that are omitted or empty will be removed from the
	// charm tracing configuration.
	r.Handle("/charm-tracing-config", w.withMetrics("/charm-tracing-config", w.handleJSONPost(w.handleSetCharmTracingConfig))).
		Methods(http.MethodPost)

	// workload-tracing-config endpoint for managing workload tracing
	// configuration. This is a POST endpoint that accepts a JSON body with the
	// following format:
	//
	// {
	//   "http_endpoint": <string>,
	//   "grpc_endpoint": <string>,
	//   "ca_cert": <string>,
	//   "stack_traces": <bool>,
	//   "sample_ratio": <float>,
	//   "tail_sampling_threshold": <string>,
	//   "insecure_skip_verify": <bool>,
	// }
	//
	// The worker will update the workload tracing configuration with the
	// provided values. Any field that are omitted or empty will be removed from
	// the workload tracing configuration.
	r.Handle("/workload-tracing-config", w.withMetrics("/workload-tracing-config", w.handleJSONPost(w.handleSetWorkloadTracingConfig))).
		Methods(http.MethodPost)

	// s3-config endpoint for managing the object store configuration when S3
	// is used as the backend. This is a POST endpoint that accepts a JSON body
	// with the following format:
	//
	// {
	//   "bucket": <string>,
	//   "region": <string>,
	//   "endpoint": <string>,
	//   "access_key": <string>,
	//   "secret_key": <string>,
	// }
	//
	// The worker will update the object store configuration with the provided
	// S3 configuration.
	r.Handle("/s3-config", w.withMetrics("/s3-config", w.handleJSONPost(w.handleSetS3Config))).
		Methods(http.MethodPost)
	r.Handle("/s3-config", w.withMetrics("/s3-config", http.HandlerFunc(w.handleRemoveS3Config))).
		Methods(http.MethodDelete)

	// loki-endpoint endpoint for managing the Loki push API endpoint. This
	// is a POST endpoint that accepts a JSON body with the following format:
	//
	// {
	//   "url": <string>,
	// }
	//
	// The worker will persist the Loki endpoint in the controller database
	// so it can be distributed to agents for direct log shipping.
	r.Handle("/loki-endpoint", w.withMetrics("/loki-endpoint", w.handleJSONPost(w.handleSetLokiEndpoint))).
		Methods(http.MethodPost)
	r.Handle("/loki-endpoint", w.withMetrics("/loki-endpoint", http.HandlerFunc(w.handleRemoveLokiEndpoint))).
		Methods(http.MethodDelete)

	// ssh-server-port endpoint for updating the controller's embedded SSH
	// jump server port. This is a POST endpoint that accepts a JSON body with
	// the following format:
	//
	// {
	//   "port": <int>,
	// }
	//
	// The worker persists the port to the SSH domain; the sshserver worker
	// watches it and restarts the server on the new port.
	r.Handle("/ssh-server-port", w.withMetrics("/ssh-server-port", w.handleJSONPost(w.handleSetSSHServerPort))).
		Methods(http.MethodPost)

	// controller-bootstrap-info endpoint for exporting the bootstrap info
	// a joining controller needs, assembled from authoritative controller
	// state. This is a GET endpoint with no request body; the response
	// contains private TLS keys, so neither the response nor any
	// diagnostic is ever logged. It deliberately excludes bootstrap
	// parameters, local paths, Dqlite bind addresses, the system
	// identity, API address lists, and every controller-node credential.
	r.Handle("/controller-bootstrap-info", w.withMetrics("/controller-bootstrap-info", http.HandlerFunc(w.handleGetControllerBootstrapInfo))).
		Methods(http.MethodGet)

	// controller-node-admission endpoint for the secret-first,
	// immutable-credential admission of a controller node. This is a POST
	// endpoint that accepts a JSON body with the following format:
	//
	// {
	//   "controller_id": <string>,
	//   "controller_node_password": <string>,
	// }
	//
	// The worker ensures the controller node exists, sets its password
	// hash only if it has none, and requires an existing hash to match
	// the supplied credential. An existing hash is never replaced, and
	// the password never appears in logs, errors, or responses.
	r.Handle("/controller-node-admission", w.withMetrics("/controller-node-admission", w.handleJSONPost(w.handleControllerNodeAdmission))).
		Methods(http.MethodPost)
}

func (w *Worker) withMetrics(endpoint string, handler http.Handler) http.Handler {
	return loggingMiddleware(metricsMiddleware(handler, w.metrics, endpoint), w.logger)
}

type addMetricsUserBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (w *Worker) handleAddMetricsUser(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody addMetricsUserBody
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	code, err := w.addMetricsUser(ctx, parsedBody.Username, parsedBody.Password)
	if err != nil {
		w.writeErrorResponse(ctx, resp, code, err)
		return
	}

	w.writeResponse(ctx, resp, code, infof("created user %q", parsedBody.Username))
}

func (w *Worker) addMetricsUser(ctx context.Context, username string, rawPassword string) (int, error) {
	validatedName, err := validateMetricsUsername(username)
	if err != nil {
		return http.StatusBadRequest, err
	}

	creatorUser, err := w.accessService.GetUserByName(ctx, w.userCreatorName)
	if err != nil {
		return http.StatusInternalServerError,
			internalerrors.Errorf("retrieving creator user %q: %w", userCreator, err)
	}

	controllerModelID := permission.ID{
		ObjectType: permission.Model,
		Key:        w.controllerModelUUID.String(),
	}

	addPassword := auth.NewPassword(rawPassword)
	_, _, err = w.accessService.AddUser(ctx, service.AddUserArg{
		Name:        validatedName,
		DisplayName: validatedName.Name(),
		Password:    &addPassword,
		CreatorUUID: creatorUser.UUID,
		Permission: permission.AccessSpec{
			Target: controllerModelID,
			Access: permission.ReadAccess,
		},
	})
	if internalerrors.Is(err, usererrors.UserAlreadyExists) {
		// Retrieve existing user. A fresh auth.Password must be constructed
		// because AddUser hashes and destroys the password passed to it.
		authPassword := auth.NewPassword(rawPassword)
		user, err := w.accessService.GetUserByAuth(ctx, validatedName, authPassword)
		if err != nil {
			return http.StatusInternalServerError,
				internalerrors.Errorf("retrieving existing user %q: %w", username, err)
		}

		// We want this operation to be idempotent, but at the same time, this
		// worker shouldn't mess with users that have not been created by it.
		// So ensure the user is identical to what we would have created, and
		// otherwise error.
		if user.Disabled {
			return http.StatusForbidden, internalerrors.Errorf("user %q is disabled", user.Name).
				Add(coreerrors.Forbidden)
		}
		if user.CreatorName != w.userCreatorName {
			return http.StatusConflict, internalerrors.Errorf("user %q (created by %q)", user.Name, user.CreatorName).
				Add(coreerrors.AlreadyExists)
		}

		accessLevel, err := w.accessService.ReadUserAccessLevelForTarget(ctx, validatedName, controllerModelID)
		if err != nil {
			return http.StatusInternalServerError,
				internalerrors.Errorf("retrieving existing user %q: %w", username, err)
		} else if accessLevel != permission.ReadAccess {
			return http.StatusNotFound, fmt.Errorf(
				"unexpected permission for user %q, expected %q, got %q",
				user.Name, permission.ReadAccess, accessLevel,
			)
		}
	} else if err != nil {
		return http.StatusInternalServerError, internalerrors.Errorf("creating user %q: %w", username, err)
	}
	return http.StatusOK, nil
}

func (w *Worker) handleRemoveMetricsUser(resp http.ResponseWriter, req *http.Request) {
	username := mux.Vars(req)["username"]
	code, err := w.removeMetricsUser(req.Context(), username)
	if err != nil {
		w.writeResponse(req.Context(), resp, code, errorf("%v", err))
		return
	}

	w.writeResponse(req.Context(), resp, code, infof("deleted user %q", username))
}

func (w *Worker) removeMetricsUser(ctx context.Context, username string) (int, error) {
	validatedName, err := validateMetricsUsername(username)
	if err != nil {
		return http.StatusBadRequest, err
	}

	// We shouldn't mess with users that weren't created by us.
	user, err := w.accessService.GetUserByName(ctx, validatedName)
	if internalerrors.Is(err, usererrors.UserNotFound) {
		// succeed as no-op
		return http.StatusOK, nil
	} else if err != nil {
		return http.StatusInternalServerError, err
	}
	if user.CreatorName != w.userCreatorName {
		return http.StatusForbidden, internalerrors.Errorf("cannot remove user %q created by %q", user.Name, user.CreatorName).
			Add(coreerrors.Forbidden)
	}

	err = w.accessService.RemoveUser(ctx, validatedName)
	// Any "not found" errors should have been caught above, so fail here.
	if err != nil {
		return http.StatusInternalServerError, err
	}

	return http.StatusOK, nil
}

type setCharmTracingConfig struct {
	HTTPEndpoint string `json:"http_endpoint"`
	GRPCEndpoint string `json:"grpc_endpoint"`
	CACert       string `json:"ca_cert"`
}

func (w *Worker) handleSetCharmTracingConfig(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody setCharmTracingConfig
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	err := w.tracingService.SetCharmTracingConfig(ctx, tracingservice.CharmTracingConfig{
		HTTPEndpoint:  parsedBody.HTTPEndpoint,
		GRPCEndpoint:  parsedBody.GRPCEndpoint,
		CACertificate: parsedBody.CACert,
	})
	if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, err)
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, "updated charm tracing config")
}

type setWorkloadTracingConfig struct {
	HTTPEndpoint                       string   `json:"http_endpoint"`
	GRPCEndpoint                       string   `json:"grpc_endpoint"`
	CACert                             string   `json:"ca_cert"`
	InsecureSkipVerify                 *bool    `json:"insecure_skip_verify"`
	OpenTelemetryStackTraces           *bool    `json:"stack_traces"`
	OpenTelemetrySampleRatio           *float64 `json:"sample_ratio"`
	OpenTelemetryTailSamplingThreshold *string  `json:"tail_sampling_threshold"`
}

func (w *Worker) handleSetWorkloadTracingConfig(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody setWorkloadTracingConfig
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	err := w.tracingService.SetWorkloadTracingConfig(ctx, tracingservice.WorkloadTracingConfig{
		HTTPEndpoint:                       parsedBody.HTTPEndpoint,
		GRPCEndpoint:                       parsedBody.GRPCEndpoint,
		CACertificate:                      parsedBody.CACert,
		InsecureSkipVerify:                 parsedBody.InsecureSkipVerify,
		OpenTelemetryStackTraces:           parsedBody.OpenTelemetryStackTraces,
		OpenTelemetrySampleRatio:           parsedBody.OpenTelemetrySampleRatio,
		OpenTelemetryTailSamplingThreshold: parsedBody.OpenTelemetryTailSamplingThreshold,
	})
	if internalerrors.Is(err, coreerrors.NotValid) {
		w.writeErrorResponse(ctx, resp, http.StatusBadRequest, internalerrors.Errorf("invalid workload tracing config: %w", err))
		return
	}
	if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, err)
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, "updated workload tracing config")
}

type s3ConfigRequest struct {
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Endpoint  string `json:"endpoint"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
}

func (w *Worker) handleSetS3Config(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody s3ConfigRequest
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	if err := w.objectStoreService.TransitionBackendToS3(ctx, domainobjectstore.S3Credentials{
		Bucket:    parsedBody.Bucket,
		Region:    parsedBody.Region,
		Endpoint:  parsedBody.Endpoint,
		AccessKey: parsedBody.AccessKey,
		SecretKey: parsedBody.SecretKey,
	}); internalerrors.Is(err, coreerrors.NotValid) {
		w.writeErrorResponse(ctx, resp, http.StatusBadRequest, internalerrors.Errorf("invalid S3 config: %w", err))
		return
	} else if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, internalerrors.Errorf("saving S3 config: %w", err))
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, infof("updated S3 config"))
}

func (w *Worker) handleRemoveS3Config(resp http.ResponseWriter, req *http.Request) {
	// We currently don't allow you to move to another s3 provider. This will
	// be fixed in future requests.
	w.writeErrorResponse(req.Context(), resp, http.StatusNotImplemented,
		internalerrors.New("removing S3 config is not supported at this time"))
}

type lokiEndpointRequest struct {
	URL                string `json:"url"`
	CACertificate      string `json:"ca_cert"`
	InsecureSkipVerify *bool  `json:"insecure_skip_verify"`
	OrgID              string `json:"org_id"`
}

func (w *Worker) handleSetLokiEndpoint(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody lokiEndpointRequest
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	if err := w.loggingService.SetLokiConfig(ctx, logging.LokiConfig{
		Endpoint:           parsedBody.URL,
		CACertificate:      parsedBody.CACertificate,
		InsecureSkipVerify: parsedBody.InsecureSkipVerify,
		OrgID:              parsedBody.OrgID,
	}); internalerrors.Is(err, coreerrors.NotValid) {
		w.writeErrorResponse(ctx, resp, http.StatusBadRequest, internalerrors.Errorf("invalid loki endpoint: %w", err))
		return
	} else if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, internalerrors.Errorf("saving loki endpoint: %w", err))
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, infof("updated loki endpoint"))
}

func (w *Worker) handleRemoveLokiEndpoint(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	if err := w.loggingService.DeleteLokiConfig(ctx); err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, internalerrors.Errorf("removing loki endpoint: %w", err))
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, infof("removed loki endpoint"))
}

type sshServerPortRequest struct {
	Port int `json:"port"`
}

func (w *Worker) handleSetSSHServerPort(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody sshServerPortRequest
	if err := json.NewDecoder(req.Body).Decode(&parsedBody); err != nil {
		var maxBytesErr *http.MaxBytesError
		switch {
		case internalerrors.Is(err, io.EOF):
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.New("missing request body"))
		case internalerrors.As(err, &maxBytesErr):
			w.writeErrorResponse(ctx, resp, http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes))
		default:
			w.writeErrorResponse(ctx, resp, http.StatusBadRequest,
				internalerrors.Errorf("request body is not valid JSON: %w", err))
		}
		return
	}

	// Persist the port to the SSH server service, which validates it. The SSH
	// server worker watches this value and restarts the server on the new port.
	if err := w.sshServerService.SetSSHServerPort(ctx, parsedBody.Port); internalerrors.Is(err, coreerrors.NotValid) {
		w.writeErrorResponse(ctx, resp, http.StatusBadRequest, internalerrors.Errorf("invalid ssh server port: %w", err))
		return
	} else if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, internalerrors.Errorf("saving ssh server port: %w", err))
		return
	}

	w.writeResponse(ctx, resp, http.StatusOK, infof("updated ssh server port to %d", parsedBody.Port))
}

// controllerBootstrapInfo is the response of the
// /controller-bootstrap-info endpoint. It carries exactly the stable
// bootstrap info a joining controller needs; every field is private and
// must never be logged.
type controllerBootstrapInfo struct {
	ControllerUUID       string `json:"controller_uuid"`
	ControllerModelUUID  string `json:"controller_model_uuid"`
	APIPort              int    `json:"api_port"`
	CACert               string `json:"ca_cert"`
	CAPrivateKey         string `json:"ca_private_key"`
	ControllerCert       string `json:"controller_cert"`
	ControllerPrivateKey string `json:"controller_private_key"`
}

// handleGetControllerBootstrapInfo exports the stable bootstrap info from
// authoritative controller state.
func (w *Worker) handleGetControllerBootstrapInfo(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	info, err := w.createControllerBootstrapInfo(ctx)
	if err != nil {
		w.writeErrorResponse(ctx, resp, http.StatusInternalServerError, err)
		return
	}
	w.writeResponse(ctx, resp, http.StatusOK, info)
}

// createControllerBootstrapInfo assembles the stable bootstrap info from
// controller state. The controller model UUID is resolved once at
// worker start through the same controller info service
// (ControllerModelUUID) and is immutable for a controller. Controller state
// that is unavailable, incomplete, or invalid yields one generic
// operational failure; the underlying error is deliberately not wrapped so
// no private value can reach logs or the response.
func (w *Worker) createControllerBootstrapInfo(ctx context.Context) (controllerBootstrapInfo, error) {
	const unavailable = "controller bootstrap info is unavailable"

	controllerInfo, err := w.controllerInfoService.GetControllerInfo(ctx)
	if err != nil {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}
	agentInfo, err := w.controllerInfoService.GetControllerAgentInfo(ctx)
	if err != nil {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}

	result := controllerBootstrapInfo{
		ControllerUUID:       controllerInfo.UUID,
		ControllerModelUUID:  w.controllerModelUUID.String(),
		APIPort:              agentInfo.APIPort,
		CACert:               controllerInfo.CACert,
		CAPrivateKey:         agentInfo.CAPrivateKey,
		ControllerCert:       agentInfo.Cert,
		ControllerPrivateKey: agentInfo.PrivateKey,
	}
	if !names.IsValidController(result.ControllerUUID) {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}
	if err := w.controllerModelUUID.Validate(); err != nil {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}
	if result.APIPort < 1 || result.APIPort > 65535 {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}
	if result.CACert == "" || result.CAPrivateKey == "" ||
		result.ControllerCert == "" || result.ControllerPrivateKey == "" {
		return controllerBootstrapInfo{}, internalerrors.New(unavailable)
	}
	return result, nil
}

// controllerNodeAdmissionRequest is the request body of the
// /controller-node-admission endpoint. The password is supplied only over
// the local Unix socket and never appears in logs, errors, or responses.
type controllerNodeAdmissionRequest struct {
	ControllerID           string `json:"controller_id"`
	ControllerNodePassword string `json:"controller_node_password"`
}

// handleControllerNodeAdmission performs the secret-first,
// immutable-credential admission of a controller node.
func (w *Worker) handleControllerNodeAdmission(resp http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	var parsedBody controllerNodeAdmissionRequest
	if code, err := w.decodeAdmissionBody(req, &parsedBody); err != nil {
		w.writeErrorResponse(ctx, resp, code, err)
		return
	}

	code, err := w.admitControllerNode(ctx, parsedBody.ControllerID, parsedBody.ControllerNodePassword)
	if err != nil {
		w.writeErrorResponse(ctx, resp, code, err)
		return
	}
	w.writeResponse(ctx, resp, code, infof("admitted controller node %q", parsedBody.ControllerID))
}

// decodeAdmissionBody decodes the admission request body. It must be a
// single JSON object carrying exactly the supported fields; anything else
// is a client error with a static message that never echoes request text.
func (w *Worker) decodeAdmissionBody(req *http.Request, target *controllerNodeAdmissionRequest) (int, error) {
	decoder := json.NewDecoder(req.Body)
	decoder.DisallowUnknownFields()
	switch err := decoder.Decode(target); {
	case err == nil:
		// A second value (or trailing garbage) means the body is not a
		// single JSON object.
		if err := decoder.Decode(new(any)); !internalerrors.Is(err, io.EOF) {
			return http.StatusBadRequest,
				internalerrors.New("request body must be a single JSON object")
		}
	case internalerrors.Is(err, io.EOF):
		return http.StatusBadRequest, internalerrors.New("missing request body")
	default:
		var maxBytesErr *http.MaxBytesError
		if internalerrors.As(err, &maxBytesErr) {
			return http.StatusRequestEntityTooLarge,
				internalerrors.Errorf("request body must not exceed %d bytes", maxPayloadBytes)
		}
		return http.StatusBadRequest,
			internalerrors.New("request body is not a valid controller node admission request")
	}
	return http.StatusOK, nil
}

// admitControllerNode validates the admission input, then executes the
// fixed idempotent sequence: ensure the controller node exists, set its
// password hash only if it has none, and require any existing hash to
// match the supplied credential. The replacing password setter is never
// part of this package's service interface, so an existing hash can
// never be overwritten here. Errors name only the operation and the
// controller ID, never the credential.
func (w *Worker) admitControllerNode(ctx context.Context, controllerID, password string) (int, error) {
	// Validate both fields before any state is touched, so malformed
	// input cannot leave a partial controller-node row behind.
	if !names.IsValidControllerAgent(controllerID) {
		return http.StatusBadRequest, internalerrors.Errorf("invalid controller ID %q", controllerID).
			Add(coreerrors.BadRequest)
	}
	if len(password) < internalpassword.MinAgentPasswordLength {
		return http.StatusBadRequest,
			internalerrors.Errorf("controller node password must be at least %d bytes", internalpassword.MinAgentPasswordLength).
				Add(coreerrors.BadRequest)
	}

	if err := w.controllerNodeService.AddDqliteNodeID(ctx, controllerID); err != nil {
		return http.StatusInternalServerError,
			internalerrors.Errorf("ensuring controller node %q exists: %w", controllerID, err)
	}

	inserted, err := w.agentPasswordService.SetControllerNodePasswordIfAbsent(ctx, controllerID, password)
	if err != nil {
		return http.StatusInternalServerError,
			internalerrors.Errorf("setting controller node password for %q: %w", controllerID, err)
	}
	if inserted {
		return http.StatusOK, nil
	}

	// A hash already existed: the admission is a replay only when the
	// credential matches it. A different existing hash is a hard
	// conflict; it is never rotated here.
	matches, err := w.agentPasswordService.MatchesControllerNodePasswordHash(ctx, controllerID, password)
	if err != nil {
		return http.StatusInternalServerError,
			internalerrors.Errorf("verifying controller node password for %q: %w", controllerID, err)
	}
	if !matches {
		return http.StatusConflict,
			internalerrors.Errorf("controller node %q already has a different password", controllerID)
	}
	return http.StatusOK, nil
}

func (w *Worker) handleJSONPost(fn func(http.ResponseWriter, *http.Request)) http.Handler {
	errorWriter := errorResponseWriter(w.writeErrorResponse)

	return closeRequestBodyMiddleware(
		contentTypeMiddleware(
			contentLengthMiddleware(
				http.HandlerFunc(fn),
				errorWriter,
			),
			errorWriter,
		),
	)
}

func (w *Worker) writeErrorResponse(ctx context.Context, resp http.ResponseWriter, statusCode int, err error) {
	w.logger.Errorf(ctx, "failed to handle request: %v", err)

	w.writeResponse(ctx, resp, statusCode, errorf("%s", err.Error()))
}

func (w *Worker) writeResponse(ctx context.Context, resp http.ResponseWriter, statusCode int, body any) {
	resp.Header().Set("Content-Type", "application/json")

	message, err := json.Marshal(body)
	if err != nil {
		// The body may contain private values, so log the failure
		// without rendering the body itself.
		w.logger.Errorf(ctx, "error marshalling response body to JSON: %v", err)

		// Mark this as an "internal server error"
		statusCode = http.StatusInternalServerError
		// Just write an empty response
		message = []byte("{}")
	}

	resp.WriteHeader(statusCode)
	_, err = resp.Write(message)
	if err != nil {
		w.logger.Warningf(ctx, "error writing HTTP response: %v", err)
	}
}

// infof returns an informational response body that can be marshalled into
// JSON (in the case of a successful operation). It has the form
//
//	{"message": <provided info message>}
func infof(format string, args ...any) any {
	return struct {
		Message string `json:"message"`
	}{
		Message: fmt.Sprintf(format, args...),
	}
}

// errorf returns an error response body that can be marshalled into JSON (in
// the case of a failed operation). It has the form
//
//	{"error": <provided error message>}
func errorf(format string, args ...any) any {
	return struct {
		Error string `json:"error"`
	}{
		Error: fmt.Sprintf(format, args...),
	}
}

func validateMetricsUsername(username string) (user.Name, error) {
	if username == "" {
		return user.Name{}, internalerrors.Errorf("missing username").Add(coreerrors.BadRequest)
	}

	if !strings.HasPrefix(username, jujuMetricsUserPrefix) {
		return user.Name{}, internalerrors.Errorf("metrics username %q should have prefix %q", username, jujuMetricsUserPrefix).
			Add(coreerrors.BadRequest)
	}

	name, err := user.NewName(username)
	if err != nil {
		return user.Name{}, errors.Wrap(err, errors.BadRequest)
	}

	return name, nil
}

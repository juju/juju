// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"context"
	"crypto/tls"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/clock/testclock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"
	"github.com/prometheus/client_golang/prometheus"
	gliderssh "github.com/tailscale/gliderssh"

	"github.com/juju/juju/api"
	"github.com/juju/juju/apiserver"
	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/apiserver/authentication"
	jwtauth "github.com/juju/juju/apiserver/authentication/jwt"
	"github.com/juju/juju/apiserver/authentication/macaroon"
	"github.com/juju/juju/apiserver/observer"
	"github.com/juju/juju/apiserver/observer/fakeobserver"
	"github.com/juju/juju/apiserver/stateauthenticator"
	apitesting "github.com/juju/juju/apiserver/testing"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/auditlog"
	corebackups "github.com/juju/juju/core/backups"
	"github.com/juju/juju/core/changestream"
	corecredential "github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/flightrecorder"
	corelogger "github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/core/trace"
	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/core/virtualhostname"
	accessservice "github.com/juju/juju/domain/access/service"
	cloudstate "github.com/juju/juju/domain/cloud/state"
	"github.com/juju/juju/domain/controllernode"
	"github.com/juju/juju/domain/credential"
	credentialstate "github.com/juju/juju/domain/credential/state"
	servicefactorytesting "github.com/juju/juju/domain/services/testing"
	databasetesting "github.com/juju/juju/internal/database/testing"
	internallease "github.com/juju/juju/internal/lease"
	internallogger "github.com/juju/juju/internal/logger"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalobjectstore "github.com/juju/juju/internal/objectstore"
	objectstoretesting "github.com/juju/juju/internal/objectstore/testing"
	_ "github.com/juju/juju/internal/provider/dummy"
	"github.com/juju/juju/internal/services"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/internal/worker/lease"
	"github.com/juju/juju/internal/worker/watcherregistry"
)

const AdminSecret = "dummy-secret"

var (
	// AdminUser is the default admin user for a controller.
	AdminUser = names.NewUserTag("admin")
	AdminName = coreuser.NameFromTag(AdminUser)

	// DefaultCloudRegion is the default cloud region for a controller model.
	DefaultCloudRegion = "dummy-region"

	// DefaultCloud is the default cloud for a controller model.
	DefaultCloud = cloud.Cloud{
		Name:      "dummy",
		Type:      "dummy",
		AuthTypes: []cloud.AuthType{cloud.EmptyAuthType, cloud.AccessKeyAuthType, cloud.UserPassAuthType},
		Regions:   []cloud.Region{{Name: DefaultCloudRegion}},
	}

	// DefaultCredentialTag is the default credential for all models.
	DefaultCredentialTag = names.NewCloudCredentialTag("dummy/admin/default")

	// DefaultCredentialId is the default credential id for all models.
	DefaultCredentialId = corecredential.KeyFromTag(DefaultCredentialTag)
)

// ApiServerSuite is a text fixture which spins up an apiserver on top of a controller model.
type ApiServerSuite struct {
	servicefactorytesting.DomainServicesSuite

	apiInfo api.Info

	// apiConns are opened api.Connections to close on teardown
	apiConns []api.Connection

	baseURL    *url.URL
	httpServer *httptest.Server
	mux        *apiserverhttp.Mux

	// ControllerConfigAttrs can be set up before SetUpTest
	// is invoked. Any attributes set here will be added to
	// the suite's controller configuration.
	ControllerConfigAttrs map[string]any

	// ControllerModelConfigAttrs can be set up before SetUpTest
	// is invoked. Any attributes set here will be added to
	// the suite's controller model configuration.
	ControllerModelConfigAttrs map[string]any

	// These are exposed for the tests to use.
	Server            *apiserver.Server
	LeaseManager      *lease.Manager
	ObjectStoreGetter objectstore.ObjectStoreGetter
	Clock             testclock.AdvanceableClock

	// These attributes are set before SetUpTest to indicate we want to
	// set up the api server with real components instead of stubs.

	WithLeaseManager bool

	// These can be set prior to login being called.

	WithUpgrading      bool
	WithAuditLogConfig *auditlog.Config
	WithIntrospection  func(func(string, http.Handler))
	WithJWTTokenParser jwtauth.TokenParser

	// AdminUserUUID is the root user for the controller.
	AdminUserUUID coreuser.UUID

	// ControllerUUID is the unique identifier for the controller.
	ControllerUUID string

	objectStoresMutex sync.Mutex
	objectStores      []objectstore.ObjectStore
}

type noopRegisterer struct {
	prometheus.Registerer
}

func (noopRegisterer) Register(prometheus.Collector) error {
	return nil
}

func (noopRegisterer) Unregister(prometheus.Collector) bool {
	return true
}

func leaseManager(c *tc.C, controllerUUID string, db database.DBGetter, clock clock.Clock) (*lease.Manager, error) {
	logger := loggertesting.WrapCheckLog(c)
	return lease.NewManager(lease.ManagerConfig{
		SecretaryFinder:      internallease.NewSecretaryFinder(controllerUUID),
		Store:                lease.NewStore(db),
		Logger:               logger,
		Clock:                clock,
		MaxSleep:             time.Minute,
		EntityUUID:           controllerUUID,
		PrometheusRegisterer: noopRegisterer{},
		Tracer:               trace.NoopTracer{},
	})
}

func (s *ApiServerSuite) SetUpSuite(c *tc.C) {
	s.DomainServicesSuite.SetUpSuite(c)
	s.ControllerSuite.SetUpSuite(c)
}

func (s *ApiServerSuite) setupHttpServer(c *tc.C) {
	s.mux = apiserverhttp.NewMux()

	certPool, err := api.CreateCertPool(coretesting.CACert)
	c.Assert(err, tc.ErrorIsNil)
	tlsConfig := api.NewTLSConfig(certPool)
	tlsConfig.ServerName = "juju-apiserver"
	tlsConfig.Certificates = []tls.Certificate{*coretesting.ServerTLSCert}

	// Note that we can't listen on localhost here because
	// TestAPIServerCanListenOnBothIPv4AndIPv6 assumes
	// that we listen on IPv6 too, and listening on localhost does not do that.
	listener, err := net.Listen("tcp", ":0")
	c.Assert(err, tc.ErrorIsNil)
	s.httpServer = &httptest.Server{
		Listener: listener,
		Config:   &http.Server{Handler: s.mux},
		TLS:      tlsConfig,
	}
	s.httpServer.TLS = tlsConfig
	s.httpServer.StartTLS()

	baseURL, err := url.Parse(s.httpServer.URL)
	c.Assert(err, tc.ErrorIsNil)
	s.baseURL = baseURL
}

func (s *ApiServerSuite) setupControllerModel(c *tc.C, controllerCfg controller.Config) {
	var err error
	apiPort := s.httpServer.Listener.Addr().(*net.TCPAddr).Port
	controllerCfg[controller.APIPort] = apiPort

	modelAttrs := coretesting.Attrs{
		"name": "controller",
		"type": DefaultCloud.Type,
	}
	maps.Copy(modelAttrs, s.ControllerModelConfigAttrs)
	controllerModelCfg := coretesting.CustomModelConfig(c, modelAttrs)
	s.ControllerConfig = controllerCfg
	s.DomainServicesSuite.ControllerModelUUID = coremodel.UUID(controllerModelCfg.UUID())
	s.DomainServicesSuite.SetUpTest(c)

	// modelUUID param is not used so can pass in anything.
	domainServices := s.ControllerDomainServices(c)

	// Set the api host ports in state.
	address := network.SpaceAddress{MachineAddress: network.MachineAddress{
		Value: "localhost",
		Type:  network.AddressType("hostname"),
	}}
	apiAddrArgs := controllernode.SetAPIAddressArgs{
		APIPort: apiPort,
		Addresses: map[string]controllernode.APIAddressSet{
			"0": {
				Clients: network.SpaceAddresses{address},
				Agents:  network.SpaceAddresses{address},
				Peers:   network.SpaceAddresses{address},
			},
		},
	}
	controllerNodeService := domainServices.ControllerNode()
	err = controllerNodeService.SetAPIAddresses(c.Context(), apiAddrArgs)
	c.Assert(err, tc.ErrorIsNil)

	// Allow "dummy" cloud.
	err = InsertDummyCloudType(c.Context(), s.TxnRunner(), s.NoopTxnRunner())
	c.Assert(err, tc.ErrorIsNil)

	// Seed the test database with the controller cloud and credential etc.
	s.AdminUserUUID = s.DomainServicesSuite.AdminUserUUID
	SeedDatabase(c, s.TxnRunner(), domainServices, controllerCfg)
}

func (s *ApiServerSuite) setupAPIServer(c *tc.C, controllerCfg controller.Config) {
	cfg := DefaultServerConfig(c, s.Clock)
	cfg.Mux = s.mux
	cfg.DBGetter = stubDBGetter{db: stubWatchableDB{TxnRunner: s.TxnRunner()}}
	cfg.DomainServicesGetter = s.DomainServicesGetter(c, s.NoopObjectStore(c), s.NoopLeaseManager(c))
	cfg.ControllerConfigService = s.ControllerDomainServices(c).ControllerConfig()
	cfg.PublicDNSName = controllerCfg.AutocertDNSName()

	cfg.UpgradeComplete = func() bool {
		return !s.WithUpgrading
	}
	cfg.GetAuditConfig = func() auditlog.Config {
		if s.WithAuditLogConfig != nil {
			return *s.WithAuditLogConfig
		}
		return auditlog.Config{Enabled: false}
	}
	if s.WithIntrospection != nil {
		cfg.RegisterIntrospectionHandlers = s.WithIntrospection
	}
	if s.WithLeaseManager {
		leaseManager, err := leaseManager(c, coretesting.ControllerTag.Id(), databasetesting.SingularDBGetter(s.TxnRunner()), s.Clock)
		c.Assert(err, tc.ErrorIsNil)
		cfg.LeaseManager = leaseManager
		s.LeaseManager = leaseManager
	}

	cfg.ObjectStoreGetter = &stubObjectStoreGetter{
		suite:                     s,
		rootDir:                   c.MkDir(),
		claimer:                   objectstoretesting.MemoryClaimer(),
		objectStoreServicesGetter: s.ObjectStoreServicesGetter(c),
	}
	s.ObjectStoreGetter = cfg.ObjectStoreGetter

	// Set up auth handler.
	factory := s.ControllerDomainServices(c)

	agentAuthGetter := authentication.NewAgentAuthenticatorGetter(factory.AgentPassword(), nil)

	authenticator, err := stateauthenticator.NewAuthenticator(
		c.Context(),
		cfg.ControllerModelUUID,
		factory.ControllerConfig(),
		agentPasswordServiceGetter{
			DomainServicesGetter: s.ModelDomainServicesGetter(c),
		},
		factory.Access(),
		stubUserTimeUpdater{accessService: factory.Access(), clock: cfg.Clock},
		factory.Macaroon(),
		agentAuthGetter,
		cfg.Clock,
	)
	c.Assert(err, tc.ErrorIsNil)
	cfg.LocalMacaroonAuthenticator = authenticator
	if s.WithJWTTokenParser != nil {
		cfg.JWTAuthenticator = jwtauth.NewAuthenticator(s.WithJWTTokenParser)
	}
	err = authenticator.AddHandlers(s.mux)
	c.Assert(err, tc.ErrorIsNil)

	cfg.EphemeralProviderFactory = &noopEphemeralProviderFactory{}

	s.Server, err = apiserver.NewServer(c.Context(), cfg)
	c.Assert(err, tc.ErrorIsNil)
	s.apiInfo = api.Info{
		Addrs:  []string{fmt.Sprintf("localhost:%d", s.httpServer.Listener.Addr().(*net.TCPAddr).Port)},
		CACert: coretesting.CACert,
	}
}

type stubUserTimeUpdater struct {
	accessService *accessservice.Service
	clock         clock.Clock
}

func (s stubUserTimeUpdater) UpdateLastModelLogin(ctx context.Context, name coreuser.Name, modelUUID coremodel.UUID) error {
	_, err := s.accessService.UpdateLastModelLogin(ctx, map[coremodel.UUID]map[coreuser.Name]time.Time{
		modelUUID: {name: s.clock.Now().UTC()},
	})
	return err
}

type noopEphemeralProviderFactory struct{}

func (*noopEphemeralProviderFactory) EphemeralProviderFromConfig(
	context.Context,
	providertracker.EphemeralProviderConfig,
) (providertracker.Provider, error) {
	return nil, nil
}

type agentPasswordServiceGetter struct {
	services.DomainServicesGetter
}

// GetAgentPasswordServiceForModel returns a AgentPasswordService for the given
// model.
func (s agentPasswordServiceGetter) GetAgentPasswordServiceForModel(ctx context.Context, modelUUID coremodel.UUID) (authentication.AgentPasswordService, error) {
	svc, err := s.ServicesForModel(ctx, modelUUID)
	if err != nil {
		return nil, errors.Trace(err)
	}
	return svc.AgentPassword(), nil
}

func (s *ApiServerSuite) SetUpTest(c *tc.C) {

	if s.Clock == nil {
		s.Clock = testclock.NewClock(time.Now())
	}
	s.setupHttpServer(c)

	controllerCfg := coretesting.FakeControllerConfig()
	maps.Copy(controllerCfg, s.ControllerConfigAttrs)
	s.ControllerUUID = controllerCfg.ControllerUUID()
	s.setupControllerModel(c, controllerCfg)
	s.setupAPIServer(c, controllerCfg)
}

func (s *ApiServerSuite) TearDownTest(c *tc.C) {
	if s.LeaseManager != nil {
		s.LeaseManager.Kill()
	}

	s.WithLeaseManager = false
	s.WithAuditLogConfig = nil
	s.WithUpgrading = false
	s.WithIntrospection = nil

	s.tearDownConn(c)
	if s.Server != nil {
		err := s.Server.Stop()
		if err != nil {
			c.Assert(err, tc.ErrorIs, apiserver.ErrAPIServerDying)
		}
	}
	if s.httpServer != nil {
		s.httpServer.Close()
	}

	s.objectStoresMutex.Lock()
	for _, store := range s.objectStores {
		w, ok := store.(worker.Worker)
		if !ok {
			c.Fatalf("object store %T does not implement worker.Worker", store)
		}
		w.Kill()
	}
	s.objectStores = nil
	s.objectStoresMutex.Unlock()

	s.DomainServicesSuite.TearDownTest(c)
}

// InsertDummyCloudType is a db bootstrap option which inserts the dummy cloud type.
func InsertDummyCloudType(ctx context.Context, controller, model database.TxnRunner) error {
	return cloudstate.AllowCloudType(ctx, controller, 666, "dummy")
}

// URL returns a URL for this server with the given path and
// query parameters. The URL scheme will be "https".
func (s *ApiServerSuite) URL(path string, queryParams url.Values) *url.URL {
	url := *s.baseURL
	url.Path = path
	url.RawQuery = queryParams.Encode()
	return &url
}

// ObjectStore returns the object store for the given model uuid.
func (s *ApiServerSuite) ObjectStore(c *tc.C, uuid string) objectstore.ObjectStore {
	store, err := s.ObjectStoreGetter.GetObjectStore(c.Context(), uuid)
	c.Assert(err, tc.ErrorIsNil)
	return store
}

// openAPIAs opens the API and ensures that the api.Connection returned will be
// closed during the test teardown by using a cleanup function.
func (s *ApiServerSuite) openAPIAs(c *tc.C, tag names.Tag, password, nonce string, modelUUID string) api.Connection {
	apiInfo := s.apiInfo
	apiInfo.Tag = tag
	apiInfo.Password = password
	apiInfo.Nonce = nonce
	if modelUUID != "" {
		apiInfo.ModelTag = names.NewModelTag(modelUUID)
	}
	conn, err := api.Open(c.Context(), &apiInfo, api.DialOpts{})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(conn, tc.NotNil)
	s.apiConns = append(s.apiConns, conn)
	return conn
}

// ControllerModelApiInfo returns the api address and ca cert needed to
// connect to an api server's controller model endpoint. User and password are empty.
func (s *ApiServerSuite) ControllerModelApiInfo() *api.Info {
	return s.ModelApiInfo(s.DomainServicesSuite.ControllerModelUUID.String())
}

// ModelApiInfo returns the api address and ca cert needed to
// connect to an api server's model endpoint. User and password are empty.
func (s *ApiServerSuite) ModelApiInfo(modelUUID string) *api.Info {
	info := s.apiInfo
	info.ControllerUUID = s.ControllerUUID
	info.ModelTag = names.NewModelTag(modelUUID)
	return &info
}

// OpenControllerAPIAs opens a controller api connection.
func (s *ApiServerSuite) OpenControllerAPIAs(c *tc.C, tag names.Tag, password string) api.Connection {
	return s.openAPIAs(c, tag, password, "", "")
}

// OpenControllerAPI opens a controller api connection for the admin user.
func (s *ApiServerSuite) OpenControllerAPI(c *tc.C) api.Connection {
	return s.OpenControllerAPIAs(c, AdminUser, AdminSecret)
}

// OpenModelAPIAs opens a model api connection.
func (s *ApiServerSuite) OpenModelAPIAs(c *tc.C, modelUUID string, tag names.Tag, password, nonce string) api.Connection {
	return s.openAPIAs(c, tag, password, nonce, modelUUID)
}

// OpenControllerModelAPI opens the controller model api connection for the admin user.
func (s *ApiServerSuite) OpenControllerModelAPI(c *tc.C) api.Connection {
	return s.openAPIAs(c, AdminUser, AdminSecret, "", s.DomainServicesSuite.ControllerModelUUID.String())
}

// OpenModelAPI opens a model api connection for the admin user.
func (s *ApiServerSuite) OpenModelAPI(c *tc.C, modelUUID string) api.Connection {
	return s.openAPIAs(c, AdminUser, AdminSecret, "", modelUUID)
}

// ControllerModelUUID returns the controller model uuid.
func (s *ApiServerSuite) ControllerModelUUID() string {
	return s.DomainServicesSuite.ControllerModelUUID.String()
}

func (s *ApiServerSuite) tearDownConn(c *tc.C) {
	// Close any api connections we know about first.
	for _, st := range s.apiConns {
		_ = st.Close()
	}
	s.apiConns = nil
}

func (s *ApiServerSuite) SeedCAASCloud(c *tc.C) {
	cred := credential.CloudCredentialInfo{
		AuthType: string(cloud.UserPassAuthType),
		Attributes: map[string]string{
			"username": "dummy",
			"password": "secret",
		},
	}

	cloudUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	credUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return cloudstate.CreateCloud(ctx, tx, AdminName, cloudUUID.String(), cloud.Cloud{
			Name:      "caascloud",
			Type:      "kubernetes",
			AuthTypes: []cloud.AuthType{cloud.EmptyAuthType, cloud.AccessKeyAuthType, cloud.UserPassAuthType},
		})
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return credentialstate.CreateCredential(ctx, tx, credUUID.String(), corecredential.Key{
			Cloud: "caascloud",
			Owner: AdminName,
			Name:  "dummy-credential",
		}, cred)
	})
	c.Assert(err, tc.ErrorIsNil)
}

// SeedDatabase the database with a supplied controller config, and dummy
// cloud and dummy credentials.
func SeedDatabase(c *tc.C, controller database.TxnRunner, domainServices services.DomainServices, controllerConfig controller.Config) {
	bakeryConfigService := domainServices.Macaroon()
	err := bakeryConfigService.InitialiseBakeryConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
}

type backupCreatorFunc func(context.Context, string) (*corebackups.Metadata, string, func(), error)

func (f backupCreatorFunc) Create(ctx context.Context, notes string) (*corebackups.Metadata, string, func(), error) {
	return f(ctx, notes)
}

// DefaultServerConfig returns a minimal server config.
func DefaultServerConfig(c *tc.C, testclock clock.Clock) apiserver.ServerConfig {
	if testclock == nil {
		testclock = clock.WallClock
	}
	return apiserver.ServerConfig{
		BackupCreator: backupCreatorFunc(func(context.Context, string) (*corebackups.Metadata, string, func(), error) {
			return nil, "", nil, errors.NotSupportedf("backup creation in this test fixture")
		}),
		Clock:                      testclock,
		Tag:                        names.NewMachineTag("0"),
		LogDir:                     c.MkDir(),
		DataDir:                    c.MkDir(),
		LeaseManager:               apitesting.StubLeaseManager{},
		FlightRecorder:             flightrecorder.NoopRecorder{},
		NewObserver:                func() observer.Observer { return &fakeobserver.Instance{} },
		MetricsCollector:           apiserver.NewMetricsCollector(),
		UpgradeComplete:            func() bool { return true },
		LogSink:                    noopLogSink{},
		CharmhubHTTPClient:         &http.Client{},
		MacaroonHTTPClient:         &http.Client{},
		DBGetter:                   stubDBGetter{},
		DomainServicesGetter:       nil,
		TracerGetter:               &stubTracerGetter{},
		ObjectStoreGetter:          &stubObjectStoreGetter{},
		Mux:                        &apiserverhttp.Mux{},
		LocalMacaroonAuthenticator: &mockAuthenticator{},
		GetAuditConfig:             func() auditlog.Config { return auditlog.Config{} },
		ControllerUUID:             coretesting.ControllerTag.Id(),
		ControllerModelUUID:        coremodel.UUID(coretesting.ModelTag.Id()),
		WatcherRegistryGetter:      &stubWatcherRegistryGetter{},
		SSHProxyConfig:             apiserver.SSHProxyConfig{TunnelTracker: &noopTunnelTracker{}, ServerFactory: &noopServerFactory{}},
	}
}

type noopTunnelTracker struct{}

func (*noopTunnelTracker) PushTunnel(context.Context, string, string, net.Conn) (<-chan struct{}, error) {
	ch := make(chan struct{})
	close(ch)
	return ch, nil
}

type noopServerFactory struct{}

func (*noopServerFactory) New(context.Context, virtualhostname.Info) (*gliderssh.Server, error) {
	return nil, errors.New("relay endpoint not supported in tests")
}

type stubDBGetter struct {
	db changestream.WatchableDB
}

func (s stubDBGetter) GetWatchableDB(ctx context.Context, namespace string) (changestream.WatchableDB, error) {
	if namespace != "controller" {
		return nil, errors.Errorf(`expected a request for "controller" DB; got %q`, namespace)
	}
	return s.db, nil
}

type stubTracerGetter struct{}

func (s *stubTracerGetter) GetTracer(ctx context.Context, namespace trace.TracerNamespace) (trace.Tracer, error) {
	return trace.NoopTracer{}, nil
}

type stubObjectStoreGetter struct {
	suite                     *ApiServerSuite
	rootDir                   string
	claimer                   internalobjectstore.Claimer
	objectStoreServicesGetter services.ObjectStoreServicesGetter
}

func (s *stubObjectStoreGetter) GetObjectStore(ctx context.Context, namespace string) (objectstore.ObjectStore, error) {
	services := s.objectStoreServicesGetter.ServicesForModel(coremodel.UUID(namespace))

	store, err := internalobjectstore.ObjectStoreFactory(ctx,
		internalobjectstore.DefaultBackendType(),
		namespace,
		internalobjectstore.WithRootDir(s.rootDir),
		internalobjectstore.WithMetadataService(&stubMetadataService{services: services}),
		internalobjectstore.WithClaimer(s.claimer),
		internalobjectstore.WithLogger(internallogger.GetLogger("juju.objectstore")),
		internalobjectstore.WithClock(clock.WallClock),
		internalobjectstore.WithControllerNodeID("0"),
	)
	if err != nil {
		return nil, errors.Trace(err)
	}

	s.suite.objectStoresMutex.Lock()
	defer s.suite.objectStoresMutex.Unlock()
	s.suite.objectStores = append(s.suite.objectStores, store)

	return store, nil
}

type stubMetadataService struct {
	services services.ObjectStoreServices
}

func (s *stubMetadataService) ObjectStore() objectstore.RemoteObjectStoreMetadata {
	return s.services.ObjectStore()
}

type stubWatchableDB struct {
	database.TxnRunner
}

func (stubWatchableDB) Subscribe(string, ...changestream.SubscriptionOption) (changestream.Subscription, error) {
	return nil, nil
}

// These mocks are used in place of real components when creating server config.

type noopLogWriter struct{}

func (noopLogWriter) Log([]corelogger.LogRecord) error { return nil }

func (noopLogWriter) Close() error { return nil }

type noopLogSink struct{}

func (s noopLogSink) GetLogWriter(ctx context.Context, modelUUID coremodel.UUID) (corelogger.LogWriter, error) {
	return &noopLogWriter{}, nil
}

func (s noopLogSink) RemoveLogWriter(modelUUID coremodel.UUID) error {
	return nil
}

func (s noopLogSink) Close() error {
	return nil
}

func (noopLogSink) Log([]corelogger.LogRecord) error { return nil }

func (noopLogSink) WatchRefresh() <-chan struct{} { return corelogger.NoRefresh() }

type mockAuthenticator struct {
	macaroon.LocalMacaroonAuthenticator
}

type stubWatcherRegistryGetter struct{}

func (s *stubWatcherRegistryGetter) GetWatcherRegistry(ctx context.Context, cid uint64) (watcherregistry.WatcherRegistry, error) {
	return NewTestRegistry()
}

type testRegistry struct {
	catacomb                  catacomb.Catacomb
	runner                    *worker.Runner
	namespaceCounter, counter int64
}

func NewTestRegistry() (watcherregistry.WatcherRegistry, error) {
	runner, err := worker.NewRunner(worker.RunnerParams{
		Name: "watcher-registry",
		// Prevent the runner from restarting the worker, if one of the
		// workers dies, we want to stop the whole thing.
		IsFatal:       func(err error) bool { return false },
		ShouldRestart: func(err error) bool { return false },
		Clock:         clock.WallClock,
	})
	if err != nil {
		return nil, err
	}

	r := &testRegistry{
		runner: runner,
	}

	if err := catacomb.Invoke(catacomb.Plan{
		Name: "watcher-registry",
		Site: &r.catacomb,
		Work: r.loop,
		Init: []worker.Worker{
			r.runner,
		},
	}); err != nil {
		return nil, err
	}
	return r, nil
}

// Get returns the watcher for the given id, or nil if there is no such
// watcher.
func (r *testRegistry) Get(id string) (worker.Worker, error) {
	return r.runner.Worker(id, r.catacomb.Dying())
}

// Register registers the given watcher. It returns a unique identifier for the
// watcher which can then be used in subsequent API requests to refer to the
// watcher.
func (r *testRegistry) Register(ctx context.Context, w worker.Worker) (string, error) {
	nsCounter := atomic.AddInt64(&r.namespaceCounter, 1)
	namespace := strconv.FormatInt(nsCounter, 10)

	err := r.register(ctx, namespace, w)
	if err != nil {
		return "", err
	}
	return namespace, nil
}

// RegisterNamed registers the given watcher. Callers must supply a unique
// name for the given watcher. It is an error to try to register another
// watcher with the same name as an already registered name.
// It is also an error to supply a name that is an integer string, since that
// collides with the auto-naming from Register.
func (r *testRegistry) RegisterNamed(ctx context.Context, namespace string, w worker.Worker) error {
	if _, err := strconv.Atoi(namespace); err == nil {
		return errors.NotValidf("namespace %q", namespace)
	}

	return r.register(ctx, namespace, w)
}

func (r *testRegistry) register(ctx context.Context, namespace string, w worker.Worker) error {
	err := r.runner.StartWorker(ctx, namespace, func(ctx context.Context) (worker.Worker, error) {
		atomic.AddInt64(&r.counter, 1)
		return w, nil
	})
	if err != nil {
		return err
	}
	return nil
}

// Stop stops the resource with the given id and unregisters it.
// It returns any error from the underlying Stop call.
// It does not return an error if the resource has already
// been unregistered.
func (r *testRegistry) Stop(id string) error {
	if err := r.runner.StopAndRemoveWorker(id, r.catacomb.Dying()); err != nil {
		return err
	}
	atomic.AddInt64(&r.counter, -1)
	return nil
}

// Kill implements the worker.Worker interface.
func (r *testRegistry) StopAll() error {
	r.catacomb.Kill(nil)
	err := r.catacomb.Wait()
	atomic.StoreInt64(&r.counter, 0)
	return err
}

// Count returns the number of resources currently held.
func (r *testRegistry) Count() int {
	return int(atomic.LoadInt64(&r.counter))
}

func (r *testRegistry) loop() error {
	<-r.catacomb.Dying()
	return r.catacomb.ErrDying()
}

func (r *testRegistry) Report(ctx context.Context) map[string]any {
	return map[string]any{}
}

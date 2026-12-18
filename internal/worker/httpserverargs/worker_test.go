// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package httpserverargs

import (
	"context"
	"testing"
	"time"

	gomock "github.com/canonical/gomock/gomock"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/dbrootkeystore"
	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/apiserver/authentication/macaroon"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
)

type workerConfigSuite struct {
	testhelpers.IsolationSuite

	config workerConfig
}

func TestWorkerConfigSuite(t *testing.T) {
	tc.Run(t, &workerConfigSuite{})
}

func (s *workerConfigSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)
	s.config = workerConfig{
		controllerConfigService: &managedServices{},
		accessService:           &managedServices{},
		userTimeUpdater:         &managedServices{},
		macaroonService:         &managedServices{},
		domainServicesGetter:    &managedServices{},
		mux:                     &apiserverhttp.Mux{},
		clock:                   clock.WallClock,
		newStateAuthenticatorFn: NewStateAuthenticator,
	}
}

func (s *workerConfigSuite) TestConfigValid(c *tc.C) {
	c.Assert(s.config.Validate(), tc.ErrorIsNil)
}

func (s *workerConfigSuite) TestMissing(c *tc.C) {
	tests := []struct {
		fn       func(workerConfig) workerConfig
		expected string
	}{{
		fn: func(cfg workerConfig) workerConfig {
			cfg.clock = nil
			return cfg
		},
		expected: "empty clock",
	}, {
		fn: func(cfg workerConfig) workerConfig {
			cfg.userTimeUpdater = nil
			return cfg
		},
		expected: "empty userTimeUpdater",
	}}
	for _, test := range tests {
		cfg := test.fn(s.config)
		err := cfg.Validate()
		c.Assert(err, tc.ErrorIs, errors.NotValid)
		c.Check(err, tc.ErrorMatches, test.expected+" not valid")
	}
}

type workerSuite struct {
	domainServicesGetter    *MockDomainServicesGetter
	controllerConfigService *MockControllerConfigService
	accessService           *MockAccessService
	userTimeUpdater         *MockUserTimeUpdater
	modelService            *MockModelService

	stateAuthFunc NewStateAuthenticatorFunc
}

func TestWorkerSuite(t *testing.T) {
	tc.Run(t, &workerSuite{})
}

func startedAuthFunc(started chan struct{}) NewStateAuthenticatorFunc {
	return func(
		ctx context.Context,
		controllerConfigService ControllerConfigService,
		agentPasswordServiceGetter AgentPasswordServiceGetter,
		accessService AccessService,
		userTimeUpdater UserTimeUpdater,
		modelService ModelService,
		macaroonService MacaroonService,
		mux *apiserverhttp.Mux,
		clock clock.Clock,
	) (macaroon.LocalMacaroonAuthenticator, error) {
		defer close(started)
		return nil, nil
	}
}

func (s *workerSuite) TestWorkerStarted(c *tc.C) {
	started := make(chan struct{})
	s.stateAuthFunc = startedAuthFunc(started)

	controllerModelUUID, err := model.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	s.modelService.EXPECT().GetControllerModelUUID(gomock.Any()).Return(controllerModelUUID, nil)

	w := s.newWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-started:
	case <-time.After(jujutesting.LongWait):
		c.Fatalf("timed out waiting for worker to start")
	}

	workertest.CleanKill(c, w)
}

func (s *workerSuite) TestWorkerControllerConfigContext(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerConfigService.EXPECT().ControllerConfig(gomock.Any()).Return(controller.Config{}, nil)

	started := make(chan struct{})
	s.stateAuthFunc = startedAuthFunc(started)

	w := s.newWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-started:
	case <-time.After(jujutesting.LongWait):
		c.Fatalf("timed out waiting for worker to start")
	}

	config, err := w.(*argsWorker).managedServices.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(config, tc.NotNil)

	workertest.CleanKill(c, w)
}

func (s *workerSuite) TestWorkerControllerConfigContextDeadline(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerConfigService.EXPECT().ControllerConfig(gomock.Any()).DoAndReturn(func(ctx context.Context) (controller.Config, error) {
		return nil, ctx.Err()
	})

	started := make(chan struct{})
	s.stateAuthFunc = startedAuthFunc(started)

	w := s.newWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-started:
	case <-time.After(jujutesting.LongWait):
		c.Fatalf("timed out waiting for worker to start")
	}

	workertest.CleanKill(c, w)

	_, err := w.(*argsWorker).managedServices.ControllerConfig(c.Context())
	c.Assert(err, tc.Equals, context.Canceled)
}

func (s *workerSuite) TestWorkerServicesForModelContext(c *tc.C) {
	defer s.setupMocks(c).Finish()

	type svc struct {
		services.DomainServices
	}

	s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), gomock.Any()).Return(svc{}, nil)

	started := make(chan struct{})
	s.stateAuthFunc = startedAuthFunc(started)

	w := s.newWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-started:
	case <-time.After(jujutesting.LongWait):
		c.Fatalf("timed out waiting for worker to start")
	}

	config, err := w.(*argsWorker).managedServices.ServicesForModel(c.Context(), "")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(config, tc.NotNil)

	workertest.CleanKill(c, w)
}

func (s *workerSuite) TestWorkerServicesForModelContextDeadline(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, u model.UUID) (services.DomainServices, error) {
		return nil, ctx.Err()
	})

	started := make(chan struct{})
	s.stateAuthFunc = startedAuthFunc(started)

	w := s.newWorker(c)
	defer workertest.DirtyKill(c, w)

	select {
	case <-started:
	case <-time.After(jujutesting.LongWait):
		c.Fatalf("timed out waiting for worker to start")
	}

	workertest.CleanKill(c, w)

	_, err := w.(*argsWorker).managedServices.ServicesForModel(c.Context(), "")
	c.Assert(err, tc.Equals, context.Canceled)
}

func (s *workerSuite) TestManagedRootKeyStoreUsesManagedServicesTomb(c *tc.C) {
	cmrStore := &rootKeyStoreBacking{}
	userStore := &rootKeyStoreBacking{}
	services := newManagedServices(nil, nil, nil, nil, rootKeyStoreService{
		cmrStore:  cmrStore,
		userStore: userStore,
	}, nil)

	services.Kill()
	c.Assert(services.Wait(), tc.ErrorIsNil)

	for _, test := range []struct {
		store   dbrootkeystore.ContextBacking
		backing *rootKeyStoreBacking
	}{
		{
			store:   services.GetCMRRootKeyBacking(),
			backing: cmrStore,
		}, {
			store:   services.GetUserRootKeyBacking(),
			backing: userStore,
		},
	} {
		_, err := test.store.GetKeyContext(c.Context(), []byte("key"))
		c.Check(err, tc.Equals, context.Canceled)

		_, err = test.store.FindLatestKeyContext(c.Context(), time.Time{}, time.Time{}, time.Time{})
		c.Check(err, tc.Equals, context.Canceled)

		err = test.store.InsertKeyContext(c.Context(), dbrootkeystore.RootKey{})
		c.Check(err, tc.Equals, context.Canceled)
		c.Check(test.backing.calls, tc.DeepEquals, []string{"get", "find-latest", "insert"})
	}
}

func (s *workerSuite) newWorker(c *tc.C) worker.Worker {
	w, err := newWorker(s.newWorkerConfig(c))
	c.Assert(err, tc.ErrorIsNil)
	return w
}

func (s *workerSuite) newWorkerConfig(c *tc.C) workerConfig {
	services := &managedServices{
		domainServicesGetter:    s.domainServicesGetter,
		controllerConfigService: s.controllerConfigService,
		accessService:           s.accessService,
		userTimeUpdater:         s.userTimeUpdater,
		modelService:            s.modelService,
	}
	return workerConfig{
		domainServicesGetter:    services,
		controllerConfigService: services,
		accessService:           services,
		userTimeUpdater:         services,
		modelService:            services.modelService,
		mux:                     &apiserverhttp.Mux{},
		clock:                   clock.WallClock,
		newStateAuthenticatorFn: s.stateAuthFunc,
	}
}

func (s *workerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.domainServicesGetter = NewMockDomainServicesGetter(ctrl)
	s.controllerConfigService = NewMockControllerConfigService(ctrl)
	s.accessService = NewMockAccessService(ctrl)
	s.userTimeUpdater = NewMockUserTimeUpdater(ctrl)
	s.modelService = NewMockModelService(ctrl)

	return ctrl
}

type rootKeyStoreService struct {
	cmrStore  dbrootkeystore.ContextBacking
	userStore dbrootkeystore.ContextBacking
}

func (s rootKeyStoreService) GetLocalUsersKey(context.Context) (*bakery.KeyPair, error) {
	return nil, nil
}

func (s rootKeyStoreService) GetLocalUsersThirdPartyKey(context.Context) (*bakery.KeyPair, error) {
	return nil, nil
}

func (s rootKeyStoreService) GetExternalUsersThirdPartyKey(context.Context) (*bakery.KeyPair, error) {
	return nil, nil
}

func (s rootKeyStoreService) GetCMRRootKeyBacking() dbrootkeystore.ContextBacking {
	return s.cmrStore
}

func (s rootKeyStoreService) GetUserRootKeyBacking() dbrootkeystore.ContextBacking {
	return s.userStore
}

type rootKeyStoreBacking struct {
	calls []string
}

func (s *rootKeyStoreBacking) GetKeyContext(ctx context.Context, _ []byte) (dbrootkeystore.RootKey, error) {
	s.calls = append(s.calls, "get")
	return dbrootkeystore.RootKey{}, ctx.Err()
}

func (s *rootKeyStoreBacking) FindLatestKeyContext(ctx context.Context, _, _, _ time.Time) (dbrootkeystore.RootKey, error) {
	s.calls = append(s.calls, "find-latest")
	return dbrootkeystore.RootKey{}, ctx.Err()
}

func (s *rootKeyStoreBacking) InsertKeyContext(ctx context.Context, _ dbrootkeystore.RootKey) error {
	s.calls = append(s.calls, "insert")
	return ctx.Err()
}

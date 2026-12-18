// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package httpserverargs_test

import (
	"context"
	"maps"
	"testing"

	"github.com/juju/clock"
	"github.com/juju/errors"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	dt "github.com/juju/worker/v5/dependency/testing"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/apiserver/apiserverhttp"
	"github.com/juju/juju/apiserver/authentication"
	"github.com/juju/juju/apiserver/authentication/macaroon"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	accessservice "github.com/juju/juju/domain/access/service"
	controllerconfigservice "github.com/juju/juju/domain/controllerconfig/service"
	macaroonservice "github.com/juju/juju/domain/macaroon/service"
	modelservice "github.com/juju/juju/domain/model/service"
	"github.com/juju/juju/internal/services"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/worker/httpserverargs"
)

type ManifoldSuite struct {
	config          httpserverargs.ManifoldConfig
	manifold        dependency.Manifold
	getter          dependency.Getter
	authenticator   mockLocalMacaroonAuthenticator
	domainServices  stubDomainServices
	userTimeUpdater *stubUserTimeUpdater

	stub testhelpers.Stub
}

func TestManifoldSuite(t *testing.T) {
	tc.Run(t, &ManifoldSuite{})
}

func (s *ManifoldSuite) SetUpTest(c *tc.C) {
	s.domainServices = stubDomainServices{}
	s.userTimeUpdater = &stubUserTimeUpdater{}
	s.stub.ResetCalls()

	s.getter = s.newGetter(nil)
	s.config = httpserverargs.ManifoldConfig{
		Clock:                 clock.WallClock,
		DomainServicesName:    "domain-services",
		UserTimeUpdaterName:   "user-time-updater",
		NewStateAuthenticator: s.newStateAuthenticator,
	}
	s.manifold = httpserverargs.Manifold(s.config)
}

func (s *ManifoldSuite) newGetter(overlay map[string]any) dependency.Getter {
	resources := map[string]any{
		"domain-services":   &s.domainServices,
		"user-time-updater": s.userTimeUpdater,
	}
	maps.Copy(resources, overlay)
	return dt.StubGetter(resources)
}

func (s *ManifoldSuite) newStateAuthenticator(
	ctx context.Context,
	controllerConfig httpserverargs.ControllerConfigService,
	agentPasswordServiceGetter httpserverargs.AgentPasswordServiceGetter,
	accessService httpserverargs.AccessService,
	userTimeUpdater httpserverargs.UserTimeUpdater,
	modelService httpserverargs.ModelService,
	macaroonService httpserverargs.MacaroonService,
	mux *apiserverhttp.Mux,
	clock clock.Clock,
) (macaroon.LocalMacaroonAuthenticator, error) {
	s.stub.MethodCall(s, "NewStateAuthenticator", ctx, userTimeUpdater)
	if err := s.stub.NextErr(); err != nil {
		return nil, err
	}
	return &s.authenticator, nil
}

var expectedInputs = []string{"domain-services", "user-time-updater"}

func (s *ManifoldSuite) TestInputs(c *tc.C) {
	c.Assert(s.manifold.Inputs, tc.SameContents, expectedInputs)
}

func (s *ManifoldSuite) TestMissingInputs(c *tc.C) {
	for _, input := range expectedInputs {
		getter := s.newGetter(map[string]any{
			input: dependency.ErrMissing,
		})
		_, err := s.manifold.Start(c.Context(), getter)
		c.Assert(errors.Cause(err), tc.Equals, dependency.ErrMissing)
	}
}

func (s *ManifoldSuite) TestMuxOutput(c *tc.C) {
	w := s.startWorkerClean(c)
	defer workertest.CleanKill(c, w)

	var mux *apiserverhttp.Mux
	err := s.manifold.Output(w, &mux)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(mux, tc.NotNil)
}

func (s *ManifoldSuite) TestAuthenticatorOutput(c *tc.C) {
	w := s.startWorkerClean(c)
	defer workertest.CleanKill(c, w)

	var auth1 authentication.RequestAuthenticator
	var auth2 macaroon.LocalMacaroonAuthenticator
	for _, out := range []any{&auth1, &auth2} {
		err := s.manifold.Output(w, out)
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(auth1, tc.NotNil)
	c.Assert(auth1, tc.Equals, auth2)
}

func (s *ManifoldSuite) TestUserTimeUpdaterReachesAuthenticator(c *tc.C) {
	name, err := user.NewName("alice")
	c.Assert(err, tc.ErrorIsNil)
	modelUUID := tc.Must(c, model.NewUUID)
	expected := errors.New("update failed")
	called := false
	s.userTimeUpdater.update = func(ctx context.Context, actualName user.Name, actualModel model.UUID) error {
		called = true
		c.Check(ctx.Err(), tc.ErrorIsNil)
		c.Check(actualName, tc.Equals, name)
		c.Check(actualModel, tc.Equals, modelUUID)
		return expected
	}
	w := s.startWorkerClean(c)
	defer workertest.CleanKill(c, w)
	args := s.stub.Calls()[0].Args
	updater := args[1].(httpserverargs.UserTimeUpdater)
	err = updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Check(err, tc.ErrorIs, expected)
	c.Check(called, tc.IsTrue)

	workertest.CleanKill(c, w)
	s.userTimeUpdater.update = func(ctx context.Context, _ user.Name, _ model.UUID) error {
		return ctx.Err()
	}
	err = updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Check(err, tc.ErrorIs, context.Canceled)
}

func (s *ManifoldSuite) startWorkerClean(c *tc.C) worker.Worker {
	w, err := s.manifold.Start(c.Context(), s.getter)
	c.Assert(err, tc.ErrorIsNil)
	workertest.CheckAlive(c, w)
	return w
}

func (s *ManifoldSuite) TestStopWorkerClosesState(c *tc.C) {
	w := s.startWorkerClean(c)
	defer workertest.CleanKill(c, w)
}

func (s *ManifoldSuite) TestStoppingWorkerClosesAuthenticator(c *tc.C) {
	w := s.startWorkerClean(c)
	s.stub.CheckCallNames(c, "NewStateAuthenticator")
	authArgs := s.stub.Calls()[0].Args
	c.Assert(authArgs, tc.HasLen, 2)
	ctx := authArgs[0].(context.Context)

	// abort should still be open at this point.
	select {
	case <-ctx.Done():
		c.Fatalf("abort closed while worker still running")
	default:
	}

	workertest.CleanKill(c, w)
	select {
	case <-ctx.Done():
	default:
		c.Fatalf("authenticator abort channel not closed")
	}
}

func (s *ManifoldSuite) TestValidate(c *tc.C) {
	type test struct {
		f      func(*httpserverargs.ManifoldConfig)
		expect string
	}
	tests := []test{{
		f:      func(cfg *httpserverargs.ManifoldConfig) { cfg.Clock = nil },
		expect: "nil Clock not valid",
	}, {
		f:      func(cfg *httpserverargs.ManifoldConfig) { cfg.DomainServicesName = "" },
		expect: "empty DomainServicesName not valid",
	}, {
		f:      func(cfg *httpserverargs.ManifoldConfig) { cfg.UserTimeUpdaterName = "" },
		expect: "empty UserTimeUpdaterName not valid",
	}, {
		f:      func(cfg *httpserverargs.ManifoldConfig) { cfg.NewStateAuthenticator = nil },
		expect: "nil NewStateAuthenticator not valid",
	}}

	for i, test := range tests {
		c.Logf("test #%d (%s)", i, test.expect)

		config := s.config
		test.f(&config)

		manifold := httpserverargs.Manifold(config)
		w, err := manifold.Start(c.Context(), s.getter)
		c.Check(err, tc.ErrorMatches, test.expect)
		if w != nil {
			workertest.CleanKill(c, w)
		}
	}
}

type mockLocalMacaroonAuthenticator struct {
	macaroon.LocalMacaroonAuthenticator
}

type stubUserTimeUpdater struct {
	httpserverargs.UserTimeUpdater
	update func(context.Context, user.Name, model.UUID) error
}

func (s *stubUserTimeUpdater) UpdateLastModelLogin(ctx context.Context, name user.Name, modelUUID model.UUID) error {
	return s.update(ctx, name, modelUUID)
}

type stubDomainServices struct {
	testhelpers.Stub
	services.ControllerDomainServices
	services.DomainServicesGetter
}

func (s *stubDomainServices) ControllerConfig() *controllerconfigservice.WatchableService {
	s.MethodCall(s, "ControllerConfig")
	return nil
}

func (s *stubDomainServices) Access() *accessservice.Service {
	s.MethodCall(s, "Access")
	return nil
}

func (s *stubDomainServices) Macaroon() *macaroonservice.Service {
	s.MethodCall(s, "Macaroon")
	return nil
}

func (s *stubDomainServices) Model() *modelservice.WatchableService {
	s.MethodCall(s, "Model")
	return nil
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package usertimeupdater

import (
	"context"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/dependency"
	dependencytesting "github.com/juju/worker/v5/dependency/testing"
	"go.uber.org/mock/gomock"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	"github.com/juju/juju/domain/access"
	accessservice "github.com/juju/juju/domain/access/service"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/services"
	coretesting "github.com/juju/juju/internal/testing"
)

type manifoldSuite struct {
	coretesting.BaseSuite
	logger logger.Logger
}

func TestManifoldSuite(t *testing.T) {
	tc.Run(t, &manifoldSuite{})
}

func (s *manifoldSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)
	s.logger = loggertesting.WrapCheckLog(c)
}

func (s *manifoldSuite) TestValidate(c *tc.C) {
	config := s.validConfig()
	c.Assert(config.Validate(), tc.ErrorIsNil)

	for _, test := range []struct {
		invalidate func(*ManifoldConfig)
		message    string
	}{
		{func(config *ManifoldConfig) { config.DomainServicesName = "" }, "empty DomainServicesName not valid"},
		{func(config *ManifoldConfig) { config.GetAccessService = nil }, "nil GetAccessService not valid"},
		{func(config *ManifoldConfig) { config.NewWorker = nil }, "nil NewWorker not valid"},
		{func(config *ManifoldConfig) { config.Clock = nil }, "nil Clock not valid"},
		{func(config *ManifoldConfig) { config.Logger = nil }, "nil Logger not valid"},
	} {
		config := s.validConfig()
		test.invalidate(&config)
		err := config.Validate()
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
		c.Check(err, tc.ErrorMatches, test.message)
		w, err := Manifold(config).Start(c.Context(), nil)
		c.Check(err, tc.ErrorIs, coreerrors.NotValid)
		c.Check(w, tc.IsNil)
	}
}

func (s *manifoldSuite) TestInputs(c *tc.C) {
	c.Check(Manifold(s.validConfig()).Inputs, tc.DeepEquals, []string{"domain-services"})
}

func (s *manifoldSuite) TestStart(c *tc.C) {
	service := NewMockAccessService(gomock.NewController(c))
	expected := &stubWorker{}
	getter := dependencytesting.StubGetter(nil)
	config := s.validConfig()
	config.GetAccessService = func(actual dependency.Getter, name string) (AccessService, error) {
		c.Check(actual, tc.Equals, getter)
		c.Check(name, tc.Equals, "domain-services")
		return service, nil
	}
	config.NewWorker = func(config Config) (worker.Worker, error) {
		c.Check(config.AccessService, tc.Equals, service)
		c.Check(config.FlushInterval, tc.Equals, 10*time.Second)
		c.Check(config.Clock, tc.Equals, clock.WallClock)
		c.Check(config.Logger, tc.NotNil)
		return expected, nil
	}
	w, err := Manifold(config).Start(c.Context(), getter)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(w, tc.Equals, expected)
}

func (s *manifoldSuite) TestStartServiceError(c *tc.C) {
	expected := errors.New("service unavailable")
	config := s.validConfig()
	config.GetAccessService = func(dependency.Getter, string) (AccessService, error) {
		return nil, expected
	}
	config.NewWorker = func(Config) (worker.Worker, error) {
		c.Fatal("worker must not start without an access service")
		return nil, nil
	}
	w, err := Manifold(config).Start(c.Context(), nil)
	c.Check(err, tc.ErrorIs, expected)
	c.Check(w, tc.IsNil)
}

func (s *manifoldSuite) TestStartWorkerError(c *tc.C) {
	expected := errors.New("worker unavailable")
	config := s.validConfig()
	config.GetAccessService = func(dependency.Getter, string) (AccessService, error) {
		return NewMockAccessService(gomock.NewController(c)), nil
	}
	config.NewWorker = func(Config) (worker.Worker, error) {
		return nil, expected
	}
	w, err := Manifold(config).Start(c.Context(), nil)
	c.Check(err, tc.ErrorIs, expected)
	c.Check(err, tc.ErrorMatches, "creating usertimeupdater worker: worker unavailable")
	c.Check(w, tc.IsNil)
}

func (s *manifoldSuite) TestOutputQueuesForBatchPersistence(c *tc.C) {
	name := usertesting.GenNewName(c, "alice")
	modelUUID := tc.Must(c, model.NewUUID)
	updated := make(chan time.Time, 1)
	service := NewMockAccessService(gomock.NewController(c))
	service.EXPECT().UpdateLastModelLogin(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, logins map[model.UUID]map[user.Name]time.Time) ([]access.ModelLastLoginResult, error) {
			updated <- logins[modelUUID][name]
			return []access.ModelLastLoginResult{
				{ModelUUID: modelUUID, UserName: name},
			}, nil
		},
	)
	config := s.validConfig()
	config.GetAccessService = func(dependency.Getter, string) (AccessService, error) {
		return service, nil
	}
	config.NewWorker = func(config Config) (worker.Worker, error) {
		config.FlushInterval = time.Millisecond
		return NewWorker(config)
	}
	manifold := Manifold(config)
	w, err := manifold.Start(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		w.Kill()
		c.Check(w.Wait(), tc.ErrorIsNil)
	})
	var updater UserTimeUpdater
	err = manifold.Output(w, &updater)
	c.Assert(err, tc.ErrorIsNil)
	err = updater.UpdateLastModelLogin(c.Context(), name, modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check((<-updated).IsZero(), tc.IsFalse)
}

func (s *manifoldSuite) TestOutputInvalidWorker(c *tc.C) {
	var updater UserTimeUpdater
	err := Manifold(s.validConfig()).Output(&stubWorker{}, &updater)
	c.Check(err, tc.ErrorMatches, "expected input of userTimeUpdaterWorker, got .*stubWorker")
	c.Check(updater, tc.IsNil)
}

func (s *manifoldSuite) TestOutputInvalidTarget(c *tc.C) {
	w, err := NewWorker(Config{
		AccessService: NewMockAccessService(gomock.NewController(c)),
		Clock:         clock.WallClock,
		FlushInterval: time.Hour,
		Logger:        loggertesting.WrapCheckLog(c),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		w.Kill()
		c.Check(w.Wait(), tc.ErrorIsNil)
	})
	for _, target := range []any{new(string), nil, (*UserTimeUpdater)(nil)} {
		err := Manifold(s.validConfig()).Output(w, target)
		c.Check(err, tc.ErrorMatches, "expected output of UserTimeUpdater, got .*")
	}
}

func (s *manifoldSuite) TestGetAccessServiceMissingDependency(c *tc.C) {
	getter := dependencytesting.StubGetter(map[string]any{"domain-services": dependency.ErrMissing})
	service, err := GetAccessService(getter, "domain-services")
	c.Check(err, tc.ErrorIs, dependency.ErrMissing)
	c.Check(service, tc.IsNil)
}

func (s *manifoldSuite) TestGetAccessServiceMissingAccessService(c *tc.C) {
	getter := dependencytesting.StubGetter(map[string]any{
		"domain-services": &stubControllerDomainServices{},
	})
	service, err := GetAccessService(getter, "domain-services")
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(service, tc.IsNil)
}

func (s *manifoldSuite) TestGetAccessService(c *tc.C) {
	expected := accessservice.NewService(nil, clock.WallClock)
	getter := dependencytesting.StubGetter(map[string]any{
		"domain-services": &stubControllerDomainServices{access: expected},
	})
	service, err := GetAccessService(getter, "domain-services")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(service, tc.Equals, expected)
}

func (s *manifoldSuite) validConfig() ManifoldConfig {
	return ManifoldConfig{
		DomainServicesName: "domain-services",
		GetAccessService:   GetAccessService,
		NewWorker:          NewWorker,
		Clock:              clock.WallClock,
		Logger:             s.logger,
	}
}

type stubWorker struct {
	worker.Worker
}

type stubControllerDomainServices struct {
	services.ControllerDomainServices
	access *accessservice.Service
}

func (s *stubControllerDomainServices) Access() *accessservice.Service {
	return s.access
}

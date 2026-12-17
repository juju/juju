// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package controlsocket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/juju/juju/controller"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	coreuser "github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	usererrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/service"
	domaincontroller "github.com/juju/juju/domain/controller"
	"github.com/juju/juju/domain/logging"
	domainobjectstore "github.com/juju/juju/domain/objectstore"
	tracingservice "github.com/juju/juju/domain/tracing/service"
	auth "github.com/juju/juju/internal/auth"
	internalerrors "github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
	jujujujutesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/juju/sockets"
)

type workerSuite struct {
	accessService         *MockAccessService
	tracingService        *MockTracingService
	loggingService        *MockLoggingService
	objectStoreService    *MockControllerObjectStoreService
	sshServerService      *MockSSHServerService
	controllerInfoService *MockControllerInfoService
	controllerNodeService *MockControllerNodeService
	agentPasswordService  *MockAgentPasswordService

	controllerModelID permission.ID
	metricsUserName   coreuser.Name
}

func TestWorkerSuite(t *testing.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *testing.T) {
		tc.Run(t, &workerSuite{})
	})
}

func (s *workerSuite) SetUpTest(c *tc.C) {
	s.metricsUserName = usertesting.GenNewName(c, "juju-metrics-r0")
	s.controllerModelID = permission.ID{
		ObjectType: permission.Model,
		Key:        jujujujutesting.ModelTag.Id(),
	}
}

func (s *workerSuite) TestConfigValidateSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	c.Check(cfg.Validate(), tc.ErrorIsNil)
}

func (s *workerSuite) TestConfigValidateNilAccessService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.AccessService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilObjectStoreService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.ObjectStoreService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilSSHServerService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.SSHServerService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilControllerInfoService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.ControllerInfoService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilControllerNodeService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.ControllerNodeService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilAgentPasswordService(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.AgentPasswordService = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateEmptyControllerModelUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.ControllerModelUUID = ""
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateEmptySocketName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.SocketName = ""
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilNewSocketListener(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.NewSocketListener = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilLogger(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.Logger = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestConfigValidateNilMetricsCollector(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newValidConfig(c)
	cfg.MetricsCollector = nil
	c.Check(cfg.Validate(), tc.ErrorIs, coreerrors.NotValid)
}

func (s *workerSuite) TestNewWorkerInvalidConfig(c *tc.C) {
	_, err := NewWorker(Config{})
	c.Assert(err, tc.ErrorMatches, ".*nil AccessService.*")
}

func (s *workerSuite) TestWorkerKillAndWait(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	workertest.CleanKill(c, w)
}

func (s *workerSuite) TestRequestMetrics(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().SetLokiConfig(gomock.Any(), logging.LokiConfig{
		Endpoint: "http://loki:3100",
	}).Return(nil)

	socket := s.newSocket(c)
	collector := NewMetricsCollector()
	cfg := s.newValidConfig(c)
	cfg.SocketName = socket
	cfg.MetricsCollector = collector
	w, err := NewWorker(cfg)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       `{"url":"http://loki:3100"}`,
		statusCode: http.StatusOK,
		response:   `.*updated loki endpoint.*`,
	})

	c.Check(testutil.ToFloat64(collector.Requests.WithLabelValues(
		"/loki-endpoint", http.MethodPost, "200",
	)), tc.Equals, float64(1))
	c.Check(testutil.ToFloat64(collector.RequestErrors.WithLabelValues(
		"/loki-endpoint", http.MethodPost, "200",
	)), tc.Equals, float64(0))
}

func (s *workerSuite) TestMetricsUsersAddInvalidMethod(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/metrics-users",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestMetricsUsersAddMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestMetricsUsersAddInvalidBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       "username foo, password bar",
		statusCode: http.StatusBadRequest,
		response:   ".*request body is not valid JSON.*",
	})
}

func (s *workerSuite) TestMetricsUsersAddMissingUsername(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"password":"bar"}`,
		statusCode: http.StatusBadRequest,
		response:   ".*missing username.*",
	})
}

func (s *workerSuite) TestMetricsUsersAddUsernameMissingPrefix(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"foo","password":"bar"}`,
		statusCode: http.StatusBadRequest,
		response:   `.*username .* should have prefix \\\"juju-metrics-\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusOK,
		response:   `.*created user \\\"juju-metrics-r0\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, "not-you"),
	}, nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusConflict,
		response:   `.*user .*\(created by \\\"not-you\\\"\).*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddAlreadyExistsButDisabled(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, "not-you"),
		Disabled:    true,
	}, nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusForbidden,
		response:   ".*user .* is disabled.*",
	})
}

func (s *workerSuite) TestMetricsUsersAddAlreadyExistsButWrongPermissions(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().ReadUserAccessLevelForTarget(gomock.Any(), s.metricsUserName, s.controllerModelID).Return(
		permission.WriteAccess, nil,
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusNotFound,
		response:   ".*unexpected permission for user .*",
	})
}

func (s *workerSuite) TestMetricsUsersAddIdempotent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().ReadUserAccessLevelForTarget(gomock.Any(), s.metricsUserName, s.controllerModelID).Return(
		permission.ReadAccess, nil,
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusOK, // succeed as a no-op
		response:   `.*created user \\\"juju-metrics-r0\\\".*`,
	})
}

// TestMetricsUsersAddAlreadyExistsPasswordNotDestroyed verifies that when
// AddUser returns UserAlreadyExists, the password passed to GetUserByAuth is
// a fresh, non-destroyed instance. The real AddUser implementation hashes and
// destroys the password via auth.HashPassword, so reusing the same password
// instance would result in ErrPasswordDestroyed.
func (s *workerSuite) TestMetricsUsersAddAlreadyExistsPasswordNotDestroyed(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).DoAndReturn(func(ctx context.Context, arg service.AddUserArg) (coreuser.UUID, []byte, error) {
		// Simulate the real AddUser which hashes and destroys the password.
		if arg.Password != nil {
			arg.Password.Destroy()
		}
		return coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists
	})
	// GetUserByAuth must receive a fresh, non-destroyed password.
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().ReadUserAccessLevelForTarget(gomock.Any(), s.metricsUserName, s.controllerModelID).Return(
		permission.ReadAccess, nil,
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusOK, // succeed as a no-op
		response:   `.*created user \\\"juju-metrics-r0\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddGetCreatorUserError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{}, errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*retrieving creator user.*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddUserServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), gomock.Any()).Return(coreuser.UUID(""), nil, errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*creating user.*boom.*`,
	})
}

// TestMetricsUsersAddAlreadyExistsGetByAuthError verifies that when AddUser
// returns UserAlreadyExists and the subsequent GetUserByAuth call fails, the
// handler responds with HTTP 500 and surfaces the error from GetUserByAuth.
func (s *workerSuite) TestMetricsUsersAddAlreadyExistsGetByAuthError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), service.AddUserArg{
		Name:        s.metricsUserName,
		DisplayName: "juju-metrics-r0",
		Password:    new(auth.NewPassword("bar")),
		CreatorUUID: coreuser.UUID("deadbeef"),
		Permission: permission.AccessSpec{
			Target: s.controllerModelID,
			Access: permission.ReadAccess,
		},
	}).Return(coreuser.UUID("foobar"), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(
		coreuser.User{}, errors.New("boom"),
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*retrieving existing user.*`,
	})
}

func (s *workerSuite) TestMetricsUsersAddAlreadyExistsReadAccessLevelError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), usertesting.GenNewName(c, userCreator)).Return(coreuser.User{
		UUID: coreuser.UUID("deadbeef"),
	}, nil)
	s.accessService.EXPECT().AddUser(gomock.Any(), gomock.Any()).Return(coreuser.UUID(""), nil, usererrors.UserAlreadyExists)
	s.accessService.EXPECT().GetUserByAuth(gomock.Any(), s.metricsUserName, auth.NewPassword("bar")).Return(coreuser.User{
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().ReadUserAccessLevelForTarget(gomock.Any(), s.metricsUserName, s.controllerModelID).Return(
		permission.NoAccess, errors.New("access boom"),
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/metrics-users",
		body:       `{"username":"juju-metrics-r0","password":"bar"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*retrieving existing user.*access boom.*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveInvalidMethod(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/metrics-users/foo",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveUsernameMissingPrefix(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/foo",
		statusCode: http.StatusBadRequest,
		response:   `.*username .* should have prefix \\\"juju-metrics-\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), s.metricsUserName).Return(coreuser.User{
		UUID:        coreuser.UUID("deadbeef"),
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().RemoveUser(gomock.Any(), s.metricsUserName).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/juju-metrics-r0",
		statusCode: http.StatusOK,
		response:   `.*deleted user \\\"juju-metrics-r0\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveForbidden(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), s.metricsUserName).Return(coreuser.User{
		UUID:        coreuser.UUID("deadbeef"),
		Name:        s.metricsUserName,
		CreatorName: usertesting.GenNewName(c, "not-you"),
	}, nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/juju-metrics-r0",
		statusCode: http.StatusForbidden,
		response:   `.*cannot remove user \\\"juju-metrics-r0\\\" created by \\\"not-you\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), s.metricsUserName).Return(coreuser.User{
		UUID:        coreuser.UUID("deadbeef"),
		Name:        s.metricsUserName,
		CreatorName: usertesting.GenNewName(c, "not-you"),
	}, usererrors.UserNotFound)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/juju-metrics-r0",
		statusCode: http.StatusOK, // succeed as a no-op
		response:   `.*deleted user \\\"juju-metrics-r0\\\".*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveGetUserByNameError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), s.metricsUserName).Return(coreuser.User{}, errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/juju-metrics-r0",
		statusCode: http.StatusInternalServerError,
		response:   `.*boom.*`,
	})
}

func (s *workerSuite) TestMetricsUsersRemoveServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.accessService.EXPECT().GetUserByName(gomock.Any(), s.metricsUserName).Return(coreuser.User{
		UUID:        coreuser.UUID("deadbeef"),
		CreatorName: usertesting.GenNewName(c, userCreator),
	}, nil)
	s.accessService.EXPECT().RemoveUser(gomock.Any(), s.metricsUserName).Return(errors.New("remove boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/metrics-users/juju-metrics-r0",
		statusCode: http.StatusInternalServerError,
		response:   `.*remove boom.*`,
	})
}

func (s *workerSuite) TestCharmTracingConfigInvalidMethod(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/charm-tracing-config",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestCharmTracingConfigMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/charm-tracing-config",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestCharmTracingConfigInvalidBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/charm-tracing-config",
		body:       "http_endpoint=abc",
		statusCode: http.StatusBadRequest,
		response:   ".*request body is not valid JSON.*",
	})
}

func (s *workerSuite) TestCharmTracingConfigUnsupportedContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:      http.MethodPost,
		endpoint:    "/charm-tracing-config",
		body:        `{"http_endpoint":"http://localhost:4318"}`,
		contentType: "text/plain",
		statusCode:  http.StatusUnsupportedMediaType,
		response:    ".*request Content-Type must be application/json.*",
	})
}

func (s *workerSuite) TestCharmTracingConfigMissingContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:          http.MethodPost,
		endpoint:        "/charm-tracing-config",
		body:            `{"http_endpoint":"http://localhost:4318"}`,
		omitContentType: true,
		statusCode:      http.StatusUnsupportedMediaType,
		response:        ".*request Content-Type must be application/json.*",
	})
}

func (s *workerSuite) TestCharmTracingConfigPayloadTooLarge(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/charm-tracing-config",
		body:       `{"ca_cert":"` + strings.Repeat("x", maxPayloadBytes+1) + `"}`,
		statusCode: http.StatusRequestEntityTooLarge,
		response:   ".*request body must not exceed .* bytes.*",
	})
}

func (s *workerSuite) TestCharmTracingConfigSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.tracingService.EXPECT().SetCharmTracingConfig(gomock.Any(), tracingservice.CharmTracingConfig{
		HTTPEndpoint:  "http://localhost:4318",
		GRPCEndpoint:  "localhost:4317",
		CACertificate: "ca-data",
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/charm-tracing-config",
		body:       `{"http_endpoint":"http://localhost:4318","grpc_endpoint":"localhost:4317","ca_cert":"ca-data"}`,
		statusCode: http.StatusOK,
		response:   `.*updated charm tracing config.*`,
	})
}

func (s *workerSuite) TestCharmTracingConfigServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.tracingService.EXPECT().SetCharmTracingConfig(gomock.Any(), gomock.Any()).Return(errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/charm-tracing-config",
		body:       `{"http_endpoint":"http://localhost:4318"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*boom.*`,
	})
}

func (s *workerSuite) TestWorkloadTracingConfigInvalidMethod(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/workload-tracing-config",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestWorkloadTracingConfigMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestWorkloadTracingConfigInvalidBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		body:       "http_endpoint=abc",
		statusCode: http.StatusBadRequest,
		response:   ".*request body is not valid JSON.*",
	})
}

func (s *workerSuite) TestWorkloadTracingConfigUnsupportedContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:      http.MethodPost,
		endpoint:    "/workload-tracing-config",
		body:        `{"http_endpoint":"http://localhost:4318"}`,
		contentType: "text/plain",
		statusCode:  http.StatusUnsupportedMediaType,
		response:    ".*request Content-Type must be application/json.*",
	})
}

func (s *workerSuite) TestWorkloadTracingConfigMissingContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:          http.MethodPost,
		endpoint:        "/workload-tracing-config",
		body:            `{"http_endpoint":"http://localhost:4318"}`,
		omitContentType: true,
		statusCode:      http.StatusUnsupportedMediaType,
		response:        ".*request Content-Type must be application/json.*",
	})
}

func (s *workerSuite) TestWorkloadTracingConfigPayloadTooLarge(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		body:       `{"ca_cert":"` + strings.Repeat("x", maxPayloadBytes+1) + `"}`,
		statusCode: http.StatusRequestEntityTooLarge,
		response:   ".*request body must not exceed .* bytes.*",
	})
}

func (s *workerSuite) TestWorkloadTracingConfigSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.tracingService.EXPECT().SetWorkloadTracingConfig(gomock.Any(), tracingservice.WorkloadTracingConfig{
		HTTPEndpoint:  "http://localhost:4318",
		GRPCEndpoint:  "localhost:4317",
		CACertificate: "ca-data",
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		body:       `{"http_endpoint":"http://localhost:4318","grpc_endpoint":"localhost:4317","ca_cert":"ca-data"}`,
		statusCode: http.StatusOK,
		response:   `.*updated workload tracing config.*`,
	})
}

func (s *workerSuite) TestWorkloadTracingConfigSuccessWithOpenTelemetryOptions(c *tc.C) {
	defer s.setupMocks(c).Finish()

	insecureSkipVerify := new(bool)
	*insecureSkipVerify = true
	openTelemetryStackTraces := new(bool)
	*openTelemetryStackTraces = true
	openTelemetrySampleRatio := new(float64)
	*openTelemetrySampleRatio = 0.5
	openTelemetryTailSamplingThreshold := new(string)
	*openTelemetryTailSamplingThreshold = "250ms"

	s.tracingService.EXPECT().SetWorkloadTracingConfig(gomock.Any(), tracingservice.WorkloadTracingConfig{
		HTTPEndpoint:                       "http://localhost:4318",
		GRPCEndpoint:                       "localhost:4317",
		CACertificate:                      "ca-data",
		InsecureSkipVerify:                 insecureSkipVerify,
		OpenTelemetryStackTraces:           openTelemetryStackTraces,
		OpenTelemetrySampleRatio:           openTelemetrySampleRatio,
		OpenTelemetryTailSamplingThreshold: openTelemetryTailSamplingThreshold,
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:   http.MethodPost,
		endpoint: "/workload-tracing-config",
		body: `{"http_endpoint":"http://localhost:4318","grpc_endpoint":"localhost:4317","ca_cert":"ca-data",` +
			`"insecure_skip_verify":true,` +
			`"stack_traces":true,"sample_ratio":0.5,` +
			`"tail_sampling_threshold":"250ms"}`,
		statusCode: http.StatusOK,
		response:   `.*updated workload tracing config.*`,
	})
}

func (s *workerSuite) TestWorkloadTracingConfigInvalid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.tracingService.EXPECT().SetWorkloadTracingConfig(gomock.Any(), gomock.Any()).Return(
		internalerrors.New("open telemetry sample ratio value 1.42 must be a ratio between 0 and 1").Add(coreerrors.NotValid),
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		body:       `{"sample_ratio":1.42}`,
		statusCode: http.StatusBadRequest,
		response:   `.*invalid workload tracing config.*`,
	})
}

func (s *workerSuite) TestWorkloadTracingConfigServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.tracingService.EXPECT().SetWorkloadTracingConfig(gomock.Any(), gomock.Any()).Return(errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/workload-tracing-config",
		body:       `{"http_endpoint":"http://localhost:4318"}`,
		statusCode: http.StatusInternalServerError,
		response:   `.*boom.*`,
	})
}

func (s *workerSuite) TestSetS3ConfigInvalidMethod(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/s3-config",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestS3CredentialsEndpointRemoved(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-credentials",
		body:       `{}`,
		statusCode: http.StatusNotFound,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestSetS3ConfigMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestSetS3ConfigPayloadTooLarge(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		body:       strings.Repeat("a", maxPayloadBytes+1),
		statusCode: http.StatusRequestEntityTooLarge,
		response:   ".*must not exceed.*",
	})
}

func (s *workerSuite) TestSetS3ConfigInvalidJSON(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		body:       `{"Endpoint":`,
		statusCode: http.StatusBadRequest,
		response:   ".*request body is not valid JSON.*",
	})
}

func (s *workerSuite) TestSetS3ConfigServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.objectStoreService.EXPECT().TransitionBackendToS3(gomock.Any(), gomock.Any()).Return(errors.New("boom"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		body:       `{"endpoint":"https://example.com","access_key":"foo","secret_key":"bar"}`,
		statusCode: http.StatusInternalServerError,
		response:   ".*saving S3 config.*boom.*",
	})
}

func (s *workerSuite) TestSetS3ConfigSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.objectStoreService.EXPECT().TransitionBackendToS3(gomock.Any(), domainobjectstore.S3Credentials{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "https://example.com",
		AccessKey: "foo",
		SecretKey: "bar",
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		body:       `{"bucket":"test-bucket","region":"us-east-1","endpoint":"https://example.com","access_key":"foo","secret_key":"bar"}`,
		statusCode: http.StatusOK,
		response:   ".*updated S3 config.*",
	})
}

func (s *workerSuite) TestSetS3ConfigNotValid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.objectStoreService.EXPECT().TransitionBackendToS3(gomock.Any(), gomock.Any()).Return(
		coreerrors.NotValid,
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/s3-config",
		body:       `{"endpoint":"https://example.com","access_key":"foo","secret_key":"bar"}`,
		statusCode: http.StatusBadRequest,
		response:   ".*invalid S3 config.*",
	})
}

func (s *workerSuite) TestRemoveS3ConfigNotImplemented(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/s3-config",
		statusCode: http.StatusNotImplemented,
		response:   ".*removing S3 config is not supported.*",
	})
}

func (s *workerSuite) TestSetS3ConfigUnsupportedContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:      http.MethodPost,
		endpoint:    "/s3-config",
		body:        `{"endpoint":"https://example.com","access_key":"foo","secret_key":"bar"}`,
		contentType: "text/plain",
		statusCode:  http.StatusUnsupportedMediaType,
		response:    ".*request Content-Type must be application/json.*",
	})
}

func (s *workerSuite) TestSetLokiEndpoint(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().SetLokiConfig(gomock.Any(), logging.LokiConfig{
		Endpoint:           "http://loki:3100/loki/api/v1/push",
		CACertificate:      "ca-cert",
		InsecureSkipVerify: nil,
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       `{"url":"http://loki:3100/loki/api/v1/push","ca_cert":"ca-cert"}`,
		statusCode: http.StatusOK,
		response:   ".*updated loki endpoint.*",
	})
}

func (s *workerSuite) TestSetLokiEndpointInsecureSkipVerify(c *tc.C) {
	defer s.setupMocks(c).Finish()

	insecureSkipVerify := true
	s.loggingService.EXPECT().SetLokiConfig(gomock.Any(), logging.LokiConfig{
		Endpoint:           "http://loki:3100/loki/api/v1/push",
		CACertificate:      "ca-cert",
		InsecureSkipVerify: &insecureSkipVerify,
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       `{"url":"http://loki:3100/loki/api/v1/push","ca_cert":"ca-cert","insecure_skip_verify":true}`,
		statusCode: http.StatusOK,
		response:   ".*updated loki endpoint.*",
	})
}

func (s *workerSuite) TestSetLokiEndpointOmitsInsecureSkipVerify(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().SetLokiConfig(gomock.Any(), logging.LokiConfig{
		Endpoint:           "http://loki:3100/loki/api/v1/push",
		InsecureSkipVerify: nil,
	}).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       `{"url":"http://loki:3100/loki/api/v1/push"}`,
		statusCode: http.StatusOK,
		response:   ".*updated loki endpoint.*",
	})
}

func (s *workerSuite) TestSetLokiEndpointEmptyURL(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().SetLokiConfig(gomock.Any(), logging.LokiConfig{}).Return(
		internalerrors.Errorf("empty loki endpoint").Add(coreerrors.NotValid),
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       `{"url":""}`,
		statusCode: http.StatusBadRequest,
		response:   ".*invalid loki endpoint.*",
	})
}

func (s *workerSuite) TestSetLokiEndpointMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/loki-endpoint",
		body:       "",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestRemoveLokiEndpoint(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().DeleteLokiConfig(gomock.Any()).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/loki-endpoint",
		statusCode: http.StatusOK,
		response:   ".*removed loki endpoint.*",
	})
}

func (s *workerSuite) TestRemoveLokiEndpointError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.loggingService.EXPECT().DeleteLokiConfig(gomock.Any()).Return(
		internalerrors.New("database error"),
	)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodDelete,
		endpoint:   "/loki-endpoint",
		statusCode: http.StatusInternalServerError,
		response:   ".*removing loki endpoint.*",
	})
}

func (s *workerSuite) TestSetSSHServerPort(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The handler persists the port to the SSH server service, which the SSH
	// server worker watches and reacts to.
	s.sshServerService.EXPECT().SetSSHServerPort(gomock.Any(), 17099).Return(nil)

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/ssh-server-port",
		body:       `{"port":17099}`,
		statusCode: http.StatusOK,
		response:   ".*updated ssh server port to 17099.*",
	})
}

func (s *workerSuite) TestSetSSHServerPortInvalidPort(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The SSH server service rejects an out-of-range port as NotValid, which
	// the handler maps to a bad request.
	s.sshServerService.EXPECT().SetSSHServerPort(gomock.Any(), 70000).
		Return(internalerrors.Errorf("port 70000 out of range 1-65535").Add(coreerrors.NotValid))
	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/ssh-server-port",
		body:       `{"port":70000}`,
		statusCode: http.StatusBadRequest,
		response:   `.*"invalid ssh server port: port 70000 out of range 1-65535".*`,
	})
}

func (s *workerSuite) TestSetSSHServerPortMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/ssh-server-port",
		body:       "",
		statusCode: http.StatusBadRequest,
		response:   ".*missing request body.*",
	})
}

func (s *workerSuite) TestSetSSHServerPortServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.sshServerService.EXPECT().SetSSHServerPort(gomock.Any(), 17099).Return(internalerrors.New("database error"))

	socket := s.newSocket(c)

	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/ssh-server-port",
		body:       `{"port":17099}`,
		statusCode: http.StatusInternalServerError,
		response:   ".*saving ssh server port.*",
	})
}

// bootstrapInfoFixture holds the sentinel bootstrap info exported by the
// controller info service in bootstrap-info endpoint tests. The values live
// only in test memory and must never reach logs.
type bootstrapInfoFixture struct {
	controllerInfo      domaincontroller.ControllerInfo
	controllerAgentInfo controller.ControllerAgentInfo
	controllerModelUUID model.UUID
}

func (f *bootstrapInfoFixture) expect(s *workerSuite) {
	s.controllerInfoService.EXPECT().GetControllerInfo(gomock.Any()).
		Return(f.controllerInfo, nil)
	s.controllerInfoService.EXPECT().GetControllerAgentInfo(gomock.Any()).
		Return(f.controllerAgentInfo, nil)
}

func validBootstrapInfoFixture() bootstrapInfoFixture {
	return bootstrapInfoFixture{
		controllerInfo: domaincontroller.ControllerInfo{
			UUID:   "deadbeef-0bad-400d-8000-4b1d0d06f00d",
			CACert: "sentinel-ca-cert",
		},
		controllerAgentInfo: controller.ControllerAgentInfo{
			APIPort:        17070,
			Cert:           "sentinel-controller-cert",
			PrivateKey:     "sentinel-controller-private-key",
			CAPrivateKey:   "sentinel-ca-private-key",
			SystemIdentity: "sentinel-system-identity",
		},
		controllerModelUUID: model.UUID(jujujujutesting.ModelTag.Id()),
	}
}

func (s *workerSuite) TestControllerBootstrapInfoSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	fixture := validBootstrapInfoFixture()
	fixture.expect(s)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/controller-bootstrap-info",
		statusCode: http.StatusOK,
	})

	// The response contains exactly the seven bootstrap-info fields and
	// nothing else: no system identity, no API addresses, no local paths,
	// and no bootstrap parameters.
	var payload map[string]any
	err := json.Unmarshal([]byte(body), &payload)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(payload, tc.DeepEquals, map[string]any{
		"controller_uuid":        fixture.controllerInfo.UUID,
		"controller_model_uuid":  string(fixture.controllerModelUUID),
		"api_port":               float64(fixture.controllerAgentInfo.APIPort),
		"ca_cert":                fixture.controllerInfo.CACert,
		"ca_private_key":         fixture.controllerAgentInfo.CAPrivateKey,
		"controller_cert":        fixture.controllerAgentInfo.Cert,
		"controller_private_key": fixture.controllerAgentInfo.PrivateKey,
	})
}

func (s *workerSuite) TestControllerBootstrapInfoMethodNotAllowed(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-bootstrap-info",
		body:       `{}`,
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestControllerBootstrapInfoGetControllerInfoError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerInfoService.EXPECT().GetControllerInfo(gomock.Any()).
		Return(domaincontroller.ControllerInfo{}, errors.New("database error"))

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	// The failure is a single generic operational message; the underlying
	// error is not surfaced.
	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/controller-bootstrap-info",
		statusCode: http.StatusInternalServerError,
		response:   `.*"error":"controller bootstrap info is unavailable".*`,
	})
}

func (s *workerSuite) TestControllerBootstrapInfoGetControllerAgentInfoError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerInfoService.EXPECT().GetControllerInfo(gomock.Any()).
		Return(domaincontroller.ControllerInfo{
			UUID:   "deadbeef-0bad-400d-8000-4b1d0d06f00d",
			CACert: "sentinel-ca-cert",
		}, nil)
	s.controllerInfoService.EXPECT().GetControllerAgentInfo(gomock.Any()).
		Return(controller.ControllerAgentInfo{}, errors.New("database error"))

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/controller-bootstrap-info",
		statusCode: http.StatusInternalServerError,
		response:   `.*"error":"controller bootstrap info is unavailable".*`,
	})
}

func (s *workerSuite) TestControllerBootstrapInfoInvalidState(c *tc.C) {
	fixture := validBootstrapInfoFixture()
	invalidStates := []struct {
		name   string
		mutate func(*bootstrapInfoFixture)
	}{
		{
			name:   "invalid controller UUID",
			mutate: func(f *bootstrapInfoFixture) { f.controllerInfo.UUID = "not-a-uuid" },
		},
		{
			name:   "invalid controller model UUID",
			mutate: func(f *bootstrapInfoFixture) { f.controllerModelUUID = model.UUID("not-a-uuid") },
		},
		{
			name:   "zero API port",
			mutate: func(f *bootstrapInfoFixture) { f.controllerAgentInfo.APIPort = 0 },
		},
		{
			name:   "out of range API port",
			mutate: func(f *bootstrapInfoFixture) { f.controllerAgentInfo.APIPort = 70000 },
		},
		{
			name:   "empty CA cert",
			mutate: func(f *bootstrapInfoFixture) { f.controllerInfo.CACert = "" },
		},
		{
			name:   "empty CA private key",
			mutate: func(f *bootstrapInfoFixture) { f.controllerAgentInfo.CAPrivateKey = "" },
		},
		{
			name:   "empty controller cert",
			mutate: func(f *bootstrapInfoFixture) { f.controllerAgentInfo.Cert = "" },
		},
		{
			name:   "empty controller private key",
			mutate: func(f *bootstrapInfoFixture) { f.controllerAgentInfo.PrivateKey = "" },
		},
	}
	for _, state := range invalidStates {
		c.Logf("testing %s", state.name)
		defer s.setupMocks(c).Finish()

		f := fixture
		state.mutate(&f)
		f.expect(s)

		socket := s.newSocket(c)
		// The worker's controller model UUID comes from the fixture so
		// the invalid model UUID case is actually exercised.
		w, err := NewWorker(Config{
			AccessService:         s.accessService,
			TracingService:        s.tracingService,
			LoggingService:        s.loggingService,
			ObjectStoreService:    s.objectStoreService,
			SSHServerService:      s.sshServerService,
			ControllerInfoService: s.controllerInfoService,
			ControllerNodeService: s.controllerNodeService,
			AgentPasswordService:  s.agentPasswordService,
			Logger:                loggertesting.WrapCheckLog(c),
			MetricsCollector:      NewMetricsCollector(),
			SocketName:            socket,
			NewSocketListener:     NewSocketListener,
			ControllerModelUUID:   f.controllerModelUUID,
		})
		c.Assert(err, tc.ErrorIsNil)
		defer workertest.CleanKill(c, w)

		s.runHandlerTest(c, socket, handlerTest{
			method:     http.MethodGet,
			endpoint:   "/controller-bootstrap-info",
			statusCode: http.StatusInternalServerError,
			response:   `.*"error":"controller bootstrap info is unavailable".*`,
		})
	}
}

// admissionBody builds a valid admission request body for the given
// credential. The credential sentinel lives only in memory.
func admissionBody(controllerID, password string) string {
	body, err := json.Marshal(controllerNodeAdmissionRequest{
		ControllerID:           controllerID,
		ControllerNodePassword: password,
	})
	if err != nil {
		panic(err)
	}
	return string(body)
}

func (s *workerSuite) TestControllerNodeAdmissionSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "sentinel-controller-node-password"
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", password).
			Return(true, nil),
	)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", password),
		statusCode: http.StatusOK,
		response:   `.*admitted controller node \\"1\\".*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionReplayMatch(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "sentinel-controller-node-password"
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", password).
			Return(false, nil),
		s.agentPasswordService.EXPECT().MatchesControllerNodePasswordHash(gomock.Any(), "1", password).
			Return(true, nil),
	)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", password),
		statusCode: http.StatusOK,
		response:   `.*admitted controller node \\"1\\".*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionConflict(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "sentinel-controller-node-password"
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", password).
			Return(false, nil),
		s.agentPasswordService.EXPECT().MatchesControllerNodePasswordHash(gomock.Any(), "1", password).
			Return(false, nil),
	)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", password),
		statusCode: http.StatusConflict,
	})

	// The conflict names the controller ID only; the credential never
	// appears in the response.
	c.Check(body, tc.Not(tc.Matches), `(?s).*sentinel-controller-node-password.*`)
	c.Check(body, tc.Matches, `.*"error":"controller node \\"1\\" already has a different password".*`)
}

func (s *workerSuite) TestControllerNodeAdmissionMethodNotAllowed(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/controller-node-admission",
		statusCode: http.StatusMethodNotAllowed,
		ignoreBody: true,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionInvalidControllerID(c *tc.C) {
	for _, controllerID := range []string{"", "not-a-number", "01", "-1", "1.0"} {
		c.Logf("testing controller ID %q", controllerID)
		defer s.setupMocks(c).Finish()

		// No service call is expected: malformed input must fail before
		// any controller-node state is created.
		socket := s.newSocket(c)
		w := s.newWorker(c, socket)
		defer workertest.CleanKill(c, w)

		s.runHandlerTest(c, socket, handlerTest{
			method:     http.MethodPost,
			endpoint:   "/controller-node-admission",
			body:       admissionBody(controllerID, "sentinel-controller-node-password"),
			statusCode: http.StatusBadRequest,
			response:   `.*invalid controller ID.*`,
		})
	}
}

func (s *workerSuite) TestControllerNodeAdmissionShortPassword(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// No service call is expected: the credential is rejected before any
	// controller-node state is created.
	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", "short"),
		statusCode: http.StatusBadRequest,
	})

	// The error reports the constraint, never the supplied credential.
	c.Check(body, tc.Matches, `.*controller node password must be at least \d+ bytes.*`)
	c.Check(body, tc.Not(tc.Matches), `(?s).*"short".*`)
}

func (s *workerSuite) TestControllerNodeAdmissionMissingBody(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       "",
		statusCode: http.StatusBadRequest,
		response:   `.*missing request body.*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionMalformedJSON(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	// The malformed body carries sentinel credential text; the static
	// error must not echo any of it.
	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       `{"controller_id": "1", "controller_node_password": "sentinel-controller-node-password" junk`,
		statusCode: http.StatusBadRequest,
	})
	c.Check(body, tc.Matches, `.*request body is not a valid controller node admission request.*`)
	c.Check(body, tc.Not(tc.Matches), `(?s).*sentinel-controller-node-password.*`)
}

func (s *workerSuite) TestControllerNodeAdmissionUnknownField(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       `{"controller_id":"1","controller_node_password":"sentinel-controller-node-password","bootstrap_params":"sentinel-bootstrap-params"}`,
		statusCode: http.StatusBadRequest,
		response:   `.*request body is not a valid controller node admission request.*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionTrailingContent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", "sentinel-controller-node-password") + ` trailing`,
		statusCode: http.StatusBadRequest,
		response:   `.*request body must be a single JSON object.*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionUnsupportedContentType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:      http.MethodPost,
		endpoint:    "/controller-node-admission",
		body:        admissionBody("1", "sentinel-controller-node-password"),
		contentType: "text/plain",
		statusCode:  http.StatusUnsupportedMediaType,
		response:    `.*request Content-Type must be application/json.*`,
	})
}

func (s *workerSuite) TestControllerNodeAdmissionPayloadTooLarge(c *tc.C) {
	defer s.setupMocks(c).Finish()

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       `{"controller_node_password":"` + strings.Repeat("x", maxPayloadBytes+1) + `"}`,
		statusCode: http.StatusRequestEntityTooLarge,
		response:   ".*request body must not exceed .* bytes.*",
	})
}

func (s *workerSuite) TestControllerNodeAdmissionNodeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").
		Return(errors.New("controller node is dead"))

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", "sentinel-controller-node-password"),
		statusCode: http.StatusInternalServerError,
	})

	// A dead or dying node is an actionable operational failure that
	// names the operation and the controller ID, never the credential.
	c.Check(body, tc.Matches, `.*ensuring controller node \\"1\\" exists.*`)
	c.Check(body, tc.Not(tc.Matches), `(?s).*sentinel-controller-node-password.*`)
}

func (s *workerSuite) TestControllerNodeAdmissionSetterError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", gomock.Any()).
			Return(false, errors.New("database error")),
	)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", "sentinel-controller-node-password"),
		statusCode: http.StatusInternalServerError,
	})

	c.Check(body, tc.Matches, `.*setting controller node password for \\"1\\".*`)
	c.Check(body, tc.Not(tc.Matches), `(?s).*sentinel-controller-node-password.*`)
}

func (s *workerSuite) TestControllerNodeAdmissionMatcherError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "sentinel-controller-node-password"
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", password).
			Return(false, nil),
		s.agentPasswordService.EXPECT().MatchesControllerNodePasswordHash(gomock.Any(), "1", password).
			Return(false, errors.New("database error")),
	)

	socket := s.newSocket(c)
	w := s.newWorker(c, socket)
	defer workertest.CleanKill(c, w)

	body := s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", password),
		statusCode: http.StatusInternalServerError,
	})

	c.Check(body, tc.Matches, `.*verifying controller node password for \\"1\\".*`)
	c.Check(body, tc.Not(tc.Matches), `(?s).*sentinel-controller-node-password.*`)
}

func (s *workerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)
	s.accessService = NewMockAccessService(ctrl)
	s.tracingService = NewMockTracingService(ctrl)
	s.loggingService = NewMockLoggingService(ctrl)
	s.objectStoreService = NewMockControllerObjectStoreService(ctrl)
	s.sshServerService = NewMockSSHServerService(ctrl)
	s.controllerInfoService = NewMockControllerInfoService(ctrl)
	s.controllerNodeService = NewMockControllerNodeService(ctrl)
	s.agentPasswordService = NewMockAgentPasswordService(ctrl)

	c.Cleanup(func() {
		s.accessService = nil
		s.tracingService = nil
		s.loggingService = nil
		s.objectStoreService = nil
		s.sshServerService = nil
		s.controllerInfoService = nil
		s.controllerNodeService = nil
		s.agentPasswordService = nil
	})

	return ctrl
}

type handlerTest struct {
	// Request
	method          string
	endpoint        string
	body            string
	contentType     string
	omitContentType bool

	// Response
	statusCode int
	response   string // response body
	ignoreBody bool   // if true, test will not read the request body
}

func (s *workerSuite) newValidConfig(c *tc.C) Config {
	return Config{
		AccessService:         s.accessService,
		TracingService:        s.tracingService,
		LoggingService:        s.loggingService,
		ObjectStoreService:    s.objectStoreService,
		SSHServerService:      s.sshServerService,
		ControllerInfoService: s.controllerInfoService,
		ControllerNodeService: s.controllerNodeService,
		AgentPasswordService:  s.agentPasswordService,
		Logger:                loggertesting.WrapCheckLog(c),
		MetricsCollector:      NewMetricsCollector(),
		SocketName:            "/tmp/test.socket",
		NewSocketListener:     NewSocketListener,
		ControllerModelUUID:   model.UUID(jujujujutesting.ModelTag.Id()),
	}
}

func (s *workerSuite) newSocket(c *tc.C) string {
	// We don't need to clean up the socket file because it's created in a
	// temporary directory that will be removed after the test.
	tmpDir := c.MkDir()
	return path.Join(tmpDir, "test.socket")
}

func (s *workerSuite) newWorker(c *tc.C, socket string) *Worker {
	w, err := NewWorker(Config{
		AccessService:         s.accessService,
		TracingService:        s.tracingService,
		LoggingService:        s.loggingService,
		ObjectStoreService:    s.objectStoreService,
		SSHServerService:      s.sshServerService,
		ControllerInfoService: s.controllerInfoService,
		ControllerNodeService: s.controllerNodeService,
		AgentPasswordService:  s.agentPasswordService,
		Logger:                loggertesting.WrapCheckLog(c),
		MetricsCollector:      NewMetricsCollector(),
		SocketName:            socket,
		NewSocketListener:     NewSocketListener,
		ControllerModelUUID:   model.UUID(jujujujutesting.ModelTag.Id()),
	})
	c.Assert(err, tc.ErrorIsNil)

	return w.(*Worker)
}

// runHandlerTest performs the request described by test against a worker
// listening on socket and returns the raw response body. The response is
// always checked to be valid JSON unless the body is ignored.
func (s *workerSuite) runHandlerTest(c *tc.C, socket string, test handlerTest) string {
	serverURL := "http://localhost:8080"
	req, err := http.NewRequest(
		test.method,
		serverURL+test.endpoint,
		strings.NewReader(test.body),
	)
	c.Assert(err, tc.ErrorIsNil)
	if !test.omitContentType {
		contentType := test.contentType
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}

	// Check server is up
	resp, err := client(socket).Do(req)
	c.Assert(err, tc.ErrorIsNil)
	defer resp.Body.Close()
	c.Assert(resp.StatusCode, tc.Equals, test.statusCode)

	if test.ignoreBody {
		return ""
	}
	data, err := io.ReadAll(resp.Body)
	c.Assert(err, tc.ErrorIsNil)
	err = resp.Body.Close()
	c.Assert(err, tc.ErrorIsNil)

	// Response should be valid JSON
	c.Check(resp.Header.Get("Content-Type"), tc.Equals, "application/json")
	err = json.Unmarshal(data, new(any))
	c.Assert(err, tc.ErrorIsNil)
	if test.response != "" {
		c.Check(string(data), tc.Matches, test.response)
	}
	return string(data)
}

// Return an *http.Client with custom transport that allows it to connect to
// the given Unix socket.
func client(socketPath string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (conn net.Conn, err error) {
				return sockets.Dialer(sockets.Socket{
					Network: "unix",
					Address: socketPath,
				})
			},
		},
	}
}

// capturingLogger records every formatted log message so tests can assert
// that private values never reach the logs. It wraps a nil logger.Logger;
// only the level methods the worker calls are overridden.
type capturingLogger struct {
	logger.Logger

	mu       sync.Mutex
	messages []string
}

func (l *capturingLogger) log(level, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.messages = append(l.messages, fmt.Sprintf(level+": "+msg, args...))
}

func (l *capturingLogger) Criticalf(_ context.Context, msg string, args ...any) {
	l.log("CRITICAL", msg, args...)
}

func (l *capturingLogger) Errorf(_ context.Context, msg string, args ...any) {
	l.log("ERROR", msg, args...)
}

func (l *capturingLogger) Warningf(_ context.Context, msg string, args ...any) {
	l.log("WARNING", msg, args...)
}

func (l *capturingLogger) Infof(_ context.Context, msg string, args ...any) {
	l.log("INFO", msg, args...)
}

func (l *capturingLogger) Debugf(_ context.Context, msg string, args ...any) {
	l.log("DEBUG", msg, args...)
}

func (l *capturingLogger) Tracef(_ context.Context, msg string, args ...any) {
	l.log("TRACE", msg, args...)
}

func (l *capturingLogger) Logf(_ context.Context, level logger.Level, _ logger.Labels, format string, args ...any) {
	l.log(level.String(), format, args...)
}

// recorded returns the messages captured so far.
func (l *capturingLogger) recorded() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.messages...)
}

// TestPrivateValuesNeverLogged drives the bootstrap-info export and both the
// successful and conflicting admission paths with sentinel private values
// and asserts that no sentinel reaches the captured logs, including at
// trace and debug levels.
func (s *workerSuite) TestPrivateValuesNeverLogged(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "sentinel-controller-node-password"
	fixture := validBootstrapInfoFixture()
	fixture.expect(s)
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "1").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "1", password).
			Return(true, nil),
	)
	gomock.InOrder(
		s.controllerNodeService.EXPECT().AddDqliteNodeID(gomock.Any(), "2").Return(nil),
		s.agentPasswordService.EXPECT().SetControllerNodePasswordIfAbsent(gomock.Any(), "2", password).
			Return(false, nil),
		s.agentPasswordService.EXPECT().MatchesControllerNodePasswordHash(gomock.Any(), "2", password).
			Return(false, nil),
	)

	capture := &capturingLogger{}
	socket := s.newSocket(c)
	w, err := NewWorker(Config{
		AccessService:         s.accessService,
		TracingService:        s.tracingService,
		LoggingService:        s.loggingService,
		ObjectStoreService:    s.objectStoreService,
		SSHServerService:      s.sshServerService,
		ControllerInfoService: s.controllerInfoService,
		ControllerNodeService: s.controllerNodeService,
		AgentPasswordService:  s.agentPasswordService,
		Logger:                capture,
		MetricsCollector:      NewMetricsCollector(),
		SocketName:            socket,
		NewSocketListener:     NewSocketListener,
		ControllerModelUUID:   model.UUID(jujujujutesting.ModelTag.Id()),
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	// Exercise the successful export, the successful admission, and the
	// conflicting admission in one worker so every logging path runs.
	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodGet,
		endpoint:   "/controller-bootstrap-info",
		statusCode: http.StatusOK,
	})
	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("1", password),
		statusCode: http.StatusOK,
	})
	s.runHandlerTest(c, socket, handlerTest{
		method:     http.MethodPost,
		endpoint:   "/controller-node-admission",
		body:       admissionBody("2", password),
		statusCode: http.StatusConflict,
	})

	sentinels := []string{
		password,
		"sentinel-ca-cert",
		"sentinel-ca-private-key",
		"sentinel-controller-cert",
		"sentinel-controller-private-key",
		"sentinel-system-identity",
	}
	messages := capture.recorded()
	c.Assert(messages, tc.Not(tc.HasLen), 0)
	for _, message := range messages {
		for _, sentinel := range sentinels {
			c.Check(message, tc.Not(tc.Contains), sentinel)
		}
	}
}

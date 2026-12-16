// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	"github.com/juju/juju/api/jujuclient"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/modelcmd"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

type addSuite struct {
	coretesting.BaseSuite

	store *jujuclient.MemStore
	api   *MockAddGenerationAPI
}

func TestAddSuite(t *testing.T) {
	tc.Run(t, &addSuite{})
}

func (s *addSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)

	store := jujuclient.NewMemStore()
	store.Controllers["mycontroller"] = jujuclient.ControllerDetails{}
	store.CurrentControllerName = "mycontroller"
	store.Models["mycontroller"] = &jujuclient.ControllerModels{
		CurrentModel: "admin/default",
		Models: map[string]jujuclient.ModelDetails{
			"admin/default": {ModelUUID: "11111111-1111-4111-8111-111111111111"},
			"admin/mymodel": {ModelUUID: "22222222-2222-4222-8222-222222222222"},
		},
	}
	s.store = store
}

func (s *addSuite) TestAddGeneration(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.api.EXPECT().AddGeneration(gomock.Any(), "test").Return(
		params.AddGenerationResult{
			UUID:      "33333333-3333-4333-8333-333333333333",
			ID:        3,
			Name:      "test",
			CreatedBy: "admin",
			CreatedAt: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC),
		},
		nil,
	)
	s.api.EXPECT().Close().Return(nil)

	ctx, err := cmdtesting.RunCommand(c, s.newAddCommand(), "test")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cmdtesting.Stdout(ctx), tc.Equals, "Added generation \"test\" (#3)\n")
}

func (s *addSuite) TestAddGenerationWithModelFlag(c *tc.C) {
	for _, args := range [][]string{
		{"-m", "mymodel", "test"},
		{"test", "-m", "mymodel"},
	} {
		ctrl := s.setupMocks(c)
		s.api.EXPECT().AddGeneration(gomock.Any(), "test").Return(
			params.AddGenerationResult{
				UUID: "33333333-3333-4333-8333-333333333333",
				ID:   1,
				Name: "test",
			},
			nil,
		)
		s.api.EXPECT().Close().Return(nil)

		ctx, err := cmdtesting.RunCommand(c, s.newAddCommand(), args...)
		ctrl.Finish()

		c.Assert(err, tc.ErrorIsNil, tc.Commentf("args: %v", args))
		c.Check(cmdtesting.Stdout(ctx), tc.Equals, "Added generation \"test\" (#1)\n")
	}
}

func (s *addSuite) TestAddGenerationMissingName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := cmdtesting.RunCommand(c, s.newAddCommand())
	c.Assert(err, tc.ErrorMatches, `generation name must be supplied`)
}

func (s *addSuite) TestAddGenerationExtraArgs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := cmdtesting.RunCommand(c, s.newAddCommand(), "test", "extra")
	c.Assert(err, tc.ErrorMatches, `unrecognized args: \["extra"\]`)
}

func (s *addSuite) TestAddGenerationUnauthorized(c *tc.C) {
	defer s.setupMocks(c).Finish()

	permErr := &params.Error{
		Code:    params.CodeUnauthorized,
		Message: "permission denied",
	}
	s.api.EXPECT().AddGeneration(gomock.Any(), "test").Return(
		params.AddGenerationResult{}, permErr,
	)
	s.api.EXPECT().Close().Return(nil)

	ctx, err := cmdtesting.RunCommand(c, s.newAddCommand(), "test")
	c.Assert(err, tc.NotNil)
	c.Check(params.IsCodeUnauthorized(err), tc.IsTrue)
	c.Check(cmdtesting.Stderr(ctx), tc.Matches, `(?s).*add a generation.*`)
	c.Check(cmdtesting.Stdout(ctx), tc.Equals, "")
}

func (s *addSuite) TestAddGenerationAPIErrors(c *tc.C) {
	cases := []struct {
		desc    string
		apiErr  error
		matches string
	}{{
		desc: "already exists",
		apiErr: &params.Error{
			Code:    params.CodeAlreadyExists,
			Message: `generation "test" already exists`,
		},
		matches: `generation "test" already exists`,
	}, {
		desc: "invalid name",
		apiErr: &params.Error{
			Code:    params.CodeNotValid,
			Message: `generation name "main" is reserved`,
		},
		matches: `generation name "main" is reserved`,
	}, {
		desc: "not supported",
		apiErr: errors.New(
			"model generations are not supported on this juju version",
		).Add(coreerrors.NotSupported),
		matches: `model generations are not supported on this juju version`,
	}}

	for _, tcCase := range cases {
		ctrl := s.setupMocks(c)
		s.api.EXPECT().AddGeneration(gomock.Any(), "test").Return(
			params.AddGenerationResult{}, tcCase.apiErr,
		)
		s.api.EXPECT().Close().Return(nil)

		ctx, err := cmdtesting.RunCommand(c, s.newAddCommand(), "test")
		ctrl.Finish()

		c.Assert(err, tc.ErrorMatches, tcCase.matches, tc.Commentf("case: %s", tcCase.desc))
		c.Check(cmdtesting.Stdout(ctx), tc.Equals, "")
	}
}

func (s *addSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)
	s.api = NewMockAddGenerationAPI(ctrl)
	return ctrl
}

func (s *addSuite) newAddCommand() cmd.Command {
	c := &addCommand{api: s.api}
	c.SetClientStore(s.store)
	return modelcmd.Wrap(c)
}

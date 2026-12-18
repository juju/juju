// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration_test

import (
	stdtesting "testing"
	"time"

	"github.com/juju/tc"

	basetesting "github.com/juju/juju/api/base/testing"
	"github.com/juju/juju/api/client/modelgeneration"
	coreerrors "github.com/juju/juju/core/errors"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

type modelGenerationSuite struct {
	coretesting.BaseSuite
}

func TestModelGenerationSuite(t *stdtesting.T) {
	tc.Run(t, &modelGenerationSuite{})
}

func (s *modelGenerationSuite) TestNewClient(c *tc.C) {
	apiCaller := basetesting.APICallerFunc(
		func(objType string, version int, id, request string, arg, result any) error {
			return nil
		},
	)
	client := modelgeneration.NewClient(apiCaller)
	c.Assert(client, tc.NotNil)
}

func (s *modelGenerationSuite) TestAddGeneration(c *tc.C) {
	createdAt := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	expected := params.AddGenerationResult{
		UUID:      "11111111-2222-4333-8444-555555555555",
		ID:        3,
		Name:      "test",
		CreatedBy: "admin",
		CreatedAt: createdAt,
	}

	apiCaller := basetesting.BestVersionCaller{
		BestVersion: 5,
		APICallerFunc: basetesting.APICallerFunc(
			func(objType string, version int, id, request string, arg, result any) error {
				c.Check(objType, tc.Equals, "ModelGeneration")
				c.Check(version, tc.Equals, 5)
				c.Check(id, tc.Equals, "")
				c.Check(request, tc.Equals, "AddGeneration")
				c.Check(arg, tc.DeepEquals, params.AddGenerationArg{Name: "test"})
				c.Assert(result, tc.FitsTypeOf, &params.AddGenerationResult{})
				*(result.(*params.AddGenerationResult)) = expected
				return nil
			},
		),
	}

	client := modelgeneration.NewClient(apiCaller)
	got, err := client.AddGeneration(c.Context(), "test")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *modelGenerationSuite) TestAddGenerationNotSupported(c *tc.C) {
	for _, version := range []int{0, 4} {
		called := false
		apiCaller := basetesting.BestVersionCaller{
			BestVersion: version,
			APICallerFunc: basetesting.APICallerFunc(
				func(objType string, version int, id, request string, arg, result any) error {
					called = true
					return nil
				},
			),
		}

		client := modelgeneration.NewClient(apiCaller)
		got, err := client.AddGeneration(c.Context(), "test")
		c.Assert(err, tc.ErrorIs, coreerrors.NotSupported, tc.Commentf("version: %d", version))
		c.Check(got, tc.DeepEquals, params.AddGenerationResult{})
		c.Check(called, tc.IsFalse)
	}
}

func (s *modelGenerationSuite) TestAddGenerationError(c *tc.C) {
	cases := []struct {
		desc string
		err  *params.Error
		code string
	}{{
		desc: "already exists",
		err:  &params.Error{Code: params.CodeAlreadyExists, Message: `generation "test" already exists`},
		code: params.CodeAlreadyExists,
	}, {
		desc: "not valid",
		err:  &params.Error{Code: params.CodeNotValid, Message: `generation name "main" is reserved`},
		code: params.CodeNotValid,
	}}

	for _, tcCase := range cases {
		apiCaller := basetesting.BestVersionCaller{
			BestVersion: 5,
			APICallerFunc: basetesting.APICallerFunc(
				func(objType string, version int, id, request string, arg, result any) error {
					return tcCase.err
				},
			),
		}

		client := modelgeneration.NewClient(apiCaller)
		got, err := client.AddGeneration(c.Context(), "test")
		c.Assert(err, tc.NotNil, tc.Commentf("case: %s", tcCase.desc))
		c.Check(params.ErrCode(err), tc.Equals, tcCase.code, tc.Commentf("case: %s", tcCase.desc))
		c.Check(got, tc.DeepEquals, params.AddGenerationResult{})
	}
}

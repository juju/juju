// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock/testclock"
	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	coreuser "github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/domain/generation/internal"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

type serviceSuite struct {
	coretesting.BaseSuite
	state *MockState
}

func TestServiceSuite(t *testing.T) {
	tc.Run(t, &serviceSuite{})
}

func (s *serviceSuite) TestAddGeneration(c *tc.C) {
	defer s.setupMocks(c).Finish()

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("TEST", 3*3600))
	args := generation.AddGenerationParams{
		Name:          "test",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID),
		CreatedByName: coreuser.AdminUserName,
	}

	var persisted internal.AddGenerationParams
	s.state.EXPECT().AddGeneration(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, got internal.AddGenerationParams) (uint64, error) {
			persisted = got
			return 7, nil
		},
	)

	gen, err := NewService(
		s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
	).AddGeneration(c.Context(), args)

	c.Assert(err, tc.ErrorIsNil)
	c.Check(generation.UUID(persisted.UUID).Validate(), tc.ErrorIsNil)
	c.Check(persisted.Name, tc.Equals, args.Name)
	c.Check(persisted.CreatedByUUID, tc.Equals, args.CreatedByUUID.String())
	c.Check(persisted.CreatedByName, tc.Equals, args.CreatedByName.String())
	c.Check(persisted.CreatedAt, tc.Equals, now.UTC())
	c.Check(persisted.CreatedAt.Location(), tc.Equals, time.UTC)

	c.Check(gen, tc.DeepEquals, generation.Generation{
		UUID:          generation.UUID(persisted.UUID),
		ID:            7,
		Name:          args.Name,
		CreatedByUUID: args.CreatedByUUID,
		CreatedByName: args.CreatedByName,
		CreatedAt:     now.UTC(),
	})
}

func (s *serviceSuite) TestAddGenerationInvalidName(c *tc.C) {
	cases := []struct {
		desc string
		name string
	}{{
		desc: "empty",
		name: "",
	}, {
		desc: "spaces only",
		name: "   ",
	}, {
		desc: "tabs and newlines",
		name: "\t\n",
	}, {
		desc: "reserved main",
		name: generation.MainName,
	}, {
		desc: "surrounding whitespace around main",
		name: " main ",
	}, {
		desc: "surrounding whitespace around name",
		name: " test ",
	}, {
		desc: "internal whitespace",
		name: "my gen",
	}, {
		desc: "uppercase",
		name: "Test",
	}, {
		desc: "leading digit",
		name: "1test",
	}, {
		desc: "leading hyphen",
		name: "-test",
	}, {
		desc: "trailing hyphen",
		name: "test-",
	}, {
		desc: "double hyphen",
		name: "test--1",
	}, {
		desc: "exceeds max length",
		name: strings.Repeat("a", generation.MaxNameLength+1),
	}}

	for _, tcCase := range cases {
		c.Logf("case: %s (%q)", tcCase.desc, tcCase.name)
		ctrl := s.setupMocks(c)
		now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

		gen, err := NewService(
			s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
		).AddGeneration(c.Context(), generation.AddGenerationParams{
			Name:          tcCase.name,
			CreatedByUUID: tc.Must(c, coreuser.NewUUID),
			CreatedByName: coreuser.AdminUserName,
		})
		ctrl.Finish()

		c.Assert(err, tc.ErrorIs, generationerrors.GenerationNameNotValid)
		c.Check(gen, tc.DeepEquals, generation.Generation{})
	}
}

func (s *serviceSuite) TestAddGenerationInvalidCreatedByUUID(c *tc.C) {
	cases := []struct {
		desc string
		uuid coreuser.UUID
	}{{
		desc: "empty",
		uuid: "",
	}, {
		desc: "malformed",
		uuid: "not-a-uuid",
	}}

	for _, tcCase := range cases {
		c.Logf("case: %s (%q)", tcCase.desc, tcCase.uuid)
		ctrl := s.setupMocks(c)
		now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

		gen, err := NewService(
			s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
		).AddGeneration(c.Context(), generation.AddGenerationParams{
			Name:          "test",
			CreatedByUUID: tcCase.uuid,
			CreatedByName: coreuser.AdminUserName,
		})
		ctrl.Finish()

		c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
		c.Check(gen, tc.DeepEquals, generation.Generation{})
	}
}

func (s *serviceSuite) TestAddGenerationInvalidCreatedByName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	gen, err := NewService(
		s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
	).AddGeneration(c.Context(), generation.AddGenerationParams{
		Name:          "test",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID),
		CreatedByName: coreuser.Name{},
	})

	c.Assert(err, tc.ErrorIs, accesserrors.UserNameNotValid)
	c.Check(gen, tc.DeepEquals, generation.Generation{})
}

func (s *serviceSuite) TestAddGenerationAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	s.state.EXPECT().AddGeneration(gomock.Any(), gomock.Any()).Return(
		uint64(0), generationerrors.GenerationAlreadyExists,
	)

	gen, err := NewService(
		s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
	).AddGeneration(c.Context(), generation.AddGenerationParams{
		Name:          "test",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID),
		CreatedByName: coreuser.AdminUserName,
	})

	c.Assert(err, tc.ErrorIs, generationerrors.GenerationAlreadyExists)
	c.Check(gen, tc.DeepEquals, generation.Generation{})
}

func (s *serviceSuite) TestAddGenerationStateError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	boom := errors.New("boom")
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	s.state.EXPECT().AddGeneration(gomock.Any(), gomock.Any()).Return(
		uint64(0), boom,
	)

	gen, err := NewService(
		s.state, testclock.NewClock(now), loggertesting.WrapCheckLog(c),
	).AddGeneration(c.Context(), generation.AddGenerationParams{
		Name:          "test",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID),
		CreatedByName: coreuser.AdminUserName,
	})

	c.Assert(err, tc.ErrorIs, boom)
	c.Check(gen, tc.DeepEquals, generation.Generation{})
}

func (s *serviceSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.state = NewMockState(ctrl)
	return ctrl
}

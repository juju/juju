// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelgeneration

import (
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/apiserver/authentication"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/apiserver/facade"
	facademocks "github.com/juju/juju/apiserver/facade/mocks"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	coreuser "github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/internal/errors"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
	"github.com/juju/juju/rpc/params"
)

type modelGenerationSuite struct {
	coretesting.BaseSuite

	authorizer        *facademocks.MockAuthorizer
	generationService *MockGenerationService
	accessService     *MockAccessService
	apiUser           names.UserTag
	controllerUUID    string
	controllerTag     names.ControllerTag
	modelUUID         coremodel.UUID
	modelTag          names.ModelTag
	api               *ModelGenerationAPI
}

func TestModelGenerationSuite(t *testing.T) {
	tc.Run(t, &modelGenerationSuite{})
}

func (s *modelGenerationSuite) TestMakeFacadeRejectsNonClient(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	auth := facademocks.NewMockAuthorizer(ctrl)
	auth.EXPECT().AuthClient().Return(false)

	api, err := makeFacade(stubModelContext{auth: auth})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
	c.Check(api, tc.IsNil)
}

func (s *modelGenerationSuite) TestMakeFacadeRejectsNonUserTag(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	auth := facademocks.NewMockAuthorizer(ctrl)
	auth.EXPECT().AuthClient().Return(true)
	auth.EXPECT().GetAuthTag().Return(names.NewUnitTag("mysql/0"))

	api, err := makeFacade(stubModelContext{auth: auth})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
	c.Check(api, tc.IsNil)
}

func (s *modelGenerationSuite) TestAddGenerationAsSuperuser(c *tc.C) {
	defer s.setupMocks(c).Finish()

	userName := coreuser.NameFromTag(s.apiUser)
	userUUID := tc.Must(c, coreuser.NewUUID)
	genUUID := tc.Must(c, generation.NewUUID)
	createdAt := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.SuperuserAccess, s.controllerTag,
	).Return(nil)
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), userName,
	).Return(userUUID, nil)
	s.generationService.EXPECT().AddGeneration(
		gomock.Any(),
		generation.AddGenerationParams{
			Name:          "test",
			CreatedByUUID: userUUID,
			CreatedByName: userName,
		},
	).Return(generation.Generation{
		UUID:          genUUID,
		ID:            3,
		Name:          "test",
		CreatedByUUID: userUUID,
		CreatedByName: userName,
		CreatedAt:     createdAt,
	}, nil)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{
		UUID:      genUUID.String(),
		ID:        3,
		Name:      "test",
		CreatedBy: userName.String(),
		CreatedAt: createdAt,
	})
}

func (s *modelGenerationSuite) TestAddGenerationAsModelAdmin(c *tc.C) {
	defer s.setupMocks(c).Finish()

	userName := coreuser.NameFromTag(s.apiUser)
	userUUID := tc.Must(c, coreuser.NewUUID)
	genUUID := tc.Must(c, generation.NewUUID)
	createdAt := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.SuperuserAccess, s.controllerTag,
	).Return(authentication.ErrorEntityMissingPermission)
	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.AdminAccess, s.modelTag,
	).Return(nil)
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), userName,
	).Return(userUUID, nil)
	s.generationService.EXPECT().AddGeneration(
		gomock.Any(),
		generation.AddGenerationParams{
			Name:          "canary",
			CreatedByUUID: userUUID,
			CreatedByName: userName,
		},
	).Return(generation.Generation{
		UUID:          genUUID,
		ID:            1,
		Name:          "canary",
		CreatedByUUID: userUUID,
		CreatedByName: userName,
		CreatedAt:     createdAt,
	}, nil)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "canary"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{
		UUID:      genUUID.String(),
		ID:        1,
		Name:      "canary",
		CreatedBy: userName.String(),
		CreatedAt: createdAt,
	})
}

func (s *modelGenerationSuite) TestAddGenerationPermissionDenied(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.SuperuserAccess, s.controllerTag,
	).Return(authentication.ErrorEntityMissingPermission)
	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.AdminAccess, s.modelTag,
	).Return(authentication.ErrorEntityMissingPermission)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationAuthError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	boom := errors.New("auth boom")
	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.SuperuserAccess, s.controllerTag,
	).Return(boom)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.ErrorIs, boom)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationCreatorNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), coreuser.NameFromTag(s.apiUser),
	).Return("", accesserrors.UserNotFound)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.NotNil)
	c.Check(params.ErrCode(err), tc.Equals, params.CodeNotFound)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationCreatorNameNotValid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), coreuser.NameFromTag(s.apiUser),
	).Return("", accesserrors.UserNameNotValid)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.NotNil)
	c.Check(params.ErrCode(err), tc.Equals, params.CodeNotValid)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationAccessServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	boom := errors.New("access boom")
	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), coreuser.NameFromTag(s.apiUser),
	).Return("", boom)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.ErrorIs, boom)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationInvalidName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	userName := coreuser.NameFromTag(s.apiUser)
	userUUID := tc.Must(c, coreuser.NewUUID)

	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), userName,
	).Return(userUUID, nil)
	s.generationService.EXPECT().AddGeneration(
		gomock.Any(),
		generation.AddGenerationParams{
			Name:          generation.MainName,
			CreatedByUUID: userUUID,
			CreatedByName: userName,
		},
	).Return(
		generation.Generation{},
		errors.Errorf("generation name %q is reserved", generation.MainName).Add(
			generationerrors.GenerationNameNotValid,
		),
	)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: generation.MainName})
	c.Assert(err, tc.NotNil)
	c.Check(params.ErrCode(err), tc.Equals, params.CodeNotValid)
	c.Check(err, tc.ErrorMatches, `generation name "main" is reserved`)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	userName := coreuser.NameFromTag(s.apiUser)
	userUUID := tc.Must(c, coreuser.NewUUID)

	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), userName,
	).Return(userUUID, nil)
	s.generationService.EXPECT().AddGeneration(
		gomock.Any(),
		generation.AddGenerationParams{
			Name:          "test",
			CreatedByUUID: userUUID,
			CreatedByName: userName,
		},
	).Return(generation.Generation{}, generationerrors.GenerationAlreadyExists)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.NotNil)
	c.Check(params.ErrCode(err), tc.Equals, params.CodeAlreadyExists)
	c.Check(err, tc.ErrorMatches, `generation "test" already exists`)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) TestAddGenerationServiceError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	boom := errors.New("service boom")
	userName := coreuser.NameFromTag(s.apiUser)
	userUUID := tc.Must(c, coreuser.NewUUID)

	s.expectAdmin()
	s.accessService.EXPECT().GetUserUUIDByName(
		gomock.Any(), userName,
	).Return(userUUID, nil)
	s.generationService.EXPECT().AddGeneration(
		gomock.Any(),
		generation.AddGenerationParams{
			Name:          "test",
			CreatedByUUID: userUUID,
			CreatedByName: userName,
		},
	).Return(generation.Generation{}, boom)

	res, err := s.api.AddGeneration(c.Context(), params.AddGenerationArg{Name: "test"})
	c.Assert(err, tc.ErrorIs, boom)
	c.Check(res, tc.DeepEquals, params.AddGenerationResult{})
}

func (s *modelGenerationSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.authorizer = facademocks.NewMockAuthorizer(ctrl)
	s.generationService = NewMockGenerationService(ctrl)
	s.accessService = NewMockAccessService(ctrl)
	s.apiUser = names.NewUserTag("admin")
	s.controllerUUID = uuid.MustNewUUID().String()
	s.controllerTag = names.NewControllerTag(s.controllerUUID)
	s.modelUUID = tc.Must(c, coremodel.NewUUID)
	s.modelTag = names.NewModelTag(s.modelUUID.String())
	s.api = NewModelGenerationAPI(
		s.authorizer,
		s.apiUser,
		s.controllerUUID,
		s.modelUUID,
		s.generationService,
		s.accessService,
	)
	return ctrl
}

func (s *modelGenerationSuite) expectAdmin() {
	s.authorizer.EXPECT().HasPermission(
		gomock.Any(), permission.SuperuserAccess, s.controllerTag,
	).Return(nil)
}

type stubModelContext struct {
	facade.ModelContext
	auth facade.Authorizer
}

func (s stubModelContext) Auth() facade.Authorizer {
	return s.auth
}

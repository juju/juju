// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"golang.org/x/crypto/nacl/secretbox"

	coreerrors "github.com/juju/juju/core/errors"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/user"
	coreusertesting "github.com/juju/juju/core/user/testing"
	"github.com/juju/juju/domain/access"
	usererrors "github.com/juju/juju/domain/access/errors"
	accessinternal "github.com/juju/juju/domain/access/internal"
	usertesting "github.com/juju/juju/domain/access/testing"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/errors"
	jujutesting "github.com/juju/juju/internal/testing"
)

type userServiceSuite struct {
	state *MockState
}

func TestUserServiceSuite(t *testing.T) {
	tc.Run(t, &userServiceSuite{})
}

func (s *userServiceSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)
	s.state = NewMockState(ctrl)
	return ctrl
}

func (s *userServiceSuite) service() *Service {
	return NewService(s.state, clock.WallClock)
}

// TestAddUserNameNotValid is testing that if we try and add a user with a
// username that is not valid we get an error that satisfies
// usererrors.UserNameNotValid back.
func (s *userServiceSuite) TestAddUserNameNotValid(c *tc.C) {
	_, _, err := s.service().AddUser(c.Context(), AddUserArg{Name: user.Name{}})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestAddUserExternalUser is testing that if we try and add an external user we
// get an error.
func (s *userServiceSuite) TestAddUserExternalUser(c *tc.C) {
	_, _, err := s.service().AddUser(c.Context(), AddUserArg{Name: coreusertesting.GenNewName(c, "alastair@external")})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestAddUserAlreadyExists is testing that we cannot add a user with a username
// that already exists and is active. We expect that in this case we should
// receive an error back that satisfies usererrors.AlreadyExists.
func (s *userServiceSuite) TestAddUserAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The matcher used below verifies that we generated a
	// UUID when one was not suppied in the AddUserArg.
	a := gomock.Any()
	s.state.EXPECT().AddUserWithActivationKey(a, stringerNotEmpty{}, a, a, a, a, a).Return(usererrors.UserAlreadyExists)

	_, _, err := s.service().AddUser(c.Context(), AddUserArg{
		Name:        coreusertesting.GenNewName(c, "valid"),
		CreatorUUID: newUUID(c),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        jujutesting.ControllerTag.Id(),
			},
		},
	})
	c.Assert(err, tc.ErrorIs, usererrors.UserAlreadyExists)
}

func (s *userServiceSuite) TestAddUserCreatorUUIDNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The matcher used below verifies that we generated a
	// UUID when one was not supplied in the AddUserArg.
	a := gomock.Any()
	s.state.EXPECT().AddUserWithActivationKey(a, stringerNotEmpty{}, a, a, a, a, a).Return(usererrors.UserCreatorUUIDNotFound)

	_, _, err := s.service().AddUser(c.Context(), AddUserArg{
		Name:        coreusertesting.GenNewName(c, "valid"),
		CreatorUUID: newUUID(c),
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        jujutesting.ControllerTag.Id(),
			},
		},
	})
	c.Assert(err, tc.ErrorIs, usererrors.UserCreatorUUIDNotFound)
}

// TestAddUserWithPassword is testing the happy path of addUserWithPassword.
func (s *userServiceSuite) TestAddUserWithPassword(c *tc.C) {
	defer s.setupMocks(c).Finish()

	userUUID := newUUID(c)
	creatorUUID := newUUID(c)

	perms := permission.AccessSpec{
		Access: permission.LoginAccess,
		Target: permission.ID{
			ObjectType: permission.Controller,
			Key:        jujutesting.ControllerTag.Id(),
		},
	}

	name := coreusertesting.GenNewName(c, "valid")
	s.state.EXPECT().AddUserWithPasswordHash(
		gomock.Any(), userUUID, name, "display", creatorUUID, perms, gomock.Any(), gomock.Any()).Return(nil)

	pass := auth.NewPassword("password")

	_, _, err := s.service().AddUser(c.Context(), AddUserArg{
		UUID:        userUUID,
		Name:        name,
		DisplayName: "display",
		Password:    &pass,
		CreatorUUID: creatorUUID,
		Permission:  perms,
	})
	c.Assert(err, tc.ErrorIsNil)
}

// TestAddUserWithPasswordNotValid is checking that if we try and add a user
// with password that is not valid we get back a error that satisfies
// internal/auth.ErrPasswordNotValid.
func (s *userServiceSuite) TestAddUserWithPasswordNotValid(c *tc.C) {
	// This exceeds the maximum password length.
	buff := make([]byte, 2000)
	_, _ = rand.Read(buff)
	badPass := auth.NewPassword(base64.StdEncoding.EncodeToString(buff))

	userUUID := newUUID(c)
	creatorUUID := newUUID(c)

	_, _, err := s.service().AddUser(c.Context(), AddUserArg{
		UUID:        userUUID,
		Name:        coreusertesting.GenNewName(c, "valid"),
		DisplayName: "display",
		Password:    &badPass,
		CreatorUUID: creatorUUID,
		Permission: permission.AccessSpec{
			Access: permission.LoginAccess,
			Target: permission.ID{
				ObjectType: permission.Controller,
				Key:        jujutesting.ControllerTag.Id(),
			},
		},
	})
	c.Assert(err, tc.ErrorIs, auth.ErrPasswordNotValid)
}

// TestAddUserWithPermissionInvalid is checking that if we try and
// add a user with invalid permissions that is not valid we get back a error
// that satisfies domain/user/errors.ErrPermissionNotValid.
func (s *userServiceSuite) TestAddUserWithPermissionInvalid(c *tc.C) {
	userUUID := newUUID(c)
	creatorUUID := newUUID(c)

	pass := auth.NewPassword("password")

	_, _, err := s.service().AddUser(c.Context(), AddUserArg{
		UUID:        userUUID,
		Name:        coreusertesting.GenNewName(c, "valid"),
		DisplayName: "display",
		Password:    &pass,
		CreatorUUID: creatorUUID,
	})
	c.Assert(err, tc.ErrorIs, usererrors.PermissionNotValid)
}

func (s *userServiceSuite) TestAddExternalUser(c *tc.C) {
	defer s.setupMocks(c).Finish()
	name := coreusertesting.GenNewName(c, "fred@external")
	creatorUUID := newUUID(c)
	s.state.EXPECT().AddUser(
		gomock.Any(),
		gomock.Any(),
		name,
		name.Name(),
		true,
		creatorUUID,
	)

	err := s.service().AddExternalUser(
		c.Context(),
		name,
		name.Name(),
		creatorUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *userServiceSuite) TestAddExternalUserLocal(c *tc.C) {
	creatorUUID := newUUID(c)
	name := coreusertesting.GenNewName(c, "fred")
	err := s.service().AddExternalUser(c.Context(), name, name.Name(), creatorUUID)
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestRemoveUser is testing the happy path for removing a user.
func (s *userServiceSuite) TestRemoveUser(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().RemoveUser(gomock.Any(), coreusertesting.GenNewName(c, "user")).Return(nil)

	err := s.service().RemoveUser(c.Context(), coreusertesting.GenNewName(c, "user"))
	c.Assert(err, tc.ErrorIsNil)
}

// TestRemoveUserInvalidUsername is testing that if we supply RemoveUser with
// invalid usernames we get back an error.
func (s *userServiceSuite) TestRemoveUserInvalidUsername(c *tc.C) {
	err := s.service().RemoveUser(c.Context(), user.Name{})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestRemoveUserNotFound is testing that trying to remove a user that does not
// exist results in an error that satisfies usererrors.NotFound. We also
// check that no state changes occur.
func (s *userServiceSuite) TestRemoveUserNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().RemoveUser(gomock.Any(), coreusertesting.GenNewName(c, "missing")).Return(usererrors.UserNotFound)

	err := s.service().RemoveUser(c.Context(), coreusertesting.GenNewName(c, "missing"))
	c.Assert(err, tc.ErrorIs, usererrors.UserNotFound)
}

// TestSetPassword is testing the happy path for SetPassword.
func (s *userServiceSuite) TestSetPassword(c *tc.C) {
	defer s.setupMocks(c).Finish()

	a := gomock.Any()
	s.state.EXPECT().SetPasswordHash(a, a, a, a).Return(nil)

	err := s.service().SetPassword(c.Context(), coreusertesting.GenNewName(c, "user"), auth.NewPassword("password"))
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetPasswordInvalidUsername is testing that if we supply SetPassword with
// invalid usernames we get back an error.
func (s *userServiceSuite) TestSetPasswordInvalidUsername(c *tc.C) {
	err := s.service().SetPassword(c.Context(), user.Name{}, auth.NewPassword("password"))
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestSetPasswordUserNotFound is testing that when setting a password for a
// user that doesn't exist we get a user.NotFound error.
func (s *userServiceSuite) TestSetPasswordUserNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	a := gomock.Any()
	s.state.EXPECT().SetPasswordHash(a, a, a, a).Return(usererrors.UserNotFound)

	err := s.service().SetPassword(c.Context(), coreusertesting.GenNewName(c, "user"), auth.NewPassword("password"))
	c.Assert(err, tc.ErrorIs, usererrors.UserNotFound)
}

// TestSetPasswordInvalid is asserting that if pass invalid passwords to
// SetPassword the correct errors are returned.
func (s *userServiceSuite) TestSetPasswordInvalid(c *tc.C) {
	err := s.service().SetPassword(c.Context(), coreusertesting.GenNewName(c, "username"), auth.NewPassword(""))
	c.Assert(err, tc.ErrorIs, auth.ErrPasswordNotValid)
}

// TestResetPassword tests the happy path for resetting a user's password.
func (s *userServiceSuite) TestResetPassword(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().SetActivationKey(gomock.Any(), coreusertesting.GenNewName(c, "name"), gomock.Any()).Return(nil)

	key, err := s.service().ResetPassword(c.Context(), coreusertesting.GenNewName(c, "name"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(key, tc.Not(tc.Equals), "")
}

// TestResetPasswordInvalidUsername is testing that if we supply ResetPassword
// with invalid usernames we get back an error.
func (s *userServiceSuite) TestResetPasswordInvalidUsername(c *tc.C) {
	_, err := s.service().ResetPassword(c.Context(), user.Name{})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestResetPassword is testing that resting a password for a user that doesn't
// exist returns a usererrors.NotFound error and that no state change occurs.
func (s *userServiceSuite) TestResetPasswordUserNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().SetActivationKey(gomock.Any(), coreusertesting.GenNewName(c, "name"), gomock.Any()).Return(usererrors.UserNotFound)

	_, err := s.service().ResetPassword(c.Context(), coreusertesting.GenNewName(c, "name"))
	c.Assert(err, tc.ErrorIs, usererrors.UserNotFound)
}

// TestGetUserNotFound is testing what the service does when we ask for a user
// that doesn't exist. The expected behaviour is that an error is returned that
// satisfies usererrors.NotFound.
func (s *userServiceSuite) TestGetUserNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uuid := newUUID(c)
	s.state.EXPECT().GetUser(gomock.Any(), uuid).Return(user.User{}, usererrors.UserNotFound)

	_, err := s.service().GetUser(c.Context(), uuid)
	c.Assert(err, tc.ErrorIs, usererrors.UserNotFound)
}

// TestGetUser is asserting the safe path of GetUser in that if we supply a
// happy and good username and the username exists in state we get back a valid
// user object.
func (s *userServiceSuite) TestGetUser(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uuid := newUUID(c)
	s.state.EXPECT().GetUser(gomock.Any(), uuid).Return(user.User{
		UUID: uuid,
		Name: coreusertesting.GenNewName(c, "user"),
	}, nil)

	u, err := s.service().GetUser(c.Context(), uuid)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(u.Name, tc.Equals, coreusertesting.GenNewName(c, "user"))
}

// TestGetUserByName tests the happy path for GetUserByName.
func (s *userServiceSuite) TestGetUserByName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uuid := newUUID(c)
	s.state.EXPECT().GetUserByName(gomock.Any(), coreusertesting.GenNewName(c, "name")).Return(user.User{
		UUID: uuid,
		Name: coreusertesting.GenNewName(c, "user"),
	}, nil)

	u, err := s.service().GetUserByName(c.Context(), coreusertesting.GenNewName(c, "name"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(u.UUID, tc.Equals, uuid)
}

// TestGetUserByNameNotFound is testing that if we ask for a user by name that
// doesn't exist we get back an error that satisfies usererrors.NotFound.
func (s *userServiceSuite) TestGetUserByNameNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().GetUserByName(gomock.Any(), coreusertesting.GenNewName(c, "user")).Return(user.User{}, usererrors.UserNotFound)

	_, err := s.service().GetUserByName(c.Context(), coreusertesting.GenNewName(c, "user"))
	c.Assert(err, tc.ErrorIs, usererrors.UserNotFound)
}

// TestGetAllUsers tests the happy path for GetAllUsers.
func (s *userServiceSuite) TestGetAllUsers(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().GetAllUsers(gomock.Any(), true).Return([]user.User{
		{
			UUID: newUUID(c),
			Name: coreusertesting.GenNewName(c, "user0"),
		},
		{
			UUID: newUUID(c),
			Name: coreusertesting.GenNewName(c, "user1"),
		},
	}, nil)

	users, err := s.service().GetAllUsers(c.Context(), true)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(users, tc.HasLen, 2)
	c.Check(users[0].Name, tc.Equals, coreusertesting.GenNewName(c, "user0"))
	c.Check(users[1].Name, tc.Equals, coreusertesting.GenNewName(c, "user1"))
}

// TestGetUserByNameInvalidUsername is here to assert that when we ask for a user with
// a username that is invalid we get a UsernameNotValid error. We also check
// here that the service doesn't let invalid usernames flow through to the state
// layer.
func (s *userServiceSuite) TestGetUserByNameInvalidUsername(c *tc.C) {
	_, err := s.service().GetUserByName(c.Context(), user.Name{})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestGetUserByAuth is testing the happy path for GetUserByAuth.
func (s *userServiceSuite) TestGetUserByAuth(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uuid := newUUID(c)
	s.state.EXPECT().GetUserByAuth(gomock.Any(), coreusertesting.GenNewName(c, "name"), auth.NewPassword("pass")).Return(user.User{
		UUID: uuid,
		Name: coreusertesting.GenNewName(c, "user"),
	}, nil)

	u, err := s.service().GetUserByAuth(c.Context(), coreusertesting.GenNewName(c, "name"), auth.NewPassword("pass"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(u.UUID, tc.Equals, uuid)
}

// TestEnableUserAuthentication tests the happy path for EnableUserAuthentication.
func (s *userServiceSuite) TestEnableUserAuthentication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().EnableUserAuthentication(gomock.Any(), coreusertesting.GenNewName(c, "name"))

	err := s.service().EnableUserAuthentication(c.Context(), coreusertesting.GenNewName(c, "name"))
	c.Assert(err, tc.ErrorIsNil)
}

// TestDisableUserAuthentication tests the happy path for DisableUserAuthentication.
func (s *userServiceSuite) TestDisableUserAuthentication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().DisableUserAuthentication(gomock.Any(), coreusertesting.GenNewName(c, "name"))

	err := s.service().DisableUserAuthentication(c.Context(), coreusertesting.GenNewName(c, "name"))
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetPasswordWithActivationKey tests setting a password with an activation
// key.
func (s *userServiceSuite) TestSetPasswordWithActivationKey(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "password123"

	// Create a key for the activation box.
	key := make([]byte, activationKeyLength)
	_, err := rand.Read(key)
	c.Assert(err, tc.ErrorIsNil)

	s.state.EXPECT().GetActivationKey(gomock.Any(), coreusertesting.GenNewName(c, "name")).Return(key, nil)
	s.state.EXPECT().SetPasswordHash(gomock.Any(), coreusertesting.GenNewName(c, "name"), gomock.Any(), gomock.Any()).Return(nil)

	// Create a nonce for the activation box.
	nonce := make([]byte, activationBoxNonceLength)
	_, err = rand.Read(nonce)
	c.Assert(err, tc.ErrorIsNil)

	type payload struct {
		Password string `json:"password"`
	}
	p := payload{
		Password: password,
	}
	payloadBytes, err := json.Marshal(p)
	c.Assert(err, tc.ErrorIsNil)

	box := s.sealBox(key, nonce, payloadBytes)

	_, err = s.service().SetPasswordWithActivationKey(c.Context(), coreusertesting.GenNewName(c, "name"), nonce, box)
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetPasswordWithActivationKeyWithInvalidKey tests setting a password
// with an invalid activation key.
func (s *userServiceSuite) TestSetPasswordWithActivationKeyWithInvalidKey(c *tc.C) {
	defer s.setupMocks(c).Finish()

	password := "password123"

	// Create a key for the activation box.
	key := make([]byte, activationKeyLength)
	_, err := rand.Read(key)
	c.Assert(err, tc.ErrorIsNil)

	s.state.EXPECT().GetActivationKey(gomock.Any(), coreusertesting.GenNewName(c, "name")).Return(key, nil)

	// Create a nonce for the activation box.
	nonce := make([]byte, activationBoxNonceLength)
	_, err = rand.Read(nonce)
	c.Assert(err, tc.ErrorIsNil)

	type payload struct {
		Password string `json:"password"`
	}
	p := payload{
		Password: password,
	}
	payloadBytes, err := json.Marshal(p)
	c.Assert(err, tc.ErrorIsNil)

	box := s.sealBox(key, nonce, payloadBytes)

	// Replace the nonce with a different nonce.
	_, err = rand.Read(nonce)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.service().SetPasswordWithActivationKey(c.Context(), coreusertesting.GenNewName(c, "name"), nonce, box)
	c.Assert(err, tc.ErrorIs, usererrors.ActivationKeyNotValid)
}

func (s *userServiceSuite) sealBox(key, nonce, payload []byte) []byte {
	var sbKey [activationKeyLength]byte
	var sbNonce [activationBoxNonceLength]byte
	copy(sbKey[:], key)
	copy(sbNonce[:], nonce)

	return secretbox.Seal(nil, payload, &sbNonce, &sbKey)
}

// FuzzGetUser is a fuzz test for GetUser() that stresses the username input of
// the function to make sure that no panics occur and all input is handled
// gracefully.
func FuzzGetUser(f *testing.F) {
	for _, valid := range usertesting.ValidUsernames {
		f.Add(valid)
	}

	f.Fuzz(func(t *testing.T, username string) {
		ctrl := gomock.NewController(t)
		state := NewMockState(ctrl)
		defer ctrl.Finish()

		name, err := user.NewName(username)
		if err != nil {
			t.Logf("bad user name %s", name)
			return
		}

		state.EXPECT().GetUserByName(gomock.Any(), name).Return(
			user.User{
				Name: name,
			},
			nil,
		).AnyTimes()

		usr, err := NewService(state, clock.WallClock).GetUserByName(t.Context(), name)
		if err != nil {
			t.Errorf("unexpected error %v when fuzzing GetUser with %q",
				err, username,
			)
		}

		if usr.Name != name {
			t.Errorf("GetUser() user.name %q != %q", usr.Name, name)
		}
	})
}

func (s *userServiceSuite) TestUpdateLastModelLogin(c *tc.C) {
	defer s.setupMocks(c).Finish()
	model1, model2 := tc.Must(c, coremodel.NewUUID), tc.Must(c, coremodel.NewUUID)
	alice := coreusertesting.GenNewName(c, "alice")
	bob := coreusertesting.GenNewName(c, "bob@external")
	loginTime := time.Date(2026, time.December, 15, 12, 0, 0, 123456789, time.FixedZone("offset", 3600))
	logins := map[coremodel.UUID]map[user.Name]time.Time{
		model1: {alice: loginTime, bob: loginTime.Add(time.Second)},
		model2: {alice: loginTime.Add(time.Minute)},
	}
	updates := []accessinternal.ModelLastLogin{
		{ModelUUID: model1.String(), UserName: alice.Name(), Time: loginTime.UTC().Truncate(time.Second)},
		{ModelUUID: model1.String(), UserName: bob.Name(), Time: loginTime.Add(time.Second).UTC().Truncate(time.Second)},
		{ModelUUID: model2.String(), UserName: alice.Name(), Time: loginTime.Add(time.Minute).UTC().Truncate(time.Second)},
	}
	s.state.EXPECT().UpdateLastModelLogins(gomock.Any(), gomock.InAnyOrder(updates)).Return([]accessinternal.ModelLastLoginResult{
		{ModelUUID: model1.String(), UserName: alice.Name()},
		{ModelUUID: model1.String(), UserName: bob.Name()},
		{ModelUUID: model2.String(), UserName: alice.Name()},
	}, nil)
	results, err := s.service().UpdateLastModelLogin(c.Context(), logins)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.SameContents, []access.ModelLastLoginResult{
		{ModelUUID: model1, UserName: alice},
		{ModelUUID: model1, UserName: bob},
		{ModelUUID: model2, UserName: alice},
	})
}

func (s *userServiceSuite) TestUpdateLastModelLoginBadUsername(c *tc.C) {
	defer s.setupMocks(c).Finish()
	_, err := s.service().UpdateLastModelLogin(c.Context(), map[coremodel.UUID]map[user.Name]time.Time{
		tc.Must(c, coremodel.NewUUID): {user.Name{}: time.Now()},
	})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

func (s *userServiceSuite) TestUpdateLastModelLoginBadModelUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()
	_, err := s.service().UpdateLastModelLogin(c.Context(), map[coremodel.UUID]map[user.Name]time.Time{
		"invalid": {coreusertesting.GenNewName(c, "alice"): time.Now()},
	})
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *userServiceSuite) TestUpdateLastModelLoginEmptyBatch(c *tc.C) {
	defer s.setupMocks(c).Finish()
	for _, logins := range []map[coremodel.UUID]map[user.Name]time.Time{
		nil,
		{},
		{tc.Must(c, coremodel.NewUUID): {}},
	} {
		results, err := s.service().UpdateLastModelLogin(c.Context(), logins)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(results, tc.HasLen, 0)
	}
}

func (s *userServiceSuite) TestUpdateLastModelLoginCommittedAndDropped(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must(c, coremodel.NewUUID)
	alice, bob := coreusertesting.GenNewName(c, "alice"), coreusertesting.GenNewName(c, "bob")
	loginTime := time.Date(2026, time.December, 15, 12, 0, 0, 123456789, time.FixedZone("offset", 3600))
	logins := map[coremodel.UUID]map[user.Name]time.Time{
		modelUUID: {alice: loginTime, bob: loginTime},
	}
	s.state.EXPECT().UpdateLastModelLogins(gomock.Any(), gomock.Any()).Return([]accessinternal.ModelLastLoginResult{
		{ModelUUID: modelUUID.String(), UserName: alice.Name()},
		{ModelUUID: modelUUID.String(), UserName: bob.Name(), Dropped: true},
	}, nil)
	results, err := s.service().UpdateLastModelLogin(c.Context(), logins)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.SameContents, []access.ModelLastLoginResult{
		{ModelUUID: modelUUID, UserName: alice},
		{ModelUUID: modelUUID, UserName: bob, Dropped: true},
	})
}

func (s *userServiceSuite) TestUpdateLastModelLoginTransactionError(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must(c, coremodel.NewUUID)
	logins := map[coremodel.UUID]map[user.Name]time.Time{
		modelUUID: {coreusertesting.GenNewName(c, "alice"): time.Now()},
	}
	expected := errors.New("transaction failed")
	s.state.EXPECT().UpdateLastModelLogins(gomock.Any(), gomock.Any()).Return(nil, expected)
	results, err := s.service().UpdateLastModelLogin(c.Context(), logins)
	c.Check(err, tc.ErrorIs, expected)
	c.Check(results, tc.HasLen, 0)
}

// TestImportLastModelLogin tests the happy path for ImportLastModelLogin.
func (s *userServiceSuite) TestImportLastModelLogin(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must0(c, coremodel.NewUUID)
	lastLogin := time.Now()
	s.state.EXPECT().UpdateLastModelLogin(gomock.Any(), coreusertesting.GenNewName(c, "name"), modelUUID, lastLogin)

	err := s.service().ImportLastModelLogin(c.Context(), coreusertesting.GenNewName(c, "name"), modelUUID, lastLogin)
	c.Assert(err, tc.ErrorIsNil)
}

// TestImportLastModelLoginBadUsername tests a bad username for
// ImportLastModelLogin.
func (s *userServiceSuite) TestImportLastModelLoginBadUsername(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must0(c, coremodel.NewUUID)
	err := s.service().ImportLastModelLogin(c.Context(), user.Name{}, modelUUID, time.Time{})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestLastModelLogins tests the happy path for LastModelLogins.
func (s *userServiceSuite) TestLastModelLogins(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must0(c, coremodel.NewUUID)
	t := time.Now()
	s.state.EXPECT().LastModelLogins(gomock.Any(), coreusertesting.GenNewName(c, "name"), []coremodel.UUID{modelUUID}).Return(
		map[coremodel.UUID]time.Time{modelUUID: t}, nil)

	lastConnections, err := s.service().LastModelLogins(c.Context(), coreusertesting.GenNewName(c, "name"), []coremodel.UUID{modelUUID})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(lastConnections, tc.DeepEquals, map[coremodel.UUID]time.Time{modelUUID: t})
}

// TestLastModelLoginsUserNeverAccessedModel tests that models with no
// login record are omitted from the result.
func (s *userServiceSuite) TestLastModelLoginsUserNeverAccessedModel(c *tc.C) {
	defer s.setupMocks(c).Finish()
	modelUUID := tc.Must0(c, coremodel.NewUUID)
	s.state.EXPECT().LastModelLogins(gomock.Any(), coreusertesting.GenNewName(c, "name"), []coremodel.UUID{modelUUID}).Return(
		map[coremodel.UUID]time.Time{}, nil)

	lastConnections, err := s.service().LastModelLogins(c.Context(), coreusertesting.GenNewName(c, "name"), []coremodel.UUID{modelUUID})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lastConnections, tc.HasLen, 0)
}

// TestLastModelLoginsBadUUID tests a bad UUID given to LastModelLogins.
func (s *userServiceSuite) TestLastModelLoginsBadUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()
	_, err := s.service().LastModelLogins(c.Context(), coreusertesting.GenNewName(c, "name"), []coremodel.UUID{"bad-uuid"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

// TestLastModelLoginsBadUsername tests a bad username for LastModelLogins.
func (s *userServiceSuite) TestLastModelLoginsBadUsername(c *tc.C) {
	defer s.setupMocks(c).Finish()
	_, err := s.service().LastModelLogins(c.Context(), user.Name{}, []coremodel.UUID{""})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestGetUserUUIDByName is testing the happy path for
// [UserService.GetUserUUIDByName].
func (s userServiceSuite) TestGetUserUUIDByName(c *tc.C) {
	defer s.setupMocks(c).Finish()
	userName := coreusertesting.GenNewName(c, "tlm")
	userUUID := newUUID(c)
	s.state.EXPECT().GetUserUUIDByName(gomock.Any(), userName).Return(userUUID, nil)
	gotUUID, err := s.service().GetUserUUIDByName(c.Context(), userName)
	c.Check(err, tc.ErrorIsNil)
	c.Check(gotUUID, tc.Equals, userUUID)
}

// TestGetUserUUIDByNameBadName is testing that if we try and get a user uuid
// for a bad name we get back an error that satisfies
// [usererrors.UserNameNotValid].
//
// For this test based on implementation we can only assert the zero value of a
// user name. User name has no other validation properties.
func (s userServiceSuite) TestGetUserUUIDByNameBadName(c *tc.C) {
	defer s.setupMocks(c).Finish()
	userName := user.Name{}
	_, err := s.service().GetUserUUIDByName(c.Context(), userName)
	c.Check(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

// TestGetUserUUIDByNameNotFound is testing that if we try and get a user uuid
// for a user name that does exist we get an error satisfying
// [usererrors.UserNotFound].
func (s userServiceSuite) TestGetUserUUIDByNameNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()
	userName := coreusertesting.GenNewName(c, "tlm")
	s.state.EXPECT().GetUserUUIDByName(gomock.Any(), userName).Return("", usererrors.UserNotFound)
	_, err := s.service().GetUserUUIDByName(c.Context(), userName)
	c.Check(err, tc.ErrorIs, usererrors.UserNotFound)
}

type stringerNotEmpty struct{}

func (s stringerNotEmpty) Matches(arg any) bool {
	str, ok := arg.(fmt.Stringer)
	if !ok {
		return false
	}
	return str.String() != ""
}

func (s stringerNotEmpty) String() string {
	return "matches if the input fmt.Stringer produces a non-empty string."
}

func (s *userServiceSuite) TestEnsureExternalUser(c *tc.C) {
	defer s.setupMocks(c).Finish()
	userName := tc.Must1(c, user.NewName, "testme@external")
	s.state.EXPECT().EnsureExternalUser(gomock.Any(), userName).Return(nil)

	err := s.service().EnsureExternalUser(c.Context(), userName)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *userServiceSuite) TestEnsureExternalUserEmptySubject(c *tc.C) {
	defer s.setupMocks(c).Finish()

	err := s.service().EnsureExternalUser(c.Context(), user.Name{})
	c.Assert(err, tc.ErrorIs, usererrors.UserNameNotValid)
}

func (s *userServiceSuite) TestEnsureExternalUserLocalUser(c *tc.C) {
	defer s.setupMocks(c).Finish()

	localUserName := tc.Must1(c, user.NewName, "localonly")

	err := s.service().EnsureExternalUser(c.Context(), localUserName)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

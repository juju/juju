// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/juju/tc"

	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/offer"
	corepermission "github.com/juju/juju/core/permission"
	coreuser "github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/crossmodelrelation"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type controllerOfferSuite struct {
	schematesting.ControllerSuite

	controllerUUID string
}

func TestControllerOfferSuite(t *testing.T) {
	tc.Run(t, &controllerOfferSuite{})
}

func (s *controllerOfferSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)
	s.controllerUUID = s.SeedControllerUUID(c)
}

func (s *controllerOfferSuite) TestCreateOfferAccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	ownerUUID := uuid.MustNewUUID()
	everyoneUUID := "567"
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)
	s.ensureUser(c, everyoneUUID, corepermission.EveryoneUserName.String(), ownerUUID.String(), true, false, false)

	// Act
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)

	// Assert
	c.Assert(err, tc.IsNil)
	obtainedPermissions := s.readPermissions(c)
	c.Assert(obtainedPermissions, tc.HasLen, 2)
	expectedPermissions := []permission{
		{
			GrantTo:    ownerUUID.String(),
			GrantOn:    offerUUID.String(),
			AccessType: corepermission.AdminAccess.String(),
			ObjectType: corepermission.Offer.String(),
		}, {
			GrantTo:    everyoneUUID,
			GrantOn:    offerUUID.String(),
			AccessType: corepermission.ReadAccess.String(),
			ObjectType: corepermission.Offer.String(),
		},
	}
	mc := tc.NewMultiChecker()
	mc.AddExpr("_.UUID", tc.Not(tc.HasLen), 0)
	c.Check(obtainedPermissions, tc.UnorderedMatch[[]permission](mc), expectedPermissions)
}

func (s *controllerOfferSuite) TestCreateOfferAccessEveryoneMissing(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	ownerUUID := uuid.MustNewUUID()
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)

	// Act
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*: user not found`)
}

func (s *controllerOfferSuite) TestCreateOfferAccessOwnerMissing(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	ownerUUID := uuid.MustNewUUID()

	// Act
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*: user not found`)
}

func (s *controllerOfferSuite) TestGetUserUUIDByName(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	userUUID := uuid.MustNewUUID()
	userName := usertesting.GenNewName(c, "fred")
	s.ensureUser(c, userUUID.String(), userName.Name(), userUUID.String(), false, false, false)

	// Act
	obtainedUserUUID, err := st.GetUserUUIDByName(c.Context(), userName)

	// Arrange
	c.Assert(err, tc.IsNil)
	c.Assert(obtainedUserUUID.String(), tc.Equals, userUUID.String())
}

func (s *controllerOfferSuite) TestGetUserUUIDByNameRemoved(c *tc.C) {
	s.testGetUserUUIDByNameNotFound(c, true, false, "user not found")
}

func (s *controllerOfferSuite) TestGetUserUUIDByNameDisabled(c *tc.C) {
	s.testGetUserUUIDByNameNotFound(c, false, true, "user authentication disabled")
}

func (s *controllerOfferSuite) testGetUserUUIDByNameNotFound(c *tc.C, removed, disabled bool, errMsg string) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	userUUID := uuid.MustNewUUID()
	userName := usertesting.GenNewName(c, "fred")
	s.ensureUser(c, userUUID.String(), userName.Name(), userUUID.String(), false, removed, disabled)

	// Act
	_, err := st.GetUserUUIDByName(c.Context(), userName)

	// Arrange
	c.Assert(err, tc.ErrorMatches, fmt.Sprintf(`.*: %s`, errMsg))
}

func (s *controllerOfferSuite) TestGetOfferUUIDsForUsersWithConsume(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange:
	// Create two offers. Add consume permissions for a new user.

	// Create an offer permission with the owner
	ownerUUID := uuid.MustNewUUID()
	everyoneUUID := "567"
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)
	s.ensureUser(c, everyoneUUID, corepermission.EveryoneUserName.String(), ownerUUID.String(), true, false, false)
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Create second offer permission with the same owner
	ownerPermissionUUIDTwo := uuid.MustNewUUID()
	offerUUIDTwo := tc.Must(c, offer.NewUUID)
	err = st.CreateOfferAccess(c.Context(), ownerPermissionUUIDTwo, offerUUIDTwo, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Add a new user with consume permission on the second offer
	userUUIDTwo := uuid.MustNewUUID().String()
	s.ensureUser(c, userUUIDTwo, "fred", ownerUUID.String(), false, false, false)
	s.addOfferPermission(c, userUUIDTwo, offerUUIDTwo.String(), 2)

	// Act
	obtained, err := st.GetOfferUUIDsForUsersWithConsume(c.Context(), []string{"fred"})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained, tc.SameContents, []string{offerUUIDTwo.String()})
}

func (s *controllerOfferSuite) TestGetOfferUUIDsForUsersWithConsumeNoOffers(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange:
	// Create an offer permission with the owner
	ownerUUID := uuid.MustNewUUID()
	everyoneUUID := "567"
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)
	s.ensureUser(c, everyoneUUID, corepermission.EveryoneUserName.String(), ownerUUID.String(), true, false, false)
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Create second offer permission with the same owner
	ownerPermissionUUIDTwo := uuid.MustNewUUID()
	offerUUIDTwo := tc.Must(c, offer.NewUUID)
	err = st.CreateOfferAccess(c.Context(), ownerPermissionUUIDTwo, offerUUIDTwo, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Act: try to find the offer for a user which does not exist.
	obtained, err := st.GetOfferUUIDsForUsersWithConsume(c.Context(), []string{"unknown"})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained, tc.SameContents, []string{})
}

func (s *controllerOfferSuite) TestGetUsersForOfferUUIDs(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	// Create an offer permission with the owner
	ownerUUID := uuid.MustNewUUID()
	everyoneUUID := "567"
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)
	s.ensureUser(c, everyoneUUID, corepermission.EveryoneUserName.String(), ownerUUID.String(), true, false, false)
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Add two users with different permissions on the offer.
	// userOne has read permissions.
	// userTwo has consume permissions.
	userUUIDOne := uuid.MustNewUUID().String()
	s.ensureUser(c, userUUIDOne, "sam", ownerUUID.String(), false, false, false)
	s.addOfferPermission(c, userUUIDOne, offerUUID.String(), 0)
	userUUIDTwo := uuid.MustNewUUID().String()
	s.ensureUser(c, userUUIDTwo, "fred", ownerUUID.String(), false, false, false)
	s.addOfferPermission(c, userUUIDTwo, offerUUID.String(), 2)

	// Act
	result, err := st.GetUsersForOfferUUIDs(c.Context(), []string{offerUUID.String()})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 1)
	resultNames, ok := result[offerUUID.String()]
	c.Check(ok, tc.Equals, true)
	c.Assert(resultNames, tc.SameContents, []crossmodelrelation.OfferUser{
		{Name: "sam", DisplayName: "sam", Access: "read"},
		{Name: "admin", DisplayName: "admin", Access: "admin"},
		{Name: "fred", DisplayName: "fred", Access: "consume"},
	})
}

func (s *controllerOfferSuite) TestGetUsersForOfferUUIDsNoUsers(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	// Create an offer permission with the owner
	ownerUUID := uuid.MustNewUUID()
	everyoneUUID := "567"
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)
	s.ensureUser(c, everyoneUUID, corepermission.EveryoneUserName.String(), ownerUUID.String(), true, false, false)
	ownerPermissionUUID := uuid.MustNewUUID()
	offerUUID := tc.Must(c, offer.NewUUID)
	err := st.CreateOfferAccess(c.Context(), ownerPermissionUUID, offerUUID, ownerUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Remove permissions of the offer owner.
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM permission WHERE object_type_id = 3`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	result, err := st.GetUsersForOfferUUIDs(c.Context(), []string{offerUUID.String()})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	resultOfferNames, ok := result[offerUUID.String()]
	c.Check(ok, tc.Equals, true, tc.Commentf("%+v", resultOfferNames))
	c.Assert(resultOfferNames, tc.SameContents, []crossmodelrelation.OfferUser{})
}

func (s *controllerOfferSuite) ensureUser(c *tc.C, userUUID, name, createdByUUID string, external, removed, disabled bool) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, userUUID, name, name, external, removed, createdByUUID, time.Now())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO user_authentication (user_uuid, disabled)
			VALUES ($1, $2)
		`, userUUID, disabled)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *controllerOfferSuite) addOfferPermission(c *tc.C, userUUID, offerUUID string, accessType int) string {
	permissionUUID := uuid.MustNewUUID().String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO permission (uuid, access_type_id, object_type_id, grant_to, grant_on)
			VALUES ($1, $2, $3, $4, $5)
		`, permissionUUID, accessType, 3, userUUID, offerUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return permissionUUID
}

// addPermission inserts a permission row for the given user with the
// provided access and object type ids. The grant_on value is the target
// the permission is granted on, e.g. a controller or model UUID.
func (s *controllerOfferSuite) addPermission(c *tc.C, userUUID, grantOn string, accessTypeID, objectTypeTypeID int) string {
	permissionUUID := uuid.MustNewUUID().String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO permission (uuid, access_type_id, object_type_id, grant_to, grant_on)
			VALUES ($1, $2, $3, $4, $5)
		`, permissionUUID, accessTypeID, objectTypeTypeID, userUUID, grantOn)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return permissionUUID
}

func (s *controllerOfferSuite) readPermissions(c *tc.C) []permission {
	rows, err := s.DB().QueryContext(c.Context(), `SELECT * FROM v_permission`)
	c.Assert(err, tc.IsNil)
	defer func() { _ = rows.Close() }()
	foundPermissions := []permission{}
	for rows.Next() {
		var p permission
		err = rows.Scan(&p.UUID, &p.GrantOn, &p.GrantTo, &p.AccessType, &p.ObjectType)
		c.Assert(err, tc.IsNil)
		foundPermissions = append(foundPermissions, p)
	}
	return foundPermissions
}

// setupUpdateOfferPermission seeds an admin user (used as the creator of
// all other users) and a target user, returning the target user's name
// and UUID.
func (s *controllerOfferSuite) setupUpdateOfferPermission(c *tc.C) (coreuser.Name, string) {
	ownerUUID := uuid.MustNewUUID()
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)

	userName := usertesting.GenNewName(c, "fred")
	userUUID := uuid.MustNewUUID().String()
	s.ensureUser(c, userUUID, userName.Name(), ownerUUID.String(), false, false, false)
	return userName, userUUID
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionGrantNewUser(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Grant,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].UUID, tc.Not(tc.Equals), "")
	c.Check(obtained[0].GrantTo, tc.Equals, userUUID)
	c.Check(obtained[0].GrantOn, tc.Equals, offerUUID.String())
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ConsumeAccess.String())
	c.Check(obtained[0].ObjectType, tc.Equals, corepermission.Offer.String())
}

// TestUpdateOfferPermissionGrantNewUserUUID tests that the permission
// UUID supplied by the service layer is persisted when a new permission
// is inserted.
func (s *controllerOfferSuite) TestUpdateOfferPermissionGrantNewUserUUID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	userName, _ := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Grant,
	}
	permissionUUID := uuid.MustNewUUID().String()

	// Act
	err := st.UpdateOfferPermission(c.Context(), permissionUUID, args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].UUID, tc.Equals, permissionUUID)
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionGrantUpgrade(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user already has read access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 0 /* read */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Grant,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ConsumeAccess.String())
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionGrantEqual(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user already has consume access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 2 /* consume */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Grant,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, accesserrors.PermissionAccessGreater)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ConsumeAccess.String())
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionGrantLower(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user already has consume access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 2 /* consume */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ReadAccess,
		Change:    corepermission.Grant,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, accesserrors.PermissionAccessGreater)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ConsumeAccess.String())
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionRevokeConsume(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user has consume access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 2 /* consume */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Revoke,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert: revoking consume downgrades the user to read.
	c.Assert(err, tc.ErrorIsNil)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ReadAccess.String())
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionRevokeAdmin(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user has admin access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 3 /* admin */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.AdminAccess,
		Change:    corepermission.Revoke,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert: revoking admin downgrades the user to consume.
	c.Assert(err, tc.ErrorIsNil)
	obtained := s.readPermissions(c)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].AccessType, tc.Equals, corepermission.ConsumeAccess.String())
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionRevokeRead(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: the user has read access on the offer.
	userName, userUUID := s.setupUpdateOfferPermission(c)
	offerUUID := tc.Must(c, offer.NewUUID)
	s.addOfferPermission(c, userUUID, offerUUID.String(), 0 /* read */)

	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ReadAccess,
		Change:    corepermission.Revoke,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert: revoking read removes the permission entirely.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.readPermissions(c), tc.HasLen, 0)
}

func (s *controllerOfferSuite) TestUpdateOfferPermissionUserNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange: no users are seeded.
	userName := usertesting.GenNewName(c, "ghost")
	offerUUID := tc.Must(c, offer.NewUUID)
	args := crossmodelrelation.UpdateOfferPermissionArgs{
		Username:  userName,
		OfferUUID: offerUUID.String(),
		Access:    corepermission.ConsumeAccess,
		Change:    corepermission.Grant,
	}

	// Act
	err := st.UpdateOfferPermission(c.Context(), uuid.MustNewUUID().String(), args)

	// Assert
	c.Assert(err, tc.ErrorMatches, `looking up user "ghost": "ghost": user not found`)
}

func (s *controllerOfferSuite) TestIsUserControllerOrModelAdmin(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Arrange
	// An admin user is required as the creator of all other users.
	ownerUUID := uuid.MustNewUUID()
	s.ensureUser(c, ownerUUID.String(), "admin", ownerUUID.String(), false, false, false)

	modelUUID := tc.Must(c, coremodel.NewUUID)
	otherModelUUID := tc.Must(c, coremodel.NewUUID)

	// Access and object type ids from the controller schema:
	// access types 3 (admin) and 6 (superuser),
	// object types 1 (controller) and 2 (model).
	const (
		adminAccessID     = 3
		superuserAccessID = 6
		controllerTypeID  = 1
		modelTypeID       = 2
	)

	newUser := func(c *tc.C, name string, removed, disabled bool) (coreuser.Name, string) {
		userUUID := uuid.MustNewUUID().String()
		s.ensureUser(c, userUUID, name, ownerUUID.String(), false, removed, disabled)
		return usertesting.GenNewName(c, name), userUUID
	}

	tests := []struct {
		summary string
		seed    func(c *tc.C) coreuser.Name
		isAdmin bool
	}{{
		summary: "user with no permissions",
		seed: func(c *tc.C) coreuser.Name {
			name, _ := newUser(c, "fred", false, false)
			return name
		},
	}, {
		summary: "controller superuser",
		seed: func(c *tc.C) coreuser.Name {
			name, userUUID := newUser(c, "super", false, false)
			s.addPermission(c, userUUID, s.controllerUUID, superuserAccessID, controllerTypeID)
			return name
		},
		isAdmin: true,
	}, {
		summary: "model admin",
		seed: func(c *tc.C) coreuser.Name {
			name, userUUID := newUser(c, "modeladmin", false, false)
			s.addPermission(c, userUUID, modelUUID.String(), adminAccessID, modelTypeID)
			return name
		},
		isAdmin: true,
	}, {
		summary: "admin on a different model",
		seed: func(c *tc.C) coreuser.Name {
			name, userUUID := newUser(c, "otheradmin", false, false)
			s.addPermission(c, userUUID, otherModelUUID.String(), adminAccessID, modelTypeID)
			return name
		},
	}, {
		summary: "disabled model admin",
		seed: func(c *tc.C) coreuser.Name {
			name, userUUID := newUser(c, "disabledadmin", false, true)
			s.addPermission(c, userUUID, modelUUID.String(), adminAccessID, modelTypeID)
			return name
		},
	}, {
		summary: "removed superuser",
		seed: func(c *tc.C) coreuser.Name {
			name, userUUID := newUser(c, "removedsuper", true, false)
			s.addPermission(c, userUUID, s.controllerUUID, superuserAccessID, controllerTypeID)
			return name
		},
	}, {
		summary: "unknown user",
		seed: func(c *tc.C) coreuser.Name {
			return usertesting.GenNewName(c, "ghost")
		},
	}}

	for _, test := range tests {
		c.Logf("Test case: %s", test.summary)
		userName := test.seed(c)

		// Act
		isAdmin, err := st.IsUserControllerOrModelAdmin(c.Context(), userName, modelUUID)

		// Assert
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isAdmin, tc.Equals, test.isAdmin)
	}
}

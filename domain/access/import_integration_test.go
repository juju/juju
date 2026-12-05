// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package access_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/description/v12"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/model"
	coremodelmigration "github.com/juju/juju/core/modelmigration"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/user"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/modelmigration"
	"github.com/juju/juju/domain/access/service"
	"github.com/juju/juju/domain/access/state"
	migrationtesting "github.com/juju/juju/domain/modelmigration/testing"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type importSuite struct {
	schematesting.ControllerSuite

	coordinator *coremodelmigration.Coordinator
	scope       coremodelmigration.Scope
	svc         *service.Service

	modelUUID              model.UUID
	adminUserUUID          user.UUID
	controllerPermissionID permission.ID
}

func TestImportSuite(t *testing.T) {
	tc.Run(t, &importSuite{})
}

func (s *importSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)
	controllerUUID := s.SeedControllerUUID(c)

	s.controllerPermissionID, _ = permission.ParseTagForID(names.NewControllerTag(controllerUUID))
	s.adminUserUUID = tc.Must(c, user.NewUUID)
	s.modelUUID = tc.Must(c, model.NewUUID)

	s.coordinator = coremodelmigration.NewCoordinator(loggertesting.WrapCheckLog(c))

	controllerFactory := func(context.Context) (database.TxnRunner, error) {
		return s.ControllerTxnRunner(), nil
	}

	s.scope = coremodelmigration.NewScope(controllerFactory, nil, nil, nil, s.modelUUID)
	s.svc = service.NewService(
		state.NewState(controllerFactory, clock.WallClock, loggertesting.WrapCheckLog(c)), clock.WallClock,
	)

	adminUserName, _ := user.NewName("admin")
	_, _, _ = s.svc.AddUser(c.Context(), service.AddUserArg{
		UUID:        s.adminUserUUID,
		Name:        adminUserName,
		CreatorUUID: s.adminUserUUID,
		Permission: permission.AccessSpec{
			Target: s.controllerPermissionID,
			Access: permission.SuperuserAccess,
		},
	})

	c.Cleanup(func() {
		s.coordinator = nil
		s.svc = nil
		s.scope = coremodelmigration.Scope{}
		s.modelUUID = ""
		s.adminUserUUID = ""
		s.controllerPermissionID = permission.ID{}
	})
}

func (s *importSuite) TestOfferPermissionImport(c *tc.C) {
	// Arrange
	s.seedEveryoneExternalUser(c)
	modelmigration.RegisterOfferAccessImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Arrange: add users on which offer permissions are set.
	joeUserUUID := s.addUserToController(c, "joe", permission.LoginAccess)
	simonUserUUID := s.addUserToController(c, "simon", permission.LoginAccess)
	externalUser, err := user.NewName("existing@external")
	c.Assert(err, tc.ErrorIsNil)
	s.addExternalUserToController(c, externalUser, "Existing external user")

	// Arrange: set up the import data
	desc := description.NewModel(description.ModelArgs{
		Type: string(model.IAAS),
		Config: map[string]any{
			config.UUIDKey: s.modelUUID.String()},
	})
	appName := "foo"
	app := desc.AddApplication(description.ApplicationArgs{
		Name:     appName,
		CharmURL: "ch:foo-1",
	})
	app.SetStatus(description.StatusArgs{Value: "active"})
	offerOneUUID := tc.Must(c, uuid.NewUUID).String()
	offerOneName := "foo"
	app.AddOffer(description.ApplicationOfferArgs{
		OfferUUID:              offerOneUUID,
		OfferName:              offerOneName,
		Endpoints:              map[string]string{"db": "db"},
		ApplicationName:        appName,
		ApplicationDescription: "Database",
		ACL: map[string]string{
			"admin": "admin",
			"joe":   "consume",
			"simon": "read",
		},
	})
	offerTwoUUID := tc.Must(c, uuid.NewUUID).String()
	offerTwoName := "agent"
	app.AddOffer(description.ApplicationOfferArgs{
		OfferUUID:              offerTwoUUID,
		OfferName:              offerTwoName,
		Endpoints:              map[string]string{"cos-agent": "cos-agent"},
		ApplicationName:        appName,
		ApplicationDescription: "Monitoring agent",
		ACL: map[string]string{
			"simon": "admin",
		},
	})
	data, err := description.Serialize(desc)
	c.Assert(err, tc.ErrorIsNil)
	desc, err = description.Deserialize(data)
	c.Assert(err, tc.ErrorIsNil)

	// Act
	err = s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	obtainedOfferPermissions := s.getPermissions(c, "v_permission_offer")
	c.Check(obtainedOfferPermissions, tc.SameContents, []userAccess{
		{GrantTo: s.adminUserUUID.String(), GrantOn: offerOneUUID, AccessType: "admin"},
		{GrantTo: joeUserUUID, GrantOn: offerOneUUID, AccessType: "consume"},
		{GrantTo: simonUserUUID, GrantOn: offerOneUUID, AccessType: "read"},
		{GrantTo: simonUserUUID, GrantOn: offerTwoUUID, AccessType: "admin"},
	})

	unknownUser, err := user.NewName("unknown@external")
	c.Assert(err, tc.ErrorIsNil)
	for _, offerUUID := range []string{offerOneUUID, offerTwoUUID} {
		for _, subject := range []user.Name{externalUser, unknownUser} {
			_, err := s.svc.ReadUserAccessLevelForTarget(c.Context(), subject,
				permission.ID{ObjectType: permission.Offer, Key: offerUUID})
			c.Check(err, tc.ErrorIs, accesserrors.AccessNotFound)
		}
	}
}

func (s *importSuite) TestOfferPermissionRollback(c *tc.C) {
	// Arrange:
	modelmigration.RegisterOfferAccessImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))
	migrationtesting.RegisterFailingImport(s.coordinator)

	// Arrange: add users on which offer permissions are set.
	s.addUserToController(c, "joe", permission.LoginAccess)
	s.addUserToController(c, "simon", permission.LoginAccess)

	// Arrange: set up the import data
	desc := description.NewModel(description.ModelArgs{
		Type: string(model.IAAS),
		Config: map[string]any{
			config.UUIDKey: s.modelUUID.String()},
	})
	appName := "foo"
	app := desc.AddApplication(description.ApplicationArgs{
		Name: appName,
	})
	offerOneUUID := tc.Must(c, uuid.NewUUID).String()
	offerOneName := "foo"
	app.AddOffer(description.ApplicationOfferArgs{
		OfferUUID:       offerOneUUID,
		OfferName:       offerOneName,
		Endpoints:       map[string]string{"db": "db"},
		ApplicationName: appName,
		ACL: map[string]string{
			"admin": "admin",
			"joe":   "consume",
			"simon": "read",
		},
	})
	offerTwoUUID := tc.Must(c, uuid.NewUUID).String()
	offerTwoName := "agent"
	app.AddOffer(description.ApplicationOfferArgs{
		OfferUUID:       offerTwoUUID,
		OfferName:       offerTwoName,
		Endpoints:       map[string]string{"cos-agent": "cos-agent"},
		ApplicationName: appName,
		ACL: map[string]string{
			"simon": "admin",
		},
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Check(err, tc.ErrorIs, migrationtesting.IntentionalImportFailure)
	s.checkRowCount(c, "v_permission_offer", 0)
}

func (s *importSuite) TestPermissionImport(c *tc.C) {
	// Arrange
	s.seedModel(c)
	modelmigration.RegisterImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Arrange: add users on which model permissions are set.
	joeUserUUID := s.addUserToController(c, "joe", permission.LoginAccess)
	simonUserUUID := s.addUserToController(c, "simon", permission.LoginAccess)

	// Arrange: set up the import data
	desc := description.NewModel(description.ModelArgs{
		Owner: "admin",
		Type:  string(model.IAAS),
		Config: map[string]any{
			config.NameKey: "test-me",
			config.UUIDKey: s.modelUUID.String()},
	})
	desc.AddUser(description.UserArgs{
		Name:           "joe",
		CreatedBy:      "admin",
		DateCreated:    time.Now(),
		LastConnection: time.Now(),
		Access:         "write",
	})
	desc.AddUser(description.UserArgs{
		Name:           "simon",
		CreatedBy:      "admin",
		DateCreated:    time.Now(),
		LastConnection: time.Now(),
		Access:         "admin",
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	obtainedOfferPermissions := s.getPermissions(c, "v_permission_model")
	c.Check(obtainedOfferPermissions, tc.SameContents, []userAccess{
		{GrantTo: joeUserUUID, GrantOn: s.modelUUID.String(), AccessType: "write"},
		{GrantTo: simonUserUUID, GrantOn: s.modelUUID.String(), AccessType: "admin"},
	})
}

func (s *importSuite) seedModel(c *tc.C) {
	cloudUUID := tc.Must(c, uuid.NewUUID).String()
	credUUID := tc.Must(c, uuid.NewUUID).String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
			VALUES ($1, $2, 7, 'test-endpoint', true)
		`, cloudUUID, "test-cloud")
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id)
			VALUES ($1, 0), ($2, 2)
		`, cloudUUID, cloudUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid)
			VALUES ($1, $2, $3, $4, 'foobar', false, false)
		`, credUUID, cloudUUID, 0, s.adminUserUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO model (uuid, name, qualifier, model_type_id, life_id, cloud_uuid)
			VALUES ($1, 'test', 'prod', 0, 0, $2)
		`, s.modelUUID.String(), cloudUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *importSuite) addUserToController(c *tc.C, name string, access permission.Access) string {
	userName, _ := user.NewName(name)
	userUUID, _, _ := s.svc.AddUser(c.Context(), service.AddUserArg{
		Name:        userName,
		CreatorUUID: s.adminUserUUID,
		Permission: permission.AccessSpec{
			Target: s.controllerPermissionID,
			Access: access,
		},
	})
	return userUUID.String()
}

// seedEveryoneExternalUser inserts the special everyone@external user into the
// controller database. This user is normally created during controller
// bootstrap and is required as the creator when importing external users.
func (s *importSuite) seedEveryoneExternalUser(c *tc.C) {
	everyoneName, err := user.NewName("everyone@external")
	c.Assert(err, tc.ErrorIsNil)
	everyoneUUID, err := user.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	st := state.NewState(func(context.Context) (database.TxnRunner, error) {
		return s.ControllerTxnRunner(), nil
	}, clock.WallClock, loggertesting.WrapCheckLog(c))
	err = st.AddUser(c.Context(), everyoneUUID, everyoneName, "everyone@external", true, s.adminUserUUID)
	c.Assert(err, tc.ErrorIsNil)
}

// addExternalUserToController creates an external user on the target
// controller and returns its UUID string. It requires everyone@external to
// already exist (call seedEveryoneExternalUser first).
func (s *importSuite) addExternalUserToController(c *tc.C, name user.Name, displayName string) string {
	everyoneName, _ := user.NewName("everyone@external")
	everyoneUUID, err := s.svc.GetUserUUIDByName(c.Context(), everyoneName)
	c.Assert(err, tc.ErrorIsNil)

	extUUID, err := user.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	st := state.NewState(func(context.Context) (database.TxnRunner, error) {
		return s.ControllerTxnRunner(), nil
	}, clock.WallClock, loggertesting.WrapCheckLog(c))
	err = st.AddUserWithCreatedAt(
		c.Context(), extUUID, name, displayName, everyoneUUID, time.Now().UTC(),
	)
	c.Assert(err, tc.ErrorIsNil)
	return extUUID.String()
}

// TestPermissionImportWithExternalUser verifies that external users referenced
// in an imported model description are automatically created on the target
// controller (if they do not already exist) and are granted the correct model
// permission.
func (s *importSuite) TestPermissionImportWithExternalUser(c *tc.C) {
	// Arrange
	s.seedModel(c)
	s.seedEveryoneExternalUser(c)
	modelmigration.RegisterExternalUsersImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))
	modelmigration.RegisterImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	extUserName, _ := user.NewName("bob@external")
	displayName := "Bob External"
	dateCreated := time.Now().Add(-48 * time.Hour).Truncate(time.Second).UTC()

	desc := description.NewModel(description.ModelArgs{
		Owner: "admin",
		Type:  string(model.IAAS),
		Config: map[string]any{
			config.NameKey: "test-me",
			config.UUIDKey: s.modelUUID.String(),
		},
	})
	desc.AddUser(description.UserArgs{
		Name:           extUserName.Name(),
		DisplayName:    displayName,
		CreatedBy:      "admin",
		DateCreated:    dateCreated,
		LastConnection: time.Now(),
		Access:         "write",
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	// The external user must have been created on the controller.
	got, err := s.svc.GetUserByName(c.Context(), extUserName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.Name, tc.Equals, extUserName)
	c.Check(got.DisplayName, tc.Equals, displayName)
	c.Check(got.CreatedAt.UTC(), tc.Equals, dateCreated)

	// The external user must have the right model permission.
	permissions := s.getPermissions(c, "v_permission_model")
	c.Check(permissions, tc.SameContents, []userAccess{
		{GrantTo: got.UUID.String(), GrantOn: s.modelUUID.String(), AccessType: "write"},
	})
}

// TestPermissionImportExternalUserAlreadyExists verifies that when an external
// user referenced in an imported model description already exists on the target
// controller, the import silently skips re-creating the user and still grants
// the model permission correctly.
func (s *importSuite) TestPermissionImportExternalUserAlreadyExists(c *tc.C) {
	// Arrange
	s.seedModel(c)
	s.seedEveryoneExternalUser(c)
	modelmigration.RegisterExternalUsersImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))
	modelmigration.RegisterImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Pre-create the external user on the controller.
	extUserName, _ := user.NewName("alice@external")
	existingUUID := s.addExternalUserToController(c, extUserName, "Alice")

	desc := description.NewModel(description.ModelArgs{
		Owner: "admin",
		Type:  string(model.IAAS),
		Config: map[string]any{
			config.NameKey: "test-me",
			config.UUIDKey: s.modelUUID.String(),
		},
	})
	desc.AddUser(description.UserArgs{
		Name:           extUserName.Name(),
		DisplayName:    "Alice (migrated)",
		CreatedBy:      "admin",
		DateCreated:    time.Now(),
		LastConnection: time.Now(),
		Access:         "admin",
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert: import succeeds without error.
	c.Assert(err, tc.ErrorIsNil)

	// The user record must be unchanged (pre-existing user is kept as-is).
	got, err := s.svc.GetUserByName(c.Context(), extUserName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.UUID.String(), tc.Equals, existingUUID)

	// The external user must have the right model permission.
	permissions := s.getPermissions(c, "v_permission_model")
	c.Check(permissions, tc.SameContents, []userAccess{
		{GrantTo: existingUUID, GrantOn: s.modelUUID.String(), AccessType: "admin"},
	})
}

// TestPermissionImportWithMultipleExternalUsers verifies that multiple external
// users referenced in an imported model description are all created and granted
// the correct model permissions in a single import.
func (s *importSuite) TestPermissionImportWithMultipleExternalUsers(c *tc.C) {
	// Arrange
	s.seedModel(c)
	s.seedEveryoneExternalUser(c)
	modelmigration.RegisterExternalUsersImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))
	modelmigration.RegisterImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	bob, _ := user.NewName("bob@external")
	carol, _ := user.NewName("carol@external")
	dateCreated := time.Now().Add(-24 * time.Hour)

	desc := description.NewModel(description.ModelArgs{
		Owner: "admin",
		Type:  string(model.IAAS),
		Config: map[string]any{
			config.NameKey: "test-me",
			config.UUIDKey: s.modelUUID.String(),
		},
	})
	desc.AddUser(description.UserArgs{
		Name:           bob.Name(),
		DisplayName:    "Bob",
		CreatedBy:      "admin",
		DateCreated:    dateCreated,
		LastConnection: time.Now(),
		Access:         "write",
	})
	desc.AddUser(description.UserArgs{
		Name:           carol.Name(),
		DisplayName:    "Carol",
		CreatedBy:      "admin",
		DateCreated:    dateCreated,
		LastConnection: time.Now(),
		Access:         "read",
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	gotBob, err := s.svc.GetUserByName(c.Context(), bob)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotBob.DisplayName, tc.Equals, "Bob")

	gotCarol, err := s.svc.GetUserByName(c.Context(), carol)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotCarol.DisplayName, tc.Equals, "Carol")

	permissions := s.getPermissions(c, "v_permission_model")
	c.Check(permissions, tc.SameContents, []userAccess{
		{GrantTo: gotBob.UUID.String(), GrantOn: s.modelUUID.String(), AccessType: "write"},
		{GrantTo: gotCarol.UUID.String(), GrantOn: s.modelUUID.String(), AccessType: "read"},
	})
}

// TestPermissionImportMixedLocalAndExternalUsers verifies that when an imported
// model has both local and external users, external users are created while
// local users (who must already exist) are only granted permissions.
func (s *importSuite) TestPermissionImportMixedLocalAndExternalUsers(c *tc.C) {
	// Arrange
	s.seedModel(c)
	s.seedEveryoneExternalUser(c)
	modelmigration.RegisterExternalUsersImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))
	modelmigration.RegisterImport(s.coordinator, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Local user pre-exists on the target controller.
	joeUUID := s.addUserToController(c, "joe", permission.LoginAccess)

	extUserName, _ := user.NewName("bob@external")
	dateCreated := time.Now().Add(-24 * time.Hour)

	desc := description.NewModel(description.ModelArgs{
		Owner: "admin",
		Type:  string(model.IAAS),
		Config: map[string]any{
			config.NameKey: "test-me",
			config.UUIDKey: s.modelUUID.String(),
		},
	})
	desc.AddUser(description.UserArgs{
		Name:           "joe",
		CreatedBy:      "admin",
		DateCreated:    dateCreated,
		LastConnection: time.Now(),
		Access:         "write",
	})
	desc.AddUser(description.UserArgs{
		Name:           extUserName.Name(),
		DisplayName:    "Bob External",
		CreatedBy:      "admin",
		DateCreated:    dateCreated,
		LastConnection: time.Now(),
		Access:         "read",
	})

	// Act
	err := s.coordinator.Perform(c.Context(), s.scope, desc)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	gotBob, err := s.svc.GetUserByName(c.Context(), extUserName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotBob.DisplayName, tc.Equals, "Bob External")

	permissions := s.getPermissions(c, "v_permission_model")
	c.Check(permissions, tc.SameContents, []userAccess{
		{GrantTo: joeUUID, GrantOn: s.modelUUID.String(), AccessType: "write"},
		{GrantTo: gotBob.UUID.String(), GrantOn: s.modelUUID.String(), AccessType: "read"},
	})
}

type userAccess struct {
	GrantOn    string `db:"grant_on"`
	GrantTo    string `db:"grant_to"`
	AccessType string `db:"access_type"`
}

// getPermissions queries permissions from the given view and returns all rows.
func (s *importSuite) getPermissions(c *tc.C, view string) []userAccess {
	stmt, err := sqlair.Prepare(fmt.Sprintf(`
SELECT * AS &userAccess.*
FROM %s
`, view), userAccess{})
	c.Assert(err, tc.ErrorIsNil)

	var access []userAccess

	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, stmt).GetAll(&access)
	})

	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) getting permissions from %s: %s",
		view, errors.ErrorStack(err)))
	return access
}

// checkRowCount checks that the given table has the expected number of rows.
func (s *importSuite) checkRowCount(c *tc.C, table string, expected int) {
	obtained := -1
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		query := fmt.Sprintf("SELECT COUNT(*) FROM %s", table)
		return tx.QueryRowContext(ctx, query).Scan(&obtained)
	})
	c.Assert(err, tc.IsNil, tc.Commentf("counting rows in table %q", table))
	c.Check(obtained, tc.Equals, expected, tc.Commentf("count of %q rows", table))
}

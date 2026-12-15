// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"

	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	"github.com/juju/juju/core/user"
	"github.com/juju/juju/domain"
	accesserrors "github.com/juju/juju/domain/access/errors"
	accessinternal "github.com/juju/juju/domain/access/internal"
	modelerrors "github.com/juju/juju/domain/model/errors"
	"github.com/juju/juju/internal/auth"
	internaldatabase "github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
	internaluuid "github.com/juju/juju/internal/uuid"
)

// UserState represents a type for interacting with the underlying state.
type UserState struct {
	*domain.StateBase

	clock clock.Clock
}

// NewUserState returns a new State for interacting with the underlying state.
func NewUserState(factory database.TxnRunnerFactory, clock clock.Clock) *UserState {
	return &UserState{
		StateBase: domain.NewStateBase(factory),
		clock:     clock,
	}
}

// EnsureExternalUser ensures that the given external user exists in the
// database, creating them if necessary.
// If the user already exists, this is a no-op.
func (st *UserState) EnsureExternalUser(ctx context.Context, subject user.Name) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	userUUID, err := user.NewUUID()
	if err != nil {
		return errors.Errorf("generating user UUID: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// Get the UUID of everyone@external to use as the creator.
		creatorUUID, err := GetUserUUIDByName(ctx, tx, permission.EveryoneUserName)
		if errors.Is(err, accesserrors.UserNotFound) {
			return errors.Errorf("%q (should be added on bootstrap): %w", permission.EveryoneUserName, accesserrors.UserNotFound)
		} else if err != nil {
			return errors.Capture(err)
		}

		err = AddUser(ctx, tx, userUUID, subject, subject.Name(), true, creatorUUID, st.clock.Now().UTC())
		if errors.Is(err, accesserrors.UserAlreadyExists) {
			// User already exists — this is the expected path for
			// returning users and also handles the race condition
			// of two concurrent logins for the same new user.
			return nil
		}
		return err
	})
	if err != nil {
		return errors.Errorf("ensuring external user %q: %w", subject, err)
	}
	return nil
}

// AddUser adds a new user to the database and enables the user.
// If the user already exists an error that satisfies
// [accesserrors.UserAlreadyExists] will be returned. If the creator does not
// exist an error that satisfies [accesserrors.UserCreatorUUIDNotFound] will
// be returned.
func (st *UserState) AddUser(
	ctx context.Context,
	uuid user.UUID,
	name user.Name,
	displayName string,
	external bool,
	creatorUUID user.UUID,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}
	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(AddUser(ctx, tx, uuid, name, displayName, external, creatorUUID, st.clock.Now().UTC()))
	})
}

// AddUserWithPermission will add a new user and a permission to the database.
// If the user already exists, an error that satisfies
// [accesserrors.UserAlreadyExists] will be returned. If the creator does not
// exist, an error that satisfies [accesserrors.UserCreatorUUIDNotFound] will be
// returned.
func (st *UserState) AddUserWithPermission(
	ctx context.Context,
	uuid user.UUID,
	name user.Name,
	displayName string,
	external bool,
	creatorUUID user.UUID,
	permission permission.AccessSpec,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(AddUserWithPermission(ctx, tx, uuid, name, displayName, external, creatorUUID,
			permission, st.clock.Now().UTC()))
	})
}

// AddUserWithCreatedAt adds a new user with a specific creation date to the
// database, preserving the original creation timestamp. This is primarily used
// when importing external users during model migration.
// The following error types are possible from this function:
//   - [accesserrors.UserAlreadyExists]: If a user with the supplied name already
//     exists.
//   - [accesserrors.UserCreatorUUIDNotFound]: If the creator supplied for the
//     user does not exist.
func (st *UserState) AddUserWithCreatedAt(
	ctx context.Context,
	uuid user.UUID,
	name user.Name,
	displayName string,
	creatorUUID user.UUID,
	createdAt time.Time,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(AddUser(ctx, tx, uuid, name, displayName, true, creatorUUID, createdAt))
	})
}

// AddUserWithPasswordHash will add a new user to the database with the provided
// password hash and salt. If the user already exists, an error that satisfies
// [accesserrors.UserAlreadyExists] will be returned. If the creator does not
// exist that satisfies [accesserrors.UserCreatorUUIDNotFound] will be returned.
func (st *UserState) AddUserWithPasswordHash(
	ctx context.Context,
	uuid user.UUID,
	name user.Name,
	displayName string,
	creatorUUID user.UUID,
	permission permission.AccessSpec,
	passwordHash string,
	salt []byte,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(AddUserWithPassword(ctx, tx, uuid, name, displayName, creatorUUID, permission,
			passwordHash, salt, st.clock.Now().UTC()))
	})
}

// AddUserWithActivationKey will add a new user to the database with the
// provided activation key. If the user already exists an error that satisfies
// [accesserrors.UserAlreadyExists] will be returned. if the users creator does
// not exist an error that satisfies [accesserrors.UserCreatorUUIDNotFound] will
// be returned.
func (st *UserState) AddUserWithActivationKey(
	ctx context.Context,
	uuid user.UUID,
	name user.Name,
	displayName string,
	creatorUUID user.UUID,
	permission permission.AccessSpec,
	activationKey []byte,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = AddUserWithPermission(ctx, tx, uuid, name, displayName, false, creatorUUID, permission, st.clock.Now().UTC())
		if err != nil {
			return errors.Capture(err)
		}
		return errors.Capture(setActivationKey(ctx, tx, name, activationKey))
	})
}

// GetAllUsers will retrieve all users with authentication information
// (last login, disabled) from the database. If no users exist an empty slice
// will be returned.
func (st *UserState) GetAllUsers(ctx context.Context, includeDisabled bool) ([]user.User, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Errorf("getting DB access: %w", err)
	}

	selectGetAllUsersStmt, err := st.Prepare(`
SELECT (u.uuid, u.name, u.display_name, u.created_by_uuid, u.created_at, u.disabled, ull.last_login) AS (&dbUser.*),
       creator.name AS &dbUser.created_by_name
FROM   v_user_auth u
       LEFT JOIN user AS creator
       ON        u.created_by_uuid = creator.uuid
       LEFT JOIN v_user_last_login AS ull
       ON        u.uuid = ull.user_uuid
WHERE  u.removed = false
`, dbUser{})
	if err != nil {
		return nil, errors.Errorf("preparing select getAllUsers query: %w", err)
	}

	var results []dbUser
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, selectGetAllUsersStmt).GetAll(&results)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting query results: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Errorf("getting all users: %w", err)
	}

	var usrs []user.User
	for _, result := range results {
		if !result.Disabled || includeDisabled {
			coreUser, err := result.toCoreUser()
			if err != nil {
				return nil, errors.Capture(err)
			}
			usrs = append(usrs, coreUser)
		}
	}

	return usrs, nil
}

// GetUser will retrieve the user with authentication information specified by
// UUID from the database. If the user does not exist an error that satisfies
// accesserrors.UserNotFound will be returned.
func (st *UserState) GetUser(ctx context.Context, uuid user.UUID) (user.User, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return user.User{}, errors.Errorf("getting DB access: %w", err)
	}

	var usr user.User
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		getUserQuery := `
SELECT (u.uuid,
       u.name,
       u.display_name,
       u.created_by_uuid,
       u.created_at,
       u.disabled,
       ull.last_login) AS (&dbUser.*),
       creator.name AS &dbUser.created_by_name
FROM   v_user_auth u
       LEFT JOIN v_user_last_login ull ON u.uuid = ull.user_uuid
       LEFT JOIN user AS creator ON u.created_by_uuid = creator.uuid
WHERE  u.uuid = $userUUID.uuid`

		selectGetUserStmt, err := st.Prepare(getUserQuery, dbUser{}, userUUID{})
		if err != nil {
			return errors.Errorf("preparing select getUser query: %w", err)
		}

		var result dbUser
		err = tx.Query(ctx, selectGetUserStmt, userUUID{UUID: uuid.String()}).Get(&result)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("%q: %w", uuid, accesserrors.UserNotFound)
		} else if err != nil {
			return errors.Errorf("getting user with uuid %q: %w", uuid, err)
		}

		usr, err = result.toCoreUser()
		return errors.Capture(err)
	})
	if err != nil {
		return user.User{}, errors.Errorf("getting user with uuid %q: %w", uuid, err)
	}

	return usr, nil
}

// GetUserUUIDByName will retrieve the user uuid for the user identifier by name.
// If the user does not exist an error that satisfies [accesserrors.UserNotFound] will
// be returned.
// Exported for use in credential.
func GetUserUUIDByName(ctx context.Context, tx *sqlair.TX, name user.Name) (user.UUID, error) {
	userNameAndUUID := nameAndUUID{Name: name.Name()}

	stmt := `
SELECT user.uuid AS &nameAndUUID.uuid
FROM user
WHERE user.name = $nameAndUUID.name
AND user.removed = false`

	selectUserUUIDStmt, err := sqlair.Prepare(stmt, userNameAndUUID)
	if err != nil {
		return "", errors.Capture(err)
	}

	err = tx.Query(ctx, selectUserUUIDStmt, userNameAndUUID).Get(&userNameAndUUID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.Errorf("%w when finding user uuid for name %q", accesserrors.UserNotFound, name)
	} else if err != nil {
		return "", errors.Errorf("looking up user uuid for name %q: %w", name, err)
	}

	return user.UUID(userNameAndUUID.UUID), nil
}

// GetUserByName will retrieve the user with authentication information
// (last login, disabled) specified by name from the database. If the user does
// not exist an error that satisfies accesserrors.UserNotFound will be returned.
func (st *UserState) GetUserByName(ctx context.Context, name user.Name) (user.User, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return user.User{}, errors.Errorf("getting DB access: %w", err)
	}

	uName := userName{Name: name.Name()}

	var usr user.User
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		getUserByNameQuery := `
SELECT (u.uuid,
       u.name,
       u.display_name,
       u.created_by_uuid,
       u.created_at,
       u.disabled,
       ull.last_login) AS (&dbUser.*),
       creator.name AS &dbUser.created_by_name
FROM   v_user_auth u
       LEFT JOIN v_user_last_login ull ON u.uuid = ull.user_uuid
       LEFT JOIN user AS creator ON u.created_by_uuid = creator.uuid
WHERE  u.name = $userName.name
AND    u.removed = false`

		selectGetUserByNameStmt, err := st.Prepare(getUserByNameQuery, dbUser{}, uName)
		if err != nil {
			return errors.Errorf("preparing select getUserByName query: %w", err)
		}

		var result dbUser
		err = tx.Query(ctx, selectGetUserByNameStmt, uName).Get(&result)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("%q: %w", name, accesserrors.UserNotFound)
		} else if err != nil {
			return errors.Errorf("getting user with name %q: %w", name, err)
		}

		usr, err = result.toCoreUser()
		return errors.Capture(err)
	})
	if err != nil {
		return user.User{}, errors.Errorf("getting user with name %q: %w", name, err)
	}

	return usr, nil
}

// GetUserUUIDByName will retrieve the user UUID specified by name.
// The following errors can be expected:
// - [accesserrors.UserNotFound] when no user exists for the name.
func (st *UserState) GetUserUUIDByName(
	ctx context.Context,
	name user.Name,
) (user.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Errorf("getting DB access: %w", err)
	}

	var rval user.UUID
	return rval, db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		rval, err = GetUserUUIDByName(ctx, tx, name)
		return err
	})
}

// GetUserByAuth will find and return the user identified by the supplied user
// name confirming that the users password also matches. Only users that are
// active within the current controller will be considered.
//
// The following errors may be returned:
// - [accesserrors.UserUnauthorized] when the the users password does not
// match the one in the controller.
// - [accesserrors.UserNotFound] when the user does not exist in the controller.
func (st *UserState) GetUserByAuth(ctx context.Context, name user.Name, password auth.Password) (user.User, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return user.User{}, errors.Errorf("getting DB access: %w", err)
	}

	uName := userName{Name: name.Name()}

	getUserWithAuthQuery := `
SELECT (
       user.uuid, user.name, user.display_name, user.created_by_uuid, user.created_at,
       user.disabled,
       user_password.password_hash, user_password.password_salt
       ) AS (&dbUser.*),
       creator.name AS &dbUser.created_by_name
FROM   v_user_auth AS user
       LEFT JOIN user AS creator ON user.created_by_uuid = creator.uuid
       LEFT JOIN user_password ON user.uuid = user_password.user_uuid
WHERE  user.name = $userName.name
AND    user.removed = false
	`

	selectGetUserByAuthStmt, err := st.Prepare(getUserWithAuthQuery, dbUser{}, uName)
	if err != nil {
		return user.User{}, errors.Errorf("preparing select getUserWithAuth query: %w", err)
	}

	var result dbUser
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, selectGetUserByAuthStmt, uName).Get(&result)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("%q: %w", name, accesserrors.UserNotFound)
		} else if err != nil {
			return errors.Errorf("getting user with name %q: %w", name, err)
		}

		return nil
	})
	if err != nil {
		return user.User{}, errors.Capture(err)
	}

	passwordHash, err := auth.HashPassword(password, result.PasswordSalt)
	if errors.Is(err, coreerrors.NotValid) {
		// If the user has no salt, then they don't have a password correctly
		// set. In this case, we should return an unauthorized error.
		return user.User{}, errors.Errorf("%q: %w", name, accesserrors.UserUnauthorized)
	} else if err != nil {
		return user.User{}, errors.Errorf("hashing password for user with name %q: %w", name, err)
	} else if passwordHash != result.PasswordHash {
		return user.User{}, errors.Errorf("%q: %w", name, accesserrors.UserUnauthorized)
	}

	coreUser, err := result.toCoreUser()
	return coreUser, errors.Capture(err)
}

func (st *UserState) checkPotentiallyOrhpanedModels(ctx context.Context, tx *sqlair.TX, uuid string) error {
	checkAdminStmt, err := st.Prepare(`
SELECT m.uuid AS &dbModelUUID.uuid
FROM   model m
WHERE NOT EXISTS (
    SELECT 1
    FROM v_user_auth AS ua
    JOIN permission AS p ON ua.uuid = p.grant_to
    WHERE p.grant_on = m.uuid
      -- admin permission
      AND p.access_type_id = 3 
      AND ua.disabled = false
      AND ua.removed = false
      AND ua.uuid <> $userUUID.uuid
)
`, userUUID{}, dbModelUUID{})
	if err != nil {
		return errors.Capture(err)
	}
	var orphanedModels []dbModelUUID
	err = tx.Query(ctx, checkAdminStmt, userUUID{UUID: uuid}).GetAll(&orphanedModels)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return errors.Errorf("querying potentially orphaned models: %w", err)
	}
	if err == nil && len(orphanedModels) > 0 {
		return errors.Errorf(
			"%d model(s) would be left without an admin user", len(orphanedModels),
		).Add(accesserrors.LastModelAdmin)
	}
	return nil
}

// RemoveUser marks the user as removed. This obviates the ability of a user
// to function, but keeps the user retaining provenance, i.e. auditing.
// RemoveUser will also remove any credentials and activation codes for the
// user. If no user exists for the given user name then an error that satisfies
// accesserrors.UserNotFound will be returned.
func (st *UserState) RemoveUser(ctx context.Context, name user.Name) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	deleteModelAuthorizedKeysStmt, err := st.Prepare(`
DELETE FROM model_authorized_keys
WHERE user_public_ssh_key_id IN (SELECT id
								 FROM user_public_ssh_key as upsk
								 WHERE upsk.user_uuid = $userUUID.uuid)
	`, userUUID{})
	if err != nil {
		return errors.Errorf("preparing delete model authorized keys query for user: %w", err)
	}

	deleteUserPublicSSHKeysStmt, err := st.Prepare(
		"DELETE FROM user_public_ssh_key WHERE user_uuid = $userUUID.uuid", userUUID{},
	)
	if err != nil {
		return errors.Errorf("preparing delete user public ssh keys: %w", err)
	}

	deletePassStmt, err := st.Prepare("DELETE FROM user_password WHERE user_uuid = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing password deletion query: %w", err)
	}

	deleteKeyStmt, err := st.Prepare("DELETE FROM user_activation_key WHERE user_uuid = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing activation key deletion query: %w", err)
	}

	deletePermStmt, err := st.Prepare("DELETE FROM permission WHERE grant_to = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing permission deletion query: %w", err)
	}

	setRemovedStmt, err := st.Prepare("UPDATE user SET removed = true WHERE uuid = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing password deletion query: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}

		if err := st.checkPotentiallyOrhpanedModels(ctx, tx, uuid.String()); err != nil {
			return errors.Capture(err)
		}

		uuidArgs := userUUID{UUID: uuid.String()}

		if err := tx.Query(ctx, deleteModelAuthorizedKeysStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting model authorized keys for %q: %w", name, err)
		}

		if err := tx.Query(ctx, deleteUserPublicSSHKeysStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting user publish ssh keys for %q: %w", name, err)
		}

		if err := tx.Query(ctx, deletePassStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting password for %q: %w", name, err)
		}

		if err := tx.Query(ctx, deleteKeyStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting key for %q: %w", name, err)
		}

		if err := tx.Query(ctx, deletePermStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting permission for %q: %w", name, err)
		}

		if err := tx.Query(ctx, setRemovedStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("marking %q removed: %w", name, err)
		}

		return nil
	})
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

// SetActivationKey removes any active passwords for the user and sets the
// activation key. If no user is found for the supplied user name an error
// is returned that satisfies accesserrors.UserNotFound.
func (st *UserState) SetActivationKey(ctx context.Context, name user.Name, activationKey []byte) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	deletePassStmt, err := st.Prepare("DELETE FROM user_password WHERE user_uuid = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing password deletion query: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}

		if err := tx.Query(ctx, deletePassStmt, userUUID{UUID: uuid.String()}).Run(); err != nil {
			return errors.Errorf("deleting password for %q: %w", name, err)
		}

		return errors.Capture(setActivationKey(ctx, tx, name, activationKey))
	})
}

// GetActivationKey retrieves the activation key for the user with the supplied
// user name. If the user does not exist an error that satisfies
// accesserrors.UserNotFound will be returned.
func (st *UserState) GetActivationKey(ctx context.Context, name user.Name) ([]byte, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return nil, errors.Capture(err)
	}

	selectKeyStmt, err := st.Prepare(`
SELECT (*) AS (&dbActivationKey.*) FROM user_activation_key WHERE user_uuid = $userUUID.uuid
`, userUUID{}, dbActivationKey{})
	if err != nil {
		return nil, errors.Errorf("preparing activation get query: %w", err)
	}

	var key dbActivationKey
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}

		if err := tx.Query(ctx, selectKeyStmt, userUUID{UUID: uuid.String()}).Get(&key); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.Errorf("activation key for %q: %w", name, accesserrors.ActivationKeyNotFound)
			}
			return errors.Errorf("selecting activation key for %q: %w", name, err)
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting activation key for %q: %w", name, err)
	}
	if len(key.ActivationKey) == 0 {
		return nil, errors.Errorf("activation key for %q: %w", name, accesserrors.ActivationKeyNotValid)
	}
	return key.ActivationKey, nil
}

// SetPasswordHash removes any active activation keys and sets the user
// password hash and salt. If no user is found for the supplied user name an error
// is returned that satisfies accesserrors.UserNotFound.
func (st *UserState) SetPasswordHash(ctx context.Context, name user.Name, passwordHash string, salt []byte) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	deleteKeyStmt, err := st.Prepare("DELETE FROM user_activation_key WHERE user_uuid = $userUUID.uuid", userUUID{})
	if err != nil {
		return errors.Errorf("preparing password deletion query: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}
		uuidArgs := userUUID{UUID: uuid.String()}

		if err := tx.Query(ctx, deleteKeyStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("deleting key for %q: %w", name, err)
		}

		return errors.Capture(setPasswordHash(ctx, tx, name, passwordHash, salt))
	})
}

// EnableUserAuthentication will enable the user with the supplied name.
// If the user does not exist an error that satisfies
// accesserrors.UserNotFound will be returned.
func (st *UserState) EnableUserAuthentication(ctx context.Context, name user.Name) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	q := `
INSERT INTO user_authentication (user_uuid, disabled)
VALUES ($userUUID.uuid, false)
ON CONFLICT(user_uuid) DO
UPDATE SET disabled = false`

	enableUserStmt, err := st.Prepare(q, userUUID{})
	if err != nil {
		return errors.Errorf("preparing enable user query: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}
		uuidArgs := userUUID{UUID: uuid.String()}

		if err := tx.Query(ctx, enableUserStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("enabling user %q: %w", name, err)
		}

		return nil
	})
}

// DisableUserAuthentication will disable the user with the supplied user name. If the user does
// not exist an error that satisfies accesserrors.UserNotFound will be returned.
func (st *UserState) DisableUserAuthentication(ctx context.Context, name user.Name) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	q := `
INSERT INTO user_authentication (user_uuid, disabled)
VALUES ($userUUID.uuid, true)
ON CONFLICT(user_uuid) DO
UPDATE SET disabled = true`

	disableUserStmt, err := st.Prepare(q, userUUID{})
	if err != nil {
		return errors.Errorf("preparing disable user query: %w", err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}
		uuidArgs := userUUID{UUID: uuid.String()}

		if err := st.checkPotentiallyOrhpanedModels(ctx, tx, uuid.String()); err != nil {
			return errors.Capture(err)
		}

		if err := tx.Query(ctx, disableUserStmt, uuidArgs).Run(); err != nil {
			return errors.Errorf("disabling user %q: %w", name, err)
		}

		return nil
	}))

}

// AddUserWithPassword adds a new user to the database with the
// provided password hash and salt. If the user already exists an error that
// satisfies accesserrors.UserAlreadyExists will be returned. if the creator
// does not exist that satisfies accesserrors.CreatorUUIDNotFound will be
// returned.
func AddUserWithPassword(
	ctx context.Context,
	tx *sqlair.TX,
	uuid user.UUID,
	name user.Name,
	displayName string,
	creatorUUID user.UUID,
	permission permission.AccessSpec,
	passwordHash string,
	salt []byte,
	createdAt time.Time,
) error {
	err := AddUserWithPermission(ctx, tx, uuid, name, displayName, false, creatorUUID, permission, createdAt)
	if err != nil {
		return errors.Errorf("adding user with uuid %q: %w", uuid, err)
	}

	return errors.Capture(setPasswordHash(ctx, tx, name, passwordHash, salt))
}

// AddUser adds a new user to the database and enables the user.
// If the user already exists an error that satisfies
// accesserrors.UserAlreadyExists will be returned. If the creator does not
// exist an error that satisfies accesserrors.UserCreatorUUIDNotFound will
// be returned.
func AddUser(
	ctx context.Context,
	tx *sqlair.TX,
	uuid user.UUID,
	name user.Name,
	displayName string,
	external bool,
	creatorUuid user.UUID,
	createdAt time.Time,
) error {
	user := dbUser{
		UUID:        uuid.String(),
		Name:        name.Name(),
		DisplayName: displayName,
		External:    external,
		CreatorUUID: creatorUuid.String(),
		CreatedAt:   createdAt.UTC(),
	}

	addUserQuery := `
INSERT INTO user (uuid, name, display_name, external, created_by_uuid, created_at)
VALUES           ($dbUser.*)`

	insertAddUserStmt, err := sqlair.Prepare(addUserQuery, user)
	if err != nil {
		return errors.Errorf("preparing add user query: %w", err)
	}

	err = tx.Query(ctx, insertAddUserStmt, user).Run()
	if internaldatabase.IsErrConstraintUnique(err) {
		return errors.Errorf("adding user %q: %w", name, accesserrors.UserAlreadyExists)
	} else if internaldatabase.IsErrConstraintForeignKey(err) {
		return errors.Errorf("adding user %q: %w", name, accesserrors.UserCreatorUUIDNotFound)
	} else if err != nil {
		return errors.Errorf("adding user %q: %w", name, err)
	}

	enableUserQuery := `
INSERT INTO user_authentication (user_uuid, disabled)
VALUES ($dbUser.uuid, false)
`

	enableUserStmt, err := sqlair.Prepare(enableUserQuery, user)
	if err != nil {
		return errors.Errorf("preparing enable user query: %w", err)
	}

	if err := tx.Query(ctx, enableUserStmt, user).Run(); err != nil {
		return errors.Errorf("enabling user %q: %w", name, err)
	}

	return nil
}

// AddUserWithPermission adds a new user to the database, enables the user and adds the
// given permission for the user.
// If the user already exists an error that satisfies
// accesserrors.UserAlreadyExists will be returned. If the creator does not
// exist an error that satisfies accesserrors.UserCreatorUUIDNotFound will
// be returned.
func AddUserWithPermission(
	ctx context.Context,
	tx *sqlair.TX,
	uuid user.UUID,
	name user.Name,
	displayName string,
	external bool,
	creatorUuid user.UUID,
	access permission.AccessSpec,
	createdAt time.Time,
) error {
	err := AddUser(ctx, tx, uuid, name, displayName, external, creatorUuid, createdAt)
	if err != nil {
		return errors.Capture(err)
	}

	permissionUUID, err := internaluuid.NewUUID()
	if err != nil {
		return errors.Errorf("generating permission UUID: %w", err)
	}
	err = AddUserPermission(ctx, tx, AddUserPermissionArgs{
		PermissionUUID: permissionUUID.String(),
		UserUUID:       uuid.String(),
		Access:         access.Access,
		Target:         access.Target,
	})
	if err != nil {
		return errors.Errorf("adding permission for user %q: %w", name, err)
	}

	return nil
}

// UpdateLastModelLogin sets the last login time for the user on the model.
// It is only used when importing login timestamps and replaces any existing
// time. Normal login updates use UpdateLastModelLogins.
// The following error types are possible from this function:
// - [accesserrors.UserNameNotValid] when the username is not valid.
// - [accesserrors.UserNotFound] when the user cannot be found.
// - [modelerrors.NotFound] if no model by the given modelUUID exists.
func (st *UserState) UpdateLastModelLogin(ctx context.Context, name user.Name, modelUUID coremodel.UUID, lastLogin time.Time) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return errors.Capture(err)
	}

	insertModelLoginStmt, err := st.Prepare(`
INSERT INTO model_last_login (model_uuid, user_uuid, time)
VALUES ($dbModelLastLogin.*)
ON CONFLICT(model_uuid, user_uuid) DO UPDATE SET
	time = excluded.time`, dbModelLastLogin{})
	if err != nil {
		return errors.Errorf("preparing insert model login query: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		userUUID, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}

		mll := dbModelLastLogin{
			UserUUID:  userUUID.String(),
			ModelUUID: modelUUID.String(),
			Time:      lastLogin.Truncate(time.Second),
		}

		if err := tx.Query(ctx, insertModelLoginStmt, mll).Run(); err != nil {
			if internaldatabase.IsErrConstraintForeignKey(err) {
				// The foreign key constrain may be triggered if the user or the
				// model does not exist. However, the user must exist or the
				// uuidForName query would have failed, so it must be the model.
				return modelerrors.NotFound
			}
			return errors.Capture(err)
		}
		return nil
	})
	if err != nil {
		return errors.Errorf("inserting last login for user %q for model %q: %w", name, modelUUID, err)
	}
	return nil
}

// UpdateLastModelLogins persists login times in one transaction. Results mark
// unavailable users or models as dropped. Older login times do not overwrite
// newer persisted times. On transaction failure, no entries are returned.
// Login times are persisted as supplied by the service in a non-empty batch.
func (st *UserState) UpdateLastModelLogins(ctx context.Context, logins []accessinternal.ModelLastLogin) ([]accessinternal.ModelLastLoginResult, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Errorf("getting DB access: %w", err)
	}
	type modelUUIDs []string
	type userNames []string
	type userUUIDs []string
	type loginUser struct {
		Name string `db:"name"`
		UUID string `db:"uuid"`
	}
	modelsStmt, err := st.Prepare(`
SELECT m.uuid AS &dbModelUUID.uuid
FROM model AS m
WHERE m.uuid IN ($modelUUIDs[:])`, modelUUIDs{}, dbModelUUID{})
	if err != nil {
		return nil, errors.Errorf("preparing login models query: %w", err)
	}
	usersStmt, err := st.Prepare(`
SELECT u.name AS &loginUser.name, u.uuid AS &loginUser.uuid
FROM user AS u
WHERE u.name IN ($userNames[:]) AND COALESCE(u.removed, false) = false`, userNames{}, loginUser{})
	if err != nil {
		return nil, errors.Errorf("preparing login users query: %w", err)
	}
	loginsStmt, err := st.Prepare(`
SELECT l.model_uuid AS &dbModelLastLogin.model_uuid,
       l.user_uuid AS &dbModelLastLogin.user_uuid,
       l.time AS &dbModelLastLogin.time
FROM model_last_login AS l
WHERE l.model_uuid IN ($modelUUIDs[:])
    AND l.user_uuid IN ($userUUIDs[:])`, modelUUIDs{}, userUUIDs{}, dbModelLastLogin{})
	if err != nil {
		return nil, errors.Errorf("preparing existing logins query: %w", err)
	}
	upsertStmt, err := st.Prepare(`
INSERT INTO model_last_login (model_uuid, user_uuid, time)
VALUES ($dbModelLastLogin.*)
ON CONFLICT(model_uuid, user_uuid) DO UPDATE SET time = excluded.time`, dbModelLastLogin{})
	if err != nil {
		return nil, errors.Errorf("preparing login update query: %w", err)
	}

	requestedModels := make(map[string]struct{})
	var requestedModelUUIDs modelUUIDs
	for _, login := range logins {
		if _, ok := requestedModels[login.ModelUUID]; !ok {
			requestedModels[login.ModelUUID] = struct{}{}
			requestedModelUUIDs = append(requestedModelUUIDs, login.ModelUUID)
		}
	}

	var results []accessinternal.ModelLastLoginResult
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// A transaction retry must not retain acknowledgements from rollback.
		results = make([]accessinternal.ModelLastLoginResult, 0, len(logins))
		var models []dbModelUUID
		if err := tx.Query(ctx, modelsStmt, requestedModelUUIDs).GetAll(&models); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting login models: %w", err)
		}
		foundModels := make(map[string]struct{}, len(models))
		var foundModelUUIDs modelUUIDs
		for _, model := range models {
			foundModels[model.UUID] = struct{}{}
			foundModelUUIDs = append(foundModelUUIDs, model.UUID)
		}
		if len(foundModels) == 0 {
			for _, login := range logins {
				results = append(results, accessinternal.ModelLastLoginResult{
					ModelUUID: login.ModelUUID,
					UserName:  login.UserName,
					Dropped:   true,
				})
			}
			return nil
		}

		// Drop all logins for missing models before looking up their users.
		var candidates []accessinternal.ModelLastLogin
		var requestedUserNames userNames
		seenUsers := make(map[string]struct{})
		for _, login := range logins {
			if _, ok := foundModels[login.ModelUUID]; !ok {
				results = append(results, accessinternal.ModelLastLoginResult{
					ModelUUID: login.ModelUUID,
					UserName:  login.UserName,
					Dropped:   true,
				})
				continue
			}
			candidates = append(candidates, login)
			if _, ok := seenUsers[login.UserName]; !ok {
				seenUsers[login.UserName] = struct{}{}
				requestedUserNames = append(requestedUserNames, login.UserName)
			}
		}
		var users []loginUser
		if err := tx.Query(ctx, usersStmt, requestedUserNames).GetAll(&users); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting login users: %w", err)
		}
		foundUsers := make(map[string]string, len(users))
		var foundUserUUIDs userUUIDs
		for _, user := range users {
			foundUsers[user.Name] = user.UUID
			foundUserUUIDs = append(foundUserUUIDs, user.UUID)
		}
		if len(foundUsers) == 0 {
			for _, login := range candidates {
				results = append(results, accessinternal.ModelLastLoginResult{
					ModelUUID: login.ModelUUID,
					UserName:  login.UserName,
					Dropped:   true,
				})
			}
			return nil
		}

		var existing []dbModelLastLogin
		if err := tx.Query(ctx, loginsStmt, foundModelUUIDs, foundUserUUIDs).GetAll(&existing); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting existing logins: %w", err)
		}
		type loginKey struct {
			modelUUID string
			userUUID  string
		}
		latest := make(map[loginKey]time.Time, len(existing))
		for _, login := range existing {
			latest[loginKey{login.ModelUUID, login.UserUUID}] = login.Time
		}
		for _, login := range candidates {
			userUUID, ok := foundUsers[login.UserName]
			if !ok {
				results = append(results, accessinternal.ModelLastLoginResult{
					ModelUUID: login.ModelUUID,
					UserName:  login.UserName,
					Dropped:   true,
				})
				continue
			}
			key := loginKey{login.ModelUUID, userUUID}
			if previous, ok := latest[key]; !ok || login.Time.After(previous) {
				if err := tx.Query(ctx, upsertStmt, dbModelLastLogin{
					ModelUUID: login.ModelUUID,
					UserUUID:  userUUID,
					Time:      login.Time,
				}).Run(); err != nil {
					return errors.Errorf("updating login time: %w", err)
				}
				latest[key] = login.Time
			}
			// An equal or newer persisted time also satisfies this update.
			results = append(results, accessinternal.ModelLastLoginResult{
				ModelUUID: login.ModelUUID,
				UserName:  login.UserName,
			})
		}
		return nil
	})
	if err != nil {
		return nil, errors.Errorf("committing login updates: %w", err)
	}
	return results, nil
}

// LastModelLogins returns when the specified user last connected to each
// of the specified models in UTC. Models for which the user has no login
// record are omitted from the result. The following errors can be returned:
// - [accesserrors.UserNameNotValid] when the username is not valid.
// - [accesserrors.UserNotFound] when the user cannot be found.
func (st *UserState) LastModelLogins(ctx context.Context, name user.Name, modelUUIDs []coremodel.UUID) (map[coremodel.UUID]time.Time, error) {
	if len(modelUUIDs) == 0 {
		return make(map[coremodel.UUID]time.Time), nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Errorf("getting DB access: %w", err)
	}

	uuidStmt, err := st.getActiveUUIDStmt()
	if err != nil {
		return nil, errors.Capture(err)
	}

	type dbModelUUIDs []string

	getLastModelLoginTimes := `
SELECT   model_uuid AS &dbModelLastLogin.model_uuid,
         time AS &dbModelLastLogin.time
FROM     model_last_login
WHERE    model_uuid IN ($dbModelUUIDs[:])
AND      user_uuid = $dbModelLastLogin.user_uuid
ORDER BY time DESC;
	`
	getLastModelLoginTimesStmt, err := st.Prepare(getLastModelLoginTimes, dbModelLastLogin{}, dbModelUUIDs{})
	if err != nil {
		return nil, errors.Errorf("preparing select getLastModelLoginTimes query: %w", err)
	}

	uuids := make(dbModelUUIDs, len(modelUUIDs))
	for i, uuid := range modelUUIDs {
		uuids[i] = uuid.String()
	}

	var results map[coremodel.UUID]time.Time
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		results = make(map[coremodel.UUID]time.Time)

		userUUID, err := st.uuidForName(ctx, tx, uuidStmt, name)
		if err != nil {
			return errors.Capture(err)
		}

		mll := dbModelLastLogin{
			UserUUID: userUUID.String(),
		}
		var logins []dbModelLastLogin
		err = tx.Query(ctx, getLastModelLoginTimesStmt, mll, uuids).GetAll(&logins)
		if errors.Is(err, sqlair.ErrNoRows) {
			// Empty result map
			return nil
		} else if err != nil {
			return errors.Errorf("running query getLastModelLoginTimes: %w", err)
		}

		for _, login := range logins {
			results[coremodel.UUID(login.ModelUUID)] = login.Time.UTC()
		}
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return results, nil
}

// ensureUserAuthentication ensures that the user for uuid has their
// authentication table record and that their authentication is currently not
// disabled. If a user does not exist for the supplied user name then an error is
// returned that satisfies [accesserrors.UserNotFound]. Should the user currently have
// their authentication disable an error satisfying
// [accesserrors.UserAuthenticationDisabled] is returned.
func ensureUserAuthentication(
	ctx context.Context,
	tx *sqlair.TX,
	name user.Name,
) error {
	defineUserAuthenticationQuery := `
INSERT INTO user_authentication (user_uuid, disabled)
    SELECT uuid, $userNameAndDisabled.disabled
    FROM   user
    WHERE  name = $userNameAndDisabled.name AND removed = false
ON CONFLICT(user_uuid) DO
UPDATE SET user_uuid = excluded.user_uuid
WHERE      disabled = false`

	insertDefineUserAuthenticationStmt, err := sqlair.Prepare(defineUserAuthenticationQuery, userNameAndDisabled{})
	if err != nil {
		return errors.Errorf("preparing insert defineUserAuthentication query: %w", err)
	}

	var outcome sqlair.Outcome
	err = tx.Query(ctx, insertDefineUserAuthenticationStmt, userNameAndDisabled{Name: name.Name(), Disabled: false}).Get(&outcome)
	if internaldatabase.IsErrConstraintForeignKey(err) {
		return errors.Errorf("%q: %w", name, accesserrors.UserNotFound)
	} else if err != nil {
		return errors.Errorf("setting authentication for user %q: %w", name, err)
	}

	affected, err := outcome.Result().RowsAffected()
	if err != nil {
		return errors.Errorf("determining results of setting authentication for user %q: %w", name, err)
	}

	if affected == 0 {
		return errors.Errorf("%q: %w", name, accesserrors.UserAuthenticationDisabled)
	}
	return nil
}

// setPasswordHash sets the password hash and salt for the user with the
// supplied uuid. If the user does not exist an error that satisfies
// accesserrors.UserNotFound will be returned. If the user does not have their
// authentication enabled an error that satisfies
// accesserrors.UserAuthenticationDisabled will be returned.
func setPasswordHash(ctx context.Context, tx *sqlair.TX, name user.Name, passwordHash string, salt []byte) error {
	err := ensureUserAuthentication(ctx, tx, name)
	if err != nil {
		return errors.Errorf("setting password hash for user %q: %w", name, err)
	}

	setPasswordHashQuery := `
INSERT INTO user_password (user_uuid, password_hash, password_salt)
    SELECT uuid, $userNameAndPassword.password_hash, $userNameAndPassword.password_salt
    FROM   user
    WHERE  name = $userNameAndPassword.name
    AND    removed = false
ON CONFLICT(user_uuid) DO UPDATE SET password_hash = excluded.password_hash, password_salt = excluded.password_salt`

	insertSetPasswordHashStmt, err := sqlair.Prepare(setPasswordHashQuery, userNameAndPassword{})
	if err != nil {
		return errors.Errorf("preparing insert setPasswordHash query: %w", err)
	}

	err = tx.Query(ctx, insertSetPasswordHashStmt, userNameAndPassword{
		Name:         name.Name(),
		PasswordHash: passwordHash,
		PasswordSalt: salt},
	).Run()
	if err != nil {
		return errors.Errorf("setting password hash for user %q: %w", name, err)
	}

	return nil
}

// setActivationKey sets the activation key for the user with the supplied uuid.
// If the user does not exist an error that satisfies accesserrors.UserNotFound will
// be returned. If the user does not have their authentication enabled an error
// that satisfies accesserrors.UserAuthenticationDisabled will be returned.
func setActivationKey(ctx context.Context, tx *sqlair.TX, name user.Name, activationKey []byte) error {
	err := ensureUserAuthentication(ctx, tx, name)
	if err != nil {
		return errors.Errorf("setting activation key for user %q: %w", name, err)
	}

	setActivationKeyQuery := `
INSERT INTO user_activation_key (user_uuid, activation_key)
    SELECT uuid, $userNameAndActivationKey.activation_key
    FROM   user
    WHERE  name = $userNameAndActivationKey.name
    AND    removed = false
ON CONFLICT(user_uuid) DO UPDATE SET activation_key = excluded.activation_key`

	insertSetActivationKeyStmt, err := sqlair.Prepare(setActivationKeyQuery, userNameAndActivationKey{})
	if err != nil {
		return errors.Errorf("preparing insert setActivationKey query: %w", err)
	}

	err = tx.Query(ctx, insertSetActivationKeyStmt, userNameAndActivationKey{Name: name.Name(), ActivationKey: activationKey}).Run()
	if err != nil {
		return errors.Errorf("setting activation key for user %q: %w", name, err)
	}

	return nil
}

func (st *UserState) uuidForName(
	ctx context.Context, tx *sqlair.TX, stmt *sqlair.Statement, name user.Name,
) (user.UUID, error) {
	var dbUUID userUUID
	err := tx.Query(ctx, stmt, userName{Name: name.Name()}).Get(&dbUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", errors.Errorf("active user %q: %w", name, accesserrors.UserNotFound)
		}
		return "", errors.Errorf("getting user %q: %w", name, err)
	}

	uuid := user.UUID(dbUUID.UUID)
	if err := uuid.Validate(); err != nil {
		return "", errors.Errorf("invalid UUID for %q: %w", name, accesserrors.UserNotFound)
	}
	return uuid, nil
}

// getActiveUUIDStmt returns a SQLair prepared statement
// for retrieving the UUID of an active user.
func (st *UserState) getActiveUUIDStmt() (*sqlair.Statement, error) {
	return st.Prepare(
		"SELECT &userUUID.uuid FROM user WHERE name = $userName.name AND IFNULL(removed, false) = false", userUUID{}, userName{})
}

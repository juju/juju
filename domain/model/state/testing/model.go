// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"context"
	"database/sql"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"

	corecredential "github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	"github.com/juju/juju/domain/model"
	controllermodel "github.com/juju/juju/domain/model/state/controller"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/kubernetes"
	"github.com/juju/juju/internal/uuid"
)

// CreateInternalSecretBackend creates the internal secret backend on a controller.
// This should only ever be used from within other state packages.
// This avoids the need for introducing cyclic imports with tests.
func CreateInternalSecretBackend(c *tc.C, runner database.TxnRunner) {
	backendUUID, err := corecredential.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(),
			`
			INSERT INTO secret_backend (uuid, name, backend_type_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (name) DO NOTHING
		`, backendUUID.String(), juju.BackendName, 0)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// CreateKubernetesSecretBackend creates the kubernetes secret backend on a controller.
// This should only ever be used from within other state packages.
// This avoids the need for introducing cyclic imports with tests.
func CreateKubernetesSecretBackend(c *tc.C, runner database.TxnRunner) {
	backendUUID, err := corecredential.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(),
			`
			INSERT INTO secret_backend (uuid, name, backend_type_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (name) DO NOTHING
		`, backendUUID.String(), kubernetes.BackendName, 1)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// CreateTestModel is a testing utility function for creating a basic model for
// a test to rely on. The created model will have it's uuid returned.
//
// This should only ever be used from within other state packages to establish a
// reference model. This avoids the need for introducing cyclic imports with
// tests.
func CreateTestModel(
	c *tc.C,
	txnRunner database.TxnRunnerFactory,
	name string,
) coremodel.UUID {
	userUUID, err := user.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	cloudUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	regionName := name + "-region"
	cloudRegionUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	credID, err := corecredential.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	userName := usertesting.GenNewName(c, "test-user"+name)
	runner, err := txnRunner(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	CreateInternalSecretBackend(c, runner)

	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, userUUID.String(), userName.Name(), userName.Name(), false, false, userUUID, time.Now())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO user_authentication (user_uuid, disabled)
			VALUES ($1, $2)
		`, userUUID.String(), false)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_type (id, type)
			VALUES (-1, 'dummy')
			ON CONFLICT (id) DO NOTHING
		`)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
			VALUES ($1, $2, -1, '', true)
		`, cloudUUID.String(), name)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_region (uuid, name, cloud_uuid)
			VALUES ($1, $2, $3)
		`, cloudRegionUUID.String(), regionName, cloudUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id)
			VALUES ($1, 0), ($2, 2)
		`, cloudUUID.String(), cloudUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid)
			VALUES ($1, $2, $3, $4, 'foobar', false, false)
		`, credID, cloudUUID.String(), 0, userUUID)
		if err != nil {
			return err
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	modelUUID := tc.Must0(c, coremodel.NewUUID)
	err = runner.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		err := controllermodel.Create(
			ctx,
			preparer{},
			tx,
			modelUUID,
			coremodel.IAAS,
			model.GlobalModelCreationArgs{
				Cloud:       name,
				CloudRegion: regionName,
				Credential: corecredential.Key{
					Cloud: name,
					Owner: userName,
					Name:  "foobar",
				},
				Name:          name,
				Qualifier:     "prod",
				AdminUsers:    []user.UUID{userUUID},
				SecretBackend: juju.BackendName,
			},
		)
		if err != nil {
			return err
		}

		activator := controllermodel.GetActivator()
		return activator(ctx, preparer{}, tx, modelUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	return modelUUID
}

// CreateTestModelWithoutActivation is a testing utility function for creating
// a basic model without activating it. This is useful for testing behavior
// that needs to work with models that haven't been fully activated (migration not finished) yet.
//
// This should only ever be used from within other state packages to establish a
// reference model for testing non-activated model behavior. This avoids the
// need for introducing cyclic imports with tests.
func CreateTestModelWithoutActivation(
	c *tc.C,
	txnRunner database.TxnRunnerFactory,
	name string,
) coremodel.UUID {
	userUUID, err := user.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	cloudUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	regionName := name + "-region"
	cloudRegionUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	credId, err := corecredential.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	userName := usertesting.GenNewName(c, "test-user"+name)
	runner, err := txnRunner(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	CreateInternalSecretBackend(c, runner)

	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`, userUUID.String(), userName.Name(), userName.Name(), false, false, userUUID, time.Now())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO user_authentication (user_uuid, disabled)
			VALUES ($1, $2)
		`, userUUID.String(), false)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
			VALUES ($1, $2, $3, '', true)
		`, cloudUUID.String(), name, 5)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_region (uuid, name, cloud_uuid)
			VALUES ($1, $2, $3)
		`, cloudRegionUUID.String(), regionName, cloudUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id)
			VALUES ($1, 0), ($2, 2)
		`, cloudUUID.String(), cloudUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid)
			VALUES ($1, $2, $3, $4, 'foobar', false, false)
		`, credId, cloudUUID.String(), 0, userUUID)
		if err != nil {
			return err
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	modelUUID := tc.Must0(c, coremodel.NewUUID)
	err = runner.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		// Create the model but do NOT activate it
		return controllermodel.Create(
			ctx,
			preparer{},
			tx,
			modelUUID,
			coremodel.IAAS,
			model.GlobalModelCreationArgs{
				Cloud:       name,
				CloudRegion: regionName,
				Credential: corecredential.Key{
					Cloud: name,
					Owner: userName,
					Name:  "foobar",
				},
				Name:          name,
				Qualifier:     "prod",
				AdminUsers:    []user.UUID{userUUID},
				SecretBackend: juju.BackendName,
			},
		)
	})
	c.Assert(err, tc.ErrorIsNil)

	return modelUUID
}

// DeleteTestModel is responsible for cleaning up a testing mode previously
// created with [CreateTestModel].
func DeleteTestModel(c *tc.C, ctx context.Context, txnRunner database.TxnRunnerFactory, modelUUID coremodel.UUID) {
	modelSt := controllermodel.NewState(txnRunner)
	err := modelSt.Delete(ctx, modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

type preparer struct{}

func (p preparer) Prepare(query string, args ...any) (*sqlair.Statement, error) {
	return sqlair.Prepare(query, args...)
}

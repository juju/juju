// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package services_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"

	"github.com/juju/juju/cloud"
	corecredential "github.com/juju/juju/core/credential"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/instance"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/user"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/domain/services"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
)

type recoveryServicesSuite struct {
	testhelpers.IsolationSuite
}

func TestRecoveryServicesSuite(t *testing.T) {
	tc.Run(t, &recoveryServicesSuite{})
}

func (s *recoveryServicesSuite) TestNewRecoveryServicesValidation(c *tc.C) {
	log := loggertesting.WrapCheckLog(c)
	ctrlDB := openMigratedMemoryDB(c, schema.ControllerDDL())
	ctrlRunner := newTestTxnRunner(ctrlDB, c.Context().Done())
	withModel := func(context.Context, string, func(coredatabase.TxnRunner) error) error { return nil }

	_, err := services.NewRecoveryServices(services.RecoveryServicesConfig{WithModelDatabase: withModel, Logger: log})
	c.Check(err, tc.ErrorMatches, "recovery requires a controller database and a model database factory")
	_, err = services.NewRecoveryServices(services.RecoveryServicesConfig{Controller: ctrlRunner, Logger: log})
	c.Check(err, tc.ErrorMatches, "recovery requires a controller database and a model database factory")
	_, err = services.NewRecoveryServices(services.RecoveryServicesConfig{Controller: ctrlRunner, WithModelDatabase: withModel})
	c.Check(err, tc.ErrorMatches, "recovery requires a logger")
}

func (s *recoveryServicesSuite) TestWithModelValidationAndReconciliation(c *tc.C) {
	log := loggertesting.WrapCheckLog(c)
	ctrlDB := openMigratedMemoryDB(c, schema.ControllerDDL())
	modelDB := openMigratedMemoryDB(c, schema.ModelDDL())
	ctrlRunner := newTestTxnRunner(ctrlDB, c.Context().Done())

	const modelUUID coremodel.UUID = "c0ffee00-aaaa-2222-3333-444455556666"

	// Seed controller DB with a cloud, user, credential and activated model.
	execSQL(c, ctrlDB, `
INSERT INTO user_account (uuid, name, display_name, external, removed, created_by_uuid, created_at)
VALUES ('admin-uuid', 'admin', 'Admin', false, false, 'admin-uuid', CURRENT_TIMESTAMP)`)
	execSQL(c, ctrlDB, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
VALUES ('cloud-uuid', 'aws', 5, '', false)`)
	execSQL(c, ctrlDB, `INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id) VALUES ('cloud-uuid', 0)`)
	execSQL(c, ctrlDB, `
INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid, invalid_reason)
VALUES ('cred-uuid', 'cloud-uuid', 0, 'admin-uuid', 'archived-cred', true, true, 'expired')`)
	execSQL(c, ctrlDB, `
INSERT INTO cloud_credential_attribute (cloud_credential_uuid, key, value)
VALUES ('cred-uuid', 'old-key', 'old-val')`)
	execSQL(c, ctrlDB, `
INSERT INTO model (uuid, activated, cloud_uuid, cloud_credential_uuid, model_type_id, life_id, name, qualifier)
VALUES (?, true, 'cloud-uuid', 'cred-uuid', 0, 0, 'controller', 'admin')`, modelUUID.String())

	// Seed model DB with an alive machine and controller unit.
	execSQL(c, modelDB, `INSERT INTO space (uuid, name) VALUES ('space', 'restored')`)
	execSQL(c, modelDB, `INSERT INTO net_node (uuid) VALUES ('machine-node'), ('unit-node')`)
	execSQL(c, modelDB, `INSERT INTO machine (uuid, name, net_node_uuid, life_id) VALUES ('m-uuid', '7', 'machine-node', 0)`)
	execSQL(c, modelDB, `INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id) VALUES ('m-uuid', 0, 'old-inst')`)
	execSQL(c, modelDB, `INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'controller')`)
	execSQL(c, modelDB, `INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES ('app', 'controller', 0, 'charm', 'space')`)
	execSQL(c, modelDB, `INSERT INTO application_controller (application_uuid) VALUES ('app')`)
	execSQL(c, modelDB, `INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid) VALUES ('u-uuid', 'controller/0', 0, 'app', 'unit-node', 'charm')`)

	var returnNilRunner bool
	svc, err := services.NewRecoveryServices(services.RecoveryServicesConfig{
		Controller: ctrlRunner,
		Logger:     log,
		WithModelDatabase: func(_ context.Context, gotModel string, fn func(coredatabase.TxnRunner) error) error {
			c.Check(gotModel, tc.Equals, modelUUID.String())
			if returnNilRunner {
				return fn(nil)
			}
			return fn(newTestTxnRunner(modelDB, c.Context().Done()))
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	// Invalid model UUID or nil callback fails before opening model DB.
	c.Check(svc.WithModel(c.Context(), "invalid", func(services.RecoveryModelServices) error { return nil }), tc.NotNil)
	c.Check(func() { _ = svc.WithModel(c.Context(), modelUUID, nil) }, tc.PanicMatches, "recovery model callback is required")

	returnNilRunner = true
	c.Check(func() {
		_ = svc.WithModel(c.Context(), modelUUID, func(services.RecoveryModelServices) error { return nil })
	}, tc.PanicMatches, "model database factory returned nil runner")
	returnNilRunner = false

	// Reconcile credential via real credential service.
	key, valid, err := svc.Credentials.GetModelCredentialStatus(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(valid, tc.IsFalse)
	c.Check(key, tc.Equals, corecredential.Key{Cloud: "aws", Owner: user.AdminUserName, Name: "archived-cred"})

	updated := cloud.NewNamedCredential(key.Name, cloud.AccessKeyAuthType, map[string]string{"new-key": "new-val"}, false)
	c.Assert(svc.Credentials.UpdateCloudCredential(c.Context(), key, updated), tc.ErrorIsNil)

	// Unsupported auth type is rejected by real credential validation.
	bad := cloud.NewNamedCredential(key.Name, cloud.UserPassAuthType, map[string]string{"k": "v"}, false)
	c.Check(svc.Credentials.UpdateCloudCredential(c.Context(), key, bad), tc.ErrorMatches, ".*not supported.*")

	// Credential UUID was preserved and attributes/status updated.
	var credUUID string
	var revoked, invalid bool
	c.Assert(ctrlDB.QueryRowContext(c.Context(), `
SELECT uuid, revoked, invalid FROM cloud_credential WHERE name = 'archived-cred'`).Scan(&credUUID, &revoked, &invalid), tc.ErrorIsNil)
	c.Check(credUUID, tc.Equals, "cred-uuid")
	c.Check(revoked, tc.IsFalse)
	c.Check(invalid, tc.IsFalse)

	// Reconcile machine & unit via WithModel domain services.
	err = svc.WithModel(c.Context(), modelUUID, func(model services.RecoveryModelServices) error {
		if err := model.Machine.RebindMachineCloudInstance(
			c.Context(), coremachine.Name("7"), instance.Id("new-inst"), "", "nonce", nil,
		); err != nil {
			return errors.Capture(err)
		}
		return model.Application.SetControllerUnitFQDN(
			c.Context(), coreunit.Name("controller/0"), "controller-0", "controller-0.svc",
		)
	})
	c.Assert(err, tc.ErrorIsNil)

	var instID, fqdn string
	c.Assert(modelDB.QueryRowContext(c.Context(), `SELECT instance_id FROM machine_cloud_instance WHERE machine_uuid = 'm-uuid'`).Scan(&instID), tc.ErrorIsNil)
	c.Check(instID, tc.Equals, "new-inst")
	c.Assert(modelDB.QueryRowContext(c.Context(), `
SELECT fa.address FROM fqdn_address AS fa
JOIN net_node_fqdn_address AS nnfa ON nnfa.address_uuid = fa.uuid
WHERE nnfa.net_node_uuid = 'unit-node'`).Scan(&fqdn), tc.ErrorIsNil)
	c.Check(fqdn, tc.Equals, "controller-0.svc")
}

func (s *recoveryServicesSuite) TestObjectStoreServicesScopedToControllerAndModel(c *tc.C) {
	log := loggertesting.WrapCheckLog(c)
	ctrlDB := openMigratedMemoryDB(c, schema.ControllerDDL())
	modelDB := openMigratedMemoryDB(c, schema.ModelDDL())
	ctrlRunner := newTestTxnRunner(ctrlDB, c.Context().Done())

	const modelUUID coremodel.UUID = "c0ffee00-aaaa-2222-3333-444455556666"

	execSQL(c, ctrlDB, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ('ctrl-blob', 'ctrl-256', 'ctrl-384', 11)`)
	execSQL(c, ctrlDB, `
INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ('tools.tar.gz', 'ctrl-blob')`)

	execSQL(c, modelDB, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ('model-blob', 'model-256', 'model-384', 22)`)
	execSQL(c, modelDB, `
INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ('charm.ash', 'model-blob')`)

	var opens int
	svc, err := services.NewRecoveryServices(services.RecoveryServicesConfig{
		Controller: ctrlRunner,
		Logger:     log,
		WithModelDatabase: func(_ context.Context, gotModel string, fn func(coredatabase.TxnRunner) error) error {
			c.Check(gotModel, tc.Equals, modelUUID.String())
			opens++
			return fn(newTestTxnRunner(modelDB, c.Context().Done()))
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	ctrlPaths, err := svc.ObjectStore.GetObjectMetadataPaths(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ctrlPaths, tc.DeepEquals, []domainrecovery.ObjectMetadataPath{
		{Path: "tools.tar.gz", SHA256: "ctrl-256", SHA384: "ctrl-384", Size: 11},
	})

	var modelPaths []domainrecovery.ObjectMetadataPath
	err = svc.WithModel(c.Context(), modelUUID, func(model services.RecoveryModelServices) error {
		var err error
		modelPaths, err = model.ObjectStore.GetObjectMetadataPaths(c.Context())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelPaths, tc.DeepEquals, []domainrecovery.ObjectMetadataPath{
		{Path: "charm.ash", SHA256: "model-256", SHA384: "model-384", Size: 22},
	})

	c.Assert(svc.ObjectStore.RecordObjectPlacements(c.Context(), "7"), tc.ErrorIsNil)
	err = svc.WithModel(c.Context(), modelUUID, func(model services.RecoveryModelServices) error {
		return model.ObjectStore.RecordObjectPlacements(c.Context(), "7")
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(opens, tc.Equals, 2)

	var ctrlNode, modelNode string
	c.Assert(ctrlDB.QueryRowContext(c.Context(), `
SELECT node_id FROM object_store_placement WHERE uuid = 'ctrl-blob'`).Scan(&ctrlNode), tc.ErrorIsNil)
	c.Check(ctrlNode, tc.Equals, "7")
	c.Assert(modelDB.QueryRowContext(c.Context(), `
SELECT node_id FROM object_store_placement WHERE uuid = 'model-blob'`).Scan(&modelNode), tc.ErrorIsNil)
	c.Check(modelNode, tc.Equals, "7")
}

func openMigratedMemoryDB(c *tc.C, s database.Schema) *sql.DB {
	c.Helper()
	db, err := sql.Open("sqlite3", ":memory:?_foreign_keys=on")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = db.Close() })
	runner := newTestTxnRunner(db, c.Context().Done())
	err = database.NewDBMigration(runner, loggertesting.WrapCheckLog(c), s).Apply(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	return db
}

func execSQL(c *tc.C, db *sql.DB, query string, args ...any) {
	c.Helper()
	_, err := db.ExecContext(c.Context(), query, args...)
	c.Assert(err, tc.ErrorIsNil)
}

type testTxnRunner struct {
	db     *sqlair.DB
	runner *txn.RetryingTxnRunner
	dying  <-chan struct{}
}

func newTestTxnRunner(db *sql.DB, dying <-chan struct{}) coredatabase.TxnRunner {
	return &testTxnRunner{
		db:     sqlair.NewDB(db),
		runner: txn.NewRetryingTxnRunner(txn.WithTimeout(0)),
		dying:  dying,
	}
}

func (r *testTxnRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	return errors.Capture(r.runner.Retry(ctx, func() error {
		return r.runner.Txn(ctx, r.db, fn)
	}))
}

func (r *testTxnRunner) StdTxn(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	return errors.Capture(r.runner.Retry(ctx, func() error {
		return r.runner.StdTxn(ctx, r.db.PlainDB(), fn)
	}))
}

func (r *testTxnRunner) Dying() <-chan struct{} {
	return r.dying
}

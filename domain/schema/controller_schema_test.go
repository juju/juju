// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/juju/collections/set"
	"github.com/juju/tc"
	"github.com/juju/utils/v4"
	_ "github.com/mattn/go-sqlite3"

	"github.com/juju/juju/core/version"
)

type controllerSchemaSuite struct {
	schemaBaseSuite
}

func TestControllerSchemaSuite(t *testing.T) {
	tc.Run(t, &controllerSchemaSuite{})
}

func (s *controllerSchemaSuite) TestModelAllWithoutAndWithController(c *tc.C) {
	s.applyDDL(c, ControllerDDL())
	s.assertExecSQL(c, `INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
VALUES ('cloud', 'cloud', 1, '', FALSE)`)
	s.assertExecSQL(c, `INSERT INTO model (uuid, cloud_uuid, model_type_id, life_id, name, qualifier)
VALUES ('controller-model', 'cloud', 0, 0, 'controller-model', 'admin'),
       ('workload-model', 'cloud', 0, 0, 'workload-model', 'admin')`)

	type modelRow struct {
		uuid              string
		controllerUUID    sql.NullString
		isControllerModel bool
	}
	checkModels := func(want []modelRow) {
		rows, err := s.DB().QueryContext(c.Context(), `
SELECT uuid, controller_uuid, is_controller_model FROM v_model_all ORDER BY uuid`)
		c.Assert(err, tc.ErrorIsNil)
		defer func() { _ = rows.Close() }()

		var got []modelRow
		for rows.Next() {
			var model modelRow
			err := rows.Scan(&model.uuid, &model.controllerUUID, &model.isControllerModel)
			c.Assert(err, tc.ErrorIsNil)
			got = append(got, model)
		}
		c.Assert(rows.Err(), tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, want)
	}

	checkModels([]modelRow{
		{uuid: "controller-model"},
		{uuid: "workload-model"},
	})

	s.assertExecSQL(c, `INSERT INTO controller (uuid, model_uuid, target_version)
VALUES ('controller', 'controller-model', '4.2.0')`)
	checkModels([]modelRow{
		{uuid: "controller-model", controllerUUID: sql.NullString{String: "controller", Valid: true}, isControllerModel: true},
		{uuid: "workload-model", controllerUUID: sql.NullString{String: "controller", Valid: true}},
	})
}

func (s *controllerSchemaSuite) TestCheckNoPatchFilesForNonMatchingMajorMinor(c *tc.C) {
	for _, postPatch := range controllerPostPatchFilesByVersion {
		if postPatch.version.Major != version.Current.Major || postPatch.version.Minor != version.Current.Minor {
			c.Fatalf("found post-patch file for version %v, but current version is %v", postPatch.version, version.Current)
		}
	}
}

func (s *controllerSchemaSuite) TestCheckNoUnusedPostPatchFiles(c *tc.C) {
	encodedPatches := set.NewStrings()
	for _, postPatch := range controllerPostPatchFilesByVersion {
		encodedPatches = encodedPatches.Union(set.NewStrings(postPatch.files...))
	}

	embedded, err := controllerSchemaDir.ReadDir("controller/sql")
	c.Assert(err, tc.ErrorIsNil)

	embeddedPatches := set.NewStrings()
	for _, entry := range embedded {
		name := entry.Name()
		if !strings.HasSuffix(name, ".PATCH.sql") {
			continue
		}
		embeddedPatches.Add(name)
	}

	unused := embeddedPatches.Difference(encodedPatches)
	c.Assert(unused.Size(), tc.Equals, 0, tc.Commentf("unused post-patch files: %v", unused.SortedValues()))
}

func (s *controllerSchemaSuite) TestApplyDDLIdempotent(c *tc.C) {
	s.applyDDL(c, ControllerDDL())
	s.reapplyDDL(c, ControllerDDL())
}

func (s *controllerSchemaSuite) TestControllerDDLForVersionsApplyCumulatively(c *tc.C) {
	current := version.Current
	if current.Patch == 0 || len(controllerPostPatchFilesByVersion) == 0 {
		c.Skip("no patches to test")
	}

	version := version.Current
	version.Patch = 0
	initalPatches := ControllerDDLForVersion(version)
	s.applyDDL(c, initalPatches)

	for _, postPatch := range controllerPostPatchFilesByVersion {
		ddl := ControllerDDLForVersion(postPatch.version)
		c.Logf("Applying controller DDL for version %v", postPatch.version)
		s.reapplyDDL(c, ddl)
	}
}

func (s *controllerSchemaSuite) TestControllerTables(c *tc.C) {
	c.Logf("Committing schema DDL")

	s.applyDDL(c, ControllerDDL())

	// Ensure that each table is present.
	expected := set.NewStrings(
		// Namespaces for DQlite
		"namespace_list",

		// Autocert cache
		"autocert_cache",
		"autocert_cache_encoding",

		// Leases
		"lease",
		"lease_type",
		"lease_pin",

		// Change log
		"change_log",
		"change_log_edit_type",
		"change_log_namespace",
		"change_log_witness",

		// Cloud
		"cloud",
		"auth_type",
		"cloud_auth_type",
		"cloud_ca_cert",
		"cloud_credential",
		"cloud_credential_attribute",
		"cloud_defaults",
		"cloud_region",
		"cloud_region_defaults",
		"cloud_type",

		// External controller
		"external_controller",
		"external_controller_address",
		"external_model",

		// Model
		"model",
		"model_namespace",
		"model_type",

		// Life
		"life",

		// Controller config
		"controller",
		"controller_config",

		// Kubernetes controller service bootstrap configuration
		"controller_k8s_service",

		// Password hash algorithm for controller nodes
		"password_hash_algorithm",

		// Controller nodes
		"controller_node",
		"controller_node_agent_version",
		"controller_node_password",
		"controller_node_nonce",

		// Controller API addresses
		"controller_api_address",
		"controller_agent_address",
		"controller_client_address",
		"controller_peer_address",

		// Model migration
		"model_migration_phase",
		"model_migration_export",
		"model_migration_export_target_auth",
		"model_migration_export_phase",
		"model_migration_export_status",
		"model_migration_export_minion_sync",
		"model_migration_export_offer",
		"model_migration_redirect",
		"model_migration_redirect_user",
		"model_database_deletion",
		"model_authorized_keys",
		"model_migration_import",
		"model_migration_import_phase_type",
		"model_migration_import_offer",
		"model_migration_import_external_controller_model",

		// Upgrade info
		"upgrade_info",
		"upgrade_info_controller_node",
		"upgrade_state_type",

		// Object store metadata
		"object_store_backend_s3_config",
		"object_store_backend_type",
		"object_store_backend",
		"object_store_drain_info",
		"object_store_drain_phase_type",
		"object_store_metadata_path",
		"object_store_metadata",
		"object_store_placement",

		// SSH Keys
		"ssh_fingerprint_hash_algorithm",

		// Users
		"user",
		"user_authentication",
		"user_password",
		"user_activation_key",
		"model_last_login",
		"user_public_ssh_key",

		// Flags
		"flag",

		// Permissions
		"permission_access_type",
		"permission_object_access",
		"permission_object_type",
		"permission",

		// OpenFGA
		"openfga_assertion",
		"openfga_authorization_model",
		"openfga_store",
		"openfga_tuple",

		// Secret backends
		"secret_backend",
		"secret_backend_config",
		"secret_backend_origin",
		"secret_backend_rotation",
		"secret_backend_type",
		"secret_backend_reference",
		"model_secret_backend",

		// macaroon bakery
		"bakery_config",
		"macaroon_root_key",
		"user_macaroon_root_key",

		// cloud image metadata
		"architecture",
		"cloud_image_metadata",

		// Agent binary metadata.
		"agent_binary_store",

		// Tracing config
		"charm_tracing_config",
		"workload_tracing_config",

		// Logging config
		"logging_loki_config",

		// SSH host keys
		"ssh_key_algorithm_type",
		"controller_ssh_host_key",
		"controller_ssh_server_port",
	)
	got := readEntityNames(c, s.DB(), "table")
	wanted := expected.Union(internalTableNames)
	c.Assert(got, tc.SameContents, wanted.SortedValues(), tc.Commentf(
		"additive: %v, deletion: %v",
		set.NewStrings(got...).Difference(wanted).SortedValues(),
		wanted.Difference(set.NewStrings(got...)).SortedValues(),
	))
}

func (s *controllerSchemaSuite) TestControllerViews(c *tc.C) {
	c.Logf("Committing schema DDL")

	s.applyDDL(c, ControllerDDL())

	// Ensure that each view is present.
	expected := set.NewStrings(
		"v_user_auth",
		"v_user_last_login",

		// Controller and controller config
		"v_controller_config",

		// Cloud
		"v_cloud",
		"v_cloud_auth",

		// v_cloud_credential
		"v_cloud_credential",
		"v_cloud_credential_attribute",

		// Models
		"v_model",
		"v_model_all",
		"v_model_state",
		"v_model_authorized_keys",

		// Secret backends
		"v_model_secret_backend",

		// Permissions
		"v_permission",
		"v_permission_cloud",
		"v_permission_controller",
		"v_permission_model",
		"v_permission_offer",
		"v_everyone_external",

		// Object store metadata
		"v_object_store_metadata",

		// Agent binary store
		"v_agent_binary_store",
	)
	c.Assert(readEntityNames(c, s.DB(), "view"), tc.SameContents, expected.SortedValues())
}

func (s *controllerSchemaSuite) TestControllerTriggers(c *tc.C) {
	s.applyDDL(c, ControllerDDL())

	// Expected changelog triggers. Additional triggers are not included and
	// can be added to the addition list.
	expected := set.NewStrings(
		"trg_log_cloud_credential_insert",
		"trg_log_cloud_credential_update",
		"trg_log_cloud_credential_delete",

		"trg_log_cloud_credential_attribute_insert",
		"trg_log_cloud_credential_attribute_update",
		"trg_log_cloud_credential_attribute_delete",

		"trg_log_cloud_insert",
		"trg_log_cloud_update",
		"trg_log_cloud_delete",

		"trg_log_cloud_ca_cert_insert",
		"trg_log_cloud_ca_cert_update",
		"trg_log_cloud_ca_cert_delete",

		"trg_log_controller_config_insert",
		"trg_log_controller_config_update",
		"trg_log_controller_config_delete",

		"trg_log_controller_api_address_insert",
		"trg_log_controller_api_address_update",
		"trg_log_controller_api_address_delete",

		"trg_log_controller_agent_address_insert",
		"trg_log_controller_agent_address_update",
		"trg_log_controller_agent_address_delete",

		"trg_log_controller_client_address_insert",
		"trg_log_controller_client_address_update",
		"trg_log_controller_client_address_delete",

		"trg_log_controller_peer_address_insert",
		"trg_log_controller_peer_address_update",
		"trg_log_controller_peer_address_delete",

		"trg_log_controller_node_insert",
		"trg_log_controller_node_update",
		"trg_log_controller_node_delete",

		"trg_log_controller_ssh_server_port_insert",
		"trg_log_controller_ssh_server_port_update",
		"trg_log_controller_ssh_server_port_delete",

		"trg_log_external_controller_insert",
		"trg_log_external_controller_update",
		"trg_log_external_controller_delete",

		"trg_log_model_migration_export_insert",
		"trg_log_model_migration_export_update",
		"trg_log_model_migration_export_delete",

		"trg_log_model_migration_export_phase_insert",
		"trg_log_model_migration_export_phase_update",
		"trg_log_model_migration_export_phase_delete",

		"trg_log_model_migration_export_minion_sync_insert",
		"trg_log_model_migration_export_minion_sync_update",
		"trg_log_model_migration_export_minion_sync_delete",

		"trg_log_model_migration_import_insert",
		"trg_log_model_migration_import_update",
		"trg_log_model_migration_import_delete",

		"trg_log_model_database_deletion_insert",
		"trg_log_model_database_deletion_update",
		"trg_log_model_database_deletion_delete",

		"trg_log_object_store_metadata_path_insert",
		"trg_log_object_store_metadata_path_update",
		"trg_log_object_store_metadata_path_delete",

		"trg_log_upgrade_info_controller_node_insert",
		"trg_log_upgrade_info_controller_node_update",
		"trg_log_upgrade_info_controller_node_delete",

		"trg_log_upgrade_info_insert",
		"trg_log_upgrade_info_update",
		"trg_log_upgrade_info_delete",

		"trg_log_secret_backend_rotation_insert",
		"trg_log_secret_backend_rotation_update",
		"trg_log_secret_backend_rotation_delete",

		"trg_log_model_secret_backend_insert",
		"trg_log_model_secret_backend_update",
		"trg_log_model_secret_backend_delete",

		"trg_log_model_authorized_keys_insert",
		"trg_log_model_authorized_keys_update",
		"trg_log_model_authorized_keys_delete",

		"trg_log_model_insert",
		"trg_log_model_update",
		"trg_log_model_delete",

		"trg_log_user_authentication_insert",
		"trg_log_user_authentication_update",
		"trg_log_user_authentication_delete",

		"trg_log_object_store_drain_info_insert",
		"trg_log_object_store_drain_info_update",
		"trg_log_object_store_drain_info_delete",

		"trg_log_object_store_backend_delete",
		"trg_log_object_store_backend_insert",
		"trg_log_object_store_backend_update",

		"trg_log_logging_loki_config_insert",
		"trg_log_logging_loki_config_update",
		"trg_log_logging_loki_config_delete",

		"trg_log_workload_tracing_config_insert",
		"trg_log_workload_tracing_config_update",
		"trg_log_workload_tracing_config_delete",
	)

	// These are additional triggers that are not change log triggers, but
	// will be present in the schema.
	additional := set.NewStrings(
		"trg_secret_backend_immutable_update",
		"trg_secret_backend_immutable_delete",
	)
	got := readEntityNames(c, s.DB(), "trigger")
	wanted := expected.Union(additional)
	c.Assert(got, tc.SameContents, wanted.SortedValues(), tc.Commentf(
		"additive: %v, deletion: %v",
		set.NewStrings(got...).Difference(wanted).SortedValues(),
		wanted.Difference(set.NewStrings(got...)).SortedValues(),
	))
}

func (s *controllerSchemaSuite) TestControllerTriggersForImmutableTables(c *tc.C) {
	s.applyDDL(c, ControllerDDL())

	backendUUID1 := utils.MustNewUUID().String()
	backendUUID2 := utils.MustNewUUID().String()
	backendUUID3 := utils.MustNewUUID().String()
	backendUUID4 := utils.MustNewUUID().String()
	s.assertExecSQL(c,
		"INSERT INTO secret_backend (uuid, name, backend_type_id, origin_id) VALUES (?, 'controller-sb', 0, 0);",
		backendUUID1)
	s.assertExecSQL(c,
		"INSERT INTO secret_backend (uuid, name, backend_type_id, origin_id) VALUES (?, 'kubernetes-sb', 1, 0);",
		backendUUID2)
	s.assertExecSQL(c,
		"INSERT INTO secret_backend (uuid, name, backend_type_id, origin_id) VALUES (?, 'user-k8s-sb', 1, 1);",
		backendUUID3)
	s.assertExecSQL(c,
		"INSERT INTO secret_backend (uuid, name, backend_type_id, origin_id) VALUES (?, 'user-controller-sb', 0, 1);",
		backendUUID4)
	s.assertExecSQLError(c,
		"UPDATE secret_backend SET name = 'new-name' WHERE uuid = ?",
		"built-in secret backends are immutable", backendUUID1)
	s.assertExecSQLError(c,
		"UPDATE secret_backend SET name = 'new-name' WHERE uuid = ?",
		"built-in secret backends are immutable", backendUUID2)
	s.assertExecSQL(c,
		"UPDATE secret_backend SET name = 'new-name' WHERE uuid = ?",
		backendUUID3)
	s.assertExecSQL(c,
		"UPDATE secret_backend SET name = 'another-name' WHERE uuid = ?",
		backendUUID4)

	s.assertExecSQLError(c,
		"DELETE FROM secret_backend WHERE uuid = ?;",
		"built-in secret backends are immutable", backendUUID1)
	s.assertExecSQLError(c,
		"DELETE FROM secret_backend WHERE uuid = ?;",
		"built-in secret backends are immutable", backendUUID2)
	s.assertExecSQL(c,
		"DELETE FROM secret_backend WHERE uuid = ?;",
		backendUUID3)
	s.assertExecSQL(c,
		"DELETE FROM secret_backend WHERE uuid = ?;",
		backendUUID4)
}

// TestVModelStateMigratingForImportPhases asserts that v_model_state.migrating
// is true while a model_migration_import claim exists in any of its phases
// (importing, activating, aborting) and false once the claim is deleted. The
// migrating signal is purely claim-existence based, so successful activation
// (which deletes the claim) is the only thing that clears it.
func (s *controllerSchemaSuite) TestVModelStateMigratingForImportPhases(c *tc.C) {
	s.applyDDL(c, ControllerDDL())

	cloudUUID := utils.MustNewUUID().String()
	s.assertExecSQL(c,
		"INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify) VALUES (?, 'test-cloud', 1, '', FALSE);",
		cloudUUID)

	modelUUID := utils.MustNewUUID().String()
	s.assertExecSQL(c,
		"INSERT INTO model (uuid, activated, cloud_uuid, model_type_id, life_id, name, qualifier) VALUES (?, TRUE, ?, 0, 0, 'test-model', 'prod');",
		modelUUID, cloudUUID)

	migrating := func() int {
		var migrating int
		row := s.DB().QueryRow("SELECT migrating FROM v_model_state WHERE uuid = ?", modelUUID)
		c.Assert(row.Scan(&migrating), tc.ErrorIsNil)
		return migrating
	}

	// With no import claim, the model is not migrating.
	c.Check(migrating(), tc.Equals, 0)

	// Every claim phase (importing=0, activating=1, aborting=2) must surface as
	// migrating=true.
	for _, phaseTypeID := range []int{0, 1, 2} {
		importUUID := utils.MustNewUUID().String()
		s.assertExecSQL(c,
			"INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at) VALUES (?, ?, 'source-migration-uuid', ?, '2026-01-02T03:04:05Z');",
			importUUID, modelUUID, phaseTypeID)
		c.Check(migrating(), tc.Equals, 1, tc.Commentf("expected migrating for phase_type_id %d", phaseTypeID))

		s.assertExecSQL(c, "DELETE FROM model_migration_import WHERE uuid = ?;", importUUID)
		c.Check(migrating(), tc.Equals, 0, tc.Commentf("expected not migrating after deleting phase_type_id %d claim", phaseTypeID))
	}

	// A phase_type_id with no lookup row is rejected by the FK.
	s.assertExecSQLError(c,
		"INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at) VALUES (?, ?, 'source-migration-uuid', 99, '2026-01-02T03:04:05Z');",
		"(?s).*FOREIGN KEY constraint failed.*", utils.MustNewUUID().String(), modelUUID)
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/juju/tc"
	"gopkg.in/yaml.v3"

	exportcontroller "github.com/juju/juju/domain/export/state/controller"
	exportmodel "github.com/juju/juju/domain/export/state/model"
	controllertypes "github.com/juju/juju/domain/export/types/controller/v4_1_0"
	modeltypes "github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/domain/recovery/service"
	"github.com/juju/juju/domain/recovery/state"
	schematesting "github.com/juju/juju/domain/schema/testing"
)

type controllerSuite struct{ schematesting.ControllerSuite }
type modelSuite struct{ schematesting.ModelSuite }

func TestControllerSuite(t *testing.T) { tc.Run(t, &controllerSuite{}) }
func TestModelSuite(t *testing.T)      { tc.Run(t, &modelSuite{}) }

// Exercise the real export representation, including every emitted table key,
// through YAML back into SQLair bindings.
func (s *controllerSuite) TestExportDecodeLoadSmoke(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO controller_ssh_server_port VALUES (8022)`)
	before, after := s.roundTripController(c, "0", func(*recovery.ControllerDump) {
		execSQL(c, s.DB(), `DELETE FROM controller_ssh_server_port`)
	})
	c.Check(after.ControllerSshServerPort, tc.DeepEquals, before.ControllerSshServerPort)
}

func (s *controllerSuite) TestRoundTripRestoresControllerK8sService(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO controller (uuid, model_uuid, target_version) VALUES ('ctrl-uuid', 'model-uuid', '4.1.0')`)
	execSQL(c, s.DB(), `INSERT INTO controller_k8s_service VALUES ('ctrl-uuid', 'external', 'controller.example.com', '1.2.3.4,5.6.7.8')`)
	before, after := s.roundTripController(c, "0", func(*recovery.ControllerDump) {
		execSQL(c, s.DB(), `DELETE FROM controller_k8s_service`)
		execSQL(c, s.DB(), `DELETE FROM controller`)
	})
	c.Check(after.Controller, tc.DeepEquals, before.Controller)
	c.Check(after.ControllerK8sService, tc.DeepEquals, before.ControllerK8sService)
}

func (s *controllerSuite) TestRoundTripPreservesBinaryStorage(c *tc.C) {
	key := []byte{0, 128, 255}
	execSQL(c, s.DB(), `INSERT INTO macaroon_root_key VALUES (?, '2026-01-01', '2027-01-01', ?)`, key, key)
	execSQL(c, s.DB(), `INSERT INTO controller_ssh_host_key VALUES ('key', 0, 'ssh-key', ?)`, key)
	before, after := s.roundTripController(c, "0", func(*recovery.ControllerDump) {
		execSQL(c, s.DB(), `DELETE FROM macaroon_root_key`)
		execSQL(c, s.DB(), `DELETE FROM controller_ssh_host_key`)
	})
	c.Check(after.MacaroonRootKey, tc.DeepEquals, before.MacaroonRootKey)
	c.Check(after.ControllerSshHostKey, tc.DeepEquals, before.ControllerSshHostKey)
	// Consumers bind the key ID as bytes, so restoring it as TEXT would make
	// the lookup fail even though a second export looks identical.
	var restored []byte
	err := s.DB().QueryRowContext(c.Context(), `SELECT root_key FROM macaroon_root_key WHERE id = ?`, key).Scan(&restored)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(restored, tc.DeepEquals, key)
	checkString(c, s.DB(), `SELECT typeof(root_key) FROM macaroon_root_key`, "blob")
	checkString(c, s.DB(), `SELECT typeof(public_key) FROM controller_ssh_host_key`, "blob")
}

func (s *controllerSuite) TestRoundTripRestoresOpenFGA(c *tc.C) {
	execSQL(c, s.DB(), `
INSERT INTO openfga_assertion (store_id, model_id, assertions)
SELECT store_id, model_id, X'0201' FROM openfga_authorization_model`)
	execSQL(c, s.DB(), `
INSERT INTO openfga_tuple (
    store_id, object_type, object_id, relation, user_object_type, user_object_id, user_relation, user_type,
    ulid, condition_name, condition_context
)
SELECT id, 'offer', 'offer-id', 'read', 'user', '*', '', 'userset', '01J00000000000000000000002', 'active', X'0102'
FROM openfga_store
UNION ALL
SELECT id, 'offer', 'offer-id', 'read', 'user', 'alice@external', '', 'user', '01J00000000000000000000003', '', NULL
FROM openfga_store
UNION ALL
SELECT id, 'offer', 'offer-id', 'read', 'group', 'ops', 'member', 'userset', '01J00000000000000000000004', '', NULL
FROM openfga_store
UNION ALL
SELECT id, 'offer', 'offer-id', 'read', 'group', 'ops', 'owner', 'userset', '01J00000000000000000000005', '', NULL
FROM openfga_store`)
	before, after := s.roundTripController(c, "0", func(*recovery.ControllerDump) {
		execSQL(c, s.DB(), `DELETE FROM openfga_tuple`)
		execSQL(c, s.DB(), `DELETE FROM openfga_assertion; DELETE FROM openfga_authorization_model; DELETE FROM openfga_store`)
	})

	c.Check(after.OpenfgaStore, tc.DeepEquals, before.OpenfgaStore)
	c.Check(after.OpenfgaAuthorizationModel, tc.DeepEquals, before.OpenfgaAuthorizationModel)
	c.Check(after.OpenfgaAssertion, tc.DeepEquals, before.OpenfgaAssertion)
	c.Check(before.OpenfgaTuple, tc.HasLen, 4)
	c.Check(after.OpenfgaTuple, tc.SameContents, before.OpenfgaTuple)
}

func (s *controllerSuite) TestRoundTripPreservesNullableValues(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO flag (name, value, description) VALUES
('roundtrip-null', NULL, ''), ('roundtrip-false', FALSE, ''), ('roundtrip-true', TRUE, '')`)
	execSQL(c, s.DB(), `INSERT INTO model_migration_redirect (model_uuid, source_migration_uuid,
target_controller_uuid, target_addresses, target_ca_cert, created_at, completed_at)
VALUES ('roundtrip-null', 'migration', 'target', '', '', '2026-01-01 00:00:00', NULL),
       ('roundtrip-set', 'migration', 'target', '', '', '2026-01-01 00:00:00', '2026-01-02 03:04:05')`)
	before, after := s.roundTripController(c, "0", func(*recovery.ControllerDump) {
		execSQL(c, s.DB(), `DELETE FROM flag WHERE name LIKE 'roundtrip-%'`)
		execSQL(c, s.DB(), `DELETE FROM model_migration_redirect WHERE model_uuid LIKE 'roundtrip-%'`)
	})
	c.Check(after.Flag, tc.SameContents, before.Flag)
	c.Check(after.ModelMigrationRedirect, tc.SameContents, before.ModelMigrationRedirect)
	for _, test := range []struct {
		name   string
		isNull bool
		value  bool
	}{
		{"roundtrip-null", true, false},
		{"roundtrip-false", false, false},
		{"roundtrip-true", false, true},
	} {
		var isNull, value bool
		err := s.DB().QueryRowContext(c.Context(),
			`SELECT value IS NULL, COALESCE(value, FALSE) FROM flag WHERE name = ?`, test.name).Scan(&isNull, &value)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isNull, tc.Equals, test.isNull, tc.Commentf("%s", test.name))
		c.Check(value, tc.Equals, test.value, tc.Commentf("%s", test.name))
	}
	checkString(c, s.DB(), `SELECT typeof(completed_at) FROM model_migration_redirect WHERE model_uuid = 'roundtrip-null'`, "null")
	checkString(c, s.DB(), `SELECT strftime('%Y-%m-%d %H:%M:%S', completed_at) FROM model_migration_redirect WHERE model_uuid = 'roundtrip-set'`, "2026-01-02 03:04:05")
}

func (s *controllerSuite) TestLoadKeepsTargetLocalTables(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO controller_node_password (controller_id, password_hash) VALUES ('0', 'source')`)
	before, after := s.roundTripController(c, "0", func(dump *recovery.ControllerDump) {
		c.Check(dump.Present["controller_node"], tc.IsFalse)
		c.Check(dump.Present["controller_node_password"], tc.IsFalse)
		c.Check(dump.Present["schema"], tc.IsFalse)
		execSQL(c, s.DB(), `UPDATE controller_node_password SET password_hash = 'target'`)
		// Direct callers cannot override the exclusion policy through Present.
		dump.Present["controller_node"] = true
		dump.Present["controller_node_password"] = true
		dump.Present["schema"] = true
	})
	c.Check(after.ControllerNode, tc.DeepEquals, before.ControllerNode)
	c.Check(after.Schema, tc.DeepEquals, before.Schema)
	checkString(c, s.DB(), `SELECT password_hash FROM controller_node_password WHERE controller_id = '0'`, "target")
}

func (s *controllerSuite) TestLoadRebuildsObjectStorePlacement(c *tc.C) {
	seedBlob(c, s.DB(), "source")
	before, after := s.roundTripController(c, "replacement", func(dump *recovery.ControllerDump) {
		c.Check(dump.Present["object_store_placement"], tc.IsFalse)
		// Direct callers cannot override the exclusion policy through
		// Present: placements are rebuilt for the target, never replayed.
		dump.Present["object_store_placement"] = true
		execSQL(c, s.DB(), `DELETE FROM object_store_placement`)
	})
	c.Check(after.ObjectStoreMetadata, tc.DeepEquals, before.ObjectStoreMetadata)
	checkPlacement(c, s.DB(), "replacement")
}

// Exercise the real export representation, including every emitted table key,
// through YAML back into SQLair bindings.
func (s *modelSuite) TestExportDecodeLoadSmoke(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO sequence (namespace, value) VALUES ('machine', 7)`)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM sequence`)
	})
	c.Check(after.Sequence, tc.DeepEquals, before.Sequence)
}

func (s *modelSuite) TestRoundTripRestoresProviderSpace(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO space (uuid, name) VALUES ('space', 'restored')`)
	execSQL(c, s.DB(), `INSERT INTO provider_space (provider_id, space_uuid) VALUES ('provider', 'space')`)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM provider_space WHERE provider_id = 'provider'`)
		execSQL(c, s.DB(), `DELETE FROM space WHERE uuid = 'space'`)
	})
	c.Check(after.Space, tc.SameContents, before.Space)
	c.Check(after.ProviderSpace, tc.DeepEquals, before.ProviderSpace)
}

func (s *modelSuite) TestRoundTripPreservesMachineValues(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO net_node (uuid) VALUES ('node1'), ('node2'), ('node3')`)
	execSQL(c, s.DB(), `INSERT INTO machine (uuid, name, net_node_uuid, life_id, keep_instance)
VALUES ('machine1', '0', 'node1', 0, NULL),
       ('machine2', '1', 'node2', 0, FALSE),
       ('machine3', '2', 'node3', 0, TRUE)`)
	updated := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	execSQL(c, s.DB(), `UPDATE machine SET agent_started_at = ? WHERE uuid = 'machine3'`, updated)
	execSQL(c, s.DB(), `INSERT INTO machine_status (machine_uuid, status_id, data, updated_at)
VALUES ('machine1', 0, NULL, NULL), ('machine2', 1, ?, NULL), ('machine3', 2, ?, ?)`,
		[]byte{}, []byte{0, 128, 255}, updated)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM machine_status WHERE machine_uuid IN ('machine1', 'machine2', 'machine3')`)
		execSQL(c, s.DB(), `DELETE FROM machine WHERE uuid IN ('machine1', 'machine2', 'machine3')`)
		execSQL(c, s.DB(), `DELETE FROM net_node WHERE uuid IN ('node1', 'node2', 'node3')`)
	})
	c.Check(after.Machine, tc.SameContents, before.Machine)
	c.Check(after.MachineStatus, tc.SameContents, before.MachineStatus)
	checkString(c, s.DB(), `SELECT typeof(data) FROM machine_status WHERE machine_uuid = 'machine1'`, "null")
	checkString(c, s.DB(), `SELECT typeof(data) FROM machine_status WHERE machine_uuid = 'machine2'`, "blob")
	checkString(c, s.DB(), `SELECT typeof(data) FROM machine_status WHERE machine_uuid = 'machine3'`, "blob")
}

func (s *modelSuite) TestRoundTripPreservesRelationStatusIDs(c *tc.C) {
	updated := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	// Integer status IDs and nullable metadata must survive recovery, not
	// merely the migration importer.
	execSQL(c, s.DB(), `INSERT INTO relation (uuid, relation_id, life_id, scope_id)
VALUES ('joining', 0, 0, 0), ('joined', 1, 0, 0)`)
	execSQL(c, s.DB(), `INSERT INTO relation_status (relation_uuid, relation_status_type_id, message, updated_at)
VALUES ('joining', 0, NULL, NULL), ('joined', 1, 'joined', ?)`, updated)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM relation_status WHERE relation_uuid IN ('joining', 'joined')`)
	})
	c.Check(after.RelationStatus, tc.SameContents, before.RelationStatus)
	c.Check(after.RelationStatusType, tc.SameContents, before.RelationStatusType)
	checkString(c, s.DB(),
		`SELECT group_concat(DISTINCT typeof(relation_status_type_id)) FROM relation_status`, "integer")
	checkString(c, s.DB(), `SELECT group_concat(DISTINCT typeof(id)) FROM relation_status_type`, "integer")
}

func (s *modelSuite) TestRoundTripPreservesRelationSettingsHashes(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO space (uuid, name) VALUES ('space', 'restored')`)
	execSQL(c, s.DB(), `INSERT INTO net_node (uuid) VALUES ('node1')`)
	execSQL(c, s.DB(), `INSERT INTO relation (uuid, relation_id, life_id, scope_id)
VALUES ('joining', 0, 0, 0), ('joined', 1, 0, 0)`)
	execSQL(c, s.DB(), `INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'test-charm')`)
	execSQL(c, s.DB(), `INSERT INTO charm_relation (uuid, charm_uuid, name, role_id, scope_id)
VALUES ('charm-relation', 'charm', 'peer', 2, 0)`)
	execSQL(c, s.DB(), `INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('app', 'test-app', 0, 'charm', 'space')`)
	execSQL(c, s.DB(), `INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid)
VALUES ('app-endpoint', 'app', 'charm-relation')`)
	execSQL(c, s.DB(), `INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES ('joining-endpoint', 'joining', 'app-endpoint'),
       ('joined-endpoint', 'joined', 'app-endpoint')`)
	execSQL(c, s.DB(), `INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 'test-app/0', 0, 'app', 'node1', 'charm')`)
	execSQL(c, s.DB(), `INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES ('joining-unit', 'joining-endpoint', 'unit'),
       ('joined-unit', 'joined-endpoint', 'unit')`)
	execSQL(c, s.DB(), `INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256, revision)
VALUES ('joining-endpoint', 'app-hash', 10), ('joined-endpoint', 'legacy-app-hash', 0)`)
	execSQL(c, s.DB(), `INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256, revision)
VALUES ('joining-unit', 'unit-hash', 11), ('joined-unit', 'legacy-unit-hash', 0)`)
	execSQL(c, s.DB(), `INSERT INTO sequence (namespace, value) VALUES ('relation-settings_joining', 11)`)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM relation_application_settings_hash`)
		execSQL(c, s.DB(), `DELETE FROM relation_unit_settings_hash`)
		execSQL(c, s.DB(), `DELETE FROM sequence WHERE namespace = 'relation-settings_joining'`)
	})
	c.Check(before.RelationApplicationSettingsHash, tc.HasLen, 2)
	c.Check(before.RelationUnitSettingsHash, tc.HasLen, 2)
	c.Check(after.RelationApplicationSettingsHash, tc.SameContents, before.RelationApplicationSettingsHash)
	c.Check(after.RelationUnitSettingsHash, tc.SameContents, before.RelationUnitSettingsHash)
	c.Check(after.Sequence, tc.DeepEquals, before.Sequence)
}

func (s *modelSuite) TestRoundTripPreservesUnitStateRelation(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO space (uuid, name) VALUES ('space', 'restored')`)
	execSQL(c, s.DB(), `INSERT INTO net_node (uuid) VALUES ('node1')`)
	execSQL(c, s.DB(), `INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'test')`)
	execSQL(c, s.DB(), `INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('app', 'test', 0, 'charm', 'space')`)
	execSQL(c, s.DB(), `INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 'test/0', 0, 'app', 'node1', 'charm')`)
	execSQL(c, s.DB(), `INSERT INTO unit_state_relation (unit_uuid, "key", value)
VALUES ('unit', 0, 'zero'), ('unit', 1, 'one')`)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM unit_state_relation WHERE unit_uuid = 'unit'`)
	})
	c.Check(after.UnitStateRelation, tc.SameContents, before.UnitStateRelation)
	checkString(c, s.DB(),
		`SELECT group_concat(DISTINCT typeof("key")) FROM unit_state_relation`, "integer")
}

func (s *modelSuite) TestRoundTripPreservesRemovalForce(c *tc.C) {
	updated := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	execSQL(c, s.DB(), `INSERT INTO removal (uuid, removal_type_id, entity_uuid, force, scheduled_for)
VALUES ('removal1', 0, 'entity1', FALSE, ?), ('removal2', 0, 'entity2', TRUE, ?)`, updated, updated)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM removal WHERE uuid IN ('removal1', 'removal2')`)
	})
	c.Assert(before.Removal, tc.HasLen, 2)
	c.Check(after.Removal, tc.SameContents, before.Removal)
	checkString(c, s.DB(), `SELECT group_concat(uuid || '=' || CAST(force AS TEXT)) FROM (SELECT uuid, force FROM removal ORDER BY uuid)`, "removal1=0,removal2=1")
}

func (s *modelSuite) TestRoundTripPreservesNestedCharmTables(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO charm (uuid, reference_name) VALUES ('charm1', 'foo')`)
	execSQL(c, s.DB(), `INSERT INTO charm_container (charm_uuid, "key") VALUES ('charm1', 'c1')`)
	execSQL(c, s.DB(), `INSERT INTO charm_container_mount (array_index, charm_uuid, charm_container_key, storage, location)
VALUES (0, 'charm1', 'c1', 'data', '/data'), (1, 'charm1', 'c1', NULL, NULL)`)
	execSQL(c, s.DB(), `INSERT INTO charm_manifest_base (charm_uuid, array_index, nested_array_index, os_id, track, risk, branch, architecture_id)
VALUES ('charm1', 0, 0, 0, '24.04', 'stable', NULL, 0), ('charm1', 0, 1, NULL, NULL, 'stable', NULL, NULL)`)
	before, after := s.roundTripModel(c, "target", func(*recovery.ModelDump) {
		execSQL(c, s.DB(), `DELETE FROM charm_container_mount WHERE charm_uuid = 'charm1'`)
		execSQL(c, s.DB(), `DELETE FROM charm_manifest_base WHERE charm_uuid = 'charm1'`)
	})
	c.Assert(before.CharmContainerMount, tc.HasLen, 2)
	c.Check(after.CharmContainerMount, tc.SameContents, before.CharmContainerMount)
	c.Assert(before.CharmManifestBase, tc.HasLen, 2)
	c.Check(after.CharmManifestBase, tc.SameContents, before.CharmManifestBase)
}

func (s *modelSuite) TestLoadKeepsTargetSchema(c *tc.C) {
	before, after := s.roundTripModel(c, "target", func(dump *recovery.ModelDump) {
		c.Check(dump.Present["schema"], tc.IsFalse)
		// Direct callers cannot override the exclusion policy through Present.
		dump.Present["schema"] = true
		// Make the target's applied migrations differ from the archived
		// ones so keeping the target's schema rows is observable.
		execSQL(c, s.DB(), `UPDATE schema SET hash = 'target-hash'`)
	})
	// The loader keeps the target's applied migration bookkeeping: every
	// exported row still carries the target's hash.
	c.Assert(after.Schema, tc.HasLen, len(before.Schema))
	for _, row := range after.Schema {
		c.Check(row.Hash, tc.Equals, "target-hash")
	}
	checkString(c, s.DB(), `SELECT hash FROM schema`, "target-hash")
}

func (s *modelSuite) TestLoadRebuildsObjectStorePlacement(c *tc.C) {
	seedBlob(c, s.DB(), "source")
	before, after := s.roundTripModel(c, "replacement", func(dump *recovery.ModelDump) {
		c.Check(dump.Present["object_store_placement"], tc.IsFalse)
		// Direct callers cannot override the exclusion policy through
		// Present: placements are rebuilt for the target, never replayed.
		dump.Present["object_store_placement"] = true
		// No placement exists on a fresh model database. The caller supplies
		// its target explicitly, without needing a pre-existing blob to
		// infer it.
		execSQL(c, s.DB(), `DELETE FROM object_store_placement`)
	})
	c.Check(after.ObjectStoreMetadata, tc.DeepEquals, before.ObjectStoreMetadata)
	checkPlacement(c, s.DB(), "replacement")
}

func (s *controllerSuite) TestExplicitNullAndBooleanValues(c *tc.C) {
	dump, err := service.DecodeControllerDump([]byte(`payload:
  flag:
    - {name: explicit-null, value: null, description: null-value}
    - {name: explicit-false, value: false, description: false-value}
    - {name: explicit-true, value: true, description: true-value}
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, "target"), tc.ErrorIsNil)
	for _, test := range []struct {
		name string
		want sql.NullBool
	}{
		{"explicit-null", sql.NullBool{}},
		{"explicit-false", sql.NullBool{Valid: true}},
		{"explicit-true", sql.NullBool{Bool: true, Valid: true}},
	} {
		// Dqlite maps a NULL BOOLEAN to false on reads. Query nullness
		// explicitly to distinguish storage from that driver conversion.
		var got, isNull bool
		err := s.DB().QueryRowContext(c.Context(), `SELECT value IS NULL, COALESCE(value, FALSE) FROM flag WHERE name = ?`, test.name).Scan(&isNull, &got)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(isNull, tc.Equals, !test.want.Valid)
		c.Check(got, tc.Equals, test.want.Bool)
	}
}

func (s *controllerSuite) TestBinaryYAMLRoundTrip(c *tc.C) {
	for _, value := range []string{"!!binary AID/", "[0, 128, 255]", "plain"} {
		data := "payload:\n  macaroon_root_key:\n    - id: key\n      created_at: 2026-01-01T00:00:00Z\n      expires_at: 2027-01-01T00:00:00Z\n      root_key: " + value
		dump, err := service.DecodeControllerDump([]byte(data))
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, "target"), tc.ErrorIsNil)
		var got []byte
		err = s.DB().QueryRowContext(c.Context(), `SELECT root_key FROM macaroon_root_key`).Scan(&got)
		c.Assert(err, tc.ErrorIsNil)
		want := []byte{0, 128, 255}
		if value == "plain" {
			want = []byte("plain")
		}
		c.Check(got, tc.DeepEquals, want)
	}
}

func (s *modelSuite) TestForeignKeyFailureRollsBack(c *tc.C) {
	s.DB().SetMaxOpenConns(1)
	seedBlob(c, s.DB(), "original")
	execSQL(c, s.DB(), `INSERT INTO sequence VALUES ('original', 1)`)
	dump, err := service.DecodeModelDump([]byte(`payload:
  sequence: [{namespace: replacement, value: 2}]
  provider_space: [{provider_id: broken, space_uuid: missing}]
`))
	c.Assert(err, tc.ErrorIsNil)
	err = state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), dump, "replacement")
	c.Check(err, tc.ErrorMatches, `loaded database fails foreign key integrity: provider_space row 1 referencing space \(foreign key 0\)`)
	checkString(c, s.DB(), `SELECT namespace FROM sequence`, "original")
	checkPlacement(c, s.DB(), "original")
	// Failed replay must leave FK enforcement enabled on the connection.
	_, err = s.DB().ExecContext(c.Context(), `INSERT INTO provider_space VALUES ('broken', 'missing')`)
	c.Check(err, tc.NotNil)
	checkString(c, s.DB(), `PRAGMA foreign_keys`, "1")
	checkString(c, s.DB(), `PRAGMA defer_foreign_keys`, "0")
}

func (s *modelSuite) TestForeignKeyDeferralResetsAfterCommit(c *tc.C) {
	s.DB().SetMaxOpenConns(1)
	// Generated replay inserts provider_space before its parent space.
	// Source change history is skipped, but target triggers still run.
	dump, err := service.DecodeModelDump([]byte(`payload:
  provider_space: [{provider_id: provider, space_uuid: restored-space}]
  space: [{uuid: restored-space, name: restored}]
  change_log: [{changed: source-history}]
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), dump, "target"), tc.ErrorIsNil)
	checkString(c, s.DB(), `SELECT space_uuid FROM provider_space`, "restored-space")
	checkString(c, s.DB(), `PRAGMA foreign_keys`, "1")
	checkString(c, s.DB(), `PRAGMA defer_foreign_keys`, "0")
	_, err = s.DB().ExecContext(c.Context(), `INSERT INTO provider_space VALUES ('broken', 'missing')`)
	c.Check(err, tc.NotNil)
	checkString(c, s.DB(), `SELECT COUNT(*) FROM change_log WHERE changed = 'source-history'`, "0")
	checkString(c, s.DB(), `
SELECT COUNT(*)
FROM change_log AS cl
JOIN change_log_namespace AS cln ON cl.namespace_id = cln.id
WHERE cln.namespace = 'space' AND cl.changed = 'restored-space'
AND cl.edit_type_id = 1`, "1")
}

func (s *modelSuite) TestForeignKeyDiagnosticsAreBounded(c *tc.C) {
	var rows []map[string]string
	for i := range 12 {
		rows = append(rows, map[string]string{
			"provider_id": fmt.Sprintf("provider-%d", i), "space_uuid": fmt.Sprintf("missing-%d", i),
		})
	}
	data, err := yaml.Marshal(map[string]any{"payload": map[string]any{"provider_space": rows}})
	c.Assert(err, tc.ErrorIsNil)
	dump, err := service.DecodeModelDump(data)
	c.Assert(err, tc.ErrorIsNil)
	err = state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), dump, "target")
	c.Assert(err, tc.NotNil)
	c.Check(strings.Count(err.Error(), "provider_space row"), tc.Equals, 10)
	c.Check(strings.HasSuffix(err.Error(), "; and more"), tc.IsTrue)
	checkString(c, s.DB(), `SELECT COUNT(*) FROM provider_space`, "0")
}

func (s *controllerSuite) TestInsertFailureRollsBack(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO flag VALUES ('original', 1, 'original')`)
	dump, err := service.DecodeControllerDump([]byte(`payload:
  flag:
    - {name: duplicate, value: false, description: first}
    - {name: duplicate, value: true, description: second}
`))
	c.Assert(err, tc.ErrorIsNil)
	err = state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, "target")
	c.Check(err, tc.ErrorMatches, `(?s)inserting table "flag":.*UNIQUE constraint failed: flag.name.*`)
	checkString(c, s.DB(), `SELECT name FROM flag`, "original")
}

func (s *controllerSuite) TestMissingNodeRejectedBeforeWrites(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO flag VALUES ('original', 1, 'original')`)
	dump, err := service.DecodeControllerDump([]byte(`payload: {flag: []}`))
	c.Assert(err, tc.ErrorIsNil)
	err = state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, "")
	c.Check(err, tc.ErrorMatches, "target object store node ID is required")
	checkString(c, s.DB(), `SELECT name FROM flag`, "original")
}

func (s *controllerSuite) TestNullBinaryDoesNotUseDefault(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO controller_ssh_host_key VALUES ('original', 0, 'key', ?)`, []byte{1})
	dump, err := service.DecodeControllerDump([]byte(`payload:
  controller_ssh_host_key:
    - {id: replacement, algorithm_type_id: 0, ssh_key: key, public_key: null}
`))
	c.Assert(err, tc.ErrorIsNil)
	err = state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, "target")
	c.Check(err, tc.ErrorMatches, `(?s)inserting table "controller_ssh_host_key":.*NOT NULL constraint failed: controller_ssh_host_key.public_key.*`)
	checkString(c, s.DB(), `SELECT id FROM controller_ssh_host_key`, "original")
}

func (s *modelSuite) TestMissingNodeRejected(c *tc.C) {
	err := state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), &recovery.ModelDump{}, "")
	c.Check(err, tc.ErrorMatches, "target object store node ID is required")
}

func (s *modelSuite) TestCancellation(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO sequence VALUES ('original', 1)`)
	dump, err := service.DecodeModelDump([]byte(`payload: {sequence: []}`))
	c.Assert(err, tc.ErrorIsNil)
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	err = state.NewState(s.TxnRunnerFactory()).LoadModelDump(ctx, dump, "target")
	c.Check(err, tc.ErrorIs, context.Canceled)
	checkString(c, s.DB(), `SELECT namespace FROM sequence`, "original")
}

func (s *modelSuite) TestAbsentAndEmptyTables(c *tc.C) {
	for _, value := range []string{"null", "[]"} {
		execSQL(c, s.DB(), `INSERT INTO sequence VALUES ('original', 1)`)
		dump, err := service.DecodeModelDump([]byte("payload: {sequence: " + value + "}"))
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), dump, "target"), tc.ErrorIsNil)
		var count int
		err = s.DB().QueryRowContext(c.Context(), `SELECT COUNT(*) FROM sequence`).Scan(&count)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(count, tc.Equals, 0)
		checkString(c, s.DB(), `SELECT name FROM space`, "alpha")
	}
}

func (s *controllerSuite) roundTripController(
	c *tc.C,
	nodeID string,
	prepareTarget func(*recovery.ControllerDump),
) (*controllertypes.ControllerExport, *controllertypes.ControllerExport) {
	exporter := exportcontroller.NewState(s.TxnRunnerFactory())
	before, err := exporter.Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	data, err := yaml.Marshal(map[string]any{"version": "4.1.0", "payload": before})
	c.Assert(err, tc.ErrorIsNil)
	dump, err := service.DecodeControllerDump(data)
	c.Assert(err, tc.ErrorIsNil)
	if prepareTarget != nil {
		prepareTarget(dump)
	}
	c.Assert(state.NewState(s.TxnRunnerFactory()).LoadControllerDump(c.Context(), dump, nodeID), tc.ErrorIsNil)
	after, err := exporter.Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	return before, after
}

func (s *modelSuite) roundTripModel(
	c *tc.C,
	nodeID string,
	prepareTarget func(*recovery.ModelDump),
) (*modeltypes.ModelExport, *modeltypes.ModelExport) {
	exporter := exportmodel.NewState(s.TxnRunnerFactory())
	before, err := exporter.Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	data, err := yaml.Marshal(map[string]any{"version": "4.1.0", "payload": before})
	c.Assert(err, tc.ErrorIsNil)
	dump, err := service.DecodeModelDump(data)
	c.Assert(err, tc.ErrorIsNil)
	if prepareTarget != nil {
		prepareTarget(dump)
	}
	c.Assert(state.NewState(s.TxnRunnerFactory()).LoadModelDump(c.Context(), dump, nodeID), tc.ErrorIsNil)
	after, err := exporter.Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	return before, after
}

func seedBlob(c *tc.C, db *sql.DB, node string) {
	execSQL(c, db, `INSERT INTO object_store_metadata VALUES ('blob', 'sha256', 'sha384', 3)`)
	execSQL(c, db, `INSERT INTO object_store_placement VALUES ('blob', ?)`, node)
}

func checkPlacement(c *tc.C, db *sql.DB, node string) {
	checkString(c, db, `SELECT node_id FROM object_store_placement WHERE uuid = 'blob'`, node)
	var count int
	c.Assert(db.QueryRowContext(c.Context(), `SELECT COUNT(*) FROM object_store_placement`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
}

func checkString(c *tc.C, db *sql.DB, query, want string) {
	var got string
	c.Assert(db.QueryRowContext(c.Context(), query).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, want)
}

func execSQL(c *tc.C, db *sql.DB, query string, args ...any) {
	_, err := db.ExecContext(c.Context(), query, args...)
	c.Assert(err, tc.ErrorIsNil)
}

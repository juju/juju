// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state_test

import (
	"database/sql"
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/network"
	"github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/domain/recovery/state"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/database/txn"
)

type patchSuite struct{ schematesting.ControllerSuite }

func TestPatchSuite(t *stdtesting.T) {
	tc.Run(t, &patchSuite{})
}

const patchModelUUID = "c0ffee00-aaaa-2222-3333-444455556666"

// TestPatchControllerCredentialSkipsMissingCredential checks that a model
// with no recorded credential, as produced by a credential-less local
// controller, is left untouched rather than failing recovery.
func (s *patchSuite) TestPatchControllerCredentialSkipsMissingCredential(c *tc.C) {
	seedCloudAndUser(c, s.DB())
	execSQL(c, s.DB(), `
INSERT INTO model (uuid, name, qualifier, model_type_id, life_id, cloud_uuid)
VALUES (?, 'test', 'prod', 0, 0, 'cloud')`, patchModelUUID)

	err := state.NewState(txn.NewRecoveryRunner(s.DB())).PatchControllerCredential(
		c.Context(), patchModelUUID, "access-key", map[string]string{"key": "value"})
	c.Assert(err, tc.ErrorIsNil)
}

// TestPatchControllerCredentialRebindsAuthentication checks that the archived
// credential identity is retained while its auth type and attributes take the
// replacement's values.
func (s *patchSuite) TestPatchControllerCredentialRebindsAuthentication(c *tc.C) {
	seedCloudAndUser(c, s.DB())
	execSQL(c, s.DB(), `
INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid)
VALUES ('cred', 'cloud', 1, 'owner', 'cred', true, true)`)
	execSQL(c, s.DB(), `
INSERT INTO cloud_credential_attribute (cloud_credential_uuid, key, value)
VALUES ('cred', 'old', 'archived')`)
	execSQL(c, s.DB(), `
INSERT INTO model (uuid, name, qualifier, model_type_id, life_id, cloud_uuid, cloud_credential_uuid)
VALUES (?, 'test', 'prod', 0, 0, 'cloud', 'cred')`, patchModelUUID)

	err := state.NewState(txn.NewRecoveryRunner(s.DB())).PatchControllerCredential(
		c.Context(), patchModelUUID, "access-key", map[string]string{"key": "value"})
	c.Assert(err, tc.ErrorIsNil)

	checkString(c, s.DB(), `SELECT auth_type_id FROM cloud_credential WHERE uuid = 'cred'`, "0")
	checkString(c, s.DB(), `SELECT CAST(revoked AS TEXT) FROM cloud_credential WHERE uuid = 'cred'`, "0")
	checkString(c, s.DB(), `SELECT CAST(invalid AS TEXT) FROM cloud_credential WHERE uuid = 'cred'`, "0")
	var key, value string
	err = s.DB().QueryRowContext(c.Context(), `
SELECT key, value FROM cloud_credential_attribute WHERE cloud_credential_uuid = 'cred'`).
		Scan(&key, &value)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(key, tc.Equals, "key")
	c.Check(value, tc.Equals, "value")
}

// TestGetControllerMachineNameRequiresLiveController checks that recovery
// fails closed rather than assuming machine 0 when the archive has no live
// controller machine.
func (s *modelSuite) TestGetControllerMachineNameRequiresLiveController(c *tc.C) {
	_, err := state.NewState(txn.NewRecoveryRunner(s.DB())).GetControllerMachineName(c.Context())
	c.Check(err, tc.ErrorMatches, "archive contains no live controller machine")
}

func (s *modelSuite) TestPatchControllerUnitAddressesPreservesK8sServiceDNS(c *tc.C) {
	db := s.DB()
	execSQL(c, db, `INSERT INTO space (uuid, name) VALUES ('space', 'restored')`)
	execSQL(c, db, `INSERT INTO net_node (uuid) VALUES ('pod-node'), ('service-node')`)
	execSQL(c, db, `INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'controller')`)
	execSQL(c, db, `INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('app', 'controller', 0, 'charm', 'space')`)
	execSQL(c, db, `INSERT INTO application_controller (application_uuid) VALUES ('app')`)
	execSQL(c, db, `INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 'controller/0', 0, 'app', 'pod-node', 'charm')`)
	execSQL(c, db, `INSERT INTO k8s_service (uuid, application_uuid, net_node_uuid, provider_id)
VALUES ('service', 'app', 'service-node', 'original-service')`)
	execSQL(c, db, `INSERT INTO fqdn_address (uuid, address, scope_id)
VALUES ('shared', 'controller.svc', 1), ('old', 'old-pod.svc', 1)`)
	execSQL(c, db, `INSERT INTO net_node_fqdn_address (net_node_uuid, address_uuid)
VALUES ('service-node', 'shared'), ('pod-node', 'shared'), ('pod-node', 'old')`)

	err := state.NewState(txn.NewRecoveryRunner(db)).PatchControllerUnitAddresses(
		c.Context(), "", recovery.ControllerUnitAddressPatch{
			Addresses: []recovery.ControllerUnitAddress{{UUID: "new", Value: "new-pod.svc", Type: network.HostName}},
		})
	c.Assert(err, tc.ErrorIsNil)
	checkString(c, db, `SELECT group_concat(address) FROM fqdn_address AS a
JOIN net_node_fqdn_address AS n ON n.address_uuid = a.uuid WHERE n.net_node_uuid = 'pod-node'`, "new-pod.svc")
	checkString(c, db, `SELECT a.address FROM fqdn_address AS a
JOIN net_node_fqdn_address AS n ON n.address_uuid = a.uuid
JOIN k8s_service AS s ON s.net_node_uuid = n.net_node_uuid WHERE s.provider_id = 'original-service'`, "controller.svc")
	checkString(c, db, `SELECT count(*) FROM fqdn_address WHERE uuid = 'old'`, "0")
}

func seedCloudAndUser(c *tc.C, db *sql.DB) {
	execSQL(c, db, `
INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
VALUES ('owner', 'owner', 'Owner', false, false, 'owner', CURRENT_TIMESTAMP)`)
	execSQL(c, db, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
VALUES ('cloud', 'test-cloud', 1, '', false)`)
}

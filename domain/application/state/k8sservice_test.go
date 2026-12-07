// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"github.com/juju/tc"

	"github.com/juju/juju/core/network"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
)

func (s *applicationStateSuite) TestK8sServiceAddressLifecycle(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	for _, test := range []struct {
		addresses network.ProviderAddresses
		want      []string
	}{
		{network.ProviderAddresses{
			network.NewMachineAddress("10.0.0.1", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
			network.NewMachineAddress("2001:db8::1", network.WithScope(network.ScopePublic)).AsProviderAddress(),
			network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
		}, []string{"10.0.0.1|local-cloud", "2001:db8::1|public", "lb.example.com|public"}},
		{network.ProviderAddresses{
			network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
		}, []string{"lb.example.com|local-cloud"}},
		{network.ProviderAddresses{
			network.NewMachineAddress("10.0.0.2", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
		}, []string{"10.0.0.2|local-cloud"}},
		{nil, nil},
		{network.ProviderAddresses{
			network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
		}, []string{"lb.example.com|public"}},
		{network.ProviderAddresses{}, nil},
	} {
		c.Assert(s.upsertK8sService(c, "foo", "provider", test.addresses), tc.ErrorIsNil)
		c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, test.want)
	}
	var count int
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationStateSuite) TestDeleteK8sServiceAddresses(c *tc.C) {
	appUUID := s.createCAASApplication(c, "foo", life.Alive)
	s.createCAASApplication(c, "bar", life.Alive)
	// Absence is authoritative even before the first Service is recorded.
	c.Assert(s.state.DeleteK8sServiceAddresses(c.Context(), appUUID.String()), tc.ErrorIsNil)
	shared := network.NewMachineAddress("shared.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress()
	c.Assert(s.upsertK8sService(c, "foo", "old-service", network.ProviderAddresses{
		shared,
		network.NewMachineAddress("10.0.0.1", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
		network.NewMachineAddress("old.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	c.Assert(s.upsertK8sService(c, "bar", "other-service", network.ProviderAddresses{shared}), tc.ErrorIsNil)
	var node string
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT net_node_uuid FROM k8s_service WHERE application_uuid = ?", appUUID).Scan(&node), tc.ErrorIsNil)
	for range 2 {
		c.Assert(s.state.DeleteK8sServiceAddresses(c.Context(), appUUID.String()), tc.ErrorIsNil)
		c.Check(s.k8sServiceAddresses(c, "foo"), tc.HasLen, 0)
		c.Check(s.k8sServiceAddresses(c, "bar"), tc.SameContents, []string{"shared.example.com|public"})
	}
	var count int
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Assert(s.upsertK8sService(c, "foo", "new-service", network.ProviderAddresses{shared}), tc.ErrorIsNil)
	var newNode, providerID string
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT net_node_uuid, provider_id FROM k8s_service WHERE application_uuid = ?", appUUID).Scan(&newNode, &providerID), tc.ErrorIsNil)
	c.Check(newNode, tc.Equals, node)
	c.Check(providerID, tc.Equals, "new-service")
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, []string{"shared.example.com|public"})
}

func (s *applicationStateSuite) TestK8sServiceSharedHostname(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	s.createCAASApplication(c, "bar", life.Alive)
	addresses := network.ProviderAddresses{network.NewMachineAddress("shared.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress()}
	for _, app := range []string{"foo", "bar"} {
		c.Assert(s.upsertK8sService(c, app, app+"-provider", addresses), tc.ErrorIsNil)
	}
	// Recreating one Service with a different scope preserves the other
	// owner's source facts.
	c.Assert(s.upsertK8sService(c, "foo", "foo-recreated-provider", network.ProviderAddresses{
		network.NewMachineAddress("shared.example.com", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, []string{"shared.example.com|local-cloud"})
	c.Check(s.k8sServiceAddresses(c, "bar"), tc.SameContents, []string{"shared.example.com|public"})

	c.Assert(s.upsertK8sService(c, "foo", "foo-recreated-provider", nil), tc.ErrorIsNil)
	c.Check(s.k8sServiceAddresses(c, "bar"), tc.SameContents, []string{"shared.example.com|public"})
	// The surviving association still allows the removed owner to reattach.
	c.Assert(s.upsertK8sService(c, "foo", "foo-recreated-provider", addresses), tc.ErrorIsNil)
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, []string{"shared.example.com|public"})
}

func (s *applicationStateSuite) TestK8sServiceDuplicateHostname(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	address := network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress()
	c.Assert(s.upsertK8sService(c, "foo", "provider", network.ProviderAddresses{
		address, address,
	}), tc.ErrorIsNil)
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, []string{"lb.example.com|public"})
	for table, want := range map[string]int{
		"fqdn_address":          1,
		"net_node_fqdn_address": 1,
		"link_layer_device":     0,
	} {
		var count int
		c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM "+table).Scan(&count), tc.ErrorIsNil)
		c.Check(count, tc.Equals, want, tc.Commentf("table %s", table))
	}
}

func (s *applicationStateSuite) TestK8sServiceRemoveMultipleHostnames(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	s.createCAASApplication(c, "bar", life.Alive)
	shared := network.NewMachineAddress("shared.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress()
	c.Assert(s.upsertK8sService(c, "foo", "foo-provider", network.ProviderAddresses{
		shared,
		network.NewMachineAddress("first.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
		network.NewMachineAddress("second.example.com", network.WithScope(network.ScopeCloudLocal)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	c.Assert(s.upsertK8sService(c, "bar", "bar-provider", network.ProviderAddresses{shared}), tc.ErrorIsNil)

	c.Assert(s.upsertK8sService(c, "foo", "foo-provider", nil), tc.ErrorIsNil)
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.HasLen, 0)
	c.Check(s.k8sServiceAddresses(c, "bar"), tc.SameContents, []string{"shared.example.com|public"})
	var count int
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
}

func (s *applicationStateSuite) TestK8sServiceSyntheticApplication(c *tc.C) {
	appUUID := s.createCAASApplication(c, "foo", life.Alive)
	_, err := s.DB().ExecContext(c.Context(), `
UPDATE charm SET source_id = 2, architecture_id = NULL WHERE uuid = (
    SELECT a.charm_uuid FROM application AS a WHERE a.uuid = ?
)`, appUUID)
	c.Assert(err, tc.ErrorIsNil)
	err = s.upsertK8sService(c, "foo", "provider", nil)
	c.Assert(err, tc.ErrorMatches, "cannot upsert cloud service for synthetic application")
	var count int
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM k8s_service").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationStateSuite) TestK8sServiceFailedReplacementIsAtomic(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	c.Assert(s.upsertK8sService(c, "foo", "provider", network.ProviderAddresses{
		network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	err := s.upsertK8sService(c, "foo", "replacement-provider", network.ProviderAddresses{{
		MachineAddress: network.MachineAddress{Value: "bad", Type: network.AddressType("invalid")},
	}})
	c.Assert(err, tc.NotNil)
	c.Check(s.k8sServiceAddresses(c, "foo"), tc.SameContents, []string{"lb.example.com|public"})
	var providerID string
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT provider_id FROM k8s_service").Scan(&providerID), tc.ErrorIsNil)
	c.Check(providerID, tc.Equals, "provider")
}

func (s *applicationStateSuite) TestK8sServiceHostnameChangeNotifications(c *tc.C) {
	s.createCAASApplication(c, "foo", life.Alive)
	_, err := s.DB().ExecContext(c.Context(), "DELETE FROM change_log")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.upsertK8sService(c, "foo", "provider", network.ProviderAddresses{
		network.NewMachineAddress("lb.example.com", network.WithScope(network.ScopePublic)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	for _, namespace := range []string{"k8s_service", "fqdn_address", "net_node_fqdn_address"} {
		var count int
		err := s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM change_log AS cl
JOIN change_log_namespace AS ns ON ns.id = cl.namespace_id
WHERE ns.namespace = ? AND cl.edit_type_id = 1`, namespace).Scan(&count)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(count, tc.Equals, 1, tc.Commentf("namespace %s", namespace))
	}
	_, err = s.DB().ExecContext(c.Context(), "UPDATE fqdn_address SET scope_id = 1")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(s.upsertK8sService(c, "foo", "provider", nil), tc.ErrorIsNil)
	for _, event := range []struct {
		namespace string
		edit      int
	}{
		{"fqdn_address", 2}, {"fqdn_address", 4}, {"net_node_fqdn_address", 4},
	} {
		var count int
		err := s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM change_log AS cl
JOIN change_log_namespace AS ns ON ns.id = cl.namespace_id
WHERE ns.namespace = ? AND cl.edit_type_id = ?`, event.namespace, event.edit).Scan(&count)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(count, tc.Equals, 1)
	}
}

func (s *applicationStateSuite) TestReplaceControllerUnitFQDN(c *tc.C) {
	db := s.DB()
	for _, stmt := range []string{
		`INSERT INTO space (uuid, name) VALUES ('space', 'restored')`,
		`INSERT INTO net_node (uuid) VALUES ('pod-node-0'), ('pod-node-2'), ('pod-node-10'), ('service-node')`,
		`INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'controller')`,
		`INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('app', 'controller', 0, 'charm', 'space')`,
		`INSERT INTO application_controller (application_uuid) VALUES ('app')`,
		`INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit-0', 'controller/0', 0, 'app', 'pod-node-0', 'charm'),
       ('unit-2', 'controller/2', 0, 'app', 'pod-node-2', 'charm'),
       ('unit-10', 'controller/10', 0, 'app', 'pod-node-10', 'charm')`,
		`INSERT INTO k8s_pod (unit_uuid, provider_id) VALUES ('unit-0', 'old-controller-0'), ('unit-2', 'controller-2'), ('unit-10', 'controller-10')`,
		`INSERT INTO k8s_service (uuid, application_uuid, net_node_uuid, provider_id)
VALUES ('service', 'app', 'service-node', 'original-service')`,
		`INSERT INTO fqdn_address (uuid, address, scope_id)
VALUES ('shared', 'controller.svc', 1), ('old', 'old-pod.svc', 1), ('other', 'controller-2.svc', 1)`,
		`INSERT INTO net_node_fqdn_address (net_node_uuid, address_uuid)
VALUES ('service-node', 'shared'), ('pod-node-0', 'shared'), ('pod-node-0', 'old'), ('pod-node-2', 'other')`,
		`INSERT INTO hostname_address (uuid, hostname, scope_id)
VALUES ('host-old', 'old-host', 1), ('host-shared', 'shared-host', 1)`,
		`INSERT INTO net_node_hostname_address (net_node_uuid, address_uuid)
VALUES ('pod-node-0', 'host-old'), ('pod-node-0', 'host-shared'), ('service-node', 'host-shared')`,
		`INSERT INTO link_layer_device (uuid, net_node_uuid, name, device_type_id, virtual_port_type_id)
VALUES ('device', 'pod-node-0', 'eth0', 1, 0)`,
		`INSERT INTO ip_address (uuid, net_node_uuid, device_uuid, address_value, type_id, config_type_id, origin_id, scope_id)
VALUES ('old-ip', 'pod-node-0', 'device', '10.0.0.1/32', 0, 0, 1, 2)`,
		`INSERT INTO provider_ip_address (provider_id, address_uuid) VALUES ('prov-ip', 'old-ip')`,
	} {
		_, err := db.ExecContext(c.Context(), stmt)
		c.Assert(err, tc.ErrorIsNil)
	}

	err := s.state.ReplaceControllerUnitFQDN(c.Context(), "controller/0", "controller-0", "new-pod.svc", "new-addr")
	c.Assert(err, tc.ErrorIsNil)

	var got string
	c.Assert(db.QueryRowContext(c.Context(), `
SELECT group_concat(a.address) FROM fqdn_address AS a
JOIN net_node_fqdn_address AS n ON n.address_uuid = a.uuid
WHERE n.net_node_uuid = 'pod-node-0'`).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, "new-pod.svc")

	// Other units and Kubernetes Services keep their DNS names.
	c.Assert(db.QueryRowContext(c.Context(), `
SELECT a.address FROM fqdn_address AS a
JOIN net_node_fqdn_address AS n ON n.address_uuid = a.uuid
JOIN k8s_service AS s ON s.net_node_uuid = n.net_node_uuid
WHERE s.provider_id = 'original-service'`).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, "controller.svc")

	c.Assert(db.QueryRowContext(c.Context(), `
SELECT a.address FROM fqdn_address AS a
JOIN net_node_fqdn_address AS n ON n.address_uuid = a.uuid
WHERE n.net_node_uuid = 'pod-node-2'`).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, "controller-2.svc")

	// k8s_pod provider_id is updated to match replacement pod name.
	c.Assert(db.QueryRowContext(c.Context(), `SELECT provider_id FROM k8s_pod WHERE unit_uuid = 'unit-0'`).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, "controller-0")

	// Stale IPs, devices, orphaned FQDNs and orphaned hostnames are removed.
	for _, check := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM fqdn_address WHERE uuid = 'old'`, 0},
		{`SELECT COUNT(*) FROM hostname_address WHERE uuid = 'host-old'`, 0},
		{`SELECT COUNT(*) FROM hostname_address WHERE uuid = 'host-shared'`, 1},
		{`SELECT COUNT(*) FROM provider_ip_address`, 0},
		{`SELECT COUNT(*) FROM ip_address WHERE net_node_uuid = 'pod-node-0'`, 0},
		{`SELECT COUNT(*) FROM link_layer_device WHERE net_node_uuid = 'pod-node-0'`, 0},
	} {
		var count int
		c.Assert(db.QueryRowContext(c.Context(), check.query).Scan(&count), tc.ErrorIsNil)
		c.Check(count, tc.Equals, check.want, tc.Commentf("%s", check.query))
	}

	// Linking to an existing shared FQDN reuses its row.
	err = s.state.ReplaceControllerUnitFQDN(c.Context(), "controller/0", "controller-0", "controller.svc", "unused")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(db.QueryRowContext(c.Context(), `SELECT address_uuid FROM net_node_fqdn_address WHERE net_node_uuid = 'pod-node-0'`).Scan(&got), tc.ErrorIsNil)
	c.Check(got, tc.Equals, "shared")
}

func (s *applicationStateSuite) TestReplaceControllerUnitFQDNErrors(c *tc.C) {
	// No controller unit at all.
	err := s.state.ReplaceControllerUnitFQDN(c.Context(), "controller/0", "controller-0", "new-pod.svc", "new")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)

	db := s.DB()
	for _, stmt := range []string{
		`INSERT INTO space (uuid, name) VALUES ('space', 'restored')`,
		`INSERT INTO net_node (uuid) VALUES ('pod-node-2'), ('app-node')`,
		`INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'controller'), ('web-charm', 'web')`,
		`INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('ctrl-app', 'controller', 0, 'charm', 'space'), ('web-app', 'web', 0, 'web-charm', 'space')`,
		`INSERT INTO application_controller (application_uuid) VALUES ('ctrl-app')`,
		`INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit-2', 'controller/2', 0, 'ctrl-app', 'pod-node-2', 'charm'),
       ('web-0', 'web/0', 0, 'web-app', 'app-node', 'web-charm')`,
	} {
		_, err := db.ExecContext(c.Context(), stmt)
		c.Assert(err, tc.ErrorIsNil)
	}

	// Targeting controller/0 when only controller/2 exists must fail rather
	// than silently mutating controller/2.
	err = s.state.ReplaceControllerUnitFQDN(c.Context(), "controller/0", "controller-0", "new-pod.svc", "new")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)

	// Non-controller units are rejected.
	err = s.state.ReplaceControllerUnitFQDN(c.Context(), "web/0", "web-0", "new-pod.svc", "new")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)

	// Dead/dying controller unit is rejected.
	for _, stateLife := range []life.Life{life.Dying, life.Dead} {
		_, err := db.ExecContext(c.Context(), `UPDATE unit SET life_id = ? WHERE uuid = 'unit-2'`, stateLife)
		c.Assert(err, tc.ErrorIsNil)
		err = s.state.ReplaceControllerUnitFQDN(c.Context(), "controller/2", "controller-2", "new-pod.svc", "new")
		c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotAlive)
	}
}

func (s *applicationStateSuite) k8sServiceAddresses(c *tc.C, appName string) []string {
	rows, err := s.DB().QueryContext(c.Context(), `
SELECT ia.address_value, scope.name
FROM application AS a
JOIN k8s_service AS ks ON ks.application_uuid = a.uuid
JOIN ip_address AS ia ON ia.net_node_uuid = ks.net_node_uuid
JOIN ip_address_scope AS scope ON scope.id = ia.scope_id
WHERE a.name = ?
UNION ALL
SELECT fa.address, scope.name
FROM application AS a
JOIN k8s_service AS ks ON ks.application_uuid = a.uuid
JOIN net_node_fqdn_address AS nnfa ON nnfa.net_node_uuid = ks.net_node_uuid
JOIN fqdn_address AS fa ON fa.uuid = nnfa.address_uuid
JOIN network_address_scope AS scope ON scope.id = fa.scope_id
WHERE a.name = ?`, appName, appName)
	c.Assert(err, tc.ErrorIsNil)
	defer rows.Close()
	var result []string
	for rows.Next() {
		var address, scope string
		c.Assert(rows.Scan(&address, &scope), tc.ErrorIsNil)
		result = append(result, address+"|"+scope)
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	return result
}

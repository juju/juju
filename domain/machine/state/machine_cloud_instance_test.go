// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"database/sql"
	"time"

	"github.com/juju/tc"

	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/domain/life"
	machineerrors "github.com/juju/juju/domain/machine/errors"
)

func (s *stateSuite) TestGetHardwareCharacteristicsMachineNotFound(c *tc.C) {
	machineUUID := tc.Must(c, machine.NewUUID)

	_, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestGetHardwareCharacteristics(c *tc.C) {
	machineUUID, _ := s.ensureInstance(c)

	hc, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(*hc.Arch, tc.Equals, "arm64")
	c.Check(*hc.Mem, tc.Equals, uint64(1024))
	c.Check(*hc.RootDisk, tc.Equals, uint64(256))
	c.Check(*hc.RootDiskSource, tc.Equals, "/test")
	c.Check(*hc.CpuCores, tc.Equals, uint64(4))
	c.Check(*hc.CpuPower, tc.Equals, uint64(75))
	c.Check(*hc.AvailabilityZone, tc.Equals, "az-1")
	c.Check(*hc.VirtType, tc.Equals, "virtual-machine")
	c.Check(*hc.Tags, tc.DeepEquals, []string{"tag1", "tag2"})
}

func (s *stateSuite) TestGetHardwareCharacteristicsWithoutAvailabilityZone(c *tc.C) {
	// Create a reference machine.
	machineUUID, _ := s.addMachine(c)

	err := s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("123"),
		"",
		"nonce",
		&instance.HardwareCharacteristics{
			Arch:           new("arm64"),
			Mem:            new(uint64(1024)),
			RootDisk:       new(uint64(256)),
			RootDiskSource: new("/test"),
			CpuCores:       new(uint64(4)),
			CpuPower:       new(uint64(75)),
			Tags:           new([]string{"tag1", "tag2"}),
			VirtType:       new("virtual-machine"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	hc, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(*hc.Arch, tc.Equals, "arm64")
	c.Check(*hc.Mem, tc.Equals, uint64(1024))
	c.Check(*hc.RootDisk, tc.Equals, uint64(256))
	c.Check(*hc.RootDiskSource, tc.Equals, "/test")
	c.Check(*hc.CpuCores, tc.Equals, uint64(4))
	c.Check(*hc.CpuPower, tc.Equals, uint64(75))
	c.Check(hc.AvailabilityZone, tc.IsNil)
	c.Check(*hc.VirtType, tc.Equals, "virtual-machine")
	c.Check(*hc.Tags, tc.DeepEquals, []string{"tag1", "tag2"})
}

func (s *stateSuite) TestAvailabilityZoneWithNoMachine(c *tc.C) {
	machineUUID := tc.Must(c, machine.NewUUID)

	_, err := s.state.AvailabilityZone(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestAvailabilityZoneWithNoHardwareCharacteristics(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	_, err := s.state.AvailabilityZone(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.AvailabilityZoneNotFound)
}

func (s *stateSuite) TestAvailabilityZone(c *tc.C) {
	machineUUID, _ := s.ensureInstance(c)

	az, err := s.state.AvailabilityZone(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(az, tc.Equals, "az-1")
}

func (s *stateSuite) TestSetInstanceData(c *tc.C) {
	db := s.DB()

	// Create a reference machine.
	machineUUID, machineName := s.addMachine(c)
	// Add a reference AZ.
	_, err := db.ExecContext(c.Context(), "INSERT INTO availability_zone VALUES('deadbeef-0bad-400d-8000-4b1d0d06f00d', 'az-1')")
	c.Assert(err, tc.ErrorIsNil)
	s.runQuery(c, `
INSERT INTO machine_reprovision (machine_name, requested_at)
VALUES ($1, $2)`, machineName.String(), time.Now())

	err = s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("1"),
		"one",
		"nonce",
		&instance.HardwareCharacteristics{
			Arch:             new("arm64"),
			Mem:              new(uint64(1024)),
			RootDisk:         new(uint64(256)),
			CpuCores:         new(uint64(4)),
			CpuPower:         new(uint64(75)),
			Tags:             new([]string{"tag1", "tag2"}),
			AvailabilityZone: new("az-1"),
			VirtType:         new("virtual-machine"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	var instanceData instanceData
	row := db.QueryRowContext(c.Context(), "SELECT * FROM machine_cloud_instance WHERE instance_id='1'")
	c.Assert(row.Err(), tc.ErrorIsNil)
	err = row.Scan(
		&instanceData.MachineUUID,
		&instanceData.LifeID,
		&instanceData.InstanceID,
		&instanceData.DisplayName,
		&instanceData.Arch,
		&instanceData.AvailabilityZoneUUID,
		&instanceData.CPUCores,
		&instanceData.CPUPower,
		&instanceData.Mem,
		&instanceData.RootDisk,
		&instanceData.RootDiskSource,
		&instanceData.VirtType,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(instanceData.MachineUUID, tc.Equals, machineUUID.String())
	c.Check(instanceData.LifeID, tc.Equals, int64(0))
	c.Check(instanceData.InstanceID, tc.DeepEquals, sql.Null[string]{V: "1", Valid: true})
	c.Check(instanceData.DisplayName, tc.DeepEquals, sql.Null[string]{V: "one", Valid: true})
	c.Check(*instanceData.Arch, tc.Equals, "arm64")
	c.Check(*instanceData.Mem, tc.Equals, uint64(1024))
	c.Check(*instanceData.RootDisk, tc.Equals, uint64(256))
	// Make sure we also handle correctly NULL values.
	c.Check(instanceData.RootDiskSource, tc.IsNil)
	c.Check(*instanceData.CPUCores, tc.Equals, uint64(4))
	c.Check(*instanceData.CPUPower, tc.Equals, uint64(75))
	c.Check(*instanceData.AvailabilityZoneUUID, tc.Equals, "deadbeef-0bad-400d-8000-4b1d0d06f00d")
	c.Check(*instanceData.VirtType, tc.Equals, "virtual-machine")

	rows, err := db.QueryContext(c.Context(), "SELECT tag FROM instance_tag WHERE machine_uuid='"+machineUUID.String()+"'")
	defer func() { _ = rows.Close() }()
	c.Assert(err, tc.ErrorIsNil)
	var instanceTags []string
	for rows.Next() {
		var tag string
		err = rows.Scan(&tag)
		c.Assert(err, tc.ErrorIsNil)
		instanceTags = append(instanceTags, tag)
	}
	c.Check(instanceTags, tc.HasLen, 2)
	c.Check(instanceTags[0], tc.Equals, "tag1")
	c.Check(instanceTags[1], tc.Equals, "tag2")
	c.Check(s.rowCount(c, "machine_reprovision"), tc.Equals, 0)
}

func (s *stateSuite) TestSetInstanceDataEmptyInstanceID(c *tc.C) {
	db := s.DB()

	// Create a reference machine.
	machineUUID, machineName := s.addMachine(c)
	s.runQuery(c, `
INSERT INTO machine_reprovision (machine_name, requested_at)
VALUES ($1, $2)`, machineName.String(), time.Now())

	err := s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id(""),
		"one",
		"nonce",
		&instance.HardwareCharacteristics{},
	)
	c.Assert(err, tc.ErrorIsNil)

	var instanceID sql.Null[string]
	row := db.QueryRowContext(c.Context(), "SELECT instance_id FROM machine_cloud_instance WHERE machine_uuid=$1", machineUUID)
	err = row.Scan(
		&instanceID,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(row.Err(), tc.ErrorIsNil)
	c.Check(instanceID.Valid, tc.IsFalse)
	c.Check(s.rowCount(c, "machine_reprovision"), tc.Equals, 1)
}

func (s *stateSuite) TestSetInstanceDataEmptyDisplayName(c *tc.C) {
	db := s.DB()

	// Create a reference machine.
	machineUUID, _ := s.addMachine(c)

	err := s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("1"),
		"",
		"nonce",
		&instance.HardwareCharacteristics{},
	)
	c.Assert(err, tc.ErrorIsNil)

	var displayName sql.Null[string]
	row := db.QueryRowContext(c.Context(), "SELECT display_name FROM machine_cloud_instance WHERE machine_uuid=$1", machineUUID)
	c.Assert(row.Err(), tc.ErrorIsNil)
	err = row.Scan(
		&displayName,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(displayName.Valid, tc.IsFalse)
}

func (s *stateSuite) TestSetInstanceDataNonceOnlyUpdatesTargetMachine(c *tc.C) {
	otherMachineUUID, _ := s.addMachine(c)
	s.runQuery(c, "UPDATE machine SET nonce = '' WHERE uuid = $1", otherMachineUUID.String())
	targetMachineUUID, _ := s.addMachine(c)

	err := s.state.SetMachineCloudInstance(
		c.Context(), targetMachineUUID.String(), instance.Id("1"), "",
		"replacement-nonce", &instance.HardwareCharacteristics{},
	)
	c.Assert(err, tc.ErrorIsNil)

	var otherNonce, targetNonce sql.Null[string]
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT nonce FROM machine WHERE uuid = $1", otherMachineUUID.String(),
	).Scan(&otherNonce)
	c.Assert(err, tc.ErrorIsNil)
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT nonce FROM machine WHERE uuid = $1", targetMachineUUID.String(),
	).Scan(&targetNonce)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(otherNonce.V, tc.Equals, "")
	c.Check(otherNonce.Valid, tc.IsTrue)
	c.Check(targetNonce.V, tc.Equals, "replacement-nonce")
	c.Check(targetNonce.Valid, tc.IsTrue)
}

func (s *stateSuite) TestSetInstanceDataEmptyUniqueIndex(c *tc.C) {
	// Ensure that setting empty instance IDs and display names does not
	// violate the unique index on the machine_cloud_instance table.
	for range 10 {
		// Create a reference machine.
		machineUUID, _ := s.addMachine(c)

		err := s.state.SetMachineCloudInstance(
			c.Context(),
			machineUUID.String(),
			instance.Id(""),
			"",
			"nonce",
			&instance.HardwareCharacteristics{},
		)
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *stateSuite) TestSetInstanceDataAlreadyExists(c *tc.C) {
	// Create a reference machine.
	machineUUID, _ := s.addMachine(c)

	err := s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("1"),
		"one",
		"nonce",
		&instance.HardwareCharacteristics{
			Arch: new("arm64"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	// Must fail when we try to add again.
	err = s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("1"),
		"one",
		"nonce",
		&instance.HardwareCharacteristics{
			Arch: new("amd64"),
		},
	)
	c.Assert(err, tc.ErrorMatches, "machine cloud instance already exists.*")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineCloudInstanceAlreadyExists)
}

func (s *stateSuite) TestInstanceIdSuccess(c *tc.C) {
	machineUUID, _ := s.ensureInstance(c)

	instanceId, err := s.state.GetInstanceID(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(instanceId, tc.Equals, "123")
}

func (s *stateSuite) TestInstanceIdError(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	_, err := s.state.GetInstanceID(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.NotProvisioned)
}

func (s *stateSuite) TestInstanceIDByMachineNameSuccess(c *tc.C) {
	_, machineName := s.ensureInstance(c)

	instanceID, err := s.state.GetInstanceIDByMachineName(c.Context(), machineName)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(instanceID, tc.Equals, "123")
}

func (s *stateSuite) TestInstanceIDByMachineNameNotProvisioned(c *tc.C) {
	_, machineName := s.addMachine(c)

	_, err := s.state.GetInstanceIDByMachineName(c.Context(), machineName)
	c.Assert(err, tc.ErrorIs, machineerrors.NotProvisioned)
}

func (s *stateSuite) TestInstanceIDByMachineNameNotFound(c *tc.C) {
	_, err := s.state.GetInstanceIDByMachineName(c.Context(), "666")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestInstanceNameSuccess(c *tc.C) {
	machineUUID, _ := s.ensureInstance(c)

	instanceID, displayName, err := s.state.GetInstanceIDAndName(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(instanceID, tc.Equals, "123")
	c.Assert(displayName, tc.Equals, "one-two-three")
}

func (s *stateSuite) TestInstanceNameError(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	_, _, err := s.state.GetInstanceIDAndName(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.NotProvisioned)
}

func (s *stateSuite) ensureInstance(c *tc.C) (machine.UUID, machine.Name) {
	db := s.DB()

	// Create a reference machine.
	machineUUID, machineName := s.addMachine(c)
	// Add a reference AZ.
	_, err := db.ExecContext(c.Context(), "INSERT INTO availability_zone VALUES('deadbeef-0bad-400d-8000-4b1d0d06f00d', 'az-1')")
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetMachineCloudInstance(
		c.Context(),
		machineUUID.String(),
		instance.Id("123"),
		"one-two-three",
		"nonce",
		&instance.HardwareCharacteristics{
			Arch:             new("arm64"),
			Mem:              new(uint64(1024)),
			RootDisk:         new(uint64(256)),
			RootDiskSource:   new("/test"),
			CpuCores:         new(uint64(4)),
			CpuPower:         new(uint64(75)),
			Tags:             new([]string{"tag1", "tag2"}),
			AvailabilityZone: new("az-1"),
			VirtType:         new("virtual-machine"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID, machineName
}

func (s *stateSuite) TestRebindMachineCloudInstance(c *tc.C) {
	machineUUID, machineName := s.ensureInstance(c)
	db := s.DB()

	var netNodeUUID string
	err := db.QueryRowContext(c.Context(), "SELECT net_node_uuid FROM machine WHERE uuid = $1", machineUUID).Scan(&netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Seed replacement availability zone alongside stale runtime identity,
	// host keys, reprovision marker, and network observations.
	s.runQuery(c, `INSERT INTO availability_zone VALUES ('deadbeef-0bad-400d-8000-4b1d0d06f00e', 'az-2')`)
	s.runQuery(c, `UPDATE machine SET hostname = 'old-host', agent_started_at = $1 WHERE uuid = $2`, time.Now().UTC(), machineUUID)
	s.runQuery(c, `INSERT INTO machine_reprovision (machine_name, requested_at) VALUES ($1, $2)`, machineName.String(), time.Now().UTC())
	s.runQuery(c, `INSERT INTO machine_ssh_host_key (uuid, machine_uuid, ssh_key) VALUES ('host-key-1', $1, 'ssh-ed25519 old')`, machineUUID)
	s.runQuery(c, `INSERT INTO machine_virtual_ssh_host_key (machine_uuid, algorithm_type_id, ssh_key) VALUES ($1, 2, 'virtual-old')`, machineUUID)

	// Seed link-layer devices, child tables, IP addresses, FQDNs and hostnames,
	// plus another net node sharing one FQDN and one hostname so orphan cleanup
	// preserves shared entries.
	s.runQuery(c, `INSERT INTO net_node (uuid) VALUES ('other-node')`)
	s.runQuery(c, `INSERT INTO link_layer_device (uuid, net_node_uuid, name, device_type_id, virtual_port_type_id)
VALUES ('dev-parent', $1, 'eth0', 2, 0), ('dev-child', $2, 'eth0.10', 2, 0)`, netNodeUUID, netNodeUUID)
	s.runQuery(c, `INSERT INTO link_layer_device_parent (device_uuid, parent_uuid) VALUES ('dev-child', 'dev-parent')`)
	s.runQuery(c, `INSERT INTO provider_link_layer_device (provider_id, device_uuid) VALUES ('prov-dev', 'dev-parent')`)
	s.runQuery(c, `INSERT INTO link_layer_device_dns_domain (device_uuid, search_domain) VALUES ('dev-parent', 'example.local')`)
	s.runQuery(c, `INSERT INTO link_layer_device_dns_address (device_uuid, dns_address) VALUES ('dev-parent', '1.1.1.1')`)
	s.runQuery(c, `INSERT INTO link_layer_device_route (device_uuid, destination_cidr, gateway_ip, metric) VALUES ('dev-parent', '0.0.0.0/0', '10.0.0.1', 100)`)
	s.runQuery(c, `INSERT INTO ip_address (uuid, net_node_uuid, device_uuid, address_value, type_id, config_type_id, origin_id, scope_id)
VALUES ('ip-1', $1, 'dev-parent', '10.0.0.2/24', 0, 1, 1, 2)`, netNodeUUID)
	s.runQuery(c, `INSERT INTO provider_ip_address (provider_id, address_uuid) VALUES ('prov-ip', 'ip-1')`)
	s.runQuery(c, `INSERT INTO fqdn_address (uuid, address, scope_id) VALUES ('fqdn-only', 'old.example', 1), ('fqdn-shared', 'shared.example', 1)`)
	s.runQuery(c, `INSERT INTO net_node_fqdn_address (net_node_uuid, address_uuid) VALUES ($1, 'fqdn-only'), ($2, 'fqdn-shared'), ('other-node', 'fqdn-shared')`, netNodeUUID, netNodeUUID)
	s.runQuery(c, `INSERT INTO hostname_address (uuid, hostname, scope_id) VALUES ('host-only', 'old-host', 1), ('host-shared', 'shared-host', 1)`)
	s.runQuery(c, `INSERT INTO net_node_hostname_address (net_node_uuid, address_uuid) VALUES ($1, 'host-only'), ($2, 'host-shared'), ('other-node', 'host-shared')`, netNodeUUID, netNodeUUID)

	// Explicit zero limits survive. Unknown replacement values clear the
	// corresponding source observations.
	err = s.state.RebindMachineCloudInstance(
		c.Context(),
		machineName,
		instance.Id("replacement-id"),
		"",
		"new-nonce",
		&instance.HardwareCharacteristics{
			Arch:             new("amd64"),
			Mem:              new(uint64(0)),
			CpuCores:         new(uint64(0)),
			CpuPower:         new(uint64(200)),
			RootDiskSource:   new("pool-2"),
			AvailabilityZone: new("az-2"),
			Tags:             new([]string{"new-tag"}),
		},
		"unused-zone-uuid",
	)
	c.Assert(err, tc.ErrorIsNil)

	var inst instanceData
	err = db.QueryRowContext(c.Context(), "SELECT * FROM machine_cloud_instance WHERE machine_uuid = $1", machineUUID).Scan(
		&inst.MachineUUID,
		&inst.LifeID,
		&inst.InstanceID,
		&inst.DisplayName,
		&inst.Arch,
		&inst.AvailabilityZoneUUID,
		&inst.CPUCores,
		&inst.CPUPower,
		&inst.Mem,
		&inst.RootDisk,
		&inst.RootDiskSource,
		&inst.VirtType,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inst.InstanceID, tc.DeepEquals, sql.Null[string]{V: "replacement-id", Valid: true})
	c.Check(inst.DisplayName.Valid, tc.IsFalse)
	c.Assert(inst.Arch, tc.NotNil)
	c.Check(*inst.Arch, tc.Equals, "amd64")
	c.Assert(inst.Mem, tc.NotNil)
	c.Check(*inst.Mem, tc.Equals, uint64(0))
	c.Assert(inst.CPUCores, tc.NotNil)
	c.Check(*inst.CPUCores, tc.Equals, uint64(0))
	c.Assert(inst.CPUPower, tc.NotNil)
	c.Check(*inst.CPUPower, tc.Equals, uint64(200))
	c.Check(inst.RootDisk, tc.IsNil)
	c.Assert(inst.RootDiskSource, tc.NotNil)
	c.Check(*inst.RootDiskSource, tc.Equals, "pool-2")
	c.Check(inst.VirtType, tc.IsNil)
	c.Assert(inst.AvailabilityZoneUUID, tc.NotNil)
	c.Check(*inst.AvailabilityZoneUUID, tc.Equals, "deadbeef-0bad-400d-8000-4b1d0d06f00e")

	var nonce, hostname, startedAt sql.NullString
	err = db.QueryRowContext(c.Context(), "SELECT nonce, hostname, agent_started_at FROM machine WHERE uuid = $1", machineUUID).Scan(&nonce, &hostname, &startedAt)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nonce, tc.DeepEquals, sql.NullString{String: "new-nonce", Valid: true})
	c.Check(hostname.Valid, tc.IsFalse)
	c.Check(startedAt.Valid, tc.IsFalse)

	hc, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(hc.Tags, tc.NotNil)
	c.Check(*hc.Tags, tc.DeepEquals, []string{"new-tag"})

	for _, table := range []string{
		"machine_reprovision",
		"machine_ssh_host_key",
		"machine_virtual_ssh_host_key",
		"provider_ip_address",
		"ip_address",
		"provider_link_layer_device",
		"link_layer_device_dns_domain",
		"link_layer_device_dns_address",
		"link_layer_device_route",
		"link_layer_device_parent",
		"link_layer_device",
	} {
		c.Check(s.rowCount(c, table), tc.Equals, 0, tc.Commentf("table %s", table))
	}

	// Only shared FQDNs and hostnames remain.
	var count int
	c.Assert(db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address WHERE uuid = 'fqdn-only'").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	c.Assert(db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address WHERE uuid = 'fqdn-shared'").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Assert(db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM hostname_address WHERE uuid = 'host-only'").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	c.Assert(db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM hostname_address WHERE uuid = 'host-shared'").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)

	// Rebinding with empty nonce preserves existing nonce and non-empty
	// display name updates display_name.
	err = s.state.RebindMachineCloudInstance(
		c.Context(), machineName, instance.Id("replacement-id-2"), "new-display", "", nil, "",
	)
	c.Assert(err, tc.ErrorIsNil)
	err = db.QueryRowContext(c.Context(), "SELECT nonce FROM machine WHERE uuid = $1", machineUUID).Scan(&nonce)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nonce, tc.DeepEquals, sql.NullString{String: "new-nonce", Valid: true})
	gotID, gotDisplay, err := s.state.GetInstanceIDAndName(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotID, tc.Equals, "replacement-id-2")
	c.Check(gotDisplay, tc.Equals, "new-display")
	hw, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hw, tc.DeepEquals, instance.HardwareCharacteristics{})
}

func (s *stateSuite) TestRebindMachineCloudInstanceClearsStaleTags(c *tc.C) {
	for _, tcCase := range []struct {
		name     string
		hc       *instance.HardwareCharacteristics
		wantTags *[]string
	}{
		{
			name:     "nil hardware clears stale tags",
			hc:       nil,
			wantTags: nil,
		},
		{
			name:     "non-nil hardware with nil tags clears stale tags",
			hc:       &instance.HardwareCharacteristics{Arch: new("amd64")},
			wantTags: nil,
		},
		{
			name:     "non-nil hardware with empty tags clears stale tags",
			hc:       &instance.HardwareCharacteristics{Tags: new([]string{})},
			wantTags: nil,
		},
	} {
		c.Logf("%s", tcCase.name)
		machineUUID, machineName := s.addMachine(c)
		err := s.state.SetMachineCloudInstance(
			c.Context(),
			machineUUID.String(),
			instance.Id("orig-"+machineName.String()),
			"",
			"nonce",
			&instance.HardwareCharacteristics{
				Arch: new("arm64"),
				Tags: new([]string{"tag1", "tag2"}),
			},
		)
		c.Assert(err, tc.ErrorIsNil)

		err = s.state.RebindMachineCloudInstance(
			c.Context(), machineName, instance.Id("replacement-"+machineName.String()), "", "", tcCase.hc, "",
		)
		c.Assert(err, tc.ErrorIsNil)

		hc, err := s.state.GetHardwareCharacteristics(c.Context(), machineUUID.String())
		c.Assert(err, tc.ErrorIsNil)
		c.Check(hc.Tags, tc.DeepEquals, tcCase.wantTags)
	}
}

func (s *stateSuite) TestRebindMachineCloudInstanceNewZone(c *tc.C) {
	machineUUID, machineName := s.ensureInstance(c)
	err := s.state.RebindMachineCloudInstance(
		c.Context(), machineName, "replacement", "", "replacement-nonce",
		&instance.HardwareCharacteristics{AvailabilityZone: new("new-member")}, "new-zone-uuid",
	)
	c.Assert(err, tc.ErrorIsNil)
	zone, err := s.state.AvailabilityZone(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(zone, tc.Equals, "new-member")
}

func (s *stateSuite) TestRebindMachineCloudInstanceErrors(c *tc.C) {
	err := s.state.RebindMachineCloudInstance(c.Context(), "99", "inst", "", "", nil, "")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)

	machineUUID, machineName := s.ensureInstance(c)
	// Non-alive machine is rejected.
	for _, stateLife := range []life.Life{life.Dying, life.Dead} {
		s.runQuery(c, "UPDATE machine SET life_id = $1 WHERE uuid = $2", stateLife, machineUUID)
		err = s.state.RebindMachineCloudInstance(c.Context(), machineName, "new-inst", "", "", nil, "")
		c.Assert(err, tc.ErrorIs, machineerrors.MachineNotAlive)
	}

	// Alive machine without cloud instance row returns NotProvisioned.
	unprovisionedUUID, unprovisionedName := s.addMachine(c)
	s.runQuery(c, "DELETE FROM machine_cloud_instance_status WHERE machine_uuid = $1", unprovisionedUUID)
	s.runQuery(c, "DELETE FROM machine_cloud_instance WHERE machine_uuid = $1", unprovisionedUUID)
	err = s.state.RebindMachineCloudInstance(
		c.Context(), unprovisionedName, "new-inst", "", "",
		&instance.HardwareCharacteristics{AvailabilityZone: new("uncommitted-zone")}, "new-uuid",
	)
	c.Assert(err, tc.ErrorIs, machineerrors.NotProvisioned)
	var count int
	err = s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM availability_zone WHERE name = 'uncommitted-zone'").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"database/sql"
	"time"

	"github.com/juju/tc"

	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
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

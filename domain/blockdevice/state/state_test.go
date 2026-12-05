// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"testing"

	"github.com/juju/tc"

	coreblockdevice "github.com/juju/juju/core/blockdevice"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/domain/blockdevice"
	blockdeviceerrors "github.com/juju/juju/domain/blockdevice/errors"
	"github.com/juju/juju/domain/life"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/uuid"
)

type stateSuite struct {
	schematesting.ModelSuite
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

func (s *stateSuite) TestBlockDevicesNone(c *tc.C) {
	machineUUID := s.createMachine(c, "666")

	st := NewState(s.TxnRunnerFactory())
	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 0)
}

func (s *stateSuite) createMachine(c *tc.C, machineId string) machine.UUID {
	return s.createMachineWithLife(c, machineId, life.Alive)
}

func (s *stateSuite) createMachineWithLife(
	c *tc.C, name string, life life.Life,
) machine.UUID {
	netNodeUUID := uuid.MustNewUUID().String()
	_, err := s.DB().Exec("INSERT INTO net_node (uuid) VALUES ($1)", netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)
	machineUUID := tc.Must(c, machine.NewUUID)
	_, err = s.DB().Exec(`
INSERT INTO machine (uuid, life_id, name, net_node_uuid)
VALUES ($1, $2, $3, $4)
`, machineUUID, life, name, netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID
}

func (s *stateSuite) insertBlockDevice(
	c *tc.C, bd coreblockdevice.BlockDevice,
	blockDeviceUUID blockdevice.BlockDeviceUUID, machineUUID machine.UUID,
) {
	inUse := 0
	if bd.InUse {
		inUse = 1
	}
	_, err := s.DB().Exec(`
INSERT INTO block_device (
	uuid, machine_uuid, name, filesystem_label,
	host_filesystem_uuid, hardware_id, wwn, bus_address, serial_id,
	mount_point, filesystem_type, size_mib, in_use, provenance_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
`, blockDeviceUUID, machineUUID, bd.DeviceName, bd.FilesystemLabel,
		bd.FilesystemUUID, bd.HardwareId, bd.WWN, bd.BusAddress, bd.SerialId,
		bd.MountPoint, bd.FilesystemType, bd.SizeMiB, inUse,
		int(bd.Provenance))
	c.Assert(err, tc.ErrorIsNil)

	for _, link := range bd.DeviceLinks {
		_, err = s.DB().Exec(`
INSERT INTO block_device_link_device (block_device_uuid, machine_uuid, name)
VALUES ($1, $2, $3)
`, blockDeviceUUID, machineUUID, link)
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *stateSuite) TestGetBlockDevice(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machine1UUID := s.createMachine(c, "666")
	bd1 := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	blockDevice1UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd1, blockDevice1UUID, machine1UUID)

	result, err := st.GetBlockDevice(c.Context(), blockDevice1UUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, bd1)
}

func (s *stateSuite) TestGetBlockDeviceNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	blockDevice1UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	_, err := st.GetBlockDevice(c.Context(), blockDevice1UUID)
	c.Assert(err, tc.ErrorIs, blockdeviceerrors.BlockDeviceNotFound)
}

func (s *stateSuite) TestBlockDevicesOne(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	bd := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		DeviceLinks:     []string{"dev_link1", "dev_link2"},
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	blockDeviceUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	machineUUID := s.createMachine(c, "666")
	s.insertBlockDevice(c, bd, blockDeviceUUID, machineUUID)

	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals,
		map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
			blockDeviceUUID: bd,
		},
	)
}

func (s *stateSuite) TestBlockDevicesMany(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineUUID := s.createMachine(c, "666")

	bd1 := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	bd2 := coreblockdevice.BlockDevice{
		DeviceName:      "name-667",
		DeviceLinks:     []string{"dev_link1", "dev_link2"},
		FilesystemLabel: "label-667",
		FilesystemUUID:  "device-667",
		HardwareId:      "hardware-667",
		WWN:             "wwn-667",
		BusAddress:      "bus-667",
		SizeMiB:         667,
		FilesystemType:  "btrfs",
		MountPoint:      "mount-667",
		SerialId:        "serial-667",
	}
	blockDevice1UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd1, blockDevice1UUID, machineUUID)
	blockDevice2UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd2, blockDevice2UUID, machineUUID)

	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals,
		map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
			blockDevice1UUID: bd1,
			blockDevice2UUID: bd2,
		},
	)
}

func (s *stateSuite) TestBlockDevicesFilersOnMachine(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machine1UUID := s.createMachine(c, "666")
	machine2UUID := s.createMachine(c, "667")

	bd1 := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	bd2 := coreblockdevice.BlockDevice{
		DeviceName:      "name-667",
		DeviceLinks:     []string{"dev_link1", "dev_link2"},
		FilesystemLabel: "label-667",
		FilesystemUUID:  "device-667",
		HardwareId:      "hardware-667",
		WWN:             "wwn-667",
		BusAddress:      "bus-667",
		SizeMiB:         667,
		FilesystemType:  "btrfs",
		MountPoint:      "mount-667",
		SerialId:        "serial-667",
	}
	blockDevice1UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd1, blockDevice1UUID, machine1UUID)
	blockDevice2UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd2, blockDevice2UUID, machine2UUID)

	result, err := st.GetBlockDevicesForMachine(c.Context(), machine2UUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals,
		map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
			blockDevice2UUID: bd2,
		},
	)
}

func (s *stateSuite) TestMachineBlockDevices(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machine1UUID := s.createMachine(c, "666")
	machine2UUID := s.createMachine(c, "667")

	bd1 := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	bd2 := coreblockdevice.BlockDevice{
		DeviceName:      "name-667",
		DeviceLinks:     []string{"dev_link1", "dev_link2"},
		FilesystemLabel: "label-667",
		FilesystemUUID:  "device-667",
		HardwareId:      "hardware-667",
		WWN:             "wwn-667",
		BusAddress:      "bus-667",
		SizeMiB:         667,
		FilesystemType:  "btrfs",
		MountPoint:      "mount-667",
		SerialId:        "serial-667",
	}
	blockDevice1UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd1, blockDevice1UUID, machine1UUID)
	blockDevice2UUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd2, blockDevice2UUID, machine2UUID)

	result, err := st.GetBlockDevicesForAllMachines(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, map[machine.Name][]coreblockdevice.BlockDevice{
		"666": {bd1},
		"667": {bd2},
	})
}

func (s *stateSuite) TestUpdateMachineBlockDevicesDeadMachine(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	uuid := s.createMachineWithLife(c, "666", 2)

	err := st.UpdateBlockDevicesForMachine(
		c.Context(), uuid, nil, nil, nil)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineIsDead)
}

func (s *stateSuite) TestUpdateMachineBlockDevicesMissingMachine(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineUUID := tc.Must(c, machine.NewUUID)

	err := st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, nil, nil, nil)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestUpdateBlockDevices(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineUUID := s.createMachine(c, "666")

	added := map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
		"a": {
			DeviceName:      "name-666",
			DeviceLinks:     []string{"dev_link1", "dev_link2"},
			FilesystemLabel: "label-666",
			FilesystemUUID:  "device-666",
			HardwareId:      "hardware-666",
			WWN:             "wwn-666",
			BusAddress:      "bus-666",
			SizeMiB:         666,
			FilesystemType:  "btrfs",
			InUse:           true,
			MountPoint:      "mount-666",
			SerialId:        "serial-666",
		},
	}

	err := st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, added, nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, added)
}

func (s *stateSuite) TestUpdateBlockDevicesRemoves(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineUUID := s.createMachine(c, "666")

	added := map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
		"a": {
			DeviceName:      "name-666",
			DeviceLinks:     []string{"dev_link1", "dev_link2"},
			FilesystemLabel: "label-666",
			FilesystemUUID:  "device-666",
			HardwareId:      "hardware-666",
			WWN:             "wwn-666",
			BusAddress:      "bus-666",
			SizeMiB:         666,
			FilesystemType:  "btrfs",
			InUse:           true,
			MountPoint:      "mount-666",
			SerialId:        "serial-666",
		},
	}
	err := st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, added, nil, nil)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, added)

	err = st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, nil, nil, []blockdevice.BlockDeviceUUID{"a"})
	c.Assert(err, tc.ErrorIsNil)

	result, err = st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 0)
}

func (s *stateSuite) TestUpdateBlockDevicesRemoveFailsQuietly(c *tc.C) {
	// TODO(storage): when a block device is still referenced by a volume
	// attachment, we need to ignore the remove. This must test that.
}

func (s *stateSuite) TestUpdateBlockDevicesUpdates(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineUUID := s.createMachine(c, "666")

	added := map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
		"a": {
			DeviceName:      "name-666",
			DeviceLinks:     []string{"dev_link1", "dev_link2"},
			FilesystemLabel: "label-666",
			FilesystemUUID:  "device-666",
			HardwareId:      "hardware-666",
			WWN:             "wwn-666",
			BusAddress:      "bus-666",
			SizeMiB:         666,
			FilesystemType:  "btrfs",
			InUse:           true,
			MountPoint:      "mount-666",
			SerialId:        "serial-666",
		},
	}
	err := st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, added, nil, nil)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, added)

	updated := map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
		"a": {
			DeviceName:      "name-666_b",
			DeviceLinks:     []string{"dev_link1", "dev_link2_b"},
			FilesystemLabel: "label-666_b",
			FilesystemUUID:  "device-666_b",
			HardwareId:      "hardware-666_b",
			WWN:             "wwn-666_b",
			BusAddress:      "bus-666_b",
			SizeMiB:         6666,
			FilesystemType:  "ext4",
			InUse:           false,
			MountPoint:      "mount-666_b",
			SerialId:        "serial-666_b",
		},
	}
	err = st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID, nil, updated, nil)
	c.Assert(err, tc.ErrorIsNil)

	result, err = st.GetBlockDevicesForMachine(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, updated)
}

func (s *stateSuite) TestGetMachineUUIDByName(c *tc.C) {
	// Arrange
	st := NewState(s.TxnRunnerFactory())
	expectedUUID := s.createMachine(c, "42")

	// Act
	obtainedUUID, err := st.GetMachineUUIDByName(c.Context(), "42")

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedUUID, tc.Equals, expectedUUID)
}

func (s *stateSuite) TestGetMachineUUIDByNameNotFound(c *tc.C) {
	// Arrange
	st := NewState(s.TxnRunnerFactory())

	// Act
	_, err := st.GetMachineUUIDByName(c.Context(), "42")

	// Assert
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestGetMachineUUIDByNameDead(c *tc.C) {
	// Arrange
	st := NewState(s.TxnRunnerFactory())
	s.createMachineWithLife(c, "42", life.Dead)

	// Act
	_, err := st.GetMachineUUIDByName(c.Context(), "42")

	// Assert
	c.Assert(err, tc.ErrorIs, machineerrors.MachineIsDead)
}

func (s *stateSuite) TestCreateBlockDevice(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := s.createMachine(c, "666")
	bd := coreblockdevice.BlockDevice{
		DeviceName:      "name-666",
		FilesystemLabel: "label-666",
		FilesystemUUID:  "device-666",
		HardwareId:      "hardware-666",
		WWN:             "wwn-666",
		BusAddress:      "bus-666",
		SizeMiB:         666,
		FilesystemType:  "btrfs",
		InUse:           true,
		MountPoint:      "mount-666",
		SerialId:        "serial-666",
	}
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	err := st.CreateBlockDevice(c.Context(), machineUUID, devUUID, bd)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevice(c.Context(), devUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, bd)
}

func (s *stateSuite) TestCreateBlockDeviceWithLinks(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := s.createMachine(c, "666")
	bd := coreblockdevice.BlockDevice{
		DeviceName:  "name-666",
		DeviceLinks: []string{"dev_link1", "dev_link2"},
		SizeMiB:     666,
	}
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	err := st.CreateBlockDevice(c.Context(), machineUUID, devUUID, bd)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevice(c.Context(), devUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, bd)
}

func (s *stateSuite) TestCreateBlockDevicePreservesProvenance(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := s.createMachine(c, "666")
	bd := coreblockdevice.BlockDevice{
		DeviceName: "name-666",
		SizeMiB:    666,
		Provenance: coreblockdevice.MachineProvenance,
	}
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	err := st.CreateBlockDevice(c.Context(), machineUUID, devUUID, bd)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevice(c.Context(), devUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result.Provenance, tc.Equals, coreblockdevice.MachineProvenance)
}

func (s *stateSuite) TestCreateBlockDeviceDeadMachine(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := s.createMachineWithLife(c, "666", life.Dead)
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	err := st.CreateBlockDevice(
		c.Context(), machineUUID, devUUID,
		coreblockdevice.BlockDevice{DeviceName: "name-666"},
	)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineIsDead)
}

func (s *stateSuite) TestCreateBlockDeviceMachineNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := tc.Must(c, machine.NewUUID)
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)

	err := st.CreateBlockDevice(
		c.Context(), machineUUID, devUUID,
		coreblockdevice.BlockDevice{DeviceName: "name-666"},
	)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *stateSuite) TestUpdateBlockDevicesUpdatesProvenance(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID := s.createMachine(c, "666")
	bd := coreblockdevice.BlockDevice{
		DeviceName: "name-666",
		SizeMiB:    666,
		Provenance: coreblockdevice.ProviderProvenance,
	}
	devUUID := tc.Must(c, blockdevice.NewBlockDeviceUUID)
	s.insertBlockDevice(c, bd, devUUID, machineUUID)

	bd.Provenance = coreblockdevice.MachineProvenance
	err := st.UpdateBlockDevicesForMachine(
		c.Context(), machineUUID,
		nil,
		map[blockdevice.BlockDeviceUUID]coreblockdevice.BlockDevice{
			devUUID: bd,
		},
		nil,
	)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetBlockDevice(c.Context(), devUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result.Provenance, tc.Equals, coreblockdevice.MachineProvenance)
}

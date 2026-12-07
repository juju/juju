// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"strings"

	"github.com/canonical/sqlair"

	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/domain/life"
	domainmachine "github.com/juju/juju/domain/machine"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	networkerrors "github.com/juju/juju/domain/network/errors"
	"github.com/juju/juju/internal/errors"
)

// GetHardwareCharacteristics returns the hardware characteristics for a machine.
//
// The following errors may be returned:
// - [machineerrors.NotFound] if the machine with the specified UUID does not
// exist.
func (st *State) GetHardwareCharacteristics(
	ctx context.Context,
	mUUID string,
) (instance.HardwareCharacteristics, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return instance.HardwareCharacteristics{}, errors.Capture(err)
	}
	machineUUID := machineUUID{
		UUID: mUUID,
	}

	query := `
SELECT    &instanceDataResult.*
FROM      v_hardware_characteristics AS v
WHERE     v.machine_uuid = $machineUUID.machine_uuid`
	stmt, err := st.Prepare(query, instanceDataResult{}, machineUUID)
	if err != nil {
		return instance.HardwareCharacteristics{}, errors.Errorf("preparing retrieve hardware characteristics statement: %w", err)
	}

	tagsQuery := `
SELECT    &tag.tag
FROM      instance_tag
WHERE     machine_uuid = $machineUUID.machine_uuid`
	tagsStmt, err := st.Prepare(tagsQuery, tag{}, machineUUID)
	if err != nil {
		return instance.HardwareCharacteristics{}, errors.Errorf("preparing retrieve instance tags statement: %w", err)
	}

	var (
		row     instanceDataResult
		tagRows []tag
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkMachineExists(ctx, tx, mUUID)
		if err != nil {
			return errors.Errorf("checking machine %q exists: %w", mUUID, err)
		}
		if !exists {
			return errors.Errorf(
				"machine %q does not exist in the model", mUUID,
			).Add(machineerrors.MachineNotFound)
		}

		err = tx.Query(ctx, stmt, machineUUID).Get(&row)
		// Hardware characteristics is a struct of pointers, the reality is
		// if the record doesn't exist return the empty struct. The record
		// is always created with the machine.
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("querying hardware characteristics for machine %q: %w", mUUID, err)
		}

		err = tx.Query(ctx, tagsStmt, machineUUID).GetAll(&tagRows)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("querying instance tags for machine %q: %w", mUUID, err)
		}

		return nil
	})
	if err != nil {
		return instance.HardwareCharacteristics{}, errors.Capture(err)
	}
	return row.toHardwareCharacteristics(tagRows), nil
}

// AvailabilityZone returns the availability zone for the specified machine.
//
// The following errors may be returned:
// - [machineerrors.MachineNotFound] if the machine does not exist in the model.
// - [machineerrors.AvailabilityZoneNotFound] if no availability zone is set on
// the machines hardware characteristics.
func (st *State) AvailabilityZone(
	ctx context.Context,
	machineUUID string,
) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	query := `
SELECT    &instanceDataResult.availability_zone_name
FROM      v_hardware_characteristics AS v
WHERE     v.machine_uuid = $instanceDataResult.machine_uuid`
	machineUUIDQuery := instanceDataResult{
		MachineUUID: machineUUID,
	}
	stmt, err := st.Prepare(query, machineUUIDQuery)
	if err != nil {
		return "", errors.Errorf("preparing retrieve hardware characteristics statement: %w", err)
	}

	var row instanceDataResult
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkMachineExists(ctx, tx, machineUUID)
		if err != nil {
			return errors.Errorf("checking machine %q exists: %w", machineUUID, err)
		}
		if !exists {
			return errors.Errorf(
				"machine %q does not exist in the model", machineUUID,
			).Add(machineerrors.MachineNotFound)
		}

		err = tx.Query(ctx, stmt, machineUUIDQuery).Get(&row)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf(
				"machine %q has no availability zone set", machineUUID,
			).Add(machineerrors.AvailabilityZoneNotFound)
		}
		if err != nil {
			return errors.Errorf("querying machine cloud instance for machine %q: %w", machineUUID, err)
		}
		return nil
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	if row.AvailabilityZone == nil {
		return "", errors.Errorf(
			"machine %q has no availability zone set", machineUUID,
		).Add(machineerrors.AvailabilityZoneNotFound)
	}
	return *row.AvailabilityZone, nil
}

// SetMachineCloudInstance sets an entry in the machine cloud instance table
// along with the instance tags.
// This also includes the following fields:
//   - machine nonce if it's not already set.
//   - hardware characteristics such as architecture, memory, root disk,
//     root disk source, cpu cores, cpu power, virt type, and availability zone.
//   - machine instance tags.
func (st *State) SetMachineCloudInstance(
	ctx context.Context,
	mUUID string,
	instanceID instance.Id,
	displayName, nonce string,
	hardwareCharacteristics *instance.HardwareCharacteristics,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	// We will **always** have a machine_cloud_instance entry for a machine.
	// This is done, when we create the machine. This is so we can have a
	// status associated with the machine cloud instance. Thus we just need
	// to update the existing entry.
	setInstanceData := `
UPDATE machine_cloud_instance
SET
	  instance_id=$instanceData.instance_id,
	  display_name=$instanceData.display_name,
	  arch=$instanceData.arch,
	  mem=$instanceData.mem,
	  root_disk=$instanceData.root_disk,
	  root_disk_source=$instanceData.root_disk_source,
	  cpu_cores=$instanceData.cpu_cores,
	  cpu_power=$instanceData.cpu_power,
	  virt_type=$instanceData.virt_type,
	  availability_zone_uuid=$instanceData.availability_zone_uuid
WHERE machine_uuid=$instanceData.machine_uuid
`
	setInstanceDataStmt, err := st.Prepare(setInstanceData, instanceData{})
	if err != nil {
		return errors.Capture(err)
	}

	mNonce := machineNonce{
		MachineUUID: mUUID,
		Nonce:       nonce,
	}
	setNonceStmt, err := st.Prepare(`
UPDATE machine
SET    nonce = $machineNonce.nonce
WHERE  uuid = $machineNonce.machine_uuid
AND    (nonce IS NULL OR nonce = '')
`, mNonce)
	if err != nil {
		return errors.Capture(err)
	}

	setInstanceTags := `
INSERT INTO instance_tag (*)
VALUES ($instanceTag.*)
`
	setInstanceTagStmt, err := st.Prepare(setInstanceTags, instanceTag{})
	if err != nil {
		return errors.Capture(err)
	}
	clearReprovisionStmt, err := st.Prepare(`
WITH provisioned_machine AS (
    SELECT name
    FROM machine
    WHERE uuid = $entityUUID.uuid
)
DELETE FROM machine_reprovision
WHERE machine_name IN (
    SELECT name FROM provisioned_machine
)
`, entityUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	azName := availabilityZoneName{}
	if hardwareCharacteristics != nil && hardwareCharacteristics.AvailabilityZone != nil {
		az := *hardwareCharacteristics.AvailabilityZone
		azName = availabilityZoneName{Name: az}
	}
	retrieveAZUUID := `
SELECT &availabilityZoneName.uuid
FROM   availability_zone
WHERE  availability_zone.name = $availabilityZoneName.name
`
	retrieveAZUUIDStmt, err := st.Prepare(retrieveAZUUID, azName)
	if err != nil {
		return errors.Capture(err)
	}

	var instID sql.Null[string]
	if v := instanceID.String(); v != "" {
		instID = sql.Null[string]{V: v, Valid: true}
	}

	var disName sql.Null[string]
	if v := displayName; v != "" {
		disName = sql.Null[string]{V: v, Valid: true}
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		instanceData := instanceData{
			MachineUUID: mUUID,
			InstanceID:  instID,
			DisplayName: disName,
		}
		if hardwareCharacteristics != nil {
			instanceData.Arch = hardwareCharacteristics.Arch
			instanceData.Mem = hardwareCharacteristics.Mem
			instanceData.RootDisk = hardwareCharacteristics.RootDisk
			instanceData.RootDiskSource = hardwareCharacteristics.RootDiskSource
			instanceData.CPUCores = hardwareCharacteristics.CpuCores
			instanceData.CPUPower = hardwareCharacteristics.CpuPower
			instanceData.VirtType = hardwareCharacteristics.VirtType
		}

		// If the machine is not
		_, err := st.getInstanceID(ctx, tx, mUUID)
		if err != nil && !errors.Is(err, machineerrors.NotProvisioned) {
			return errors.Errorf("querying instance id for machine %q: %w", mUUID, err)
		} else if err == nil {
			// The instance id is already set, so we can just ignore this change.
			return errors.Errorf("%w for machine %q", machineerrors.MachineCloudInstanceAlreadyExists, mUUID)
		}

		if err := tx.Query(ctx, setNonceStmt, mNonce).Run(); err != nil {
			return errors.Errorf("setting machine nonce for machine %q: %w", mUUID, err)
		}

		if strings.HasPrefix(instanceID.String(), domainmachine.ManualInstancePrefix) {
			if err := st.insertManualMachine(ctx, tx, mUUID); err != nil {
				return errors.Errorf("inserting manual machine for machine %q: %w", mUUID, err)
			}
		}

		if hardwareCharacteristics != nil &&
			hardwareCharacteristics.AvailabilityZone != nil && *hardwareCharacteristics.AvailabilityZone != "" {

			var azUUID availabilityZoneName
			if err := tx.Query(ctx, retrieveAZUUIDStmt, azName).Get(&azUUID); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return errors.Errorf("%w %q for machine %q", networkerrors.AvailabilityZoneNotFound, *hardwareCharacteristics.AvailabilityZone, mUUID)
				}
				return errors.Errorf("retrieving availability zone %q for machine uuid %q: %w", *hardwareCharacteristics.AvailabilityZone, mUUID, err)
			}
			instanceData.AvailabilityZoneUUID = &azUUID.UUID
		}

		if err := tx.Query(ctx, setInstanceDataStmt, instanceData).Run(); err != nil {
			return errors.Errorf("inserting machine cloud instance for machine %q: %w", mUUID, err)
		}

		if instanceTags := tagsFromHardwareCharacteristics(mUUID, hardwareCharacteristics); len(instanceTags) > 0 {
			if err := tx.Query(ctx, setInstanceTagStmt, instanceTags).Run(); err != nil {
				return errors.Errorf("inserting instance tags for machine %q: %w", mUUID, err)
			}
		}
		if instID.Valid {
			if err := tx.Query(ctx, clearReprovisionStmt, entityUUID{UUID: mUUID}).Run(); err != nil {
				return errors.Errorf("clearing machine reprovision marker: %w", err)
			}
		}
		return nil
	})
}

// RebindMachineCloudInstance atomically rebinds a live machine's cloud
// instance to a replacement physical instance without changing its logical
// identity. DisplayName always takes the replacement value (empty becomes
// NULL). Hardware characteristics follow pointer presence so zero limits
// persist as 0 while nil fields leave the existing observation untouched,
// except instance tags: when hardwareCharacteristics is non-nil, stale tags
// are always replaced (a nil or empty Tags slice clears them). Stale runtime
// identity, host keys, reprovision markers and network observations on the
// machine's net node are cleared in the same transaction; shared network
// definitions (subnets, spaces, shared FQDNs and hostnames) are retained.
//
// The following errors may be returned:
// - [machineerrors.MachineNotFound] if the machine does not exist.
// - [machineerrors.MachineNotAlive] if the machine is not alive.
// - [machineerrors.NotProvisioned] if the machine has no cloud instance row.
// - [networkerrors.AvailabilityZoneNotFound] if a specified availability zone
// does not exist.
func (st *State) RebindMachineCloudInstance(
	ctx context.Context,
	mName machine.Name,
	instanceID instance.Id,
	displayName, nonce string,
	hardwareCharacteristics *instance.HardwareCharacteristics,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	type machineTarget struct {
		Name        string    `db:"name"`
		UUID        string    `db:"uuid"`
		NetNodeUUID string    `db:"net_node_uuid"`
		LifeID      life.Life `db:"life_id"`
	}
	getMachineStmt, err := st.Prepare(`
SELECT m.uuid AS &machineTarget.uuid,
       m.net_node_uuid AS &machineTarget.net_node_uuid,
       m.life_id AS &machineTarget.life_id
FROM   machine AS m
WHERE  m.name = $machineTarget.name
`, machineTarget{})
	if err != nil {
		return errors.Capture(err)
	}

	type rebindInstanceData struct {
		MachineUUID          string           `db:"machine_uuid"`
		InstanceID           sql.Null[string] `db:"instance_id"`
		DisplayName          sql.Null[string] `db:"display_name"`
		Arch                 *string          `db:"arch"`
		Mem                  *uint64          `db:"mem"`
		RootDisk             *uint64          `db:"root_disk"`
		RootDiskSource       *string          `db:"root_disk_source"`
		CPUCores             *uint64          `db:"cpu_cores"`
		CPUPower             *uint64          `db:"cpu_power"`
		AvailabilityZoneUUID *string          `db:"availability_zone_uuid"`
		VirtType             *string          `db:"virt_type"`
	}
	updateInstanceStmt, err := st.Prepare(`
UPDATE machine_cloud_instance AS mci
SET    instance_id = $rebindInstanceData.instance_id,
       display_name = $rebindInstanceData.display_name,
       arch = COALESCE($rebindInstanceData.arch, mci.arch),
       mem = COALESCE($rebindInstanceData.mem, mci.mem),
       root_disk = COALESCE($rebindInstanceData.root_disk, mci.root_disk),
       root_disk_source = COALESCE($rebindInstanceData.root_disk_source, mci.root_disk_source),
       cpu_cores = COALESCE($rebindInstanceData.cpu_cores, mci.cpu_cores),
       cpu_power = COALESCE($rebindInstanceData.cpu_power, mci.cpu_power),
       virt_type = COALESCE($rebindInstanceData.virt_type, mci.virt_type),
       availability_zone_uuid = COALESCE($rebindInstanceData.availability_zone_uuid, mci.availability_zone_uuid)
WHERE  mci.machine_uuid = $rebindInstanceData.machine_uuid
`, rebindInstanceData{})
	if err != nil {
		return errors.Capture(err)
	}

	type rebindMachineIdentity struct {
		MachineUUID string           `db:"machine_uuid"`
		Nonce       sql.Null[string] `db:"nonce"`
	}
	updateMachineStmt, err := st.Prepare(`
UPDATE machine AS m
SET    nonce = COALESCE($rebindMachineIdentity.nonce, m.nonce),
       hostname = NULL,
       agent_started_at = NULL
WHERE  m.uuid = $rebindMachineIdentity.machine_uuid
`, rebindMachineIdentity{})
	if err != nil {
		return errors.Capture(err)
	}

	retrieveAZUUIDStmt, err := st.Prepare(`
SELECT az.uuid AS &availabilityZoneName.uuid
FROM   availability_zone AS az
WHERE  az.name = $availabilityZoneName.name
`, availabilityZoneName{})
	if err != nil {
		return errors.Capture(err)
	}

	deleteInstanceTagsStmt, err := st.Prepare(`
DELETE FROM instance_tag AS it
WHERE  it.machine_uuid = $entityUUID.uuid
`, entityUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	insertInstanceTagStmt, err := st.Prepare(`
INSERT INTO instance_tag (*)
VALUES ($instanceTag.*)
`, instanceTag{})
	if err != nil {
		return errors.Capture(err)
	}

	clearReprovisionStmt, err := st.Prepare(`
DELETE FROM machine_reprovision AS mr
WHERE  mr.machine_name = $machineName.name
`, machineName{})
	if err != nil {
		return errors.Capture(err)
	}

	clearHostKeysStmt, err := st.Prepare(`
DELETE FROM machine_ssh_host_key AS mshk
WHERE  mshk.machine_uuid = $entityUUID.uuid
`, entityUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	clearVirtualHostKeysStmt, err := st.Prepare(`
DELETE FROM machine_virtual_ssh_host_key AS mvshk
WHERE  mvshk.machine_uuid = $entityUUID.uuid
`, entityUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	selectNodeFQDNsStmt, err := st.Prepare(`
SELECT nnfa.address_uuid AS &entityUUID.uuid
FROM   net_node_fqdn_address AS nnfa
WHERE  nnfa.net_node_uuid = $netNode.net_node_uuid
`, entityUUID{}, netNode{})
	if err != nil {
		return errors.Capture(err)
	}

	selectNodeHostnamesStmt, err := st.Prepare(`
SELECT nnha.address_uuid AS &entityUUID.uuid
FROM   net_node_hostname_address AS nnha
WHERE  nnha.net_node_uuid = $netNode.net_node_uuid
`, entityUUID{}, netNode{})
	if err != nil {
		return errors.Capture(err)
	}

	networkCleanupStmts, err := st.prepareReprovisionNetworkStatements()
	if err != nil {
		return errors.Capture(err)
	}

	var instID sql.Null[string]
	if v := instanceID.String(); v != "" {
		instID = sql.Null[string]{V: v, Valid: true}
	}
	var dispName sql.Null[string]
	if displayName != "" {
		dispName = sql.Null[string]{V: displayName, Valid: true}
	}
	var nonceParam sql.Null[string]
	if nonce != "" {
		nonceParam = sql.Null[string]{V: nonce, Valid: true}
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		target := machineTarget{Name: mName.String()}
		if err := tx.Query(ctx, getMachineStmt, target).Get(&target); errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("machine %q does not exist", mName).Add(machineerrors.MachineNotFound)
		} else if err != nil {
			return errors.Errorf("querying machine %q: %w", mName, err)
		}
		if target.LifeID != life.Alive {
			return errors.Errorf("machine %q is not alive", mName).Add(machineerrors.MachineNotAlive)
		}

		updateData := rebindInstanceData{
			MachineUUID: target.UUID,
			InstanceID:  instID,
			DisplayName: dispName,
		}
		if hardwareCharacteristics != nil {
			updateData.Arch = hardwareCharacteristics.Arch
			updateData.Mem = hardwareCharacteristics.Mem
			updateData.RootDisk = hardwareCharacteristics.RootDisk
			updateData.RootDiskSource = hardwareCharacteristics.RootDiskSource
			updateData.CPUCores = hardwareCharacteristics.CpuCores
			updateData.CPUPower = hardwareCharacteristics.CpuPower
			updateData.VirtType = hardwareCharacteristics.VirtType
			if hardwareCharacteristics.AvailabilityZone != nil && *hardwareCharacteristics.AvailabilityZone != "" {
				var az availabilityZoneName
				err := tx.Query(ctx, retrieveAZUUIDStmt, availabilityZoneName{
					Name: *hardwareCharacteristics.AvailabilityZone,
				}).Get(&az)
				if errors.Is(err, sql.ErrNoRows) {
					return errors.Errorf(
						"%w %q for machine %q",
						networkerrors.AvailabilityZoneNotFound,
						*hardwareCharacteristics.AvailabilityZone,
						mName,
					)
				} else if err != nil {
					return errors.Errorf(
						"retrieving availability zone %q for machine %q: %w",
						*hardwareCharacteristics.AvailabilityZone,
						mName,
						err,
					)
				}
				updateData.AvailabilityZoneUUID = &az.UUID
			}
		}

		var outcome sqlair.Outcome
		if err := tx.Query(ctx, updateInstanceStmt, updateData).Get(&outcome); err != nil {
			return errors.Errorf("updating cloud instance for machine %q: %w", mName, err)
		}
		affected, err := outcome.Result().RowsAffected()
		if err != nil {
			return errors.Capture(err)
		}
		if affected == 0 {
			return errors.Errorf("machine %q has no cloud instance record", mName).Add(machineerrors.NotProvisioned)
		}

		machineID := entityUUID{UUID: target.UUID}
		if hardwareCharacteristics != nil {
			if err := tx.Query(ctx, deleteInstanceTagsStmt, machineID).Run(); err != nil {
				return errors.Errorf("deleting stale instance tags for machine %q: %w", mName, err)
			}
			if instanceTags := tagsFromHardwareCharacteristics(target.UUID, hardwareCharacteristics); len(instanceTags) > 0 {
				if err := tx.Query(ctx, insertInstanceTagStmt, instanceTags).Run(); err != nil {
					return errors.Errorf("inserting instance tags for machine %q: %w", mName, err)
				}
			}
		}

		if err := tx.Query(ctx, updateMachineStmt, rebindMachineIdentity{
			MachineUUID: target.UUID,
			Nonce:       nonceParam,
		}).Run(); err != nil {
			return errors.Errorf("updating runtime identity for machine %q: %w", mName, err)
		}

		if err := tx.Query(ctx, clearReprovisionStmt, machineName{Name: mName.String()}).Run(); err != nil {
			return errors.Errorf("clearing reprovision marker for machine %q: %w", mName, err)
		}

		if err := tx.Query(ctx, clearHostKeysStmt, machineID).Run(); err != nil {
			return errors.Errorf("clearing SSH host keys for machine %q: %w", mName, err)
		}

		if err := tx.Query(ctx, clearVirtualHostKeysStmt, machineID).Run(); err != nil {
			return errors.Errorf("clearing virtual SSH host keys for machine %q: %w", mName, err)
		}

		node := netNode{UUID: target.NetNodeUUID}
		var oldFQDNs []entityUUID
		if err := tx.Query(ctx, selectNodeFQDNsStmt, node).GetAll(&oldFQDNs); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying FQDNs for machine %q: %w", mName, err)
		}
		var oldHostnames []entityUUID
		if err := tx.Query(ctx, selectNodeHostnamesStmt, node).GetAll(&oldHostnames); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying hostnames for machine %q: %w", mName, err)
		}

		if err := runReprovisionStatements(ctx, tx, networkCleanupStmts, node); err != nil {
			return errors.Errorf("clearing network observations for machine %q: %w", mName, err)
		}

		if err := st.deleteOrphanedFQDNAddresses(ctx, tx, oldFQDNs); err != nil {
			return errors.Errorf("clearing orphaned FQDNs for machine %q: %w", mName, err)
		}
		if err := st.deleteOrphanedHostnameAddresses(ctx, tx, oldHostnames); err != nil {
			return errors.Errorf("clearing orphaned hostnames for machine %q: %w", mName, err)
		}
		return nil
	})
}

func (st *State) deleteOrphanedFQDNAddresses(ctx context.Context, tx *sqlair.TX, oldFQDNs []entityUUID) error {
	if len(oldFQDNs) == 0 {
		return nil
	}
	ids := make(reprovisionUUIDs, len(oldFQDNs))
	for i, row := range oldFQDNs {
		ids[i] = row.UUID
	}
	deleteOrphanStmt, err := st.Prepare(`
WITH referenced AS (
    SELECT nnfa.address_uuid AS uuid
    FROM   net_node_fqdn_address AS nnfa
)
DELETE FROM fqdn_address AS fa
WHERE  fa.uuid IN ($reprovisionUUIDs[:])
AND    fa.uuid NOT IN (SELECT r.uuid FROM referenced AS r)
`, reprovisionUUIDs{})
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(tx.Query(ctx, deleteOrphanStmt, ids).Run())
}

func (st *State) deleteOrphanedHostnameAddresses(ctx context.Context, tx *sqlair.TX, oldHostnames []entityUUID) error {
	if len(oldHostnames) == 0 {
		return nil
	}
	ids := make(reprovisionUUIDs, len(oldHostnames))
	for i, row := range oldHostnames {
		ids[i] = row.UUID
	}
	deleteOrphanStmt, err := st.Prepare(`
WITH referenced AS (
    SELECT nnha.address_uuid AS uuid
    FROM   net_node_hostname_address AS nnha
)
DELETE FROM hostname_address AS ha
WHERE  ha.uuid IN ($reprovisionUUIDs[:])
AND    ha.uuid NOT IN (SELECT r.uuid FROM referenced AS r)
`, reprovisionUUIDs{})
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(tx.Query(ctx, deleteOrphanStmt, ids).Run())
}

func (st *State) insertManualMachine(
	ctx context.Context,
	tx *sqlair.TX,
	mUUID string,
) error {
	setManualStmt, err := st.Prepare(`
INSERT INTO machine_manual (machine_uuid)
VALUES ($entityUUID.uuid)
ON CONFLICT (machine_uuid) DO NOTHING
`, entityUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	if err := tx.Query(ctx, setManualStmt, entityUUID{
		UUID: mUUID,
	}).Run(); err != nil {
		return errors.Errorf("inserting machine manual entry for machine %q: %w", mUUID, err)
	}

	return nil
}

// GetInstanceID returns the cloud specific instance id for this machine.
// If the machine is not provisioned, it returns a
// [machineerrors.NotProvisionedError].
func (st *State) GetInstanceID(ctx context.Context, mUUID string) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	var instanceId string
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		instanceId, err = st.getInstanceID(ctx, tx, mUUID)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	if err != nil {
		return "", errors.Capture(err)
	}

	return instanceId, nil
}

// GetInstanceIDByMachineName returns the cloud specific instance ID for the
// machine identified by name. If the machine is not provisioned, it returns a
// [machineerrors.NotProvisioned] error.
func (st *State) GetInstanceIDByMachineName(ctx context.Context, mName machine.Name) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	machineNameParam := machineName{Name: mName.String()}
	query := `
SELECT     &instanceID.instance_id
FROM       machine AS m
LEFT JOIN  machine_cloud_instance AS mci ON m.uuid = mci.machine_uuid
WHERE      m.name = $machineName.name
`
	queryStmt, err := st.Prepare(query, machineNameParam, instanceID{})
	if err != nil {
		return "", errors.Capture(err)
	}

	var result instanceID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, queryStmt, machineNameParam).Get(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			return machineerrors.MachineNotFound
		}
		if err != nil {
			return errors.Errorf("querying instance for machine %q: %w", mName, err)
		}
		if result.ID == "" {
			return errors.Errorf("getting machine instance id for %q: %w", mName, machineerrors.NotProvisioned)
		}
		return nil
	})
	if err != nil {
		return "", errors.Capture(err)
	}

	return result.ID, nil
}

func (st *State) getInstanceID(ctx context.Context, tx *sqlair.TX, mUUID string) (string, error) {
	mUUIDParam := entityUUID{UUID: mUUID}
	query := `
SELECT &instanceID.instance_id
FROM   machine_cloud_instance
WHERE  machine_uuid = $entityUUID.uuid;`
	queryStmt, err := st.Prepare(query, mUUIDParam, instanceID{})
	if err != nil {
		return "", errors.Capture(err)
	}

	var result instanceID

	if err := tx.Query(ctx, queryStmt, mUUIDParam).Get(&result); errors.Is(err, sqlair.ErrNoRows) || result.ID == "" {
		return "", errors.Errorf("getting machine instance id for %q: %w", mUUID, machineerrors.NotProvisioned)
	} else if err != nil {
		return "", errors.Errorf("querying instance for machine %q: %w", mUUID, err)
	}

	return result.ID, nil
}

// GetInstanceIDAndName returns the cloud specific instance ID and display name for
// this machine.
// If the machine is not provisioned, it returns a
// [machineerrors.NotProvisionedError].
func (st *State) GetInstanceIDAndName(ctx context.Context, mUUID string) (string, string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", "", errors.Capture(err)
	}

	mUUIDParam := entityUUID{UUID: mUUID}
	query := `
SELECT &instanceIDAndDisplayName.*
FROM   machine_cloud_instance
WHERE  machine_uuid = $entityUUID.uuid;`
	queryStmt, err := st.Prepare(query, mUUIDParam, instanceIDAndDisplayName{})
	if err != nil {
		return "", "", errors.Capture(err)
	}

	var (
		instanceID, instanceName string
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var result instanceIDAndDisplayName
		err := tx.Query(ctx, queryStmt, mUUIDParam).Get(&result)
		if err != nil {
			return errors.Errorf("querying display name for machine %q: %w", mUUID, err)
		}
		// The instance is not provisioned only if it has an empty instance ID.
		// We always insert a record when creating the machine.
		if result.ID == "" {
			return errors.Errorf("machine: %q: %w", mUUID, machineerrors.NotProvisioned)
		}

		instanceID = result.ID
		instanceName = result.Name
		return nil
	})
	if err != nil {
		return "", "", errors.Capture(err)
	}
	return instanceID, instanceName, nil
}

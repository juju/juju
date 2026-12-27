// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"
	"github.com/google/uuid"
	"github.com/juju/collections/transform"

	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/network"
	networkerrors "github.com/juju/juju/domain/network/errors"
	internaldatabase "github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
)

// AllSubnetsQuery returns the SQL query that finds all subnet UUIDs from the
// subnet table, needed for the subnets' watcher.
func (st *State) AllSubnetsQuery(ctx context.Context, db database.TxnRunner) ([]string, error) {
	var subnets []subnet
	stmt, err := st.Prepare(`
SELECT &subnet.uuid
FROM   subnet`, subnet{})
	if err != nil {
		return nil, errors.Errorf("preparing select subnet statement: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, stmt).GetAll(&subnets)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return transform.Slice(subnets, func(s subnet) string { return s.UUID }), nil
}

// UpsertSubnets reconciles and adds subnets in one transaction. Existing
// subnets are matched by provider ID or CIDR and provider network.
// SubnetInfo.ID is used for inserts; use UpdateSubnet for direct UUID-based
// space updates. An empty SpaceID preserves an existing subnet's space and
// defaults a new subnet to the alpha space.
func (st *State) UpsertSubnets(ctx context.Context, subnets []network.SubnetInfo) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		for _, sub := range subnets {
			if err := st.upsertSubnet(ctx, tx, sub); err != nil {
				return errors.Capture(err)
			}
		}
		return nil
	})
}

func (st *State) upsertSubnet(ctx context.Context, tx *sqlair.TX, sub network.SubnetInfo) error {
	if sub.ProviderId != "" {
		existing, err := st.getSubnetByProviderID(ctx, tx, sub.ProviderId.String())
		if err != nil && !errors.Is(err, networkerrors.SubnetNotFound) {
			return errors.Capture(err)
		}
		if err == nil {
			if existing.CIDR != sub.CIDR {
				st.logger.Warningf(ctx,
					"provider id %q is associated with subnet %q with CIDR %q, "+
						"but was rediscovered with CIDR %q; skipping subnet",
					sub.ProviderId, existing.ID, existing.CIDR, sub.CIDR,
				)
				return nil
			}
			if err := st.reconcileAvailabilityZones(ctx, tx, existing, sub); err != nil {
				return errors.Capture(err)
			}
			if sub.SpaceID == "" {
				return nil
			}
			return errors.Capture(st.updateSubnetSpaceID(ctx, tx, subnet{
				UUID:      existing.ID.String(),
				SpaceUUID: sub.SpaceID,
			}))
		}
	}

	existingSubnetRows, err := st.getSubnetsByCIDR(ctx, tx, sub.CIDR)
	if err != nil {
		return errors.Capture(err)
	}
	existingSubnets := existingSubnetRows.ToSubnetInfos()
	var existing *network.SubnetInfo
	for i := range existingSubnets {
		candidate := &existingSubnets[i]

		if candidate.ProviderNetworkId != "" && sub.ProviderNetworkId != "" &&
			candidate.ProviderNetworkId != sub.ProviderNetworkId {
			continue
		}

		if candidate.ProviderId != "" && sub.ProviderId != "" {
			// By this point, the IDs are expected to differ.
			if sub.SpaceID == "" {
				sub.SpaceID = candidate.SpaceID
			}
			if err := st.addSubnet(ctx, tx, sub); err != nil {
				return errors.Capture(err)
			}
			return st.deleteSubnetIfUnused(ctx, tx, candidate)
		}
		if existing != nil {
			return errors.Errorf(
				"multiple subnets found for CIDR %q and provider network id %q",
				sub.CIDR, sub.ProviderNetworkId,
			).Add(coreerrors.NotValid)
		}
		existing = candidate
	}

	if existing != nil {
		if existing.ProviderNetworkId == "" && sub.ProviderNetworkId != "" {
			if err := st.addProviderNetworkIDForSubnet(ctx, tx, existing.ID.String(), sub); err != nil {
				return errors.Capture(err)
			}
		}
		if existing.ProviderId == "" && sub.ProviderId != "" {
			if err := st.addProviderIDForSubnet(ctx, tx, existing.ID.String(), sub); err != nil {
				return errors.Capture(err)
			}
		}
		if err := st.reconcileAvailabilityZones(ctx, tx, existing, sub); err != nil {
			return errors.Capture(err)
		}
		if sub.SpaceID == "" {
			return nil
		}
		return errors.Capture(st.updateSubnetSpaceID(ctx, tx, subnet{
			UUID:      existing.ID.String(),
			SpaceUUID: sub.SpaceID,
		}))
	}

	return errors.Capture(st.addSubnet(ctx, tx, sub))
}

func (st *State) reconcileAvailabilityZones(
	ctx context.Context,
	tx *sqlair.TX,
	existing *network.SubnetInfo,
	sub network.SubnetInfo,
) error {
	if len(sub.AvailabilityZones) == 0 ||
		availabilityZonesEqual(existing.AvailabilityZones, sub.AvailabilityZones) {
		return nil
	}

	deleteAssociationsStmt, err := st.Prepare(`
DELETE FROM availability_zone_subnet AS azs
WHERE  azs.subnet_uuid = $subnet.uuid`, subnet{})
	if err != nil {
		return errors.Capture(err)
	}
	if err := tx.Query(ctx, deleteAssociationsStmt, subnet{UUID: existing.ID.String()}).Run(); err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(st.addAvailabilityZones(ctx, tx, existing.ID.String(), sub))
}

func availabilityZonesEqual(a, b []string) bool {
	aSet := make(map[string]struct{}, len(a))
	for _, zone := range a {
		aSet[zone] = struct{}{}
	}
	bSet := make(map[string]struct{}, len(b))
	for _, zone := range b {
		bSet[zone] = struct{}{}
	}
	if len(aSet) != len(bSet) {
		return false
	}
	for zone := range aSet {
		if _, ok := bSet[zone]; !ok {
			return false
		}
	}
	return true
}

func (st *State) deleteSubnetIfUnused(
	ctx context.Context,
	tx *sqlair.TX,
	existing *network.SubnetInfo) error {
	hasAddresses, err := st.subnetHasAddresses(ctx, tx, existing.ID.String())
	if err != nil {
		return errors.Capture(err)
	}
	if hasAddresses {
		return nil
	}
	return errors.Capture(st.deleteSubnet(ctx, tx, existing.ID.String()))
}

func (st *State) subnetHasAddresses(
	ctx context.Context,
	tx *sqlair.TX,
	subnetUUID string,
) (bool, error) {
	type countResult struct {
		Count int `db:"count"`
	}

	stmt, err := st.Prepare(`
SELECT COUNT(*) AS &countResult.count
FROM   ip_address AS a
WHERE  a.subnet_uuid = $subnet.uuid`, countResult{}, subnet{})
	if err != nil {
		return false, errors.Capture(err)
	}

	var result countResult
	if err := tx.Query(ctx, stmt, subnet{UUID: subnetUUID}).Get(&result); err != nil {
		return false, errors.Capture(err)
	}
	return result.Count > 0, nil
}

// deleteSubnet removes a subnet and its associations without removing the
// parent provider network, which may be shared with other subnets.
func (st *State) deleteSubnet(ctx context.Context, tx *sqlair.TX, uuid string) error {
	sub := subnet{UUID: uuid}
	deleteProviderSubnetStmt, err := st.Prepare(`
DELETE FROM provider_subnet AS ps
WHERE  ps.subnet_uuid = $subnet.uuid`, sub)
	if err != nil {
		return errors.Capture(err)
	}
	deleteProviderNetworkSubnetStmt, err := st.Prepare(`
DELETE FROM provider_network_subnet AS pns
WHERE  pns.subnet_uuid = $subnet.uuid`, sub)
	if err != nil {
		return errors.Capture(err)
	}
	deleteAvailabilityZoneSubnetStmt, err := st.Prepare(`
DELETE FROM availability_zone_subnet AS azs
WHERE  azs.subnet_uuid = $subnet.uuid`, sub)
	if err != nil {
		return errors.Capture(err)
	}
	deleteSubnetStmt, err := st.Prepare(`
DELETE FROM subnet AS s
WHERE  s.uuid = $subnet.uuid`, sub)
	if err != nil {
		return errors.Capture(err)
	}

	for _, stmt := range []*sqlair.Statement{
		deleteProviderSubnetStmt,
		deleteProviderNetworkSubnetStmt,
		deleteAvailabilityZoneSubnetStmt,
		deleteSubnetStmt,
	} {
		if err := tx.Query(ctx, stmt, sub).Run(); err != nil {
			return errors.Capture(err)
		}
	}
	return nil
}

// NamespaceForWatchSubnet returns the namespace identifier used for
// observing changes to subnets.
func (*State) NamespaceForWatchSubnet() string {
	return "subnet"
}

func (st *State) addSubnet(ctx context.Context, tx *sqlair.TX, subnetInfo network.SubnetInfo) error {
	spaceUUIDValue := subnetInfo.SpaceID
	if subnetInfo.SpaceID == "" {
		spaceUUIDValue = network.AlphaSpaceId
	}

	subnetUUID := subnetInfo.ID.String()

	subnet := subnet{
		UUID:      subnetUUID,
		CIDR:      subnetInfo.CIDR,
		VLANtag:   subnetInfo.VLANTag,
		SpaceUUID: spaceUUIDValue,
	}

	insertSubnetStmt, err := st.Prepare(`
INSERT INTO subnet (*)
VALUES ($subnet.*)`, subnet)
	if err != nil {
		return errors.Capture(err)
	}

	// Add the subnet entity.
	if err := tx.Query(ctx, insertSubnetStmt, subnet).Run(); err != nil {
		return errors.Capture(err)
	}

	// If provider IDs are provided, add them to the appropriate tables.
	if subnetInfo.ProviderId != "" {
		if err := st.addProviderIDForSubnet(ctx, tx, subnetUUID, subnetInfo); err != nil {
			return errors.Errorf("adding subnet %q: %w", subnetUUID, err)
		}
	}

	// If provider network IDs are provided, add them to the appropriate tables.
	// Do this before adding provider
	if subnetInfo.ProviderNetworkId != "" {
		if err := st.addProviderNetworkIDForSubnet(ctx, tx, subnetUUID, subnetInfo); err != nil {
			return errors.Errorf("adding subnet %q: %w", subnetUUID, err)
		}
	}

	return st.addAvailabilityZones(ctx, tx, subnetUUID, subnetInfo)
}

func (st *State) addProviderIDForSubnet(ctx context.Context, tx *sqlair.TX, subnetUUID string, subnetInfo network.SubnetInfo) error {
	providerSub := providerSubnet{
		SubnetUUID: subnetUUID,
		ProviderID: subnetInfo.ProviderId,
	}

	insertSubnetProviderIDStmt, err := st.Prepare(`
INSERT INTO provider_subnet (*)
VALUES ($providerSubnet.*)`, providerSub)
	if err != nil {
		return errors.Capture(err)
	}

	// Add the subnet uuid to the provider ids table.
	if err := tx.Query(ctx, insertSubnetProviderIDStmt, providerSub).Run(); err != nil {
		if internaldatabase.IsErrConstraintPrimaryKey(err) || internaldatabase.IsErrConstraintUnique(err) {
			return errors.Errorf("provider id %q already exists", subnetInfo.ProviderId).Add(coreerrors.AlreadyExists)
		}

		return errors.Errorf("inserting provider id %q: %w", subnetInfo.ProviderId, err)
	}

	return nil
}

func (st *State) addProviderNetworkIDForSubnet(ctx context.Context, tx *sqlair.TX, subnetUUID string, subnetInfo network.SubnetInfo) error {
	providerNet := providerNetwork{
		ProviderNetworkID: subnetInfo.ProviderNetworkId,
	}
	providerNetSub := providerNetworkSubnet{}

	selectProviderNetworkUUIDStmt, err := st.Prepare(`
SELECT uuid AS &providerNetworkSubnet.provider_network_uuid
FROM   provider_network
WHERE  provider_network_id = $providerNetwork.provider_network_id`, providerNet, providerNetSub)
	if err != nil {
		return errors.Capture(err)
	}

	// Check if the provider network already exists. If it does, just insert
	// the mapping between the subnet and the provider network.
	if err := tx.Query(ctx, selectProviderNetworkUUIDStmt, providerNet).Get(&providerNetSub); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("retrieving provider network ID %q: %w", subnetInfo.ProviderNetworkId, err)
	} else if err == nil && providerNetSub.ProviderNetworkUUID != "" {
		return st.addProviderNetworkSubnetForSubnet(ctx, tx, subnetUUID, providerNetSub.ProviderNetworkUUID)
	}

	// If the provider network doesn't exist, insert it.
	pnUUID, err := uuid.NewV7()
	if err != nil {
		return errors.Capture(err)
	}

	insertSubnetProviderNetworkIDStmt, err := st.Prepare(`
INSERT INTO provider_network (*)
VALUES ($providerNetwork.*)`, providerNet)
	if err != nil {
		return errors.Capture(err)
	}

	// Record the new UUID in provider network and the provider network
	// subnet.
	providerNet.ProviderNetworkUUID = pnUUID.String()

	// Add the provider network id and its uuid to the provider_network
	// table.
	if err := tx.Query(ctx, insertSubnetProviderNetworkIDStmt, providerNet).Run(); err != nil {
		return errors.Errorf("inserting provider network id %q: %w", subnetInfo.ProviderNetworkId, err)
	}

	return st.addProviderNetworkSubnetForSubnet(ctx, tx, subnetUUID, providerNet.ProviderNetworkUUID)
}

func (st *State) addProviderNetworkSubnetForSubnet(ctx context.Context, tx *sqlair.TX, subnetUUID, providerNetworkUUID string) error {
	providerNetSub := providerNetworkSubnet{
		SubnetUUID:          subnetUUID,
		ProviderNetworkUUID: providerNetworkUUID,
	}

	insertSubnetProviderNetworkSubnetStmt, err := st.Prepare(`
INSERT INTO provider_network_subnet (*)
VALUES ($providerNetworkSubnet.*)`, providerNetSub)
	if err != nil {
		return errors.Capture(err)
	}

	// Insert the providerNetworkUUID into provider network to subnets mapping
	// table.
	if err := tx.Query(ctx, insertSubnetProviderNetworkSubnetStmt, providerNetSub).Run(); err != nil {
		return errors.Errorf("inserting association between provider network id %q: %w", providerNetSub.ProviderNetworkUUID, err)
	}

	return nil
}

// addAvailabilityZones adds the availability zones of a subnet if they don't exist, and
// update the availability_zone_subnet table with the subnets' id.
func (st *State) addAvailabilityZones(ctx context.Context, tx *sqlair.TX, subnetUUID string, subnet network.SubnetInfo) error {
	az := availabilityZone{}
	azSub := availabilityZoneSubnet{
		SubnetUUID: subnetUUID,
	}
	retrieveAvailabilityZoneStmt, err := st.Prepare(`
SELECT &availabilityZone.uuid
FROM   availability_zone
WHERE  name = $availabilityZone.name`, az)
	if err != nil {
		return errors.Capture(err)
	}
	insertAvailabilityZoneStmt, err := st.Prepare(`
INSERT INTO availability_zone (*)
VALUES ($availabilityZone.*)`, az)
	if err != nil {
		return errors.Capture(err)
	}
	insertAvailabilityZoneSubnetStmt, err := st.Prepare(`
INSERT INTO availability_zone_subnet (*)
VALUES ($availabilityZoneSubnet.*)`, azSub)
	if err != nil {
		return errors.Capture(err)
	}

	for _, zoneName := range subnet.AvailabilityZones {
		az.Name = zoneName
		az.UUID = ""
		// Retrieve the availability zone.
		err := tx.Query(ctx, retrieveAvailabilityZoneStmt, az).Get(&az)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			st.logger.Errorf(ctx, "retrieving availability zone %q for subnet %q, %v", az, subnetUUID, err)
			return errors.Errorf("retrieving availability zone %q for subnet %q: %w", az, subnetUUID, err)
		}

		// If it doesn't exist, add the availability zone.
		if errors.Is(err, sqlair.ErrNoRows) {
			azUUID, err := uuid.NewV7()
			if err != nil {
				return errors.Errorf("generating UUID for availability zone %q for subnet %q: %w", az, subnetUUID, err)
			}
			az.UUID = azUUID.String()
			if err := tx.Query(ctx, insertAvailabilityZoneStmt, az).Run(); err != nil {
				st.logger.Errorf(ctx, "inserting availability zone %q for subnet %q, %v", az, subnetUUID, err)
				return errors.Errorf("inserting availability zone %q for subnet %q: %w", az, subnetUUID, err)
			}
		}
		azSub.AZUUID = az.UUID
		// Add the subnet id along with the availability zone uuid into the
		// availability_zone_subnet mapping table.
		if err := tx.Query(ctx, insertAvailabilityZoneSubnetStmt, azSub).Run(); err != nil {
			st.logger.Errorf(ctx, "inserting availability zone %q association with subnet %q, %v", az, subnetUUID, err)
			return errors.Errorf("inserting availability zone %q association with subnet %q: %w", az, subnetUUID, err)
		}
	}
	return nil
}

// AddSubnet creates a subnet.
func (st *State) AddSubnet(
	ctx context.Context,
	subnet network.SubnetInfo,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	return errors.Capture(
		db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			return st.addSubnet(ctx, tx, subnet)
		}))

}

// GetAllSubnets returns all known subnets in the model.
func (st *State) GetAllSubnets(
	ctx context.Context,
) (network.SubnetInfos, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Append the space uuid condition to the query only if it's passed to the function.
	q := `
SELECT &SubnetRow.*
FROM   v_space_subnet`

	s, err := st.Prepare(q, SubnetRow{})
	if err != nil {
		return nil, errors.Errorf("preparing %q: %w", q, err)
	}

	var rows subnetRows
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(tx.Query(ctx, s).GetAll(&rows))
	}); errors.Is(err, sqlair.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		st.logger.Errorf(ctx, "querying subnets, %v", err)
		return nil, errors.Errorf("querying subnets: %w", err)
	}

	return rows.ToSubnetInfos(), nil
}

// GetSubnet returns the subnet by UUID.
func (st *State) GetSubnet(
	ctx context.Context,
	uuid string,
) (*network.SubnetInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Append the space uuid condition to the query only if it's passed to the function.
	q := `
SELECT &SubnetRow.*
FROM   v_space_subnet
WHERE  subnet_uuid = $M.id;`

	stmt, err := st.Prepare(q, SubnetRow{}, sqlair.M{})
	if err != nil {
		return nil, errors.Errorf("preparing %q: %w", q, err)
	}

	var rows subnetRows
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, sqlair.M{"id": uuid}).GetAll(&rows)
		if err != nil {
			if errors.Is(err, sqlair.ErrNoRows) {
				return networkerrors.SubnetNotFound
			}
			return errors.Errorf("retrieving subnet %q: %w", uuid, err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	return &rows.ToSubnetInfos()[0], nil
}

// GetSubnetsByCIDR returns the subnets by CIDR.
//
// Deprecated: this method should be removed when we re-work the API for moving
// subnets.
func (st *State) GetSubnetsByCIDR(
	ctx context.Context,
	cidrs ...string,
) (network.SubnetInfos, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var resultSubnets subnetRows
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var txnResultSubnets subnetRows

		for _, cidr := range cidrs {
			rows, err := st.getSubnetsByCIDR(ctx, tx, cidr)
			if err != nil {
				return errors.Errorf("retrieving subnets by CIDR %v: %w", cidr, err)
			}
			txnResultSubnets = append(txnResultSubnets, rows...)
		}

		resultSubnets = txnResultSubnets
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	return resultSubnets.ToSubnetInfos(), nil
}

func (st *State) getSubnetsByCIDR(
	ctx context.Context,
	tx *sqlair.TX,
	cidr string,
) (subnetRows, error) {
	row := SubnetRow{CIDR: cidr}
	stmt, err := st.Prepare(`
SELECT &SubnetRow.*
FROM   v_space_subnet
WHERE  subnet_cidr = $SubnetRow.subnet_cidr`, row)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows subnetRows
	if err := tx.Query(ctx, stmt, row).GetAll(&rows); err != nil {
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil, nil
		}
		return nil, errors.Capture(err)
	}
	return rows, nil
}

// getSubnetByProviderID retrieves subnet information for a
// specific provider ID using the provided transaction and context.
func (st *State) getSubnetByProviderID(ctx context.Context, tx *sqlair.TX, id string) (*network.SubnetInfo, error) {

	row := SubnetRow{ProviderID: id}
	stmt, err := st.Prepare(`
SELECT &SubnetRow.*
FROM   v_space_subnet
WHERE  subnet_provider_id = $SubnetRow.subnet_provider_id`, row)
	if err != nil {
		return nil, errors.Capture(err)
	}

	if err := tx.Query(ctx, stmt, row).Get(&row); err != nil {
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil, networkerrors.SubnetNotFound
		}
		return nil, errors.Capture(err)
	}

	return row.ToSubnetInfo(), nil
}

// updateSubnetSpaceID updates the space id of the subnet in the subnet table.
// The subnet passed as an argument should have the UUID and SpaceUUID set to the
// desired values.
func (st *State) updateSubnetSpaceID(
	ctx context.Context,
	tx *sqlair.TX,
	subnet subnet,
) error {
	updateSubnetSpaceIDStmt, err := st.Prepare(`
UPDATE subnet
SET    space_uuid = $subnet.space_uuid
WHERE  uuid = $subnet.uuid;`, subnet)
	if err != nil {
		return errors.Capture(err)
	}

	var outcome sqlair.Outcome

	if err = tx.Query(ctx, updateSubnetSpaceIDStmt, subnet).Get(&outcome); err != nil {
		st.logger.Errorf(ctx, "updating subnet %q space ID %v, %v", subnet.UUID, subnet.SpaceUUID, err)
		return errors.Capture(err)
	}
	affected, err := outcome.Result().RowsAffected()
	if err != nil {
		return errors.Capture(err)
	}
	if affected != 1 {
		return errors.Errorf("subnet %q %w", subnet.UUID, coreerrors.NotFound)
	}

	return nil
}

// UpdateSubnet updates the subnet identified by the passed uuid.
func (st *State) UpdateSubnet(
	ctx context.Context,
	uuid string,
	spaceID network.SpaceUUID,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	subnet := subnet{SpaceUUID: spaceID, UUID: uuid}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return st.updateSubnetSpaceID(ctx, tx, subnet)
	})
}

// DeleteSubnet deletes the subnet identified by the passed uuid.
func (st *State) DeleteSubnet(
	ctx context.Context,
	uuid string,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	sub := subnet{UUID: uuid}
	providerNetSub := providerNetworkSubnet{}

	deleteSubnetStmt, err := st.Prepare(`
DELETE FROM subnet WHERE uuid = $subnet.uuid;`, sub)
	if err != nil {
		return errors.Errorf("preparing delete subnet statement: %w", err)
	}
	selectProviderNetworkStmt, err := st.Prepare(`
SELECT &providerNetworkSubnet.provider_network_uuid
FROM   provider_network_subnet
WHERE  subnet_uuid = $subnet.uuid;`, sub, providerNetSub)
	if err != nil {
		return errors.Errorf("preparing select provider network statement: %w", err)
	}
	deleteProviderNetworkStmt, err := st.Prepare(`
DELETE FROM provider_network WHERE uuid = $providerNetworkSubnet.provider_network_uuid;`, providerNetSub)
	if err != nil {
		return errors.Errorf("preparing delete provider network statement: %w", err)
	}
	deleteProviderNetworkSubnetStmt, err := st.Prepare(`
DELETE FROM provider_network_subnet WHERE subnet_uuid = $subnet.uuid;`, sub)
	if err != nil {
		return errors.Errorf("preparing delete provider network subnet statement: %w", err)
	}
	deleteProviderSubnetStmt, err := st.Prepare(`
DELETE FROM provider_subnet WHERE subnet_uuid = $subnet.uuid;`, sub)
	if err != nil {
		return errors.Errorf("preparing delete provider subnet statement: %w", err)
	}
	deleteAvailabilityZoneSubnetStmt, err := st.Prepare(`
DELETE FROM availability_zone_subnet WHERE subnet_uuid = $subnet.uuid;`, sub)
	if err != nil {
		return errors.Errorf("preparing delete availability zone subnet statement: %w", err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, selectProviderNetworkStmt, sub).Get(&providerNetSub)
		if err != nil {
			st.logger.Errorf(ctx, "retrieving provider network corresponding to subnet %q, %v", uuid, err)
			return errors.Capture(err)
		}

		var outcome sqlair.Outcome
		err = tx.Query(ctx, deleteProviderNetworkSubnetStmt, sub).Get(&outcome)
		if err != nil {
			st.logger.Errorf(ctx, "removing the provider network entry for subnet %q, %v", uuid, err)
			return errors.Capture(err)
		}
		if delProviderNetworkSubnetAffected, err := outcome.Result().RowsAffected(); err != nil {
			return errors.Capture(err)
		} else if delProviderNetworkSubnetAffected != 1 {
			return errors.Errorf("provider network subnets for subnet %s not found", uuid)
		}

		err = tx.Query(ctx, deleteProviderNetworkStmt, providerNetSub).Get(&outcome)
		if err != nil {
			st.logger.Errorf(ctx, "removing the provider network entry %q, %v", providerNetSub.ProviderNetworkUUID, err)
			return errors.Capture(err)
		}
		if delProviderNetworkAffected, err := outcome.Result().RowsAffected(); err != nil {
			return errors.Capture(err)
		} else if delProviderNetworkAffected != 1 {
			return errors.Errorf("provider network for subnet %s not found", uuid)
		}

		if err := tx.Query(ctx, deleteAvailabilityZoneSubnetStmt, sub).Run(); err != nil {
			st.logger.Errorf(ctx, "removing the availability zone entry for subnet %q, %v", uuid, err)
			return errors.Capture(err)
		}

		err = tx.Query(ctx, deleteProviderSubnetStmt, sub).Get(&outcome)
		st.logger.Errorf(ctx, "removing the provider subnet entry for subnet %q, %v", uuid, err)
		if err != nil {
			return errors.Capture(err)
		}
		if delProviderSubnetAffected, err := outcome.Result().RowsAffected(); err != nil {
			return errors.Capture(err)
		} else if delProviderSubnetAffected != 1 {
			return errors.Errorf("provider subnet for subnet %s not found", uuid)
		}

		err = tx.Query(ctx, deleteSubnetStmt, sub).Get(&outcome)
		if err != nil {
			st.logger.Errorf(ctx, "removing subnet %q, %v", uuid, err)
			return errors.Capture(err)
		}
		if delSubnetAffected, err := outcome.Result().RowsAffected(); err != nil {
			return errors.Capture(err)
		} else if delSubnetAffected != 1 {
			return errors.Errorf("subnet %s not found", uuid)
		}

		return nil
	})
}

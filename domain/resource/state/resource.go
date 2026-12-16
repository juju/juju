// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/collections/set"

	"github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	coreresource "github.com/juju/juju/core/resource"
	coreresourcestore "github.com/juju/juju/core/resource/store"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain"
	domainapplication "github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/removal"
	"github.com/juju/juju/domain/resource"
	resourceerrors "github.com/juju/juju/domain/resource/errors"
	domainsequence "github.com/juju/juju/domain/sequence"
	sequencestate "github.com/juju/juju/domain/sequence/state"
	internaldatabase "github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
)

type State struct {
	*domain.StateBase
	clock  clock.Clock
	logger logger.Logger
}

// NewState returns a new state reference.
func NewState(factory database.TxnRunnerFactory, clock clock.Clock, logger logger.Logger) *State {
	return &State{
		StateBase: domain.NewStateBase(factory),
		clock:     clock,
		logger:    logger,
	}
}

// DeleteApplicationResources deletes all resources associated with a given
// application UUID. It checks that resources are not linked to a file store,
// image store, or unit before deletion.
// The method uses several SQL statements to prepare and execute the deletion
// process within a transaction. If related records are found in any store,
// deletion is halted and an error is returned, preventing any deletion which
// can led to inconsistent state due to foreign key constraints.
func (st *State) DeleteApplicationResources(
	ctx context.Context,
	applicationID application.UUID,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to check there is no related resources in resource_file_store.
	noFileStoreStmt, err := st.Prepare(`
SELECT resource_uuid AS &resourceIdentity.uuid 
FROM resource_file_store
WHERE resource_uuid IN ($uuids[:])`, resourceIdentity{}, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to check there is no related resources in resource_image_store.
	noImageStoreStmt, err := st.Prepare(`
SELECT resource_uuid AS &resourceIdentity.uuid 
FROM resource_image_store
WHERE resource_uuid IN ($uuids[:])`, resourceIdentity{}, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to check there is no related resources in unit_resource.
	noUnitResourceStmt, err := st.Prepare(`
SELECT resource_uuid AS &resourceIdentity.uuid 
FROM unit_resource
WHERE resource_uuid IN ($uuids[:])`, resourceIdentity{}, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to delete resources from resource_retrieved_by.
	deleteFromRetrievedByStmt, err := st.Prepare(`
DELETE FROM resource_retrieved_by
WHERE resource_uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to delete resources from application_resource.
	deleteFromApplicationResourceStmt, err := st.Prepare(`
DELETE FROM application_resource
WHERE resource_uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to delete resources from resource.
	deleteFromResourceStmt, err := st.Prepare(`
DELETE FROM resource
WHERE uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		resUUIDs, err := st.getAppResources(ctx, tx, applicationID)
		if err != nil {
			return errors.Errorf("getting application resources: %w", err)
		}

		checkLink := func(message string, stmt *sqlair.Statement) error {
			var resources []resourceIdentity
			err := tx.Query(ctx, stmt, resUUIDs).GetAll(&resources)
			switch {
			case errors.Is(err, sqlair.ErrNoRows): // Happy path
				return nil
			case err != nil:
				return err
			}
			return errors.Errorf("%s: %w", message, resourceerrors.CleanUpStateNotValid)
		}

		// check there are no related resources in resource_file_store.
		if err = checkLink("resource linked to file store data", noFileStoreStmt); err != nil {
			return errors.Capture(err)
		}

		// check there are no related resources in resource_image_store.
		if err = checkLink("resource linked to image store data", noImageStoreStmt); err != nil {
			return errors.Capture(err)
		}

		// check there are no related resources in unit_resource.
		if err = checkLink("resource linked to unit", noUnitResourceStmt); err != nil {
			return errors.Capture(err)
		}

		// delete resources from resource_retrieved_by.
		if err = tx.Query(ctx, deleteFromRetrievedByStmt, resUUIDs).Run(); err != nil {
			return errors.Capture(err)
		}

		// delete resources from application_resource.
		err = st.safeDeleteResourceUUIDs(ctx, tx, deleteFromApplicationResourceStmt, resUUIDs)
		if err != nil {
			return errors.Capture(err)
		}

		// delete resources from resource.
		return st.safeDeleteResourceUUIDs(ctx, tx, deleteFromResourceStmt, resUUIDs)
	})
}

// DeleteUnitResources removes the association of a unit, identified by UUID,
// with any of its' application's resources. It initiates a transaction and
// executes an SQL statement to delete rows from the unit_resource table.
// Returns an error if the operation fails at any point in the process.
func (st *State) DeleteUnitResources(
	ctx context.Context,
	uuid coreunit.UUID,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	unit := unitResource{UnitUUID: uuid.String()}
	stmt, err := st.Prepare(`DELETE FROM unit_resource WHERE unit_uuid = $unitResource.unit_uuid`, unit)
	if err != nil {
		return errors.Capture(err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(tx.Query(ctx, stmt, unit).Run())
	})
}

func (st *State) getAppResources(ctx context.Context, tx *sqlair.TX, appID application.UUID) (uuids, error) {
	id := applicationID{ID: appID}
	var resources []localUUID
	// SQL statement to list all resources for an application.
	listAppResourcesStmt, err := st.Prepare(`
SELECT resource_uuid AS &localUUID.uuid 
FROM application_resource 
WHERE application_uuid = $applicationID.uuid`, id, localUUID{})
	if err != nil {
		return uuids{}, errors.Capture(err)
	}

	err = tx.Query(ctx, listAppResourcesStmt, id).GetAll(&resources)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return uuids{}, errors.Capture(err)
	}

	resUUIDs := make(uuids, 0, len(resources))
	for _, res := range resources {
		resUUIDs = append(resUUIDs, res.UUID)
	}

	return resUUIDs, nil

}

// GetApplicationResourceID returns the ID of the application resource specified
// by natural key of application and resource name. Only resources with state
// available will be returned, not state potential.
func (st *State) GetApplicationResourceID(
	ctx context.Context,
	args resource.GetApplicationResourceIDArgs,
) (coreresource.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	// Define the resource identity based on the provided application UUID and
	// name.
	resource := resourceIdentity{
		ApplicationUUID: args.ApplicationUUID.String(),
		Name:            args.Name,
	}

	// Prepare the SQL statement to retrieve the resource UUID.
	stmt, err := st.Prepare(`
SELECT uuid as &resourceIdentity.uuid 
FROM   v_application_resource
WHERE  name = $resourceIdentity.name 
AND    application_uuid = $resourceIdentity.application_uuid
AND    state = 'available'
`, resource)
	if err != nil {
		return "", errors.Capture(err)
	}

	// Execute the SQL transaction.
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, resource).Get(&resource)
		if errors.Is(err, sqlair.ErrNoRows) {
			return resourceerrors.ResourceNotFound
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	return coreresource.UUID(resource.UUID), nil
}

// GetUnitResourceID returns the ID of the resource selected by a unit for a
// logical resource name.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.UnitNotFound] if the unit does not exist.
//   - [resourceerrors.ResourceNotFound] if the unit has no selected resource
//     with the supplied name.
func (st *State) GetUnitResourceID(
	ctx context.Context,
	unitName, resourceName string,
) (coreresource.UUID, error) {
	type unitResourceResult struct {
		UnitUUID     string         `db:"unit_uuid"`
		ResourceUUID sql.NullString `db:"resource_uuid"`
	}

	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	resourceInput := unitResource{
		CharmResourceName: resourceName,
	}
	unitInput := unitUUIDAndName{Name: unitName}
	var result unitResourceResult
	stmt, err := st.Prepare(`
SELECT u.uuid AS &unitResourceResult.unit_uuid,
       ur.resource_uuid AS &unitResourceResult.resource_uuid
FROM   unit AS u
LEFT JOIN unit_resource AS ur
ON     ur.unit_uuid = u.uuid
AND    ur.charm_resource_name = $unitResource.charm_resource_name
WHERE  u.name = $unitUUIDAndName.name
`, result, resourceInput, unitInput)
	if err != nil {
		return "", errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, stmt, resourceInput, unitInput).Get(&result); errors.Is(err, sqlair.ErrNoRows) {
			return applicationerrors.UnitNotFound
		} else if err != nil {
			return errors.Capture(err)
		}
		if !result.ResourceUUID.Valid {
			return resourceerrors.ResourceNotFound
		}
		return nil
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	return coreresource.UUID(result.ResourceUUID.String), nil
}

// GetResourceUUIDByApplicationAndResourceName returns the ID of the application
// resource specified by natural key of application and resource name. Only
// resources with state available will be returned, not state potential.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationNotFound] is returned if the application is
//     not found.
//   - [resourceerrors.ResourceNotFound] if no resource with name exists for
//     given application.
func (st *State) GetResourceUUIDByApplicationAndResourceName(
	ctx context.Context,
	appName string,
	resName string,
) (coreresource.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	// Define the resource identity based on the provided application UUID and
	// name.
	names := resourceAndAppName{
		ApplicationName: appName,
		ResourceName:    resName,
	}
	uuid := localUUID{}

	// Prepare the SQL statement to retrieve the resource UUID.
	stmt, err := st.Prepare(`
SELECT r.uuid AS &localUUID.uuid
FROM   resource AS r
JOIN   application_resource ar ON r.uuid = ar.resource_uuid
JOIN   application a           ON ar.application_uuid = a.uuid
WHERE  r.charm_resource_name = $resourceAndAppName.resource_name 
AND    a.name = $resourceAndAppName.application_name
AND    r.state_id = 0 -- Only check available resources, not potential.
`, names, uuid)
	if err != nil {
		return "", errors.Capture(err)
	}

	// Execute the SQL transaction.
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, names).Get(&uuid)
		if errors.Is(err, sqlair.ErrNoRows) {
			if exists, err := st.checkApplicationNameExists(ctx, tx, appName); err != nil {
				return errors.Errorf("checking application with name %s exists: %w", appName, err)
			} else if !exists {
				return applicationerrors.ApplicationNotFound
			}
			return resourceerrors.ResourceNotFound
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	return coreresource.UUID(uuid.UUID), nil
}

// ListResources returns the application, unit and repository resources for the
// given application.
func (st *State) ListResources(
	ctx context.Context,
	applicationID application.UUID,
) (coreresource.ApplicationResources, error) {
	potential, available, err := st.listApplicationResources(ctx, applicationID)
	if err != nil {
		return coreresource.ApplicationResources{}, errors.Capture(err)
	}

	unitResources, err := st.listUnitResources(ctx, applicationID)
	if err != nil {
		return coreresource.ApplicationResources{}, errors.Capture(err)
	}

	return coreresource.ApplicationResources{
		Resources:           available,
		RepositoryResources: potential,
		UnitResources:       unitResources,
	}, nil
}

// listApplicationResources gets the potential and available resources linked to
// an application.
func (st *State) listApplicationResources(
	ctx context.Context,
	applicationID application.UUID,
) ([]charmresource.Resource, []coreresource.Resource, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	// Prepare the application UUID to query resources by application.
	appID := resourceIdentity{
		ApplicationUUID: applicationID.String(),
	}

	// Prepare the statement to get resources for the given application.
	getResourcesQuery := `
SELECT &resourceView.*
FROM v_application_resource
WHERE application_uuid = $resourceIdentity.application_uuid`
	getResourcesStmt, err := st.Prepare(getResourcesQuery, appID, resourceView{})
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	var (
		potential []charmresource.Resource
		available []coreresource.Resource
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) (err error) {
		var (
			txnPotential []charmresource.Resource
			txnAvailable []coreresource.Resource
		)

		// Resources found linked to the application.
		var resources []resourceView

		// Query to get all resources for the given application.
		err = tx.Query(ctx, getResourcesStmt, appID).GetAll(&resources)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil // nothing found
		}
		if err != nil {
			return errors.Capture(err)
		}

		// Process each resource linked to the application and verify state.
		for _, res := range resources {

			if res.State == resource.StatePotential.String() {
				if res.Revision == nil {
					// Discard nil revision, those are placeholders
					continue
				}
				// Convert to charm resource.
				charmRes, err := res.toCharmResource()
				if err != nil {
					return errors.Capture(err)
				}
				// Add potential resource.
				txnPotential = append(txnPotential, charmRes)
				continue
			}

			r, err := res.toResource()
			if err != nil {
				return errors.Capture(err)
			}
			// Add available resource.
			txnAvailable = append(txnAvailable, r)
		}

		potential = txnPotential
		available = txnAvailable
		return nil
	})
	return potential, available, errors.Capture(err)
}

// listUnitResources gets all resources associated with the units of an
// application.
func (st *State) listUnitResources(
	ctx context.Context,
	applicationID application.UUID,
) ([]coreresource.UnitResources, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	// Prepare the application UUID to query resources by application.
	appID := resourceIdentity{
		ApplicationUUID: applicationID.String(),
	}

	// Prepare the statement to get units related to a resource.
	getApplicationUnitsStmt, err := st.Prepare(`
		SELECT &unitUUIDAndName.*
		FROM unit
		WHERE application_uuid = $resourceIdentity.application_uuid
			`, appID, unitUUIDAndName{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Prepare the statement to get resources linked to a unit
	getResourcesStmt, err := st.Prepare(`
		SELECT &resourceView.*
		FROM v_unit_resource
		WHERE unit_uuid = $unitUUIDAndName.uuid`, resourceView{}, unitUUIDAndName{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var unitResources []coreresource.UnitResources
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) (err error) {
		var txnUnitResources []coreresource.UnitResources

		// Units linked to the application.
		var units []unitUUIDAndName

		// Query to get all units for the given application.
		err = tx.Query(ctx, getApplicationUnitsStmt, appID).GetAll(&units)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil // nothing found
		}
		if err != nil {
			return errors.Capture(err)
		}

		// Process each unit linked to the application and get its resources.
		for _, unit := range units {
			var resourceViews []resourceView

			err = tx.Query(ctx, getResourcesStmt, unit).GetAll(&resourceViews)
			if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
				return errors.Errorf("get resources for unit %q: %w", unit.Name, err)
			}
			var resources []coreresource.Resource
			for _, res := range resourceViews {
				r, err := res.toResource()
				if err != nil {
					return errors.Errorf("transform resource %q for unit %q: %w", res.Name, unit.Name, err)
				}
				resources = append(resources, r)
			}
			txnUnitResources = append(txnUnitResources, coreresource.UnitResources{
				Name:      coreunit.Name(unit.Name),
				Resources: resources,
			})
		}

		unitResources = txnUnitResources
		return nil
	})

	return unitResources, errors.Capture(err)
}

// GetResourcesByApplicationUUID returns the list of resource for the given
// application.
// Returns an error if the operation fails at any point in the process.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationNotFound] if the application UUID is not an
//     existing one.
//
// If the application exists but doesn't have any resources, no error are
// returned, the result just contains an empty list.
func (st *State) GetResourcesByApplicationUUID(
	ctx context.Context,
	applicationID application.UUID,
) ([]coreresource.Resource, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Prepare the application UUID to query resources by application.
	appID := resourceIdentity{
		ApplicationUUID: applicationID.String(),
	}

	// Prepare the statement to get resources for the given application.
	getResourcesQuery := `
SELECT &resourceView.*
FROM v_application_resource
WHERE application_uuid = $resourceIdentity.application_uuid
AND state = 'available'`
	getResourcesStmt, err := st.Prepare(getResourcesQuery, appID, resourceView{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var resources []resourceView
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// Query to get all resources for the given application.
		err = tx.Query(ctx, getResourcesStmt, appID).GetAll(&resources)
		if errors.Is(err, sqlair.ErrNoRows) {
			if exists, err := st.checkApplicationUUIDExists(ctx, tx, applicationID); err != nil {
				return errors.Errorf("checking if application with id %q exists: %w", applicationID, err)
			} else if !exists {
				return errors.Errorf("no application with id %q: %w", applicationID, applicationerrors.ApplicationNotFound)
			}
			return nil // nothing found
		}
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})

	// Convert each resourceView to a resource
	var result []coreresource.Resource
	for _, res := range resources {
		r, err := res.toResource()
		if err != nil {
			return nil, errors.Capture(err)
		}
		// Add each resource.
		result = append(result, r)
	}

	return result, errors.Capture(err)
}

// GetResource returns the identified resource linked to an application.
//
//   - [resourceerrors.ResourceNotFound] if no resource is found or its
//     application is not found.
func (st *State) GetResource(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (coreresource.Resource, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}
	resourceParam := resourceIdentity{
		UUID: resourceUUID.String(),
	}
	resourceOutput := resourceView{}

	stmt, err := st.Prepare(`
SELECT &resourceView.*
FROM v_application_resource
WHERE uuid = $resourceIdentity.uuid`,
		resourceParam, resourceOutput)
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, resourceParam).Get(&resourceOutput)
		if errors.Is(err, sqlair.ErrNoRows) {
			return resourceerrors.ResourceNotFound
		}

		return errors.Capture(err)
	})
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	return resourceOutput.toResource()
}

// GetResourceWithoutApplication returns the identified resource without
// requiring it to be linked to an application. The application name will
// be included if available.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if no resource is found.
func (st *State) GetResourceWithoutApplication(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (coreresource.Resource, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}
	resourceParam := resourceIdentity{
		UUID: resourceUUID.String(),
	}
	resourceOutput := resourceView{}

	stmt, err := st.Prepare(`
WITH resource_application (resource_uuid, application_name) AS (
    SELECT ar.resource_uuid, a.name
    FROM   application_resource AS ar
    JOIN   application AS a ON a.uuid = ar.application_uuid
    UNION
    SELECT ur.resource_uuid, a.name
    FROM   unit_resource AS ur
    JOIN   unit AS u ON u.uuid = ur.unit_uuid
    JOIN   application AS a ON a.uuid = u.application_uuid
)
SELECT ( r.uuid, r.name, r.created_at, r.revision, r.origin_type,
    r.state, r.retrieved_by, r.path, r.description, r.kind_name,
    r.size, r.sha384) AS (&resourceView.*),
    ra.application_name AS &resourceView.application_name
FROM   v_resource AS r
LEFT JOIN resource_application AS ra ON ra.resource_uuid = r.uuid
WHERE  r.uuid = $resourceIdentity.uuid
`,
		resourceParam, resourceOutput)
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, resourceParam).Get(&resourceOutput)
		if errors.Is(err, sqlair.ErrNoRows) {
			return resourceerrors.ResourceNotFound
		}

		return errors.Capture(err)
	})
	if err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	return resourceOutput.toResource()
}

// RecordStoredResource records a stored resource along with who retrieved it.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.StoredResourceNotFound] if the stored resource at the
//     storageID cannot be found.
//   - [resourceerrors.StoredResourceAlreadyExists] if there is already a blob
//     associated with this resource UUID.
func (st *State) RecordStoredResource(
	ctx context.Context,
	args resource.RecordStoredResourceArgs,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		switch args.ResourceType {
		case charmresource.TypeFile:
			err = st.recordStoredFileResource(ctx, tx, args.ResourceUUID, args.StorageID, args.Size, args.SHA384)
			if err != nil {
				return errors.Errorf("inserting stored file resource information: %w", err)
			}
		case charmresource.TypeContainerImage:
			err = st.recordStoredImageResource(ctx, tx, args.ResourceUUID, args.StorageID, args.Size, args.SHA384)
			if err != nil {
				return errors.Errorf("inserting stored container image resource information: %w", err)
			}
		default:
			return errors.Errorf("unknown resource type: %q", args.ResourceType.String())
		}

		if args.RetrievedBy != "" {
			err := st.upsertRetrievedBy(ctx, tx, args.ResourceUUID, args.RetrievedBy, args.RetrievedByType)
			if err != nil {
				return errors.Errorf("inserting retrieval by for resource %s: %w", args.ResourceUUID, err)
			}
		}

		if args.IncrementCharmModifiedVersion {
			err := st.incrementCharmModifiedVersion(ctx, tx, args.ResourceUUID.String())
			if err != nil {
				return errors.Errorf("incrementing charm modified version for application of resource %s: %w", args.ResourceUUID, err)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

// GetResourceStorageKey returns the key used to retrieve the resource's
// content from its resource store.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.StoredResourceNotFound] if the resource has no stored
//     content.
func (st *State) GetResourceStorageKey(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	type storageKey struct {
		ResourceUUID string `db:"resource_uuid"`
		Value        string `db:"storage_key"`
	}
	input := storageKey{ResourceUUID: resourceUUID.String()}
	// Object-store blobs may have multiple path aliases. Prefer the stable path
	// owned by this resource when it is present.
	stmt, err := st.Prepare(`
WITH storage_keys AS (
    SELECT osmp.path AS storage_key
    FROM   resource_file_store AS rfs
    JOIN   object_store_metadata_path AS osmp
    ON     osmp.metadata_uuid = rfs.store_uuid
    WHERE  rfs.resource_uuid = $storageKey.resource_uuid
    UNION ALL
    SELECT ris.store_storage_key AS storage_key
    FROM   resource_image_store AS ris
    WHERE  ris.resource_uuid = $storageKey.resource_uuid
)
SELECT storage_key AS &storageKey.storage_key
FROM   storage_keys
ORDER BY storage_key = $storageKey.resource_uuid DESC
LIMIT  1
`, input)
	if err != nil {
		return "", errors.Capture(err)
	}

	var result storageKey
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, input).Get(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			return resourceerrors.StoredResourceNotFound
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	return result.Value, nil
}

// recordStoredFileResource checks that the storage ID corresponds to stored
// object store metadata and then records that the resource is stored at the
// provided storage ID.
//
// If recording a stored file for a resource that already has a file associated
// with it [resourceerrors.StoredResourceAlreadyExists] is returned.
func (st *State) recordStoredFileResource(
	ctx context.Context,
	tx *sqlair.TX,
	resourceUUID coreresource.UUID,
	storageID coreresourcestore.ID,
	size int64,
	sha384 string,
) error {
	// Get the object store UUID of the stored resource blob.
	uuid, err := storageID.ObjectStoreUUID()
	if err != nil {
		return errors.Errorf("cannot get object store UUID: %w", err)
	}

	// Check the resource blob is stored in the object store.
	storedResource := storedFileResource{
		ResourceUUID:    resourceUUID.String(),
		ObjectStoreUUID: uuid.String(),
		Size:            size,
		SHA384:          sha384,
	}
	checkObjectStoreMetadataStmt, err := st.Prepare(`
SELECT uuid AS &storedFileResource.store_uuid
FROM   object_store_metadata
WHERE  uuid = $storedFileResource.store_uuid
`, storedResource)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, checkObjectStoreMetadataStmt, storedResource).Get(&storedResource)
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("checking object store for resource %s: %w", resourceUUID, resourceerrors.StoredResourceNotFound)
	} else if err != nil {
		return errors.Errorf("checking object store for resource %s: %w", resourceUUID, err)
	}

	// Check if there is already a stored file for this resource.
	var existingStoredResource storedFileResource
	checkResourceFileStoreStmt, err := st.Prepare(`
SELECT &storedFileResource.*
FROM   resource_file_store
WHERE  resource_uuid = $storedFileResource.resource_uuid
`, existingStoredResource)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, checkResourceFileStoreStmt, storedResource).Get(&existingStoredResource)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("checking if resource %s already stored: %w", resourceUUID, err)
	} else if err == nil {
		if existingStoredResource == storedResource {
			// If the resource we are storing is the same as the one in the
			// database, do not return an error.
			return nil
		}
		return resourceerrors.StoredResourceAlreadyExists
	}

	// Record where the resource is stored.
	insertStoredResourceStmt, err := st.Prepare(`
INSERT INTO resource_file_store (*)
VALUES      ($storedFileResource.*)
`, storedResource)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStoredResourceStmt, storedResource).Run()
	if err != nil {
		return errors.Errorf("resource %s: %w", resourceUUID, err)
	}

	return nil
}

// recordStoredImageResource checks that the storage ID corresponds to stored
// container image store metadata and then records that the resource is stored
// at the provided storage ID.
//
// If recording a stored file for a resource that already has a file associated
// with it [resourceerrors.StoredResourceAlreadyExists] is returned.
func (st *State) recordStoredImageResource(
	ctx context.Context,
	tx *sqlair.TX,
	resourceUUID coreresource.UUID,
	storageID coreresourcestore.ID,
	size int64,
	hash string,
) error {
	// Get the container image metadata storage key.
	storageKey, err := storageID.ContainerImageMetadataStoreID()
	if err != nil {
		return errors.Errorf("cannot get container image metadata id: %w", err)
	}

	// Check the resource is stored in the container image metadata store.
	storedResource := storedContainerImageResource{
		ResourceUUID: resourceUUID.String(),
		StorageKey:   storageKey,
		Size:         size,
		Hash:         hash,
	}
	checkContainerImageStoreStmt, err := st.Prepare(`
SELECT storage_key AS &storedContainerImageResource.store_storage_key
FROM   resource_container_image_metadata_store
WHERE  storage_key = $storedContainerImageResource.store_storage_key
`, storedResource)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, checkContainerImageStoreStmt, storedResource).Get(&storedResource)
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("checking container image metadata store for resource %s: %w", resourceUUID, resourceerrors.StoredResourceNotFound)
	} else if err != nil {
		return errors.Errorf("checking container image metadata store for resource %s: %w", resourceUUID, err)
	}

	// Check if there is already a stored container image for this resource.
	var existingStoredResource storedContainerImageResource
	checkResourceImageStoreStmt, err := st.Prepare(`
SELECT &storedContainerImageResource.*
FROM   resource_image_store
WHERE  resource_uuid = $storedContainerImageResource.resource_uuid
`, existingStoredResource)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, checkResourceImageStoreStmt, storedResource).Get(&existingStoredResource)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("checking if resource %s already stored: %w", resourceUUID, err)
	} else if err == nil {
		if existingStoredResource == storedResource {
			// If the resource we are storing is the same as the one in the
			// database, do not return an error.
			return nil
		}
		return resourceerrors.StoredResourceAlreadyExists
	}

	// Record where the resource is stored.
	insertStoredResourceStmt, err := st.Prepare(`
INSERT INTO resource_image_store (*)
VALUES ($storedContainerImageResource.*)
`, storedResource)
	if err != nil {
		return errors.Capture(err)
	}

	var outcome sqlair.Outcome
	err = tx.Query(ctx, insertStoredResourceStmt, storedResource).Get(&outcome)
	if err != nil {
		return errors.Errorf("resource %s: %w", resourceUUID, err)
	}

	return nil
}

// upsertRetrievedBy updates the retrieved by table to record who retrieved the
// currently stored resource in the retrieved_by table, and if not, adds the
// given retrieved by name and type. If there is already a "retrieved by" value
// set for the resource, it is replaced.
func (st *State) upsertRetrievedBy(
	ctx context.Context,
	tx *sqlair.TX,
	resourceUUID coreresource.UUID,
	retrievedBy string,
	retrievedByType coreresource.RetrievedByType,
) error {
	// Upsert retrieved by.
	type setRetrievedBy struct {
		ResourceUUID    string `db:"resource_uuid"`
		RetrievedByType string `db:"retrieved_by_type"`
		Name            string `db:"name"`
	}
	retrievedByParam := setRetrievedBy{
		ResourceUUID:    resourceUUID.String(),
		Name:            retrievedBy,
		RetrievedByType: retrievedByType.String(),
	}
	insertRetrievedByStmt, err := st.Prepare(`
INSERT INTO resource_retrieved_by (resource_uuid, retrieved_by_type_id, name)
SELECT      $setRetrievedBy.resource_uuid, rrbt.id, $setRetrievedBy.name
FROM        resource_retrieved_by_type rrbt
WHERE       rrbt.name = $setRetrievedBy.retrieved_by_type
ON CONFLICT(resource_uuid) DO UPDATE SET retrieved_by_type_id=excluded.retrieved_by_type_id, name=excluded.name
`, retrievedByParam)
	if err != nil {
		return errors.Capture(err)
	}

	var outcome sqlair.Outcome
	err = tx.Query(ctx, insertRetrievedByStmt, retrievedByParam).Get(&outcome)
	if err != nil {
		return errors.Capture(err)
	}

	rows, err := outcome.Result().RowsAffected()
	if err != nil {
		return errors.Capture(err)
	} else if rows != 1 {
		return errors.Errorf("updating charm modified version: expected 1 row affected, got %d", rows)
	}

	return nil
}

// incrementCharmModifiedVersion increments the charm modified version on the
// application associated with a resource.
func (st *State) incrementCharmModifiedVersion(ctx context.Context, tx *sqlair.TX, resourceUUID string) error {
	resID := resourceIdentity{UUID: resourceUUID}
	getApplicationUUIDsStmt, err := st.Prepare(`
SELECT &applicationUUID.*
FROM   application_resource
WHERE  resource_uuid = $resourceIdentity.uuid
	`, applicationUUID{}, resID)
	if err != nil {
		return errors.Capture(err)
	}

	updateCharmModifiedVersionStmt, err := st.Prepare(`
UPDATE application
SET    charm_modified_version = $charmModifiedVersion.charm_modified_version
WHERE  uuid = $applicationUUID.application_uuid
`, charmModifiedVersion{}, applicationUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	var appUUID applicationUUID
	err = tx.Query(ctx, getApplicationUUIDsStmt, resID).Get(&appUUID)
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("no application found for resource %q: %w", resID, applicationerrors.ApplicationNotFound)
	} else if err != nil {
		return errors.Errorf("updating charm modified version: %w", err)
	}

	charmModifiedVersionNamespace := domainsequence.MakePrefixNamespace(
		domainapplication.ApplicationCharmSequenceNamespace, appUUID.UUID,
	)
	nextCharmModifiedVersion, err := sequencestate.NextValue(ctx, st, tx, charmModifiedVersionNamespace)
	if err != nil {
		return errors.Errorf("getting next charm modified version for application %q: %w", appUUID.UUID, err)
	}
	err = tx.Query(
		ctx, updateCharmModifiedVersionStmt, charmModifiedVersion{Version: nextCharmModifiedVersion}, appUUID,
	).Run()
	if err != nil {
		return errors.Errorf("updating charm modified version: %w", err)
	}

	return nil
}

// SetUnitResource links a unit and a resource. If the unit is already linked to
// a resource with the same name, the link is updated to the supplied resource.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.UnitNotFound] if the unit id doesn't belong to an
//     existing unit.
//   - [resourceerrors.ResourceNotFound] if the resource id doesn't belong
//     to an existing resource.
func (st *State) SetUnitResource(
	ctx context.Context,
	resourceUUID coreresource.UUID,
	unitUUID coreunit.UUID,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	// Prepare statement to check if the unit/resource link is already there.
	unitResourceInput := unitResource{
		ResourceUUID: resourceUUID.String(),
		UnitUUID:     unitUUID.String(),
		AddedAt:      st.clock.Now().UTC(),
	}
	checkUnitResourceStmt, err := st.Prepare(`
SELECT &unitResource.*
FROM   unit_resource 
WHERE  unit_resource.resource_uuid = $unitResource.resource_uuid 
AND    unit_resource.unit_uuid = $unitResource.unit_uuid`, unitResourceInput)
	if err != nil {
		return errors.Capture(err)
	}

	// Prepare statement to check that the resource exists and retrieve its
	// name.
	checkResourceExistsStmt, err := st.Prepare(`
SELECT uuid AS &unitResource.resource_uuid,
       charm_resource_name AS &unitResource.charm_resource_name
FROM   resource
WHERE  uuid = $unitResource.resource_uuid
`, unitResourceInput)
	if err != nil {
		return errors.Capture(err)
	}

	// Prepare statement to check that UnitUUID is valid UUID.
	checkValidUnitStmt, err := st.Prepare(`
SELECT uuid AS &unitResource.unit_uuid 
FROM   unit 
WHERE  uuid = $unitResource.unit_uuid`, unitResourceInput)
	if err != nil {
		return errors.Capture(err)
	}

	// Prepare statement to insert or replace a unit's resource by logical name.
	insertUnitResourceQuery := `
INSERT INTO unit_resource (resource_uuid, unit_uuid, charm_resource_name, added_at)
VALUES ($unitResource.resource_uuid,
        $unitResource.unit_uuid,
        $unitResource.charm_resource_name,
        $unitResource.added_at)
ON CONFLICT(unit_uuid, charm_resource_name) DO UPDATE SET
    resource_uuid = excluded.resource_uuid,
    added_at = excluded.added_at`
	insertUnitResourceStmt, err := st.Prepare(insertUnitResourceQuery, unitResourceInput)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// Check unit resource is not already inserted.
		err := tx.Query(ctx, checkUnitResourceStmt, unitResourceInput).Get(&unitResourceInput)
		if err == nil {
			// If the unit to resource link is already there, return.
			return nil
		} else if !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Capture(err)
		}

		// Check resource exists.
		err = tx.Query(ctx, checkResourceExistsStmt, unitResourceInput).Get(&unitResourceInput)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("resource %s: %w", resourceUUID, resourceerrors.ResourceNotFound)
		} else if err != nil {
			return errors.Capture(err)
		}

		// Check unit exists.
		err = tx.Query(ctx, checkValidUnitStmt, unitResourceInput).Get(&unitResourceInput)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("unit %s: %w", unitUUID, applicationerrors.UnitNotFound)
		} else if err != nil {
			return errors.Capture(err)
		}

		// Update unit resource table.
		err = tx.Query(ctx, insertUnitResourceStmt, unitResourceInput).Run()
		return errors.Capture(err)
	})

	return err
}

// SetRepositoryResources records the latest "potential" resources from the
// charm repository. A changed revision or charm creates a replacement resource;
// only last-polled time is updated in place. If the resource doesn't exist, a
// log is generated.
// Updates are last-write-wins and must be supplied in polling order.
//
// Immutable replacements leave historical resource rows behind. The resource
// pruner must remove rows with no application, pending-application, or unit
// link, together with blob links referenced only by those rows.
//
// "Potential" resources should be created at the creation of the application
// for repository charm, with undefined `revision` and `last_polled` fields.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationNotFound] if the application UUID doesn't belong
//     to a valid application.
func (st *State) SetRepositoryResources(
	ctx context.Context,
	config resource.StateSetRepositoryResourcesArgs,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	// Prepare statement to check that the application exists.
	appNameAndID := applicationNameAndID{
		ApplicationID: config.ApplicationUUID,
	}
	getAppNameQuery := `
SELECT name as &applicationNameAndID.name 
FROM application 
WHERE uuid = $applicationNameAndID.uuid
`
	getAppNameStmt, err := st.Prepare(getAppNameQuery, appNameAndID)
	if err != nil {
		return errors.Capture(err)
	}

	type resourceNames []string
	// Prepare statement to get the impacted potential resources.
	type potentialResource struct {
		UUID      string          `db:"uuid"`
		Name      string          `db:"name"`
		CharmUUID string          `db:"charm_uuid"`
		Revision  sql.Null[int64] `db:"revision"`
	}
	fetchResIdentity := resourceIdentity{ApplicationUUID: config.ApplicationUUID.String()}
	fetchUUIDsQuery := `
SELECT r.uuid AS &potentialResource.uuid,
       r.charm_resource_name AS &potentialResource.name,
       r.charm_uuid AS &potentialResource.charm_uuid,
       r.revision AS &potentialResource.revision
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
JOIN   resource_state AS rs ON rs.id = r.state_id
WHERE  ar.application_uuid = $resourceIdentity.application_uuid
AND    rs.name = 'potential'
AND    r.charm_resource_name IN ($resourceNames[:])
`
	fetchUUIDsStmt, err := st.Prepare(fetchUUIDsQuery, fetchResIdentity, resourceNames{}, potentialResource{})
	if err != nil {
		return errors.Capture(err)
	}

	type replacePotentialResource struct {
		OldUUID    string    `db:"old_uuid"`
		NewUUID    string    `db:"new_uuid"`
		CharmUUID  string    `db:"charm_uuid"`
		Revision   int       `db:"revision"`
		CreatedAt  time.Time `db:"created_at"`
		LastPolled time.Time `db:"last_polled"`
	}
	updateLastPolledQuery := `
UPDATE resource
SET    last_polled = $replacePotentialResource.last_polled
WHERE  uuid = $replacePotentialResource.old_uuid
`
	updateLastPolledStmt, err := st.Prepare(updateLastPolledQuery, replacePotentialResource{})
	if err != nil {
		return errors.Capture(err)
	}
	insertReplacementStmt, err := st.Prepare(`
INSERT INTO resource (
    uuid, charm_uuid, charm_resource_name, revision, origin_type_id,
    state_id, created_at, last_polled
)
SELECT $replacePotentialResource.new_uuid,
       $replacePotentialResource.charm_uuid,
       r.charm_resource_name,
       $replacePotentialResource.revision,
       r.origin_type_id,
       r.state_id,
       $replacePotentialResource.created_at,
       $replacePotentialResource.last_polled
FROM   resource AS r
WHERE  r.uuid = $replacePotentialResource.old_uuid
`, replacePotentialResource{})
	if err != nil {
		return errors.Capture(err)
	}
	replaceApplicationResourceStmt, err := st.Prepare(`
UPDATE application_resource
SET    resource_uuid = $replacePotentialResource.new_uuid
WHERE  application_uuid = $resourceIdentity.application_uuid
AND    resource_uuid = $replacePotentialResource.old_uuid
`, replacePotentialResource{}, resourceIdentity{})
	if err != nil {
		return errors.Capture(err)
	}

	revisionByName := make(map[string]int, len(config.Info))
	names := make([]string, 0, len(config.Info))
	for _, info := range config.Info {
		names = append(names, info.Name)
		revisionByName[info.Name] = info.Revision
	}
	var potentialResources []potentialResource
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// Check application exists.
		err := tx.Query(ctx, getAppNameStmt, appNameAndID).Get(&appNameAndID)
		if errors.Is(err, sqlair.ErrNoRows) {
			return applicationerrors.ApplicationNotFound
		}
		if err != nil {
			return errors.Capture(err)
		}

		// Fetch resources UUID.
		err = tx.Query(ctx, fetchUUIDsStmt, resourceNames(names), fetchResIdentity).GetAll(&potentialResources)
		if !errors.Is(err, sqlair.ErrNoRows) && err != nil {
			return errors.Capture(err)
		}

		if len(potentialResources) != len(names) {
			foundResources := set.NewStrings()
			for _, res := range potentialResources {
				foundResources.Add(res.Name)
			}
			st.logger.Errorf(ctx, "Resource not found for application %s (%s), missing: %s",
				appNameAndID.Name, config.ApplicationUUID, set.NewStrings(names...).Difference(foundResources).Values())
		}

		for _, res := range potentialResources {
			revision := revisionByName[res.Name]
			replacement := replacePotentialResource{
				OldUUID:    res.UUID,
				CharmUUID:  config.CharmID.String(),
				Revision:   revision,
				CreatedAt:  st.clock.Now().UTC(),
				LastPolled: config.LastPolled,
			}
			if res.CharmUUID == replacement.CharmUUID &&
				res.Revision.Valid && res.Revision.V == int64(revision) {
				err := tx.Query(ctx, updateLastPolledStmt, replacement).Run()
				if err != nil {
					return errors.Capture(err)
				}
				continue
			}

			replacementUUID, ok := config.ReplacementUUIDs[res.Name]
			if !ok {
				return errors.Errorf("replacement UUID not supplied for resource %q", res.Name)
			}
			replacement.NewUUID = replacementUUID
			if err := tx.Query(ctx, insertReplacementStmt, replacement).Run(); err != nil {
				return errors.Errorf("inserting replacement resource %q: %w", res.Name, err)
			}
			err := tx.Query(ctx, replaceApplicationResourceStmt, replacement, fetchResIdentity).Run()
			if err != nil {
				return errors.Errorf("selecting replacement resource %q: %w", res.Name, err)
			}
			removalJobUUID, ok := config.RemovalJobUUIDs[res.Name]
			if !ok {
				return errors.Errorf("removal job UUID not supplied for resource %q", res.Name)
			}
			if err := st.scheduleResourceRemoval(ctx, tx, removalJobUUID, res.UUID); err != nil {
				return errors.Errorf("scheduling removal of replaced resource %q: %w", res.Name, err)
			}
		}
		return nil
	})
	return errors.Capture(err)
}

// AddResourcesBeforeApplication stages the resource revisions to use before an
// application is created or its charm is changed. The charm and resource
// metadata must exist.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.CharmResourceNotFound] if the charm or charm resource
//     do not exist.
func (st *State) AddResourcesBeforeApplication(
	ctx context.Context,
	args resource.AddResourcesBeforeApplicationArgs,
) ([]coreresource.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Prepare SQL statement to insert the resource.
	insertStmt, err := st.Prepare(`
INSERT INTO resource (uuid, charm_uuid, charm_resource_name, revision, 
       origin_type_id, state_id, created_at)
SELECT $addPendingResource.uuid,
       $addPendingResource.charm_uuid,
       $addPendingResource.charm_resource_name,
       $addPendingResource.revision,
       rot.id,
       rs.id,
       $addPendingResource.created_at
FROM   resource_origin_type rot,
       resource_state rs
WHERE  rot.name = $addPendingResource.origin_type_name
AND    rs.name = $addPendingResource.state_name`, addPendingResource{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Prepare SQL statement to link resource with application name.
	linkStmt, err := st.Prepare(`
INSERT INTO pending_application_resource (application_name, resource_uuid)
VALUES ($linkResourceApplication.*)`, linkResourceApplication{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var resourceUUIDs []coreresource.UUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		charmUUID, err := st.getCharmUUID(ctx, tx, args.CharmLocator)
		if err != nil {
			return err
		}

		var resources []addPendingResource
		resources, resourceUUIDs, err = st.buildResourcesToAdd(charmUUID, args.ResourceDetails)
		if err != nil {
			return err
		}

		// Insert resources
		for _, res := range resources {
			// Insert the resource.
			err = tx.Query(ctx, insertStmt, res).Run()
			if internaldatabase.IsErrConstraintForeignKey(err) {
				return errors.New("charm or charm resource does not exist").Add(resourceerrors.CharmResourceNotFound)
			} else if err != nil {
				return errors.Errorf("inserting resource %q: %w", res.Name, err)
			}

			// Link the resource to the application name.
			if err = tx.Query(ctx, linkStmt, linkResourceApplication{
				ResourceUUID:    res.UUID,
				ApplicationName: args.ApplicationName,
			}).Run(); err != nil {
				return errors.Errorf(
					"linking resource %q to application %q: %w",
					res.Name, args.ApplicationName, err)
			}
		}
		return nil
	})
	return resourceUUIDs, errors.Capture(err)
}

// getCharmUUID returns the charm UUID based on the charmLocator.
func (st *State) getCharmUUID(ctx context.Context, tx *sqlair.TX, locator charm.CharmLocator) (string, error) {
	// charmLocator is used to get the UUID of a charm.
	type charmLocator struct {
		ReferenceName string `db:"reference_name"`
		Revision      int    `db:"revision"`
		Source        string `db:"source"`
	}
	charmLoc := charmLocator{
		ReferenceName: locator.Name,
		Revision:      locator.Revision,
		Source:        string(locator.Source),
	}
	var charmUUID localUUID

	locatorQuery := `
SELECT     v.uuid AS &localUUID.*
FROM       charm AS v
LEFT JOIN  charm_source AS cs ON v.source_id = cs.id
WHERE      v.reference_name = $charmLocator.reference_name
AND        v.revision = $charmLocator.revision
AND        cs.name = $charmLocator.source;
	`
	locatorStmt, err := st.Prepare(locatorQuery, localUUID{}, charmLocator{})
	if err != nil {
		return "", errors.Errorf("preparing query: %w", err)
	}

	if err := tx.Query(ctx, locatorStmt, &charmLoc).Get(&charmUUID); err != nil {
		if errors.Is(err, sqlair.ErrNoRows) {
			return "", resourceerrors.CharmResourceNotFound
		}
		return "", errors.Errorf("getting charm ID: %w", err)
	}

	return charmUUID.UUID, nil
}

// buildResourcesToAdd creates resources to add based on provided app and charm
// resources.
// Returns a slice of addPendingResource, a slice of the created resource
// UUIDs, and an error if any issues occur during creation.
func (st *State) buildResourcesToAdd(
	charmUUID string,
	appResources []resource.AddResourceDetails,
) ([]addPendingResource, []coreresource.UUID, error) {
	resources := make([]addPendingResource, len(appResources))
	result := make([]coreresource.UUID, len(appResources))
	now := st.clock.Now().UTC()
	for i, r := range appResources {
		uuid, err := coreresource.NewUUID()
		if err != nil {
			return nil, nil, errors.Capture(err)
		}
		result[i] = uuid
		resources[i] = addPendingResource{
			UUID:      uuid.String(),
			CharmUUID: charmUUID,
			Name:      r.Name,
			Revision:  r.Revision,
			Origin:    r.Origin.String(),
			State:     coreresource.StateAvailable.String(),
			CreatedAt: now,
		}
	}
	return resources, result, nil
}

// UpdateUploadResource creates and selects an immutable replacement resource
// with an upload origin. The previous resource and its stored content are
// retained for units which may still be using them.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] is returned if the resource cannot be
//     found.
func (st *State) UpdateUploadResource(
	ctx context.Context,
	args resource.StateUpdateUploadResourceArgs,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		resourceToUpdate, err := st.getResourceCharmDataForUpdate(ctx, tx, args.ResourceUUID)
		if err != nil {
			return errors.Errorf("getting resource with uuid: %w", err)
		}

		res := addResource{
			UUID:      args.NewResourceUUID,
			CharmUUID: resourceToUpdate.CharmUUID,
			Name:      resourceToUpdate.Name,
			Origin:    charmresource.OriginUpload.String(),
			State:     resource.StateAvailable.String(),
			CreatedAt: st.clock.Now().UTC(),
		}
		err = st.addResource(ctx, tx, res)
		if err != nil {
			return errors.Errorf("inserting new resource record: %w", err)
		}

		err = st.replaceResourceInApplicationResource(ctx, tx, args.ResourceUUID, args.NewResourceUUID)
		if err != nil {
			return errors.Errorf("updating application resource: %w", err)
		}
		if err := st.scheduleResourceRemoval(ctx, tx, args.RemovalJobUUID, args.ResourceUUID); err != nil {
			return errors.Errorf("scheduling removal of replaced resource: %w", err)
		}

		return nil
	})
	return errors.Capture(err)
}

func (st *State) scheduleResourceRemoval(
	ctx context.Context,
	tx *sqlair.TX,
	jobUUID string,
	resourceUUID string,
) error {
	if jobUUID == "" {
		return errors.Errorf("removal job UUID not supplied for resource %q", resourceUUID)
	}
	job := resourceRemovalJob{
		UUID:          jobUUID,
		ResourceUUID:  resourceUUID,
		ScheduledFor:  st.clock.Now().UTC(),
		RemovalTypeID: uint64(removal.ResourceJob),
	}
	stmt, err := st.Prepare(`
INSERT INTO removal (uuid, removal_type_id, entity_uuid, scheduled_for)
VALUES ($resourceRemovalJob.uuid,
        $resourceRemovalJob.removal_type_id,
        $resourceRemovalJob.resource_uuid,
        $resourceRemovalJob.scheduled_for)
`, job)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(tx.Query(ctx, stmt, job).Run())
}

// getResourceCharmDataForUpdate returns a resourceCharmData for the given
// UUID if it's of state available.
func (st *State) getResourceCharmDataForUpdate(
	ctx context.Context,
	tx *sqlair.TX,
	uuid string,
) (resourceCharmData, error) {

	type availableResource struct {
		UUID  string `db:"uuid"`
		State string `db:"state_name"`
	}
	input := availableResource{
		UUID:  uuid,
		State: resource.StateAvailable.String(),
	}
	var output resourceCharmData
	stmt, err := st.Prepare(`
SELECT (a.charm_uuid, r.charm_resource_name) AS (&resourceCharmData.*)
FROM   resource AS r
JOIN   resource_state AS rs ON r.state_id = rs.id
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
JOIN   application AS a ON a.uuid = ar.application_uuid
WHERE  r.uuid = $availableResource.uuid
AND    rs.name = $availableResource.state_name
`, output, input)
	if err != nil {
		return resourceCharmData{}, errors.Capture(err)
	}

	err = tx.Query(ctx, stmt, input).Get(&output)
	if errors.Is(err, sqlair.ErrNoRows) {
		return resourceCharmData{}, resourceerrors.ResourceNotFound
	} else if err != nil {
		return resourceCharmData{}, errors.Capture(err)
	}

	return output, nil
}

// addResource inserts a resource in the resource table.
func (st *State) addResource(
	ctx context.Context,
	tx *sqlair.TX,
	res addResource,
) error {
	// Insert the new resource.
	insertStmt, err := st.Prepare(`
INSERT INTO resource (uuid, charm_uuid, charm_resource_name, revision, 
       origin_type_id, state_id, created_at)
SELECT $addResource.uuid,
       $addResource.charm_uuid,
       $addResource.charm_resource_name,
       $addResource.revision,
       rot.id,
       rs.id,
       $addResource.created_at
FROM   resource_origin_type rot,
       resource_state rs
WHERE  rot.name = $addResource.origin_type_name
AND    rs.name = $addResource.state_name`, res)
	if err != nil {
		return errors.Capture(err)
	}
	err = tx.Query(ctx, insertStmt, res).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

// replaceResourceInApplicationResource replaces the old resource uuid
// with the new where the old is used.
func (st *State) replaceResourceInApplicationResource(
	ctx context.Context,
	tx *sqlair.TX,
	oldUUID string,
	newUUID string,
) error {
	type update struct {
		OldUUID string `db:"old_uuid"`
		NewUUID string `db:"new_uuid"`
	}
	args := update{
		OldUUID: oldUUID,
		NewUUID: newUUID,
	}
	updateApplicationResourceStmt, err := st.Prepare(`
UPDATE application_resource
SET    resource_uuid = $update.new_uuid
WHERE  resource_uuid = $update.old_uuid
`, args)
	if err != nil {
		return errors.Capture(err)
	}

	var outcome sqlair.Outcome
	err = tx.Query(ctx, updateApplicationResourceStmt, args).Get(&outcome)
	if err != nil {
		return errors.Errorf("updating application resource: %w", err)
	}

	rows, err := outcome.Result().RowsAffected()
	if err != nil {
		return errors.Capture(err)
	} else if rows != 1 {
		return errors.Errorf("updating application resource: expected 1 row changed, got %d", rows)
	}

	return nil
}

// DeleteResourcesAddedBeforeApplication removes all resources for the
// given resource UUIDs. These resource UUIDs must have been returned
// by AddResourcesBeforeApplication.
func (st *State) DeleteResourcesAddedBeforeApplication(ctx context.Context, resources []coreresource.UUID) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	resUUIDs := make(uuids, 0, len(resources))
	for _, res := range resources {
		resUUIDs = append(resUUIDs, res.String())
	}

	// SQL statement to delete resources from pending_application_resource.
	deleteFromPendingApplicationResourceStmt, err := st.Prepare(`
DELETE FROM pending_application_resource
WHERE resource_uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	// SQL statement to delete resources from resource.
	deleteFromResourceStmt, err := st.Prepare(`
DELETE FROM resource
WHERE uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := st.safeDeleteResourceUUIDs(ctx, tx, deleteFromPendingApplicationResourceStmt, resUUIDs); err != nil {
			return errors.Capture(err)
		}
		return st.safeDeleteResourceUUIDs(ctx, tx, deleteFromResourceStmt, resUUIDs)
	})
	return errors.Capture(err)
}

func (st *State) safeDeleteResourceUUIDs(ctx context.Context, tx *sqlair.TX, stmt *sqlair.Statement, resUUIDs uuids) error {
	var outcome sqlair.Outcome
	err := tx.Query(ctx, stmt, resUUIDs).Get(&outcome)
	if err != nil {
		return errors.Capture(err)
	}
	num, err := outcome.Result().RowsAffected()
	if err != nil {
		return errors.Capture(err)
	}
	if num != int64(len(resUUIDs)) {
		return errors.Errorf("expected %d rows to be deleted, got %d", len(resUUIDs), num)
	}
	return nil
}

// DeleteUnattachedPendingResources deletes resources staged for the given
// application name that have no application_resource link. When resourceNames
// is not empty only resources with those charm resource names are considered.
//
// For each candidate it deletes the pending link, the resource_retrieved_by
// row, the resource_file_store and resource_image_store links, and the
// candidate's own object store path aliases. Object store or container image
// metadata is deleted only when no remaining path alias, resource or charm
// references it, so metadata shared with another owner is retained. The
// resource rows are deleted last. A call with no candidate is a no-op.
func (st *State) DeleteUnattachedPendingResources(
	ctx context.Context,
	applicationName string,
	resourceNames []string,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	appName := resourceAndAppName{ApplicationName: applicationName}

	// Candidates are pending resources that are not attached to an
	// application. The pending and application link tables are independent,
	// so a resource could have both rows; the anti join makes the attachment
	// win, which keeps an attached resource after an unknown create result.
	candidateQuery := `
WITH unattached AS (
    SELECT par.resource_uuid AS resource_uuid
    FROM   pending_application_resource AS par
    LEFT JOIN application_resource AS ar
    ON     ar.resource_uuid = par.resource_uuid
    WHERE  par.application_name = $resourceAndAppName.application_name
    AND    ar.resource_uuid IS NULL
)
SELECT u.resource_uuid AS &pendingResourceStore.resource_uuid,
       rfs.store_uuid AS &pendingResourceStore.store_uuid,
       ris.store_storage_key AS &pendingResourceStore.storage_key
FROM   unattached AS u
LEFT JOIN resource_file_store AS rfs
ON     rfs.resource_uuid = u.resource_uuid
LEFT JOIN resource_image_store AS ris
ON     ris.resource_uuid = u.resource_uuid
`
	candidateStmt, err := st.Prepare(candidateQuery, appName, pendingResourceStore{})
	if err != nil {
		return errors.Capture(err)
	}

	filteredCandidateQuery := `
WITH unattached AS (
    SELECT par.resource_uuid AS resource_uuid,
           r.charm_resource_name AS resource_name
    FROM   pending_application_resource AS par
    JOIN   resource AS r ON r.uuid = par.resource_uuid
    LEFT JOIN application_resource AS ar
    ON     ar.resource_uuid = par.resource_uuid
    WHERE  par.application_name = $resourceAndAppName.application_name
    AND    ar.resource_uuid IS NULL
)
SELECT u.resource_uuid AS &pendingResourceStore.resource_uuid,
       rfs.store_uuid AS &pendingResourceStore.store_uuid,
       ris.store_storage_key AS &pendingResourceStore.storage_key
FROM   unattached AS u
LEFT JOIN resource_file_store AS rfs
ON     rfs.resource_uuid = u.resource_uuid
LEFT JOIN resource_image_store AS ris
ON     ris.resource_uuid = u.resource_uuid
WHERE  u.resource_name IN ($stringSet[:])
`
	filteredCandidateStmt, err := st.Prepare(filteredCandidateQuery,
		appName, pendingResourceStore{}, stringSet{})
	if err != nil {
		return errors.Capture(err)
	}

	deleteStmts := make([]*sqlair.Statement, 0, 4)
	for _, query := range []string{
		`DELETE FROM pending_application_resource WHERE resource_uuid IN ($uuids[:])`,
		`DELETE FROM resource_retrieved_by WHERE resource_uuid IN ($uuids[:])`,
		`DELETE FROM resource_file_store WHERE resource_uuid IN ($uuids[:])`,
		`DELETE FROM resource_image_store WHERE resource_uuid IN ($uuids[:])`,
	} {
		stmt, err := st.Prepare(query, uuids{})
		if err != nil {
			return errors.Capture(err)
		}
		deleteStmts = append(deleteStmts, stmt)
	}

	// StoreResource uploads a file resource under its resource uuid, so an
	// upload that never reached resource_file_store is still discoverable
	// through its path alias.
	pathMetadataStmt, err := st.Prepare(`
SELECT osmp.metadata_uuid AS &localUUID.uuid
FROM   object_store_metadata_path AS osmp
WHERE  osmp.path IN ($uuids[:])
`, uuids{}, localUUID{})
	if err != nil {
		return errors.Capture(err)
	}

	// Only the candidate's own path aliases are removed; a metadata entry
	// shared with another owner keeps that owner's paths.
	deleteCandidatePathStmt, err := st.Prepare(`
DELETE FROM object_store_metadata_path
WHERE  path IN ($uuids[:])
`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	deleteResourceStmt, err := st.Prepare(`
DELETE FROM resource
WHERE  uuid IN ($uuids[:])`, uuids{})
	if err != nil {
		return errors.Capture(err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var candidates []pendingResourceStore
		var err error
		if len(resourceNames) == 0 {
			err = tx.Query(ctx, candidateStmt, appName).GetAll(&candidates)
		} else {
			err = tx.Query(ctx, filteredCandidateStmt, appName, stringSet(resourceNames)).GetAll(&candidates)
		}
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting unattached pending resources: %w", err)
		}
		if len(candidates) == 0 {
			return nil
		}

		resUUIDs := make(uuids, 0, len(candidates))
		storeUUIDs := make([]string, 0, len(candidates))
		storageKeys := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			resUUIDs = append(resUUIDs, candidate.ResourceUUID)
			if candidate.StoreUUID.Valid {
				storeUUIDs = append(storeUUIDs, candidate.StoreUUID.V)
			}
			if candidate.StorageKey.Valid {
				storageKeys = append(storageKeys, candidate.StorageKey.V)
			}
		}

		// Remove the links before the reference checks so this operation does
		// not keep its own metadata alive.
		if err := st.safeDeleteResourceUUIDs(ctx, tx, deleteStmts[0], resUUIDs); err != nil {
			return errors.Capture(err)
		}
		for _, stmt := range deleteStmts[1:] {
			if err := tx.Query(ctx, stmt, resUUIDs).Run(); err != nil {
				return errors.Errorf("deleting resource store links: %w", err)
			}
		}

		// A blob written before RecordStoredResource failed is only reachable
		// through its path, which is the resource uuid. Remove the candidate's
		// own path aliases before the metadata checks, so the checks see only
		// the paths and links of other owners.
		var pathMetadata []localUUID
		if err := tx.Query(ctx, pathMetadataStmt, resUUIDs).GetAll(&pathMetadata); err != nil &&
			!errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting object store paths for resources: %w", err)
		}
		if err := tx.Query(ctx, deleteCandidatePathStmt, resUUIDs).Run(); err != nil {
			return errors.Errorf("deleting object store paths for resources: %w", err)
		}
		for _, metadata := range pathMetadata {
			storeUUIDs = append(storeUUIDs, metadata.UUID)
		}

		for _, storeUUID := range set.NewStrings(storeUUIDs...).SortedValues() {
			if err := st.deleteObjectStoreMetadataIfUnused(ctx, tx, storeUUID); err != nil {
				return errors.Capture(err)
			}
		}
		for _, storageKey := range set.NewStrings(storageKeys...).SortedValues() {
			if err := st.deleteContainerImageMetadataIfUnused(ctx, tx, storageKey); err != nil {
				return errors.Capture(err)
			}
		}

		return st.safeDeleteResourceUUIDs(ctx, tx, deleteResourceStmt, resUUIDs)
	})
}

// deleteObjectStoreMetadataIfUnused deletes an object store metadata entry and
// its placement rows when no remaining path alias, file resource, charm or
// agent binary refers to the entry. The caller must have removed the
// candidate's own path aliases first, so a remaining path alias belongs to
// another owner and retains the entry. A referenced entry is retained.
func (st *State) deleteObjectStoreMetadataIfUnused(
	ctx context.Context,
	tx *sqlair.TX,
	storeUUID string,
) error {
	ident := localUUID{UUID: storeUUID}
	pathAliasesStmt, err := st.Prepare(`
SELECT COUNT(*) AS &referenceCount.count
FROM   object_store_metadata_path
WHERE  metadata_uuid = $localUUID.uuid
`, ident, referenceCount{})
	if err != nil {
		return errors.Capture(err)
	}
	resourceRefsStmt, err := st.Prepare(`
SELECT COUNT(*) AS &referenceCount.count
FROM   resource_file_store
WHERE  store_uuid = $localUUID.uuid
`, ident, referenceCount{})
	if err != nil {
		return errors.Capture(err)
	}
	charmRefsStmt, err := st.Prepare(`
SELECT COUNT(*) AS &referenceCount.count
FROM   charm
WHERE  object_store_uuid = $localUUID.uuid
`, ident, referenceCount{})
	if err != nil {
		return errors.Capture(err)
	}
	agentBinaryRefsStmt, err := st.Prepare(`
SELECT COUNT(*) AS &referenceCount.count
FROM   agent_binary_store
WHERE  object_store_uuid = $localUUID.uuid
`, ident, referenceCount{})
	if err != nil {
		return errors.Capture(err)
	}

	var refs referenceCount
	if err := tx.Query(ctx, pathAliasesStmt, ident).Get(&refs); err != nil {
		return errors.Errorf("counting path aliases for object store metadata %q: %w", storeUUID, err)
	}
	if refs.Count == 0 {
		if err := tx.Query(ctx, resourceRefsStmt, ident).Get(&refs); err != nil {
			return errors.Errorf("counting resource references to object store metadata %q: %w", storeUUID, err)
		}
	}
	if refs.Count == 0 {
		if err := tx.Query(ctx, charmRefsStmt, ident).Get(&refs); err != nil {
			return errors.Errorf("counting charm references to object store metadata %q: %w", storeUUID, err)
		}
	}
	if refs.Count == 0 {
		if err := tx.Query(ctx, agentBinaryRefsStmt, ident).Get(&refs); err != nil {
			return errors.Errorf("counting agent binary references to object store metadata %q: %w", storeUUID, err)
		}
	}
	if refs.Count > 0 {
		st.logger.Debugf(ctx,
			"object store metadata %q is still referenced %d time(s), not deleting",
			storeUUID, refs.Count)
		return nil
	}

	for _, query := range []string{
		`DELETE FROM object_store_placement WHERE uuid = $localUUID.uuid`,
		`DELETE FROM object_store_metadata WHERE uuid = $localUUID.uuid`,
	} {
		stmt, err := st.Prepare(query, ident)
		if err != nil {
			return errors.Capture(err)
		}
		if err := tx.Query(ctx, stmt, ident).Run(); err != nil {
			return errors.Errorf("deleting object store metadata %q: %w", storeUUID, err)
		}
	}
	return nil
}

// deleteContainerImageMetadataIfUnused deletes container image metadata that no
// resource refers to.
func (st *State) deleteContainerImageMetadataIfUnused(
	ctx context.Context,
	tx *sqlair.TX,
	storageKey string,
) error {
	key := containerImageStorageKey{StorageKey: storageKey}
	stmt, err := st.Prepare(`
DELETE FROM resource_container_image_metadata_store
WHERE  storage_key = $containerImageStorageKey.storage_key
AND    NOT EXISTS (
    SELECT 1
    FROM   resource_image_store AS ris
    WHERE  ris.store_storage_key = $containerImageStorageKey.storage_key
)
`, key)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(tx.Query(ctx, stmt, key).Run())
}

// ImportResources sets resources imported in migration. It first builds all the
// resources to insert from the arguments, then inserts them at the end so as to
// wait as long as possible before turning into a write transaction.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if the resource metadata cannot be
//     found on the charm.
//   - [applicationerrors.ApplicationNotFound] if the application name of an
//     application resource cannot be found in the database.
//   - [resourceerrors.UnitNotFound] if the unit name of a unit resource cannot
//     be found in the database.
func (st *State) ImportResources(ctx context.Context, args resource.ImportResourcesArgs) error {
	if len(args) == 0 {
		return nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		typeIDs, err := st.getTypeIDs(ctx, tx)
		if err != nil {
			return errors.Errorf("getting type IDs from database: %w", err)
		}

		resourcesToSet := &resourcesToSet{}
		for _, arg := range args {
			toSet, err := st.getResourcesToSetForApplication(ctx, tx, typeIDs, arg)
			if err != nil {
				return errors.Errorf("setting resources for application %s: %w", arg.ApplicationName, err)
			}
			resourcesToSet.append(toSet)
		}

		err = st.insertResources(ctx, tx, resourcesToSet)
		if err != nil {
			return errors.Errorf("inserting resources: %w", err)
		}

		return nil
	})
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

// typeIDs holds metadata about the IDs used in the database for certain types.
type typeIDs struct {
	// originToID maps the names of resource origins to the integer used to
	// represent them in the database.
	originToID map[string]int
	// stateAvailableID is the ID of the available state in the database.
	stateAvailableID int
	// statePotential is the ID of the potential state in the database.
	statePotentialID int
}

// getTypeIDs fetches the metadata about the IDs for certain types.
func (st *State) getTypeIDs(ctx context.Context, tx *sqlair.TX) (typeIDs, error) {
	origins, err := st.getOriginIDs(ctx, tx)
	if err != nil {
		return typeIDs{}, errors.Errorf("getting origin ids: %w", err)
	}

	states, err := st.getStateIDs(ctx, tx)
	if err != nil {
		return typeIDs{}, errors.Errorf("getting state ids: %w", err)
	}

	stateAvailableID, ok := states[resource.StateAvailable]
	if !ok {
		return typeIDs{}, errors.Errorf("state %s not found in database", resource.StateAvailable)
	}

	statePotentialID, ok := states[resource.StatePotential]
	if !ok {
		return typeIDs{}, errors.Errorf("state %s not found in database", resource.StatePotential)
	}

	ids := typeIDs{
		originToID:       origins,
		stateAvailableID: stateAvailableID,
		statePotentialID: statePotentialID,
	}
	return ids, nil
}

// resourcesToSet holds the resource structures to insert into the database.
// This allows all resources to be inserted in one go at the end of a
// transaction.
type resourcesToSet struct {
	resources                      []setResource
	applicationResources           []applicationResource
	unitResources                  []unitResource
	kubernetesApplicationResources []kubernetesApplicationResource
}

// append appends all slices in the another resourcesToSet struct to this one.
func (toSet *resourcesToSet) append(otherToSet resourcesToSet) {
	toSet.resources = append(
		toSet.resources, otherToSet.resources...,
	)
	toSet.applicationResources = append(
		toSet.applicationResources, otherToSet.applicationResources...,
	)
	toSet.unitResources = append(
		toSet.unitResources, otherToSet.unitResources...,
	)
	toSet.kubernetesApplicationResources = append(
		toSet.kubernetesApplicationResources, otherToSet.kubernetesApplicationResources...,
	)
}

// getResourcesToSetForApplication gets all the resources to set for a
// particular application from the arguments, and checks that their charm
// resources exist.
func (st *State) getResourcesToSetForApplication(
	ctx context.Context,
	tx *sqlair.TX,
	typeIDs typeIDs,
	args resource.ImportResourcesArg,
) (toSet resourcesToSet, err error) {
	appID, charmID, err := st.getApplicationAndCharmUUID(ctx, tx, args.ApplicationName)
	if err != nil {
		return toSet, errors.Errorf("getting ID for application %q: %w", args.ApplicationName, err)
	}

	// Get resources to set.
	toSet, resourceNameToUUID, err := st.getResourcesToSet(
		ctx, tx, typeIDs, charmID, appID, args.Resources,
	)
	if err != nil {
		return toSet, errors.Capture(err)
	}

	// If the charm is not local, add a repository resource placeholders and
	// link them to the application. The placeholders are filled in by the charm
	// revision update worker which populates them with potential resource
	// upgrades. The charm revision update worker does not do anything for local charms, so these are not needed.
	if isLocal, err := st.isLocalCharm(ctx, tx, charmID); err != nil {
		return toSet, errors.Errorf("checking if charm %s is local: %w", charmID, err)
	} else if !isLocal {
		repoResources, repoAppResources, err := st.getPotentialResourcePlaceholdersToSet(typeIDs, charmID, appID, args.Resources)
		if err != nil {
			return toSet, errors.Capture(err)
		}
		// Append the repository resources to the regular resources.
		toSet.resources = append(toSet.resources, repoResources...)
		toSet.applicationResources = append(toSet.applicationResources, repoAppResources...)
	}

	// Get unit resources to set.
	unitResourcesToSet, resourcesToSet, err := st.getUnitResourcesToSet(
		ctx, tx, typeIDs, charmID, args.UnitResources, resourceNameToUUID,
	)
	if err != nil {
		return toSet, errors.Errorf("getting unit resources for application %q: %w", args.ApplicationName, err)
	}
	toSet.unitResources = append(toSet.unitResources, unitResourcesToSet...)
	toSet.resources = append(toSet.resources, resourcesToSet...)

	return toSet, nil
}

// getResourcesToSet gets the resources, application resource, and kubernetes
// resources to set for the given arguments, checking that the charm resources
// exist for each one.
func (st *State) getResourcesToSet(
	ctx context.Context,
	tx *sqlair.TX,
	typeIDs typeIDs,
	charmID corecharm.ID,
	appID application.UUID,
	resources []resource.ImportResourceInfo,
) (resourcesToSet, map[string]uuidOriginAndRevision, error) {
	var toSet resourcesToSet
	resourceNameToInfo := make(map[string]uuidOriginAndRevision)
	for _, res := range resources {
		// Check that the charm resource exists and get its kind before we
		// attempt to set it.
		kind, err := st.getCharmResourceKind(ctx, tx, charmID, res.Name)
		if err != nil {
			return toSet, nil, errors.Errorf("checking resource %s exists on charm: %w", res.Name, err)
		}

		// Add resource to set.
		resourceToSet, resourceUUID, err := st.getResourceToSet(typeIDs, charmID, res)
		if err != nil {
			return toSet, nil, errors.Capture(err)
		}
		toSet.resources = append(toSet.resources, resourceToSet)
		resourceNameToInfo[res.Name] = uuidOriginAndRevision{
			UUID:     resourceUUID,
			Origin:   res.Origin,
			Revision: res.Revision,
		}

		// Add application resource to set.
		toSet.applicationResources = append(toSet.applicationResources, applicationResource{
			ResourceUUID:    resourceUUID.String(),
			ApplicationUUID: appID.String(),
		})

		if kind != charmresource.TypeContainerImage {
			continue
		}
		// Add kubernetes application resource for container image resources.
		// Assume that the application is already using the container image.
		toSet.kubernetesApplicationResources = append(toSet.kubernetesApplicationResources, kubernetesApplicationResource{
			ResourceUUID: resourceUUID.String(),
			AddedAt:      res.Timestamp,
		})
	}
	return toSet, resourceNameToInfo, nil
}

func (st *State) getResourceToSet(typeIDs typeIDs, charmID corecharm.ID, res resource.ImportResourceInfo) (setResource, coreresource.UUID, error) {
	originID, ok := typeIDs.originToID[res.Origin.String()]
	if !ok {
		return setResource{}, "", errors.Errorf("origin %s not found in database: %w",
			res.Origin, resourceerrors.OriginNotValid)
	}
	resourceUUID, err := coreresource.NewUUID()
	if err != nil {
		return setResource{}, "", errors.Capture(err)
	}
	var revision *int
	if res.Revision >= 0 {
		revision = &res.Revision
	}
	createdAt := res.Timestamp
	if createdAt.IsZero() {
		createdAt = st.clock.Now()
	}
	return setResource{
		UUID:         resourceUUID.String(),
		CharmUUID:    charmID.String(),
		Name:         res.Name,
		Revision:     revision,
		OriginTypeId: originID,
		StateID:      typeIDs.stateAvailableID,
		CreatedAt:    createdAt.UTC(),
	}, resourceUUID, nil
}

// getPotentialResourcePlaceholdersToSet returns a repository resource
// placeholder to set in the resources table. The resource will have state
// potential but will only act as a placeholder to be updated in the future, it
// does not contain revision data.
func (st *State) getPotentialResourcePlaceholdersToSet(
	typeIDs typeIDs,
	charmID corecharm.ID,
	appID application.UUID,
	resources []resource.ImportResourceInfo,
) ([]setResource, []applicationResource, error) {
	// All repository resources have origin store.
	storeOriginID, ok := typeIDs.originToID[charmresource.OriginStore.String()]
	if !ok {
		return nil, nil, errors.Errorf("origin %s not found in database",
			charmresource.OriginStore)
	}
	var (
		repoResourcesToSet    []setResource
		repoAppResourcesToSet []applicationResource
	)
	for _, res := range resources {
		resourceUUID, err := coreresource.NewUUID()
		if err != nil {
			return nil, nil, errors.Capture(err)
		}
		repoResourcesToSet = append(repoResourcesToSet, setResource{
			UUID:         resourceUUID.String(),
			CharmUUID:    charmID.String(),
			Name:         res.Name,
			Revision:     nil,
			OriginTypeId: storeOriginID,
			StateID:      typeIDs.statePotentialID,
		})
		repoAppResourcesToSet = append(repoAppResourcesToSet, applicationResource{
			ResourceUUID:    resourceUUID.String(),
			ApplicationUUID: appID.String(),
		})
	}
	return repoResourcesToSet, repoAppResourcesToSet, nil
}

// getUnitResourcesToSet gets the unit resources to set for the given arguments,
// checking that the unit exists for each unit resources.
// If a unit resource references a revision and origin that is not already in
// the resources to set, then add them in.
func (st *State) getUnitResourcesToSet(
	ctx context.Context,
	tx *sqlair.TX,
	typeIDs typeIDs,
	charmID corecharm.ID,
	unitResources []resource.ImportUnitResourceInfo,
	resourceNameToInfos map[string]uuidOriginAndRevision,
) ([]unitResource, []setResource, error) {
	var unitResourcesToSet []unitResource
	var resourcesToSet []setResource
	resourcesSetForUnit := make(map[string][]uuidOriginAndRevision)
	for _, unitRes := range unitResources {
		unitUUID, err := st.getUnitUUID(ctx, tx, unitRes.UnitName)
		if err != nil {
			return nil, nil, errors.Errorf("getting uuid of unit %q: %w", unitRes.UnitName, err)
		}

		// Get the info about the resource being set for this unit resource.
		resInfo, ok := resourceNameToInfos[unitRes.Name]
		if !ok {
			return nil, nil, errors.Errorf("unit resource for unknown resource: %q", unitRes.Name)
		}

		// Check if the resource being set for this name has a matching origin
		// and revision. If it does not, add another resourceToSet with the
		// correct origin and revision.
		resourceUUID, ok := getUUIDAlreadySet(resInfo, resourcesSetForUnit[unitRes.Name], unitRes.Origin, unitRes.Revision)
		if !ok {
			res, resUUID, err := st.getResourceToSet(typeIDs, charmID, unitRes.ImportResourceInfo)
			if err != nil {
				return nil, nil, errors.Capture(err)
			}
			resourcesToSet = append(resourcesToSet, res)
			resourcesSetForUnit[unitRes.Name] = append(resourcesSetForUnit[unitRes.Name], uuidOriginAndRevision{
				UUID:     resUUID,
				Origin:   unitRes.Origin,
				Revision: unitRes.Revision,
			})
			resourceUUID = resUUID
		}

		unitResourcesToSet = append(unitResourcesToSet, unitResource{
			ResourceUUID:      resourceUUID.String(),
			UnitUUID:          unitUUID.String(),
			CharmResourceName: unitRes.Name,
			AddedAt:           unitRes.Timestamp,
		})
	}
	return unitResourcesToSet, resourcesToSet, nil
}

func getUUIDAlreadySet(resourceSet uuidOriginAndRevision, resourcesSetForUnit []uuidOriginAndRevision, origin charmresource.Origin, revision int) (coreresource.UUID, bool) {
	if resourceSet.Revision == revision && resourceSet.Origin == origin {
		return resourceSet.UUID, true
	}
	for _, info := range resourcesSetForUnit {
		if origin == info.Origin && revision == info.Revision {
			return info.UUID, true
		}
	}
	return "", false
}

// insertResources inserts resources, application resources, kubernetes
// resources and unit resources using bulk inserts.
func (st *State) insertResources(
	ctx context.Context,
	tx *sqlair.TX,
	toSet *resourcesToSet,
) error {
	// Bulk insert the resources.
	if len(toSet.resources) > 0 {
		insertStmt, err := st.Prepare(`
INSERT INTO resource (*) VALUES ($setResource.*)
`, setResource{})
		if err != nil {
			return errors.Capture(err)
		}
		err = tx.Query(ctx, insertStmt, toSet.resources).Run()
		if err != nil {
			return errors.Errorf("inserting resources: %w", err)
		}
	}

	// Bulk insert the application-resource links.
	if len(toSet.applicationResources) > 0 {
		insertApplicationResourceStmt, err := st.Prepare(`
INSERT INTO application_resource (*) VALUES ($applicationResource.*)
`, applicationResource{})
		if err != nil {
			return errors.Capture(err)
		}
		err = tx.Query(ctx, insertApplicationResourceStmt, toSet.applicationResources).Run()
		if err != nil {
			return errors.Errorf("linking resources to applications: %w", err)
		}
	}

	// Bulk insert the unit-resource links.
	if len(toSet.unitResources) > 0 {
		insertUnitResourceStmt, err := st.Prepare(`
INSERT INTO unit_resource (*) VALUES ($unitResource.*)
`, unitResource{})
		if err != nil {
			return errors.Capture(err)
		}
		err = tx.Query(ctx, insertUnitResourceStmt, toSet.unitResources).Run()
		if err != nil {
			return errors.Errorf("linking resources to units: %w", err)
		}
	}

	return nil
}

// isLocalCharm returns true if the charm uuid belongs to a local charm.
func (st *State) isLocalCharm(
	ctx context.Context,
	tx *sqlair.TX,
	charmID corecharm.ID,
) (bool, error) {
	uuid := charmUUID{
		UUID: charmID.String(),
	}
	getCharmSourceStmt, err := st.Prepare(`
SELECT c.uuid AS &charmUUID.uuid
FROM   charm c
JOIN   charm_source cs ON c.source_id = cs.id
WHERE  uuid = $charmUUID.uuid
AND    cs.name = 'local'
`, uuid)
	if err != nil {
		return false, errors.Capture(err)
	}

	err = tx.Query(ctx, getCharmSourceStmt, uuid).Get(&uuid)
	if errors.Is(err, sqlair.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}

	return true, nil
}

// getCharmResourceKind fetches the kind of charm resource and returns
// [resourceerrors.ResourceNotFound] if it cannot be found.
func (st *State) getCharmResourceKind(
	ctx context.Context,
	tx *sqlair.TX,
	charmID corecharm.ID,
	resourceName string,
) (charmresource.Type, error) {
	charmRes := charmResource{
		CharmUUID:    charmID.String(),
		ResourceName: resourceName,
	}
	checkCharmResourceExistsStmt, err := st.Prepare(`
SELECT &charmResource.kind
FROM   v_charm_resource
WHERE  name       = $charmResource.name
AND    charm_uuid = $charmResource.charm_uuid
`, charmRes)
	if err != nil {
		return 0, errors.Capture(err)
	}

	err = tx.Query(ctx, checkCharmResourceExistsStmt, charmRes).Get(&charmRes)
	if errors.Is(err, sqlair.ErrNoRows) {
		return 0, resourceerrors.ResourceNotFound
	} else if err != nil {
		return 0, errors.Capture(err)
	}

	kind, err := charmresource.ParseType(charmRes.Kind)
	if err != nil {
		return 0, errors.Errorf("parsing resource type %q: %w", charmRes.Kind, err)
	}
	return kind, nil
}

// ListAllModelResources returns the application resources to export for all
// applications in the model. Only available resources are returned since they
// are the only ones with an associated blob to transfer; the full resource
// metadata (including unit resources) is migrated with the model database.
func (st *State) ListAllModelResources(ctx context.Context) ([]coreresource.Resource, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	getResourcesStmt, err := st.Prepare(`
SELECT &resourceView.*
FROM v_application_resource
WHERE state = 'available'
ORDER BY application_name, name`, resourceView{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var resourceViews []resourceView
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, getResourcesStmt).GetAll(&resourceViews)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil // nothing found
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}

	resources := make([]coreresource.Resource, 0, len(resourceViews))
	for _, res := range resourceViews {
		r, err := res.toResource()
		if err != nil {
			return nil, errors.Capture(err)
		}
		resources = append(resources, r)
	}
	return resources, nil
}

// getAppplicationAndCharmUUID returns gets the application UUID and charm UUID
// for the given application name, returning [resourcerrors.ApplicationNotFound]
// if it cannot be found.
func (st *State) getApplicationAndCharmUUID(
	ctx context.Context,
	tx *sqlair.TX,
	applicationName string,
) (application.UUID, corecharm.ID, error) {
	app := getApplicationAndCharmID{Name: applicationName}
	queryApplicationStmt, err := st.Prepare(`
SELECT (charm_uuid, uuid) AS (&getApplicationAndCharmID.*)
FROM   application
WHERE  name = $getApplicationAndCharmID.name
`, app)
	if err != nil {
		return "", "", errors.Capture(err)
	}

	err = tx.Query(ctx, queryApplicationStmt, app).Get(&app)
	if errors.Is(err, sqlair.ErrNoRows) {
		return "", "", errors.Errorf("getting UUID for application %q not found", applicationName).
			Add(applicationerrors.ApplicationNotFound)
	} else if err != nil {
		return "", "", errors.Capture(err)
	}

	return app.ApplicationID, app.CharmID, nil
}

// getOriginIDs returns the database IDs for the origin types.
func (st *State) getOriginIDs(ctx context.Context, tx *sqlair.TX) (map[string]int, error) {
	type origin struct {
		Name string `db:"name"`
		ID   int    `db:"id"`
	}

	selectOriginStmt, err := st.Prepare(`
SELECT &origin.*
FROM   resource_origin_type
`, origin{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var origins []origin
	err = tx.Query(ctx, selectOriginStmt).GetAll(&origins)
	if err != nil {
		return nil, errors.Capture(err)
	}

	m := make(map[string]int)
	for _, o := range origins {
		m[o.Name] = o.ID
	}
	return m, nil
}

// getStateIDs returns the database IDs for the state types.
func (st *State) getStateIDs(ctx context.Context, tx *sqlair.TX) (map[resource.StateType]int, error) {
	type state struct {
		Name resource.StateType `db:"name"`
		ID   int                `db:"id"`
	}

	selectStateStmt, err := st.Prepare(`
SELECT &state.*
FROM   resource_state
`, state{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var states []state
	err = tx.Query(ctx, selectStateStmt).GetAll(&states)
	if err != nil {
		return nil, errors.Capture(err)
	}

	m := make(map[resource.StateType]int)
	for _, s := range states {
		m[s.Name] = s.ID
	}
	return m, nil
}

// getUnitUUID gets the UUID of the unit with the given name, its returns
// [resourceerrors.UnitNotFound] if the unit cannot be found.
func (st *State) getUnitUUID(ctx context.Context, tx *sqlair.TX, name string) (coreunit.UUID, error) {
	unit := unitUUIDAndName{Name: name}
	getUnitStmt, err := st.Prepare(`
SELECT &unitUUIDAndName.uuid 
FROM   unit 
WHERE  name = $unitUUIDAndName.name
`, unit)
	if err != nil {
		return "", errors.Capture(err)
	}
	err = tx.Query(ctx, getUnitStmt, unit).Get(&unit)
	if errors.Is(err, sqlair.ErrNoRows) {
		return "", errors.Errorf("unit %q: %w", name, applicationerrors.UnitNotFound)
	} else if err != nil {
		return "", errors.Errorf("querying unit %q: %w", name, err)
	}
	return coreunit.UUID(unit.UUID), nil
}

// checkApplicationUUIDExists checks if an application exists in the database by
// its UUID.
func (st *State) checkApplicationUUIDExists(ctx context.Context, tx *sqlair.TX, appID application.UUID) (bool, error) {
	application := applicationNameAndID{ApplicationID: appID}
	checkApplicationExistsStmt, err := st.Prepare(`
SELECT &applicationNameAndID.*
FROM   application
WHERE  uuid = $applicationNameAndID.uuid
`, application)
	if err != nil {
		return false, errors.Capture(err)
	}

	err = tx.Query(ctx, checkApplicationExistsStmt, application).Get(&application)
	if errors.Is(err, sqlair.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	return true, nil
}

func (st *State) checkApplicationNameExists(ctx context.Context, tx *sqlair.TX, name string) (bool, error) {
	id := applicationNameAndID{
		Name: name,
	}
	checkApplicationExistsStmt, err := st.Prepare(`
SELECT uuid AS &applicationNameAndID.uuid
FROM   application
WHERE  name = $applicationNameAndID.name
`, id)
	if err != nil {
		return false, errors.Capture(err)
	}

	err = tx.Query(ctx, checkApplicationExistsStmt, id).Get(&id)
	if errors.Is(err, sqlair.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	return true, nil
}

// VerifyApplicationExistsForResource returns whether an application
// exists for the given resource UUID.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ApplicationNotFound] is returned if the
//     application is not found.
func (st *State) VerifyApplicationExistsForResource(ctx context.Context, resourceUUID coreresource.UUID) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	input := localUUID{UUID: resourceUUID.String()}

	type existsResult struct {
		Found bool `db:"found"`
	}

	stmt, err := st.Prepare(`
SELECT found AS &existsResult.found
FROM (
    SELECT EXISTS (
        SELECT 1
        FROM application_resource
        WHERE resource_uuid = $localUUID.uuid
    ) AS found
)
`, input, existsResult{})
	if err != nil {
		return errors.Capture(err)
	}

	var output existsResult
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		queryErr := tx.Query(ctx, stmt, input).Get(&output)
		if errors.Is(queryErr, sqlair.ErrNoRows) {
			return applicationerrors.ApplicationNotFound
		} else if queryErr != nil {
			return queryErr
		}
		return nil
	})
	if !output.Found {
		return applicationerrors.ApplicationNotFound
	}
	return errors.Capture(err)
}

// GetResourceNameAndType returns the name and resource type for the given
// resource UUID.
func (st *State) GetResourceNameAndType(ctx context.Context, resourceUUID coreresource.UUID) (string, string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", "", errors.Capture(err)
	}

	res := localUUID{
		UUID: resourceUUID.String(),
	}
	stmt, err := st.Prepare(`
SELECT r.charm_resource_name AS &resourceNameAndKind.name,
       crk.name AS &resourceNameAndKind.kind
FROM   resource AS r
JOIN   charm_resource AS cr ON cr.charm_uuid = r.charm_uuid
JOIN   charm_resource_kind AS crk ON cr.kind_id = crk.id
WHERE  r.uuid = $localUUID.uuid
AND    cr.name = r.charm_resource_name
`, res, resourceNameAndKind{})
	if err != nil {
		return "", "", errors.Capture(err)
	}

	var output resourceNameAndKind
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		queryErr := tx.Query(ctx, stmt, res).Get(&output)
		if errors.Is(queryErr, sqlair.ErrNoRows) {
			return resourceerrors.ResourceNotFound
		} else if queryErr != nil {
			return queryErr
		}
		return nil
	})
	if err != nil {
		return "", "", errors.Capture(err)
	}
	return output.ResourceName, output.Kind, nil
}

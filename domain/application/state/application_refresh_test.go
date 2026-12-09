// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/juju/clock"
	"github.com/juju/collections/transform"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	coremachine "github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/network"
	networktesting "github.com/juju/juju/core/network/testing"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	domainnetwork "github.com/juju/juju/domain/network"
	"github.com/juju/juju/domain/removal"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type applicationRefreshSuite struct {
	baseSuite

	state   *State
	counter int
}

func TestApplicationRefreshSuite(t *testing.T) {
	tc.Run(t, &applicationRefreshSuite{})
}

func (s *applicationRefreshSuite) SetUpTest(c *tc.C) {
	s.baseSuite.SetUpTest(c)

	s.state = NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
}

func (s *applicationRefreshSuite) TestSetApplicationCharm(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		relations: []charm.Relation{
			{Role: charm.RoleProvider},
			{Role: charm.RoleRequirer},
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	var newCharmUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT charm_uuid FROM application WHERE uuid = $1", appID).Scan(&newCharmUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(newCharmUUID, tc.Equals, charmUUID.String())
}

func (s *applicationRefreshSuite) TestSetApplicationCharmSchedulesRemovalForUnitlessApplication(c *tc.C) {
	// Arrange: an application without units, running an initial charm.
	appID := s.createApplication(c, createApplicationArgs{})
	var oldCharmUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT charm_uuid FROM application WHERE uuid = $1", appID).Scan(&oldCharmUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	charmUUID := s.createCharm(c, createCharmArgs{name: "new-charm"})

	// Act: refresh the unitless application.
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})
	c.Assert(err, tc.ErrorIsNil)

	// Assert: the application's only unit reference was itself, so the
	// switch orphaned the initial charm and its removal job is scheduled,
	// atomically with the switch.
	row := s.DB().QueryRowContext(c.Context(), `
SELECT t.name, r.entity_uuid
FROM   removal r JOIN removal_type t ON r.removal_type_id = t.id
WHERE  r.entity_uuid = $1`, oldCharmUUID,
	)
	var (
		removalType string
		entityUUID  string
	)
	err = row.Scan(&removalType, &entityUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalType, tc.Equals, "charm")
	c.Check(entityUUID, tc.Equals, oldCharmUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmSchedulesNoRemovalForUnitsStillRunningPreviousCharm(c *tc.C) {
	// Arrange: an application with a unit still running the application's
	// charm.
	appID := s.createApplication(c, createApplicationArgs{})
	netNodeUUID := tc.Must(c, domainnetwork.NewNetNodeUUID)
	_, _, err := s.state.AddIAASUnits(c.Context(), appID, application.AddIAASUnitArg{
		MachineNetNodeUUID: netNodeUUID,
		MachineUUID:        tc.Must(c, coremachine.NewUUID),
		AddUnitArg: application.AddUnitArg{
			NetNodeUUID: netNodeUUID,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	charmUUID := s.createCharm(c, createCharmArgs{name: "new-charm"})

	// Act: refresh the application; the unit still runs the previous charm.
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})
	c.Assert(err, tc.ErrorIsNil)

	// Assert: the previous charm is still run by a unit, so no removal job
	// is scheduled; the last unit to converge schedules it instead.
	var count int
	err = s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM removal").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmCreatesImmutableResourceForNewCharm(c *tc.C) {
	const (
		resourceName = "foo"
		storeUUID    = "11111111-1111-1111-1111-111111111111"
	)
	revision := 7
	resources := map[string]charm.Resource{
		resourceName: {
			Name: resourceName,
			Type: charm.ResourceTypeFile,
		},
	}
	appID := s.createApplication(c, createApplicationArgs{
		resources: resources,
		appResources: []application.AddApplicationResourceArg{{
			Name: resourceName, Revision: &revision, Origin: charmresource.OriginStore,
		}},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{name: "foo", resources: resources})

	var oldResourceUUID, oldCharmUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT r.uuid, r.charm_uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID).Scan(&oldResourceUUID, &oldCharmUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ($1, $2, $3, $4)`, storeUUID, "sha256", "sha384", 42); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ($1, $2)`, oldResourceUUID, storeUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO resource_file_store (resource_uuid, store_uuid, size, sha384)
VALUES ($1, $2, $3, $4)`, oldResourceUUID, storeUUID, 42, "sha384")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	replacementResourceUUID := uuid.MustNewUUID().String()
	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{
		ReplacementResourceUUIDs: map[string]string{resourceName: replacementResourceUUID},
	})
	c.Assert(err, tc.ErrorIsNil)

	var currentResourceUUID, currentCharmUUID, currentStoreUUID string
	var currentRevision int
	var oldRows int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT r.uuid, r.charm_uuid, r.revision, rfs.store_uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
JOIN   resource_file_store AS rfs ON rfs.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID).Scan(
			&currentResourceUUID, &currentCharmUUID, &currentRevision, &currentStoreUUID,
		); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   resource
WHERE  uuid = $1
AND    charm_uuid = $2
AND    revision = $3`, oldResourceUUID, oldCharmUUID, revision).Scan(&oldRows)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(currentResourceUUID, tc.Equals, replacementResourceUUID)
	c.Check(currentResourceUUID, tc.Not(tc.Equals), oldResourceUUID)
	c.Check(currentCharmUUID, tc.Equals, newCharmUUID.String())
	c.Check(currentRevision, tc.Equals, revision)
	c.Check(currentStoreUUID, tc.Equals, storeUUID)
	c.Check(oldRows, tc.Equals, 1)

	var removalJobUUID, removalEntityUUID string
	err = s.DB().QueryRowContext(c.Context(), `
SELECT uuid, entity_uuid
FROM   removal
WHERE  removal_type_id = $1
AND    entity_uuid = $2`, removal.ResourceJob, oldResourceUUID).Scan(
		&removalJobUUID, &removalEntityUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removal.UUID(removalJobUUID).Validate(), tc.ErrorIsNil)
	c.Check(removalEntityUUID, tc.Equals, oldResourceUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmCarriesPinnedUpload(c *tc.C) {
	const resourceName = "foo"
	resources := map[string]charm.Resource{
		resourceName: {
			Name: resourceName,
			Type: charm.ResourceTypeFile,
		},
	}
	appID := s.createApplication(c, createApplicationArgs{
		resources: resources,
		appResources: []application.AddApplicationResourceArg{{
			Name: resourceName, Origin: charmresource.OriginUpload,
		}},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{name: "foo", resources: resources})

	const storeUUID = "11111111-1111-1111-1111-111111111111"
	var oldResourceUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT r.uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID).Scan(&oldResourceUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ($1, $2, $3, $4)`, storeUUID, "sha256", "sha384", 42); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ($1, $2)`, oldResourceUUID, storeUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO resource_file_store (resource_uuid, store_uuid, size, sha384)
VALUES ($1, $2, $3, $4)`, oldResourceUUID, storeUUID, 42, "sha384")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	replacementResourceUUID := uuid.MustNewUUID().String()
	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{
		ReplacementResourceUUIDs: map[string]string{resourceName: replacementResourceUUID},
	})
	c.Assert(err, tc.ErrorIsNil)

	var currentResourceUUID, currentCharmUUID, origin, currentStoreUUID string
	var currentRevision sql.NullInt64
	var oldRows, oldStoreLinks int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT r.uuid, r.charm_uuid, r.revision, rot.name, rfs.store_uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
JOIN   resource_origin_type AS rot ON rot.id = r.origin_type_id
JOIN   resource_file_store AS rfs ON rfs.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID).Scan(
			&currentResourceUUID, &currentCharmUUID, &currentRevision,
			&origin, &currentStoreUUID,
		); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM resource WHERE uuid = $1`, oldResourceUUID).Scan(&oldRows); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   resource_file_store
WHERE  resource_uuid = $1
AND    store_uuid = $2`, oldResourceUUID, storeUUID).Scan(&oldStoreLinks)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(currentResourceUUID, tc.Equals, replacementResourceUUID)
	c.Check(currentResourceUUID, tc.Not(tc.Equals), oldResourceUUID)
	c.Check(currentCharmUUID, tc.Equals, newCharmUUID.String())
	c.Check(currentRevision.Valid, tc.IsFalse)
	c.Check(origin, tc.Equals, charmresource.OriginUpload.String())
	c.Check(currentStoreUUID, tc.Equals, storeUUID)
	c.Check(oldRows, tc.Equals, 1)
	c.Check(oldStoreLinks, tc.Equals, 1)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmDoesNotReuseResourceWithDifferentType(c *tc.C) {
	const resourceName = "foo"
	appID := s.createApplication(c, createApplicationArgs{
		resources: map[string]charm.Resource{
			resourceName: {Name: resourceName, Type: charm.ResourceTypeFile},
		},
		appResources: []application.AddApplicationResourceArg{{
			Name: resourceName, Origin: charmresource.OriginUpload,
		}},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		resources: map[string]charm.Resource{
			resourceName: {Name: resourceName, Type: charm.ResourceTypeContainerImage},
		},
	})

	var oldCharmUUID, oldResourceUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
JOIN   resource AS r ON r.uuid = ar.resource_uuid
WHERE  a.uuid = $1
AND    r.state_id = 0`, appID).Scan(&oldCharmUUID, &oldResourceUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{})
	c.Check(err, tc.ErrorMatches, `reconciling application resources: cannot reuse resource "foo" when its type changes: invalid resource args`)
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)

	var charmUUID, resourceUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
JOIN   resource AS r ON r.uuid = ar.resource_uuid
WHERE  a.uuid = $1
AND    r.state_id = 0`, appID).Scan(&charmUUID, &resourceUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, oldCharmUUID)
	c.Check(resourceUUID, tc.Equals, oldResourceUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmRejectsCandidateFromDifferentCharm(c *tc.C) {
	const resourceName = "foo"
	resources := map[string]charm.Resource{
		resourceName: {Name: resourceName, Type: charm.ResourceTypeFile},
	}
	revision := 1
	appID := s.createApplication(c, createApplicationArgs{
		resources: resources,
		appResources: []application.AddApplicationResourceArg{{
			Name: resourceName, Revision: &revision, Origin: charmresource.OriginStore,
		}},
	})

	var oldCharmUUID, oldResourceUUID string
	err := s.DB().QueryRowContext(c.Context(), `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
WHERE  a.uuid = $1`, appID).Scan(&oldCharmUUID, &oldResourceUUID)
	c.Assert(err, tc.ErrorIsNil)

	pendingUUID := s.createPendingResource(
		c, "some-app", oldCharmUUID, resourceName, &revision,
		charmresource.OriginStore,
	)
	newCharmUUID := s.createCharm(c, createCharmArgs{name: "foo", resources: resources})

	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{
		ResourceIDs: map[string]string{resourceName: pendingUUID},
	})
	c.Check(err, tc.ErrorMatches, `reconciling application resources: resource "foo" does not match the destination charm: invalid resource args`)
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)

	var charmUUID, resourceUUID string
	var pendingRows int
	err = s.DB().QueryRowContext(c.Context(), `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
WHERE  a.uuid = $1`, appID).Scan(&charmUUID, &resourceUUID)
	c.Assert(err, tc.ErrorIsNil)
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM pending_application_resource WHERE resource_uuid = $1`, pendingUUID).Scan(&pendingRows)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, oldCharmUUID)
	c.Check(resourceUUID, tc.Equals, oldResourceUUID)
	c.Check(pendingRows, tc.Equals, 1)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmRejectsUnresolvedDestinationResource(c *tc.C) {
	revision := 1
	appID := s.createApplication(c, createApplicationArgs{
		resources: map[string]charm.Resource{
			"retained": {Name: "retained", Type: charm.ResourceTypeFile},
		},
		appResources: []application.AddApplicationResourceArg{{
			Name: "retained", Revision: &revision, Origin: charmresource.OriginStore,
		}},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		resources: map[string]charm.Resource{
			"retained": {Name: "retained", Type: charm.ResourceTypeFile},
			"added":    {Name: "added", Type: charm.ResourceTypeFile},
		},
	})

	var oldCharmUUID, oldResourceUUID string
	err := s.DB().QueryRowContext(c.Context(), `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
WHERE  a.uuid = $1`, appID).Scan(&oldCharmUUID, &oldResourceUUID)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{})
	c.Check(err, tc.ErrorMatches, `reconciling application resources: resource "added" is not resolved for the destination charm: invalid resource args`)
	c.Assert(err, tc.ErrorIs, applicationerrors.InvalidResourceArgs)

	var charmUUID, resourceUUID string
	err = s.DB().QueryRowContext(c.Context(), `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
WHERE  a.uuid = $1`, appID).Scan(&charmUUID, &resourceUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, oldCharmUUID)
	c.Check(resourceUUID, tc.Equals, oldResourceUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmReconcilesDestinationResources(c *tc.C) {
	oldRevision := 1
	newRevision := 2
	addedRevision := 3
	oldResources := map[string]charm.Resource{
		"retained": {Name: "retained", Type: charm.ResourceTypeFile},
		"removed":  {Name: "removed", Type: charm.ResourceTypeFile},
	}
	appID := s.createApplication(c, createApplicationArgs{
		resources: oldResources,
		appResources: []application.AddApplicationResourceArg{
			{Name: "retained", Revision: &oldRevision, Origin: charmresource.OriginStore},
			{Name: "removed", Revision: &oldRevision, Origin: charmresource.OriginStore},
		},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{
		name:   "foo",
		source: charm.CharmHubSource,
		resources: map[string]charm.Resource{
			"retained": {Name: "retained", Type: charm.ResourceTypeFile},
			"added":    {Name: "added", Type: charm.ResourceTypeFile},
		},
	})
	retainedUUID := s.createPendingResource(
		c, "some-app", newCharmUUID.String(), "retained", &newRevision,
		charmresource.OriginStore,
	)
	addedUUID := s.createPendingResource(
		c, "some-app", newCharmUUID.String(), "added", &addedRevision,
		charmresource.OriginStore,
	)
	repositoryResourceUUIDs := map[string]string{
		"retained": uuid.MustNewUUID().String(),
		"added":    uuid.MustNewUUID().String(),
	}

	var oldResourceUUIDs []string
	var oldCharmUUID string
	oldPotentialUUID := uuid.MustNewUUID().String()
	err := s.DB().QueryRowContext(c.Context(), `
SELECT charm_uuid FROM application WHERE uuid = $1`, appID).Scan(&oldCharmUUID)
	c.Assert(err, tc.ErrorIsNil)
	oldResourceRows, err := s.DB().QueryContext(c.Context(), `
SELECT r.uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = oldResourceRows.Close() }()
	for oldResourceRows.Next() {
		var resourceUUID string
		err := oldResourceRows.Scan(&resourceUUID)
		c.Assert(err, tc.ErrorIsNil)
		oldResourceUUIDs = append(oldResourceUUIDs, resourceUUID)
	}
	c.Assert(oldResourceRows.Err(), tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO resource (
    uuid, charm_uuid, charm_resource_name, revision, origin_type_id,
    state_id, created_at
)
VALUES ($1, $2, 'removed', 9, 1, 1, CURRENT_TIMESTAMP)`,
		oldPotentialUUID, oldCharmUUID)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO application_resource (resource_uuid, application_uuid)
VALUES ($1, $2)`, oldPotentialUUID, appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(oldResourceUUIDs, tc.HasLen, 2)
	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{
		ResourceIDs: map[string]string{
			"retained": retainedUUID,
			"added":    addedUUID,
		},
		RepositoryResourceUUIDs: repositoryResourceUUIDs,
	})
	c.Assert(err, tc.ErrorIsNil)

	type currentResource struct {
		UUID       string
		Name       string
		CharmUUID  string
		Revision   int
		OriginType string
	}
	var current []currentResource
	var oldRows, pendingRows, oldPotentialRows int
	var currentRepositoryResourceUUIDs []string
	currentRows, err := s.DB().QueryContext(c.Context(), `
SELECT r.uuid, r.charm_resource_name, r.charm_uuid, r.revision, rot.name
FROM   resource AS r
JOIN   resource_origin_type AS rot ON rot.id = r.origin_type_id
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 0`, appID)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = currentRows.Close() }()
	for currentRows.Next() {
		var row currentResource
		err := currentRows.Scan(&row.UUID, &row.Name, &row.CharmUUID, &row.Revision, &row.OriginType)
		c.Assert(err, tc.ErrorIsNil)
		current = append(current, row)
	}
	c.Assert(currentRows.Err(), tc.ErrorIsNil)
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM resource WHERE uuid IN ($1, $2)`,
		oldResourceUUIDs[0], oldResourceUUIDs[1]).Scan(&oldRows)
	c.Assert(err, tc.ErrorIsNil)
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM pending_application_resource WHERE resource_uuid IN ($1, $2)`,
		retainedUUID, addedUUID).Scan(&pendingRows)
	c.Assert(err, tc.ErrorIsNil)
	err = s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM resource WHERE uuid = $1`, oldPotentialUUID).Scan(&oldPotentialRows)
	c.Assert(err, tc.ErrorIsNil)
	repositoryRows, err := s.DB().QueryContext(c.Context(), `
SELECT r.uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
WHERE  ar.application_uuid = $1
AND    r.state_id = 1`, appID)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = repositoryRows.Close() }()
	for repositoryRows.Next() {
		var resourceUUID string
		err := repositoryRows.Scan(&resourceUUID)
		c.Assert(err, tc.ErrorIsNil)
		currentRepositoryResourceUUIDs = append(currentRepositoryResourceUUIDs, resourceUUID)
	}
	c.Assert(repositoryRows.Err(), tc.ErrorIsNil)
	c.Check(current, tc.SameContents, []currentResource{
		{UUID: retainedUUID, Name: "retained", CharmUUID: newCharmUUID.String(), Revision: newRevision, OriginType: "store"},
		{UUID: addedUUID, Name: "added", CharmUUID: newCharmUUID.String(), Revision: addedRevision, OriginType: "store"},
	})
	c.Check(oldRows, tc.Equals, 2)
	c.Check(pendingRows, tc.Equals, 0)
	c.Check(oldPotentialRows, tc.Equals, 1)
	c.Check(currentRepositoryResourceUUIDs, tc.SameContents, []string{
		repositoryResourceUUIDs["retained"],
		repositoryResourceUUIDs["added"],
	})

	removalRows, err := s.DB().QueryContext(c.Context(), `
SELECT entity_uuid FROM removal WHERE removal_type_id = $1`, removal.ResourceJob)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = removalRows.Close() }()
	var removalResourceUUIDs []string
	for removalRows.Next() {
		var resourceUUID string
		err := removalRows.Scan(&resourceUUID)
		c.Assert(err, tc.ErrorIsNil)
		removalResourceUUIDs = append(removalResourceUUIDs, resourceUUID)
	}
	c.Assert(removalRows.Err(), tc.ErrorIsNil)
	c.Check(removalResourceUUIDs, tc.SameContents, append(oldResourceUUIDs, oldPotentialUUID))
}

func (s *applicationRefreshSuite) TestSetApplicationCharmResourceReconciliationRollsBack(c *tc.C) {
	revision := 1
	resources := map[string]charm.Resource{
		"foo": {Name: "foo", Type: charm.ResourceTypeFile},
	}
	appID := s.createApplication(c, createApplicationArgs{
		resources: resources,
		appResources: []application.AddApplicationResourceArg{{
			Name: "foo", Revision: &revision, Origin: charmresource.OriginStore,
		}},
	})
	newCharmUUID := s.createCharm(c, createCharmArgs{
		name: "foo", source: charm.CharmHubSource, resources: resources,
	})
	newRevision := 2
	pendingUUID := s.createPendingResource(
		c, "some-app", newCharmUUID.String(), "foo", &newRevision,
		charmresource.OriginStore,
	)
	repositoryResourceUUID := uuid.MustNewUUID().String()

	var oldCharmUUID, oldResourceUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
JOIN   resource AS r ON r.uuid = ar.resource_uuid
WHERE  a.uuid = $1
AND    r.state_id = 0`, appID).Scan(&oldCharmUUID, &oldResourceUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
CREATE TRIGGER fail_application_charm_update
BEFORE UPDATE OF charm_uuid ON application
BEGIN
    SELECT RAISE(ABORT, 'forced charm update failure');
END`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetApplicationCharm(c.Context(), appID, newCharmUUID, application.SetCharmStateParams{
		ResourceIDs:             map[string]string{"foo": pendingUUID},
		RepositoryResourceUUIDs: map[string]string{"foo": repositoryResourceUUID},
	})
	c.Assert(err, tc.ErrorMatches, `.*forced charm update failure.*`)

	var charmUUID, resourceUUID string
	var pendingRows, repositoryRows, removalRows int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT a.charm_uuid, ar.resource_uuid
FROM   application AS a
JOIN   application_resource AS ar ON ar.application_uuid = a.uuid
JOIN   resource AS r ON r.uuid = ar.resource_uuid
WHERE  a.uuid = $1
AND    r.state_id = 0`, appID).Scan(&charmUUID, &resourceUUID); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   pending_application_resource
WHERE  resource_uuid = $1`, pendingUUID).Scan(&pendingRows); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM resource WHERE uuid = $1`, repositoryResourceUUID).Scan(&repositoryRows); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM removal`).Scan(&removalRows)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, oldCharmUUID)
	c.Check(resourceUUID, tc.Equals, oldResourceUUID)
	c.Check(pendingRows, tc.Equals, 1)
	c.Check(repositoryRows, tc.Equals, 0)
	c.Check(removalRows, tc.Equals, 0)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmCHarmModifiedVersion(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		relations: []charm.Relation{
			{Role: charm.RoleProvider},
			{Role: charm.RoleRequirer},
		},
	})

	var cmv int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT charm_modified_version FROM application WHERE uuid = $1", appID).Scan(&cmv)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmv, tc.Equals, 0)

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT charm_modified_version FROM application WHERE uuid = $1", appID).Scan(&cmv)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmv, tc.Equals, 1)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmNoApplication(c *tc.C) {
	// Arrange
	appID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo"})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmNoCharm(c *tc.C) {
	// Arrange
	appUUID := s.createApplication(c, createApplicationArgs{appName: "my-app"})
	charmUUID := tc.Must(c, corecharm.NewID)

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appUUID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

// TestSetApplicationCharmSuccessWithRelationEstablished verifies that an
// application charm can be updated successfully when an active relation exists
// and the updated charm's relation limit is greater than the currently
// established usages.
func (s *applicationRefreshSuite) TestSetApplicationCharmSuccessWithRelationEstablished(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "limited",
				Limit:     2,
			},
		},
	})
	// establish relation to the max capacity.
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)

	// Create a charm with a different limit, but bigger.
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "limited",
			Limit:     3,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetApplicationCharmSuccessWithRelationEstablishedNoLimit verifies that an
// application charm can be updated successfully when an active relation exists
// and the charm has no relation limit (0).
func (s *applicationRefreshSuite) TestSetApplicationCharmSuccessWithRelationEstablishedNoLimit(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "limited",
				Limit:     0,
			},
		},
	})
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)

	// Simulate updating the charm with the same relation/limit.
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "limited",
			Limit:     0,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmChangeChannel(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		Channel: &deployment.Channel{
			Track:  "track",
			Risk:   "edge",
			Branch: "branch",
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM application_channel WHERE application_uuid = $1", appID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(count, tc.Equals, 1)

	var channel applicationChannel
	applicationChannelStmt := `
SELECT track, risk, branch FROM application_channel WHERE application_uuid = $1`
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, applicationChannelStmt, appID).Scan(&channel.Track, &channel.Risk, &channel.Branch)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(channel, tc.DeepEquals, applicationChannel{
		Track:  "track",
		Risk:   "edge",
		Branch: "branch",
	})
}

func (s *applicationRefreshSuite) TestSetApplicationCharmChangePlatform(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	var initialArchID int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT architecture_id FROM application_platform WHERE application_uuid = $1", appID).Scan(&initialArchID)
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		Platform: &deployment.Platform{
			Channel:      "20.04",
			OSType:       deployment.Ubuntu,
			Architecture: architecture.Unknown,
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	var count int
	var platform applicationPlatform
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM application_platform WHERE application_uuid = $1", appID).Scan(&count); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
SELECT application_uuid, os_id, channel, architecture_id
FROM   application_platform
WHERE  application_uuid = $1
`, appID).Scan(&platform.ApplicationID, &platform.OSTypeID, &platform.Channel, &platform.ArchitectureID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Check(platform.ApplicationID, tc.Equals, appID.String())
	c.Check(platform.OSTypeID, tc.Equals, int(deployment.Ubuntu))
	c.Check(platform.Channel, tc.Equals, "20.04")
	c.Check(platform.ArchitectureID, tc.Equals, initialArchID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmFromEmptyChannel(c *tc.C) {
	// Arrange
	appName := "my-app"
	// Create an application with a charm.
	platform := deployment.Platform{
		Channel:      "22.04/stable",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	originalCharm := charm.Charm{
		Metadata: charm.Metadata{
			Name: appName,
		},
		Manifest:      s.minimalManifest(c),
		ReferenceName: appName,
		Source:        charm.LocalSource,
		Revision:      42,
	}

	appID, _, err := s.state.CreateIAASApplication(c.Context(), appName, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform:          platform,
			Charm:             originalCharm,
			CharmDownloadInfo: nil,
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) failed to create application %q", appName))
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})
	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM application_channel WHERE application_uuid = $1", appID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(count, tc.Equals, 0)

	// Act
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		Channel: &deployment.Channel{
			Track:  "track",
			Risk:   "edge",
			Branch: "branch",
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM application_channel WHERE application_uuid = $1", appID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(count, tc.Equals, 1)

	var channel applicationChannel
	applicationChannelStmt := `
SELECT track, risk, branch FROM application_channel WHERE application_uuid = $1`
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, applicationChannelStmt, appID).Scan(&channel.Track, &channel.Risk, &channel.Branch)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(channel, tc.DeepEquals, applicationChannel{
		Track:  "track",
		Risk:   "edge",
		Branch: "branch",
	})
}

// TestSetApplicationCharmErrorWithRelation verifies that an application charm cannot
// be updated if an established relation is suppressed.
func (s *applicationRefreshSuite) TestSetApplicationCharmErrorWithEstablishedRelationSuppressed(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "not-implemented",
				Optional:  true,
				Limit:     42,
				Scope:     charm.ScopeContainer,
			},
			{Role: charm.RoleRequirer},
		},
	})
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo"})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*charm has no corresponding relation "established"`)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmErrorsWithPeerRelationSuppressed(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "peer",
				Role:      charm.RolePeer,
				Interface: "interf",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"peer": s.addSpaceReturningName(c, "beta"),
		},
	})
	s.establishPeerRelation(c, appID, "peer")
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo"})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*charm has no corresponding peer relation "peer".*`)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmErrorWithEstablishedRelationRoleMismatch(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
				Limit:     42,
				Scope:     charm.ScopeContainer,
			},
		},
	})
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleRequirer,
			Interface: "interf",
			Limit:     42,
			Scope:     charm.ScopeContainer,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*cannot change role of relation "established" from provider to requirer`)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmErrorWithEstablishedRelationInterfaceMismatch(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
				Limit:     42,
				Scope:     charm.ScopeContainer,
			},
		},
	})
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "not-interf",
			Limit:     42,
			Scope:     charm.ScopeContainer,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*cannot change interface of relation "established" from interf to not-interf`)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmErrorWithEstablishedRelationScopeMismatch(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
				Limit:     42,
				Scope:     charm.ScopeGlobal,
			},
		},
	})
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "interf",
			Limit:     42,
			Scope:     charm.ScopeContainer,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches, `.*cannot change scope of relation "established" from global to container`)
}

// TestSetApplicationCharmErrorWithEstablishedRelationExceedLimits verifies
// that updating an application charm fails when the new charm's relation
// limit is lower than the number of already established relations.
func (s *applicationRefreshSuite) TestSetApplicationCharmErrorWithEstablishedRelationExceedLimits(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "limited",
				Limit:     2,
			},
		},
	})
	// establish relation to the max capacity.
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)
	s.establishRelationWith(c, appID, "established", charm.RoleRequirer)

	// Create a charm with a lesser limit.
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "limited",
			Limit:     1,
		},
	}})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorMatches,
		`.*limit of 1 for "established".*established relations[^0-9]+2[^0-9]+`)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmMergesEndpointBindings(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo", relations: []charm.Relation{
		{
			Name:      "established",
			Role:      charm.RoleProvider,
			Interface: "interf",
		},
	}})

	spaceUUID := networktesting.GenSpaceUUID(c).String()
	spaceName := network.SpaceName("beta")
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO space (uuid, name)
VALUES ($1, $2)`, spaceUUID, spaceName)
		return errors.Capture(err)
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		EndpointBindings: map[string]network.SpaceName{
			"established": spaceName,
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(bindings["established"], tc.Equals, spaceUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmMergesEndpointBindingsWithNewEndpoints(c *tc.C) {
	// Arrange
	beta := s.addSpace(c, "beta")
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
		extraBindings: map[string]charm.ExtraBinding{
			"extra": {
				Name: "extra",
			},
		},
	})
	// The new charm declares an additional relation endpoint and an
	// additional extra binding.
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
			{
				Name:      "new-relation",
				Role:      charm.RoleRequirer,
				Interface: "interf",
			},
		},
		extraBindings: map[string]charm.ExtraBinding{
			"extra": {
				Name: "extra",
			},
			"new-extra": {
				Name: "new-extra",
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		EndpointBindings: map[string]network.SpaceName{
			"established":  network.AlphaSpaceName,
			"extra":        network.AlphaSpaceName,
			"new-relation": "beta",
			"new-extra":    "beta",
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(bindings["established"], tc.Equals, network.AlphaSpaceId.String())
	c.Check(bindings["extra"], tc.Equals, network.AlphaSpaceId.String())
	c.Check(bindings["new-relation"], tc.Equals, beta)
	c.Check(bindings["new-extra"], tc.Equals, beta)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmEndpointBindingsUnknownEndpoint(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
	})
	originalCharmUUID, err := s.state.GetCharmIDByApplicationName(c.Context(), "my-app")
	c.Assert(err, tc.ErrorIsNil)

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		relations: []charm.Relation{
			{
				Name:      "established",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
	})

	// Act
	err = s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{
		EndpointBindings: map[string]network.SpaceName{
			"established":      network.AlphaSpaceName,
			"unknown-endpoint": network.AlphaSpaceName,
		},
	})

	// Assert: only the unknown endpoint is reported.
	c.Assert(err, tc.ErrorIs, applicationerrors.EndpointNotFound)
	c.Check(err.Error(), tc.Equals, `endpoints "unknown-endpoint" do not exist`)

	// The transaction must have been rolled back, leaving the application
	// on its current charm.
	currentCharmUUID, err := s.state.GetCharmIDByApplicationName(c.Context(), "my-app")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(currentCharmUUID, tc.Equals, originalCharmUUID)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmMaintainsRelationEndpointBindings(c *tc.C) {
	// Arrange
	beta := s.addSpace(c, "beta")
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "rel",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"rel": "beta",
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		relations: []charm.Relation{
			{
				Name:      "rel",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	space, ok := bindings["rel"]
	c.Assert(ok, tc.IsTrue)
	c.Check(space, tc.Equals, beta)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmMaintainsRemovesRelationEndpointBindings(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		relations: []charm.Relation{
			{
				Name:      "rel",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"rel": s.addSpaceReturningName(c, "beta"),
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	_, ok := bindings["rel"]
	c.Assert(ok, tc.IsFalse)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmAddsRelationEndpointBindings(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		relations: []charm.Relation{
			{
				Name:      "rel",
				Role:      charm.RoleProvider,
				Interface: "interf",
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	space, ok := bindings["rel"]
	c.Assert(ok, tc.IsTrue)
	c.Check(space, tc.Equals, network.AlphaSpaceId.String())
}

func (s *applicationRefreshSuite) TestSetApplicationCharmMaintainsExtraEndpointBindings(c *tc.C) {
	// Arrange
	beta := s.addSpace(c, "beta")
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		extraBindings: map[string]charm.ExtraBinding{
			"foo": {
				Name: "foo",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"foo": "beta",
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		extraBindings: map[string]charm.ExtraBinding{
			"foo": {
				Name: "foo",
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	space, ok := bindings["foo"]
	c.Assert(ok, tc.IsTrue)
	c.Check(space, tc.Equals, beta)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmRemovesExtraEndpointBindings(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		extraBindings: map[string]charm.ExtraBinding{
			"foo": {
				Name: "foo",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"foo": s.addSpaceReturningName(c, "beta"),
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	_, ok := bindings["foo"]
	c.Assert(ok, tc.IsFalse)
}

func (s *applicationRefreshSuite) TestSetApplicationCharmAddsExtraEndpointBindings(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		extraBindings: map[string]charm.ExtraBinding{
			"foo": {
				Name: "foo",
			},
		},
		endpointBindings: map[string]network.SpaceName{
			"foo": s.addSpaceReturningName(c, "beta"),
		},
	})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		extraBindings: map[string]charm.ExtraBinding{
			"foo": {
				Name: "foo",
			},
			"bar": {
				Name: "bar",
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	// - binding falls back to default
	c.Assert(err, tc.ErrorIsNil)

	bindings, err := s.state.GetApplicationEndpointBindings(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	space, ok := bindings["bar"]
	c.Assert(ok, tc.IsTrue)
	c.Check(space, tc.Equals, network.AlphaSpaceId.String())
}

func (s *applicationRefreshSuite) TestSetApplicationCharmKeepsValidConfig(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionString,
					Description: "foo",
					Default:     "bar",
				},
				"bar": {
					Type:        charm.OptionInt,
					Description: "bar",
					Default:     42,
				},
			},
		},
		applicationConfig: map[string]application.AddApplicationConfig{
			"foo": {
				Type:  charm.OptionString,
				Value: "baz",
			},
			"bar": {
				Type:  charm.OptionInt,
				Value: "43",
			},
		},
	})

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionString,
					Description: "foo",
					Default:     "bar",
				},
				"bar": {
					Type:        charm.OptionInt,
					Description: "bar",
					Default:     42,
				},
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	appConfig, err := s.state.GetApplicationConfigWithDefaults(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(appConfig, tc.DeepEquals, map[string]application.ApplicationConfig{
		"foo": {
			Type:  charm.OptionString,
			Value: new("baz"),
		},
		"bar": {
			Type:  charm.OptionInt,
			Value: new("43"),
		},
	})
}

func (s *applicationRefreshSuite) TestSetApplicationCharmCoercedConfig(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionString,
					Description: "foo",
				},
			},
		},
		applicationConfig: map[string]application.AddApplicationConfig{
			"foo": {
				Type:  charm.OptionString,
				Value: "12",
			},
		},
	})

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionInt,
					Description: "foo",
				},
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	appConfig, err := s.state.GetApplicationConfigWithDefaults(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(appConfig, tc.DeepEquals, map[string]application.ApplicationConfig{
		"foo": {
			Type:  charm.OptionInt,
			Value: new("12"),
		},
	})
}

func (s *applicationRefreshSuite) TestSetApplicationCharmDropsInvalidConfig(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionString,
					Description: "foo",
					Default:     "bar",
				},
				"bar": {
					Type:        charm.OptionInt,
					Description: "bar",
					Default:     42,
				},
			},
		},
		applicationConfig: map[string]application.AddApplicationConfig{
			"foo": {
				Type:  charm.OptionString,
				Value: "baz",
			},
			"bar": {
				Type:  charm.OptionInt,
				Value: "43",
			},
		},
	})

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		charmConfig: charm.Config{
			Options: map[string]charm.Option{
				"foo": {
					Type:        charm.OptionInt,
					Description: "foo",
					Default:     0,
				},
			},
		},
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	appConfig, err := s.state.GetApplicationConfigWithDefaults(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(appConfig, tc.DeepEquals, map[string]application.ApplicationConfig{
		"foo": {
			Type:  charm.OptionInt,
			Value: new("0"),
		},
	})
}

func (s *applicationRefreshSuite) TestSetApplicationCharmTrustIsMaintained(c *tc.C) {
	// Arrange
	appID := s.createApplication(c, createApplicationArgs{
		appName: "my-app",
		trust:   true,
	})

	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
	})

	// Act
	err := s.state.SetApplicationCharm(c.Context(), appID, charmUUID, application.SetCharmStateParams{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	trust, err := s.state.GetApplicationTrustSetting(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(trust, tc.Equals, true)
}

// TestSetApplicationCharmCreatesUnitStorageDirectivesForAllUnits verifies
// that when SetApplicationCharm is called with StorageDirectivesToCreate,
// a unit_storage_directive row is inserted for every unit of the application.
func (s *applicationRefreshSuite) TestSetApplicationCharmCreatesUnitStorageDirectivesForAllUnits(c *tc.C) {
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	_, err := s.DB().Exec(
		"INSERT INTO storage_pool (uuid, name, type) VALUES ($1, $2, $3)",
		poolUUID, "test-pool", "testprovider",
	)
	c.Assert(err, tc.ErrorIsNil)

	appUUID := s.createApplication(c, createApplicationArgs{appName: "my-app"})
	unit0 := s.addUnit(c, coreunit.Name("my-app/0"), appUUID)
	unit1 := s.addUnit(c, coreunit.Name("my-app/1"), appUUID)
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		storage: map[string]charm.Storage{
			"data": {
				Name:     "data",
				Type:     charm.StorageFilesystem,
				CountMin: 1,
				CountMax: 1,
			},
		},
	})

	params := application.SetCharmStateParams{
		StorageDirectivesToCreate: []domainstorage.DirectiveArg{{
			Name:     domainstorage.Name("data"),
			PoolUUID: poolUUID,
			Count:    1,
			Size:     1024,
		}},
	}
	err = s.state.SetApplicationCharm(c.Context(), appUUID, charmUUID, params)
	c.Assert(err, tc.ErrorIsNil)

	for _, unitUUID := range []coreunit.UUID{unit0, unit1} {
		var storageName string
		var count uint32
		var sizeMiB uint64
		err = s.DB().QueryRowContext(
			c.Context(),
			`SELECT storage_name, count, size_mib
			FROM unit_storage_directive
			WHERE unit_uuid = $1 AND charm_uuid = $2`,
			unitUUID.String(), charmUUID.String(),
		).Scan(&storageName, &count, &sizeMiB)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(storageName, tc.Equals, "data")
		c.Check(count, tc.Equals, uint32(1))
		c.Check(sizeMiB, tc.Equals, uint64(1024))
	}
}

// TestSetApplicationCharmNoUnitsStorageDirectivesNoop verifies that when
// SetApplicationCharm is called with StorageDirectivesToCreate but the
// application has no units, no unit_storage_directive rows are inserted.
func (s *applicationRefreshSuite) TestSetApplicationCharmNoUnitsStorageDirectivesNoop(c *tc.C) {
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	_, err := s.DB().Exec(
		"INSERT INTO storage_pool (uuid, name, type) VALUES ($1, $2, $3)",
		poolUUID, "test-pool", "testprovider",
	)
	c.Assert(err, tc.ErrorIsNil)

	appUUID := s.createApplication(c, createApplicationArgs{appName: "my-app"})
	charmUUID := s.createCharm(c, createCharmArgs{
		name: "foo",
		storage: map[string]charm.Storage{
			"data": {
				Name:     "data",
				Type:     charm.StorageFilesystem,
				CountMin: 1,
				CountMax: 1,
			},
		},
	})

	err = s.state.SetApplicationCharm(
		c.Context(), appUUID, charmUUID,
		application.SetCharmStateParams{
			StorageDirectivesToCreate: []domainstorage.DirectiveArg{{
				Name:     domainstorage.Name("data"),
				PoolUUID: poolUUID,
				Count:    1,
				Size:     1024,
			}},
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	var count int
	err = s.DB().QueryRowContext(
		c.Context(),
		"SELECT COUNT(*) FROM unit_storage_directive WHERE charm_uuid = $1",
		charmUUID.String(),
	).Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestSetApplicationCharmEmptyStorageDirectivesToCreateNoop verifies that when
// SetApplicationCharm is called with no StorageDirectivesToCreate, no
// unit_storage_directive rows are inserted even when units exist.
func (s *applicationRefreshSuite) TestSetApplicationCharmEmptyStorageDirectivesToCreateNoop(c *tc.C) {
	appUUID := s.createApplication(c, createApplicationArgs{appName: "my-app"})
	_ = s.addUnit(c, coreunit.Name("my-app/0"), appUUID)
	charmUUID := s.createCharm(c, createCharmArgs{name: "foo"})

	err := s.state.SetApplicationCharm(
		c.Context(), appUUID, charmUUID, application.SetCharmStateParams{},
	)
	c.Assert(err, tc.ErrorIsNil)

	var count int
	err = s.DB().QueryRowContext(
		c.Context(),
		"SELECT COUNT(*) FROM unit_storage_directive WHERE charm_uuid = $1",
		charmUUID.String(),
	).Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// createApplication creates a new application in the state with the provided arguments and returns its unique ID.
func (s *applicationRefreshSuite) createApplication(c *tc.C, args createApplicationArgs) coreapplication.UUID {
	appName := args.appName
	if appName == "" {
		appName = "some-app"
	}

	// Create an application with a charm.
	platform := deployment.Platform{
		Channel:      "22.04/stable",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track:  "track",
		Risk:   "stable",
		Branch: "branch",
	}

	originalCharm := charm.Charm{
		Metadata: charm.Metadata{
			Name:          appName,
			Provides:      args.relationMap(c, charm.RoleProvider),
			Requires:      args.relationMap(c, charm.RoleRequirer),
			Peers:         args.relationMap(c, charm.RolePeer),
			ExtraBindings: args.extraBindings,
			Resources:     args.resources,
		},
		Manifest:      s.minimalManifest(c),
		Config:        args.charmConfig,
		ReferenceName: appName,
		Source:        charm.LocalSource,
		Revision:      42,
	}

	appID, _, err := s.state.CreateIAASApplication(c.Context(), appName, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform:          platform,
			Charm:             originalCharm,
			CharmDownloadInfo: nil,
			Channel:           channel,
			Config:            args.applicationConfig,
			Settings: application.ApplicationSettings{
				Trust: args.trust,
			},
			EndpointBindings: args.endpointBindings,
			Resources:        args.appResources,
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) failed to create application %q", appName))
	return appID
}

// createCharm creates a mock Charm instance with provided relation metadata
// and returns it along with a cleanup function.
func (s *applicationRefreshSuite) createCharm(c *tc.C, args createCharmArgs) corecharm.ID {
	source := args.source
	if source == "" {
		source = charm.LocalSource
	}
	ch := charm.Charm{
		Metadata: charm.Metadata{
			Name:          args.name,
			Provides:      args.relationMap(c, charm.RoleProvider),
			Requires:      args.relationMap(c, charm.RoleRequirer),
			Peers:         args.relationMap(c, charm.RolePeer),
			ExtraBindings: args.extraBindings,
			Storage:       args.storage,
			Resources:     args.resources,
		},
		Manifest:      s.minimalManifest(c),
		Config:        args.charmConfig,
		ReferenceName: args.name,
		Source:        source,
		Revision:      43,
	}
	charmUUID, _, err := s.state.AddCharm(c.Context(), ch, nil, false)
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

func (s *applicationRefreshSuite) createPendingResource(
	c *tc.C,
	appName string,
	charmUUID string,
	name string,
	revision *int,
	origin charmresource.Origin,
) string {
	resourceUUID := uuid.MustNewUUID().String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO resource (
    uuid, charm_uuid, charm_resource_name, revision, origin_type_id,
    state_id, created_at
)
SELECT $1, $2, $3, $4, rot.id, rs.id, $5
FROM   resource_origin_type AS rot, resource_state AS rs
WHERE  rot.name = $6
AND    rs.name = 'available'`,
			resourceUUID, charmUUID, name, revision, s.state.clock.Now().UTC(), origin.String(),
		); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO pending_application_resource (resource_uuid, application_name)
VALUES ($1, $2)`, resourceUUID, appName)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return resourceUUID
}

// establishRelationWith creates a new relation between the current application
// and another, created on the fly, based on the given parameters.
func (s *applicationRefreshSuite) establishRelationWith(c *tc.C, currentAppID coreapplication.UUID, relationName string,
	role charm.RelationRole) {
	s.counter++
	// Create relation metadata based on the role.
	relations := []charm.Relation{
		{
			Name:      relationName,
			Role:      role,
			Interface: "test",
			Scope:     charm.ScopeGlobal,
		},
	}

	// Create application args with the appropriate relation type.
	args := createApplicationArgs{
		appName:   fmt.Sprintf("some-other-app-%d", s.counter),
		relations: relations,
	}

	// Create the new application.
	newAppID := s.createApplication(c, args)

	// Create a new relation with a generated UUID and link both applications.
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// Get the application endpoints for both applications
		var origEndpointUUID, newEndpointUUID string

		getEndpointUUIDQuery := `
			SELECT ae.uuid
			FROM application_endpoint AS ae
			JOIN charm_relation AS cr ON ae.charm_relation_uuid = cr.uuid 
			WHERE ae.application_uuid = $1
			AND cr.name = $2
		`
		// Get the endpoint for the original application.
		err := tx.QueryRowContext(ctx, getEndpointUUIDQuery, currentAppID.String(), relationName).Scan(&origEndpointUUID)
		if err != nil {
			return errors.Errorf("getting original endpoint UUID: %w", err)
		}

		// Get the endpoint for the new application.
		err = tx.QueryRowContext(ctx, getEndpointUUIDQuery, newAppID.String(), relationName).Scan(&newEndpointUUID)
		if err != nil {
			return errors.Errorf("getting new endpoint UUID: %w", err)
		}

		// Generate a required uuids.
		relUUID := uuid.MustNewUUID().String()
		endpointUUID1 := uuid.MustNewUUID().String()
		endpointUUID2 := uuid.MustNewUUID().String()

		// Insert the relation.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO relation (uuid, life_id, relation_id, scope_id)
			VALUES ($1, 0, $2, 0)
		`, relUUID, s.counter)
		if err != nil {
			return errors.Errorf("inserting relation: %w", err)
		}

		// Insert relation endpoints for both applications.
		insertRelationEndpointQuery := `
			INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
			VALUES ($1, $2, $3)`
		_, err = tx.ExecContext(ctx, insertRelationEndpointQuery, endpointUUID1, relUUID, origEndpointUUID)
		if err != nil {
			return errors.Errorf("inserting first relation endpoint: %w", err)
		}
		_, err = tx.ExecContext(ctx, insertRelationEndpointQuery, endpointUUID2, relUUID, newEndpointUUID)
		if err != nil {
			return errors.Errorf("inserting second relation endpoint: %w", err)
		}

		return nil
	})

	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationRefreshSuite) establishPeerRelation(c *tc.C, appID coreapplication.UUID, relationName string) {
	s.counter++
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// Get the application endpoint for the application
		var appEndpointUUID string

		getEndpointUUIDQuery := `
			SELECT ae.uuid
			FROM application_endpoint AS ae
			JOIN charm_relation AS cr ON ae.charm_relation_uuid = cr.uuid 
			WHERE ae.application_uuid = $1
			AND cr.name = $2
		`
		// Get the endpoint for the original application.
		err := tx.QueryRowContext(ctx, getEndpointUUIDQuery, appID.String(), relationName).Scan(&appEndpointUUID)
		if err != nil {
			return errors.Errorf("getting original endpoint UUID: %w", err)
		}

		// Generate a required uuids.
		relUUID := uuid.MustNewUUID().String()
		endpointUUID1 := uuid.MustNewUUID().String()

		// Insert the relation.
		_, err = tx.ExecContext(ctx, `
			INSERT INTO relation (uuid, life_id, relation_id, scope_id)
			VALUES ($1, 0, $2, 0)
		`, relUUID, s.counter)
		if err != nil {
			return errors.Errorf("inserting relation: %w", err)
		}

		// Insert relation endpoints for the application.
		insertRelationEndpointQuery := `
			INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
			VALUES ($1, $2, $3)`
		_, err = tx.ExecContext(ctx, insertRelationEndpointQuery, endpointUUID1, relUUID, appEndpointUUID)
		if err != nil {
			return errors.Errorf("inserting first relation endpoint: %w", err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

// createApplicationArgs represents the arguments required to create a
// new application.
type createApplicationArgs struct {
	// appName specifies the name of the application.
	appName string

	// relations define the list of relations associated with the charm.
	relations []charm.Relation

	// extraBindings define the list of extra relations associated with the charm
	extraBindings map[string]charm.ExtraBinding

	// charmConfig defines the config for the charm on this application
	charmConfig charm.Config

	// applicationConfig defines the config for the application
	applicationConfig map[string]application.AddApplicationConfig

	// trust specifies whether the application should be trusted.
	trust bool

	// endpointBindings defines the list of endpoint bindings associated with the
	// application.
	endpointBindings map[string]network.SpaceName

	resources    map[string]charm.Resource
	appResources []application.AddApplicationResourceArg
}

// relationMap processes the relations of a createApplicationArgs instance,
// filtering by role and returning a mapped result.
func (caa createApplicationArgs) relationMap(
	c *tc.C,
	role charm.RelationRole,
) map[string]charm.Relation {
	result := transform.SliceToMap(caa.relations, func(f charm.Relation) (string, charm.Relation) {
		c.Assert(f.Role, tc.Not(tc.Equals), "", tc.Commentf("(Arrange) relation role must not be empty"))
		if f.Role != role {
			return "", charm.Relation{}
		}
		name := f.Name
		if f.Scope == "" {
			f.Scope = charm.ScopeGlobal
		}
		if name == "" {
			name = fmt.Sprintf("rel-%s-%s", f.Role, f.Scope)
		}
		if f.Interface == "" {
			f.Interface = "test"
		}

		return name, charm.Relation{
			Name:      name,
			Role:      f.Role,
			Interface: f.Interface,
			Optional:  f.Optional,
			Limit:     f.Limit,
			Scope:     f.Scope,
		}
	})
	delete(result, "")
	return result
}

// createCharmArgs holds the arguments required for creating a charm in tests, including its relations.
type createCharmArgs struct {
	name   string
	source charm.CharmSource

	// relations define the list of relations associated with the application.
	relations []charm.Relation

	// extraBindings define the list of extra relations associated with the charm
	extraBindings map[string]charm.ExtraBinding

	// charmConfig defines the config for the charm on this application
	charmConfig charm.Config

	// storage defines the storage requirements for the charm
	storage map[string]charm.Storage

	resources map[string]charm.Resource
}

// relationMap processes the relations of a createCharmArgs instance,
// filtering by role and returning a mapped result.
func (cca createCharmArgs) relationMap(
	c *tc.C,
	role charm.RelationRole,
) map[string]charm.Relation {
	result := transform.SliceToMap(cca.relations, func(f charm.Relation) (string, charm.Relation) {
		c.Assert(f.Role, tc.Not(tc.Equals), "", tc.Commentf("(Arrange) relation role must not be empty"))
		if f.Role != role {
			return "", charm.Relation{}
		}
		name := f.Name
		if f.Scope == "" {
			f.Scope = charm.ScopeGlobal
		}
		if name == "" {
			name = fmt.Sprintf("rel-%s-%s", f.Role, f.Scope)
		}
		if f.Interface == "" {
			f.Interface = "test"
		}

		return name, charm.Relation{
			Name:      name,
			Role:      f.Role,
			Interface: f.Interface,
			Optional:  f.Optional,
			Limit:     f.Limit,
			Scope:     f.Scope,
		}
	})
	delete(result, "")
	return result
}

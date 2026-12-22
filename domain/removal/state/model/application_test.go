// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/juju/collections/set"
	"github.com/juju/collections/transform"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/devices"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	corenetwork "github.com/juju/juju/core/network"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/relation"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type applicationSuite struct {
	baseSuite
}

func TestApplicationSuite(t *testing.T) {
	tc.Run(t, &applicationSuite{})
}

func (s *applicationSuite) TestApplicationExistsTrue(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)
}

func (s *applicationSuite) TestApplicationExistsFalse(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.ApplicationExists(c.Context(), "not-today-henry")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *applicationSuite) TestApplicationExistsRemoteApplicationOfferer(c *tc.C) {
	appUUID, _ := s.createRemoteApplicationOfferer(c, "foo")

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Check(err, tc.ErrorIs, removalerrors.ApplicationIsRemoteOfferer)
	c.Check(exists, tc.Equals, false)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeNormalSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// We don't have any units, so we expect an empty slice for both unit and
	// machine UUIDs.
	c.Check(artifacts.IsEmpty(), tc.Equals, true)

	// Unit had life "alive" and should now be "dying".
	row := s.DB().QueryRow("SELECT life_id FROM application where uuid = ?", appUUID.String())
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeNormalSuccessWithAliveUnitsCascadedStorage(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)

	allUnitUUIDs, allMachineUUIDs := s.getAllUnitAndMachineUUIDs(c)
	c.Assert(allUnitUUIDs, tc.HasLen, 2)
	c.Assert(allMachineUUIDs, tc.HasLen, 2)

	ctx := c.Context()
	db := s.DB()

	// Add storage to one of the units.
	_, err := db.ExecContext(
		ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES ('pool-uuid', 'pool', 'whatever')")
	c.Assert(err, tc.ErrorIsNil)

	inst := `
INSERT INTO storage_instance (
	uuid, storage_id, storage_pool_uuid, requested_size_mib, charm_name, storage_name, life_id, storage_kind_id
)
VALUES ('instance-uuid', 'does-not-matter', 'pool-uuid', 100, 'charm-name', 'storage-name', 0, 0)`
	_, err = db.ExecContext(ctx, inst)
	c.Assert(err, tc.ErrorIsNil)

	attach := `
INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id)
VALUES ('storage-attachment-uuid', 'instance-uuid', ?, 0)`
	_, err = db.ExecContext(ctx, attach, allUnitUUIDs[0])
	c.Assert(err, tc.ErrorIsNil)

	owned := "INSERT INTO storage_unit_owner (storage_instance_uuid, unit_uuid) VALUES ('instance-uuid', ?)"
	_, err = db.ExecContext(ctx, owned, allUnitUUIDs[0])
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Perform the ensure operation with destroyStorage.
	artifacts, err := st.EnsureApplicationNotAliveCascade(ctx, appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(artifacts.RelationUUIDs, tc.HasLen, 0)
	s.checkUnitContents(c, artifacts.UnitUUIDs, allUnitUUIDs)
	s.checkMachineContents(c, artifacts.MachineUUIDs, allMachineUUIDs)
	c.Check(artifacts.StorageAttachmentUUIDs, tc.DeepEquals, []string{"storage-attachment-uuid"})

	s.checkApplicationDyingState(c, appUUID)
	s.checkUnitDyingState(c, allUnitUUIDs)
	s.checkMachineDyingState(c, allMachineUUIDs)

	// Storage attachment should be "dying".
	row := db.QueryRowContext(ctx, "SELECT life_id FROM storage_attachment WHERE uuid = 'storage-attachment-uuid'")
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))

	// Storage instance should be "dying".
	row = db.QueryRowContext(ctx, "SELECT life_id FROM storage_instance WHERE uuid = 'instance-uuid'")
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeNormalSuccessWithAliveAndDyingUnits(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)

	allUnitUUIDs, allMachineUUIDs := s.getAllUnitAndMachineUUIDs(c)
	c.Assert(allUnitUUIDs, tc.HasLen, 3)
	c.Assert(allMachineUUIDs, tc.HasLen, 3)

	// Update one of the units and its associated machine to be "dying". This
	// will simulate a scenario that someone did `juju remove-unit` on one of
	// the units and then `juju remove-application` was called.
	_, err := s.DB().Exec(`UPDATE unit SET life_id = 1 WHERE uuid = ?`, allUnitUUIDs[0].String())
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().Exec(`UPDATE machine SET life_id = 1 WHERE uuid = ?`, allMachineUUIDs[0].String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(artifacts.RelationUUIDs, tc.HasLen, 0)
	// Dying children should be returned too so retries can re-schedule them.
	s.checkUnitContents(c, artifacts.UnitUUIDs, allUnitUUIDs)
	// All machine UUIDs are returned, including the already-dying one,
	// so retries can re-schedule child removal jobs.
	s.checkMachineContents(c, artifacts.MachineUUIDs, allMachineUUIDs)

	s.checkApplicationDyingState(c, appUUID)
	s.checkUnitDyingState(c, allUnitUUIDs)
	// Only the previously-alive machines were transitioned by this call.
	aliveMachineUUIDs := allMachineUUIDs[1:]
	s.checkMachineDyingState(c, aliveMachineUUIDs)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeReturnsDedupedCharmUUIDs(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 3)
	currentCharmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	oldCharmUUID := s.createBareCharm(c, true, s.now.Add(-time.Hour))

	// Model an application upgrade where some units still use the old charm.
	_, err := s.DB().ExecContext(c.Context(), `
UPDATE unit SET charm_uuid = ? WHERE uuid IN (?, ?)`,
		oldCharmUUID, unitUUIDs[0].String(), unitUUIDs[1].String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	firstArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(firstArtifacts.CharmUUIDs, tc.HasLen, 2)
	c.Check(firstArtifacts.CharmUUIDs, tc.SameContents, []string{currentCharmUUID, oldCharmUUID})

	// Every dying unit returns its charm on a retry. The application result
	// must still contain each charm only once.
	secondArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(secondArtifacts.CharmUUIDs, tc.HasLen, 2)
	c.Check(secondArtifacts.CharmUUIDs, tc.DeepEquals, firstArtifacts.CharmUUIDs)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeNormalSuccessWithAliveAndDyingUnitsWithLastMachine(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)
	_, _, err := svc.AddIAASUnits(c.Context(), "some-app", applicationservice.AddIAASUnitArg{
		AddUnitArg: applicationservice.AddUnitArg{
			Placement: instance.MustParsePlacement("0"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	allUnitUUIDs, allMachineUUIDs := s.getAllUnitAndMachineUUIDs(c)
	c.Assert(allUnitUUIDs, tc.HasLen, 3)
	c.Assert(allMachineUUIDs, tc.HasLen, 3)

	// There should be a unit with the same placement as the machine.
	uniqueMachineUUIDs := removeDuplicates(allMachineUUIDs)
	c.Assert(uniqueMachineUUIDs, tc.HasLen, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(artifacts.RelationUUIDs, tc.HasLen, 0)
	s.checkUnitContents(c, artifacts.UnitUUIDs, allUnitUUIDs)
	s.checkMachineContents(c, artifacts.MachineUUIDs, uniqueMachineUUIDs)

	s.checkApplicationDyingState(c, appUUID)
	s.checkUnitDyingState(c, allUnitUUIDs)
	s.checkMachineDyingState(c, uniqueMachineUUIDs)
}

// Ensure that if another application is using the machine, it will not be
// set to dying.
func (s *applicationSuite) TestEnsureApplicationOnMultipleMachines(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "foo",
		applicationservice.AddIAASUnitArg{},
	)
	appUUID2 := s.createIAASApplication(c, svc, "bar",
		applicationservice.AddIAASUnitArg{
			AddUnitArg: applicationservice.AddUnitArg{
				Placement: instance.MustParsePlacement("0"),
			},
		},
	)

	allUnitUUIDs, allMachineUUIDs := s.getAllUnitAndMachineUUIDs(c)
	c.Assert(allUnitUUIDs, tc.HasLen, 2)
	c.Assert(allMachineUUIDs, tc.HasLen, 2)

	// There should be a unit with the same placement as the machine.
	uniqueMachineUUIDs := removeDuplicates(allMachineUUIDs)
	c.Assert(uniqueMachineUUIDs, tc.HasLen, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID1.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	app1UnitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	app2UnitUUIDs := s.getAllUnitUUIDs(c, appUUID2)

	c.Check(artifacts.RelationUUIDs, tc.HasLen, 0)
	s.checkUnitContents(c, artifacts.UnitUUIDs, app1UnitUUIDs)
	c.Check(artifacts.MachineUUIDs, tc.HasLen, 0)

	s.checkApplicationDyingState(c, appUUID1)

	var (
		count int
		uuid  string
	)

	// There should be one unit that is alive (from app2), and one that is dying
	// (from app1).
	row := s.DB().QueryRow("SELECT COUNT(*), uuid FROM unit WHERE life_id = 0")
	err = row.Scan(&count, &uuid)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Check(uuid, tc.Equals, app2UnitUUIDs[0].String())

	row = s.DB().QueryRow("SELECT COUNT(*), uuid FROM unit WHERE life_id != 0")
	err = row.Scan(&count, &uuid)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Check(uuid, tc.Equals, app1UnitUUIDs[0].String())

	// The machine is being used by another application, so it should be
	// still alive.
	row = s.DB().QueryRow("SELECT COUNT(*) FROM machine WHERE life_id = 0")
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)

	// Ensure that there are no other machines that are not alive.
	row = s.DB().QueryRow("SELECT COUNT(*) FROM machine WHERE life_id != 0")
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeNormalSuccessWithRelations(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1")
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	_, _, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(artifacts.RelationUUIDs, tc.HasLen, 1)
	c.Check(artifacts.UnitUUIDs, tc.HasLen, 0)
	c.Check(artifacts.MachineUUIDs, tc.HasLen, 0)

	// Check the relation is no longer alive.
	var count int
	row := s.DB().QueryRow("SELECT COUNT(*) FROM relation WHERE life_id = 0")
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestEnsureApplicationNotAliveCascadePeerRelation checks that a peer
// relation becomes dying with its application, but is not returned for
// scheduling, on the first call or on a retry.
func (s *applicationSuite) TestEnsureApplicationNotAliveCascadePeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)
	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), relation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	peerUUID := s.getPeerRelationUUID(c, appUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(artifacts.RelationUUIDs, tc.DeepEquals, []string{relUUID.String()})

	s.checkRelationLife(c, relUUID, life.Dying)
	s.checkRelationLife(c, peerUUID, life.Dying)

	artifacts, err = st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(artifacts.RelationUUIDs, tc.DeepEquals, []string{relUUID.String()})
}

// TestEnsureApplicationNotAliveCascadeOnlyPeerRelation checks that an
// application whose only relation is a peer relation cascades nothing.
func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeOnlyPeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	peerUUID := s.getPeerRelationUUID(c, appUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(artifacts.IsEmpty(), tc.IsTrue)

	s.checkRelationLife(c, peerUUID, life.Dying)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeDyingSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	artifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// We don't have any units, so we expect an empty slice for both unit and
	// machine UUIDs.
	c.Check(artifacts.IsEmpty(), tc.Equals, true)

	// Unit was already "dying" and should be unchanged.
	row := s.DB().QueryRow("SELECT life_id FROM application where uuid = ?", appUUID.String())
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeRetryReturnsDyingArtifacts(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	firstArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(firstArtifacts.RelationUUIDs, tc.HasLen, 0)
	c.Check(firstArtifacts.UnitUUIDs, tc.HasLen, 1)
	c.Check(firstArtifacts.MachineUUIDs, tc.HasLen, 1)

	secondArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(secondArtifacts.RelationUUIDs, tc.DeepEquals, firstArtifacts.RelationUUIDs)
	c.Check(secondArtifacts.UnitUUIDs, tc.DeepEquals, firstArtifacts.UnitUUIDs)
	// Machine UUIDs are still returned on retries so child removal
	// jobs can be re-scheduled.
	c.Check(secondArtifacts.MachineUUIDs, tc.SameContents, firstArtifacts.MachineUUIDs)

	s.checkApplicationDyingState(c, appUUID)
	s.checkUnitDyingState(c, s.getAllUnitUUIDs(c, appUUID))
	_, allMachineUUIDs := s.getAllUnitAndMachineUUIDs(c)
	s.checkMachineDyingState(c, allMachineUUIDs)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeRetryReturnsDyingRelations(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1")
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	_, _, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	firstArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(firstArtifacts.RelationUUIDs, tc.HasLen, 1)
	c.Check(firstArtifacts.UnitUUIDs, tc.HasLen, 0)
	c.Check(firstArtifacts.MachineUUIDs, tc.HasLen, 0)

	secondArtifacts, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(secondArtifacts, tc.DeepEquals, firstArtifacts)

	row := s.DB().QueryRowContext(c.Context(), "SELECT life_id FROM relation WHERE uuid = ?", firstArtifacts.RelationUUIDs[0])
	var relationLife life.Life
	err = row.Scan(&relationLife)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationLife, tc.Equals, life.Dying)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeRetryReturnsDyingStorageArtifacts(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	allUnitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(allUnitUUIDs, tc.HasLen, 1)

	ctx := c.Context()
	db := s.DB()

	_, err := db.ExecContext(
		ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES ('pool-uuid', 'pool', 'whatever')",
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = db.ExecContext(ctx, `
INSERT INTO storage_instance (
	uuid, storage_id, storage_pool_uuid, requested_size_mib, charm_name, storage_name, life_id, storage_kind_id
)
VALUES ('instance-uuid', 'does-not-matter', 'pool-uuid', 100, 'charm-name', 'storage-name', 0, 0)`)
	c.Assert(err, tc.ErrorIsNil)

	_, err = db.ExecContext(ctx, `
INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id)
VALUES ('storage-attachment-uuid', 'instance-uuid', ?, 0)`, allUnitUUIDs[0])
	c.Assert(err, tc.ErrorIsNil)

	_, err = db.ExecContext(ctx,
		"INSERT INTO storage_unit_owner (storage_instance_uuid, unit_uuid) VALUES ('instance-uuid', ?)",
		allUnitUUIDs[0],
	)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	firstArtifacts, err := st.EnsureApplicationNotAliveCascade(ctx, appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(firstArtifacts.StorageAttachmentUUIDs, tc.DeepEquals, []string{"storage-attachment-uuid"})
	c.Check(firstArtifacts.StorageInstanceUUIDs, tc.DeepEquals, []string{"instance-uuid"})

	secondArtifacts, err := st.EnsureApplicationNotAliveCascade(ctx, appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(secondArtifacts.StorageAttachmentUUIDs, tc.DeepEquals, firstArtifacts.StorageAttachmentUUIDs)
	c.Check(secondArtifacts.StorageInstanceUUIDs, tc.DeepEquals, firstArtifacts.StorageInstanceUUIDs)
	c.Check(secondArtifacts.UnitUUIDs, tc.DeepEquals, firstArtifacts.UnitUUIDs)
	// Machine UUIDs are still returned on retries so child removal
	// jobs can be re-scheduled.
	c.Check(secondArtifacts.MachineUUIDs, tc.SameContents, firstArtifacts.MachineUUIDs)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCascadeOfferConnections(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")
	offerUUID := s.createOfferForApplication(c, appUUID, "some-offer")
	s.createRemoteApplicationConsumer(c, "some-remote-app", offerUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.EnsureApplicationNotAliveCascade(c.Context(), appUUID.String(), false)
	// Offer connections should NOT block application removal.
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestEnsureApplicationNotAliveCaadeNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.EnsureApplicationNotAliveCascade(c.Context(), "some-application-uuid", false)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestApplicationRemovalNormalSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.ApplicationScheduleRemoval(
		c.Context(), "removal-uuid", appUUID.String(), false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal where uuid = ?",
		"removal-uuid",
	)
	var (
		removalTypeID int
		rUUID         string
		force         bool
		scheduledFor  time.Time
	)
	err = row.Scan(&removalTypeID, &rUUID, &force, &scheduledFor)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(removalTypeID, tc.Equals, 2)
	c.Check(rUUID, tc.Equals, appUUID.String())
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *applicationSuite) TestApplicationRemovalNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.ApplicationScheduleRemoval(
		c.Context(), "removal-uuid", "some-application-uuid", true, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	// It doesn't matter that the application does not exist.
	// We rely on the worker to handle that fact.
	row := s.DB().QueryRow(`
SELECT t.name, r.entity_uuid, r.force, r.scheduled_for
FROM   removal r JOIN removal_type t ON r.removal_type_id = t.id
where  r.uuid = ?`, "removal-uuid",
	)

	var (
		removalType  string
		rUUID        string
		force        bool
		scheduledFor time.Time
	)
	err = row.Scan(&removalType, &rUUID, &force, &scheduledFor)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(removalType, tc.Equals, "application")
	c.Check(rUUID, tc.Equals, "some-application-uuid")
	c.Check(force, tc.Equals, true)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *applicationSuite) TestGetApplicationLifeSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	s.advanceApplicationLife(c, appUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetApplicationLife(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *applicationSuite) TestGetApplicationLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetApplicationLife(c.Context(), "some-application-uuid")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *applicationSuite) TestMarkApplicationAsDead(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")

	s.advanceApplicationLife(c, appUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkApplicationAsDead(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	l, err := st.GetApplicationLife(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dead)
}

func (s *applicationSuite) TestGetApplicationUnitAndRelationCountWithUnits(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	s.advanceApplicationLife(c, appUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	unitCount, relationCount, err := st.GetApplicationUnitAndRelationCount(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitCount, tc.Equals, 1)
	c.Check(relationCount, tc.Equals, 0)
}

func (s *applicationSuite) TestGetApplicationUnitAndRelationCountWithRelations(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1")
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)
	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), relation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.advanceApplicationLife(c, appUUID, life.Dying)
	s.advanceRelationLife(c, relUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	unitCount, relationCount, err := st.GetApplicationUnitAndRelationCount(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitCount, tc.Equals, 0)
	c.Check(relationCount, tc.Equals, 1)
}

// TestGetApplicationUnitAndRelationCountPeerRelation checks that a peer
// relation is counted while it is alive, but not once it is dying.
func (s *applicationSuite) TestGetApplicationUnitAndRelationCountPeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	peerUUID := s.getPeerRelationUUID(c, appUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, relationCount, err := st.GetApplicationUnitAndRelationCount(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationCount, tc.Equals, 1)

	s.advanceRelationLife(c, peerUUID, life.Dying)

	_, relationCount, err = st.GetApplicationUnitAndRelationCount(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationCount, tc.Equals, 0)
}

// TestGetApplicationUnitAndRelationCountDyingNonPeerRelation checks that a
// dying relation that is not a peer relation is still counted.
func (s *applicationSuite) TestGetApplicationUnitAndRelationCountDyingNonPeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)
	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), relation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.advanceRelationLife(c, relUUID, life.Dying)
	s.advanceRelationLife(c, s.getPeerRelationUUID(c, appUUID), life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, relationCount, err := st.GetApplicationUnitAndRelationCount(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationCount, tc.Equals, 1)
}

// TestDeleteApplicationDeletesDyingPeerRelation checks that deleting an
// application also deletes its dying peer relation.
func (s *applicationSuite) TestDeleteApplicationDeletesDyingPeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	// The peer relation of another application must be left alone.
	otherAppUUID := s.createIAASApplicationWithCharm(c, appSvc, "app2", &stubCharm{name: "test-charm", peers: true})
	peerUUID := s.getPeerRelationUUID(c, appUUID)
	otherPeerUUID := s.getPeerRelationUUID(c, otherAppUUID)

	s.advanceApplicationLife(c, appUUID, life.Dead)
	s.advanceRelationLife(c, peerUUID, life.Dying)
	s.advanceRelationLife(c, otherPeerUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	exists, err = st.RelationExists(c.Context(), peerUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	s.checkRelationLife(c, otherPeerUUID, life.Dying)
}

// TestDeleteApplicationWithForceDeletesDyingPeerRelation checks that a forced
// deletion of an application that is still dying also deletes its dying
// peer relation.
func (s *applicationSuite) TestDeleteApplicationWithForceDeletesDyingPeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	peerUUID := s.getPeerRelationUUID(c, appUUID)

	s.advanceApplicationLife(c, appUUID, life.Dying)
	s.advanceRelationLife(c, peerUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Without force, a dying application is not deleted,
	// and its peer relation is left in place.
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.EntityNotDead)
	s.checkRelationLife(c, peerUUID, life.Dying)

	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	exists, err = st.RelationExists(c.Context(), peerUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)
}

// TestDeleteApplicationAlivePeerRelation checks that an application is not
// deleted while its peer relation is still alive.
func (s *applicationSuite) TestDeleteApplicationAlivePeerRelation(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplicationWithCharm(c, appSvc, "app1", &stubCharm{name: "test-charm", peers: true})
	peerUUID := s.getPeerRelationUUID(c, appUUID)

	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasRelations)

	s.checkRelationLife(c, peerUUID, life.Alive)
}

func (s *applicationSuite) TestDeleteIAASApplication(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")

	s.checkApplicationSequence(c, "some-app", 0)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.checkNoApplicationSequence(c, "some-app")
}

// TestDeleteIAASApplicationExposed verifies that an application exposed on
// all endpoints can be deleted.
func (s *applicationSuite) TestDeleteIAASApplicationExposed(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")

	err := svc.MergeExposeSettings(c.Context(), "some-app", map[string]application.ExposedEndpoint{
		"": {
			ExposeToSpaceIDs: set.NewStrings(corenetwork.AlphaSpaceId.String()),
			ExposeToCIDRs:    set.NewStrings("10.0.0.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)
}

func (s *applicationSuite) TestDeleteIAASApplicationWithUnits(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	s.checkApplicationSequence(c, "some-app", 1)
	s.advanceUnitLife(c, unitUUIDs[0], life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// This should fail because the application has units.
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasUnits)

	// Delete any units associated with the application.
	err = st.DeleteUnit(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Now we can delete the application.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteIAASApplicationWithForce(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	// We always expect the unit to be at least "dying" before deletion.
	// Otherwise, this is a programmatic error.
	s.advanceUnitLife(c, unitUUIDs[0], life.Dying)
	s.advanceApplicationLife(c, appUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Without force, this should fail because the application is not dead.
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, removalerrors.EntityNotDead)

	// With force, the dead-state gate is skipped, but it still fails
	// because the unit has not been removed yet.
	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasUnits)

	// Delete the unit first.
	err = st.DeleteUnit(c.Context(), unitUUIDs[0].String(), true)
	c.Assert(err, tc.ErrorIsNil)

	// Now we can force-delete the application (without needing to mark dead).
	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteIAASApplicationWithUnitsWithForce(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	s.advanceUnitLife(c, unitUUIDs[0], life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// This should fail because the application still has units, even when
	// forcing. Units are removed by their own removal jobs, so the
	// application must wait for them to complete.
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasUnits)

	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasUnits)

	// Delete the unit first.
	err = st.DeleteUnit(c.Context(), unitUUIDs[0].String(), true)
	c.Assert(err, tc.ErrorIsNil)

	// Now we can delete the application.
	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteIAASApplicationWithRelations(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1")
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)
	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), relation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.advanceApplicationLife(c, appUUID, life.Dead)
	s.advanceRelationLife(c, relUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// This should fail because the application has units.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationHasRelations)

	// Delete any relations associated with the application.
	err = st.DeleteRelation(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Now we can delete the application.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *applicationSuite) TestDeleteIAASApplicationMultipleRemovesCharm(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "foo",
		applicationservice.AddIAASUnitArg{},
	)
	appUUID2 := s.createIAASApplication(c, svc, "bar")
	charmUUID1 := s.getCharmUUIDForApplication(c, appUUID1.String())
	charmUUID2 := s.getCharmUUIDForApplication(c, appUUID2.String())

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	s.advanceUnitLife(c, unitUUIDs[0], life.Dead)
	s.advanceApplicationLife(c, appUUID1, life.Dead)
	s.advanceApplicationLife(c, appUUID2, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Delete any units associated with the application.
	err := st.DeleteUnit(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Now we can delete the application.
	err = st.DeleteApplication(c.Context(), appUUID1.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID1)
	c.Assert(err, tc.ErrorIsNil)

	s.checkCharmsCount(c, 1)

	// Now we can delete the application and the charm should be removed as
	// well.
	err = st.DeleteApplication(c.Context(), appUUID2.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID2)
	c.Assert(err, tc.ErrorIsNil)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteCAASApplication(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app", applicationservice.AddUnitArg{})
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	s.advanceUnitLife(c, unitUUIDs[0], life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Delete any units associated with the application.
	err := st.DeleteUnit(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// The application should be gone.
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteCAASApplicationWithK8sService(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app")

	err := svc.UpdateK8sService(c.Context(), "some-app", "provider-id", corenetwork.ProviderAddresses{
		{
			MachineAddress: corenetwork.MachineAddress{
				Value:      "10.0.0.1/8",
				ConfigType: corenetwork.ConfigStatic,
				Type:       corenetwork.IPv4Address,
				Scope:      corenetwork.ScopeCloudLocal,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	// Capture the net node UUID before deletion so we can verify it is removed.
	var netNodeUUID string
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT net_node_uuid FROM k8s_service WHERE application_uuid = ?", appUUID.String(),
	).Scan(&netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// DeleteApplication handles cloud service cleanup internally.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// Verify the net node and cloud service rows were cleaned up, not orphaned.
	var count int
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT COUNT(*) FROM net_node WHERE uuid = ?", netNodeUUID,
	).Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0, tc.Commentf("net_node should be deleted"))

	err = s.DB().QueryRowContext(c.Context(),
		"SELECT COUNT(*) FROM k8s_service WHERE application_uuid = ?", appUUID.String(),
	).Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0, tc.Commentf("k8s_service should be deleted"))
}

func (s *applicationSuite) TestDeleteCAASApplicationWithoutK8sService(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app")

	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *applicationSuite) TestDeleteCAASApplicationWithUnit(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app", applicationservice.AddUnitArg{})

	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorMatches, `.*still has 1 unit.*`)
}

// TestDeleteApplicationNotWipingDevices is a regression test for where deleting an application
// would wipe the device_constraint_attribute table.
func (s *applicationSuite) TestDeleteApplicationNotWipingDeviceConstraints(c *tc.C) {
	svc := s.setupApplicationService(c)
	app1ID, err := svc.CreateIAASApplication(c.Context(), "app1", &stubCharm{name: "test-charm"}, corecharm.Origin{
		Source: corecharm.CharmHub,
		Platform: corecharm.Platform{
			Channel:      "24.04",
			OS:           "ubuntu",
			Architecture: "amd64",
		},
	}, applicationservice.AddApplicationArgs{
		ReferenceName: "app1",
		DownloadInfo: &charm.DownloadInfo{
			Provenance:  charm.ProvenanceDownload,
			DownloadURL: "http://example.com",
		},
		ResolvedResources: applicationservice.ResolvedResources{{
			Name:     "buzz",
			Revision: new(42),
			Origin:   charmresource.OriginStore,
		}},
		Devices: map[string]devices.Constraints{
			"bitcoinminer": {
				Type:  "nvidia.com/gpu",
				Count: 10,
				Attributes: map[string]string{
					"model": "tesla",
				},
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	_, err = svc.CreateIAASApplication(c.Context(), "app2", &stubCharm{name: "test-charm"}, corecharm.Origin{
		Source: corecharm.CharmHub,
		Platform: corecharm.Platform{
			Channel:      "24.04",
			OS:           "ubuntu",
			Architecture: "amd64",
		},
	}, applicationservice.AddApplicationArgs{
		ReferenceName: "app2",
		DownloadInfo: &charm.DownloadInfo{
			Provenance:  charm.ProvenanceDownload,
			DownloadURL: "http://example.com",
		},
		ResolvedResources: applicationservice.ResolvedResources{{
			Name:     "buzz",
			Revision: new(42),
			Origin:   charmresource.OriginStore,
		}},
		Devices: map[string]devices.Constraints{
			"bitcoinminer": {
				Type:  "nvidia.com/gpu",
				Count: 20,
				Attributes: map[string]string{
					"model": "tesla",
				},
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.advanceApplicationLife(c, app1ID, life.Dead)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), app1ID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetApplicationLife(c.Context(), "app1")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)

	devices, err := svc.GetDeviceConstraints(c.Context(), "app2")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(devices, tc.HasLen, 1)
	c.Check(devices["bitcoinminer"].Count, tc.Equals, 20)
	c.Check(devices["bitcoinminer"].Attributes, tc.DeepEquals, map[string]string{
		"model": "tesla",
	})
}

func (s *applicationSuite) TestDeleteApplicationWithObjectstoreResource(c *tc.C) {
	// Arrange: Two apps that share a resource object
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)

	resourceUUID := s.getAppResourceUUID(c, appUUID)

	// Arrange: Manually create a resource object store entry
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
	_, err := s.DB().Exec("INSERT INTO object_store_metadata (uuid, sha_384, sha_256, size) VALUES (?, ?, ?, ?)",
		objectStoreUUID.String(), "sha384", "sha256", 42)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO object_store_metadata_path (metadata_uuid, path) VALUES (?, ?)",
		objectStoreUUID.String(), "/path/to/resource")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO object_store_placement (uuid, node_id) VALUES (?, 0)", objectStoreUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO resource_file_store (resource_uuid, store_uuid, size, sha384) VALUES (?, ?, ?, ?)",
		resourceUUID, objectStoreUUID.String(), 42, "sha_384")
	c.Assert(err, tc.ErrorIsNil)

	// Act: Delete the application
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The application is deleted
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	var count int
	row := s.DB().QueryRow("SELECT COUNT(*) FROM object_store_placement WHERE uuid = ?", objectStoreUUID.String())
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)

	// Assert: The resource object store entry is deleted
	row = s.DB().QueryRow("SELECT COUNT(*) FROM object_store_metadata WHERE uuid = ?", objectStoreUUID.String())
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestDeleteApplicationWithADanglingResource ensures that application removal
// does not fail if there is a resource that is not linked to an application_resource,
// but references a charm_uuid.
func (s *applicationSuite) TestDeleteApplicationWithADanglingResource(c *tc.C) {
	// Arrange: One application with a dangling resource.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)

	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO resource (uuid, charm_uuid, charm_resource_name, revision,
       origin_type_id, state_id, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, "1", charmUUID, "buzz", 1, 0, 0, time.Now())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act: Delete the application
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteOrphanedResources(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The application is deleted
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteOrphanedResourcesRetainsApplicationResource(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	resourceUUID := s.getAppResourceUUID(c, appUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.DeleteOrphanedResources(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	s.checkResourceExists(c, resourceUUID)
}

func (s *applicationSuite) TestDeleteOrphanedResourcesRetainsPendingApplicationResource(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	resourceUUID := s.getAppResourceUUID(c, appUUID)

	_, err := s.DB().ExecContext(c.Context(), `
DELETE FROM application_resource WHERE resource_uuid = ?`, resourceUUID)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO pending_application_resource (resource_uuid, application_name)
VALUES (?, 'pending-app')`, resourceUUID)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteOrphanedResources(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	s.checkResourceExists(c, resourceUUID)
}

func (s *applicationSuite) TestDeleteOrphanedResourcesRetainsUnitResource(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app", applicationservice.AddIAASUnitArg{})
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())

	var resourceUUID, resourceName, unitUUID string
	err := s.DB().QueryRowContext(c.Context(), `
SELECT r.uuid, r.charm_resource_name, u.uuid
FROM   resource AS r
JOIN   application_resource AS ar ON ar.resource_uuid = r.uuid
JOIN   unit AS u ON u.application_uuid = ar.application_uuid
WHERE  ar.application_uuid = ?
AND    r.state_id = 0`, appUUID).Scan(&resourceUUID, &resourceName, &unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO unit_resource (resource_uuid, unit_uuid, charm_resource_name, added_at)
VALUES (?, ?, ?, ?)`, resourceUUID, unitUUID, resourceName, time.Now().UTC())
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
DELETE FROM application_resource WHERE resource_uuid = ?`, resourceUUID)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteOrphanedResources(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	s.checkResourceExists(c, resourceUUID)
}

func (s *applicationSuite) TestDeleteCharmIfUnsedAfterApplicationDeletion(c *tc.C) {
	// Arrange: One application with a charm.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())

	// Act: Delete the application and delete the charm
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The application is deleted and the charm is deleted
	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)
	s.checkNoCharmsExist(c)
}

func (s *applicationSuite) TestDeleteCharmIfUnsedBeforeApplicationDeletion(c *tc.C) {
	// Arrange: One application with a charm.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())

	// Act: Delete the charm before deleting the application.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.DeleteCharmIfUnused(c.Context(), charmUUID)

	// Assert: delete charm shouldn't return an error because the reference count
	// is 1 (the application).
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestDeleteCharmReturnConstraintError(c *tc.C) {
	// Arrange: One application with a charm. And create an unexpected external
	// reference to the charm to simulate a missing foreign key constraint error.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS charm_external_reference (
			uuid TEXT PRIMARY KEY,
			charm_uuid TEXT,
			created_at DATETIME,
			FOREIGN KEY(charm_uuid) REFERENCES charm(uuid)
		)`)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
		INSERT INTO charm_external_reference (uuid, charm_uuid, created_at)
		VALUES (?, ?, ?)`, "dangling-charm-ref-1", charmUUID, time.Now())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act: Try to delete the charm without deleting the application first.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)

	// Assert: delete charm should return a ConstraintError.
	c.Assert(err, tc.ErrorMatches, ".*FOREIGN KEY constraint failed.*")
}

func (s *applicationSuite) TestDeleteCharmIfUnusedWithAnnotation(c *tc.C) {
	// Arrange: One application with a charm that has an annotation.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	_, err := s.DB().Exec(`
INSERT INTO annotation_charm (uuid, key, value) VALUES (?, ?, ?)`,
		charmUUID, "key", "value")
	c.Assert(err, tc.ErrorIsNil)

	// Act: Delete the application and delete the charm.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The charm and its annotation are deleted.
	s.checkNoCharmsExist(c)
	row := s.DB().QueryRow("SELECT COUNT(*) FROM annotation_charm WHERE uuid = ?", charmUUID)
	var count int
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationSuite) TestDeleteCharmIfUnusedWithScriptlets(c *tc.C) {
	// Arrange: One application with a charm that has scriptlets.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID, life.Dead)
	charmUUID := s.getCharmUUIDForApplication(c, appUUID.String())
	for _, scriptlet := range []struct {
		path    string
		content string
	}{
		{path: "hook.star", content: "load hook"},
		{path: "status.star", content: "set status"},
	} {
		_, err := s.DB().Exec(`
INSERT INTO charm_scriptlet (charm_uuid, path, content) VALUES (?, ?, ?)`,
			charmUUID, scriptlet.path, scriptlet.content)
		c.Assert(err, tc.ErrorIsNil)
	}

	// Act: Delete the application and delete the charm.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The charm and its scriptlets are deleted.
	s.checkNoCharmsExist(c)
	row := s.DB().QueryRow("SELECT COUNT(*) FROM charm_scriptlet WHERE charm_uuid = ?", charmUUID)
	var count int
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *applicationSuite) TestGetApplicationName(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	applicationName, err := st.GetApplicationName(c.Context(), appUUID.String())

	c.Assert(err, tc.ErrorIsNil)
	c.Check(applicationName, tc.Equals, "some-app")
}

func (s *applicationSuite) TestGetApplicationNameNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetApplicationName(c.Context(), "some-application-uuid")

	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *applicationSuite) TestGetCharmForApplication(c *tc.C) {
	// Arrange: One application with a charm.
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "some-app")
	expectedCharmUUID := s.getCharmUUIDForApplication(c, appUUID.String())

	// Act: Get the charm for the application.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	charmUUID, err := st.GetCharmForApplication(c.Context(), appUUID.String())

	// Assert: The charm UUID is correct.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, expectedCharmUUID)
}

func (s *applicationSuite) TestGetCharmForApplicationNotFound(c *tc.C) {
	// Act: Get the charm for a non-existent application.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	charmUUID, err := st.GetCharmForApplication(c.Context(), "some-application-uuid")

	// Assert: The application is not found. Error is nil and charmUUID is empty.
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(charmUUID, tc.Equals, "")
}

func (s *applicationSuite) TestDeleteApplicationWithSharedObjectstoreResource(c *tc.C) {
	// Arrange: Two apps that share a resource object store entry
	appSvc := s.setupApplicationService(c)

	appUUID1 := s.createIAASApplication(c, appSvc, "some-app")
	s.advanceApplicationLife(c, appUUID1, life.Dead)
	appUUID2 := s.createIAASApplication(c, appSvc, "other-app")
	s.advanceApplicationLife(c, appUUID2, life.Dead)

	app1ResourceUUID := s.getAppResourceUUID(c, appUUID1)
	app2ResourceUUID := s.getAppResourceUUID(c, appUUID2)

	// Arrange: Manually create a resource object store entry
	// NOTE: We only add one, since resources can share the same object store entry
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)
	_, err := s.DB().Exec("INSERT INTO object_store_metadata (uuid, sha_384, sha_256, size) VALUES (?, ?, ?, ?)",
		objectStoreUUID.String(), "sha384", "sha256", 42)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO object_store_metadata_path (metadata_uuid, path) VALUES (?, ?)",
		objectStoreUUID.String(), "/path/to/resource")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO object_store_metadata_path (metadata_uuid, path) VALUES (?, ?)",
		objectStoreUUID.String(), "/path/to/resource2")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO resource_file_store (resource_uuid, store_uuid, size, sha384) VALUES (?, ?, ?, ?)",
		app1ResourceUUID, objectStoreUUID.String(), 42, "sha_384")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().Exec("INSERT INTO resource_file_store (resource_uuid, store_uuid, size, sha384) VALUES (?, ?, ?, ?)",
		app2ResourceUUID, objectStoreUUID.String(), 42, "sha_384")
	c.Assert(err, tc.ErrorIsNil)

	// Act: Delete an application
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteApplication(c.Context(), appUUID1.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The application is deleted
	exists, err := st.ApplicationExists(c.Context(), appUUID1.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *applicationSuite) TestDeleteApplicationWithOffers(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app")
	offerUUID1 := s.createOfferForApplication(c, appUUID, "some-offer")
	offerUUID2 := s.createOfferForApplication(c, appUUID, "some-other-offer")

	s.advanceApplicationLife(c, appUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	offerExists, err := st.OfferExists(c.Context(), offerUUID1.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(offerExists, tc.Equals, false)

	offerExists, err = st.OfferExists(c.Context(), offerUUID2.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(offerExists, tc.Equals, false)
}

func (s *applicationSuite) getAppResourceUUID(c *tc.C, appUUID coreapplication.UUID) string {
	row := s.DB().QueryRow(`
SELECT uuid
FROM application_resource ar
JOIN resource r ON ar.resource_uuid = r.uuid
WHERE ar.application_uuid = ?`, appUUID.String())
	var resourceUUID string
	err := row.Scan(&resourceUUID)
	c.Assert(err, tc.ErrorIsNil)
	return resourceUUID
}

func (s *applicationSuite) checkResourceExists(c *tc.C, resourceUUID string) {
	var count int
	err := s.DB().QueryRowContext(c.Context(), `
SELECT COUNT(*) FROM resource WHERE uuid = ?`, resourceUUID).Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
}

func (s *applicationSuite) checkUnitContents(c *tc.C, actual []string, expected []unit.UUID) {
	c.Check(actual, tc.SameContents, transform.Slice(expected, func(u unit.UUID) string {
		return u.String()
	}))
}

func (s *applicationSuite) checkMachineContents(c *tc.C, actual []string, expected []machine.UUID) {
	c.Check(actual, tc.SameContents, transform.Slice(expected, func(m machine.UUID) string {
		return m.String()
	}))
}

func (s *applicationSuite) checkApplicationDyingState(c *tc.C, appUUID coreapplication.UUID) {
	row := s.DB().QueryRow("SELECT life_id FROM application where uuid = ?", appUUID.String())
	var lifeID int
	err := row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *applicationSuite) checkNoApplicationSequence(c *tc.C, appName string) {
	c.Helper()

	// Ensure that there are no sequences left for the application.
	row := s.DB().QueryRow(`
SELECT EXISTS(SELECT 1 FROM sequence WHERE namespace = CONCAT('application_', ?))`, appName)
	var exists bool
	err := row.Scan(&exists)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)
}

func (s *applicationSuite) checkApplicationSequence(c *tc.C, appName string, amount int) {
	c.Helper()

	// Ensure that there are no sequences left for the application.
	row := s.DB().QueryRow(`
SELECT COUNT(*) FROM sequence WHERE namespace = CONCAT('application_', ?)`, appName)
	var count int
	err := row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, amount)
}

func (s *applicationSuite) checkUnitDyingState(c *tc.C, unitUUIDs []unit.UUID) {
	// Ensure that there are no units left with life "alive".
	row := s.DB().QueryRow("SELECT COUNT(*) FROM unit WHERE  life_id = 0")
	var count int
	err := row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)

	// Ensure that all units are now "dying".
	c.Assert(unitUUIDs, tc.Not(tc.HasLen), 0)
	seen := make(map[unit.UUID]bool, len(unitUUIDs))
	for _, unitUUID := range unitUUIDs {
		c.Assert(seen[unitUUID], tc.IsFalse)
		seen[unitUUID] = true
		s.checkUnitLife(c, unitUUID.String(), life.Dying)
	}
}

func (s *applicationSuite) checkMachineDyingState(c *tc.C, machineUUIDs []machine.UUID) {
	// Ensure that there are no machines left with life "alive".
	row := s.DB().QueryRow("SELECT COUNT(*) FROM machine WHERE life_id = 0")
	var count int
	err := row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)

	// Ensure that all machines are now "dying".
	c.Assert(machineUUIDs, tc.Not(tc.HasLen), 0)
	seen := make(map[machine.UUID]bool, len(machineUUIDs))
	for _, machineUUID := range machineUUIDs {
		c.Assert(seen[machineUUID], tc.IsFalse)
		seen[machineUUID] = true
		s.checkMachineLife(c, machineUUID.String(), life.Dying)
	}
}

func (s *applicationSuite) getCharmUUIDForApplication(c *tc.C, appUUID string) string {
	row := s.DB().QueryRow("SELECT charm_uuid FROM application WHERE uuid = ?", appUUID)
	var charmUUID string
	err := row.Scan(&charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

// TestDeleteApplicationDefersUntilUnitsAndRelationsGone verifies that
// DeleteApplication returns RemovalJobIncomplete whenever units or relations
// still exist, regardless of the force flag. Units and relations must be
// cleaned up by their own removal jobs first; the application removal job
// will retry until they are gone.
func (s *applicationSuite) TestDeleteApplicationDefersUntilUnitsAndRelationsGone(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1",
		applicationservice.AddIAASUnitArg{},
	)
	s.createIAASApplication(c, appSvc, "app2")

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)

	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), relation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	s.advanceUnitLife(c, unitUUIDs[0], life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)
	s.advanceRelationLife(c, relUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Both force and non-force must defer while the relation still exists.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	err = st.DeleteApplication(c.Context(), appUUID.String(), true)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	// Simulate the relation removal job completing.
	err = st.DeleteRelationUnits(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteRelation(c.Context(), relUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Still defers while the unit exists.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	// Simulate the unit removal job completing.
	err = st.DeleteUnit(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Now the application can be deleted.
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.ApplicationExists(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func removeDuplicates[T comparable](uuids []T) []T {
	unique := make(map[T]struct{}, len(uuids))
	for _, uuid := range uuids {
		unique[uuid] = struct{}{}
	}
	result := make([]T, 0, len(unique))
	for uuid := range unique {
		result = append(result, uuid)
	}
	return result
}

func (s *applicationSuite) TestDeleteCAASApplicationSharedServiceHostnames(c *tc.C) {
	svc := s.setupApplicationService(c)
	foo := s.createCAASApplication(c, svc, "foo")
	s.createCAASApplication(c, svc, "bar")
	shared := corenetwork.ProviderAddresses{corenetwork.NewMachineAddress("shared.example.com", corenetwork.WithScope(corenetwork.ScopePublic)).AsProviderAddress()}
	for _, app := range []string{"foo", "bar"} {
		c.Assert(svc.UpdateK8sService(c.Context(), app, app+"-service", shared), tc.ErrorIsNil)
	}
	c.Assert(svc.UpdateK8sService(c.Context(), "foo", "foo-service", corenetwork.ProviderAddresses{
		shared[0],
		corenetwork.NewMachineAddress("private.example.com", corenetwork.WithScope(corenetwork.ScopeCloudLocal)).AsProviderAddress(),
	}), tc.ErrorIsNil)
	s.advanceApplicationLife(c, foo, life.Dead)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	c.Assert(st.DeleteApplication(c.Context(), foo.String(), false), tc.ErrorIsNil)
	var address string
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT address FROM fqdn_address").Scan(&address), tc.ErrorIsNil)
	c.Check(address, tc.Equals, "shared.example.com")
	var count int
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM k8s_service").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Assert(s.DB().QueryRowContext(c.Context(), `SELECT COUNT(*) FROM net_node_fqdn_address AS nnfa JOIN k8s_service AS ks ON ks.net_node_uuid = nnfa.net_node_uuid`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	// Removing the final owner deletes the address; the same name can be reused.
	c.Assert(svc.UpdateK8sService(c.Context(), "bar", "bar-service", nil), tc.ErrorIsNil)
	c.Assert(s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM fqdn_address").Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	c.Assert(svc.UpdateK8sService(c.Context(), "bar", "bar-service", shared), tc.ErrorIsNil)
}

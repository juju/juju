// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/juju/clock/testclock"
	"github.com/juju/tc"

	"github.com/juju/juju/core/instance"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/unit"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/life"
	domainrelation "github.com/juju/juju/domain/relation"
	"github.com/juju/juju/domain/removal"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	removalinternal "github.com/juju/juju/domain/removal/internal"
	removalservice "github.com/juju/juju/domain/removal/service"
	domainstorage "github.com/juju/juju/domain/storage"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalstorage "github.com/juju/juju/internal/storage"
)

type unitSuite struct {
	baseSuite
}

func TestUnitSuite(t *testing.T) {
	tc.Run(t, &unitSuite{})
}

func (s *unitSuite) TestUnitExists(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)

	exists, err = st.UnitExists(c.Context(), "not-today-henry")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemoval(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	when := time.Now().UTC()
	err := st.UndeployedUnitScheduleRemoval(
		c.Context(), "removal-uuid", "attachment-uuid", true, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	row := s.DB().QueryRowContext(c.Context(), `
SELECT removal_type_id, entity_uuid, force, scheduled_for, arg
FROM   removal
WHERE  uuid = ?`, "removal-uuid")
	var (
		removalTypeID int
		entityUUID    string
		force         bool
		scheduledFor  time.Time
		arg           sql.NullString
	)
	err = row.Scan(&removalTypeID, &entityUUID, &force, &scheduledFor, &arg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalTypeID, tc.Equals, 21)
	c.Check(entityUUID, tc.Equals, "attachment-uuid")
	c.Check(force, tc.IsTrue)
	c.Check(scheduledFor, tc.Equals, when)
	c.Check(arg.Valid, tc.IsFalse)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalRoundTrip(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	when := time.Now().UTC()
	err := st.UndeployedUnitScheduleRemoval(
		c.Context(), "removal-uuid", "attachment-uuid", false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	jobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobs, tc.HasLen, 1)
	c.Check(jobs[0].UUID.String(), tc.Equals, "removal-uuid")
	c.Check(jobs[0].RemovalType, tc.Equals, removal.UndeployedUnitJob)
	c.Check(jobs[0].EntityUUID, tc.Equals, "attachment-uuid")
	c.Check(jobs[0].Force, tc.IsFalse)
	c.Check(jobs[0].ScheduledFor, tc.Equals, when)
	c.Check(jobs[0].Arg, tc.IsNil)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalDuplicate(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	when := time.Now().UTC()
	err := st.UndeployedUnitScheduleRemoval(
		c.Context(), "removal-uuid", "attachment-uuid", false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	err = st.UndeployedUnitScheduleRemoval(
		c.Context(), "removal-uuid", "attachment-uuid", false, when,
	)
	c.Assert(err, tc.NotNil)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeNormalSuccessLastUnit(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(*cascade.MachineUUID, tc.Equals, unitMachineUUID.String())

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, unitUUID.String(), life.Dying)

	// The last machine had life "alive" and should now be "dying".
	s.checkMachineLife(c, unitMachineUUID.String(), life.Dying)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeCharmBlockedByAliveUnitInAnotherApplication(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "app1", applicationservice.AddIAASUnitArg{})
	appUUID2 := s.createIAASApplication(c, svc, "app2", applicationservice.AddIAASUnitArg{})

	app1UnitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(app1UnitUUIDs, tc.HasLen, 1)
	app2UnitUUIDs := s.getAllUnitUUIDs(c, appUUID2)
	c.Assert(app2UnitUUIDs, tc.HasLen, 1)

	// Simulate an upgraded second application whose unit still uses the first
	// application's charm.
	charmUUID := s.getCharmUUIDForUnit(c, app1UnitUUIDs[0].String())
	_, err := s.DB().ExecContext(c.Context(), `
UPDATE unit SET charm_uuid = ? WHERE uuid = ?`,
		charmUUID, app2UnitUUIDs[0].String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), app1UnitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascade.CharmUUID, tc.IsNil)

	s.checkUnitLife(c, app1UnitUUIDs[0].String(), life.Dying)
	s.checkUnitLife(c, app2UnitUUIDs[0].String(), life.Alive)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeReturnsCharmForLastAliveUnitOnRetry(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
		applicationservice.AddIAASUnitArg{},
	)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 3)
	charmUUID := s.getCharmUUIDForUnit(c, unitUUIDs[0].String())

	// Dying and dead units do not prevent the last alive unit from making its
	// charm a removal candidate.
	s.advanceUnitLife(c, unitUUIDs[1], life.Dying)
	s.advanceUnitLife(c, unitUUIDs[2], life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	firstCascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(firstCascade.CharmUUID, tc.NotNil)
	c.Check(*firstCascade.CharmUUID, tc.Equals, charmUUID)

	secondCascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUIDs[0].String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(secondCascade.CharmUUID, tc.NotNil)
	c.Check(*secondCascade.CharmUUID, tc.Equals, charmUUID)

	s.checkUnitLife(c, unitUUIDs[0].String(), life.Dying)
	s.checkUnitLife(c, unitUUIDs[1].String(), life.Dying)
	s.checkUnitLife(c, unitUUIDs[2].String(), life.Dead)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeStorageAttachmentsDying(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	ctx := c.Context()
	_, storageAttachmentUUID := s.addUnitStorageAttachment(c, unitUUID, false)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(ctx, unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, unitUUID.String(), life.Dying)

	// Storage attachment should be "dying".
	s.checkStorageAttachmentLife(c, storageAttachmentUUID, life.Dying)

	c.Check(cascade.StorageAttachmentUUIDs, tc.DeepEquals, []string{storageAttachmentUUID})
}

func (s *unitSuite) TestEnsureUnitNotAliveDestroyStorage(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	ctx := c.Context()
	storageInstanceUUID, storageAttachmentUUID := s.addUnitStorageAttachment(c, unitUUID, true)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(ctx, unitUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, unitUUID.String(), life.Dying)

	// Storage attachment should be "dying".
	s.checkStorageAttachmentLife(c, storageAttachmentUUID, life.Dying)

	// Storage instance should be "dying".
	s.checkStorageInstanceLife(c, storageInstanceUUID, life.Dying)

	c.Check(cascade.StorageAttachmentUUIDs, tc.DeepEquals, []string{storageAttachmentUUID})
	c.Check(cascade.StorageInstanceUUIDs, tc.DeepEquals, []string{storageInstanceUUID})
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeNormalSuccessLastUnitParentMachine(c *tc.C) {
	svc := s.setupApplicationService(c)
	app1UUID := s.createIAASApplication(c, svc, "foo",
		applicationservice.AddIAASUnitArg{},
	)
	app2UUID := s.createIAASApplication(c, svc, "bar",
		applicationservice.AddIAASUnitArg{},
	)

	app1UnitUUIDs := s.getAllUnitUUIDs(c, app1UUID)
	c.Assert(len(app1UnitUUIDs), tc.Equals, 1)
	app1UnitUUID := app1UnitUUIDs[0]

	app2UnitUUIDs := s.getAllUnitUUIDs(c, app2UUID)
	c.Assert(len(app2UnitUUIDs), tc.Equals, 1)
	app2UnitUUID := app2UnitUUIDs[0]

	app1UnitMachineUUID := s.getUnitMachineUUID(c, app1UnitUUID)
	app2UnitMachineUUID := s.getUnitMachineUUID(c, app2UnitUUID)

	_, err := s.DB().Exec(`
INSERT INTO machine_parent (machine_uuid, parent_uuid) VALUES (?, ?)
	`, app2UnitMachineUUID.String(), app1UnitMachineUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), app1UnitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cascade.MachineUUID, tc.IsNil)

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, app1UnitUUID.String(), life.Dying)

	// The last machine had life "alive" and should be still alive, because
	// it is a parent machine.
	s.checkMachineLife(c, app1UnitMachineUUID.String(), life.Alive)
}

// Test to ensure that we don't prevent a unit from being set to "dying"
// if the machine is already in the "dying" state. This shouldn't happen,
// but we want to ensure that the state machine is resilient to this
// situation.
func (s *unitSuite) TestEnsureUnitNotAliveCascadeNormalSuccessLastUnitMachineAlreadyDying(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)
	// Set the machine to "dying" manually.
	_, err := s.DB().Exec("UPDATE machine SET life_id = 1 WHERE uuid = ?", unitMachineUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The machine was already "dying", but we still expect the machine UUID
	// so retries can re-schedule child removal jobs.
	c.Assert(cascade.MachineUUID, tc.NotNil)
	c.Check(*cascade.MachineUUID, tc.Equals, unitMachineUUID.String())

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, unitUUID.String(), life.Dying)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeMachineAlreadyDyingReturnsStorageCascade(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)

	// Create machine-owned storage: pool, instance, filesystem, and link them.
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(
			ctx, "SELECT net_node_uuid FROM unit WHERE uuid = ?", unitUUID.String())
		if row.Err() != nil {
			return row.Err()
		}
		var netNodeUUID string
		if err := row.Scan(&netNodeUUID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(
			ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES ('pool-uuid', 'pool', 'whatever')",
		); err != nil {
			return err
		}

		inst := `
INSERT INTO storage_instance (
    uuid, storage_id, storage_pool_uuid, storage_kind_id, requested_size_mib, charm_name, storage_name, life_id
)
VALUES ('instance-uuid', 'does-not-matter', 'pool-uuid', 1, 100, 'charm-name', 'storage-name', 0)`
		if _, err := tx.ExecContext(ctx, inst); err != nil {
			return err
		}

		fs := `
INSERT INTO storage_filesystem(uuid, filesystem_id, life_id, provision_scope_id)
VALUES ('filesystem-uuid', 'filesystem-id', 0, 1)`
		if _, err := tx.ExecContext(ctx, fs); err != nil {
			return err
		}

		mfs := `
INSERT INTO machine_filesystem(machine_uuid, filesystem_uuid)
VALUES (?, 'filesystem-uuid')`
		if _, err := tx.ExecContext(ctx, mfs, unitMachineUUID.String()); err != nil {
			return err
		}

		fsi := `
INSERT INTO storage_instance_filesystem (storage_instance_uuid, storage_filesystem_uuid)
VALUES ('instance-uuid', 'filesystem-uuid')`
		if _, err := tx.ExecContext(ctx, fsi); err != nil {
			return err
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	// Set the machine to "dying" manually before the cascade call.
	s.advanceMachineLife(c, unitMachineUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Machine was already dying, but we still expect the machine UUID
	// and the machine-owned storage cascade info.
	c.Assert(cascade.MachineUUID, tc.NotNil)
	c.Check(*cascade.MachineUUID, tc.Equals, unitMachineUUID.String())
	c.Check(cascade.StorageInstanceUUIDs, tc.DeepEquals, []string{"instance-uuid"})
	c.Check(cascade.FileSystemUUIDs, tc.DeepEquals, []string{"filesystem-uuid"})

	s.checkUnitLife(c, unitUUID.String(), life.Dying)
	s.checkMachineLife(c, unitMachineUUID.String(), life.Dying)
	s.checkStorageInstanceLife(c, "instance-uuid", life.Dying)
	// Filesystem has no attachment, so it goes directly to dead.
	s.checkFileSystemLife(c, "filesystem-uuid", life.Dead)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeNormalSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{},
	)

	_, _, err := svc.AddIAASUnits(
		c.Context(),
		"some-app",
		applicationservice.AddIAASUnitArg{
			AddUnitArg: applicationservice.AddUnitArg{
				// Place this unit on the same machine as the first one.
				Placement: instance.MustParsePlacement("0"),
			},
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 2)
	unitUUID := unitUUIDs[0]

	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// This isn't the last unit on the machine, so we don't expect a machine
	// UUID.
	c.Assert(cascade.MachineUUID, tc.IsNil)

	// Unit had life "alive" and should now be "dying".
	s.checkUnitLife(c, unitUUID.String(), life.Dying)

	// Don't set the machine life to "dying" if there are other units on it.
	s.checkMachineLife(c, unitMachineUUID.String(), life.Alive)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeDyingUnitCascadesDependents(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]
	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)
	storageInstanceUUID, storageAttachmentUUID := s.addUnitStorageAttachment(c, unitUUID, true)

	// Simulate another workflow having already advanced the unit life.
	s.advanceUnitLife(c, unitUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	s.checkUnitLife(c, unitUUID.String(), life.Dying)
	s.checkMachineLife(c, unitMachineUUID.String(), life.Dying)
	s.checkStorageAttachmentLife(c, storageAttachmentUUID, life.Dying)
	s.checkStorageInstanceLife(c, storageInstanceUUID, life.Dying)

	c.Assert(cascade.MachineUUID, tc.NotNil)
	c.Check(*cascade.MachineUUID, tc.Equals, unitMachineUUID.String())
	c.Check(cascade.StorageAttachmentUUIDs, tc.DeepEquals, []string{storageAttachmentUUID})
	c.Check(cascade.StorageInstanceUUIDs, tc.DeepEquals, []string{storageInstanceUUID})
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeRetryReturnsDyingArtifacts(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]
	unitMachineUUID := s.getUnitMachineUUID(c, unitUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	firstCascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(firstCascade.MachineUUID, tc.NotNil)
	c.Check(*firstCascade.MachineUUID, tc.Equals, unitMachineUUID.String())

	secondCascade, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(secondCascade.CascadedStorageLives, tc.DeepEquals, firstCascade.CascadedStorageLives)
	c.Assert(secondCascade.MachineUUID, tc.NotNil)
	c.Check(*secondCascade.MachineUUID, tc.Equals, unitMachineUUID.String())

	s.checkUnitLife(c, unitUUID.String(), life.Dying)
	s.checkMachineLife(c, unitMachineUUID.String(), life.Dying)
}

func (s *unitSuite) TestEnsureUnitNotAliveCascadeNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// We don't care if it's already gone.
	_, err := st.EnsureUnitNotAliveCascade(c.Context(), "some-unit-uuid", false)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestUnitRemovalNormalSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	removalUUID, err := st.UnitScheduleRemoval(
		c.Context(), "removal-uuid", unitUUID.String(), false, when,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalUUID, tc.Equals, "removal-uuid")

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

	c.Check(removalTypeID, tc.Equals, 1)
	c.Check(rUUID, tc.Equals, unitUUID.String())
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *unitSuite) TestUnitScheduleRemovalReturnsExistingJob(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	when := time.Now().UTC()
	removalUUID, err := st.UnitScheduleRemoval(
		c.Context(), "first-removal-uuid", unitUUIDs[0].String(), false, when,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalUUID, tc.Equals, "first-removal-uuid")

	removalUUID, err = st.UnitScheduleRemoval(
		c.Context(), "second-removal-uuid", unitUUIDs[0].String(), false, when.Add(time.Minute),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalUUID, tc.Equals, "first-removal-uuid")

	removalUUID, err = st.UnitScheduleRemoval(
		c.Context(), "forced-removal-uuid", unitUUIDs[0].String(), true, when,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(removalUUID, tc.Equals, "forced-removal-uuid")

	row := s.DB().QueryRow("SELECT COUNT(*) FROM removal WHERE entity_uuid = ?", unitUUIDs[0].String())
	var count int
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 2)
}

func (s *unitSuite) TestUnitScheduleRemovalKeepsEarliestDeadline(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := time.Date(2026, time.November, 16, 12, 0, 0, 0, time.UTC)
	for _, force := range []bool{false, true} {
		jobUUID := fmt.Sprintf("removal-uuid-%t", force)
		scheduledUUID, err := st.UnitScheduleRemoval(
			c.Context(), jobUUID, unitUUIDs[0].String(), force, now.Add(5*time.Minute),
		)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(scheduledUUID, tc.Equals, jobUUID)

		for i, test := range []struct {
			wait     time.Duration
			deadline time.Duration
		}{
			{wait: time.Minute, deadline: time.Minute},
			{wait: 0, deadline: 0},
			{wait: 0, deadline: 0},
			{wait: 10 * time.Minute, deadline: 0},
		} {
			scheduledUUID, err := st.UnitScheduleRemoval(
				c.Context(), fmt.Sprintf("duplicate-uuid-%t-%d", force, i),
				unitUUIDs[0].String(), force, now.Add(test.wait),
			)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(scheduledUUID, tc.Equals, jobUUID)

			var scheduledFor time.Time
			err = s.DB().QueryRowContext(c.Context(),
				"SELECT scheduled_for FROM removal WHERE uuid = ?", jobUUID,
			).Scan(&scheduledFor)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(scheduledFor, tc.Equals, now.Add(test.deadline),
				tc.Commentf("force %t, requested wait %s", force, test.wait))
		}
	}

	jobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.HasLen, 2)
}

func (s *unitSuite) TestUnitScheduleRemovalConcurrentDeadlines(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := time.Date(2026, time.November, 16, 12, 0, 0, 0, time.UTC)
	jobUUID, err := st.UnitScheduleRemoval(
		c.Context(), "first-removal-uuid", "unit-uuid", true, now.Add(5*time.Minute),
	)
	c.Assert(err, tc.ErrorIsNil)

	type result struct {
		jobUUID string
		err     error
	}
	start := make(chan struct{})
	waits := []time.Duration{time.Minute, 0, 10 * time.Minute}
	results := make(chan result, len(waits))
	ctx := c.Context()
	for i, wait := range waits {
		go func() {
			select {
			case <-start:
			case <-ctx.Done():
				return
			}
			uuid, err := st.UnitScheduleRemoval(
				ctx, fmt.Sprintf("concurrent-removal-uuid-%d", i),
				"unit-uuid", true, now.Add(wait),
			)
			select {
			case results <- result{jobUUID: uuid, err: err}:
			case <-ctx.Done():
			}
		}()
	}
	close(start)
	for range waits {
		select {
		case result := <-results:
			c.Assert(result.err, tc.ErrorIsNil)
			c.Check(result.jobUUID, tc.Equals, jobUUID)
		case <-ctx.Done():
			c.Fatal("timed out waiting for removal scheduling")
		}
	}

	jobs, err := st.GetAllJobs(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobs, tc.HasLen, 1)
	c.Check(jobs[0].UUID.String(), tc.Equals, jobUUID)
	c.Check(jobs[0].ScheduledFor, tc.Equals, now)
}

func (s *unitSuite) TestUnitScheduleRemovalCascadeReusesJobsAfterRestart(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := s.now
	// Another removal path may already have scheduled the unit and one child.
	_, err := st.UnitScheduleRemoval(c.Context(), "existing-unit-job", "unit-uuid", false, now.Add(5*time.Minute))
	c.Assert(err, tc.ErrorIsNil)
	err = st.StorageAttachmentScheduleRemoval(c.Context(), "existing-attachment-job", "attachment-uuid", false, now.Add(5*time.Minute))
	c.Assert(err, tc.ErrorIsNil)

	jobTypes := []removal.JobType{
		removal.MachineJob, removal.StorageAttachmentJob,
		removal.StorageFilesystemAttachmentJob, removal.StorageVolumeAttachmentJob,
		removal.StorageVolumeAttachmentPlanJob, removal.StorageFilesystemJob,
		removal.StorageVolumeJob, removal.StorageInstanceJob, removal.CharmJob,
	}
	var firstJobs []removal.Job
	earliest := now.Add(5 * time.Minute)
	for i, wait := range []time.Duration{5 * time.Minute, 10 * time.Minute, time.Minute, 0, 10 * time.Minute} {
		// Reconstruct state as a new process would; there is no local cache.
		st = NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
		var children []removalinternal.UnitRemovalJob
		for _, jobType := range jobTypes {
			entityUUID := "entity-uuid"
			if jobType == removal.StorageAttachmentJob {
				entityUUID = "attachment-uuid"
			}
			children = append(children, removalinternal.UnitRemovalJob{
				UUID:         fmt.Sprintf("child-%d-%d", i, jobType),
				RemovalType:  jobType,
				EntityUUID:   entityUUID,
				ScheduledFor: now.Add(wait),
			})
		}
		uuid, err := st.UnitScheduleRemovalCascade(c.Context(), fmt.Sprintf("unit-job-%d", i), "unit-uuid", false, now.Add(wait), children)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(uuid, tc.Equals, "existing-unit-job")
		jobs, err := st.GetAllJobs(c.Context())
		c.Assert(err, tc.ErrorIsNil)
		if i == 0 {
			firstJobs = jobs
			c.Check(jobs, tc.HasLen, len(jobTypes)+1)
		}
		if now.Add(wait).Before(earliest) {
			earliest = now.Add(wait)
		}
		for j := range firstJobs {
			firstJobs[j].ScheduledFor = earliest
		}
		c.Check(jobs, tc.SameContents, firstJobs)
	}
}

func (s *unitSuite) TestUnitScheduleRemovalCascadeForceQualification(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := s.now
	children := []removalinternal.UnitRemovalJob{
		{UUID: "normal-unit-job", RemovalType: removal.UnitJob, EntityUUID: "unit-uuid", ScheduledFor: now},
		{UUID: "normal-storage-job", RemovalType: removal.StorageAttachmentJob, EntityUUID: "storage-uuid", ScheduledFor: now},
		{UUID: "forced-storage-job", RemovalType: removal.StorageAttachmentJob, EntityUUID: "storage-uuid", Force: true, ScheduledFor: now.Add(time.Minute)},
		{UUID: "charm-job", RemovalType: removal.CharmJob, EntityUUID: "charm-uuid", ScheduledFor: now},
	}
	uuid, err := st.UnitScheduleRemovalCascade(c.Context(), "forced-unit-job", "unit-uuid", true, now.Add(time.Minute), children)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, "forced-unit-job")
	firstJobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(firstJobs, tc.HasLen, 5)
	for i := range children {
		children[i].UUID = "retry-" + children[i].UUID
	}
	uuid, err = st.UnitScheduleRemovalCascade(c.Context(), "retry-unit-job", "unit-uuid", true, now.Add(2*time.Minute), children)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, "forced-unit-job")
	jobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.SameContents, firstJobs)
}

func (s *unitSuite) TestUnitScheduleRemovalCascadeRollsBackAndRecovers(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := s.now
	_, err := st.UnitScheduleRemoval(c.Context(), "existing-unit-job", "unit-uuid", false, now.Add(time.Minute))
	c.Assert(err, tc.ErrorIsNil)
	err = st.StorageAttachmentScheduleRemoval(c.Context(), "existing-storage-job", "storage-uuid", false, now.Add(time.Minute))
	c.Assert(err, tc.ErrorIsNil)
	before, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	children := []removalinternal.UnitRemovalJob{
		{UUID: "storage-job", RemovalType: removal.StorageAttachmentJob, EntityUUID: "storage-uuid", ScheduledFor: now},
		{UUID: "machine-job", RemovalType: removal.MachineJob, EntityUUID: "machine-uuid", ScheduledFor: now},
		// Fail the insert after updating one deadline and inserting one job.
		{UUID: "existing-unit-job", RemovalType: removal.CharmJob, EntityUUID: "charm-uuid", ScheduledFor: now},
	}
	_, err = st.UnitScheduleRemovalCascade(c.Context(), "new-unit-job", "unit-uuid", false, now, children)
	c.Assert(err, tc.NotNil)
	jobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.SameContents, before)

	children[2].UUID = "charm-job"
	st = NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	uuid, err := st.UnitScheduleRemovalCascade(c.Context(), "retry-unit-job", "unit-uuid", false, now, children)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, "existing-unit-job")
	jobs, err = st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.HasLen, 4)
	for _, job := range jobs {
		c.Check(job.ScheduledFor, tc.Equals, now)
	}
}

func (s *unitSuite) TestUnitScheduleRemovalCascadeConcurrent(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	now := s.now
	start := make(chan struct{})
	type result struct {
		uuid string
		err  error
	}
	waits := []time.Duration{time.Minute, 0, 10 * time.Minute}
	results := make(chan result, len(waits))
	ctx := c.Context()
	for i, wait := range waits {
		go func() {
			select {
			case <-start:
			case <-ctx.Done():
				return
			}
			children := []removalinternal.UnitRemovalJob{
				{UUID: fmt.Sprintf("storage-job-%d", i), RemovalType: removal.StorageAttachmentJob, EntityUUID: "storage-uuid", ScheduledFor: now.Add(wait)},
				{UUID: fmt.Sprintf("charm-job-%d", i), RemovalType: removal.CharmJob, EntityUUID: "charm-uuid", ScheduledFor: now.Add(wait)},
			}
			uuid, err := st.UnitScheduleRemovalCascade(ctx, fmt.Sprintf("unit-job-%d", i), "unit-uuid", false, now.Add(wait), children)
			select {
			case results <- result{uuid, err}:
			case <-ctx.Done():
			}
		}()
	}
	close(start)
	var unitJobUUID string
	for range waits {
		select {
		case result := <-results:
			c.Assert(result.err, tc.ErrorIsNil)
			if unitJobUUID == "" {
				unitJobUUID = result.uuid
			}
			c.Check(result.uuid, tc.Equals, unitJobUUID)
		case <-ctx.Done():
			c.Fatal("timed out waiting for unit cascade scheduling")
		}
	}
	jobs, err := st.GetAllJobs(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.HasLen, 3)
	for _, job := range jobs {
		c.Check(job.ScheduledFor, tc.Equals, now)
	}
}

func (s *unitSuite) TestRemoveK8sUnitRecoversAfterLifeAdvancement(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, appSvc, "some-app", applicationservice.AddUnitArg{})
	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(unitUUIDs, tc.HasLen, 1)
	unitUUID := unitUUIDs[0]
	_, attachmentUUID := s.addUnitStorageAttachment(c, unitUUID, true)
	logger := loggertesting.WrapCheckLog(c)
	st := NewState(s.TxnRunnerFactory(), logger)
	// Simulate stopping after life advancement but before job scheduling.
	_, err := st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	s.checkUnitLife(c, unitUUID.String(), life.Dying)
	s.checkStorageAttachmentLife(c, attachmentUUID, life.Dying)
	jobs, err := st.GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobs, tc.HasLen, 0)

	clock := testclock.NewClock(s.now)
	var firstJobs []removal.Job
	var unitJobUUID removal.UUID
	for i := range 3 {
		st = NewState(s.TxnRunnerFactory(), logger)
		svc := removalservice.NewWatchableService(
			nil, st, nil, nil, nil, coremodel.UUID(s.ModelUUID()), clock, logger,
		)
		uuid, err := svc.RemoveUnit(c.Context(), unitUUID, false, false, 0)
		c.Assert(err, tc.ErrorIsNil)
		jobs, err := st.GetAllJobs(c.Context())
		c.Assert(err, tc.ErrorIsNil)
		if i == 0 {
			firstJobs = jobs
			unitJobUUID = uuid
			c.Check(jobs, tc.HasLen, 3)
			var jobTypes []removal.JobType
			for _, job := range jobs {
				jobTypes = append(jobTypes, job.RemovalType)
			}
			c.Check(jobTypes, tc.SameContents, []removal.JobType{
				removal.UnitJob, removal.StorageAttachmentJob, removal.CharmJob,
			})
		}
		c.Check(uuid, tc.Equals, unitJobUUID)
		c.Check(jobs, tc.SameContents, firstJobs)
		clock.Advance(3 * time.Second)
	}
}

func (s *unitSuite) TestGetRelationUnitsForUnit(c *tc.C) {
	// Arrange:
	// - Add a charm and application with three endpoints.
	// - Create a relation for each endpoint and put one unit from the
	//   application in the scope of all three.

	ctx := c.Context()

	charm := "some-charm"
	_, err := s.DB().ExecContext(
		ctx, "INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, ?, ?)", charm, charm, 0)
	c.Assert(err, tc.ErrorIsNil)

	app := "some-app"
	_, err = s.DB().ExecContext(
		ctx, "INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES (?, ?, ?, ?, ?)",
		app, app, 0, charm, network.AlphaSpaceId,
	)
	c.Assert(err, tc.ErrorIsNil)

	crs := []string{"some-charm-rel1", "some-charm-rel2", "some-charm-rel3"}
	for _, cr := range crs {
		_, err = s.DB().ExecContext(ctx, `
INSERT INTO charm_relation (uuid, charm_uuid, name, interface, capacity, role_id,  scope_id)
VALUES (?, ?, ?, ?, ?, ?, ?)`,
			cr, charm, cr, "interface", 0, 0, 0,
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	aes := []string{"some-app-ep1", "some-app-ep2", "some-app-ep3"}
	for i, ae := range aes {
		_, err = s.DB().ExecContext(ctx, `
INSERT INTO application_endpoint (uuid, application_uuid, space_uuid, charm_relation_uuid)
VALUES (?, ?, ?, ?)`,
			ae, app, network.AlphaSpaceId, crs[i],
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	rs := []string{"some-rel1", "some-rel2", "some-rel3"}
	for i, r := range rs {
		_, err = s.DB().ExecContext(
			ctx, "INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES (?, ?, ?, ?)", r, 0, i, 0)
		c.Assert(err, tc.ErrorIsNil)
	}

	res := []string{"some-rel-ep1", "some-rel-ep2", "some-rel-ep3"}
	for i, re := range res {
		_, err = s.DB().ExecContext(ctx,
			"INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES (?, ?, ?)", re, rs[i], aes[i],
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	node := "some-net-node"
	_, err = s.DB().Exec("INSERT INTO net_node (uuid) VALUES (?)", node)
	c.Assert(err, tc.ErrorIsNil)

	unit := "some-unit"
	_, err = s.DB().Exec(
		"INSERT INTO unit (uuid, name, life_id, application_uuid, charm_uuid, net_node_uuid) VALUES (?, ?, ?, ?, ?, ?)",
		unit, unit, 0, app, charm, node)
	c.Assert(err, tc.ErrorIsNil)

	rus := []string{"some-rel-unit1", "some-rel-unit2", "some-rel-unit3"}
	for i, ru := range rus {
		_, err = s.DB().Exec("INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid) VALUES (?, ?, ?)",
			ru, res[i], unit,
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	// Act:
	// - Check for extant and non-extant scopes.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	relUnits1, err1 := st.GetRelationUnitsForUnit(ctx, unit)
	relUnits2, err2 := st.GetRelationUnitsForUnit(ctx, "nah")

	// Assert
	c.Assert(err1, tc.ErrorIsNil)
	c.Assert(err2, tc.ErrorIsNil)

	c.Check(relUnits1, tc.SameContents, rus)
	c.Check(relUnits2, tc.HasLen, 0)
}

func (s *unitSuite) TestUnitRemovalNotExistsSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	_, err := st.UnitScheduleRemoval(
		c.Context(), "removal-uuid", "some-unit-uuid", true, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	// It doesn't matter that the unit does not exist.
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

	c.Check(removalType, tc.Equals, "unit")
	c.Check(rUUID, tc.Equals, "some-unit-uuid")
	c.Check(force, tc.Equals, true)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *unitSuite) TestGetUnitLifeSuccess(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetUnitLife(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)

	// Set the unit to "dying" manually.
	s.advanceUnitLife(c, unitUUID, life.Dying)

	l, err = st.GetUnitLife(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *unitSuite) TestGetUnitLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetUnitLife(c.Context(), "some-unit-uuid")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestMarkUnitAsDead(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkUnitAsDead(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)

	_, err = s.DB().Exec("UPDATE unit SET life_id = 1 WHERE uuid = ?", unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkUnitAsDead(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// The unit should now be dead.
	s.checkUnitLife(c, unitUUID.String(), life.Dead)
}

func (s *unitSuite) TestMarkUnitAsDeadNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkUnitAsDead(c.Context(), "abc")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestMarkUnitAsDeadWithNoEntities(c *tc.C) {
	svc := s.setupApplicationService(c)
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES (?, ?, ?)",
			poolUUID.String(), "pool", "whatever",
		); err != nil {
			return err
		}
		_, err := tx.ExecContext(
			ctx,
			`INSERT INTO model_storage_pool (storage_kind_id, storage_pool_uuid)
VALUES (?, ?)`,
			int(domainstorage.StorageKindFilesystem), poolUUID.String(),
		)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	appUUID := s.createIAASApplicationWithCharm(
		c,
		svc,
		"some-app",
		&stubCharm{
			name: "test-charm",
			storage: map[string]internalcharm.Storage{
				"data": {
					Name:        "data",
					Type:        internalcharm.StorageFilesystem,
					CountMin:    0,
					CountMax:    -1,
					MinimumSize: 1024,
				},
				"cache": {
					Name:        "cache",
					Type:        internalcharm.StorageFilesystem,
					CountMin:    0,
					CountMax:    -1,
					MinimumSize: 2048,
				},
			},
		},
		applicationservice.AddIAASUnitArg{},
	)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	row := s.DB().QueryRowContext(
		c.Context(),
		"SELECT COUNT(*) FROM unit_storage_directive WHERE unit_uuid = ?",
		unitUUID.String(),
	)
	var count int
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkUnitAsDeadWithNoEntities(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)

	_, err = s.DB().Exec("UPDATE unit SET life_id = 1 WHERE uuid = ?", unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkUnitAsDeadWithNoEntities(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// The unit should now be dead.
	s.checkUnitLife(c, unitUUID.String(), life.Dead)
}

func (s *unitSuite) TestMarkUnitAsDeadWithNoEntitiesWithRelations(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1", applicationservice.AddIAASUnitArg{})
	s.createIAASApplication(c, appSvc, "app2", applicationservice.AddIAASUnitArg{})

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)

	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), domainrelation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	unitName0 := tc.Must2(c, unit.NewNameFromParts, "app1", 0)
	err = relSvc.EnterScope(c.Context(), relUUID, unitName0, map[string]string{})
	c.Assert(err, tc.ErrorIsNil)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err = s.DB().Exec("UPDATE unit SET life_id = 1 WHERE uuid = ?", unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkUnitAsDeadWithNoEntities(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)

	// The unit should still be dying, as it wasn't marked dead.
	s.checkUnitLife(c, unitUUID.String(), life.Dying)

	// Remove the unit from the relation scope.
	row := s.DB().QueryRowContext(c.Context(), "SELECT uuid FROM relation_unit WHERE unit_uuid=?", unitUUID.String())
	var ruUUID string
	err = row.Scan(&ruUUID)
	c.Assert(err, tc.ErrorIsNil)

	err = st.LeaveScope(c.Context(), ruUUID)
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkUnitAsDeadWithNoEntities(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// The unit should now be dead.
	s.checkUnitLife(c, unitUUID.String(), life.Dead)
}

func (s *unitSuite) TestMarkUnitAsDeadWithNoEntitiesWithStorageAttachment(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.addUnitStorageAttachment(c, unitUUID, false)

	s.advanceUnitLife(c, unitUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkUnitAsDeadWithNoEntities(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)

	// The unit should still be dying, as it wasn't marked dead.
	s.checkUnitLife(c, unitUUID.String(), life.Dying)
}

func (s *unitSuite) TestMarkUnitAsDeadWithNoEntitiesNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkUnitAsDeadWithNoEntities(c.Context(), "abc")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestDeleteUnitNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), "blah", false)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestDeleteIAASUnitConsumingSecret(c *tc.C) {
	// Arrange
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	ctx := c.Context()

	// Add a secret that the unit is consuming.
	// The consumer reference should be deleted.
	// We don't need an assertion, because the
	// deletion would fail due to FK violation.
	sID := "some-secret"
	_, err := s.DB().ExecContext(ctx, "INSERT INTO secret VALUES (?)", sID)
	c.Assert(err, tc.ErrorIsNil)

	q := `
INSERT INTO secret_unit_consumer(secret_id, source_model_uuid, unit_uuid, current_revision)
VALUES (?, 'some-model', ?, 0)`
	_, err = s.DB().ExecContext(ctx, q, sID, unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Add a secret reservation that the unit has.
	// The reservation reference should be deleted;
	// the deletion would fail due to FK violation.
	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO secret_reservation(secret_id, unit_uuid, created_at) VALUES (?, ?, '2025-01-01 00:00:00')",
		sID+"-reserved", unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// We only check the unit life for "alive" in the state layer.
	// The service layer is responsible for calling DeleteUnit according
	// to its current life value and whether a forced removal is being actioned.
	s.advanceUnitLife(c, unitUUID, life.Dying)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Act
	err = st.DeleteUnit(ctx, unitUUID.String(), false)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// The charm isn't removed because the application still references it.
	s.checkCharmsCount(c, 1)
}

func (s *unitSuite) TestDeleteSubordinateUnit(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "foo", applicationservice.AddIAASUnitArg{})
	appUUID2 := s.createIAASSubordinateApplication(c, svc, "baz", applicationservice.AddIAASUnitArg{})

	// Force the second application to be a subordinate of the first.

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	subUnitUUIDs := s.getAllUnitUUIDs(c, appUUID2)
	c.Assert(len(subUnitUUIDs), tc.Equals, 1)
	subUnitUUID := subUnitUUIDs[0]

	s.advanceUnitLife(c, subUnitUUID, life.Dead)

	_, err := s.DB().Exec(`INSERT INTO unit_principal (unit_uuid, principal_uuid) VALUES (?, ?)`,
		subUnitUUID.String(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteUnit(c.Context(), subUnitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestDeleteIAASUnitWithSubordinates(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "foo", applicationservice.AddIAASUnitArg{})
	appUUID2 := s.createIAASSubordinateApplication(c, svc, "baz", applicationservice.AddIAASUnitArg{})

	// Force the second application to be a subordinate of the first.

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	subUnitUUIDs := s.getAllUnitUUIDs(c, appUUID2)
	c.Assert(len(subUnitUUIDs), tc.Equals, 1)
	subUnitUUID := subUnitUUIDs[0]

	s.advanceUnitLife(c, unitUUID, life.Dead)

	_, err := s.DB().Exec(`INSERT INTO unit_principal (unit_uuid, principal_uuid) VALUES (?, ?)`,
		subUnitUUID.String(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	_, err = s.DB().Exec(`DELETE FROM unit_principal`)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// The charm isn't removed because the application still references it.
	s.checkCharmsCount(c, 2)
}

func (s *unitSuite) TestDeleteIAASUnitWithSubordinatesNotDying(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID1 := s.createIAASApplication(c, svc, "foo", applicationservice.AddIAASUnitArg{})
	appUUID2 := s.createIAASSubordinateApplication(c, svc, "baz", applicationservice.AddIAASUnitArg{})

	// Force the second application to be a subordinate of the first.

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	subUnitUUIDs := s.getAllUnitUUIDs(c, appUUID2)
	c.Assert(len(subUnitUUIDs), tc.Equals, 1)
	subUnitUUID := subUnitUUIDs[0]

	_, err := s.DB().Exec(`INSERT INTO unit_principal (unit_uuid, principal_uuid) VALUES (?, ?)`,
		subUnitUUID.String(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorMatches, `.*still alive.*`)
}

func (s *unitSuite) TestDeleteIAASUnitWithOperation(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.addOperation(c) // control operation
	opUUID := s.addOperationAction(c, s.addCharm(c), "op")
	s.addOperationUnitTask(c, opUUID, unitUUID.String())

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// The operation should be gone, since it is only linked to the associated unit.
	c.Check(s.getRowCount(c, "operation"), tc.Equals, 1)
}

func (s *unitSuite) TestDeleteIAASUnitWithOperationExec(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.addOperation(c) // control operation
	// Exec operation without params (no entry in operation_action nor operation_parameters)
	opUUID := s.addOperation(c)
	s.addOperationUnitTask(c, opUUID, unitUUID.String())

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// The operation should be gone, since it is only linked to the associated unit.
	c.Check(s.getRowCount(c, "operation"), tc.Equals, 1)
}

func (s *unitSuite) TestDeleteIAASUnitWithOperationSpannedToSeveralUnit(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	opUUID := s.addOperationAction(c, s.addCharm(c), "op")
	s.addOperationUnitTask(c, opUUID, unitUUID.String())
	s.addOperationUnitTask(c, opUUID, s.addUnit(c, s.addCharm(c))) // Spans to another unit.

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// The operation should not be gone, since it is linked to another unit.
	c.Check(s.getRowCount(c, "operation"), tc.Equals, 1)
	c.Check(s.getRowCount(c, "operation_task"), tc.Equals, 1)
}

func (s *unitSuite) TestDeleteCAASUnit(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app", applicationservice.AddUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	s.expectK8sPodCount(c, unitUUID, 1)

	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	s.expectK8sPodCount(c, unitUUID, 0)

	// The charm isn't removed because the application still references it.
	s.checkCharmsCount(c, 1)
}

// TestDeleteCAASUnitCleansUpFQDNAddress verifies that deleting a CAAS unit
// removes both the net_node_fqdn_address junction and the referenced
// fqdn_address row, so a deterministic FQDN does not collide on re-creation.
func (s *unitSuite) TestDeleteCAASUnitCleansUpFQDNAddress(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app", applicationservice.AddUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	const fqdn = "controller-0.controller-service-endpoints.controller-foo.svc.cluster.local"
	fqdnUUID := "test-fqdn-uuid"
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var netNodeUUID string
		if err := tx.QueryRowContext(
			ctx, "SELECT net_node_uuid FROM unit WHERE uuid = ?", unitUUID.String(),
		).Scan(&netNodeUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO fqdn_address (uuid, address, scope_id) VALUES (?, ?, ?)",
			fqdnUUID, fqdn, 1,
		); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO net_node_fqdn_address (net_node_uuid, address_uuid) VALUES (?, ?)",
			netNodeUUID, fqdnUUID,
		)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.getRowCount(c, "fqdn_address"), tc.Equals, 1)
	c.Check(s.getRowCount(c, "net_node_fqdn_address"), tc.Equals, 1)

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Both the junction and the orphaned fqdn_address row are gone.
	c.Check(s.getRowCount(c, "net_node_fqdn_address"), tc.Equals, 0)
	c.Check(s.getRowCount(c, "fqdn_address"), tc.Equals, 0)
}

// TestDeleteUnitWithDanglingCharmReference ensures that unit removal and
// charm's cleanup are in two different transactions. So even if the latter fails, the unit
// is still removed.
func (s *unitSuite) TestDeleteUnitWithDanglingCharmReference(c *tc.C) {
	// Arrange: Create an application with a unit, update the application to reference a new charm, and
	// add a dangling charm_external_reference.
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.advanceUnitLife(c, unitUUID, life.Dead)

	charmUUID := s.addCharm(c)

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

		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE application SET charm_uuid = ? WHERE uuid = ?`, charmUUID, appUUID.String())
		return err

	})
	c.Assert(err, tc.ErrorIsNil)

	// Act: Delete the unit
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The unit is deleted
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *unitSuite) TestGetCharmForUnit(c *tc.C) {
	// Arrange: One application with a unit and a charm.
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	expectedCharmUUID := s.getCharmUUIDForUnit(c, unitUUID.String())

	// Act: Get the charm for the unit.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	charmUUID, err := st.GetCharmForUnit(c.Context(), unitUUID.String())

	// Assert: The charm UUID is correct.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmUUID, tc.Equals, expectedCharmUUID)
}

func (s *unitSuite) TestGetCharmForUnitNotFound(c *tc.C) {
	// Act: Get the charm for a non-existent unit.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	charmUUID, err := st.GetCharmForUnit(c.Context(), "some-unit-uuid")

	// Assert: The unit is not found. Error is nil and charmUUID is empty.
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(charmUUID, tc.Equals, "")
}

func (s *unitSuite) TestDeleteCharmIfUnusedAfterUnitDeletion(c *tc.C) {
	// Arrange: Create an application with a unit.
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.advanceUnitLife(c, unitUUID, life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	charmUUID := s.getCharmUUIDForUnit(c, unitUUID.String())

	// Act: Delete the application, the unit and the charm.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteApplication(c.Context(), appUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Assert: The unit is deleted and the charm is also deleted as it is unused.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// Check that the charm is deleted.
	s.checkNoCharmsExist(c)
}

func (s *unitSuite) TestDeleteCharmIfUnusedBeforeUnitDeletion(c *tc.C) {
	// Arrange: Create an application with a unit.
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	s.advanceUnitLife(c, unitUUID, life.Dead)
	s.advanceApplicationLife(c, appUUID, life.Dead)

	charmUUID := s.getCharmUUIDForUnit(c, unitUUID.String())

	// Remove the application reference as would happen during a charm upgrade,
	// leaving only the dead unit's old charm reference.
	newCharmUUID := s.createBareCharm(c, true, s.now.Add(-time.Hour))
	_, err := s.DB().ExecContext(c.Context(), `
UPDATE application SET charm_uuid = ? WHERE uuid = ?`, newCharmUUID, appUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	// Act: Try to delete the old charm before deleting the unit.
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteCharmIfUnused(c.Context(), charmUUID)

	// Assert: The unit reference makes the removal incomplete and retains the
	// charm so the job can retry after the unit is deleted.
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
	exists, err := st.CharmExists(c.Context(), charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsTrue)
}

// TestDeleteCAASUnitNotAffectingOtherUnits is a regression test where deleting a CAAS unit
// would remove the k8s pod info for other units.
func (s *unitSuite) TestDeleteCAASUnitNotAffectingOtherUnits(c *tc.C) {
	// Create two CAAS applications, each with one unit.
	// Update the k8s pod info for each unit to have different addresses.
	svc := s.setupApplicationService(c)
	app1 := "some-app"
	appUUID1 := s.createCAASApplication(c, svc, app1, applicationservice.AddUnitArg{})

	err := svc.UpdateCAASUnit(c.Context(), unit.Name(fmt.Sprintf("%s/0", app1)), applicationservice.UpdateCAASUnitParams{
		ProviderID: new("provider-id"),
		Address:    new("10.0.0.1"),
	})
	c.Assert(err, tc.ErrorIsNil)

	k8sPodInfoApp1, err := svc.GetUnitK8sPodInfo(c.Context(), unit.Name(fmt.Sprintf("%s/0", app1)))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(k8sPodInfoApp1.Address, tc.Equals, "10.0.0.1")

	app2 := "some-otherapp"
	s.createCAASApplication(c, svc, app2, applicationservice.AddUnitArg{})
	err = svc.UpdateCAASUnit(c.Context(), unit.Name(fmt.Sprintf("%s/0", app2)), applicationservice.UpdateCAASUnitParams{
		ProviderID: new("provider-id-2"),
		Address:    new("10.0.0.2"),
	})
	c.Assert(err, tc.ErrorIsNil)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID1)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	// delete the first unit
	s.advanceUnitLife(c, unitUUID, life.Dead)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	// The unit should be gone.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// Fetching the k8s pod info for the second unit should still work.
	k8sPodInfoApp2, err := svc.GetUnitK8sPodInfo(c.Context(), "some-otherapp/0")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(k8sPodInfoApp2.Address, tc.Equals, "10.0.0.2")
}

func (s *unitSuite) TestGetApplicationNameAndUnitNameByUnitUUID(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	appName, unitName, err := st.GetApplicationNameAndUnitNameByUnitUUID(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(appName, tc.Equals, "some-app")
	c.Check(unitName, tc.Equals, "some-app/0")
}

func (s *unitSuite) TestGetApplicationNameAndUnitNameByUnitUUIDNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, _, err := st.GetApplicationNameAndUnitNameByUnitUUID(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) expectK8sPodCount(c *tc.C, unitUUID unit.UUID, expected int) {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM k8s_pod WHERE unit_uuid = ?`, unitUUID.String())
		if err := row.Scan(&count); err != nil {
			return err
		}
		return row.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, expected)
}

// TestDeleteUnitWithRelationUnitReturnsIncomplete verifies that DeleteUnit
// returns RemovalJobIncomplete when the unit still has relation_unit records.
// The relation's own removal job is responsible for cleaning those up (via
// LeaveScope or DeleteRelationUnits).
func (s *unitSuite) TestDeleteUnitWithRelationUnitReturnsIncomplete(c *tc.C) {
	appSvc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, appSvc, "app1", applicationservice.AddIAASUnitArg{})
	s.createIAASApplication(c, appSvc, "app2", applicationservice.AddIAASUnitArg{})

	relSvc := s.setupRelationService(c)
	ep1, ep2, err := relSvc.AddRelation(c.Context(), "app1:foo", "app2:bar")
	c.Assert(err, tc.ErrorIsNil)

	relUUID, err := relSvc.GetRelationUUIDForRemoval(c.Context(), domainrelation.GetRelationUUIDForRemovalArgs{
		Endpoints: []string{ep1.String(), ep2.String()},
	})
	c.Assert(err, tc.ErrorIsNil)

	// Enter the unit into the relation scope.
	unitName0 := tc.Must2(c, unit.NewNameFromParts, "app1", 0)
	err = relSvc.EnterScope(c.Context(), relUUID, unitName0, map[string]string{})
	c.Assert(err, tc.ErrorIsNil)

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	// Verify the unit is in scope.
	var ruCount int
	row := s.DB().QueryRow("SELECT COUNT(*) FROM relation_unit WHERE unit_uuid = ?", unitUUID.String())
	err = row.Scan(&ruCount)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(ruCount, tc.Equals, 1)

	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Unit deletion should return RemovalJobIncomplete because the
	// relation_unit records have not been cleaned up yet.
	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	// The unit should still exist.
	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)

	// Now simulate the relation removal job cleaning up the relation_unit
	// records by departing the unit from scope.
	relUnitUUIDs, err := st.GetRelationUnitsForUnit(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(relUnitUUIDs, tc.HasLen, 1)
	err = st.LeaveScope(c.Context(), relUnitUUIDs[0])
	c.Assert(err, tc.ErrorIsNil)

	// Now the unit can be deleted.
	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err = st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

// TestDeleteK8sUnitWithStorageAttachmentReturnsIncomplete verifies that a
// Kubernetes unit is not deleted while it still has storage attachments. The
// storage provisioner finds the unit's filesystem attachments through the
// unit, so it must remain until its storage attachments have been removed.
func (s *unitSuite) TestDeleteK8sUnitWithStorageAttachmentReturnsIncomplete(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createCAASApplication(c, svc, "some-app", applicationservice.AddUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)

	s.checkDeleteUnitWaitsForStorageAttachment(c, unitUUIDs[0], true)
}

// TestDeleteUnitOnMachineWithStorageAttachmentReturnsIncomplete verifies that
// a unit on a machine is not deleted while it still has storage attachments.
func (s *unitSuite) TestDeleteUnitOnMachineWithStorageAttachmentReturnsIncomplete(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)

	s.checkDeleteUnitWaitsForStorageAttachment(c, unitUUIDs[0], true)
}

// TestDeleteUnitWithNonOwnedStorageAttachmentReturnsIncomplete verifies that
// a unit is not deleted while it is attached to storage it does not own. The
// storage provisioner finds all of the unit's attachments through the unit,
// regardless of ownership.
func (s *unitSuite) TestDeleteUnitWithNonOwnedStorageAttachmentReturnsIncomplete(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)

	s.checkDeleteUnitWaitsForStorageAttachment(c, unitUUIDs[0], false)
}

// TestDeleteUnitWithStorageAttachmentForce verifies that a forced unit
// deletion does not wait for its storage attachments, and deletes them along
// with its ownership of the attached storage.
func (s *unitSuite) TestDeleteUnitWithStorageAttachmentForce(c *tc.C) {
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app", applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	siUUID, saUUID := s.addUnitStorageAttachment(c, unitUUID, true)
	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), unitUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	var n int
	err = s.DB().QueryRow("SELECT count(*) FROM storage_attachment WHERE uuid = ?", saUUID).Scan(&n)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 0)

	err = s.DB().QueryRow("SELECT count(*) FROM storage_unit_owner WHERE storage_instance_uuid = ?", siUUID).Scan(&n)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 0)

	// The storage instance itself is left for its own removal job.
	err = s.DB().QueryRow("SELECT count(*) FROM storage_instance WHERE uuid = ?", siUUID).Scan(&n)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 1)
}

// TestDeleteUnitForceMarksFilesystemAttachmentDying verifies that a forced unit
// deletion leaves the unit's filesystem attachment dying. The filesystem
// attachment removal job does not remove alive attachments, even when forced.
func (s *unitSuite) TestDeleteUnitForceMarksFilesystemAttachmentDying(c *tc.C) {
	svc := s.setupStorageApplicationService(c)
	poolUUID := s.createStoragePool(c, "fs", internalstorage.ProviderType("modelscoped"))
	appUUID := s.deployIAASUnitWithStorage(
		c, svc, "fs-app", "data", internalcharm.StorageFilesystem, poolUUID)
	unitUUID := s.getAllUnitUUIDs(c, appUUID)[0]
	netNodeUUID := s.getUnitNetNode(c, unitUUID)

	var fsaUUID string
	err := s.DB().QueryRow(
		"SELECT uuid FROM storage_filesystem_attachment WHERE net_node_uuid = ?", netNodeUUID,
	).Scan(&fsaUUID)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err = st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	s.checkFileSystemAttachmentLife(c, fsaUUID, life.Alive)

	err = st.DeleteUnit(c.Context(), unitUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	s.checkFileSystemAttachmentLife(c, fsaUUID, life.Dying)
}

// TestDeleteUnitForceMarksVolumeAttachmentsDying verifies that a forced unit
// deletion leaves the unit's volume attachment and volume attachment plan
// dying, for their removal jobs to remove.
func (s *unitSuite) TestDeleteUnitForceMarksVolumeAttachmentsDying(c *tc.C) {
	svc := s.setupStorageApplicationService(c)
	poolUUID := s.createStoragePool(c, "blk", internalstorage.ProviderType("modelscoped-block"))
	appUUID := s.deployIAASUnitWithStorage(
		c, svc, "block-app", "data", internalcharm.StorageBlock, poolUUID)
	unitUUID := s.getAllUnitUUIDs(c, appUUID)[0]
	netNodeUUID := s.getUnitNetNode(c, unitUUID)

	s.createVolumeAttachmentPlan(c, netNodeUUID)
	vaUUID := s.volumeAttachmentUUIDForNetNode(c, netNodeUUID)
	var vapUUID string
	err := s.DB().QueryRow(
		"SELECT uuid FROM storage_volume_attachment_plan WHERE net_node_uuid = ?", netNodeUUID,
	).Scan(&vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err = st.EnsureUnitNotAliveCascade(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteUnit(c.Context(), unitUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)

	s.checkVolumeAttachmentLife(c, vaUUID, life.Dying)
	s.checkVolumeAttachmentPlanLife(c, vapUUID, life.Dying)
}

func (s *unitSuite) getUnitNetNode(c *tc.C, unitUUID unit.UUID) string {
	var netNodeUUID string
	err := s.DB().QueryRow(
		"SELECT net_node_uuid FROM unit WHERE uuid = ?", unitUUID.String(),
	).Scan(&netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)
	return netNodeUUID
}

func (s *unitSuite) checkDeleteUnitWaitsForStorageAttachment(
	c *tc.C, unitUUID unit.UUID, unitOwned bool,
) {
	_, saUUID := s.addUnitStorageAttachment(c, unitUUID, unitOwned)
	s.advanceUnitLife(c, unitUUID, life.Dead)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)

	exists, err := st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsTrue)

	// Simulate the storage attachment removal job completing.
	err = st.DeleteStorageAttachment(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)

	err = st.DeleteUnit(c.Context(), unitUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)

	exists, err = st.UnitExists(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)
}

func (s *unitSuite) getCharmUUIDForUnit(c *tc.C, unitUUID string) string {
	row := s.DB().QueryRow("SELECT charm_uuid FROM unit WHERE uuid = ?", unitUUID)
	var charmUUID string
	err := row.Scan(&charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

func (s *unitSuite) TestDeleteUnitDoesNotScheduleCharmRemoval(c *tc.C) {
	// Arrange: An application with two units, both running the application's
	// charm.
	svc := s.setupApplicationService(c)
	appUUID := s.createIAASApplication(c, svc, "some-app",
		applicationservice.AddIAASUnitArg{}, applicationservice.AddIAASUnitArg{})

	unitUUIDs := s.getAllUnitUUIDs(c, appUUID)
	c.Assert(len(unitUUIDs), tc.Equals, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	for _, unitUUID := range unitUUIDs {
		s.advanceUnitLife(c, unitUUID, life.Dead)
	}

	for _, unitUUID := range unitUUIDs {
		// Act: Delete each unit, including the last unit using the charm.
		err := st.DeleteUnit(c.Context(), unitUUID.String(), false)
		c.Assert(err, tc.ErrorIsNil)

		// Assert: Unit deletion never schedules a charm removal job itself.
		var count int
		err = s.DB().QueryRowContext(c.Context(),
			"SELECT COUNT(*) FROM removal r JOIN removal_type t ON r.removal_type_id = t.id WHERE t.name = 'charm'",
		).Scan(&count)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(count, tc.Equals, 0)
	}
}

func (s *unitSuite) addUnitStorageAttachment(
	c *tc.C, unitUUID unit.UUID, unitOwned bool,
) (string, string) {
	poolUUID := tc.Must(c, domainstorage.NewStoragePoolUUID).String()
	storageInstanceUUID := tc.Must(c, domainstorage.NewStorageInstanceUUID).String()
	storageAttachmentUUID := tc.Must(c, domainstorage.NewStorageAttachmentUUID).String()
	poolName := fmt.Sprintf("pool-%s", poolUUID[:8])
	storageID := fmt.Sprintf("storage-%s", storageInstanceUUID[:8])

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(
			ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES (?, ?, ?)",
			poolUUID, poolName, "whatever",
		); err != nil {
			return err
		}

		inst := `
INSERT INTO storage_instance (
    uuid, storage_id, storage_pool_uuid, storage_kind_id, requested_size_mib,
    charm_name, storage_name, life_id
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
		if _, err := tx.ExecContext(
			ctx, inst,
			storageInstanceUUID, storageID, poolUUID, 1, 100,
			"charm-name", "storage-name", 0,
		); err != nil {
			return err
		}

		attach := `
INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id)
VALUES (?, ?, ?, ?)`
		if _, err := tx.ExecContext(
			ctx, attach,
			storageAttachmentUUID, storageInstanceUUID, unitUUID.String(), 0,
		); err != nil {
			return err
		}

		if unitOwned {
			owned := `
INSERT INTO storage_unit_owner (storage_instance_uuid, unit_uuid)
VALUES (?, ?)`
			if _, err := tx.ExecContext(
				ctx, owned, storageInstanceUUID, unitUUID.String(),
			); err != nil {
				return err
			}
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	return storageInstanceUUID, storageAttachmentUUID
}

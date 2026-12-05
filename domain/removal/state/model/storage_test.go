// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"database/sql"
	"math/rand"
	"strconv"
	"testing"
	"time"

	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	corenetwork "github.com/juju/juju/core/network"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/network"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/domain/removal/internal"
	"github.com/juju/juju/domain/storage"
	storageerrors "github.com/juju/juju/domain/storage/errors"
	storageprovisioningerrors "github.com/juju/juju/domain/storageprovisioning/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type storageSuite struct {
	baseSuite
}

func TestStorageSuite(t *testing.T) {
	tc.Run(t, &storageSuite{})
}

func (s *storageSuite) TestStorageAttachmentExists(c *tc.C) {
	ctx := c.Context()

	_, attachment := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.StorageAttachmentExists(ctx, attachment)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)

	exists, err = st.StorageAttachmentExists(ctx, "not-today-henry")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *storageSuite) TestEnsureStorageAttachmentNotAliveNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	ctx := c.Context()

	_, err := st.EnsureStorageAttachmentNotAlive(ctx, "some-attachment-uuid")
	c.Assert(err, tc.ErrorIs, storageerrors.StorageAttachmentNotFound)
}

func (s *storageSuite) TestEnsureStorageAttachmentNotAliveSuccess(c *tc.C) {
	siUUID, saUUID := s.addAppUnitStorage(c)
	fsUUID, fsaUUID := s.addAttachedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID, vaUUID, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	ctx := c.Context()

	cascaded, err := st.EnsureStorageAttachmentNotAlive(ctx, saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals, internal.CascadedStorageAttachmentLifeChildren{
		FilesystemAttachmentUUID: &fsaUUID,
		VolumeAttachmentUUID:     &vaUUID,
		VolumeAttachmentPlanUUID: &vapUUID,
	})

	// Attachment had life "alive" and should now be "dying".
	row := s.DB().QueryRowContext(ctx, "SELECT life_id FROM storage_attachment WHERE uuid = $1", saUUID)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))

	// Idempotent. A "dying" attachment is a no-op. Life is unchanged.
	cascaded, err = st.EnsureStorageAttachmentNotAlive(ctx, saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals, internal.CascadedStorageAttachmentLifeChildren{
		FilesystemAttachmentUUID: &fsaUUID,
		VolumeAttachmentUUID:     &vaUUID,
		VolumeAttachmentPlanUUID: &vapUUID,
	})

	row = s.DB().QueryRow("SELECT life_id FROM storage_attachment WHERE uuid = $1", saUUID)
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *storageSuite) TestScheduleStorageAttachmentRemovalSuccess(c *tc.C) {
	_, attachment := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.StorageAttachmentScheduleRemoval(
		c.Context(), "removal-uuid", attachment, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 6)
	c.Check(rUUID, tc.Equals, attachment)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestGetStorageAttachmentUUIDsForUnitNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	uuids, err := st.GetStorageAttachmentUUIDsForUnit(c.Context(), "missing-unit")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuids, tc.HasLen, 0)
}

func (s *storageSuite) TestGetStorageAttachmentUUIDsForUnitEmpty(c *tc.C) {
	unitUUID := tc.Must(c, coreunit.NewUUID)
	s.addUnit(c, unitUUID.String())
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	uuids, err := st.GetStorageAttachmentUUIDsForUnit(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuids, tc.HasLen, 0)
}

func (s *storageSuite) TestGetStorageAttachmentUUIDsForUnit(c *tc.C) {
	unitUUID := tc.Must(c, coreunit.NewUUID)
	otherUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.addUnit(c, unitUUID.String())
	s.addUnit(c, otherUnitUUID.String())

	saUUIDs := []string{
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
	}
	for i, saUUID := range saUUIDs {
		s.addStorageAttachment(c, saUUID, unitUUID.String())
		s.setStorageAttachmentLife(c, saUUID, i)
	}
	otherAttachmentUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	s.addStorageAttachment(c, otherAttachmentUUID.String(), otherUnitUUID.String())

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	uuids, err := st.GetStorageAttachmentUUIDsForUnit(c.Context(), unitUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuids, tc.SameContents, saUUIDs)
}

func (s *storageSuite) TestGetStorageAttachentLifeSuccess(c *tc.C) {
	_, saUUID := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetStorageAttachmentLife(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetStorageAttachmentLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetStorageAttachmentLife(c.Context(), "some-sa-uuid")
	c.Assert(err, tc.ErrorIs, storageerrors.StorageAttachmentNotFound)
}

func (s *storageSuite) TestEnsureStorageAttachmentDeadCascadeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	saUUID := "some-storage-attachment-uuid"
	_, err := st.EnsureStorageAttachmentDeadCascade(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIs, storageerrors.StorageAttachmentNotFound)
}

func (s *storageSuite) TestEnsureStorageAttachmentDeadCascade(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	siUUID, saUUID := s.addAppUnitStorage(c)
	volUUID, vaUUID, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)
	fsUUID, fsaUUID := s.addAttachedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	s.setStorageAttachmentLife(c, saUUID, 1)

	cascaded, err := st.EnsureStorageAttachmentDeadCascade(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageProvisionedAttachmentLives{
			FileSystemAttachmentUUIDs: []string{fsaUUID},
			VolumeAttachmentUUIDs:     []string{vaUUID},
			VolumeAttachmentPlanUUIDs: []string{vapUUID},
		},
	)

	res := s.DB().QueryRow(
		"SELECT life_id FROM storage_attachment WHERE uuid = $1", saUUID)
	var lifeId int
	c.Assert(res.Scan(&lifeId), tc.ErrorIsNil)
	c.Check(lifeId, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestDeleteStorageAttachmentSuccess(c *tc.C) {
	siUUID, saUUID := s.addAppUnitStorage(c)

	ctx := c.Context()

	err := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c)).DeleteStorageAttachment(ctx, saUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Attachment is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_attachment WHERE uuid = $1", saUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)

	// The attached unit was the owner, so the owner record is gone.
	row = s.DB().QueryRowContext(
		ctx, "SELECT unit_uuid FROM storage_unit_owner WHERE storage_instance_uuid = $1", siUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestCheckStorageAttachmentHasNoDyingChildrenNoChildren(c *tc.C) {
	_, saUUID := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	detached, err := st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)
}

func (s *storageSuite) TestCheckStorageAttachmentHasNoDyingChildrenNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	detached, err := st.CheckStorageAttachmentHasNoDyingChildren(
		c.Context(), "some-storage-attachment-uuid")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)
}

func (s *storageSuite) TestCheckStorageAttachmentHasNoDyingChildrenFilesystemAttachment(c *tc.C) {
	siUUID, saUUID := s.addAppUnitStorage(c)
	fsUUID, fsaUUID := s.addAttachedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// An alive attachment is not being detached, so it is not waited on.
	detached, err := st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)

	s.setFilesystemAttachmentLife(c, fsaUUID, 1)

	detached, err = st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsFalse)

	s.setFilesystemAttachmentLife(c, fsaUUID, 2)

	detached, err = st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)
}

func (s *storageSuite) TestCheckStorageAttachmentHasNoDyingChildrenVolumeAttachment(c *tc.C) {
	siUUID, saUUID := s.addAppUnitStorage(c)
	volUUID, vaUUID := s.addAttachedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// An alive attachment is not being detached, so it is not waited on.
	detached, err := st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)

	s.setVolumeAttachmentLife(c, vaUUID, 1)

	detached, err = st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsFalse)

	s.setVolumeAttachmentLife(c, vaUUID, 2)

	detached, err = st.CheckStorageAttachmentHasNoDyingChildren(c.Context(), saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)
}

// TestCheckStorageAttachmentHasNoDyingChildrenOtherNetNode verifies that a
// dying attachment of the same filesystem on another net node, which belongs
// to another unit or machine, is not waited on.
func (s *storageSuite) TestCheckStorageAttachmentHasNoDyingChildrenOtherNetNode(c *tc.C) {
	siUUID, saUUID := s.addAppUnitStorage(c)
	fsUUID := s.addFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)

	ctx := c.Context()
	_, err := s.DB().ExecContext(ctx, "INSERT INTO net_node (uuid) VALUES ($1)", "other-net-node-uuid")
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_filesystem_attachment (uuid, storage_filesystem_uuid, net_node_uuid, life_id, provision_scope_id) VALUES ($1, $2, $3, $4, $5)",
		"other-fsa-uuid", fsUUID, "other-net-node-uuid", 1, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	detached, err := st.CheckStorageAttachmentHasNoDyingChildren(ctx, saUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(detached, tc.IsTrue)
}

func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeNotFound(c *tc.C) {
	siUUID := "some-storage-instance-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIs, storageerrors.StorageInstanceNotFound)
}

func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeStillAttached(c *tc.C) {
	siUUID, _ := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIs, removalerrors.StorageInstanceStillAttached)
}

func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeAttached(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID, _ := s.addAttachedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID, _ := s.addAttachedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascaded, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)

	var storageInstanceLife int
	res := s.DB().QueryRow("SELECT life_id FROM storage_instance WHERE uuid = $1", siUUID)
	c.Assert(res.Scan(&storageInstanceLife), tc.ErrorIsNil)
	c.Check(storageInstanceLife, tc.Equals, 1)

	var filesystemLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemLife), tc.ErrorIsNil)
	c.Check(filesystemLife, tc.Equals, 1)

	var volumeLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeLife), tc.ErrorIsNil)
	c.Check(volumeLife, tc.Equals, 1)

	var filesystemObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemObliterate), tc.ErrorIsNil)
	c.Check(filesystemObliterate, tc.IsFalse)

	var volumeObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeObliterate), tc.ErrorIsNil)
	c.Check(volumeObliterate, tc.IsFalse)
}

// TestEnsureStorageInstanceNotAliveCascadeAttachedWithSecondForce tests that
// retries return filesystem and volume uuids even when already dying.
func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeAttachedWithSecondForce(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID, _ := s.addAttachedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID, _ := s.addAttachedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascaded, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)

	cascaded, err = st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)

	cascadeForce := true
	cascaded, err = st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, cascadeForce)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)
}

func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeDetached(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascaded, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, false, false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)

	var storageInstanceLife int
	res := s.DB().QueryRow("SELECT life_id FROM storage_instance WHERE uuid = $1", siUUID)
	c.Assert(res.Scan(&storageInstanceLife), tc.ErrorIsNil)
	c.Check(storageInstanceLife, tc.Equals, 1)

	var filesystemLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemLife), tc.ErrorIsNil)
	c.Check(filesystemLife, tc.Equals, 2)

	var volumeLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeLife), tc.ErrorIsNil)
	c.Check(volumeLife, tc.Equals, 2)

	var filesystemObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemObliterate), tc.ErrorIsNil)
	c.Check(filesystemObliterate, tc.IsFalse)

	var volumeObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeObliterate), tc.ErrorIsNil)
	c.Check(volumeObliterate, tc.IsFalse)
}

func (s *storageSuite) TestEnsureStorageInstanceNotAliveCascadeWithObliterate(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	cascaded, err := st.EnsureStorageInstanceNotAliveCascade(
		c.Context(), siUUID, true, false)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals,
		internal.CascadedStorageInstanceLifeChildren{
			FileSystemUUID: &fsUUID,
			VolumeUUID:     &volUUID,
		},
	)

	var storageInstanceLife int
	res := s.DB().QueryRow("SELECT life_id FROM storage_instance WHERE uuid = $1", siUUID)
	c.Assert(res.Scan(&storageInstanceLife), tc.ErrorIsNil)
	c.Check(storageInstanceLife, tc.Equals, 1)

	var filesystemLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemLife), tc.ErrorIsNil)
	c.Check(filesystemLife, tc.Equals, 2)

	var volumeLife int
	res = s.DB().QueryRow("SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeLife), tc.ErrorIsNil)
	c.Check(volumeLife, tc.Equals, 2)

	var filesystemObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Assert(res.Scan(&filesystemObliterate), tc.ErrorIsNil)
	c.Check(filesystemObliterate, tc.IsTrue)

	var volumeObliterate bool
	res = s.DB().QueryRow("SELECT ifnull(obliterate_on_cleanup, false) FROM storage_volume WHERE uuid = $1", volUUID)
	c.Assert(res.Scan(&volumeObliterate), tc.ErrorIsNil)
	c.Check(volumeObliterate, tc.IsTrue)
}

func (s *storageSuite) TestGetStorageInstanceLifeNotFound(c *tc.C) {
	siUUID := "some-storage-instance-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetStorageInstanceLife(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIs, storageerrors.StorageInstanceNotFound)
}

func (s *storageSuite) TestGetStorageInstanceLifeAlive(c *tc.C) {
	siUUID := s.addStorageInstance(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetStorageInstanceLife(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.DeepEquals, life.Alive)
}

func (s *storageSuite) TestGetStorageInstanceLifeDying(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	s.setStorageInstanceLife(c, siUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetStorageInstanceLife(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.DeepEquals, life.Dying)
}

func (s *storageSuite) TestGetStorageInstanceLifeDead(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	s.setStorageInstanceLife(c, siUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetStorageInstanceLife(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.DeepEquals, life.Dead)
}

func (s *storageSuite) TestStorageInstanceScheduleRemoval(c *tc.C) {
	_, attachment := s.addAppUnitStorage(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.StorageInstanceScheduleRemoval(
		c.Context(), "removal-uuid", attachment, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 5)
	c.Check(rUUID, tc.Equals, attachment)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestCheckStorageInstanceHasNoChildrenWithFilesystem(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	res, err := st.CheckStorageInstanceHasNoChildren(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.IsFalse)
}

func (s *storageSuite) TestCheckStorageInstanceHasNoChildrenWithVolume(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	volUUID := s.addVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	res, err := st.CheckStorageInstanceHasNoChildren(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.IsFalse)
}

func (s *storageSuite) TestCheckStorageInstanceHasNoChildrenWithoutChildren(c *tc.C) {
	siUUID := s.addStorageInstance(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	res, err := st.CheckStorageInstanceHasNoChildren(c.Context(), siUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.IsTrue)
}

func (s *storageSuite) TestDeleteStorageInstance(c *tc.C) {
	ctx := c.Context()

	siUUID := s.addStorageInstance(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteStorageInstance(ctx, siUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Instance is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_instance WHERE uuid = $1", siUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestDeleteStorageInstanceWithUnitOwned(c *tc.C) {
	ctx := c.Context()

	siUUID, saUUID := s.addAppUnitStorage(c)
	s.deleteStorageAttachment(c, saUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteStorageInstance(ctx, siUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Instance is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_instance WHERE uuid = $1", siUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)

	// The attached unit was the owner, so the owner record is gone.
	row = s.DB().QueryRowContext(
		ctx, "SELECT unit_uuid FROM storage_unit_owner WHERE storage_instance_uuid = $1", siUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestGetVolumeLife(c *tc.C) {
	volUUID := s.addVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetVolumeLife(c.Context(), volUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetVolumeLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetVolumeLife(c.Context(), "some-vol-uuid")
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.VolumeNotFound)
}

func (s *storageSuite) TestVolumeScheduleRemovalSuccess(c *tc.C) {
	volUUID := s.addVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.VolumeScheduleRemoval(
		c.Context(), "removal-uuid", volUUID, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 7)
	c.Check(rUUID, tc.Equals, volUUID)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestSetVolumeStatusNotFound(c *tc.C) {
	volUUID := "some-volume-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.SetVolumeStatus(c.Context(), volUUID, 0)
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.VolumeNotFound)
}

func (s *storageSuite) TestGetVolumeStatusNotFound(c *tc.C) {
	volUUID := "some-volume-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetVolumeStatus(c.Context(), volUUID)
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.VolumeNotFound)
}

func (s *storageSuite) TestSetVolumeStatusGetVolumeStatus(c *tc.C) {
	ctx := c.Context()

	volUUID := s.addVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	for i := 0; i <= 7; i++ {
		err := st.SetVolumeStatus(ctx, volUUID, i)
		c.Check(err, tc.ErrorIsNil)
		statusId, err := st.GetVolumeStatus(ctx, volUUID)
		c.Check(err, tc.ErrorIsNil)
		c.Check(statusId, tc.Equals, i)
	}
}

func (s *storageSuite) TestDeleteVolume(c *tc.C) {
	volUUID, _ := s.addAttachedVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteVolume(c.Context(), volUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_volume WHERE uuid = $1", volUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestDeleteVolumeWithInstance(c *tc.C) {
	siUUID, _ := s.addAppUnitStorage(c)
	volUUID := s.addVolume(c)
	s.bindVolumeToStorageInstance(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteVolume(c.Context(), volUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_volume WHERE uuid = $1", volUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
	// Storage instance volume is gone.
	row = s.DB().QueryRow(
		"SELECT storage_volume_uuid FROM storage_instance_volume WHERE storage_volume_uuid = $1",
		volUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestDeleteVolumeWithMachineVolume(c *tc.C) {
	volUUID := s.addVolume(c)
	machineUUID := s.addMachine(c)
	s.addMachineVolume(c, machineUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteVolume(c.Context(), volUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_volume WHERE uuid = $1", volUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
	// Machine volume is gone.
	row = s.DB().QueryRow(
		"SELECT volume_uuid FROM machine_volume WHERE volume_uuid = $1",
		volUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestGetVolumeAttachmentLifeNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetVolumeAttachmentLife(ctx, "some-va-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.VolumeAttachmentNotFound)
}

func (s *storageSuite) TestGetVolumeAttachmentLifeAlive(c *tc.C) {
	ctx := c.Context()

	_, vaUUID := s.addAttachedVolume(c)
	s.setVolumeAttachmentLife(c, vaUUID, 0)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentLife(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetVolumeAttachmentLifeDying(c *tc.C) {
	ctx := c.Context()

	_, vaUUID := s.addAttachedVolume(c)
	s.setVolumeAttachmentLife(c, vaUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentLife(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *storageSuite) TestGetVolumeAttachmentLifeDead(c *tc.C) {
	ctx := c.Context()

	_, vaUUID := s.addAttachedVolume(c)
	s.setVolumeAttachmentLife(c, vaUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentLife(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dead)
}

func (s *storageSuite) TestGetFilesystemLife(c *tc.C) {
	fsUUID := s.addFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	l, err := st.GetFilesystemLife(c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetFilesystemLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetFilesystemLife(c.Context(), "some-fs-uuid")
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.FilesystemNotFound)
}

func (s *storageSuite) TestFilesystemScheduleRemovalSuccess(c *tc.C) {
	fsUUID := s.addFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.FilesystemScheduleRemoval(
		c.Context(), "removal-uuid", fsUUID, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 8)
	c.Check(rUUID, tc.Equals, fsUUID)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestSetFilesystemStatusNotFound(c *tc.C) {
	fsUUID := "some-filesystem-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.SetFilesystemStatus(c.Context(), fsUUID, 0)
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.FilesystemNotFound)
}

func (s *storageSuite) TestGetFilesystemStatusNotFound(c *tc.C) {
	fsUUID := "some-filesystem-uuid"

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetFilesystemStatus(c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.FilesystemNotFound)
}

func (s *storageSuite) TestSetFilesystemStatusGetFilesystemStatus(c *tc.C) {
	ctx := c.Context()

	fsUUID := s.addFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	for i := 0; i <= 7; i++ {
		err := st.SetFilesystemStatus(ctx, fsUUID, i)
		c.Check(err, tc.ErrorIsNil)
		statusId, err := st.GetFilesystemStatus(ctx, fsUUID)
		c.Check(err, tc.ErrorIsNil)
		c.Check(statusId, tc.Equals, i)
	}
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), "some-fs-uuid")
	c.Assert(err, tc.ErrorIs, storageprovisioningerrors.FilesystemNotFound)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedFilesystemOnlyMachineProvisioned(c *tc.C) {
	fsUUID := s.addMachineProvisionedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsFalse)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedFilesystemOnlyModelProvisioned(c *tc.C) {
	fsUUID := s.addModelProvisionedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsFalse)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedMachineOwned(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addMachineProvisionedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addModelProvisionedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	mUUID := s.addMachine(c)
	s.addMachineFilesystem(c, mUUID, fsUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsFalse)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedAllModelProvisioned(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addModelProvisionedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addModelProvisionedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsFalse)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisionedAllMachineProvisioned(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addMachineProvisionedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addMachineProvisionedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsFalse)
}

func (s *storageSuite) TestCheckVolumeBackedFilesystemCrossProvisioned(c *tc.C) {
	siUUID := s.addStorageInstance(c)
	fsUUID := s.addMachineProvisionedFilesystem(c)
	s.addStorageInstanceFilesystem(c, siUUID, fsUUID)
	volUUID := s.addModelProvisionedVolume(c)
	s.addStorageInstanceVolume(c, siUUID, volUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	x, err := st.CheckVolumeBackedFilesystemCrossProvisioned(
		c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(x, tc.IsTrue)
}

func (s *storageSuite) TestDeleteFilesystem(c *tc.C) {
	fsUUID, _ := s.addAttachedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteFilesystem(c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Filesystem is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestDeleteFilesystemWithMachineFilesystem(c *tc.C) {
	fsUUID := s.addFilesystem(c)
	machineUUID := s.addMachine(c)
	s.addMachineFilesystem(c, machineUUID, fsUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteFilesystem(c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Filesystem is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
	// Machine filesystem is gone.
	row = s.DB().QueryRow(
		"SELECT filesystem_uuid FROM machine_filesystem WHERE filesystem_uuid = $1",
		fsUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestDeleteFilesystemWithInstance(c *tc.C) {
	siUUID, _ := s.addAppUnitStorage(c)
	fsUUID := s.addFilesystem(c)
	s.bindFilesystemToStorageInstance(c, siUUID, fsUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteFilesystem(c.Context(), fsUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Filesystem is gone.
	var dummy string
	row := s.DB().QueryRow(
		"SELECT uuid FROM storage_filesystem WHERE uuid = $1", fsUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
	// Storage instance filesystem is gone.
	row = s.DB().QueryRow(
		"SELECT storage_filesystem_uuid FROM storage_instance_filesystem WHERE storage_filesystem_uuid = $1",
		fsUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestGetFilesystemAttachmentLifeNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetFilesystemAttachmentLife(ctx, "some-fsa-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.FilesystemAttachmentNotFound)
}

func (s *storageSuite) TestGetFilesystemAttachmentLifeAlive(c *tc.C) {
	ctx := c.Context()

	_, fsaUUID := s.addAttachedFilesystem(c)
	s.setFilesystemAttachmentLife(c, fsaUUID, 0)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetFilesystemAttachmentLife(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetFilesystemAttachmentLifeDying(c *tc.C) {
	ctx := c.Context()

	_, fsaUUID := s.addAttachedFilesystem(c)
	s.setFilesystemAttachmentLife(c, fsaUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetFilesystemAttachmentLife(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *storageSuite) TestGetFilesystemAttachmentLifeDead(c *tc.C) {
	ctx := c.Context()

	_, fsaUUID := s.addAttachedFilesystem(c)
	s.setFilesystemAttachmentLife(c, fsaUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetFilesystemAttachmentLife(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dead)
}

func (s *storageSuite) TestMarkFilesystemAttachmentAsDeadNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkFilesystemAttachmentAsDead(ctx, "some-fsa-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.FilesystemAttachmentNotFound)
}

func (s *storageSuite) TestMarkFilesystemAttachmentAsDead(c *tc.C) {
	ctx := c.Context()

	fsUUID, fsaUUID := s.addAttachedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkFilesystemAttachmentAsDead(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Filesystem Attachment should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_filesystem_attachment WHERE uuid = $1",
		fsaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Filesystem should still be Alive
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_filesystem WHERE uuid = $1", fsUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Alive))
}

func (s *storageSuite) TestMarkFilesystemAttachmentAsDeadWithDyingFilesystem(c *tc.C) {
	ctx := c.Context()

	fsUUID, fsaUUID := s.addAttachedFilesystem(c)
	s.setFilesystemLife(c, fsUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkFilesystemAttachmentAsDead(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Filesystem Attachment should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_filesystem_attachment WHERE uuid = $1",
		fsaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Filesystem should be Dead too
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_filesystem WHERE uuid = $1", fsUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestDeleteFilesystemAttachment(c *tc.C) {
	ctx := c.Context()

	_, fsaUUID := s.addAttachedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteFilesystemAttachment(ctx, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Attachment is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_filesystem_attachment WHERE uuid = $1", fsaUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestFilesystemAttachmentScheduleRemoval(c *tc.C) {
	_, fsaUUID := s.addAttachedFilesystem(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.FilesystemAttachmentScheduleRemoval(
		c.Context(), "removal-uuid", fsaUUID, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 11)
	c.Check(rUUID, tc.Equals, fsaUUID)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestMarkVolumeAttachmentAsDeadNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentAsDead(ctx, "some-va-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.VolumeAttachmentNotFound)
}

func (s *storageSuite) TestMarkVolumeAttachmentAsDead(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID := s.addAttachedVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentAsDead(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment WHERE uuid = $1", vaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Alive still
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Alive))
}

func (s *storageSuite) TestMarkVolumeAttachmentAsDeadWithDyingVolume(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID := s.addAttachedVolume(c)
	s.setVolumeLife(c, volUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentAsDead(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment WHERE uuid = $1", vaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dead too
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestMarkVolumeAttachmentAsDeadWithDyingVolumeButPlanBlocking(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID, _ := s.addAttachedVolumeWithPlan(c)
	s.setVolumeLife(c, volUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentAsDead(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment WHERE uuid = $1", vaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dying still
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *storageSuite) TestMarkVolumeAttachmentAsDeadWithDyingVolumeDeadPlanNotBlocking(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeLife(c, volUUID, 1)
	s.setVolumeAttachmentPlanLife(c, vapUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentAsDead(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment should be Dead.
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment WHERE uuid = $1",
		vaUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dead too; the plan is already dead and
	// does not block advancement.
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestDeleteVolumeAttachment(c *tc.C) {
	ctx := c.Context()

	_, vaUUID := s.addAttachedVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteVolumeAttachment(ctx, vaUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Attachment is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_volume_attachment WHERE uuid = $1", vaUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestVolumeAttachmentScheduleRemoval(c *tc.C) {
	_, vaUUID := s.addAttachedVolume(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.VolumeAttachmentScheduleRemoval(
		c.Context(), "removal-uuid", vaUUID, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 9)
	c.Check(rUUID, tc.Equals, vaUUID)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestMarkVolumeAttachmentPlanAsDeadNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentPlanAsDead(ctx, "some-vap-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.VolumeAttachmentPlanNotFound)
}

func (s *storageSuite) TestMarkVolumeAttachmentPlanAsDeadWithDyingVolume(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeLife(c, volUUID, 1)
	s.deleteVolumeAttachment(c, vaUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentPlanAsDead(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment plan should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment_plan WHERE uuid = $1", vapUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dead too
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestMarkVolumeAttachmentPlanAsDeadWithDyingVolumeButVolumeAttachmentBlocking(c *tc.C) {
	ctx := c.Context()

	volUUID, _, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeLife(c, volUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentPlanAsDead(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment plan should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment_plan WHERE uuid = $1", vapUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dying still
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

func (s *storageSuite) TestMarkVolumeAttachmentPlanAsDeadWithDyingVolumeDeadAttachmentNotBlocking(c *tc.C) {
	ctx := c.Context()

	volUUID, vaUUID, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeLife(c, volUUID, 1)
	s.setVolumeAttachmentLife(c, vaUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentPlanAsDead(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment plan should be Dead.
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment_plan WHERE uuid = $1",
		vapUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))

	// Volume should be Dead too; the attachment is already dead and
	// does not block advancement.
	row = s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume WHERE uuid = $1", volUUID,
	)
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestMarkVolumeAttachmentPlanAsDead(c *tc.C) {
	ctx := c.Context()

	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.MarkVolumeAttachmentPlanAsDead(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Volume Attachment Plan should be Dead
	row := s.DB().QueryRowContext(ctx,
		"SELECT life_id FROM storage_volume_attachment_plan WHERE uuid = $1",
		vapUUID,
	)
	var lifeID int
	c.Assert(row.Scan(&lifeID), tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dead))
}

func (s *storageSuite) TestGetDetachInfoForStorageAttachmentNotFound(c *tc.C) {
	saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetDetachInfoForStorageAttachment(c.Context(), saUUID.String())
	c.Check(err, tc.ErrorIs, storageerrors.StorageAttachmentNotFound)
}

// TestGetDetachInfoForStorageAttachmentSuccess tests that when asking for the
// detach information of a storage attachment state correctly reports backs what
// we expect and properly counts the fulfilment against the charm storage.
func (s *storageSuite) TestGetDetachInfoForStorageAttachmentSuccess(c *tc.C) {
	unitUUID, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 3},
		},
	)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	info, err := st.GetDetachInfoForStorageAttachment(
		c.Context(), attachments["data"][2].StorageAttachmentUUID,
	)
	c.Check(err, tc.ErrorIsNil)
	c.Check(info, tc.Equals, internal.StorageAttachmentDetachInfo{
		CharmStorageName: "data",
		CountFulfilment:  3,
		RequiredCountMin: 1,
		Life:             0,
		UnitUUID:         unitUUID,
		UnitLife:         0,
	})
}

// TestGetDetachInfoForStorageAttachmentMultiple is about testing the correct
// detach information when the unit has many storage attachments for different
// chamr storage definitions.
func (s *storageSuite) TestGetDetachInfoForStorageAttachmentMultiple(c *tc.C) {
	unitUUID, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data1": {CharmMin: 1, Fulfilment: 1},
			"data2": {CharmMin: 2, Fulfilment: 2},
		},
	)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	info, err := st.GetDetachInfoForStorageAttachment(
		c.Context(), attachments["data2"][0].StorageAttachmentUUID,
	)
	c.Check(err, tc.ErrorIsNil)
	c.Check(info, tc.Equals, internal.StorageAttachmentDetachInfo{
		CharmStorageName: "data2",
		CountFulfilment:  2,
		RequiredCountMin: 2,
		Life:             0,
		UnitUUID:         unitUUID,
		UnitLife:         0,
	})
}

// TestGetDetachInfoForStorageAttachmentExcludeDeadAttachment tests that when
// the unit has one or more dead storage attachments they are not included in
// the count under fulfilment.
func (s *storageSuite) TestGetDetachInfoForStorageAttachmentExcludeDeadAttachment(c *tc.C) {
	unitUUID, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 3},
		},
	)
	s.setStorageAttachmentDead(c, attachments["data"][1].StorageAttachmentUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	info, err := st.GetDetachInfoForStorageAttachment(
		c.Context(), attachments["data"][2].StorageAttachmentUUID,
	)
	c.Check(err, tc.ErrorIsNil)
	c.Check(info, tc.Equals, internal.StorageAttachmentDetachInfo{
		CharmStorageName: "data",
		CountFulfilment:  2,
		RequiredCountMin: 1,
		Life:             0,
		UnitUUID:         unitUUID,
		UnitLife:         0,
	})
}

// TestGetDetachInfoForStorageAttachmentNoAliveAttachments tests that the
// detach information is still reported, with a fulfilment of zero, when the
// requested attachment is no longer alive and no other attachment of the unit
// for the same charm storage is alive either.
func (s *storageSuite) TestGetDetachInfoForStorageAttachmentNoAliveAttachments(c *tc.C) {
	unitUUID, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 2},
		},
	)
	s.setStorageAttachmentLife(c, attachments["data"][0].StorageAttachmentUUID, 1)
	s.setStorageAttachmentDead(c, attachments["data"][1].StorageAttachmentUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	info, err := st.GetDetachInfoForStorageAttachment(
		c.Context(), attachments["data"][0].StorageAttachmentUUID,
	)
	c.Check(err, tc.ErrorIsNil)
	c.Check(info, tc.Equals, internal.StorageAttachmentDetachInfo{
		CharmStorageName: "data",
		CountFulfilment:  0,
		RequiredCountMin: 1,
		Life:             1,
		UnitUUID:         unitUUID,
		UnitLife:         0,
	})
}

// TestEnsureStorageAttachmentNotAliveWithFulfilment tests the happy path of
// removing a single storage attachment off a unit with a correct fulfilment.
func (s *storageSuite) TestEnsureStorageAttachmentNotAliveWithFulfilment(c *tc.C) {
	_, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 3},
		},
	)
	ctx := c.Context()
	uuids := attachments["data"][1]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	cascaded, err := st.EnsureStorageAttachmentNotAliveWithFulfilment(
		ctx, uuids.StorageAttachmentUUID, 2,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals, internal.CascadedStorageAttachmentLifeChildren{
		FilesystemAttachmentUUID: &uuids.FilesystemAttachmentUUID,
		VolumeAttachmentUUID:     &uuids.VolumeAttachmentUUID,
		VolumeAttachmentPlanUUID: &uuids.VolumeAttachmentPlanUUID,
	})

	row := s.DB().QueryRowContext(ctx, "SELECT life_id FROM storage_attachment WHERE uuid = $1", uuids.StorageAttachmentUUID)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

// TestEnsureStorageAttachmentNotAliveWithFulfilmentNotMet tests the scenario
// where the expected fulfilment of the caller is not met. This would be due to
// a unit's storage changing. The caller should expect a error back that
// satisfies [removalerrors.StorageFulfilmentNotMet] and the attachment MUST
// have no life change.
func (s *storageSuite) TestEnsureStorageAttachmentNotAliveWithFulfilmentNotMet(c *tc.C) {
	_, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 3},
		},
	)
	ctx := c.Context()
	attachmentUUID := attachments["data"][1].StorageAttachmentUUID

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.EnsureStorageAttachmentNotAliveWithFulfilment(
		ctx, attachmentUUID, 1,
	)
	c.Assert(err, tc.ErrorIs, removalerrors.StorageFulfilmentNotMet)

	// Check that the attachment is still alive.
	row := s.DB().QueryRowContext(ctx, "SELECT life_id FROM storage_attachment WHERE uuid = $1", attachmentUUID)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Alive))
}

// TestEnsureStorageAttachmentNotAliveWithFulfilmentOnlyAlive tests that when
// calculating fulfilment for a storage attachment removal only attachments
// which are alive are considered.
func (s *storageSuite) TestEnsureStorageAttachmentNotAliveWithFulfilmentOnlyAlive(c *tc.C) {
	_, attachments := s.addAppUnitWithCharmStorage(
		c, map[string]charmStorage{
			"data": {CharmMin: 1, Fulfilment: 3},
		},
	)
	s.setStorageAttachmentDead(c, attachments["data"][0].StorageAttachmentUUID)
	ctx := c.Context()
	uuids := attachments["data"][1]

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	cascaded, err := st.EnsureStorageAttachmentNotAliveWithFulfilment(
		ctx, uuids.StorageAttachmentUUID, 1,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cascaded, tc.DeepEquals, internal.CascadedStorageAttachmentLifeChildren{
		FilesystemAttachmentUUID: &uuids.FilesystemAttachmentUUID,
		VolumeAttachmentUUID:     &uuids.VolumeAttachmentUUID,
		VolumeAttachmentPlanUUID: &uuids.VolumeAttachmentPlanUUID,
	})

	// Check that the attachment is still alive.
	row := s.DB().QueryRowContext(
		ctx,
		"SELECT life_id FROM storage_attachment WHERE uuid = $1",
		uuids.StorageAttachmentUUID,
	)
	var lifeID int
	err = row.Scan(&lifeID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(lifeID, tc.Equals, int(life.Dying))
}

// TestEnsureStorageAttachmentNotAliveWithFulfilmentNotFound tests that when the
// storage attachment does exist a [storageerrors.StorageAttachmentNotFound]
// error is returned.
func (s *storageSuite) TestEnsureStorageAttachmentNotAliveWithFulfilmentNotFound(c *tc.C) {
	notFoundUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.EnsureStorageAttachmentNotAliveWithFulfilment(
		c.Context(), notFoundUUID.String(), 100,
	)
	c.Assert(err, tc.ErrorIs, storageerrors.StorageAttachmentNotFound)
}

type charmStorage struct {
	CharmMin   int
	Fulfilment int
}

type storageAttachment struct {
	StorageAttachmentUUID    string
	FilesystemAttachmentUUID string
	VolumeAttachmentUUID     string
	VolumeAttachmentPlanUUID string
}

// addAppUnitWithCharmStorage sets up a unit in the model with associated charm
// storage that matches the map key and the minimum count set to the supplied
// int.
func (s *storageSuite) addAppUnitWithCharmStorage(
	c *tc.C, charmStorage map[string]charmStorage,
) (string, map[string][]storageAttachment) {
	appUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, corecharm.NewID)
	storagePoolUUID := tc.Must(c, storage.NewStoragePoolUUID)
	unitUUID := tc.Must(c, coreunit.NewUUID)
	unitNetNodeUUID := tc.Must(c, network.NewNetNodeUUID)

	ctx := c.Context()

	_, err := s.DB().ExecContext(
		ctx,
		"INSERT INTO charm (uuid, reference_name, architecture_id) VALUES ($1, $2, 0)",
		charmUUID.String(), "testcharm",
	)
	c.Assert(err, tc.ErrorIsNil)

	// create charm storage records
	for name, cs := range charmStorage {
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO charm_storage (charm_uuid, name, storage_kind_id, count_min,
                           count_max, shared)
VALUES ($1, $2, 1, $3, -1, false)
`,
			charmUUID.String(), name, cs.CharmMin,
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	_, err = s.DB().ExecContext(
		ctx,
		"INSERT INTO application (uuid, charm_uuid, name, life_id, space_uuid) VALUES ($1, $2, $3, 0, $4)",
		appUUID.String(), charmUUID, "testapp", corenetwork.AlphaSpaceId,
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(
		ctx, "INSERT INTO net_node VALUES ($1)", unitNetNodeUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(
		ctx,
		`
INSERT INTO unit (uuid, name, application_uuid, charm_uuid, net_node_uuid, life_id)
VALUES ($1, $2, $3, $4, $5, 0)
`,
		unitUUID.String(),
		"testapp/0",
		appUUID.String(),
		charmUUID.String(),
		unitNetNodeUUID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(
		ctx,
		`
INSERT INTO storage_pool (uuid, name, type)
VALUES ($1, 'removal-storage-pool', 'removal-storage-provider')
`,
		storagePoolUUID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)

	id := 0
	rval := make(map[string][]storageAttachment, len(charmStorage))
	createUnitStorage := func(name string) {
		siUUID := tc.Must(c, storage.NewStorageInstanceUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_instance (uuid, charm_name, storage_name, storage_kind_id,
                              storage_id, life_id, storage_pool_uuid,
                              requested_size_mib)
VALUES ($1, 'testcharm', $2, 1, $3, 1, $4, 1024)
`,
			siUUID.String(),
			name,
			siUUID.String(),
			storagePoolUUID.String(),
		)
		c.Assert(err, tc.ErrorIsNil)

		saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id)
VALUES ($1, $2, $3, 0)
			`,
			saUUID.String(), siUUID.String(), unitUUID.String(),
		)
		c.Assert(err, tc.ErrorIsNil)

		fsUUID := tc.Must(c, storage.NewFilesystemUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id)
VALUES ($1, $2, 0, $3)
			`,
			fsUUID.String(), strconv.Itoa(id), indeterminateProvisioningScope(),
		)
		c.Assert(err, tc.ErrorIsNil)

		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_instance_filesystem (storage_instance_uuid, storage_filesystem_uuid)
VALUES ($1, $2)
			`,
			siUUID.String(), fsUUID.String(),
		)
		c.Assert(err, tc.ErrorIsNil)

		fsaUUID := tc.Must(c, storage.NewFilesystemAttachmentUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_filesystem_attachment (uuid, storage_filesystem_uuid, net_node_uuid, life_id, provision_scope_id)
VALUES ($1, $2, $3, 0, $4)
			`,
			fsaUUID.String(), fsUUID.String(), unitNetNodeUUID.String(), indeterminateProvisioningScope(),
		)
		c.Assert(err, tc.ErrorIsNil)

		volUUID := tc.Must(c, storage.NewVolumeUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id)
VALUES ($1, $2, 0, $3)
			`,
			volUUID.String(), strconv.Itoa(id), indeterminateProvisioningScope(),
		)
		c.Assert(err, tc.ErrorIsNil)

		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_instance_volume (storage_instance_uuid, storage_volume_uuid)
VALUES ($1, $2)
			`,
			siUUID.String(), volUUID.String(),
		)
		c.Assert(err, tc.ErrorIsNil)

		vaUUID := tc.Must(c, storage.NewVolumeAttachmentUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_volume_attachment (uuid, storage_volume_uuid, net_node_uuid, life_id, provision_scope_id)
VALUES ($1, $2, $3, 0, $4)
			`,
			vaUUID.String(), volUUID.String(), unitNetNodeUUID.String(), indeterminateProvisioningScope(),
		)
		c.Assert(err, tc.ErrorIsNil)

		vapUUID := tc.Must(c, storage.NewVolumeAttachmentPlanUUID)
		_, err = s.DB().ExecContext(
			ctx,
			`
INSERT INTO storage_volume_attachment_plan (uuid, storage_volume_uuid, net_node_uuid, life_id, provision_scope_id)
VALUES ($1, $2, $3, 0, $4)
			`,
			vapUUID.String(), volUUID.String(), unitNetNodeUUID.String(), indeterminateProvisioningScope(),
		)
		c.Assert(err, tc.ErrorIsNil)

		rval[name] = append(rval[name], storageAttachment{
			StorageAttachmentUUID:    saUUID.String(),
			FilesystemAttachmentUUID: fsaUUID.String(),
			VolumeAttachmentUUID:     vaUUID.String(),
			VolumeAttachmentPlanUUID: vapUUID.String(),
		})
		id++
	}

	for name, cs := range charmStorage {
		for range cs.Fulfilment {
			createUnitStorage(name)
		}
	}

	return unitUUID.String(), rval
}

func (s *storageSuite) TestDeleteVolumeAttachmentPlan(c *tc.C) {
	ctx := c.Context()

	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.DeleteVolumeAttachmentPlan(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Attachment is gone.
	var dummy string
	row := s.DB().QueryRowContext(ctx, "SELECT uuid FROM storage_volume_attachment_plan WHERE uuid = $1", vapUUID)
	c.Check(row.Scan(&dummy), tc.ErrorIs, sql.ErrNoRows)
}

func (s *storageSuite) TestVolumeAttachmentPlanScheduleRemoval(c *tc.C) {
	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	when := time.Now().UTC()
	err := st.VolumeAttachmentPlanScheduleRemoval(
		c.Context(), "removal-uuid", vapUUID, false, when,
	)
	c.Assert(err, tc.ErrorIsNil)

	// We should have a removal job scheduled immediately.
	row := s.DB().QueryRow(
		"SELECT removal_type_id, entity_uuid, force, scheduled_for FROM removal WHERE uuid = $1",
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

	c.Check(removalTypeID, tc.Equals, 10)
	c.Check(rUUID, tc.Equals, vapUUID)
	c.Check(force, tc.Equals, false)
	c.Check(scheduledFor, tc.Equals, when)
}

func (s *storageSuite) TestGetVolumeAttachmentPlanLifeNotFound(c *tc.C) {
	ctx := c.Context()

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	_, err := st.GetVolumeAttachmentPlanLife(ctx, "some-vap-uuid")
	c.Assert(err, tc.ErrorIs,
		storageprovisioningerrors.VolumeAttachmentPlanNotFound)
}

func (s *storageSuite) TestGetVolumeAttachmentPlanLifeAlive(c *tc.C) {
	ctx := c.Context()

	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeAttachmentPlanLife(c, vapUUID, 0)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentPlanLife(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)
}

func (s *storageSuite) TestGetVolumeAttachmentPlanLifeDying(c *tc.C) {
	ctx := c.Context()

	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeAttachmentPlanLife(c, vapUUID, 1)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentPlanLife(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *storageSuite) TestGetVolumeAttachmentPlanLifeDead(c *tc.C) {
	ctx := c.Context()

	_, _, vapUUID := s.addAttachedVolumeWithPlan(c)
	s.setVolumeAttachmentPlanLife(c, vapUUID, 2)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	l, err := st.GetVolumeAttachmentPlanLife(ctx, vapUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dead)
}

func (s *storageSuite) bindVolumeToStorageInstance(c *tc.C, siUUID, volUUID string) {
	ctx := c.Context()

	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_instance_volume (storage_instance_uuid, storage_volume_uuid) VALUES ($1, $2)",
		siUUID, volUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

// addUnit inserts a bare-bones alive unit with the input UUID.
func (s *storageSuite) addUnit(c *tc.C, unitUUID string) {
	ctx := c.Context()

	charm := "some-charm-uuid"
	_, err := s.DB().ExecContext(ctx, `
INSERT INTO charm (uuid, reference_name, architecture_id)
VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING`,
		charm, charm, 0)
	c.Assert(err, tc.ErrorIsNil)

	app := "some-app-uuid"
	_, err = s.DB().ExecContext(ctx, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (uuid) DO NOTHING`,
		app, app, 0, charm, corenetwork.AlphaSpaceId)
	c.Assert(err, tc.ErrorIsNil)

	node := "net-node-" + unitUUID
	_, err = s.DB().ExecContext(ctx, "INSERT INTO net_node (uuid) VALUES ($1)", node)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO unit (uuid, name, life_id, application_uuid, charm_uuid, net_node_uuid) VALUES ($1, $2, $3, $4, $5, $6)",
		unitUUID, unitUUID, 0, app, charm, node)
	c.Assert(err, tc.ErrorIsNil)
}

// addStorageAttachment attaches a bare-bones alive storage instance to the
// unit with the input UUID.
func (s *storageSuite) addStorageAttachment(c *tc.C, saUUID, unitUUID string) {
	ctx := c.Context()

	storagePool := "some-storage-pool-uuid"
	_, err := s.DB().ExecContext(ctx, `
INSERT INTO storage_pool (uuid, name, type)
VALUES ($1, $2, $3)
ON CONFLICT (uuid) DO NOTHING`,
		storagePool, "loop", "loop")
	c.Assert(err, tc.ErrorIsNil)

	storageInstance := "instance-" + saUUID
	_, err = s.DB().ExecContext(ctx, `
INSERT INTO storage_instance (
    uuid, storage_id, storage_kind_id, storage_pool_uuid, requested_size_mib,
    charm_name, storage_name, life_id
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		storageInstance, "storage-"+saUUID, 1, storagePool, 100, "some-charm-uuid", "storage", 0)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id) VALUES ($1, $2, $3, $4)",
		saUUID, storageInstance, unitUUID, 0)
	c.Assert(err, tc.ErrorIsNil)
}

// addAppUnitStorage sets up a unit with a storage attachment.
// The storage instance and attachment UUIDs are returned.
func (s *storageSuite) addAppUnitStorage(c *tc.C) (string, string) {
	ctx := c.Context()

	charm := "some-charm-uuid"
	_, err := s.DB().ExecContext(ctx, "INSERT INTO charm (uuid, reference_name, architecture_id) VALUES ($1, $2, $3)",
		charm, charm, 0)
	c.Assert(err, tc.ErrorIsNil)

	app := "some-app-uuid"
	_, err = s.DB().ExecContext(
		ctx, "INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES ($1, $2, $3, $4, $5)",
		app, app, 0, charm, corenetwork.AlphaSpaceId,
	)
	c.Assert(err, tc.ErrorIsNil)

	node := "some-net-node-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO net_node (uuid) VALUES ($1)", node)
	c.Assert(err, tc.ErrorIsNil)

	unit := "some-unit-uuid"
	_, err = s.DB().ExecContext(
		ctx,
		"INSERT INTO unit (uuid, name, life_id, application_uuid, charm_uuid, net_node_uuid) VALUES ($1, $2, $3, $4, $5, $6)",
		unit, unit, 0, app, charm, node)
	c.Assert(err, tc.ErrorIsNil)

	storagePool := "some-storage-pool-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_pool (uuid, name, type) VALUES ($1, $2, $3)",
		storagePool, "loop", "loop")
	c.Assert(err, tc.ErrorIsNil)

	storageInstance := "some-storage-instance-uuid"
	_, err = s.DB().Exec(`
INSERT INTO storage_instance (
    uuid, storage_id, storage_kind_id, storage_pool_uuid, requested_size_mib,
    charm_name, storage_name, life_id
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		storageInstance, charm+"/0", 1, storagePool, 100, charm, "storage", 0)
	c.Assert(err, tc.ErrorIsNil)

	storageAttachment := "some-storage-attachment-uuid"
	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_attachment (uuid, storage_instance_uuid, unit_uuid, life_id) VALUES ($1, $2, $3, $4)",
		storageAttachment, storageInstance, unit, 0)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_unit_owner (storage_instance_uuid, unit_uuid) VALUES ($1, $2)", storageInstance, unit)
	c.Assert(err, tc.ErrorIsNil)

	return storageInstance, storageAttachment
}

func (s *storageSuite) addVolume(c *tc.C) string {
	ctx := c.Context()

	volUUID := "some-vol-uuid"
	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		volUUID, "some-vol", 0, indeterminateProvisioningScope(),
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_volume_status (volume_uuid, status_id) VALUES ($1, $2)",
		volUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	return volUUID
}

func (s *storageSuite) addMachineProvisionedVolume(c *tc.C) string {
	ctx := c.Context()

	volUUID := "some-vol-uuid"
	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		volUUID, "some-vol", 0, 1,
	)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_volume_status (volume_uuid, status_id) VALUES ($1, $2)",
		volUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	return volUUID
}

func (s *storageSuite) addFilesystem(c *tc.C) string {
	ctx := c.Context()

	fsUUID := "some-fs-uuid"
	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		fsUUID, "some-fs", 0, indeterminateProvisioningScope(),
	)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_filesystem_status (filesystem_uuid, status_id) VALUES ($1, $2)",
		fsUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	return fsUUID
}

func (s *storageSuite) addMachineProvisionedFilesystem(c *tc.C) string {
	ctx := c.Context()

	fsUUID := "some-fs-uuid"
	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		fsUUID, "some-fs", 0, 1,
	)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_filesystem_status (filesystem_uuid, status_id) VALUES ($1, $2)",
		fsUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	return fsUUID
}

func (s *storageSuite) bindFilesystemToStorageInstance(c *tc.C, siUUID, fsUUID string) {
	ctx := c.Context()

	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO storage_instance_filesystem (storage_instance_uuid, storage_filesystem_uuid) VALUES ($1, $2)",
		siUUID, fsUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

// addAttachedFilesystem adds a filesystem, a net node and attaches the two.
// It returns the filesystem UUID and the filesystem attachment UUID.
func (s *storageSuite) addAttachedFilesystem(c *tc.C) (string, string) {
	ctx := c.Context()

	netNodeUUID := "some-net-node-uuid"
	_, err := s.DB().ExecContext(ctx, "INSERT OR IGNORE INTO net_node (uuid) VALUES ($1)",
		netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	fsUUID := "some-fs-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		fsUUID, "some-fs", 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_filesystem_status (filesystem_uuid, status_id) VALUES ($1, $2)",
		fsUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	fsaUUID := "some-fsa-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_filesystem_attachment (uuid, storage_filesystem_uuid, net_node_uuid, life_id, provision_scope_id) VALUES ($1, $2, $3, $4, $5)",
		fsaUUID, fsUUID, netNodeUUID, 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	return fsUUID, fsaUUID
}

// addAttachedVolume adds a volume, a net node and attaches the two.
// It returns the volume UUID and the volume attachment UUID.
func (s *storageSuite) addAttachedVolume(c *tc.C) (string, string) {
	ctx := c.Context()

	netNodeUUID := "some-net-node-uuid"
	_, err := s.DB().ExecContext(ctx, "INSERT OR IGNORE INTO net_node (uuid) VALUES ($1)",
		netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	volUUID := "some-vol-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		volUUID, "some-vol", 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(ctx,
		"INSERT INTO storage_volume_status (volume_uuid, status_id) VALUES ($1, $2)",
		volUUID, 0,
	)
	c.Assert(err, tc.ErrorIsNil)

	vaUUID := "some-va-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_volume_attachment (uuid, storage_volume_uuid, net_node_uuid, life_id, provision_scope_id) VALUES ($1, $2, $3, $4, $5)",
		vaUUID, volUUID, netNodeUUID, 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	return volUUID, vaUUID
}

// addAttachedVolumeWithPlan adds a volume, a net node and attaches the two with
// an attachment plan as well.
// It returns the volume UUID, the volume attachment UUID and the volume
// attachment plan UUID.
func (s *storageSuite) addAttachedVolumeWithPlan(c *tc.C) (string, string, string) {
	ctx := c.Context()

	netNodeUUID := "some-net-node-uuid"
	_, err := s.DB().ExecContext(ctx, "INSERT OR IGNORE INTO net_node (uuid) VALUES ($1)",
		netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	volUUID := "some-vol-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)",
		volUUID, "some-vol", 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	vaUUID := "some-va-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_volume_attachment (uuid, storage_volume_uuid, net_node_uuid, life_id, provision_scope_id) VALUES ($1, $2, $3, $4, $5)",
		vaUUID, volUUID, netNodeUUID, 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	vapUUID := "some-vap-uuid"
	_, err = s.DB().ExecContext(ctx, "INSERT INTO storage_volume_attachment_plan (uuid, storage_volume_uuid, net_node_uuid, life_id, provision_scope_id) VALUES ($1, $2, $3, $4, $5)",
		vapUUID, volUUID, netNodeUUID, 0, indeterminateProvisioningScope())
	c.Assert(err, tc.ErrorIsNil)

	return volUUID, vaUUID, vapUUID
}

// setStorageAttachmentDead is a testing helper method for setting the life of
// a storage attachment to "dead".
func (s *storageSuite) setStorageAttachmentDead(c *tc.C, saUUID string) {
	_, err := s.DB().ExecContext(
		c.Context(),
		"UPDATE storage_attachment SET life_id = 1 WHERE uuid = $1",
		saUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setStorageAttachmentLife(
	c *tc.C, saUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_attachment SET life_id = $1 WHERE uuid = $2", lifeId, saUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setStorageInstanceLife(
	c *tc.C, siUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_instance SET life_id = $1 WHERE uuid = $2", lifeId, siUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setVolumeLife(
	c *tc.C, volUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_volume SET life_id = $1 WHERE uuid = $2", lifeId, volUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setFilesystemLife(
	c *tc.C, fsUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_filesystem SET life_id = $1 WHERE uuid = $2", lifeId, fsUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setFilesystemAttachmentLife(
	c *tc.C, fsaUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_filesystem_attachment SET life_id = $1 WHERE uuid = $2", lifeId, fsaUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setVolumeAttachmentLife(
	c *tc.C, vaUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_volume_attachment SET life_id = $1 WHERE uuid = $2", lifeId, vaUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) setVolumeAttachmentPlanLife(
	c *tc.C, vapUUID string, lifeId int,
) {
	_, err := s.DB().Exec("UPDATE storage_volume_attachment_plan SET life_id = $1 WHERE uuid = $2", lifeId, vapUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) addStorageInstanceVolume(
	c *tc.C, siUUID, volUUID string,
) {
	_, err := s.DB().Exec(`
INSERT INTO storage_instance_volume (storage_instance_uuid, storage_volume_uuid)
VALUES ($1, $2)`, siUUID, volUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) addStorageInstanceFilesystem(
	c *tc.C, siUUID, fsUUID string,
) {
	_, err := s.DB().Exec(`
INSERT INTO storage_instance_filesystem (storage_instance_uuid, storage_filesystem_uuid)
VALUES ($1, $2)`, siUUID, fsUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) deleteStorageAttachment(
	c *tc.C, saUUID string,
) {
	_, err := s.DB().Exec("DELETE FROM storage_attachment WHERE uuid = $1", saUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) deleteVolumeAttachment(
	c *tc.C, vaUUID string,
) {
	_, err := s.DB().Exec("DELETE FROM storage_volume_attachment WHERE uuid = $1", vaUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) addMachine(c *tc.C) string {
	ctx := c.Context()

	node := "some-net-node-uuid"
	_, err := s.DB().ExecContext(ctx, "INSERT INTO net_node (uuid) VALUES ($1)", node)
	c.Assert(err, tc.ErrorIsNil)

	machine := "some-machine-uuid"
	_, err = s.DB().ExecContext(
		ctx,
		"INSERT INTO machine (uuid, name, life_id, net_node_uuid) VALUES ($1, $2, $3, $4)",
		machine, machine, 0, node)
	c.Assert(err, tc.ErrorIsNil)

	return machine
}

func (s *storageSuite) addMachineVolume(c *tc.C, machineUUID, volUUID string) {
	ctx := c.Context()

	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO machine_volume (machine_uuid, volume_uuid) VALUES ($1, $2)",
		machineUUID, volUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *storageSuite) addMachineFilesystem(c *tc.C, machineUUID, fsUUID string) {
	ctx := c.Context()

	_, err := s.DB().ExecContext(ctx,
		"INSERT INTO machine_filesystem (machine_uuid, filesystem_uuid) VALUES ($1, $2)",
		machineUUID, fsUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func indeterminateProvisioningScope() int {
	return rand.Intn(2)
}

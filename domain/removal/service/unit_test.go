// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/collections/set"
	"github.com/juju/tc"

	corecharmtesting "github.com/juju/juju/core/charm/testing"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	coresecrets "github.com/juju/juju/core/secrets"
	unit "github.com/juju/juju/core/unit"
	unittesting "github.com/juju/juju/core/unit/testing"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
	removal "github.com/juju/juju/domain/removal"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/domain/removal/internal"
	"github.com/juju/juju/domain/storage"
	storageerrors "github.com/juju/juju/domain/storage/errors"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/vault"
)

type unitSuite struct {
	baseSuite
}

func TestUnitSuite(t *testing.T) {
	tc.Run(t, &unitSuite{})
}

func (s *unitSuite) TestRemoveUnitNoForceMachineAndStorageSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	mUUID := "some-machine-uuid"
	saUUID := "some-storage-attachment-uuid"

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{
		MachineUUID: &mUUID,
		CascadedStorageLives: internal.CascadedStorageLives{
			CascadedStorageAttachmentLives: internal.CascadedStorageAttachmentLives{
				StorageAttachmentUUIDs: []string{saUUID},
			},
		},
	}, nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), mUUID, false, when.UTC()).Return(nil)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), saUUID, false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveUnitNoForceIgnoresWaitForCascadedJobs ensures that a
// non-forced unit removal ignores the wait duration for the whole
// cascade: the machine the unit was the last one on is scheduled
// immediately, not at now+wait.
func (s *unitSuite) TestRemoveUnitNoForceIgnoresWaitForCascadedJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	mUUID := "some-machine-uuid"

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{
		MachineUUID: &mUUID,
	}, nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), mUUID, false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveUnitForceWaitSchedulesMachineJobImmediatelyAndAfterWait
// ensures that a forced unit removal with a wait duration schedules
// the machine the unit was the last one on twice, like the unit
// itself: a normal removal job scheduled immediately, and a forced one
// scheduled after the wait duration.
func (s *unitSuite) TestRemoveUnitForceWaitSchedulesMachineJobImmediatelyAndAfterWait(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	mUUID := "some-machine-uuid"

	when := time.Now()
	// The unit job is scheduled twice, and so is the machine job.
	s.clock.EXPECT().Now().Return(when).Times(4)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{
		MachineUUID: &mUUID,
	}, nil)
	// The unit's own jobs: the first normal removal scheduled
	// immediately, the forced removal scheduled after the wait duration.
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil)

	// The machine the unit was the last one on follows the same pattern.
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), mUUID, false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), mUUID, true, when.UTC().Add(time.Minute)).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitForceWaitSchedulesCharmRemovalOnce(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	charmUUID := corecharmtesting.GenCharmID(c).String()

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).Times(3)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{
		CharmUUID: &charmUUID,
	}, nil)
	gomock.InOrder(
		exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil),
		exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil),
		exp.CharmScheduleRemoval(gomock.Any(), tc.Bind(tc.IsNonZeroUUID), charmUUID, when.UTC()).Return(nil),
	)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitForceNoWaitSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{}, nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), true, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, true, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitForceWaitSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{}, nil)
	// The first normal removal scheduled immediately.
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)

	// The forced removal scheduled after the wait duration.
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitRetrySchedulesRemovalJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	mUUID := "machine-1"
	charmUUID := corecharmtesting.GenCharmID(c).String()
	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedUnitLives{
		MachineUUID: &mUUID,
		CharmUUID:   &charmUUID,
		CascadedStorageLives: internal.CascadedStorageLives{
			CascadedStorageAttachmentLives: internal.CascadedStorageAttachmentLives{
				StorageAttachmentUUIDs:    []string{"storage-attachment-1"},
				FileSystemAttachmentUUIDs: []string{"filesystem-attachment-1"},
				VolumeAttachmentUUIDs:     []string{"volume-attachment-1"},
				VolumeAttachmentPlanUUIDs: []string{"volume-attachment-plan-1"},
			},
			CascadedStorageInstanceLives: internal.CascadedStorageInstanceLives{
				StorageInstanceUUIDs: []string{"storage-instance-1"},
				FileSystemUUIDs:      []string{"filesystem-1"},
				VolumeUUIDs:          []string{"volume-1"},
			},
		},
	}

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil).Times(2)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(cascaded, nil).Times(2)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil).Times(2)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil).Times(2)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "storage-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.FilesystemAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeAttachmentPlanScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-plan-1", false, when.UTC()).Return(nil).Times(2)
	exp.FilesystemScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeScheduleRemoval(gomock.Any(), gomock.Any(), "volume-1", false, when.UTC()).Return(nil).Times(2)
	exp.StorageInstanceScheduleRemoval(gomock.Any(), gomock.Any(), "storage-instance-1", false, when.UTC()).Return(nil).Times(2)
	exp.CharmScheduleRemoval(gomock.Any(), tc.Bind(tc.IsNonZeroUUID), charmUUID, when.UTC()).Return(nil).Times(2)

	jobUUID1, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID1.Validate(), tc.ErrorIsNil)

	jobUUID2, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID2.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitRetryWithForceSchedulesRemovalJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	mUUID := "machine-1"
	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedUnitLives{
		MachineUUID: &mUUID,
		CascadedStorageLives: internal.CascadedStorageLives{
			CascadedStorageAttachmentLives: internal.CascadedStorageAttachmentLives{
				StorageAttachmentUUIDs:    []string{"storage-attachment-1"},
				FileSystemAttachmentUUIDs: []string{"filesystem-attachment-1"},
				VolumeAttachmentUUIDs:     []string{"volume-attachment-1"},
				VolumeAttachmentPlanUUIDs: []string{"volume-attachment-plan-1"},
			},
			CascadedStorageInstanceLives: internal.CascadedStorageInstanceLives{
				StorageInstanceUUIDs: []string{"storage-instance-1"},
				FileSystemUUIDs:      []string{"filesystem-1"},
				VolumeUUIDs:          []string{"volume-1"},
			},
		},
	}

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil).Times(2)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(cascaded, nil).Times(2)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), true, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", true, when.UTC()).Return(nil)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "storage-attachment-1", false, when.UTC()).Return(nil)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "storage-attachment-1", true, when.UTC()).Return(nil)
	exp.FilesystemAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-attachment-1", false, when.UTC()).Return(nil)
	exp.FilesystemAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-attachment-1", true, when.UTC()).Return(nil)
	exp.VolumeAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-1", false, when.UTC()).Return(nil)
	exp.VolumeAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-1", true, when.UTC()).Return(nil)
	exp.VolumeAttachmentPlanScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-plan-1", false, when.UTC()).Return(nil)
	exp.VolumeAttachmentPlanScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-plan-1", true, when.UTC()).Return(nil)
	exp.FilesystemScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-1", false, when.UTC()).Return(nil)
	exp.FilesystemScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-1", true, when.UTC()).Return(nil)
	exp.VolumeScheduleRemoval(gomock.Any(), gomock.Any(), "volume-1", false, when.UTC()).Return(nil)
	exp.VolumeScheduleRemoval(gomock.Any(), gomock.Any(), "volume-1", true, when.UTC()).Return(nil)
	exp.StorageInstanceScheduleRemoval(gomock.Any(), gomock.Any(), "storage-instance-1", false, when.UTC()).Return(nil)
	exp.StorageInstanceScheduleRemoval(gomock.Any(), gomock.Any(), "storage-instance-1", true, when.UTC()).Return(nil)

	jobUUID1, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID1.Validate(), tc.ErrorIsNil)

	jobUUID2, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, true, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID2.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	s.modelState.EXPECT().UnitExists(gomock.Any(), uUUID.String()).Return(false, nil)

	_, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestRemoveUnitCascadeStorage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	siUUID := tc.Must(c, storage.NewStorageInstanceUUID)
	saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	fsUUID := tc.Must(c, storage.NewFilesystemUUID)
	fsaUUID := tc.Must(c, storage.NewFilesystemAttachmentUUID)
	volUUID := tc.Must(c, storage.NewVolumeUUID)
	vaUUID := tc.Must(c, storage.NewVolumeAttachmentUUID)
	vapUUID := tc.Must(c, storage.NewVolumeAttachmentPlanUUID)

	when := time.Now().UTC()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedUnitLives{
		CascadedStorageLives: internal.CascadedStorageLives{
			CascadedStorageInstanceLives: internal.CascadedStorageInstanceLives{
				StorageInstanceUUIDs: []string{siUUID.String()},
				FileSystemUUIDs:      []string{fsUUID.String()},
				VolumeUUIDs:          []string{volUUID.String()},
			},
			CascadedStorageAttachmentLives: internal.CascadedStorageAttachmentLives{
				StorageAttachmentUUIDs:    []string{saUUID.String()},
				FileSystemAttachmentUUIDs: []string{fsaUUID.String()},
				VolumeAttachmentUUIDs:     []string{vaUUID.String()},
				VolumeAttachmentPlanUUIDs: []string{vapUUID.String()},
			},
		},
	}

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(
		gomock.Any(), uUUID.String(), false,
	).Return(cascaded, nil)
	exp.UnitScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), uUUID.String(), false, when,
	).Return(nil)
	exp.StorageInstanceScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), siUUID.String(), false, when,
	).Return(nil)
	exp.StorageAttachmentScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), saUUID.String(), false, when,
	).Return(nil)
	exp.FilesystemScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), fsUUID.String(), false, when,
	).Return(nil)
	exp.FilesystemAttachmentScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), fsaUUID.String(), false, when,
	).Return(nil)
	exp.VolumeScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), volUUID.String(), false, when,
	).Return(nil)
	exp.VolumeAttachmentScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), vaUUID.String(), false, when,
	).Return(nil)
	exp.VolumeAttachmentPlanScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), vapUUID.String(), false, when,
	).Return(nil)

	svc := s.newService(c)
	jobUUID, err := svc.RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestRemoveUnitDoesNotRevokeLeadership(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)
	when := time.Now()
	s.clock.EXPECT().Now().Return(when)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.EnsureUnitNotAliveCascade(gomock.Any(), uUUID.String(), false).Return(internal.CascadedUnitLives{}, nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), uUUID.String(), false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveUnit(c.Context(), uUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *unitSuite) TestProcessRemovalJobInvalidJobType(c *tc.C) {
	var invalidJobType removal.JobType = 500

	job := removal.Job{
		RemovalType: invalidJobType,
	}

	err := s.newService(c).processUnitRemovalJob(c.Context(), job)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobTypeNotValid)
}

func (s *unitSuite) TestExecuteJobForUnitNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(-1, applicationerrors.UnitNotFound)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUnitError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(-1, errors.Errorf("the front fell off"))

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestExecuteJobForUnitStillAlive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Alive, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)
}

func (s *unitSuite) TestExecuteJobForUnitDeadDeleteUnit(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUnitDeadDyingUnitWithNoEntities(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil)
	exp.MarkUnitAsDeadWithNoEntities(gomock.Any(), j.EntityUUID).Return(nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUnitDeadJujuSecretsDeleteUnit(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil)
	exp.DeleteUnitOwnedSecretContent(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: juju.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUnitDeadExternalSecretsDeleteUnit(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	uri := coresecrets.NewURI()
	secretExternalRefs := []string{uri.Name(1), uri.Name(2), uri.Name(3)}

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(secretExternalRefs, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)

	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)
	for i, id := range secretExternalRefs {
		var err error
		if i == 0 {
			err = errors.New("no matter; we only log it as a warning")
		}
		s.secretBackend.EXPECT().DeleteContent(c.Context(), id).Return(err)
	}
	s.secretBackendProvider.EXPECT().CleanupSecrets(
		gomock.Any(), sbCfg,
		coresecrets.Accessor{Kind: coresecrets.ModelAccessor, ID: s.modelUUID.String()},
		provider.SecretRevisions{uri.ID: set.NewStrings()},
	).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobWithForceRevokesLeadershipAfterLeavingScopes(c *tc.C) {
	defer s.setupMocks(c).Finish()

	ruUUID := "some-relation-unit"

	j := newUnitJob(c)
	j.Force = true

	exp := s.modelState.EXPECT()
	gomock.InOrder(
		exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil),
		exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return([]string{ruUUID}, nil),
		exp.LeaveScope(gomock.Any(), ruUUID).Return(nil),
		exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil),
		s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil),
	)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, true).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobLeaveScopeErrorDoesNotRevokeLeadership(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)
	j.Force = true
	ruUUID := "some-relation-unit"

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return([]string{ruUUID}, nil)
	exp.LeaveScope(gomock.Any(), ruUUID).Return(errors.New("cannot leave scope"))

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, `removing relation unit .*: cannot leave scope`)
}

func (s *unitSuite) TestExecuteJobForUnitDeadDeleteUnitError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(nil)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(errors.Errorf("the front fell off"))

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestExecuteJobForDyingUnitWithLiveEntitiesDoesNotRevokeLeadership(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil)
	exp.MarkUnitAsDeadWithNoEntities(gomock.Any(), j.EntityUUID).Return(removalerrors.EntityStillAlive)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityNotDead)
}

func (s *unitSuite) TestExecuteJobForUnitLeadershipRevocationError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(errors.New("lease unavailable"))

	// No destructive cleanup is expected when leadership cannot be revoked.
	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, `revoking leadership for unit .*: lease unavailable`)
}

func (s *unitSuite) TestExecuteJobForUnitDeadDeleteUnitClaimNotHeld(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUnitJob(c)

	exp := s.modelState.EXPECT()
	exp.GetUnitLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetRelationUnitsForUnit(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.GetApplicationNameAndUnitNameByUnitUUID(gomock.Any(), j.EntityUUID).Return("foo", "foo/0", nil)
	s.revoker.EXPECT().RevokeLeadership("foo", unit.Name("foo/0")).Return(leadership.ErrClaimNotHeld)
	exp.GetUnitOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteUnitOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteUnit(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestMarkUnitAsDead(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(true, nil)
	exp.MarkUnitAsDead(gomock.Any(), uUUID.String()).Return(nil)

	err := s.newService(c).MarkUnitAsDead(c.Context(), uUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestMarkUnitAsDeadUnitDoesNotExist(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(false, nil)

	err := s.newService(c).MarkUnitAsDead(c.Context(), uUUID)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *unitSuite) TestMarkUnitAsDeadError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	uUUID := unittesting.GenUnitUUID(c)

	exp := s.modelState.EXPECT()
	exp.UnitExists(gomock.Any(), uUUID.String()).Return(false, errors.Errorf("the front fell off"))

	err := s.newService(c).MarkUnitAsDead(c.Context(), uUUID)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsInvalidUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unit.UUID(""),
	)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsUnitNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(-1, applicationerrors.UnitNotFound)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsUnitAlive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Alive, nil)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsUnitDead(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dead, nil)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsUnitLifeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(-1, errors.New("the front fell off"))

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsGetterError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return(nil, errors.New("the front fell off"))

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsNoAttachments(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return(nil, nil)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsOneAttachment(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	when := time.Now().UTC()
	s.clock.EXPECT().Now().Return(when)
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return([]string{saUUID.String()}, nil)
	s.modelState.EXPECT().UndeployedUnitScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), saUUID.String(), false, when,
	).Return(nil)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsMultipleAttachments(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	saUUIDs := []string{
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
	}
	s.clock.EXPECT().Now().Return(time.Now().UTC()).AnyTimes()
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return(saUUIDs, nil)

	var jobUUIDs []string
	s.modelState.EXPECT().UndeployedUnitScheduleRemoval(
		gomock.Any(), gomock.Any(), gomock.Any(), false, gomock.Any(),
	).DoAndReturn(func(
		_ context.Context, jobUUID, _ string, _ bool, _ time.Time,
	) error {
		jobUUIDs = append(jobUUIDs, jobUUID)
		return nil
	}).Times(2)

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUIDs, tc.HasLen, 2)
	c.Check(jobUUIDs[0] != jobUUIDs[1], tc.IsTrue)
	for _, jobUUID := range jobUUIDs {
		c.Check(removal.UUID(jobUUID).Validate(), tc.ErrorIsNil)
	}
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsScheduleError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	s.clock.EXPECT().Now().Return(time.Now().UTC())
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return([]string{saUUID.String()}, nil)
	s.modelState.EXPECT().UndeployedUnitScheduleRemoval(
		gomock.Any(), gomock.Any(), saUUID.String(), false, gomock.Any(),
	).Return(errors.New("the front fell off"))

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestUndeployedUnitScheduleRemovalsPartialError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	unitUUID := tc.Must(c, unit.NewUUID)
	saUUIDs := []string{
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
		tc.Must(c, storage.NewStorageAttachmentUUID).String(),
	}
	s.clock.EXPECT().Now().Return(time.Now().UTC()).AnyTimes()
	s.modelState.EXPECT().GetUnitLife(
		gomock.Any(), unitUUID.String(),
	).Return(life.Dying, nil)
	s.modelState.EXPECT().GetStorageAttachmentUUIDsForUnit(
		gomock.Any(), unitUUID.String(),
	).Return(saUUIDs, nil)
	s.modelState.EXPECT().UndeployedUnitScheduleRemoval(
		gomock.Any(), gomock.Any(), saUUIDs[0], false, gomock.Any(),
	).Return(nil)
	s.modelState.EXPECT().UndeployedUnitScheduleRemoval(
		gomock.Any(), gomock.Any(), saUUIDs[1], false, gomock.Any(),
	).Return(errors.New("the front fell off"))

	err := s.newService(c).UndeployedUnitScheduleRemovals(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestProcessUndeployedUnitRemovalJobWrongType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	err := s.newService(c).processUndeployedUnitRemovalJob(
		c.Context(), newStorageAttachmentJob(c),
	)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobTypeNotValid)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	cascaded := internal.CascadedStorageProvisionedAttachmentLives{
		FileSystemAttachmentUUIDs: []string{
			tc.Must(c, storage.NewFilesystemAttachmentUUID).String(),
		},
		VolumeAttachmentUUIDs: []string{
			tc.Must(c, storage.NewVolumeAttachmentUUID).String(),
		},
		VolumeAttachmentPlanUUIDs: []string{
			tc.Must(c, storage.NewVolumeAttachmentPlanUUID).String(),
		},
	}
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(life.Dying, nil)
	s.modelState.EXPECT().EnsureStorageAttachmentDeadCascade(
		gomock.Any(), j.EntityUUID,
	).Return(cascaded, nil)
	s.modelState.EXPECT().DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(-1, storageerrors.StorageAttachmentNotFound)
	s.modelState.EXPECT().DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitAlive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(life.Alive, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitDead(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(life.Dead, nil)
	s.modelState.EXPECT().EnsureStorageAttachmentDeadCascade(
		gomock.Any(), j.EntityUUID,
	).Return(internal.CascadedStorageProvisionedAttachmentLives{}, nil)
	s.modelState.EXPECT().DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitCascadeNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(life.Dying, nil)
	s.modelState.EXPECT().EnsureStorageAttachmentDeadCascade(
		gomock.Any(), j.EntityUUID,
	).Return(
		internal.CascadedStorageProvisionedAttachmentLives{},
		storageerrors.StorageAttachmentNotFound,
	)
	s.modelState.EXPECT().DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitLifeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(-1, errors.New("the front fell off"))

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *unitSuite) TestExecuteJobForUndeployedUnitCascadeError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newUndeployedUnitJob(c)
	s.modelState.EXPECT().GetStorageAttachmentLife(
		gomock.Any(), j.EntityUUID,
	).Return(life.Dying, nil)
	s.modelState.EXPECT().EnsureStorageAttachmentDeadCascade(
		gomock.Any(), j.EntityUUID,
	).Return(
		internal.CascadedStorageProvisionedAttachmentLives{},
		errors.New("the front fell off"),
	)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func newUndeployedUnitJob(c *tc.C) removal.Job {
	jUUID, err := removal.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	return removal.Job{
		UUID:        jUUID,
		RemovalType: removal.UndeployedUnitJob,
		EntityUUID:  tc.Must(c, storage.NewStorageAttachmentUUID).String(),
	}
}

func newUnitJob(c *tc.C) removal.Job {
	jUUID, err := removal.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	return removal.Job{
		UUID:        jUUID,
		RemovalType: removal.UnitJob,
		EntityUUID:  unittesting.GenUnitUUID(c).String(),
	}
}

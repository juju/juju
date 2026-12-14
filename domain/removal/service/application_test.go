// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/collections/set"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharmtesting "github.com/juju/juju/core/charm/testing"
	coremodel "github.com/juju/juju/core/model"
	corerelation "github.com/juju/juju/core/relation"
	coresecrets "github.com/juju/juju/core/secrets"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
	removal "github.com/juju/juju/domain/removal"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/domain/removal/internal"
	"github.com/juju/juju/domain/storage"
	"github.com/juju/juju/internal/errors"
	provider "github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/vault"
)

type applicationSuite struct {
	baseSuite
}

func TestApplicationSuite(t *testing.T) {
	tc.Run(t, &applicationSuite{})
}

func (s *applicationSuite) TestRemoveApplicationDestroyStorageNoForceSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), true).Return(internal.CascadedApplicationLives{}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, true, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationForceNoWaitSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), true, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, true, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationForceWaitSuccess(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{}, nil)

	// The first normal removal scheduled immediately.
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	// The forced removal scheduled after the wait duration.
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveApplicationNoForceIgnoresWaitForCascadedJobs ensures that a
// non-forced application removal ignores the wait duration for the whole
// cascade: the cascaded relations, units and machines are scheduled
// immediately, not at now+wait.
func (s *applicationSuite) TestRemoveApplicationNoForceIgnoresWaitForCascadedJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		RelationUUIDs: []string{"relation-1"},
		UnitUUIDs:     []string{"unit-1"},
		MachineUUIDs:  []string{"machine-1"},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	// The cascaded relation is removed through its public path before its
	// removal job is scheduled.
	exp.GetRelationKind(gomock.Any(), "relation-1").Return(internal.RelationKindOrdinary, nil).Times(2)
	exp.RelationExists(gomock.Any(), "relation-1").Return(true, nil)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-1").Return(nil)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveApplicationForceWaitSchedulesCascadedJobsImmediatelyAndAfterWait
// ensures that a forced application removal with a wait duration
// schedules the cascaded relations, units and machines twice, like the
// application itself: a normal removal job scheduled immediately, and
// a forced one scheduled after the wait duration.
func (s *applicationSuite) TestRemoveApplicationForceWaitSchedulesCascadedJobsImmediatelyAndAfterWait(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	// The application job is scheduled twice, and so are the cascaded
	// relation, unit and machine jobs.
	s.clock.EXPECT().Now().Return(when).Times(8)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		RelationUUIDs: []string{"relation-1"},
		UnitUUIDs:     []string{"unit-1"},
		MachineUUIDs:  []string{"machine-1"},
	}, nil)

	// The application's own jobs: the first normal removal scheduled
	// immediately, the forced removal scheduled after the wait duration.
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil)

	// The cascaded relation is removed through its public path before its
	// normal and forced removal jobs are scheduled.
	exp.GetRelationKind(gomock.Any(), "relation-1").Return(internal.RelationKindOrdinary, nil).Times(3)
	exp.RelationExists(gomock.Any(), "relation-1").Return(true, nil)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-1").Return(nil)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", false, when.UTC()).Return(nil)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", true, when.UTC().Add(time.Minute)).Return(nil)

	// So do the cascaded unit jobs.
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", true, when.UTC().Add(time.Minute)).Return(nil)

	// And the cascaded machine jobs.
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", true, when.UTC().Add(time.Minute)).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationForceWaitSchedulesCharmRemovalOnce(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := corecharmtesting.GenCharmID(c).String()

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).Times(3)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		CharmUUIDs: []string{charmUUID},
	}, nil)
	gomock.InOrder(
		exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil),
		exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), true, when.UTC().Add(time.Minute)).Return(nil),
		exp.CharmScheduleRemoval(gomock.Any(), tc.Bind(tc.IsNonZeroUUID), charmUUID, when.UTC()).Return(nil),
	)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, true, time.Minute)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveApplicationCMRRelationRoutesToRemoteOffererRemoval ensures that a
// cascaded cross-model relation from an application removal is scheduled via
// the remote offerer removal path, not the plain relation removal path. The
// plain relation deletion does not remove the cross-model relation children,
// and fails with a foreign key constraint.
func (s *applicationSuite) TestRemoveApplicationCMRRelationRoutesToRemoteOffererRemoval(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	relUUID := tc.Must(c, corerelation.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		RelationUUIDs: []string{relUUID.String()},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	// The public remote offerer removal path cascades synthetic units
	// before it schedules the relation removal job.
	exp.GetRelationKind(gomock.Any(), relUUID.String()).Return(internal.RelationKindWithRemoteOfferer, nil)
	exp.RelationWithRemoteOffererExists(gomock.Any(), relUUID.String()).Return(true, nil)
	exp.EnsureRelationWithRemoteOffererNotAliveCascade(gomock.Any(), relUUID.String()).Return(nil)
	exp.RelationWithRemoteOffererScheduleRemoval(gomock.Any(), gomock.Any(), relUUID.String(), false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

// TestRemoveApplicationCMRRelationRoutesToRemoteConsumerRemoval ensures that a
// cascaded cross-model relation consumed by a remote model is scheduled via
// the remote consumer removal path, not the plain relation removal path. The
// plain relation deletion does not remove the cross-model relation children,
// and fails with a foreign key constraint.
func (s *applicationSuite) TestRemoveApplicationCMRRelationRoutesToRemoteConsumerRemoval(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	relUUID := tc.Must(c, corerelation.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		RelationUUIDs: []string{relUUID.String()},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	// The public remote consumer removal path cascades and departs
	// synthetic units before it schedules the relation removal job.
	exp.GetRelationKind(gomock.Any(), relUUID.String()).Return(internal.RelationKindWithRemoteConsumer, nil)
	exp.RelationWithRemoteConsumerExists(gomock.Any(), relUUID.String()).Return(true, nil)
	exp.EnsureRelationWithRemoteConsumerNotAliveCascade(gomock.Any(), relUUID.String()).Return(
		internal.CascadedRelationWithRemoteConsumerLives{}, nil,
	)
	exp.RelationWithRemoteConsumerScheduleRemoval(gomock.Any(), gomock.Any(), relUUID.String(), false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationRetrySchedulesRemovalJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := corecharmtesting.GenCharmID(c).String()
	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedApplicationLives{
		RelationUUIDs: []string{"relation-1"},
		UnitUUIDs:     []string{"unit-1"},
		MachineUUIDs:  []string{"machine-1"},
		CharmUUIDs:    []string{charmUUID},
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
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil).Times(2)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(cascaded, nil).Times(2)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil).Times(2)
	exp.GetRelationKind(gomock.Any(), "relation-1").Return(internal.RelationKindOrdinary, nil).Times(4)
	exp.RelationExists(gomock.Any(), "relation-1").Return(true, nil).Times(2)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-1").Return(nil).Times(2)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", false, when.UTC()).Return(nil).Times(2)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", false, when.UTC()).Return(nil).Times(2)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil).Times(2)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "storage-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.FilesystemAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeAttachmentPlanScheduleRemoval(gomock.Any(), gomock.Any(), "volume-attachment-plan-1", false, when.UTC()).Return(nil).Times(2)
	exp.FilesystemScheduleRemoval(gomock.Any(), gomock.Any(), "filesystem-1", false, when.UTC()).Return(nil).Times(2)
	exp.VolumeScheduleRemoval(gomock.Any(), gomock.Any(), "volume-1", false, when.UTC()).Return(nil).Times(2)
	exp.StorageInstanceScheduleRemoval(gomock.Any(), gomock.Any(), "storage-instance-1", false, when.UTC()).Return(nil).Times(2)
	exp.CharmScheduleRemoval(gomock.Any(), tc.Bind(tc.IsNonZeroUUID), charmUUID, when.UTC()).Return(nil).Times(2)

	jobUUID1, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID1.Validate(), tc.ErrorIsNil)

	jobUUID2, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID2.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationRetryWithForceSchedulesRemovalJobs(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	when := time.Now()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedApplicationLives{
		RelationUUIDs: []string{"relation-1"},
		UnitUUIDs:     []string{"unit-1"},
		MachineUUIDs:  []string{"machine-1"},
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
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil).Times(2)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(cascaded, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(cascaded, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), true, when.UTC()).Return(nil)
	exp.GetRelationKind(gomock.Any(), "relation-1").Return(internal.RelationKindOrdinary, nil).Times(4)
	exp.RelationExists(gomock.Any(), "relation-1").Return(true, nil).Times(2)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-1").Return(nil).Times(2)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", false, when.UTC()).Return(nil)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", true, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", true, when.UTC()).Return(nil)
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

	jobUUID1, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID1.Validate(), tc.ErrorIsNil)

	jobUUID2, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, true, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID2.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	s.modelState.EXPECT().ApplicationExists(gomock.Any(), appUUID.String()).Return(false, nil)

	_, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *applicationSuite) TestRemoveApplicationNoForceSuccessWithUnitsAndStorage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		UnitUUIDs: []string{"unit-1", "unit-2"},
		CascadedStorageLives: internal.CascadedStorageLives{
			CascadedStorageAttachmentLives: internal.CascadedStorageAttachmentLives{
				StorageAttachmentUUIDs: []string{"st-att-unit-1", "st-att-unit-2"},
			},
		},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-1", false, when.UTC()).Return(nil)
	exp.UnitScheduleRemoval(gomock.Any(), gomock.Any(), "unit-2", false, when.UTC()).Return(nil)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "st-att-unit-1", false, when.UTC()).Return(nil)
	exp.StorageAttachmentScheduleRemoval(gomock.Any(), gomock.Any(), "st-att-unit-2", false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationNoForceSuccessWithMachines(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		MachineUUIDs: []string{"machine-1", "machine-2"},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-1", false, when.UTC()).Return(nil)
	exp.MachineScheduleRemoval(gomock.Any(), gomock.Any(), "machine-2", false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationNoForceSuccessWithRelations(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	when := time.Now()
	s.clock.EXPECT().Now().Return(when).MinTimes(1)

	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(gomock.Any(), appUUID.String(), false).Return(internal.CascadedApplicationLives{
		RelationUUIDs: []string{"relation-1", "relation-2"},
	}, nil)
	exp.ApplicationScheduleRemoval(gomock.Any(), gomock.Any(), appUUID.String(), false, when.UTC()).Return(nil)

	exp.GetRelationKind(gomock.Any(), "relation-1").Return(internal.RelationKindOrdinary, nil).Times(2)
	exp.RelationExists(gomock.Any(), "relation-1").Return(true, nil)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-1").Return(nil)
	exp.GetRelationKind(gomock.Any(), "relation-2").Return(internal.RelationKindOrdinary, nil).Times(2)
	exp.RelationExists(gomock.Any(), "relation-2").Return(true, nil)
	exp.EnsureRelationNotAlive(gomock.Any(), "relation-2").Return(nil)

	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-1", false, when.UTC()).Return(nil)
	exp.RelationScheduleRemoval(gomock.Any(), gomock.Any(), "relation-2", false, when.UTC()).Return(nil)

	jobUUID, err := s.newService(c).RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestRemoveApplicationCascadeStorage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	siUUID := tc.Must(c, storage.NewStorageInstanceUUID)
	saUUID := tc.Must(c, storage.NewStorageAttachmentUUID)
	fsUUID := tc.Must(c, storage.NewFilesystemUUID)
	fsaUUID := tc.Must(c, storage.NewFilesystemAttachmentUUID)
	volUUID := tc.Must(c, storage.NewVolumeUUID)
	vaUUID := tc.Must(c, storage.NewVolumeAttachmentUUID)
	vapUUID := tc.Must(c, storage.NewVolumeAttachmentPlanUUID)

	when := time.Now().UTC()
	s.clock.EXPECT().Now().Return(when).AnyTimes()

	cascaded := internal.CascadedApplicationLives{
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
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.EnsureApplicationNotAliveCascade(
		gomock.Any(), appUUID.String(), false,
	).Return(cascaded, nil)
	exp.ApplicationScheduleRemoval(
		gomock.Any(), tc.Bind(tc.IsNonZeroUUID), appUUID.String(), false, when,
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
	jobUUID, err := svc.RemoveApplication(c.Context(), appUUID, false, false, 0)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(jobUUID.Validate(), tc.ErrorIsNil)
}

func (s *applicationSuite) TestProcessRemovalJobInvalidJobType(c *tc.C) {
	var invalidJobType removal.JobType = 500

	job := removal.Job{
		RemovalType: invalidJobType,
	}

	err := s.newService(c).processApplicationRemovalJob(c.Context(), job)
	c.Check(err, tc.ErrorIs, removalerrors.RemovalJobTypeNotValid)
}

func (s *applicationSuite) TestExecuteJobForApplicationNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(-1, applicationerrors.ApplicationNotFound)
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestExecuteJobForApplicationError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(-1, errors.Errorf("the front fell off"))

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorMatches, ".*the front fell off")
}

func (s *applicationSuite) TestExecuteJobForApplicationStillAlive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Alive, nil)

	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)
}

func (s *applicationSuite) TestMarkApplicationAsDead(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.GetApplicationLife(gomock.Any(), appUUID.String()).Return(life.Dying, nil)
	exp.GetApplicationUnitAndRelationCount(gomock.Any(), appUUID.String()).Return(0, 0, nil)
	exp.MarkApplicationAsDead(gomock.Any(), appUUID.String()).Return(nil)

	err := s.newService(c).markApplicationAsDead(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestMarkApplicationAsDeadNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	s.modelState.EXPECT().ApplicationExists(gomock.Any(), appUUID.String()).Return(false, nil)

	err := s.newService(c).markApplicationAsDead(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *applicationSuite) TestMarkApplicationAsDeadWithUnitsReturnsIncomplete(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.GetApplicationLife(gomock.Any(), appUUID.String()).Return(life.Dying, nil)
	exp.GetApplicationUnitAndRelationCount(gomock.Any(), appUUID.String()).Return(1, 0, nil)

	err := s.newService(c).markApplicationAsDead(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationHasUnits)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *applicationSuite) TestMarkApplicationAsDeadNotDying(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)
	exp := s.modelState.EXPECT()
	exp.ApplicationExists(gomock.Any(), appUUID.String()).Return(true, nil)
	exp.GetApplicationLife(gomock.Any(), appUUID.String()).Return(life.Alive, nil)

	err := s.newService(c).markApplicationAsDead(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *applicationSuite) TestEnsureApplicationProviderResourcesRemovedK8sResourcesManaged(c *tc.C) {
	defer s.setupMocks(c).Finish()

	appUUID := tc.Must(c, coreapplication.NewUUID)

	exp := s.modelState.EXPECT()
	exp.GetModelType(gomock.Any()).Return(coremodel.CAAS, nil)
	exp.IsApplicationK8sResourcesManaged(gomock.Any(), appUUID.String()).Return(true, nil)

	err := s.newService(c).ensureApplicationProviderResourcesRemoved(c.Context(), appUUID.String())
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *applicationSuite) TestExecuteJobForApplicationDyingIAASMarksDeadReturnsIncomplete(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	// Called once by processApplicationRemovalJob, once by markApplicationAsDead.
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil).Times(2)
	exp.ApplicationExists(gomock.Any(), j.EntityUUID).Return(true, nil)
	exp.GetApplicationUnitAndRelationCount(gomock.Any(), j.EntityUUID).Return(0, 0, nil)
	exp.MarkApplicationAsDead(gomock.Any(), j.EntityUUID).Return(nil)

	err := s.newService(c).processApplicationRemovalJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *applicationSuite) TestExecuteJobForApplicationDeadCAASReturnsIncomplete(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.CAAS, nil)
	exp.IsApplicationK8sResourcesManaged(gomock.Any(), j.EntityUUID).Return(true, nil)

	err := s.newService(c).processApplicationRemovalJob(c.Context(), j)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *applicationSuite) TestExecuteJobForApplicationDyingForceSkipsDeadGate(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)
	j.Force = true

	// With force, the service skips the dead-state gate entirely and
	// proceeds directly to deletion. No GetModelType or MarkApplicationAsDead
	// calls should occur.
	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dying, nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.GetApplicationOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, true).Return(nil)
	exp.DeleteOrphanedResources(gomock.Any(), gomock.Any()).Return(nil)
	exp.DeleteCharmIfUnused(gomock.Any(), gomock.Any()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	err := s.newService(c).processApplicationRemovalJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestExecuteJobForApplicationDyingDeleteApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.IAAS, nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.GetApplicationOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteOrphanedResources(gomock.Any(), gomock.Any()).Return(nil)
	exp.DeleteCharmIfUnused(gomock.Any(), gomock.Any()).Return(nil)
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

func (s *applicationSuite) TestDeleteCharmForApplicationFails(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.IAAS, nil)
	exp.GetApplicationOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.DeleteOrphanedResources(gomock.Any(), gomock.Any()).Return(nil)
	exp.DeleteCharmIfUnused(gomock.Any(), gomock.Any()).Return(errors.Errorf("the charm is still in use"))
	exp.DeleteJob(gomock.Any(), j.UUID.String()).Return(nil)

	sbCfg := &provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
		},
	}
	s.controllerState.EXPECT().GetActiveModelSecretBackend(gomock.Any(), s.modelUUID.String()).Return(sbCfg, nil)
	s.secretBackendProvider.EXPECT().Initialise(sbCfg).Return(nil)
	s.secretBackendProvider.EXPECT().NewBackend(sbCfg).Return(s.secretBackend, nil)

	// The charm cleanup failure is logged as a warning, so the removal job
	// still completes and is deleted.
	err := s.newService(c).ExecuteJob(c.Context(), j)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *applicationSuite) TestExecuteJobForApplicationDyingJujuSecretsDeleteApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.IAAS, nil)
	exp.DeleteApplicationOwnedSecretContent(gomock.Any(), j.EntityUUID)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteOrphanedResources(gomock.Any(), gomock.Any()).Return(nil)
	exp.DeleteCharmIfUnused(gomock.Any(), gomock.Any()).Return(nil)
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

func (s *applicationSuite) TestExecuteJobForApplicationDyingExternalSecretsDeleteApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	uri := coresecrets.NewURI()
	secretExternalRefs := []string{uri.Name(1), uri.Name(2), uri.Name(3)}

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.IAAS, nil)
	exp.GetApplicationOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(secretExternalRefs, nil)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, false).Return(nil)
	exp.DeleteOrphanedResources(gomock.Any(), gomock.Any()).Return(nil)
	exp.DeleteCharmIfUnused(gomock.Any(), gomock.Any()).Return(nil)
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

func (s *applicationSuite) TestExecuteJobForApplicationDyingDeleteApplicationError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	j := newApplicationJob(c)

	exp := s.modelState.EXPECT()
	exp.GetApplicationLife(gomock.Any(), j.EntityUUID).Return(life.Dead, nil)
	exp.GetModelType(gomock.Any()).Return(coremodel.IAAS, nil)
	exp.GetCharmForApplication(gomock.Any(), j.EntityUUID).Return(tc.Must(c, coreapplication.NewUUID).String(), nil)
	exp.GetApplicationOwnedSecretRevisionRefs(gomock.Any(), j.EntityUUID).Return(nil, nil)
	exp.DeleteApplicationOwnedSecrets(gomock.Any(), j.EntityUUID).Return(nil)
	exp.DeleteApplication(gomock.Any(), j.EntityUUID, false).Return(errors.Errorf("the front fell off"))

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

func newApplicationJob(c *tc.C) removal.Job {
	jUUID, err := removal.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	return removal.Job{
		UUID:        jUUID,
		RemovalType: removal.ApplicationJob,
		EntityUUID:  tc.Must(c, coreapplication.NewUUID).String(),
	}
}

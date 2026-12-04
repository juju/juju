// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"strconv"
	"time"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/unit"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
	modelerrors "github.com/juju/juju/domain/model/errors"
	"github.com/juju/juju/domain/removal"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/domain/removal/internal"
	"github.com/juju/juju/domain/storage"
	storageerrors "github.com/juju/juju/domain/storage/errors"
	"github.com/juju/juju/internal/errors"
)

// UnitState describes retrieval and persistence
// methods specific to unit removal.
type UnitState interface {
	// UnitExists returns true if a unit exists with the input unit UUID.
	UnitExists(ctx context.Context, unitUUID string) (bool, error)

	// EnsureUnitNotAliveCascade ensures that there is no unit identified by the
	// input unit UUID that is still "alive". If the unit is the last one on the
	// machine, the machine will also be guaranteed to not be "alive".
	// Unit storage attachments will be guaranteed not to be "alive", an if
	// destroyStorage is supplied as true, so will the unit's storage instances
	// All associated entities who's life advancement cascaded with the unit are
	// returned.
	EnsureUnitNotAliveCascade(
		ctx context.Context, unitUUID string, destroyStorage bool,
	) (internal.CascadedUnitLives, error)

	// GetRelationUnitsForUnit returns all relation-unit UUIDs for the input
	// unit UUID, thereby indicating what relations have this unit in their
	// scopes.
	GetRelationUnitsForUnit(ctx context.Context, unitUUID string) ([]string, error)

	// UnitScheduleRemoval schedules a removal job for the unit with the
	// input unit UUID, qualified with the input force boolean. It returns the
	// UUID of the scheduled job, which can be an existing matching job. A
	// matching job's deadline is advanced if the requested time is earlier.
	UnitScheduleRemoval(ctx context.Context, removalUUID, unitUUID string, force bool, when time.Time) (string, error)

	// UnitScheduleRemovalCascade atomically ensures the unit job and the
	// supplied cascade jobs. Matching jobs are reused and their deadlines can
	// be brought forward, but never postponed. The persisted unit job UUID is
	// returned, even when that job existed before this call.
	UnitScheduleRemovalCascade(
		ctx context.Context, removalUUID, unitUUID string, force bool,
		when time.Time, jobs []internal.UnitRemovalJob,
	) (string, error)

	// GetUnitLife returns the life of the unit with the input UUID.
	GetUnitLife(ctx context.Context, unitUUID string) (life.Life, error)

	// UndeployedUnitScheduleRemoval schedules a removal job that marks the
	// storage attachments of an undeployed unit dead.
	UndeployedUnitScheduleRemoval(
		ctx context.Context,
		removalUUID, saUUID string,
		force bool,
		when time.Time) error

	// DeleteUnit removes a unit from the database completely.
	DeleteUnit(ctx context.Context, unitUUID string, force bool) error

	// GetApplicationNameAndUnitNameByUnitUUID retrieves the application name
	// and unit name for a unit identified by the input UUID. If the unit does
	// not exist, it returns an error.
	GetApplicationNameAndUnitNameByUnitUUID(ctx context.Context, unitUUID string) (string, string, error)

	// MarkUnitAsDead marks the unit with the input UUID as dead.
	MarkUnitAsDead(ctx context.Context, unitUUID string) error

	// MarkUnitAsDeadWithNoEntities marks the unit with the input UUID as dead
	// only if there are no associated entities that are still alive.
	MarkUnitAsDeadWithNoEntities(ctx context.Context, unitUUID string) error
}

// RemoveUnit checks if a unit with the input name exists.
// If it does, the unit is guaranteed after this call to be:
// - Not alive.
// - Removed or scheduled to be removed with the input force qualification.
// The input wait duration is the time that we will give for the normal
// life-cycle advancement and removal to finish before forcefully removing the
// unit. This duration is ignored if the force argument is false.
// If the unit is the last one on the machine, the machine will be guaranteed
// to not be alive and be scheduled for removal.
// If destroyStorage is true, the unit's storage instances will be guaranteed
// to not be alive and be scheduled for removal.
// The UUID for the scheduled removal job is returned.
func (s *Service) RemoveUnit(
	ctx context.Context,
	unitUUID unit.UUID,
	destroyStorage bool,
	force bool,
	wait time.Duration,
) (removal.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := unitUUID.Validate(); err != nil {
		return "", errors.Errorf("validating unit UUID: %w", err)
	}

	exists, err := s.modelState.UnitExists(ctx, unitUUID.String())
	if err != nil {
		return "", errors.Errorf("checking if unit exists: %w", err)
	} else if !exists {
		return "", errors.Errorf("unit does not exist").Add(applicationerrors.UnitNotFound)
	}

	// Ensure the unit is not alive. If it is the last one on the machine,
	// then we will return the machine UUID, which will be used to schedule
	// the removal of the machine.
	// If the machine UUID is returned, then the machine was also set to dying.
	cascaded, err := s.modelState.EnsureUnitNotAliveCascade(ctx, unitUUID.String(), destroyStorage)
	if err != nil {
		return "", errors.Errorf("unit %q: %w", unitUUID, err)
	}

	// Life advancement is already committed. If scheduling fails or the
	// process stops here, the next attempt reconstructs this cascade from
	// the dying unit and ensures the entire job set again.
	return s.scheduleUnitRemovalCascade(ctx, unitUUID, cascaded, force, wait)
}

func (s *Service) scheduleUnitRemovalCascade(
	ctx context.Context, unitUUID unit.UUID, cascaded internal.CascadedUnitLives,
	force bool, wait time.Duration,
) (removal.UUID, error) {
	wait = s.normalizeWait(ctx, unitUUID, force, wait)
	now := s.clock.Now().UTC()
	unitJobs, err := newUnitRemovalJobs(removal.UnitJob, unitUUID.String(), force, wait, now)
	if err != nil {
		return "", errors.Capture(err)
	}
	unitJob := unitJobs[len(unitJobs)-1]
	jobs := unitJobs[:len(unitJobs)-1]

	var machineUUIDs []string
	if cascaded.MachineUUID != nil {
		machineUUIDs = []string{*cascaded.MachineUUID}
	}

	targets := []struct {
		jobType removal.JobType
		uuids   []string
	}{
		{jobType: removal.MachineJob, uuids: machineUUIDs},
		{jobType: removal.StorageAttachmentJob, uuids: cascaded.StorageAttachmentUUIDs},
		{jobType: removal.StorageFilesystemAttachmentJob, uuids: cascaded.FileSystemAttachmentUUIDs},
		{jobType: removal.StorageVolumeAttachmentJob, uuids: cascaded.VolumeAttachmentUUIDs},
		{jobType: removal.StorageVolumeAttachmentPlanJob, uuids: cascaded.VolumeAttachmentPlanUUIDs},
		{jobType: removal.StorageFilesystemJob, uuids: cascaded.FileSystemUUIDs},
		{jobType: removal.StorageVolumeJob, uuids: cascaded.VolumeUUIDs},
		{jobType: removal.StorageInstanceJob, uuids: cascaded.StorageInstanceUUIDs},
	}
	for _, target := range targets {
		for _, entityUUID := range target.uuids {
			dependentJobs, err := newUnitRemovalJobs(target.jobType, entityUUID, force, wait, now)
			if err != nil {
				return "", errors.Capture(err)
			}
			jobs = append(jobs, dependentJobs...)
		}
	}
	if cascaded.CharmUUID != nil {
		if err := corecharm.ID(*cascaded.CharmUUID).Validate(); err != nil {
			return "", errors.Errorf("validating charm UUID: %w", err)
		}
		jobUUID, err := removal.NewUUID()
		if err != nil {
			return "", errors.Capture(err)
		}
		jobs = append(jobs, internal.UnitRemovalJob{
			UUID:         jobUUID.String(),
			RemovalType:  removal.CharmJob,
			EntityUUID:   *cascaded.CharmUUID,
			ScheduledFor: now,
		})
	}

	scheduledUUID, err := s.modelState.UnitScheduleRemovalCascade(
		ctx, unitJob.UUID, unitJob.EntityUUID, unitJob.Force, unitJob.ScheduledFor, jobs,
	)
	if err != nil {
		return "", errors.Errorf("scheduling removal of unit %q: %w", unitUUID, err)
	}
	s.logger.Infof(ctx, "ensured removal job %q and dependants for unit %q", scheduledUUID, unitUUID)
	return removal.UUID(scheduledUUID), nil
}

// newUnitRemovalJobs constructs the requested job, preceded by an immediate
// normal job when force has a positive wait. The requested job is always last.
// The wait must already be normalised for the removal request.
func newUnitRemovalJobs(
	jobType removal.JobType, entityUUID string, force bool,
	wait time.Duration, now time.Time,
) ([]internal.UnitRemovalJob, error) {
	var jobs []internal.UnitRemovalJob
	if force && wait > 0 {
		jobUUID, err := removal.NewUUID()
		if err != nil {
			return nil, errors.Capture(err)
		}
		jobs = append(jobs, internal.UnitRemovalJob{
			UUID:         jobUUID.String(),
			RemovalType:  jobType,
			EntityUUID:   entityUUID,
			ScheduledFor: now,
		})
	}

	jobUUID, err := removal.NewUUID()
	if err != nil {
		return nil, errors.Capture(err)
	}
	jobs = append(jobs, internal.UnitRemovalJob{
		UUID:         jobUUID.String(),
		RemovalType:  jobType,
		EntityUUID:   entityUUID,
		Force:        force,
		ScheduledFor: now.Add(wait),
	})
	return jobs, nil
}

// processUndeployedUnitRemovalJob marks a storage attachment
// dead for a unit whose unit agent was never deployed. The unit's other
// removal jobs handle the subsequent attachment and unit deletion.
func (s *Service) processUndeployedUnitRemovalJob(
	ctx context.Context, job removal.Job,
) error {
	if job.RemovalType != removal.UndeployedUnitJob {
		return errors.Errorf(
			"job type: %q not valid for undeployed unit removal",
			job.RemovalType,
		).Add(removalerrors.RemovalJobTypeNotValid)
	}

	l, err := s.modelState.GetStorageAttachmentLife(ctx, job.EntityUUID)
	if errors.Is(err, storageerrors.StorageAttachmentNotFound) {
		// The storage attachment has already been removed.
		return nil
	} else if err != nil {
		return errors.Errorf(
			"getting storage attachment %q life: %w", job.EntityUUID, err,
		)
	}
	if l == life.Alive {
		// The unit-removal cascade has already marked the attachment Dying.
		// Alive therefore indicates an unexpected caller or inconsistent
		// lifecycle state, not an attachment this job should advance itself.
		return errors.Errorf(
			"storage attachment %q is alive", job.EntityUUID,
		).Add(removalerrors.EntityStillAlive)
	}

	_, err = s.modelState.EnsureStorageAttachmentDeadCascade(ctx, job.EntityUUID)
	if errors.Is(err, storageerrors.StorageAttachmentNotFound) {
		// The storage attachment has already been removed.
		return nil
	} else if err != nil {
		return errors.Errorf(
			"ensuring storage attachment %q is dead: %w", job.EntityUUID, err,
		)
	}

	return nil
}

// UndeployedUnitScheduleRemovals schedules a job for every storage attachment
// belonging to a unit whose unit agent was never deployed. Each job marks its
// attachment dead; the existing removal jobs handle the subsequent attachment
// and unit deletion. A missing or dead unit is a no-op.
func (s *Service) UndeployedUnitScheduleRemovals(
	ctx context.Context, unitUUID unit.UUID,
) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := unitUUID.Validate(); err != nil {
		return errors.Errorf("validating unit uuid: %w", err).Add(coreerrors.NotValid)
	}

	l, err := s.modelState.GetUnitLife(ctx, unitUUID.String())
	if errors.Is(err, applicationerrors.UnitNotFound) {
		return nil
	} else if err != nil {
		return errors.Errorf("getting unit %q life: %w", unitUUID, err)
	}

	if l == life.Dead {
		return nil
	}
	// This should not be possible.
	if l == life.Alive {
		return errors.Errorf(
			"unit %q is alive", unitUUID,
		).Add(removalerrors.EntityStillAlive)
	}

	saUUIDs, err := s.modelState.GetStorageAttachmentUUIDsForUnit(ctx, unitUUID.String())
	if err != nil {
		return errors.Errorf(
			"getting storage attachments for unit %q: %w", unitUUID, err,
		)
	}

	s.logger.Infof(ctx, "scheduling removals for undeployed unit %q", unitUUID)
	if err := s.scheduleCascaded(
		ctx, saUUIDs, false, 0, s.undeployedUnitScheduleRemoval,
	); err != nil {
		return errors.Errorf(
			"scheduling storage attachment removals for undeployed unit %q: %w",
			unitUUID, err,
		)
	}

	return nil
}

func (s *Service) undeployedUnitScheduleRemoval(
	ctx context.Context, saUUID storage.StorageAttachmentUUID, force bool, wait time.Duration,
) (removal.UUID, error) {
	jobUUID, err := removal.NewUUID()
	if err != nil {
		return "", errors.Capture(err)
	}

	if err := s.modelState.UndeployedUnitScheduleRemoval(
		ctx, jobUUID.String(), saUUID.String(), force, s.clock.Now().UTC().Add(wait),
	); err != nil {
		return "", errors.Errorf("undeployed unit storage attachment %q: %w", saUUID, err)
	}

	s.logger.Infof(ctx, "scheduled removal job %q for undeployed unit storage attachment %q", jobUUID, saUUID)
	return jobUUID, nil
}

// MarkUnitAsDead marks the unit as dead. It will not remove the unit as
// that is a separate operation. This will advance the unit's life to dead
// and will not allow it to be transitioned back to alive.
// Returns an error if the unit does not exist.
func (s *Service) MarkUnitAsDead(ctx context.Context, unitUUID unit.UUID) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	exists, err := s.modelState.UnitExists(ctx, unitUUID.String())
	if err != nil {
		return errors.Errorf("checking if unit exists: %w", err)
	} else if !exists {
		return errors.Errorf("unit does not exist").Add(applicationerrors.UnitNotFound)
	}

	return s.modelState.MarkUnitAsDead(ctx, unitUUID.String())
}

// leaveAllRelationScopes departs this unit from any relations that it is
// in-scope for. This must be called after the unit is dying, so we know it will
// not join any new relations from now on.
func (s *Service) leaveAllRelationScopes(ctx context.Context, unitUUID unit.UUID) error {
	relUnits, err := s.modelState.GetRelationUnitsForUnit(ctx, unitUUID.String())
	if err != nil {
		return errors.Errorf("getting relation scopes for unit %q: %w", unitUUID, err)
	}

	if len(relUnits) == 0 {
		return nil
	}
	s.logger.Infof(ctx, "unit %q departing relation scopes: %v", unitUUID, relUnits)

	for _, ru := range relUnits {
		if err := s.modelState.LeaveScope(ctx, ru); err != nil {
			return errors.Errorf("removing relation unit %q: %w", ru, err)
		}
	}

	return nil
}

func (s *Service) unitScheduleRemoval(
	ctx context.Context, unitUUID unit.UUID, force bool, wait time.Duration,
) (removal.UUID, error) {
	jobUUID, err := removal.NewUUID()
	if err != nil {
		return "", errors.Capture(err)
	}

	scheduledJobUUID, err := s.modelState.UnitScheduleRemoval(
		ctx, jobUUID.String(), unitUUID.String(), force, s.clock.Now().UTC().Add(wait),
	)
	if err != nil {
		return "", errors.Errorf("unit: %w", err)
	}

	s.logger.Infof(ctx, "ensured removal job %q for unit %q", scheduledJobUUID, unitUUID)
	return removal.UUID(scheduledJobUUID), nil
}

// processUnitRemovalJob deletes a unit if it is dying.
// Note that we do not need transactionality here:
//   - Life can only advance - it cannot become alive if dying or dead.
func (s *Service) processUnitRemovalJob(ctx context.Context, job removal.Job) error {
	if job.RemovalType != removal.UnitJob {
		return errors.Errorf("job type: %q not valid for unit removal", job.RemovalType).Add(
			removalerrors.RemovalJobTypeNotValid)
	}

	l, err := s.modelState.GetUnitLife(ctx, job.EntityUUID)
	if errors.Is(err, applicationerrors.UnitNotFound) {
		// The unit has already been removed.
		// Indicate success so that this job will be deleted.
		return nil
	} else if err != nil {
		return errors.Errorf("getting unit %q life: %w", job.EntityUUID, err)
	}

	// If the model is alive, we cannot delete it even with force. This is
	// programming error if we've reached this point and we're still alive.
	if l == life.Alive {
		return errors.Errorf("unit %q is alive", job.EntityUUID).Add(removalerrors.EntityStillAlive)
	}

	if l == life.Dying && !job.Force {
		// Can the unit be marked as dead? If the unit has any associated
		// entities that are still alive, we cannot mark it as dead.
		err := s.modelState.MarkUnitAsDeadWithNoEntities(ctx, job.EntityUUID)
		if errors.Is(err, applicationerrors.UnitNotFound) {
			// The unit has already been removed.
			// Indicate success so that this job will be deleted.
			return nil
		} else if errors.Is(err, removalerrors.EntityStillAlive) {
			return errors.Errorf("marking unit %q as dead: %v", job.EntityUUID, err).
				Add(removalerrors.EntityNotDead)
		} else if err != nil {
			return errors.Capture(err)
		}
	}

	// If we made it here, the unit is either dead, or we are processing a
	// forced removal. We cannot delete the unit record if the unit is still
	// in relation scopes. If the unit is dead, it transitioned to that
	// state itself without departing relations, and can not act in that
	// capacity again, so we depart all remaining scopes here.
	if err := s.leaveAllRelationScopes(ctx, unit.UUID(job.EntityUUID)); errors.Is(err, applicationerrors.UnitNotFound) {
		// The unit has already been removed.
		// Indicate success so that this job will be deleted.
		return nil
	} else if err != nil {
		return errors.Capture(err)
	}

	applicationName, unitNameValue, err := s.modelState.GetApplicationNameAndUnitNameByUnitUUID(ctx, job.EntityUUID)
	if errors.Is(err, applicationerrors.UnitNotFound) {
		// The unit has already been removed.
		// Indicate success so that this job will be deleted.
		return nil
	} else if err != nil {
		return errors.Errorf("getting application and unit name for unit %q: %w", job.EntityUUID, err)
	}
	unitName, err := unit.NewName(unitNameValue)
	if err != nil {
		return errors.Errorf("parsing unit name %q: %w", unitNameValue, err)
	}

	// Keep leadership while the unit completes its departure hooks. Once it has
	// left all relation scopes, revoke leadership before destructive cleanup.
	if err := s.leadershipRevoker.RevokeLeadership(applicationName, unitName); err != nil && !errors.Is(err, leadership.ErrClaimNotHeld) {
		return errors.Errorf("revoking leadership for unit %q: %w", job.EntityUUID, err)
	}

	// A controller unit must remain authenticated until it has departed its
	// peer relation scopes. Deleting it before then prevents the departure hook
	// from publishing the updated db-bind-addresses to the remaining units.
	if err := s.deleteControllerNodeForUnit(ctx, applicationName, unitName); err != nil {
		return errors.Errorf("deleting controller node for unit %q: %w", job.EntityUUID, err)
	}

	// The unit agent itself attempts to delete the unit's secrets,
	// but we must make sure here in the event that the agent is down.
	// A case has been made for the unit to create and update its own
	// secrets directly, but for deletion we could safely remove that
	// functionality and rely only on this code path.
	if err := s.deleteUnitOwnedSecrets(ctx, unit.UUID(job.EntityUUID)); errors.Is(err, applicationerrors.UnitNotFound) {
		// The unit has already been removed.
		// Indicate success so that this job will be deleted.
		return nil
	} else if err != nil {
		return errors.Errorf("deleting unit owned secrets: %w", err)
	}

	// DeleteUnit deletes the unit from the model.
	if err := s.modelState.DeleteUnit(ctx, job.EntityUUID, job.Force); errors.Is(err, applicationerrors.UnitNotFound) {
		// The unit has already been removed.
		// Indicate success so that this job will be deleted.
		return nil
	} else if err != nil {
		return errors.Errorf("deleting unit: %w", err)
	}

	return nil
}

func (s *Service) deleteControllerNodeForUnit(
	ctx context.Context, applicationName string, unitName unit.Name,
) error {
	if applicationName != coreapplication.ControllerApplicationName {
		return nil
	}

	isControllerModel, err := s.modelState.IsControllerModel(ctx, s.modelUUID.String())
	if err != nil && !errors.Is(err, modelerrors.NotFound) {
		return errors.Errorf("checking if this is the controller model: %w", err)
	}
	if !isControllerModel {
		return nil
	}
	return errors.Capture(s.controllerState.DeleteDqliteNode(ctx, strconv.Itoa(unitName.Number())))
}

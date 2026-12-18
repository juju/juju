// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package removal

import (
	"strconv"
	"time"
)

// JobType indicates the type of entity that a removal job is for.
type JobType uint64

const (
	// RelationJob indicates a job to remove a relation.
	RelationJob JobType = iota
	// UnitJob indicates a job to remove a unit.
	UnitJob
	// ApplicationJob indicates a job to remove an application.
	ApplicationJob
	// MachineJob indicates a job to remove a machine.
	MachineJob
	// ModelJob indicates a job to remove a model.
	ModelJob
	// StorageInstanceJob indicates a job to remove a storage instance.
	StorageInstanceJob
	// StorageAttachmentJob indicates a job to remove a unit's
	// attachment to a storage instance.
	StorageAttachmentJob
	// StorageVolumeJob indicates a job to remove a storage volume.
	StorageVolumeJob
	// StorageFilesystemJob indicates a job to remove a storage filesystem.
	StorageFilesystemJob
	// StorageVolumeAttachmentJob indicates a job to remove a storage volume
	// attachment.
	StorageVolumeAttachmentJob
	// StorageVolumeAttachmentPlanJob indicates a job to remove a storage volume
	// attachment plan.
	StorageVolumeAttachmentPlanJob
	// StorageFilesystemAttachmentJob indicates a job to remove a storage
	// filesystem attachment.
	StorageFilesystemAttachmentJob
	// RemoteApplicationOffererJob indicates a job to remove a remote
	// application offerer.
	RemoteApplicationOffererJob
	// RelationWithRemoteOffererJob indicates a job to remove a relation with
	// a remote offerer.
	RelationWithRemoteOffererJob
	// RelationWithRemoteConsumerJob indicates a job to remove a relation with
	// a remote consumer.
	RelationWithRemoteConsumerJob
	// ControllerModelJob indicates a job to remove a controller model.
	ControllerModelJob
	// UserSecretJob indicates a job to remove a user secret.
	UserSecretJob
	// ObsoleteUserSecretRevisionsJob indicates a job to prune obsolete
	// user secret revisions.
	ObsoleteUserSecretRevisionsJob
	// CharmSecretJob indicates a job to remove a charm secret
	// (unit-owned or application-owned).
	CharmSecretJob
	// ResourceJob indicates a job to remove a resource once it is no longer
	// referenced by an application, pending application, or unit.
	ResourceJob
	// CharmJob indicates a job to remove a charm once it is no longer
	// referenced by an application or unit.
	CharmJob
	// UndeployedUnitJob indicates a job to mark a storage
	// attachment dead for a unit whose unit agent was never deployed.
	UndeployedUnitJob
)

// String is used in logging output make job type identifiers readable.
// Do not use this for decoding database output.
func (t JobType) String() string {
	switch t {
	case RelationJob:
		return "relation"
	case UnitJob:
		return "unit"
	case ApplicationJob:
		return "application"
	case MachineJob:
		return "machine"
	case ModelJob:
		return "model"
	case StorageInstanceJob:
		return "storage instance"
	case StorageAttachmentJob:
		return "storage attachment"
	case StorageVolumeJob:
		return "storage volume"
	case StorageFilesystemJob:
		return "storage filesystem"
	case StorageFilesystemAttachmentJob:
		return "storage filesystem attachment"
	case StorageVolumeAttachmentJob:
		return "storage volume attachment"
	case StorageVolumeAttachmentPlanJob:
		return "storage volume attachment plan"
	case RemoteApplicationOffererJob:
		return "remote application offerer"
	case RelationWithRemoteOffererJob:
		return "relation with remote offerer"
	case RelationWithRemoteConsumerJob:
		return "relation with remote consumer"
	case ControllerModelJob:
		return "controller model"
	case UserSecretJob:
		return "user secret"
	case ObsoleteUserSecretRevisionsJob:
		return "obsolete user secret revisions"
	case CharmSecretJob:
		return "charm secret"
	case ResourceJob:
		return "resource"
	case CharmJob:
		return "charm"
	case UndeployedUnitJob:
		return "undeployed unit"
	default:
		return strconv.FormatInt(int64(t), 10)
	}
}

// Job is a removal job for a single entity.
type Job struct {
	// UUID uniquely identifies this removal job.
	UUID UUID
	// RemovalType indicates the type of entity that this removal job is for.
	RemovalType JobType
	// UUID uniquely identifies the domain entity to be removed.
	EntityUUID string
	// Force indicates whether this removal was qualified with the --force flag.
	Force bool
	// ScheduledFor indicates the earliest date that this job should be
	// executed.
	ScheduledFor time.Time
	// Arg is free form job configuration.
	Arg map[string]any
}

// ModelArtifacts holds the artifacts associated with a model that is being
// removed.
type ModelArtifacts struct {
	// MachineUUIDs is a list of machine UUIDs that are associated with the
	// model.
	MachineUUIDs []string
	// ApplicationUUIDs is a list of application UUIDs that are associated with
	// the model.
	ApplicationUUIDs []string
	// UnitUUIDs is a list of unit UUIDs that are associated with the model.
	UnitUUIDs []string
	// RelationUUIDs is a list of relation UUIDs that are associated with the
	// model. Peer relations are excluded: they are deleted with their
	// application.
	RelationUUIDs []string
	// StorageInstanceUUIDs is a list of storage instance UUIDs that are
	// associated with the model.
	StorageInstanceUUIDs []string
	// StorageFilesystemUUIDs is a list of storage filesystem UUIDs that are
	// associated with the model.
	StorageFilesystemUUIDs []string
	// StorageVolumeUUIDs is a list of storage volume UUIDs that are
	// associated with the model.
	StorageVolumeUUIDs []string
	// StorageAttachmentUUIDs is a list of storage attachment UUIDs that are
	// associated with the model.
	StorageAttachmentUUIDs []string
}

// Empty returns true if there are no artifacts associated with the model.
func (a ModelArtifacts) Empty() bool {
	return len(a.MachineUUIDs) == 0 &&
		len(a.ApplicationUUIDs) == 0 &&
		len(a.UnitUUIDs) == 0 &&
		len(a.RelationUUIDs) == 0 &&
		len(a.StorageInstanceUUIDs) == 0 &&
		len(a.StorageFilesystemUUIDs) == 0 &&
		len(a.StorageVolumeUUIDs) == 0 &&
		len(a.StorageAttachmentUUIDs) == 0
}

// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/collections/transform"

	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/domain/life"
	modelerrors "github.com/juju/juju/domain/model/errors"
	"github.com/juju/juju/domain/removal"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	"github.com/juju/juju/internal/errors"
)

// ModelExists returns true if a model exists with the input UUID.
// This uses the *model* database table, not the *controller* model table.
// The model table with one row should exist until the model is removed.
func (st *State) ModelExists(ctx context.Context, mUUID string) (bool, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return false, errors.Capture(err)
	}

	modelUUID := entityUUID{UUID: mUUID}
	existsStmt, err := st.Prepare(`
SELECT &entityUUID.uuid
FROM   model
WHERE  uuid = $entityUUID.uuid`, modelUUID)
	if err != nil {
		return false, errors.Errorf("preparing model exists query: %w", err)
	}

	var modelExists bool
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, existsStmt, modelUUID).Get(&modelUUID)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		} else if err != nil {
			return errors.Errorf("running model exists query: %w", err)
		}

		modelExists = true
		return nil
	})

	return modelExists, errors.Capture(err)
}

// GetModelType returns the current model's type.
func (st *State) GetModelType(ctx context.Context) (coremodel.ModelType, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	m := dbModelType{}
	stmt, err := st.Prepare(`SELECT &dbModelType.* FROM model`, m)
	if err != nil {
		return "", errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, stmt).Get(&m); errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("model does not exist").Add(modelerrors.NotFound)
		} else if err != nil {
			return errors.Errorf("running model type query: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", errors.Capture(err)
	}

	return coremodel.ParseModelType(m.Type)
}

// EnsureModelNotAlive ensures that there is no model identified by the input
// model UUID, that is still alive. This does not cascade all entities
// associated with the model will still be alive.
func (st *State) EnsureModelNotAlive(ctx context.Context, modelUUID string, force bool) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	eUUID := entityUUID{
		UUID: modelUUID,
	}

	updateModelLife, err := st.Prepare(`UPDATE model_life SET life_id = 1 WHERE model_uuid = $entityUUID.uuid AND life_id = 0`, eUUID)
	if err != nil {
		return errors.Errorf("preparing update model life query: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		// Update the model life to dying.
		if err := tx.Query(ctx, updateModelLife, eUUID).Run(); err != nil {
			return errors.Errorf("setting model life to dying: %w", err)
		}
		return nil
	})

	if err != nil {
		return errors.Errorf("ensuring model %q is not alive: %w", modelUUID, err)
	}

	return nil
}

// EnsureModelNotAliveCascade ensures that there is no model identified by the
// input model UUID, that is still alive. Returns the artifacts that were
// not dead while setting the model to not alive.
// If destroyStorage is nil and the model has persistent storage,
// [removalerrors.PersistentStorage] is returned and the model is
// not transitioned.
func (st *State) EnsureModelNotAliveCascade(
	ctx context.Context, modelUUID string, destroyStorage *bool,
) (removal.ModelArtifacts, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Capture(err)
	}

	eUUID := entityUUID{
		UUID: modelUUID,
	}

	// Cascading of the dying state of the model means that we will also set
	// entities to dying for all of the following:
	// - All units in the model.
	// - All applications in the model.
	// - All relations in the model.
	// - All machines in the model.
	// - All storage instances in the model.
	// - All storage filesystems in the model.
	// - All storage volumes in the model.
	// - All storage attachments in the model.
	selectUnits, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM unit WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select units query: %w", err)
	}
	selectApplications, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM application WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select applications query: %w", err)
	}
	selectRelations, err := st.Prepare(`
SELECT    r.uuid AS &cascadedRelation.uuid,
          re.relation_uuid IS NOT NULL AS &cascadedRelation.is_peer
FROM      relation AS r
LEFT JOIN v_relation_endpoint AS re ON r.uuid = re.relation_uuid AND re.role = 'peer'
WHERE     r.life_id < 2`, cascadedRelation{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select relations query: %w", err)
	}
	selectMachines, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM machine WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select machines query: %w", err)
	}
	selectStorageInstances, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM storage_instance WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select storage instances query: %w", err)
	}
	selectStorageFilesystems, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM storage_filesystem WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select storage filesystems query: %w", err)
	}
	selectStorageVolumes, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM storage_volume WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select storage volumes query: %w", err)
	}
	selectStorageAttachments, err := st.Prepare(`SELECT uuid AS &entityUUID.* FROM storage_attachment WHERE life_id < 2`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing select storage attachments query: %w", err)
	}

	updateModelLife, err := st.Prepare(`UPDATE model_life SET life_id = 1 WHERE model_uuid = $entityUUID.uuid AND life_id = 0`, eUUID)
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update model life query: %w", err)
	}
	updateUnits, err := st.Prepare(`UPDATE unit SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update units query: %w", err)
	}
	updateApplications, err := st.Prepare(`UPDATE application SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update applications query: %w", err)
	}
	updateRelations, err := st.Prepare(`UPDATE relation SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update relations query: %w", err)
	}
	updateMachines, err := st.Prepare(`UPDATE machine SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update machines query: %w", err)
	}
	updateMachineInstances, err := st.Prepare(`UPDATE machine_cloud_instance SET life_id = 1 WHERE machine_uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update machine instances query: %w", err)
	}
	updateStorageInstances, err := st.Prepare(`UPDATE storage_instance SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update storage instances query: %w", err)
	}
	updateStorageFilesystems, err := st.Prepare(`UPDATE storage_filesystem SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update storage filesystems query: %w", err)
	}
	updateStorageVolumes, err := st.Prepare(`UPDATE storage_volume SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update storage volumes query: %w", err)
	}
	updateStorageAttachments, err := st.Prepare(`UPDATE storage_attachment SET life_id = 1 WHERE uuid IN ($uuids[:]) AND life_id = 0`, uuids{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing update storage attachments query: %w", err)
	}

	// persistentStorageStmt counts non-dead model-scoped storage in the
	// model. Model-scoped storage (provision_scope_id = 0, i.e.
	// [github.com/juju/juju/domain/storage.ProvisionScopeModel])
	// outlives the model if not explicitly destroyed or released, so it
	// must block teardown when destroyStorage is unspecified.
	//
	// Note that this deliberately includes unprovisioned model-scoped
	// rows (provider_id IS NULL), not just provisioned ones: this matches
	// Juju 3.6, where ModelStatus reported every volume/filesystem in the
	// model and detachability was HostId == "", so pending storage was
	// counted as persistent storage too. The model status view
	// (GetModelStorageStatuses) applies the same model-scope rule, so the
	// CLI's persistent-storage count agrees with this guard. The queries
	// are anchored on the same tables for the same reason: storage with
	// no storage-instance link is counted here and reported there.
	//
	// Machine-scoped storage (provision_scope_id = 1) dies with its
	// machine and never blocks.
	persistentStorageStmt, err := st.Prepare(`
WITH counts AS (
	SELECT COUNT(*) AS n FROM storage_filesystem AS sfs
	WHERE sfs.life_id < 2 AND sfs.provision_scope_id = 0
	UNION ALL
	SELECT COUNT(*) AS n FROM storage_volume AS sv
	WHERE sv.life_id < 2 AND sv.provision_scope_id = 0
)
SELECT SUM(n) AS &count.count FROM counts AS c
`, count{})
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("preparing persistent storage count query: %w", err)
	}

	var (
		units, apps, machines                []entityUUID
		relations                            cascadedRelations
		storageInstances, storageFilesystems []entityUUID
		storageVolumes, storageAttachments   []entityUUID
		artifacts                            removal.ModelArtifacts
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		units, apps, relations, machines = nil, nil, nil, nil
		storageInstances, storageFilesystems = nil, nil
		storageVolumes, storageAttachments = nil, nil

		if destroyStorage == nil {
			var persistentCount count
			if err := tx.Query(ctx, persistentStorageStmt).Get(&persistentCount); err != nil {
				return errors.Errorf("checking persistent storage: %w", err)
			}
			if persistentCount.Count > 0 {
				return removalerrors.PersistentStorage
			}
		}

		// Update the model life to dying.
		if err := tx.Query(ctx, updateModelLife, eUUID).Run(); err != nil {
			return errors.Errorf("setting model life to dying: %w", err)
		}

		if err := tx.Query(ctx, selectUnits).GetAll(&units); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting units: %w", err)
		}
		if err := tx.Query(ctx, selectApplications).GetAll(&apps); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting applications: %w", err)
		}
		if err := tx.Query(ctx, selectRelations).GetAll(&relations); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting relations: %w", err)
		}
		if err := tx.Query(ctx, selectMachines).GetAll(&machines); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting machines: %w", err)
		}
		if err := tx.Query(ctx, selectStorageInstances).GetAll(&storageInstances); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting storage instances: %w", err)
		}
		if err := tx.Query(ctx, selectStorageFilesystems).GetAll(&storageFilesystems); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting storage filesystems: %w", err)
		}
		if err := tx.Query(ctx, selectStorageVolumes).GetAll(&storageVolumes); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting storage volumes: %w", err)
		}
		if err := tx.Query(ctx, selectStorageAttachments).GetAll(&storageAttachments); err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("selecting storage attachments: %w", err)
		}

		// Update the life of each entity to dying.

		if len(units) > 0 {
			u := transform.Slice(units, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateUnits, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating units: %w", err)
			}
		}
		if len(apps) > 0 {
			u := transform.Slice(apps, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateApplications, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating applications: %w", err)
			}
		}
		if len(relations) > 0 {
			if err := tx.Query(ctx, updateRelations, relations.uuids()).Run(); err != nil {
				return errors.Errorf("updating relations: %w", err)
			}
		}
		if len(machines) > 0 {
			u := transform.Slice(machines, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateMachines, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating machines: %w", err)
			}
			if err := tx.Query(ctx, updateMachineInstances, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating machine instances: %w", err)
			}
		}
		if len(storageInstances) > 0 {
			u := transform.Slice(storageInstances, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateStorageInstances, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating storage instances: %w", err)
			}
		}
		if len(storageFilesystems) > 0 {
			u := transform.Slice(storageFilesystems, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateStorageFilesystems, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating storage filesystems: %w", err)
			}
		}
		if len(storageVolumes) > 0 {
			u := transform.Slice(storageVolumes, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateStorageVolumes, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating storage volumes: %w", err)
			}
		}
		if len(storageAttachments) > 0 {
			u := transform.Slice(storageAttachments, func(e entityUUID) string { return e.UUID })
			if err := tx.Query(ctx, updateStorageAttachments, uuids(u)).Run(); err != nil {
				return errors.Errorf("updating storage attachments: %w", err)
			}
		}

		return nil
	})
	if errors.Is(err, removalerrors.PersistentStorage) {
		return removal.ModelArtifacts{}, err
	}
	if err != nil {
		return removal.ModelArtifacts{}, errors.Errorf("ensuring model %q is not alive: %w", modelUUID, err)
	}

	artifacts.UnitUUIDs = make([]string, len(units))
	for i, u := range units {
		artifacts.UnitUUIDs[i] = u.UUID
	}
	artifacts.ApplicationUUIDs = make([]string, len(apps))
	for i, a := range apps {
		artifacts.ApplicationUUIDs[i] = a.UUID
	}
	// Peer relations are deleted with their application,
	// so they are not returned for scheduling.
	artifacts.RelationUUIDs = relations.nonPeerUUIDs()
	artifacts.MachineUUIDs = make([]string, len(machines))
	for i, m := range machines {
		artifacts.MachineUUIDs[i] = m.UUID
	}
	artifacts.StorageInstanceUUIDs = make([]string, len(storageInstances))
	for i, s := range storageInstances {
		artifacts.StorageInstanceUUIDs[i] = s.UUID
	}
	artifacts.StorageFilesystemUUIDs = make([]string, len(storageFilesystems))
	for i, s := range storageFilesystems {
		artifacts.StorageFilesystemUUIDs[i] = s.UUID
	}
	artifacts.StorageVolumeUUIDs = make([]string, len(storageVolumes))
	for i, s := range storageVolumes {
		artifacts.StorageVolumeUUIDs[i] = s.UUID
	}
	artifacts.StorageAttachmentUUIDs = make([]string, len(storageAttachments))
	for i, s := range storageAttachments {
		artifacts.StorageAttachmentUUIDs[i] = s.UUID
	}

	return artifacts, nil
}

// ModelScheduleRemoval schedules the removal job for a model.
//
// We don't care if the model does not exist at this point because:
// - it should have been validated prior to calling this method,
// - the removal job executor will handle that fact.
func (st *State) ModelScheduleRemoval(
	ctx context.Context,
	removalUUID, modelUUID string,
	force bool, when time.Time,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	removalDoc := removalJob{
		UUID:          removalUUID,
		RemovalTypeID: uint64(removal.ModelJob),
		EntityUUID:    modelUUID,
		Force:         force,
		ScheduledFor:  when,
	}

	stmt, err := st.Prepare("INSERT INTO removal (*) VALUES ($removalJob.*)", removalDoc)
	if err != nil {
		return errors.Errorf("preparing model removal: %w", err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, stmt, removalDoc).Run(); err != nil {
			return errors.Errorf("scheduling model removal: %w", err)
		}
		return nil
	}))
}

// ControllerModelScheduleRemoval schedules the removal job for a controller
// model.
//
// We don't care if the model does not exist at this point because:
// - it should have been validated prior to calling this method,
// - the removal job executor will handle that fact.
func (st *State) ControllerModelScheduleRemoval(
	ctx context.Context,
	removalUUID, modelUUID string,
	force bool, when time.Time,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	removalDoc := removalJob{
		UUID:          removalUUID,
		RemovalTypeID: uint64(removal.ControllerModelJob),
		EntityUUID:    modelUUID,
		Force:         force,
		ScheduledFor:  when,
	}

	stmt, err := st.Prepare("INSERT INTO removal (*) VALUES ($removalJob.*)", removalDoc)
	if err != nil {
		return errors.Errorf("preparing controller model removal: %w", err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, stmt, removalDoc).Run(); err != nil {
			return errors.Errorf("scheduling controller model removal: %w", err)
		}
		return nil
	}))
}

// GetModelLife retrieves the life state of a model.
func (st *State) GetModelLife(ctx context.Context, mUUID string) (life.Life, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return -1, errors.Capture(err)
	}

	var life life.Life
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		life, err = st.getModelLife(ctx, tx, mUUID)

		return errors.Capture(err)
	})

	return life, errors.Capture(err)
}

// MarkModelAsDead marks the model with the input UUID as dead.
// If there are model dependents, then this will return an error.
func (st *State) MarkModelAsDead(ctx context.Context, mUUID string, force bool) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	modelUUID := entityUUID{UUID: mUUID}
	updateStmt, err := st.Prepare(`
UPDATE model_life
SET    life_id = 2
WHERE  model_uuid = $entityUUID.uuid
AND    life_id = 1`, modelUUID)
	if err != nil {
		return errors.Errorf("preparing model life update: %w", err)
	}
	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if l, err := st.getModelLife(ctx, tx, mUUID); err != nil {
			return errors.Errorf("getting model life: %w", err)
		} else if l == life.Dead {
			return nil
		} else if l == life.Alive {
			return removalerrors.EntityStillAlive
		}

		if !force {
			if err := st.checkNoModelDependents(ctx, tx); err != nil {
				return errors.Capture(err)
			}
		}

		err := tx.Query(ctx, updateStmt, modelUUID).Run()
		if err != nil {
			return errors.Errorf("marking model as dead: %w", err)
		}

		return nil
	}))
}

// IsControllerModel returns true if the model is the controller model.
// The following errors may be returned:
// - [modelerrors.NotFound] when the model does not exist.
func (st *State) IsControllerModel(ctx context.Context, mUUID string) (bool, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return false, errors.Capture(err)
	}

	type model struct {
		IsControllerModel bool `db:"is_controller_model"`
	}

	uuid := entityUUID{UUID: mUUID}
	var m model

	stmt, err := st.Prepare(`
SELECT &model.is_controller_model
FROM model
WHERE uuid = $entityUUID.uuid
`, uuid, m)
	if err != nil {
		return false, errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, uuid).Get(&m)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.Errorf("model does not exist").Add(modelerrors.NotFound)
		}
		return err
	})

	if err != nil {
		return false, errors.Capture(err)
	}

	return m.IsControllerModel, nil
}

func (st *State) getModelLife(ctx context.Context, tx *sqlair.TX, mUUID string) (life.Life, error) {
	var model entityLife
	modelUUID := entityUUID{UUID: mUUID}

	stmt, err := st.Prepare(`
SELECT &entityLife.life_id
FROM   model_life
WHERE  model_uuid = $entityUUID.uuid;`, model, modelUUID)
	if err != nil {
		return -1, errors.Errorf("preparing model life query: %w", err)
	}

	err = tx.Query(ctx, stmt, modelUUID).Get(&model)
	if errors.Is(err, sqlair.ErrNoRows) {
		return -1, modelerrors.NotFound
	} else if err != nil {
		return -1, errors.Errorf("running model life query: %w", err)
	}

	return life.Life(model.Life), nil
}

func (st *State) checkNoModelDependents(ctx context.Context, tx *sqlair.TX) error {
	var count count

	// We only care about applications and machines (for IAAS models). We assume
	// that all dependant entities for each of these entities are already
	// removed (units for applications etc). So if a model has no applications,
	// machines or storage, then it is empty.

	applicationsStmt, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM application`, count)
	if err != nil {
		return errors.Errorf("preparing application count query: %w", err)
	}

	err = tx.Query(ctx, applicationsStmt).Get(&count)
	if err != nil {
		return errors.Errorf("getting application count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d application(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	machinesStmt, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM machine`, count)
	if err != nil {
		return errors.Errorf("preparing machine count query: %w", err)
	}

	err = tx.Query(ctx, machinesStmt).Get(&count)
	if err != nil {
		return errors.Errorf("getting machine count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d machine(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	// Ensure that there are no storage entities in the model. If any storage
	// entity exists, then we cannot remove the model.
	// This feels like it should just be a join on the filesystem and volume
	// tables, but to be safe we check all storage related tables.

	storageAttachment, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM storage_attachment`, count)
	if err != nil {
		return errors.Errorf("preparing storage attachment count query: %w", err)
	}

	err = tx.Query(ctx, storageAttachment).Get(&count)
	if err != nil {
		return errors.Errorf("getting storage attachment count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d storage attachment(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	storageInstance, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM storage_instance`, count)
	if err != nil {
		return errors.Errorf("preparing storage instance count query: %w", err)
	}

	err = tx.Query(ctx, storageInstance).Get(&count)
	if err != nil {
		return errors.Errorf("getting storage instance count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d storage instance(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	storageFilesystem, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM storage_filesystem`, count)
	if err != nil {
		return errors.Errorf("preparing storage filesystem count query: %w", err)
	}

	err = tx.Query(ctx, storageFilesystem).Get(&count)
	if err != nil {
		return errors.Errorf("getting storage filesystem count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d storage filesystem(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	storageVolume, err := st.Prepare(`SELECT COUNT(*) AS &count.count FROM storage_volume`, count)
	if err != nil {
		return errors.Errorf("preparing storage volume count query: %w", err)
	}

	err = tx.Query(ctx, storageVolume).Get(&count)
	if err != nil {
		return errors.Errorf("getting storage volume count: %w", err)
	} else if count.Count > 0 {
		return errors.Errorf("%d storage volume(s) still exist", count.Count).Add(removalerrors.RemovalJobIncomplete)
	}

	return nil
}

// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/domain"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/unitstate"
	"github.com/juju/juju/internal/errors"
)

// State implements persistence for unit state.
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

// GetUnitState returns a consistent snapshot of the state persisted for the
// unit identified by name: charm and relation maps, and the uniter, storage
// and secret state strings.
//
// Missing state is represented by nil maps and empty strings. A unit that has
// never persisted state returns an empty result without an error.
//
// Returns an error satisfying [applicationerrors.UnitNotFound] if no unit with
// the given name exists.
func (st *State) GetUnitState(ctx context.Context, name string) (unitstate.RetrievedUnitState, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return unitstate.RetrievedUnitState{}, errors.Capture(err)
	}

	var state unitState
	q := "SELECT &unitState.* FROM unit_state WHERE unit_uuid = $entityUUID.uuid"
	unitStateStmt, err := st.Prepare(q, state, entityUUID{})
	if err != nil {
		return unitstate.RetrievedUnitState{}, errors.Errorf("preparing select unit state statement: %w", err)
	}

	var charmKVs []unitCharmStateKeyVal
	q = `
SELECT &unitCharmStateKeyVal.*
FROM unit_state_charm
WHERE unit_uuid = $entityUUID.uuid`
	charmStateStmt, err := st.Prepare(q, unitCharmStateKeyVal{}, entityUUID{})
	if err != nil {
		return unitstate.RetrievedUnitState{}, errors.Errorf("preparing select unit charm state statement: %w", err)
	}

	var relationKVs []unitRelationStateKeyVal
	q = `
SELECT &unitRelationStateKeyVal.*
FROM unit_state_relation
WHERE unit_uuid = $entityUUID.uuid`
	relationStateStmt, err := st.Prepare(q, unitRelationStateKeyVal{}, entityUUID{})
	if err != nil {
		return unitstate.RetrievedUnitState{}, errors.Errorf("preparing select unit relation state statement: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		id, err := st.getUnitUUIDForName(ctx, tx, name)
		if err != nil {
			return errors.Errorf("getting unit UUID for %q: %w", name, err)
		}

		err = tx.Query(ctx, unitStateStmt, id).Get(&state)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting unit state: %w", err)
		}

		err = tx.Query(ctx, charmStateStmt, id).GetAll(&charmKVs)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting unit charm state: %w", err)
		}

		err = tx.Query(ctx, relationStateStmt, id).GetAll(&relationKVs)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting unit relation state: %w", err)
		}

		return nil
	})
	if err != nil {
		return unitstate.RetrievedUnitState{}, err
	}

	unitState := unitstate.RetrievedUnitState{
		UniterState:  state.UniterState,
		StorageState: state.StorageState,
		SecretState:  state.SecretState,
	}
	if len(charmKVs) > 0 {
		unitState.CharmState = makeMapFromCharmUnitStateKeyVals(charmKVs)
	}
	if len(relationKVs) > 0 {
		unitState.RelationState = makeMapFromRelationUnitStateKeyVals(relationKVs)
	}

	return unitState, nil
}

// SetUnitState atomically persists the supplied state for the unit identified
// by as.Name. Nil field pointers leave the corresponding state unchanged.
//
// Supplied uniter, storage and secret strings replace their previous values;
// an empty string clears that state. Supplied charm and relation maps replace
// their previous contents, deleting keys absent from the replacement. A pointer
// to a nil or empty map clears that map. Unchanged map entries are not rewritten.
//
// Relation entries are retained only for relations that still exist, including
// dying and dead relations. Entries for removed relations are silently discarded.
//
// Returns an error satisfying [applicationerrors.UnitNotFound] if no unit with
// the given name exists.
func (st *State) SetUnitState(ctx context.Context, as unitstate.UnitState) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	return db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuid, err := st.getUnitUUIDForName(ctx, tx, as.Name)
		if err != nil {
			return errors.Errorf("getting unit UUID for %q: %w", as.Name, err)
		}

		if err = st.ensureUnitStateRecord(ctx, tx, uuid); err != nil {
			return errors.Errorf("ensuring state record for %q: %w", as.Name, err)
		}

		if as.UniterState != nil {
			if err = st.updateUnitStateUniter(ctx, tx, uuid, *as.UniterState); err != nil {
				return errors.Errorf("setting uniter state for %q: %w", as.Name, err)
			}
		}

		if as.StorageState != nil {
			if err = st.updateUnitStateStorage(ctx, tx, uuid, *as.StorageState); err != nil {
				return errors.Errorf("setting storage state for %q: %w", as.Name, err)
			}
		}

		if as.SecretState != nil {
			if err = st.updateUnitStateSecret(ctx, tx, uuid, *as.SecretState); err != nil {
				return errors.Errorf("setting secret state for %q: %w", as.Name, err)
			}
		}

		if as.CharmState != nil {
			if err = st.setUnitStateCharm(ctx, tx, uuid, *as.CharmState); err != nil {
				return errors.Errorf("setting charm state for %q: %w", as.Name, err)
			}
		}

		if as.RelationState != nil {
			if err = st.setUnitStateRelation(ctx, tx, uuid, *as.RelationState); err != nil {
				return errors.Errorf("setting relation state for %q: %w", as.Name, err)
			}
		}

		return nil
	})
}

// ensureUnitStateRecord ensures that there is a row in the unit_state table
// for the input unit UUID. This eliminates the need for upsert statements
// when updating state for uniter, storage and secrets.
func (st *State) ensureUnitStateRecord(ctx context.Context, tx *sqlair.TX, id entityUUID) error {
	q := "SELECT unit_uuid AS &entityUUID.uuid FROM unit_state WHERE unit_uuid = $entityUUID.uuid"
	rowStmt, err := st.Prepare(q, id)
	if err != nil {
		return errors.Errorf("preparing state row query: %w", err)
	}

	q = "INSERT INTO unit_state(unit_uuid) values ($entityUUID.uuid)"
	insertStmt, err := st.Prepare(q, id)
	if err != nil {
		return errors.Errorf("preparing state insert query: %w", err)
	}

	err = tx.Query(ctx, rowStmt, id).Get(&id)
	if err == nil {
		return nil
	} else if !errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("checking for state row: %w", err)
	}

	err = tx.Query(ctx, insertStmt, id).Run()
	if err != nil {
		return errors.Errorf("adding state row: %w", err)
	}
	return nil
}

// updateUnitStateUniter sets the input uniter
// state against the input unit UUID.
func (st *State) updateUnitStateUniter(ctx context.Context, tx *sqlair.TX, id entityUUID, state string) error {
	uSt := unitState{UniterState: state}

	q := "UPDATE unit_state SET uniter_state = $unitState.uniter_state WHERE unit_uuid = $entityUUID.uuid"
	stmt, err := st.Prepare(q, id, uSt)
	if err != nil {
		return errors.Errorf("preparing uniter state update query: %w", err)
	}

	return tx.Query(ctx, stmt, id, uSt).Run()
}

// updateUnitStateStorage sets the input storage
// state against the input unit UUID.
func (st *State) updateUnitStateStorage(ctx context.Context, tx *sqlair.TX, id entityUUID, state string) error {
	uSt := unitState{StorageState: state}

	q := "UPDATE unit_state SET storage_state = $unitState.storage_state WHERE unit_uuid = $entityUUID.uuid"
	stmt, err := st.Prepare(q, id, uSt)
	if err != nil {
		return errors.Errorf("preparing storage state update query: %w", err)
	}

	return tx.Query(ctx, stmt, id, uSt).Run()
}

// updateUnitStateSecret sets the input secret
// state against the input unit UUID.
func (st *State) updateUnitStateSecret(ctx context.Context, tx *sqlair.TX, id entityUUID, state string) error {
	uSt := unitState{SecretState: state}

	q := "UPDATE unit_state SET secret_state = $unitState.secret_state WHERE unit_uuid = $entityUUID.uuid"
	stmt, err := st.Prepare(q, id, uSt)
	if err != nil {
		return errors.Errorf("preparing secret state update query: %w", err)
	}

	return tx.Query(ctx, stmt, id, uSt).Run()
}

// setUnitStateCharm sets the input key/value pairs
// as the charm state for the input unit UUID.
func (st *State) setUnitStateCharm(ctx context.Context, tx *sqlair.TX, id entityUUID, state map[string]string) error {
	stateKeys := make(keys, 0, len(state))
	for key := range state {
		stateKeys = append(stateKeys, key)
	}

	// An empty key slice clears the state: SQLite permits NOT IN ().
	q := `
DELETE FROM unit_state_charm AS usc
WHERE usc.unit_uuid = $entityUUID.uuid
AND usc."key" NOT IN ($keys[:])`
	dStmt, err := st.Prepare(q, id, keys{})
	if err != nil {
		return errors.Errorf("preparing charm state delete query: %w", err)
	}

	if err := tx.Query(ctx, dStmt, id, stateKeys).Run(); err != nil {
		return errors.Errorf("deleting unit charm state: %w", err)
	}

	keyVals := makeUnitCharmStateKeyVals(id, state)
	if len(keyVals) != 0 {
		q = `
INSERT INTO unit_state_charm (*) VALUES ($unitCharmStateKeyVal.*)
ON CONFLICT(unit_uuid, "key") DO UPDATE SET value = excluded.value
WHERE unit_state_charm.value IS NOT excluded.value`
		iStmt, err := st.Prepare(q, keyVals[0])
		if err != nil {
			return errors.Errorf("preparing charm state insert query: %w", err)
		}

		if err := tx.Query(ctx, iStmt, keyVals).Run(); err != nil {
			return errors.Errorf("setting unit charm state: %w", err)
		}
	}
	return nil
}

// setUnitStateRelation sets the input key/value pairs as the relation state
// for the input unit UUID, excluding relations that no longer exist.
// This is a replacement operation, deleting omitted or missing relations and
// only updating entries whose values have changed.
func (st *State) setUnitStateRelation(ctx context.Context, tx *sqlair.TX, id entityUUID, state map[int]string) error {
	ids := make(relationIDs, 0, len(state))
	for k := range state {
		ids = append(ids, k)
	}

	// Only set the unit relation state for relations that still exist.
	// If relations have been removed by force, we don't want a racing hook
	// commit action to indicate that the unit is still in such relations.
	q := `
SELECT r.relation_id AS &unitRelationStateKeyVal.key
FROM   relation AS r
WHERE  r.relation_id IN ($relationIDs[:])`
	rStmt, err := st.Prepare(q, ids, unitRelationStateKeyVal{})
	if err != nil {
		return errors.Errorf("preparing relation existence query: %w", err)
	}

	var keyVals []unitRelationStateKeyVal
	if len(ids) != 0 {
		err = tx.Query(ctx, rStmt, ids).GetAll(&keyVals)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("getting existing relations: %w", err)
		}
	}

	// Retain only incoming relations that still exist. An empty slice clears
	// the state, including stale checkpoints for missing relations.
	ids = ids[:0]
	for i := range keyVals {
		keyVals[i].UUID = id.UUID
		keyVals[i].Value = state[keyVals[i].Key]
		ids = append(ids, keyVals[i].Key)
	}

	q = `
DELETE FROM unit_state_relation AS usr
WHERE usr.unit_uuid = $entityUUID.uuid
AND usr."key" NOT IN ($relationIDs[:])`
	dStmt, err := st.Prepare(q, id, relationIDs{})
	if err != nil {
		return errors.Errorf("preparing relation state delete query: %w", err)
	}
	if err := tx.Query(ctx, dStmt, id, ids).Run(); err != nil {
		return errors.Errorf("deleting unit relation state: %w", err)
	}
	if len(keyVals) == 0 {
		return nil
	}

	q = `
INSERT INTO unit_state_relation (*) VALUES ($unitRelationStateKeyVal.*)
ON CONFLICT(unit_uuid, "key") DO UPDATE SET value = excluded.value
WHERE unit_state_relation.value IS NOT excluded.value`
	iStmt, err := st.Prepare(q, unitRelationStateKeyVal{})
	if err != nil {
		return errors.Errorf("preparing relation state insert query: %w", err)
	}

	if err := tx.Query(ctx, iStmt, keyVals).Run(); err != nil {
		return errors.Errorf("setting unit relation state: %w", err)
	}
	return nil
}

func (st *State) getUnitUUIDForName(ctx context.Context, tx *sqlair.TX, name string) (entityUUID, error) {
	uName := unitName{Name: name}
	uuid := entityUUID{}

	q := "SELECT &entityUUID.uuid FROM unit WHERE name = $unitName.name"
	stmt, err := st.Prepare(q, uName, uuid)
	if err != nil {
		return entityUUID{}, errors.Errorf("preparing UUID query: %w", err)
	}

	err = tx.Query(ctx, stmt, uName).Get(&uuid)
	if errors.Is(err, sqlair.ErrNoRows) {
		return entityUUID{}, applicationerrors.UnitNotFound
	} else if err != nil {
		return entityUUID{}, errors.Errorf("getting unit UUID for %q: %w", name, err)
	}

	return uuid, nil
}

// GetModelUUID returns the UUID of the model for the unit state domain.
func (st *State) GetModelUUID(ctx context.Context) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	var result entityUUID
	stmt, err := st.Prepare("SELECT &entityUUID.uuid FROM model", result)
	if err != nil {
		return "", errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, stmt).Get(&result)
	})
	if err != nil {
		return "", errors.Errorf("querying model UUID: %w", err)
	}
	return result.UUID, nil
}

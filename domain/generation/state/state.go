// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"

	coredb "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/domain"
	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/domain/generation/internal"
	sequencestate "github.com/juju/juju/domain/sequence/state"
	"github.com/juju/juju/internal/errors"
)

// State represents database interactions dealing with model generations.
type State struct {
	*domain.StateBase
	clock  clock.Clock
	logger logger.Logger
}

// NewState returns a new state reference.
func NewState(factory coredb.TxnRunnerFactory, clock clock.Clock, logger logger.Logger) *State {
	return &State{
		StateBase: domain.NewStateBase(factory),
		clock:     clock,
		logger:    logger,
	}
}

// AddGeneration adds a new in-flight generation to the model and returns the
// human facing generation identifier allocated for it.
//
// The following errors may be returned:
//   - [generationerrors.GenerationAlreadyExists] if an in-flight generation
//     with the same name or UUID already exists.
func (st *State) AddGeneration(
	ctx context.Context, gen internal.AddGenerationParams,
) (uint64, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return 0, errors.Capture(err)
	}

	insertStmt, err := st.Prepare(`
INSERT INTO generation (uuid, generation_id, name, created_by_uuid, created_by_name, created_at)
VALUES ($addGeneration.*)
`, addGeneration{})
	if err != nil {
		return 0, errors.Capture(err)
	}

	var generationID uint64
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkExists(ctx, tx, gen.UUID, gen.Name)
		if err != nil {
			return errors.Capture(err)
		}
		if exists {
			return errors.Capture(generationerrors.GenerationAlreadyExists)
		}

		id, err := sequencestate.NextValue(
			ctx, st, tx, generation.GenerationSequenceNamespace,
		)
		if err != nil {
			return errors.Errorf("getting next generation id: %w", err)
		}

		addGen := addGeneration{
			UUID:          gen.UUID,
			GenerationID:  id,
			Name:          gen.Name,
			CreatedByUUID: gen.CreatedByUUID,
			CreatedByName: gen.CreatedByName,
			CreatedAt:     gen.CreatedAt,
		}
		if err := tx.Query(ctx, insertStmt, addGen).Run(); err != nil {
			return errors.Errorf("inserting generation: %w", err)
		}
		generationID = id
		return nil
	})
	if err != nil {
		return 0, errors.Capture(err)
	}

	return generationID, nil
}

// checkExists returns true if an in-flight generation with the given UUID or
// name exists in the model.
func (st *State) checkExists(
	ctx context.Context, tx *sqlair.TX, uuid, name string,
) (bool, error) {
	arg := existsByUUIDOrName{
		UUID: uuid,
		Name: name,
	}
	stmt, err := st.Prepare(`
SELECT g.uuid AS &existsByUUIDOrName.uuid
FROM   generation AS g
WHERE  g.uuid = $existsByUUIDOrName.uuid
OR     g.name = $existsByUUIDOrName.name
LIMIT  1
`, arg)
	if err != nil {
		return false, errors.Capture(err)
	}

	err = tx.Query(ctx, stmt, arg).Get(&arg)
	if errors.Is(err, sqlair.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, errors.Errorf("checking generation exists: %w", err)
	}

	return true, nil
}

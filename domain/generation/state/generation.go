// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"

	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	sequencestate "github.com/juju/juju/domain/sequence/state"
	"github.com/juju/juju/internal/errors"
)

// AddGeneration adds a new in-flight generation to the model and returns the
// human facing generation identifier allocated for it.
//
// The following errors may be returned:
//   - [generationerrors.GenerationAlreadyExists] if an in-flight generation
//     with the same name already exists.
func (st *State) AddGeneration(
	ctx context.Context, gen generation.AddGenerationParams,
) (uint64, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return 0, errors.Capture(err)
	}

	insertStmt, err := st.Prepare(`
INSERT INTO generation (uuid, generation_id, name, created_by_uuid, created_at)
VALUES ($addGeneration.*)
`, addGeneration{})
	if err != nil {
		return 0, errors.Capture(err)
	}

	addGen := addGeneration{
		UUID:          gen.UUID,
		Name:          gen.Name,
		CreatedByUUID: gen.CreatedByUUID.String(),
		CreatedAt:     gen.CreatedAt,
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkExists(ctx, tx, gen.Name)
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
		addGen.GenerationID = id

		if err := tx.Query(ctx, insertStmt, addGen).Run(); err != nil {
			return errors.Errorf("inserting generation: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, errors.Capture(err)
	}

	return addGen.GenerationID, nil
}

// checkExists returns true if an in-flight generation with the given name
// exists in the model.
func (st *State) checkExists(
	ctx context.Context, tx *sqlair.TX, name string,
) (bool, error) {
	arg := existsByName{Name: name}
	stmt, err := st.Prepare(`
SELECT g.name AS &existsByName.name
FROM   generation AS g
WHERE  g.name = $existsByName.name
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

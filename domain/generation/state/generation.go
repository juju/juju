// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"

	"github.com/juju/juju/domain/generation"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/domain/generation/internal"
	sequencestate "github.com/juju/juju/domain/sequence/state"
	internaldatabase "github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
)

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
INSERT INTO generation (uuid, generation_id, name, created_by_uuid, created_at)
VALUES ($addGeneration.*)
`, addGeneration{})
	if err != nil {
		return 0, errors.Capture(err)
	}

	var generationID uint64
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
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
			CreatedAt:     gen.CreatedAt,
		}
		if err := tx.Query(ctx, insertStmt, addGen).Run(); err != nil {
			if internaldatabase.IsErrConstraintPrimaryKey(err) ||
				internaldatabase.IsErrConstraintUnique(err) {
				return errors.Capture(generationerrors.GenerationAlreadyExists)
			}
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

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"

	coreuser "github.com/juju/juju/core/user"
	"github.com/juju/juju/domain/generation/internal"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

// baseSuite provides the model database and helpers shared by the generation
// state suites.
type baseSuite struct {
	schematesting.ModelSuite
}

// generationRow is a row of the generation table, as persisted.
type generationRow struct {
	UUID          string
	GenerationID  uint64
	Name          string
	CreatedByUUID string
	CreatedAt     time.Time
}

func (s *baseSuite) newState(c *tc.C) *State {
	return NewState(
		s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c),
	)
}

// newParams returns generation params with the supplied name and a fresh uuid
// and creator.
func (s *baseSuite) newParams(c *tc.C, name string) internal.AddGenerationParams {
	return internal.AddGenerationParams{
		UUID:          uuid.MustNewUUID().String(),
		Name:          name,
		CreatedByUUID: tc.Must(c, coreuser.NewUUID).String(),
		CreatedAt:     time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}
}

// getGeneration returns the generation row with the supplied uuid.
func (s *baseSuite) getGeneration(c *tc.C, id string) generationRow {
	var row generationRow
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT uuid, generation_id, name, created_by_uuid, created_at
FROM   generation
WHERE  uuid = ?`, id).Scan(
			&row.UUID, &row.GenerationID, &row.Name, &row.CreatedByUUID,
			&row.CreatedAt,
		)
	})
	c.Assert(err, tc.ErrorIsNil)
	return row
}

// countGenerations returns the number of rows in the generation table.
func (s *baseSuite) countGenerations(c *tc.C) int {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM generation`).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	return count
}

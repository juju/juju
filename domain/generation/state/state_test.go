// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"

	coredatabase "github.com/juju/juju/core/database"
	coreuser "github.com/juju/juju/core/user"
	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/domain/generation/internal"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type stateSuite struct {
	schematesting.ModelSuite
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

// generationRow is a row of the generation table, as persisted.
type generationRow struct {
	UUID          string
	GenerationID  uint64
	Name          string
	CreatedByUUID string
	CreatedByName string
	CreatedAt     time.Time
}

// TestAddGeneration tests that adding two generations with different uuids and
// names succeeds, allocates consecutive generation ids and persists every
// column.
func (s *stateSuite) TestAddGeneration(c *tc.C) {
	st := s.newState(c)

	createdAt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	params1 := internal.AddGenerationParams{
		UUID:          uuid.MustNewUUID().String(),
		Name:          "first",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID).String(),
		CreatedByName: "admin",
		CreatedAt:     createdAt,
	}
	params2 := internal.AddGenerationParams{
		UUID:          uuid.MustNewUUID().String(),
		Name:          "second",
		CreatedByUUID: tc.Must(c, coreuser.NewUUID).String(),
		CreatedByName: "alice@external",
		CreatedAt:     createdAt.Add(time.Minute),
	}

	id1, err := st.AddGeneration(c.Context(), params1)
	c.Assert(err, tc.ErrorIsNil)
	id2, err := st.AddGeneration(c.Context(), params2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(id2, tc.Equals, id1+1)

	row1 := s.getGeneration(c, params1.UUID)
	c.Check(row1.UUID, tc.Equals, params1.UUID)
	c.Check(row1.GenerationID, tc.Equals, id1)
	c.Check(row1.Name, tc.Equals, params1.Name)
	c.Check(row1.CreatedByUUID, tc.Equals, params1.CreatedByUUID)
	c.Check(row1.CreatedByName, tc.Equals, params1.CreatedByName)
	c.Check(row1.CreatedAt.Equal(params1.CreatedAt), tc.IsTrue)

	row2 := s.getGeneration(c, params2.UUID)
	c.Check(row2.UUID, tc.Equals, params2.UUID)
	c.Check(row2.GenerationID, tc.Equals, id2)
	c.Check(row2.Name, tc.Equals, params2.Name)
	c.Check(row2.CreatedByUUID, tc.Equals, params2.CreatedByUUID)
	c.Check(row2.CreatedByName, tc.Equals, params2.CreatedByName)
	c.Check(row2.CreatedAt.Equal(params2.CreatedAt), tc.IsTrue)
}

// TestAddGenerationDuplicateName tests that adding a generation with the name
// of an in-flight generation fails with
// [generationerrors.GenerationAlreadyExists], leaves the original generation
// untouched and does not consume a generation id.
func (s *stateSuite) TestAddGenerationDuplicateName(c *tc.C) {
	st := s.newState(c)

	first := s.newParams(c, "test")
	id1, err := st.AddGeneration(c.Context(), first)
	c.Assert(err, tc.ErrorIsNil)

	id, err := st.AddGeneration(c.Context(), s.newParams(c, "test"))
	c.Assert(err, tc.ErrorIs, generationerrors.GenerationAlreadyExists)
	c.Check(id, tc.Equals, uint64(0))
	c.Check(s.countGenerations(c), tc.Equals, 1)
	c.Check(s.getGeneration(c, first.UUID).GenerationID, tc.Equals, id1)

	// The rejected call must not have burnt a generation id.
	next, err := st.AddGeneration(c.Context(), s.newParams(c, "other"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(next, tc.Equals, id1+1)
}

// TestAddGenerationDuplicateUUID tests that adding a generation with the uuid
// of an existing generation fails with
// [generationerrors.GenerationAlreadyExists], leaves the original generation
// untouched and does not consume a generation id.
func (s *stateSuite) TestAddGenerationDuplicateUUID(c *tc.C) {
	st := s.newState(c)

	first := s.newParams(c, "first")
	id1, err := st.AddGeneration(c.Context(), first)
	c.Assert(err, tc.ErrorIsNil)

	second := s.newParams(c, "second")
	second.UUID = first.UUID
	id, err := st.AddGeneration(c.Context(), second)
	c.Assert(err, tc.ErrorIs, generationerrors.GenerationAlreadyExists)
	c.Check(id, tc.Equals, uint64(0))
	c.Check(s.countGenerations(c), tc.Equals, 1)

	row := s.getGeneration(c, first.UUID)
	c.Check(row.GenerationID, tc.Equals, id1)
	c.Check(row.Name, tc.Equals, "first")

	// The failed call must not have burnt a generation id.
	next, err := st.AddGeneration(c.Context(), s.newParams(c, "other"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(next, tc.Equals, id1+1)
}

// TestAddGenerationNameCaseSensitive tests that generation names are case
// sensitive, so names differing only by case are distinct generations.
func (s *stateSuite) TestAddGenerationNameCaseSensitive(c *tc.C) {
	st := s.newState(c)

	lower := s.newParams(c, "test")
	upper := s.newParams(c, "Test")

	_, err := st.AddGeneration(c.Context(), lower)
	c.Assert(err, tc.ErrorIsNil)
	_, err = st.AddGeneration(c.Context(), upper)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.countGenerations(c), tc.Equals, 2)
	c.Check(s.getGeneration(c, lower.UUID).Name, tc.Equals, "test")
	c.Check(s.getGeneration(c, upper.UUID).Name, tc.Equals, "Test")
}

// TestAddGenerationDBError tests that an error obtaining the database is
// returned to the caller.
func (s *stateSuite) TestAddGenerationDBError(c *tc.C) {
	boom := errors.New("boom")
	st := NewState(
		func(context.Context) (coredatabase.TxnRunner, error) {
			return nil, boom
		},
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)

	id, err := st.AddGeneration(c.Context(), s.newParams(c, "test"))
	c.Assert(err, tc.ErrorIs, boom)
	c.Check(id, tc.Equals, uint64(0))
}

func (s *stateSuite) newState(c *tc.C) *State {
	return NewState(
		s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c),
	)
}

// newParams returns generation params with the supplied name and a fresh uuid
// and creator.
func (s *stateSuite) newParams(c *tc.C, name string) internal.AddGenerationParams {
	return internal.AddGenerationParams{
		UUID:          uuid.MustNewUUID().String(),
		Name:          name,
		CreatedByUUID: tc.Must(c, coreuser.NewUUID).String(),
		CreatedByName: "admin",
		CreatedAt:     time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}
}

// getGeneration returns the generation row with the supplied uuid.
func (s *stateSuite) getGeneration(c *tc.C, id string) generationRow {
	var row generationRow
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT uuid, generation_id, name, created_by_uuid, created_by_name, created_at
FROM   generation
WHERE  uuid = $1`, id).Scan(
			&row.UUID, &row.GenerationID, &row.Name, &row.CreatedByUUID,
			&row.CreatedByName, &row.CreatedAt,
		)
	})
	c.Assert(err, tc.ErrorIsNil)
	return row
}

// countGenerations returns the number of rows in the generation table.
func (s *stateSuite) countGenerations(c *tc.C) int {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM generation`).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	return count
}

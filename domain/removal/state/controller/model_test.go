// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package controller

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/domain/life"
	modelerrors "github.com/juju/juju/domain/model/errors"
	removalerrors "github.com/juju/juju/domain/removal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

const importAbortUpdatedAt = "2026-08-21T12:00:00Z"

type modelSuite struct {
	baseSuite
}

func TestModelSuite(t *testing.T) {
	tc.Run(t, &modelSuite{})
}

func (s *modelSuite) TestModelExists(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	exists, err := st.ModelExists(c.Context(), s.getModelUUID(c))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, true)

	exists, err = st.ModelExists(c.Context(), "not-today-henry")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *modelSuite) TestGetModelLifeSuccess(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	modelUUID := s.getModelUUID(c)

	l, err := st.GetModelLife(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Alive)

	// Set the unit to "dying" manually.
	s.advanceModelLife(c, modelUUID, life.Dying)

	l, err = st.GetModelLife(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(l, tc.Equals, life.Dying)
}

func (s *modelSuite) TestGetModelLifeNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := st.GetModelLife(c.Context(), "some-unit-uuid")
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestIsMigratingModel(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	modelUUID := s.getModelUUID(c)

	isMigrating, err := st.IsMigratingModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isMigrating, tc.IsFalse)

	// Set the model as migrating.
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at)
VALUES ('foo', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')`, modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	isMigrating, err = st.IsMigratingModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isMigrating, tc.IsTrue)
}

func (s *modelSuite) TestEnsureModelNotAliveUnlessMigrating(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	modelUUID := s.getModelUUID(c)

	err := st.EnsureModelNotAliveUnlessMigrating(c.Context(), modelUUID, false)
	c.Assert(err, tc.ErrorIsNil)

	s.checkModelLife(c, modelUUID, life.Dying)
}

// TestEnsureModelNotAliveUnlessMigratingRefusesMigratingModel asserts that
// generic removal cannot begin on a model holding a migration import claim.
//
// Such a model is mid-import. Marking it dying here would let the undertaker
// drop the model database underneath the writes still arriving, and would skip
// the claim protocol that proves the database is actually gone before the model
// UUID is released. Tearing down a migrating model is the abort path's job.
func (s *modelSuite) TestEnsureModelNotAliveUnlessMigratingRefusesMigratingModel(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at)
VALUES ('claim-uuid', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')`, modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Force is not an escape hatch: the objection is about who owns the
	// teardown, not about the model's contents.
	for _, force := range []bool{false, true} {
		err := st.EnsureModelNotAliveUnlessMigrating(c.Context(), modelUUID, force)
		c.Check(err, tc.ErrorIs, removalerrors.MigrationImportActive)
		s.checkModelLife(c, modelUUID, life.Alive)
	}
}

func (s *modelSuite) TestGetModelUUIDs(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	modelUUIDs, err := st.GetModelUUIDs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelUUIDs, tc.HasLen, 1)

	expectedUUID := s.getModelUUID(c)
	c.Check(modelUUIDs[0], tc.DeepEquals, expectedUUID)
}

func (s *modelSuite) TestMarkMigratingModelAsDeadNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkMigratingModelAsDead(c.Context(), "non-existent-model-uuid", importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestMarkMigratingModelAsDeadStillAlive(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at)
VALUES ('foo', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')`, modelUUID); err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelSuite) TestMarkMigratingModelAsDeadDying(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 1 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at)
VALUES ('foo', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')`, modelUUID); err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelSuite) TestMarkMigratingModelAsDeadAlreadyDead(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)
}

// TestMarkMigratingModelAsDeadTakesAbortLock verifies that marking an importing
// model dead atomically transitions its import claim to the aborting phase. This
// is what closes the abort/activate split brain: with the claim in aborting, a
// concurrent activation's importing->activating compare-and-set can no longer
// win and resurrect the just-killed model.
func (s *modelSuite) TestMarkMigratingModelAsDeadTakesAbortLock(c *tc.C) {
	modelUUID := s.getModelUUID(c)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// phase_type_id defaults to 0 (importing).
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')`, modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)

	lifeID, phaseID := s.modelLifeAndClaimPhase(c, modelUUID)
	c.Check(lifeID, tc.Equals, int(life.Dead))
	c.Check(phaseID, tc.Equals, 2) // aborting
	var updatedAt string
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT updated_at FROM model_migration_import WHERE model_uuid = $1", modelUUID,
	).Scan(&updatedAt)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(updatedAt, tc.Equals, importAbortUpdatedAt)
}

// TestMarkMigratingModelAsDeadAbortingClaimIsIdempotent verifies that a retried
// abort, whose claim is already aborting, still marks the model dead and leaves
// the claim aborting for the undertaker to reap.
func (s *modelSuite) TestMarkMigratingModelAsDeadAbortingClaimIsIdempotent(c *tc.C) {
	modelUUID := s.getModelUUID(c)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', 2, '2026-01-02T03:04:05Z')`, modelUUID) // aborting
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)

	lifeID, phaseID := s.modelLifeAndClaimPhase(c, modelUUID)
	c.Check(lifeID, tc.Equals, int(life.Dead))
	c.Check(phaseID, tc.Equals, 2) // still aborting
}

// TestMarkMigratingModelAsDeadKillsActivatingClaim verifies that a model whose
// import claim has reached the activating phase is still marked dead when asked:
// removal of the model is not gated on claim bookkeeping. The claim itself is
// left untouched for the activation finalizer to reap.
func (s *modelSuite) TestMarkMigratingModelAsDeadKillsActivatingClaim(c *tc.C) {
	modelUUID := s.getModelUUID(c)
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', 1, '2026-01-02T03:04:05Z')`, modelUUID) // activating
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = st.MarkMigratingModelAsDead(c.Context(), modelUUID, importAbortUpdatedAt)
	c.Assert(err, tc.ErrorIsNil)

	// The model is dead; the activating claim is left untouched.
	lifeID, phaseID := s.modelLifeAndClaimPhase(c, modelUUID)
	c.Check(lifeID, tc.Equals, int(life.Dead))
	c.Check(phaseID, tc.Equals, 1) // still activating
}

// TestDeleteModelDeletesAbortingClaim verifies the generic (undertaker) removal
// path reaps an aborting import claim - the abort lock taken by a v7/legacy
// abort - once the model is torn down and no model-database drop is still
// staged.
func (s *modelSuite) TestDeleteModelDeletesAbortingClaim(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', 2, '2026-01-02T03:04:05Z')`, modelUUID) // aborting
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.claimCount(c, modelUUID), tc.Equals, 0)
}

// TestDeleteModelDeletesStagedAbortingClaim verifies that the generic removal
// path reaps an aborting import claim even when a model-database drop is still
// staged: removal of the model must not be blocked by migration bookkeeping.
func (s *modelSuite) TestDeleteModelDeletesStagedAbortingClaim(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', 2, '2026-01-02T03:04:05Z')`, modelUUID); err != nil { // aborting
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_database_deletion (namespace, created_at)
VALUES ($1, DATETIME('now'))`, modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.claimCount(c, modelUUID), tc.Equals, 0)
}

// TestDeleteModelDeletesActivatingClaim verifies the generic removal path reaps
// an activating claim too: the model is being deleted, so its migration
// bookkeeping must go with it rather than block removal.
func (s *modelSuite) TestDeleteModelDeletesActivatingClaim(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, phase_type_id, updated_at)
VALUES ('claim', $1, 'source-migration-uuid', 1, '2026-01-02T03:04:05Z')`, modelUUID) // activating
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.claimCount(c, modelUUID), tc.Equals, 0)
}

func (s *modelSuite) TestMarkModelAsDeadNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkModelAsDead(c.Context(), "non-existent-model-uuid")
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestMarkModelAsDeadStillAlive(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err := st.MarkModelAsDead(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIs, removalerrors.EntityStillAlive)
}

func (s *modelSuite) TestMarkModelAsDeadDying(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 1 WHERE uuid = $1", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkModelAsDead(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelSuite) TestMarkModelAsDeadAlreadyDead(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.MarkModelAsDead(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelSuite) TestDeleteModel(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Ensure the model is gone.
	exists, err := st.ModelExists(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)
}

func (s *modelSuite) TestDeleteModelDyingModel(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 1 WHERE uuid = $1", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIs, removalerrors.RemovalJobIncomplete)
}

func (s *modelSuite) TestDeleteMigratingModel(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}

		_, err := tx.ExecContext(ctx, "INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at) VALUES ('blah', $1, 'source-migration-uuid', '2026-01-02T03:04:05Z')", modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Ensure the model is gone.
	exists, err := st.ModelExists(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.Equals, false)

	// Ensure the migration entry is also gone.
	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM model_migration_import WHERE model_uuid = $1", modelUUID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestDeleteMigratingModelWithImportCompanions ensures that deleting a
// migrating model whose v8 import recorded offer permissions and external
// controllers (rows in the model_migration_import companion tables) succeeds.
// Those tables FK onto model_migration_import, so the claim row cannot be
// deleted before them without violating an enforced foreign-key constraint.
func (s *modelSuite) TestDeleteMigratingModelWithImportCompanions(c *tc.C) {
	modelUUID := s.getModelUUID(c)

	const claimUUID = "import-claim-uuid"
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE model SET life_id = 2 WHERE uuid = $1", modelUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO model_migration_import (uuid, model_uuid, source_migration_uuid, updated_at) VALUES ($1, $2, 'source-migration-uuid', '2026-01-02T03:04:05Z')",
			claimUUID, modelUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO model_migration_import_offer (migration_uuid, offer_uuid) VALUES ($1, 'offer-uuid')",
			claimUUID); err != nil {
			return err
		}
		// The external-controller companion FKs onto external_controller, so
		// seed that parent row first.
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO external_controller (uuid, ca_cert) VALUES ('ext-ctrl-uuid', 'cert')"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO model_migration_import_external_controller_model (migration_uuid, offerer_model_uuid, controller_uuid) VALUES ($1, 'offerer-model-uuid', 'ext-ctrl-uuid')",
			claimUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	err = st.DeleteModel(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)

	// Ensure the model is gone.
	exists, err := st.ModelExists(c.Context(), modelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exists, tc.IsFalse)

	// Ensure the claim and both companion rows are also gone.
	for _, table := range []string{
		"model_migration_import",
		"model_migration_import_offer",
		"model_migration_import_external_controller_model",
	} {
		var count int
		err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count)
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(count, tc.Equals, 0, tc.Commentf("table %q still has rows", table))
	}
}

func (s *modelSuite) getModelUUID(c *tc.C) string {
	var modelUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT uuid FROM model").Scan(&modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return modelUUID
}

// modelLifeAndClaimPhase returns the model's life_id and its import claim's
// phase_type_id.
func (s *modelSuite) modelLifeAndClaimPhase(c *tc.C, modelUUID string) (lifeID, phaseID int) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			"SELECT life_id FROM model WHERE uuid = $1", modelUUID).Scan(&lifeID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx,
			"SELECT phase_type_id FROM model_migration_import WHERE model_uuid = $1", modelUUID).Scan(&phaseID)
	})
	c.Assert(err, tc.ErrorIsNil)
	return lifeID, phaseID
}

// claimCount returns the number of import claims for the model.
func (s *modelSuite) claimCount(c *tc.C, modelUUID string) int {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM model_migration_import WHERE model_uuid = $1", modelUUID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	return count
}

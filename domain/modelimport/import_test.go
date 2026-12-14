// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelimport_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"
	"gopkg.in/yaml.v3"

	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	applicationservice "github.com/juju/juju/domain/application/service"
	applicationstate "github.com/juju/juju/domain/application/state"
	"github.com/juju/juju/domain/export"
	exportstate "github.com/juju/juju/domain/export/state/model"
	"github.com/juju/juju/domain/export/types/latest"
	"github.com/juju/juju/domain/export/types/v4_0_18"
	"github.com/juju/juju/domain/export/types/v4_1_0"
	modelconfigstate "github.com/juju/juju/domain/modelconfig/state"
	"github.com/juju/juju/domain/modelimport"
	"github.com/juju/juju/domain/removal"
	removalstate "github.com/juju/juju/domain/removal/state/model"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type importSuite struct {
	schematesting.ModelSuite
}

func TestImportSuite(t *testing.T) {
	tc.Run(t, &importSuite{})
}

// TestImporterPerformsModelDBImport verifies NewImporter wires the model-DB
// state and that Import lands the payload in the model DB, read back via the
// export state (the import's read-mirror).
func (s *importSuite) TestImporterPerformsModelDBImport(c *tc.C) {
	s.bootstrapModel(c)

	passwordHash := "hash"
	passwordHashAlgorithmID := int64(0)
	payload := &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{{
			ModelUUID:               s.ModelUUID(),
			PasswordHashAlgorithmID: &passwordHashAlgorithmID,
			PasswordHash:            &passwordHash,
		}},
		Sequence: []v4_1_0.Sequence{{Namespace: "machine", Value: 5}},
	}

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	got, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.Sequence, tc.SameContents, payload.Sequence)
	c.Check(got.ModelAgent, tc.DeepEquals, payload.ModelAgent)
}

// Agent config must not be persisted alongside the bootstrap-owned agent
// version, even when the source carries stale competing values.
func (s *importSuite) TestImportStripsAgentConfig(c *tc.C) {
	s.bootstrapModel(c)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO agent_version (stream_id, target_version, latest_version)
VALUES (1, '4.1.5', '4.1.5')`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	payload := &latest.ModelExport{
		Model:      []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{{ModelUUID: s.ModelUUID()}},
		AgentVersion: []v4_1_0.AgentVersion{{
			StreamID: 1, TargetVersion: "4.1.5", LatestVersion: "4.1.6",
		}},
		ModelConfig: []v4_1_0.ModelConfig{
			{Key: "agent-stream", Value: "devel"},
			{Key: "other", Value: "value"},
			{Key: "agent-version", Value: "99.0.0"},
		},
	}
	originalConfig := slices.Clone(payload.ModelConfig)

	err = modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(payload.ModelConfig, tc.DeepEquals, originalConfig)

	got, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.ModelConfig, tc.DeepEquals, []v4_1_0.ModelConfig{{Key: "other", Value: "value"}})
	// Import excludes agent_version, so the bootstrap row retains its latest
	// version rather than taking the different value from the payload.
	c.Check(got.AgentVersion, tc.DeepEquals, []v4_1_0.AgentVersion{{
		StreamID: 1, TargetVersion: "4.1.5", LatestVersion: "4.1.5",
	}})

	effective, err := modelconfigstate.NewState(s.TxnRunnerFactory()).ModelConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(effective, tc.DeepEquals, map[string]string{
		"agent-stream": "proposed", "agent-version": "4.1.5", "other": "value",
	})
}

func (s *importSuite) TestImportRestoresPendingUnitsAndSequence(c *tc.C) {
	s.bootstrapModel(c)

	scale := int64(1)
	scaling := false
	passwordHash := "hash"
	payload := &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.CAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{{
			ModelUUID: s.ModelUUID(), PasswordHash: &passwordHash,
		}},
		Charm: []v4_1_0.Charm{{
			UUID: "charm-uuid", SourceID: 0, Revision: 1,
			ReferenceName: "foo",
		}},
		Application: []v4_1_0.Application{{
			UUID: "application-uuid", Name: "foo", LifeID: 0,
			CharmUUID: "charm-uuid",
			SpaceUUID: "656b4a82-e28c-53d6-a014-f0dd53417eb6",
		}},
		ApplicationScale: []v4_1_0.ApplicationScale{{
			ApplicationUUID: "application-uuid", Scale: &scale,
			ScaleTarget: &scale, Scaling: &scaling, StartOrdinal: 2,
		}},
		NetNode: []v4_1_0.NetNode{{UUID: "imported-net-node"}},
		Unit: []v4_1_0.Unit{{
			UUID: "imported-unit", Name: "foo/2", LifeID: 0,
			ApplicationUUID: "application-uuid", NetNodeUUID: "imported-net-node",
			CharmUUID: "charm-uuid",
		}},
		Sequence: []v4_1_0.Sequence{{Namespace: "application_foo", Value: 2}},
	}

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	var names []string
	var highWater int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		names = nil
		rows, err := tx.QueryContext(ctx, `SELECT name FROM unit ORDER BY name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			names = append(names, name)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT value FROM sequence WHERE namespace = 'application_foo'`).Scan(&highWater); err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(names, tc.DeepEquals, []string{"foo/2"})
	c.Check(highWater, tc.Equals, 2)

	// Reconciliation after a service restart must preserve the same identities.
	modelDB := func(context.Context) (database.TxnRunner, error) {
		return s.ModelTxnRunner(), nil
	}
	log := loggertesting.WrapCheckLog(c)
	restarted := applicationservice.NewMigrationService(
		applicationstate.NewState(modelDB, coremodel.UUID(s.ModelUUID()), clock.WallClock, log),
		clock.WallClock, log,
	)
	err = restarted.ReconcileImportedCAASUnits(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM unit WHERE application_uuid = 'application-uuid'`).Scan(&count); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT value FROM sequence WHERE namespace = 'application_foo'`).Scan(&highWater)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 1)
	c.Check(highWater, tc.Equals, 2)
}

func (s *importSuite) TestImportRejectsIncompatibleOrdinalsBeforeWriting(c *tc.C) {
	s.bootstrapModel(c)
	for _, test := range []struct {
		names []string
		last  int64
	}{
		{names: []string{"foo/0", "foo/2"}, last: 2},
		{names: []string{"foo/0", "foo/1"}, last: 5},
	} {
		payload := &latest.ModelExport{
			ModelAgent:  []v4_1_0.ModelAgent{{ModelUUID: s.ModelUUID()}},
			Model:       []v4_1_0.Model{{Type: "caas"}},
			Application: []v4_1_0.Application{{UUID: "application-uuid", Name: "foo"}},
			Sequence:    []v4_1_0.Sequence{{Namespace: "application_foo", Value: test.last}},
		}
		for _, name := range test.names {
			payload.Unit = append(payload.Unit, v4_1_0.Unit{ApplicationUUID: "application-uuid", Name: name})
		}
		err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
		c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
		for _, table := range []string{"application", "unit", "sequence"} {
			var count int
			err := s.DB().QueryRowContext(c.Context(), "SELECT COUNT(*) FROM "+table).Scan(&count)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(count, tc.Equals, 0, tc.Commentf("%s", table))
		}
	}
}

func (s *importSuite) TestImportRejectsMissingUnitBeforeWriting(c *tc.C) {
	s.bootstrapModel(c)

	scale := int64(1)
	payload := &latest.ModelExport{
		Model:       []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.CAAS.String()}},
		ModelAgent:  []v4_1_0.ModelAgent{{ModelUUID: s.ModelUUID()}},
		Application: []v4_1_0.Application{{UUID: "application-uuid", Name: "foo"}},
		ApplicationScale: []v4_1_0.ApplicationScale{{
			ApplicationUUID: "application-uuid", Scale: &scale,
		}},
	}
	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)

	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM application WHERE uuid = 'application-uuid'`).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *importSuite) TestImportWithoutScaleReconcilesUnitSequence(c *tc.C) {
	s.bootstrapModel(c)

	payload := &latest.ModelExport{
		ModelAgent: []v4_1_0.ModelAgent{{ModelUUID: s.ModelUUID()}},
		Model:      []v4_1_0.Model{{Type: "caas"}},
		Charm: []v4_1_0.Charm{{
			UUID: "charm-uuid", SourceID: 0, Revision: 1, ReferenceName: "foo",
		}},
		Application: []v4_1_0.Application{{
			UUID: "application-uuid", Name: "foo", LifeID: 0,
			CharmUUID: "charm-uuid",
			SpaceUUID: "656b4a82-e28c-53d6-a014-f0dd53417eb6",
		}},
		NetNode: []v4_1_0.NetNode{{UUID: "imported-net-node"}},
		Unit: []v4_1_0.Unit{{
			UUID: "imported-unit", Name: "foo/9", LifeID: 0,
			ApplicationUUID: "application-uuid", NetNodeUUID: "imported-net-node",
			CharmUUID: "charm-uuid",
		}},
	}
	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	var highWater int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT value FROM sequence WHERE namespace = 'application_foo'`).Scan(&highWater)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(highWater, tc.Equals, 9)
}

func (s *importSuite) TestImportAtZeroRetainsNextOrdinal(c *tc.C) {
	s.bootstrapModel(c)

	zero := int64(0)
	scaling := false
	passwordHash := "hash"
	payload := &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.CAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{{
			ModelUUID: s.ModelUUID(), PasswordHash: &passwordHash,
		}},
		Charm: []v4_1_0.Charm{{
			UUID: "charm-uuid", SourceID: 0, Revision: 1,
			ReferenceName: "foo",
		}},
		Application: []v4_1_0.Application{{
			UUID: "application-uuid", Name: "foo", LifeID: 0,
			CharmUUID: "charm-uuid",
			SpaceUUID: "656b4a82-e28c-53d6-a014-f0dd53417eb6",
		}},
		ApplicationScale: []v4_1_0.ApplicationScale{{
			ApplicationUUID: "application-uuid", Scale: &zero,
			ScaleTarget: &zero, Scaling: &scaling,
		}},
		Sequence: []v4_1_0.Sequence{{Namespace: "application_foo", Value: 7}},
	}

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	var count, highWater int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM unit WHERE application_uuid = 'application-uuid'`).Scan(&count); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT value FROM sequence WHERE namespace = 'application_foo'`).Scan(&highWater)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	c.Check(highWater, tc.Equals, 7)

}

// TestImportNilPayload verifies that importing a nil payload is a no-op.
func (s *importSuite) TestImportNilPayload(c *tc.C) {
	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *importSuite) TestImportRejectsMissingModelAgent(c *tc.C) {
	s.bootstrapModel(c)

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *importSuite) TestImportRejectsMultipleModelAgents(c *tc.C) {
	s.bootstrapModel(c)

	passwordHash := "hash"
	payload := &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{
			{ModelUUID: s.ModelUUID(), PasswordHash: &passwordHash},
			{ModelUUID: s.ModelUUID(), PasswordHash: &passwordHash},
		},
	}

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

// TestImportSanitizesCharmBlobResidency asserts that a charm row carrying
// the source's blob-residency state (available/archive_path/object_store_uuid)
// lands on the target as not-yet-available. The source's object_store_uuid
// refers to a blob on the source controller, not this one; object_store_metadata
// itself is excluded from import (see nonContentTables in
// generate/modelimport/main.go), so an unsanitized reference would dangle
// and fail the deferred foreign-key check when state.Import's own
// transaction commits. Only the binary-transfer phase that follows Import
// proves the blob has actually arrived here.
func (s *importSuite) TestImportSanitizesCharmBlobResidency(c *tc.C) {
	s.bootstrapModel(c)

	charmUUID := "charm-uuid"
	archivePath := "/some/path"
	objectStoreUUID := "00000000-0000-0000-0000-000000000000"
	available := true
	architectureID := int64(0)
	passwordHash := "hash"

	payload := &latest.ModelExport{
		Model: []v4_1_0.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_1_0.ModelAgent{{
			ModelUUID:    s.ModelUUID(),
			PasswordHash: &passwordHash,
		}},
		// The source also exports the object_store_metadata row backing the
		// charm's blob, but that table is excluded from import entirely: this
		// deliberately leaves ObjectStoreUUID below dangling, matching what a
		// real source payload looks like once the charm row is sanitized.
		ObjectStoreMetadata: []v4_1_0.ObjectStoreMetadata{{
			UUID:   objectStoreUUID,
			Sha256: "sha256",
			Sha384: "sha384",
			Size:   1,
		}},
		Charm: []v4_1_0.Charm{{
			UUID:            charmUUID,
			ArchivePath:     &archivePath,
			ObjectStoreUUID: &objectStoreUUID,
			Available:       &available,
			SourceID:        0,
			Revision:        1,
			ArchitectureID:  &architectureID,
			ReferenceName:   "ubuntu",
		}},
		// The source also exports the charm's verified hash, but charm_hash is
		// a binary-residency table excluded from import (see nonContentTables
		// in generate/modelimport/main.go): the importer must ignore this row,
		// leaving the binary-transfer phase to insert the real hash once the
		// archive actually lands here. Were it imported, that phase's insert
		// would collide (charm_hash is insert-only, see its "unmodifiable"
		// trigger).
		CharmHash: []v4_1_0.CharmHash{{
			CharmUUID: charmUUID,
			Hash:      "source-hash",
		}},
	}

	err := modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), payload)
	c.Assert(err, tc.ErrorIsNil)

	var gotAvailable bool
	var gotArchivePath, gotObjectStoreUUID sql.NullString
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT available, archive_path, object_store_uuid
FROM   charm
WHERE  uuid = ?
`, charmUUID).Scan(&gotAvailable, &gotArchivePath, &gotObjectStoreUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotAvailable, tc.IsFalse)
	c.Check(gotArchivePath.Valid, tc.IsFalse)
	c.Check(gotObjectStoreUUID.Valid, tc.IsFalse)

	// charm_hash is excluded from import, so the source's hash never landed:
	// the row count stays zero until the binary-transfer phase inserts the
	// real one.
	var hashCount int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM charm_hash WHERE charm_uuid = ?`, charmUUID).Scan(&hashCount)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hashCount, tc.Equals, 0)
}

// TestImportLegacyRemovalForce takes a 4.0.18 payload, whose removal.force is
// an integer, through decode, transform, import and export, and checks that
// the flag is stored as a boolean and read back by the removal state.
func (s *importSuite) TestImportLegacyRemovalForce(c *tc.C) {
	s.bootstrapModel(c)
	scheduled := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)

	legacy := v4_0_18.ModelExport{
		Model:      []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_0_18.ModelAgent{{ModelUUID: s.ModelUUID()}},
		Removal: []v4_0_18.Removal{
			{UUID: "r-false", RemovalTypeID: 0, EntityUUID: "e1", Force: 0, ScheduledFor: scheduled},
			{UUID: "r-true", RemovalTypeID: 0, EntityUUID: "e2", Force: 1, ScheduledFor: scheduled, Arg: new("{}")},
		},
	}
	data, err := yaml.Marshal(legacy)
	c.Assert(err, tc.ErrorIsNil)

	payload, err := export.DecodePayload(semversion.MustParse("4.0.18"), data)
	c.Assert(err, tc.ErrorIsNil)
	transformer, err := modelimport.NewTransformer()
	c.Assert(err, tc.ErrorIsNil)
	transformed, err := transformer.Transform(c.Context(), semversion.MustParse("4.0.18"), payload)
	c.Assert(err, tc.ErrorIsNil)
	latestPayload, ok := transformed.(latest.ModelExport)
	c.Assert(ok, tc.IsTrue)

	err = modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), &latestPayload)
	c.Assert(err, tc.ErrorIsNil)

	exported, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exported.Removal, tc.SameContents, []v4_1_0.Removal{
		{UUID: "r-false", RemovalTypeID: 0, EntityUUID: "e1", Force: false, ScheduledFor: scheduled},
		{UUID: "r-true", RemovalTypeID: 0, EntityUUID: "e2", Force: true, ScheduledFor: scheduled, Arg: new("{}")},
	})

	jobs, err := removalstate.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c)).GetAllJobs(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	forced := map[removal.UUID]bool{}
	for _, job := range jobs {
		forced[job.UUID] = job.Force
	}
	c.Check(forced, tc.DeepEquals, map[removal.UUID]bool{"r-false": false, "r-true": true})
}

// TestTransformLegacyRemovalForceInvalid verifies that a 4.0.18 payload with a
// removal.force other than 0 or 1 is refused before anything is imported.
func (s *importSuite) TestTransformLegacyRemovalForceInvalid(c *tc.C) {
	s.bootstrapModel(c)

	for _, force := range []int64{-1, 2} {
		data, err := yaml.Marshal(v4_0_18.ModelExport{
			Model:      []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
			ModelAgent: []v4_0_18.ModelAgent{{ModelUUID: s.ModelUUID()}},
			Removal:    []v4_0_18.Removal{{UUID: "r-bad", EntityUUID: "e1", Force: force}},
		})
		c.Assert(err, tc.ErrorIsNil)

		payload, err := export.DecodePayload(semversion.MustParse("4.0.18"), data)
		c.Assert(err, tc.ErrorIsNil)
		transformer, err := modelimport.NewTransformer()
		c.Assert(err, tc.ErrorIsNil)

		_, err = transformer.Transform(c.Context(), semversion.MustParse("4.0.18"), payload)
		c.Check(err, tc.ErrorMatches,
			fmt.Sprintf(`.*invalid removal force value %d for "r-bad": expected 0 or 1`, force))
	}

	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM removal`).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestImportLegacyCharmContainerMount takes a 4.0.18 payload, whose container
// mount key is nullable, through transform, import and export, and checks the
// mount is stored against its container.
func (s *importSuite) TestImportLegacyCharmContainerMount(c *tc.C) {
	s.bootstrapModel(c)

	latestPayload, err := s.transformLegacy(c, v4_0_18.ModelExport{
		Model:      []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_0_18.ModelAgent{{ModelUUID: s.ModelUUID()}},
		Charm: []v4_0_18.Charm{{
			UUID: "charm-uuid", Revision: 1, ReferenceName: "foo",
		}},
		CharmContainer: []v4_0_18.CharmContainer{{
			CharmUUID: "charm-uuid", Key: "c1",
		}},
		CharmContainerMount: []v4_0_18.CharmContainerMount{{
			ArrayIndex: 0, CharmUUID: "charm-uuid", CharmContainerKey: new("c1"),
			Storage: new("data"), Location: new("/data"),
		}},
	})
	c.Assert(err, tc.ErrorIsNil)

	err = modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), &latestPayload)
	c.Assert(err, tc.ErrorIsNil)

	exported, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exported.CharmContainerMount, tc.DeepEquals, []v4_1_0.CharmContainerMount{{
		ArrayIndex: 0, CharmUUID: "charm-uuid", CharmContainerKey: "c1",
		Storage: new("data"), Location: new("/data"),
	}})
}

// TestTransformLegacyCharmContainerMountNullKey verifies that a 4.0.18 mount
// with no container key is refused, naming the mount and its charm.
func (s *importSuite) TestTransformLegacyCharmContainerMountNullKey(c *tc.C) {
	_, err := s.transformLegacy(c, v4_0_18.ModelExport{
		Model:      []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent: []v4_0_18.ModelAgent{{ModelUUID: s.ModelUUID()}},
		CharmContainerMount: []v4_0_18.CharmContainerMount{{
			ArrayIndex: 3, CharmUUID: "charm-uuid",
		}},
	})
	c.Check(err, tc.ErrorMatches,
		`.*charm container mount 3 for charm "charm-uuid" has no container key`)
}

// TestImportLegacyCharmManifestBase preserves all base fields through legacy
// decode, transform, persistence and export, including unset attributes.
func (s *importSuite) TestImportLegacyCharmManifestBase(c *tc.C) {
	s.bootstrapModel(c)
	bases := []v4_0_18.CharmManifestBase{
		{CharmUUID: "charm-uuid", ArrayIndex: 0, NestedArrayIndex: 0, Risk: "stable"},
		{CharmUUID: "charm-uuid", ArrayIndex: 0, NestedArrayIndex: 1, OsID: new(int64(0)),
			Track: new("22.04"), Risk: "edge", Branch: new("test"), ArchitectureID: new(int64(0))},
		{CharmUUID: "charm-uuid", ArrayIndex: 1, NestedArrayIndex: 0, Risk: "stable"},
	}
	payload, err := s.transformLegacy(c, v4_0_18.ModelExport{
		Model:             []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		ModelAgent:        []v4_0_18.ModelAgent{{ModelUUID: s.ModelUUID()}},
		Charm:             []v4_0_18.Charm{{UUID: "charm-uuid", Revision: 1, ReferenceName: "foo"}},
		CharmManifestBase: bases,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), &payload), tc.ErrorIsNil)
	exported, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	want := make([]v4_1_0.CharmManifestBase, len(bases))
	for i, base := range bases {
		want[i] = v4_1_0.CharmManifestBase(base)
	}
	c.Check(exported.CharmManifestBase, tc.SameContents, want)
}

// TestTransformLegacyCharmManifestBaseDuplicatePosition verifies that the
// diagnostic survives the production transformer, before any import writes.
func (s *importSuite) TestTransformLegacyCharmManifestBaseDuplicatePosition(c *tc.C) {
	for _, track := range []*string{nil, new("24.04")} {
		_, err := s.transformLegacy(c, v4_0_18.ModelExport{
			CharmManifestBase: []v4_0_18.CharmManifestBase{
				{CharmUUID: "charm-uuid", ArrayIndex: 2, NestedArrayIndex: 3, Risk: "stable"},
				{CharmUUID: "charm-uuid", ArrayIndex: 2, NestedArrayIndex: 3, Risk: "stable", Track: track},
			},
		})
		c.Check(err, tc.ErrorMatches, `.*duplicate charm manifest base position \(2, 3\) for charm "charm-uuid"`)
	}
}

func (s *importSuite) bootstrapModel(c *tc.C) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES (?, ?, 'test-model', 'test-qualifier', 'iaas', 'test-cloud', 'test-cloud-type')
`, s.ModelUUID(), "controller-uuid"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO model_agent (model_uuid) VALUES (?)`, s.ModelUUID())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// TestImportTransformsLegacyTextIDs verifies that a 4.0.18 payload, whose
// identifier columns were TEXT, is transformed, imported and stored as
// INTEGER values in the model DB.
func (s *importSuite) TestImportTransformsLegacyTextIDs(c *tc.C) {
	const (
		charmUUID    = "22222222-2222-2222-2222-222222222222"
		appUUID      = "33333333-3333-3333-3333-333333333333"
		appNode      = "44444444-4444-4444-4444-444444444444"
		unitUUID     = "55555555-5555-5555-5555-555555555555"
		machineUUID  = "66666666-6666-6666-6666-666666666666"
		machineNode  = "77777777-7777-7777-7777-777777777777"
		relationUUID = "88888888-8888-8888-8888-888888888888"
	)
	s.bootstrapModel(c)

	legacy := v4_0_18.ModelExport{
		Model: []v4_0_18.Model{{UUID: s.ModelUUID(), Type: coremodel.IAAS.String()}},
		Charm: []v4_0_18.Charm{{
			UUID: charmUUID, SourceID: 1, Revision: 1, ReferenceName: "test-charm",
			CreateTime: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		}},
		CharmConfig: []v4_0_18.CharmConfig{{
			CharmUUID: charmUUID, Key: "opt", TypeID: new("1"),
		}},
		NetNode: []v4_0_18.NetNode{{UUID: appNode}, {UUID: machineNode}},
		Application: []v4_0_18.Application{{
			UUID: appUUID, Name: "test-app", CharmUUID: charmUUID,
			SpaceUUID: "656b4a82-e28c-53d6-a014-f0dd53417eb6",
		}},
		ApplicationAgent: []v4_0_18.ApplicationAgent{{
			ApplicationUUID: appUUID, PasswordHashAlgorithmID: new("0"), PasswordHash: new("hash"),
		}},
		ApplicationPlatform: []v4_0_18.ApplicationPlatform{{
			ApplicationUUID: appUUID, OsID: "0", ArchitectureID: 0,
		}},
		Unit: []v4_0_18.Unit{{
			UUID: unitUUID, Name: "test-app/0", ApplicationUUID: appUUID,
			NetNodeUUID: appNode, CharmUUID: charmUUID,
			PasswordHashAlgorithmID: new("0"), PasswordHash: new("hash"),
		}},
		Machine: []v4_0_18.Machine{{
			UUID: machineUUID, Name: "0", NetNodeUUID: machineNode,
			PasswordHashAlgorithmID: new("0"), PasswordHash: new("hash"),
		}},
		MachinePlatform: []v4_0_18.MachinePlatform{{
			MachineUUID: machineUUID, OsID: "0", ArchitectureID: 0,
		}},
		ModelAgent: []v4_0_18.ModelAgent{{
			ModelUUID: s.ModelUUID(), PasswordHashAlgorithmID: new(int64(0)), PasswordHash: new("hash"),
		}},
		Relation: []v4_0_18.Relation{{
			UUID: relationUUID, LifeID: 0, RelationID: 1, ScopeID: 0,
		}},
		RelationStatus: []v4_0_18.RelationStatus{{
			RelationUUID: relationUUID, RelationStatusTypeID: "1",
		}},
		RelationStatusType: []v4_0_18.RelationStatusType{{ID: "1", Name: "joined"}},
		UnitStateRelation: []v4_0_18.UnitStateRelation{
			{UnitUUID: unitUUID, Key: "1", Value: "checkpoint"},
			{UnitUUID: unitUUID, Key: "43", Value: "orphan checkpoint"},
		},
	}

	// Exercise the same YAML decoding boundary as a legacy migration.
	data, err := yaml.Marshal(legacy)
	c.Assert(err, tc.ErrorIsNil)
	decoded, err := export.DecodePayload(semversion.MustParse("4.0.18"), data)
	c.Assert(err, tc.ErrorIsNil)
	tr, err := modelimport.NewTransformer()
	c.Assert(err, tc.ErrorIsNil)
	result, err := tr.Transform(c.Context(), semversion.MustParse("4.0.18"), decoded)
	c.Assert(err, tc.ErrorIsNil)
	transformed, ok := result.(latest.ModelExport)
	c.Assert(ok, tc.IsTrue)

	err = modelimport.NewImporter(s.TxnRunnerFactory()).Import(c.Context(), &transformed)
	c.Assert(err, tc.ErrorIsNil)

	got, err := exportstate.NewState(s.TxnRunnerFactory()).Export(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got.CharmConfig, tc.HasLen, 1)
	c.Check(got.CharmConfig[0].TypeID, tc.DeepEquals, new(int64(1)))
	c.Assert(got.Unit, tc.HasLen, 1)
	c.Check(got.Unit[0].PasswordHashAlgorithmID, tc.DeepEquals, new(int64(0)))
	c.Assert(got.Machine, tc.HasLen, 1)
	c.Check(got.Machine[0].PasswordHashAlgorithmID, tc.DeepEquals, new(int64(0)))
	c.Assert(got.ApplicationAgent, tc.HasLen, 1)
	c.Check(got.ApplicationAgent[0].PasswordHashAlgorithmID, tc.DeepEquals, new(int64(0)))
	c.Check(got.ApplicationPlatform[0].OsID, tc.Equals, int64(0))
	c.Check(got.MachinePlatform[0].OsID, tc.Equals, int64(0))
	c.Check(got.RelationStatus, tc.DeepEquals, []v4_1_0.RelationStatus{{
		RelationUUID: relationUUID, RelationStatusTypeID: 1,
	}})
	c.Check(got.UnitStateRelation, tc.SameContents, []v4_1_0.UnitStateRelation{
		{UnitUUID: unitUUID, Key: 1, Value: "checkpoint"},
		{UnitUUID: unitUUID, Key: 43, Value: "orphan checkpoint"},
	})
	c.Check(got.RelationStatusType, tc.SameContents, []v4_1_0.RelationStatusType{
		{ID: 0, Name: "joining"},
		{ID: 1, Name: "joined"},
		{ID: 2, Name: "broken"},
		{ID: 3, Name: "suspending"},
		{ID: 4, Name: "suspended"},
		{ID: 5, Name: "error"},
	})

	// SQLite coerces by affinity, so also prove the stored values are
	// integers rather than text that merely scans as one.
	for _, q := range []string{
		`SELECT typeof(type_id) FROM charm_config`,
		`SELECT typeof(password_hash_algorithm_id) FROM unit`,
		`SELECT typeof(password_hash_algorithm_id) FROM machine`,
		`SELECT typeof(password_hash_algorithm_id) FROM application_agent`,
		`SELECT typeof(os_id) FROM application_platform`,
		`SELECT typeof(os_id) FROM machine_platform`,
		`SELECT typeof(relation_status_type_id) FROM relation_status`,
		`SELECT group_concat(DISTINCT typeof("key")) FROM unit_state_relation`,
		`SELECT group_concat(DISTINCT typeof(id)) FROM relation_status_type`,
	} {
		var typ string
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, q).Scan(&typ)
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(typ, tc.Equals, "integer", tc.Commentf("query: %s", q))
	}
}

// transformLegacy encodes a 4.0.18 payload and takes it through decode and
// transform to the latest export shape, as a migration from 4.0.18 does.
func (s *importSuite) transformLegacy(c *tc.C, legacy v4_0_18.ModelExport) (latest.ModelExport, error) {
	data, err := yaml.Marshal(legacy)
	c.Assert(err, tc.ErrorIsNil)

	payload, err := export.DecodePayload(semversion.MustParse("4.0.18"), data)
	c.Assert(err, tc.ErrorIsNil)
	transformer, err := modelimport.NewTransformer()
	c.Assert(err, tc.ErrorIsNil)
	transformed, err := transformer.Transform(c.Context(), semversion.MustParse("4.0.18"), payload)
	if err != nil {
		return latest.ModelExport{}, err
	}
	latestPayload, ok := transformed.(latest.ModelExport)
	c.Assert(ok, tc.IsTrue)
	return latestPayload, nil
}

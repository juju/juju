// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/utils/v4"

	coreapplication "github.com/juju/juju/core/application"
	charmtesting "github.com/juju/juju/core/charm/testing"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment"
	"github.com/juju/juju/domain/life"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type charmStateSuite struct {
	baseSuite
}

func TestCharmStateSuite(t *testing.T) {
	tc.Run(t, &charmStateSuite{})
}

func (s *charmStateSuite) TestGetCharmIDCharmhubCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO charm (uuid, reference_name, architecture_id, revision) 
VALUES (?, 'foo', 0, 1)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_metadata (charm_uuid, name) 
VALUES (?, 'foo')
`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	charmID, err := st.GetCharmID(c.Context(), "foo", 1, charm.CharmHubSource) // default source
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmID, tc.Equals, id)
}

func (s *charmStateSuite) TestGetCharmIDLocalCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO charm (uuid, reference_name, architecture_id, revision, source_id) 
VALUES (?, 'foo', 0, 1, 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_metadata (charm_uuid, name) 
VALUES (?, 'foo')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	charmID, err := st.GetCharmID(c.Context(), "foo", 1, charm.LocalSource)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmID, tc.Equals, id)
}

func (s *charmStateSuite) TestAddCharmWithMigrationProvenance(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock,
		loggertesting.WrapCheckLog(c))

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	metadata := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES (?, 'foo', 'bar', 42)
`, objectStoreUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	downloadInfo := &charm.DownloadInfo{
		Provenance: charm.ProvenanceLegacyMigration,
	}

	_, _, err = st.AddCharm(c.Context(), charm.Charm{
		Metadata:        metadata,
		Manifest:        s.minimalManifest(c),
		Source:          charm.LocalSource,
		Revision:        42,
		ReferenceName:   "foo",
		Hash:            "hash",
		Version:         "deadbeef",
		ObjectStoreUUID: objectStoreUUID,
	}, downloadInfo, false)

	c.Assert(err, tc.NotNil)
}

func (s *charmStateSuite) TestAddCharmObjectStoreUUID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock,
		loggertesting.WrapCheckLog(c))

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	metadata := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES (?, 'foo', 'bar', 42)
`, objectStoreUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:        metadata,
		Manifest:        s.minimalManifest(c),
		Source:          charm.LocalSource,
		Revision:        42,
		ReferenceName:   "foo",
		Hash:            "hash",
		Version:         "deadbeef",
		ObjectStoreUUID: objectStoreUUID,
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	var resultObjectStoreUUID objectstore.UUID
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		ch, err := st.getCharmState(ctx, tx, entityUUID{UUID: id.String()})
		if err != nil {
			return errors.Capture(err)
		}
		resultObjectStoreUUID = ch.ObjectStoreUUID
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resultObjectStoreUUID, tc.Equals, objectStoreUUID)
}

func (s *charmStateSuite) TestAddCharmWithoutObjectStoreUUID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock,
		loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	// The archive path is empty, so it's not immediately available.

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	var resultObjectStoreUUID objectstore.UUID
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		ch, err := st.getCharmState(ctx, tx, entityUUID{UUID: id.String()})
		if err != nil {
			return errors.Capture(err)
		}
		resultObjectStoreUUID = ch.ObjectStoreUUID
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resultObjectStoreUUID, tc.Equals, objectstore.UUID(""))
}

func (s *charmStateSuite) TestAddCharmNotAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock,
		loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	// The archive path is empty, so it's not immediately available.

	id, locator, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      -1,
		ReferenceName: "foo",
		Hash:          "hash",
		Version:       "deadbeef",
		Architecture:  architecture.Unknown,
	}, nil, true)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "foo",
		Revision:     0,
		Source:       charm.LocalSource,
		Architecture: architecture.Unknown,
	})

	charmID, err := st.GetCharmID(c.Context(), "foo", locator.Revision, charm.LocalSource)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmID, tc.Equals, id)

	available, err := st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(available, tc.IsFalse)
}

func (s *charmStateSuite) TestAddCharmGetCharmID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	// The archive path is not empty because setStateArgs sets it to a
	// value, which means that the charm is available.

	expected := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	id, locator, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      -1,
		ReferenceName: "foo",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	charmID, err := st.GetCharmID(c.Context(), "foo", locator.Revision, charm.LocalSource)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(charmID, tc.Equals, id)
}

func (s *charmStateSuite) TestGetCharmIDWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, err := st.GetCharmID(c.Context(), "foo", 0, charm.CharmHubSource) // default source
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestIsControllerCharmWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.IsControllerCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestIsControllerCharmWithControllerCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'juju-controller')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsControllerCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmStateSuite) TestIsControllerCharmWithNoControllerCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'ubuntu')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsControllerCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsFalse)
}

func (s *charmStateSuite) TestIsSubordinateCharmWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.IsSubordinateCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestIsSubordinateCharmWithSubordinateCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'ubuntu', true)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsSubordinateCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmStateSuite) TestIsSubordinateCharmWithNoSubordinateCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'ubuntu', false)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsSubordinateCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsFalse)
}

func (s *charmStateSuite) TestSupportsContainersWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.SupportsContainers(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestSupportsContainersWithContainers(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'ubuntu')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_container (charm_uuid, "key") VALUES (?, 'ubuntu@22.04')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_container (charm_uuid, "key") VALUES (?, 'ubuntu@20.04')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.SupportsContainers(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmStateSuite) TestSupportsContainersWithNoContainers(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name, subordinate) VALUES (?, 'ubuntu', false)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.SupportsContainers(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsFalse)
}

func (s *charmStateSuite) TestIsCharmAvailableWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestIsCharmAvailableWithAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id, available) VALUES (?, 'ubuntu', 0, true)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'ubuntu')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmStateSuite) TestIsCharmAvailableWithNotAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, reference_name, architecture_id, available) VALUES (?, 'ubuntu', 0, false)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'ubuntu')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsFalse)
}

func (s *charmStateSuite) TestSetCharmAvailableWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := st.SetCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestSetCharmAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm (uuid, available, reference_name, architecture_id) VALUES (?, false, 'ubuntu', 0)`, id.String())
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, 'ubuntu')`, id.String())
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsFalse)

	err = st.SetCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	result, err = st.IsCharmAvailable(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmStateSuite) TestGetCharmMetadataWithNoCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmMetadata(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := insertCharmMetadata(ctx, c, tx, uuid)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(metadata, tc.DeepEquals, charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	})
}

func (s *charmStateSuite) TestGetCharmMetadataName(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := insertCharmMetadata(ctx, c, tx, uuid)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	name, err := st.GetCharmMetadataName(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.DeepEquals, "ubuntu")
}

func (s *charmStateSuite) TestGetCharmMetadataNameNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmMetadataName(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmMetadataDescription(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := insertCharmMetadata(ctx, c, tx, uuid)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	description, err := st.GetCharmMetadataDescription(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(description, tc.DeepEquals, "description")
}

func (s *charmStateSuite) TestGetCharmMetadataDescriptionNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmMetadataDescription(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmMetadataWithTagsAndCategories(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	// Ensure that duplicate tags and categories are correctly inserted and
	// extracted.

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_category (charm_uuid, array_index, value)
VALUES (?, 0, 'data'), (?, 1, 'kubernetes'), (?, 2, 'kubernetes')
`, uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_tag (charm_uuid, array_index, value)
VALUES (?, 0, 'foo'), (?, 1, 'foo'), (?, 2,'bar')
`, uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Tags = []string{"foo", "foo", "bar"}
		expected.Categories = []string{"data", "kubernetes", "kubernetes"}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithTerms(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	// Ensure that duplicate terms are correctly inserted and extracted.

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_term (charm_uuid, array_index, value)
VALUES (?, 0, 'alpha'), (?, 1, 'beta'), (?, 2, 'beta')
`, uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Terms = []string{"alpha", "beta", "beta"}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithRelation(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	charmUUID := id.String()

	// Ensure that relations are correctly extracted.

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, charmUUID); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_relation (uuid, charm_uuid, name, role_id, scope_id)
VALUES
    (?, ?, 'foo', 0, 0),
    (?, ?, 'fred', 0, 1),
    (?, ?, 'faa', 1, 1),
    (?, ?, 'fee', 2, 0);`,
			uuid.MustNewUUID().String(), charmUUID,
			uuid.MustNewUUID().String(), charmUUID,
			uuid.MustNewUUID().String(), charmUUID,
			uuid.MustNewUUID().String(), charmUUID,
		)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Provides = map[string]charm.Relation{
			"foo": {
				Name:  "foo",
				Role:  charm.RoleProvider,
				Scope: charm.ScopeGlobal,
			},
			"fred": {
				Name:  "fred",
				Role:  charm.RoleProvider,
				Scope: charm.ScopeContainer,
			},
		}
		expected.Requires = map[string]charm.Relation{
			"faa": {
				Name:  "faa",
				Role:  charm.RoleRequirer,
				Scope: charm.ScopeContainer,
			},
		}
		expected.Peers = map[string]charm.Relation{
			"fee": {
				Name:  "fee",
				Role:  charm.RolePeer,
				Scope: charm.ScopeGlobal,
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithExtraBindings(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()
	uuid2 := charmtesting.GenCharmID(c).String()
	uuid3 := charmtesting.GenCharmID(c).String()

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_extra_binding (uuid, charm_uuid, name)
VALUES
    (?, ?, 'bar'),
    (?, ?, 'baz');`,
			uuid2, uuid, uuid3, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.ExtraBindings = map[string]charm.ExtraBinding{
			"bar": {
				Name: "bar",
			},
			"baz": {
				Name: "baz",
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithStorageWithNoProperties(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	// Ensure that storage with no properties is correctly extracted.

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_storage (
    charm_uuid,
    name,
    description,
    storage_kind_id,
    shared,
    read_only,
    count_min,
    count_max,
    minimum_size_mib,
    location
) VALUES
    (?, 'foo', 'description 1', 1, true, true, 1, 2, 3, '/tmp'),
    (?, 'fred', 'description 2', 0, false, false, 4, 5, 6, '/var/mount');`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedStorage := map[string]charm.Storage{
		"foo": {
			Name:        "foo",
			Type:        charm.StorageFilesystem,
			Description: "description 1",
			Shared:      true,
			ReadOnly:    true,
			CountMin:    1,
			CountMax:    2,
			MinimumSize: 3,
			Location:    "/tmp",
		},
		"fred": {
			Name:        "fred",
			Type:        charm.StorageBlock,
			Description: "description 2",
			Shared:      false,
			ReadOnly:    false,
			CountMin:    4,
			CountMax:    5,
			MinimumSize: 6,
			Location:    "/var/mount",
		},
	}

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Storage = expectedStorage
		return expected
	})

	storage, err := st.GetCharmMetadataStorage(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(storage, tc.DeepEquals, expectedStorage)
}

func (s *charmStateSuite) TestGetCharmMetadataWithStorageWithProperties(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	// Ensure that storage with properties is correctly extracted.

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_storage (
    charm_uuid,
    name,
    description,
    storage_kind_id,
    shared,
    read_only,
    count_min,
    count_max,
    minimum_size_mib,
    location
) VALUES
    (?, 'foo', 'description 1', 1, true, true, 1, 2, 3, '/tmp'),
    (?, 'fred', 'description 2', 0, false, false, 4, 5, 6, '/var/mount');`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_storage_property (
    charm_uuid,
    charm_storage_name,
    array_index,
    value
) VALUES
    (?, 'foo', 0, 'alpha'),
    (?, 'foo', 1, 'beta'),
    (?, 'foo', 2, 'beta');`,
			uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedStorage := map[string]charm.Storage{
		"foo": {
			Name:        "foo",
			Type:        charm.StorageFilesystem,
			Description: "description 1",
			Shared:      true,
			ReadOnly:    true,
			CountMin:    1,
			CountMax:    2,
			MinimumSize: 3,
			Location:    "/tmp",
			Properties:  []string{"alpha", "beta", "beta"},
		},
		"fred": {
			Name:        "fred",
			Type:        charm.StorageBlock,
			Description: "description 2",
			Shared:      false,
			ReadOnly:    false,
			CountMin:    4,
			CountMax:    5,
			MinimumSize: 6,
			Location:    "/var/mount",
		},
	}

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Storage = expectedStorage
		return expected
	})

	storage, err := st.GetCharmMetadataStorage(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(storage, tc.DeepEquals, expectedStorage)
}

func (s *charmStateSuite) TestGetCharmMetadataWithDevices(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_device (
    charm_uuid,
    key,
    name,
    description,
    device_type,
    count_min,
    count_max
) VALUES
    (?, 'foo', 'bar', 'description 1', 'gpu', 1, 2),
    (?, 'fred', 'baz', 'description 2', 'tpu', 3, 4);`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Devices = map[string]charm.Device{
			"foo": {
				Name:        "bar",
				Type:        charm.DeviceType("gpu"),
				Description: "description 1",
				CountMin:    1,
				CountMax:    2,
			},
			"fred": {
				Name:        "baz",
				Type:        charm.DeviceType("tpu"),
				Description: "description 2",
				CountMin:    3,
				CountMax:    4,
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithResources(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_resource (
    charm_uuid,
    name,
    kind_id,
    path,
    description
) VALUES
    (?, 'foo', 0, '/tmp/file.txt', 'description 1'),
    (?, 'bar', 1, 'hub.docker.io/jujusolutions', 'description 2');`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedResources := map[string]charm.Resource{
		"foo": {
			Name:        "foo",
			Type:        charm.ResourceTypeFile,
			Path:        "/tmp/file.txt",
			Description: "description 1",
		},
		"bar": {
			Name:        "bar",
			Type:        charm.ResourceTypeContainerImage,
			Path:        "hub.docker.io/jujusolutions",
			Description: "description 2",
		},
	}

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Resources = expectedResources
		return expected
	})

	resources, err := st.GetCharmMetadataResources(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resources, tc.DeepEquals, expectedResources)
}

func (s *charmStateSuite) TestGetCharmMetadataWithContainersWithNoMounts(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_container (
    charm_uuid,
    key,
    resource,
    uid,
    gid
) VALUES
    (?, 'foo', 'ubuntu@22.04', 100, 100),
    (?, 'fred', 'ubuntu@20.04', -1, -1);`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Containers = map[string]charm.Container{
			"foo": {
				Resource: "ubuntu@22.04",
				Uid:      new(100),
				Gid:      new(100),
			},
			"fred": {
				Resource: "ubuntu@20.04",
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestGetCharmMetadataWithContainersWithMounts(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	var expected charm.Metadata
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmMetadata(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_container (
    charm_uuid,
    key,
    resource,
    uid,
    gid
) VALUES
    (?, 'foo', 'ubuntu@22.04', 100, 100),
    (?, 'fred', 'ubuntu@20.04', -1, -1);`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_container_mount (
    charm_uuid,
    array_index,
    charm_container_key,
    storage,
    location
) VALUES
    (?, 0, 'foo', 'block', '/tmp'),
    (?, 1, 'foo', 'block', '/dev/nvme0n1'),
    (?, 0, 'fred', 'file', '/var/log');`,
			uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	metadata, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmMetadata(c, metadata, func() charm.Metadata {
		expected.Containers = map[string]charm.Container{
			"foo": {
				Resource: "ubuntu@22.04",
				Uid:      new(100),
				Gid:      new(100),
				Mounts: []charm.Mount{
					{
						Storage:  "block",
						Location: "/tmp",
					},
					{
						Storage:  "block",
						Location: "/dev/nvme0n1",
					},
				},
			},
			"fred": {
				Resource: "ubuntu@20.04",
				Mounts: []charm.Mount{
					{
						Storage:  "file",
						Location: "/var/log",
					},
				},
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestAddCharmDownloadInfoForCharmhub(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "ident-1",
		DownloadURL:        "https://example.com/charmhub/ident-1",
		DownloadSize:       1234,
	}

	id, locator, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.CharmHubSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, false)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     42,
		Source:       charm.CharmHubSource,
		Architecture: architecture.AMD64,
	})

	_, downloadInfo, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(downloadInfo, tc.DeepEquals, info)
}

func (s *charmStateSuite) TestAddCharmDownloadInfoForCharmhubWithoutDownloadInfo(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.CharmHubSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	_, _, err = st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmDownloadInfoNotFound)
}

func (s *charmStateSuite) TestAddCharmDownloadInfoForLocal(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		CharmhubIdentifier: "ident-1",
		DownloadURL:        "https://example.com/charmhub/ident-1",
		DownloadSize:       1234,
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.LocalSource,
		Revision:      -1,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, true)
	c.Assert(err, tc.ErrorIsNil)

	ch, downloadInfo, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(downloadInfo, tc.IsNil)

	// This requires sequencing, so a new revision is associated with it, even
	// though -1 was passed in.
	c.Check(ch.Revision, tc.Equals, 0)
}

func (s *charmStateSuite) TestAddCharmCharmSequencingInvalidRevision(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		CharmhubIdentifier: "ident-1",
		DownloadURL:        "https://example.com/charmhub/ident-1",
		DownloadSize:       1234,
	}

	_, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, true)
	c.Assert(err, tc.ErrorMatches, `setting charm with revision 42 and requires sequencing`)
}

func (s *charmStateSuite) TestAddCharmLocalCharmSequencing(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		CharmhubIdentifier: "ident-1",
		DownloadURL:        "https://example.com/charmhub/ident-1",
		DownloadSize:       1234,
	}

	charm := charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.LocalSource,
		Revision:      -1,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}

	// The same charm is set multiple times, and each time the revision is
	// incremented.

	for i := range 10 {
		id, _, err := st.AddCharm(c.Context(), charm, info, true)
		c.Assert(err, tc.ErrorIsNil)

		ch, downloadInfo, err := st.GetCharm(c.Context(), id)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(downloadInfo, tc.IsNil)
		c.Check(ch.Revision, tc.Equals, i)
	}
}

func (s *charmStateSuite) TestAddCharmDownloadInfoForLocalWithoutInfo(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name:           "ubuntu",
			Summary:        "summary",
			Description:    "description",
			Subordinate:    true,
			RunAs:          charm.RunAsRoot,
			MinJujuVersion: semversion.MustParse("4.0.0"),
			Assumes:        []byte("null"),
		},
		Manifest: charm.Manifest{
			Bases: []charm.Base{
				{
					Name: "ubuntu",
					Channel: charm.Channel{
						Risk: charm.RiskCandidate,
					},
					Architectures: []string{"amd64"},
				},
			},
		},
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	_, downloadInfo, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(downloadInfo, tc.IsNil)
}

func (s *charmStateSuite) TestAddCharmTwice(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)

	_, _, err = st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmAlreadyExists)
}

func (s *charmStateSuite) TestAddCharmThenGetCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expectedMetadata := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}
	expectedManifest := charm.Manifest{
		Bases: []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Track: "latest",
					Risk:  charm.RiskEdge,
				},
				Architectures: []string{"amd64", "arm64"},
			},
		},
	}
	expectedActions := charm.Actions{
		Actions: map[string]charm.Action{
			"action1": {
				Description:    "description",
				Parallel:       true,
				ExecutionGroup: "group",
				Params:         []byte(`{}`),
			},
		},
	}
	expectedConfig := charm.Config{
		Options: map[string]charm.Option{
			"option1": {
				Type:        "string",
				Description: "description",
				Default:     "default",
			},
		},
	}
	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Actions:       expectedActions,
		Config:        expectedConfig,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expectedMetadata.Provides = jujuInfoRelation()

	gotCharm, _, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotCharm, tc.DeepEquals, charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Actions:       expectedActions,
		Config:        expectedConfig,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	})
}

// TestAddCharmThenGetCharmProvidesJujuInfo checks that if the juju-info
// provides relation is in the metadata, there is no error.
func (s *charmStateSuite) TestAddCharmThenGetCharmProvidesJujuInfo(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expectedMetadata := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Provides:       jujuInfoRelation(),
	}
	expectedManifest := charm.Manifest{
		Bases: []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Track: "latest",
					Risk:  charm.RiskEdge,
				},
				Architectures: []string{"amd64", "arm64"},
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	gotCharm, _, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotCharm, tc.DeepEquals, charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	})
}

func (s *charmStateSuite) TestAddCharmThenGetCharmWithDifferentReferenceName(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Notice that the charm name is "foo" but the reference name is "baz".
	// This means that you can only look up the charm by its reference name.

	expectedMetadata := charm.Metadata{
		Name:           "foo",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}
	expectedManifest := charm.Manifest{
		Bases: []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Track: "latest",
					Risk:  charm.RiskEdge,
				},
				Architectures: []string{"amd64", "arm64"},
			},
		},
	}
	expectedActions := charm.Actions{
		Actions: map[string]charm.Action{
			"action1": {
				Description:    "description",
				Parallel:       true,
				ExecutionGroup: "group",
				Params:         []byte(`{}`),
			},
		},
	}
	expectedConfig := charm.Config{
		Options: map[string]charm.Option{
			"option1": {
				Type:        "string",
				Description: "description",
				Default:     "default",
			},
		},
	}
	_, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Actions:       expectedActions,
		Config:        expectedConfig,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "baz",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	id, err := st.GetCharmID(c.Context(), "baz", 42, charm.LocalSource)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expectedMetadata.Provides = jujuInfoRelation()

	gotCharm, _, err := st.GetCharm(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotCharm, tc.DeepEquals, charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expectedManifest,
		Actions:       expectedActions,
		Config:        expectedConfig,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "baz",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	})
}

func (s *charmStateSuite) TestAddCharmAllowsSameNameButDifferentRevision(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	id1, locator1, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      1,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
		Architecture:  architecture.AMD64,
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(locator1, tc.DeepEquals, charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	})

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id1)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)

	id2, locator2, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      2,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	got, err = st.GetCharmMetadata(c.Context(), id2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)

	c.Check(locator2, tc.DeepEquals, charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     2,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	})
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadata(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithTagsAndCategories(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Tags:           []string{"foo", "foo", "bar"},
		Categories:     []string{"data", "kubernetes", "kubernetes"},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithTerms(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Terms:          []string{"foo", "foo", "bar"},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithRelations(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Provides: map[string]charm.Relation{
			"foo": {
				Name:  "foo",
				Role:  charm.RoleProvider,
				Scope: charm.ScopeGlobal,
			},
			"fred": {
				Name:  "fred",
				Role:  charm.RoleProvider,
				Scope: charm.ScopeContainer,
			},
		},
		Requires: map[string]charm.Relation{
			"fee": {
				Name:  "fee",
				Role:  charm.RoleRequirer,
				Scope: charm.ScopeContainer,
			},
		},
		Peers: map[string]charm.Relation{
			"faa": {
				Name:  "faa",
				Role:  charm.RolePeer,
				Scope: charm.ScopeGlobal,
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	jujuInfo := jujuInfoRelation()
	expected.Provides[corerelation.JujuInfo] = jujuInfo[corerelation.JujuInfo]

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithExtraBindings(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		ExtraBindings: map[string]charm.ExtraBinding{
			"bar": {
				Name: "bar",
			},
			"baz": {
				Name: "baz",
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithStorageWithNoProperties(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Storage: map[string]charm.Storage{
			"foo": {
				Name:        "foo",
				Type:        charm.StorageFilesystem,
				Description: "description 1",
				Shared:      true,
				ReadOnly:    true,
				CountMin:    1,
				CountMax:    2,
				MinimumSize: 3,
				Location:    "/tmp",
			},
			"fred": {
				Name:        "fred",
				Type:        charm.StorageBlock,
				Description: "description 2",
				Shared:      false,
				ReadOnly:    false,
				CountMin:    4,
				CountMax:    5,
				MinimumSize: 6,
				Location:    "/var/mount",
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithStorageWithProperties(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Storage: map[string]charm.Storage{
			"foo": {
				Name:        "foo",
				Type:        charm.StorageFilesystem,
				Description: "description 1",
				Shared:      true,
				ReadOnly:    true,
				CountMin:    1,
				CountMax:    2,
				MinimumSize: 3,
				Location:    "/tmp",
				Properties:  []string{"alpha", "beta", "beta"},
			},
			"fred": {
				Name:        "fred",
				Type:        charm.StorageBlock,
				Description: "description 2",
				Shared:      false,
				ReadOnly:    false,
				CountMin:    4,
				CountMax:    5,
				MinimumSize: 6,
				Location:    "/var/mount",
				Properties:  []string{"foo", "foo", "baz"},
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithDevices(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Devices: map[string]charm.Device{
			"foo": {
				Name:        "bar",
				Type:        charm.DeviceType("gpu"),
				Description: "description 1",
				CountMin:    1,
				CountMax:    2,
			},
			"fred": {
				Name:        "baz",
				Type:        charm.DeviceType("tpu"),
				Description: "description 2",
				CountMin:    3,
				CountMax:    4,
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithResources(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Resources: map[string]charm.Resource{
			"foo": {
				Name:        "foo",
				Type:        charm.ResourceTypeFile,
				Path:        "/tmp/file.txt",
				Description: "description 1",
			},
			"bar": {
				Name:        "bar",
				Type:        charm.ResourceTypeContainerImage,
				Path:        "hub.docker.io/jujusolutions",
				Description: "description 2",
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithContainersWithNoMounts(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Containers: map[string]charm.Container{
			"foo": {
				Resource: "ubuntu@22.04",
				Uid:      new(100),
				Gid:      new(100),
			},
			"fred": {
				Resource: "ubuntu@20.04",
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmMetadataWithContainersWithMounts(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
		Containers: map[string]charm.Container{
			"foo": {
				Resource: "ubuntu@22.04",
				Uid:      new(100),
				Gid:      new(100),
				Mounts: []charm.Mount{
					{
						Storage:  "block",
						Location: "/tmp",
					},
					{
						Storage:  "block",
						Location: "/tmp",
					},
					{
						Storage:  "block",
						Location: "/dev/nvme0n1",
					},
				},
			},
			"fred": {
				Resource: "ubuntu@20.04",
				Mounts: []charm.Mount{
					{
						Storage:  "file",
						Location: "/var/log",
					},
				},
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expected,
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expected.Provides = jujuInfoRelation()

	got, err := st.GetCharmMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestGetCharmManifest(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	var expected charm.Manifest
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var err error
		if expected, err = insertCharmManifest(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO charm_manifest_base (
    charm_uuid,
    array_index,
    nested_array_index,
    os_id,
    track,
    risk,
    branch,
    architecture_id
) VALUES
    (?, 0, 1, 0, '', 'stable', '', 1),
    (?, 1, 0, 0, '', 'edge', 'foo', 0),
    (?, 0, 0, 0, '', 'stable', '', 0),
    (?, 2, 0, 0, '4.0', 'beta', 'baz', 2);`,
			uuid, uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	manifest, err := st.GetCharmManifest(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)

	assertCharmManifest(c, manifest, func() charm.Manifest {
		expected.Bases = []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Risk: charm.RiskStable,
				},
				Architectures: []string{"amd64", "arm64"},
			},
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Risk:   charm.RiskEdge,
					Branch: "foo",
				},
				Architectures: []string{"amd64"},
			},
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Track:  "4.0",
					Risk:   charm.RiskBeta,
					Branch: "baz",
				},
				Architectures: []string{"ppc64el"},
			},
		}
		return expected
	})
}

func (s *charmStateSuite) TestAddCharmThenGetCharmManifest(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Manifest{
		Bases: []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Risk: charm.RiskStable,
				},
				Architectures: []string{"amd64", "arm64"},
			},
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Risk:   charm.RiskEdge,
					Branch: "foo",
				},
				Architectures: []string{"amd64"},
			},
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Track:  "4.0",
					Risk:   charm.RiskBeta,
					Branch: "baz",
				},
				Architectures: []string{"ppc64el"},
			},
		},
	}

	expectedMetadata := charm.Metadata{
		Name: "ubuntu",
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata:      expectedMetadata,
		Manifest:      expected,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	// Add the implicit juju-info relation inserted with the charm.
	expectedMetadata.Provides = jujuInfoRelation()

	got, err := st.GetCharmManifest(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestGetCharmManifestCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmManifest(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmConfig(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err := tx.ExecContext(ctx, `
INSERT INTO charm_config (
    charm_uuid,
	"key",
    type_id,
    default_value,
    description
) VALUES
    (?, 'foo', 0, 'string', 'this is a string'),
    (?, 'bar', 1, '42', 'this is an int'),
	(?, 'baz', 3, 'true', 'this is a bool'),
	(?, 'alpha', 2, '3.42', 'this is a float'),
	(?, 'beta', 2, '3', 'this is also a float'),
	(?, 'shh', 4, 'secret', 'this is a secret');`,
			uuid, uuid, uuid, uuid, uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	config, err := st.GetCharmConfig(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(config, tc.DeepEquals, charm.Config{
		Options: map[string]charm.Option{
			"foo": {
				Type:        charm.OptionString,
				Default:     "string",
				Description: "this is a string",
			},
			"bar": {
				Type:        charm.OptionInt,
				Default:     42,
				Description: "this is an int",
			},
			"baz": {
				Type:        charm.OptionBool,
				Default:     true,
				Description: "this is a bool",
			},
			"alpha": {
				Type:        charm.OptionFloat,
				Default:     3.42,
				Description: "this is a float",
			},
			"beta": {
				Type:        charm.OptionFloat,
				Default:     float64(3),
				Description: "this is also a float",
			},
			"shh": {
				Type:        charm.OptionSecret,
				Default:     "secret",
				Description: "this is a secret",
			},
		},
	})
}

func (s *charmStateSuite) TestAddCharmThenGetCharmConfig(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Config{
		Options: map[string]charm.Option{
			"foo": {
				Type:        charm.OptionString,
				Default:     "string",
				Description: "this is a string",
			},
			"bar": {
				Type:        charm.OptionInt,
				Default:     42,
				Description: "this is an int",
			},
			"baz": {
				Type:        charm.OptionBool,
				Default:     true,
				Description: "this is a bool",
			},
			"alpha": {
				Type:        charm.OptionFloat,
				Default:     3.42,
				Description: "this is a float",
			},
			"beta": {
				Type:        charm.OptionFloat,
				Default:     float64(3),
				Description: "this is also a float",
			},
			"shh": {
				Type:        charm.OptionSecret,
				Default:     "secret",
				Description: "this is a secret",
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Config:        expected,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	got, err := st.GetCharmConfig(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestGetCharmConfigCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmConfig(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmConfigEmpty(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	config, err := st.GetCharmConfig(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(config, tc.DeepEquals, charm.Config{
		Options: map[string]charm.Option(nil),
	})
}

func (s *charmStateSuite) TestGetCharmActions(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}

		_, err := tx.ExecContext(ctx, `
INSERT INTO charm_action (
    charm_uuid,
	"key",
    description,
    parallel,
    execution_group,
	params
) VALUES
    (?, 'foo', 'description1', true, 'group1', '{}'),
    (?, 'bar', 'description2', false, 'group2', null);`,
			uuid, uuid)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	config, err := st.GetCharmActions(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(config, tc.DeepEquals, charm.Actions{
		Actions: map[string]charm.Action{
			"foo": {
				Description:    "description1",
				Parallel:       true,
				ExecutionGroup: "group1",
				Params:         []byte("{}"),
			},
			"bar": {
				Description:    "description2",
				Parallel:       false,
				ExecutionGroup: "group2",
			},
		},
	})
}

func (s *charmStateSuite) TestAddCharmThenGetCharmActions(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expected := charm.Actions{
		Actions: map[string]charm.Action{
			"foo": {
				Description:    "description1",
				Parallel:       true,
				ExecutionGroup: "group1",
				Params:         []byte("{}"),
			},
			"bar": {
				Description:    "description2",
				Parallel:       false,
				ExecutionGroup: "group2",
				Params:         make([]byte, 0),
			},
		},
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Actions:       expected,
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	got, err := st.GetCharmActions(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestGetCharmActionsCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmActions(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmActionsEmpty(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	config, err := st.GetCharmActions(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(config, tc.DeepEquals, charm.Actions{
		Actions: map[string]charm.Action(nil),
	})
}

// TestCreateApplicationThenGetCharmActionsBeforeDownloadResolved
// verifies that actions are available immediately after an application is
// created (deployed), without needing the async charm download to be
// resolved.
func (s *charmStateSuite) TestCreateApplicationThenGetCharmActionsBeforeDownloadResolved(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	expectedActions := charm.Actions{
		Actions: map[string]charm.Action{
			"backup": {
				Description:    "Take a backup of the database.",
				Parallel:       false,
				ExecutionGroup: "default",
				Params:         []byte(`{}`),
			},
			"restart": {
				Description:    "Restart the service.",
				Parallel:       true,
				ExecutionGroup: "restart-group",
			},
		},
	}

	platform := deployment.Platform{
		Channel:      "22.04/stable",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track: "track",
		Risk:  "stable",
	}

	// Create the application with actions in the charm. This simulates a
	// deploy where the charmhub essential metadata includes actions-yaml.
	appUUID, _, err := st.CreateIAASApplication(c.Context(), "test-app", application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: "test-app",
				},
				Manifest:      s.minimalManifest(c),
				Actions:       expectedActions,
				ReferenceName: "test-app",
				Source:        charm.CharmHubSource,
				Revision:      42,
				Hash:          "hash",
			},
			CharmDownloadInfo: &charm.DownloadInfo{
				Provenance:         charm.ProvenanceDownload,
				CharmhubIdentifier: "ident",
				DownloadURL:        "https://example.com",
				DownloadSize:       42,
			},
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	// Verify the charm is NOT yet available (download not resolved).
	charmID, err := st.GetCharmIDByApplicationName(c.Context(), "test-app")
	c.Assert(err, tc.ErrorIsNil)
	available, err := st.IsCharmAvailable(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(available, tc.IsFalse)

	// Despite the charm not being downloaded yet, the actions should be
	// available because they were stored at deploy time from the essential
	// metadata.
	got, err := st.GetCharmActions(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, expectedActions)

	// Sanity check: the application UUID is valid.
	c.Check(appUUID, tc.NotNil)
}

func (s *charmStateSuite) TestAddCharmThenGetCharmArchivePath(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	got, err := st.GetCharmArchivePath(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, "archive")
}

func (s *charmStateSuite) TestAddCharmWithDuplicatedEndpointNames(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Provides: map[string]charm.Relation{
				"foo": {
					Name:  "foo",
					Role:  charm.RoleProvider,
					Scope: charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"foo": {
					Name:  "foo",
					Role:  charm.RoleProvider,
					Scope: charm.ScopeGlobal,
				},
			},
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)

	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationNameConflict)
}

func (s *charmStateSuite) TestGetCharmArchivePathCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmArchivePath(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmArchiveMetadata(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	got, hash, err := st.GetCharmArchiveMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, "archive")
	c.Check(hash, tc.DeepEquals, "hash")
}

func (s *charmStateSuite) TestCharmHashIsSingleRowPerCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock,
		loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return st.addCharmHash(ctx, tx, id, "hash386")
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmHashAlreadyExists)
}

func (s *charmStateSuite) TestGetCharmArchiveMetadataCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, _, err := st.GetCharmArchiveMetadata(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestListCharmLocatorsWithNoEntries(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	results, err := st.ListCharmLocators(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *charmStateSuite) TestListCharmLocators(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "ubuntu",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "ubuntu",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	results, err := st.ListCharmLocators(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.DeepEquals, []charm.CharmLocator{{
		Name:         "ubuntu",
		Source:       charm.LocalSource,
		Revision:     42,
		Architecture: architecture.AMD64,
	}})
}

func (s *charmStateSuite) TestListCharmLocatorsMultipleEntries(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	var expected []charm.CharmLocator
	for i := range 3 {
		name := fmt.Sprintf("ubuntu-%d", i)

		_, _, err := st.AddCharm(c.Context(), charm.Charm{
			Metadata: charm.Metadata{
				Name: name,
			},
			Manifest:      s.minimalManifest(c),
			Source:        charm.LocalSource,
			Revision:      42,
			ReferenceName: name,
			Hash:          "hash",
			ArchivePath:   "archive",
			Version:       "deadbeef",
		}, nil, false)
		c.Assert(err, tc.ErrorIsNil)

		expected = append(expected, charm.CharmLocator{
			Name:         name,
			Source:       charm.LocalSource,
			Revision:     42,
			Architecture: architecture.AMD64,
		})
	}

	results, err := st.ListCharmLocators(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestListCharmLocatorsByNamesNoEntries(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	results, err := st.ListCharmLocatorsByNames(c.Context(), []string{"ubuntu-0", "ubuntu-2"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *charmStateSuite) TestListCharmLocatorsByNamesMultipleEntries(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	var expected []charm.CharmLocator
	for i := range 3 {
		name := fmt.Sprintf("ubuntu-%d", i)

		_, _, err := st.AddCharm(c.Context(), charm.Charm{
			Metadata: charm.Metadata{
				Name: name,
			},
			Manifest:      s.minimalManifest(c),
			Source:        charm.LocalSource,
			Revision:      42,
			ReferenceName: name,
			Hash:          "hash",
			ArchivePath:   "archive",
			Version:       "deadbeef",
		}, nil, false)
		c.Assert(err, tc.ErrorIsNil)

		// We only want to check the first and last entries.
		if i == 1 {
			continue
		}

		expected = append(expected, charm.CharmLocator{
			Name:         name,
			Source:       charm.LocalSource,
			Revision:     42,
			Architecture: architecture.AMD64,
		})
	}

	results, err := st.ListCharmLocatorsByNames(c.Context(), []string{"ubuntu-0", "ubuntu-2", "ubuntu-4"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.DeepEquals, expected)
}

func (s *charmStateSuite) TestListCharmLocatorsByNamesInvalidEntries(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	for i := range 3 {
		name := fmt.Sprintf("ubuntu-%d", i)

		_, _, err := st.AddCharm(c.Context(), charm.Charm{
			Metadata: charm.Metadata{
				Name: name,
			},
			Manifest:      s.minimalManifest(c),
			Source:        charm.LocalSource,
			Revision:      42,
			ReferenceName: name,
			Hash:          "hash",
			ArchivePath:   "archive",
			Version:       "deadbeef",
		}, nil, false)
		c.Assert(err, tc.ErrorIsNil)
	}

	results, err := st.ListCharmLocatorsByNames(c.Context(), []string{"ubuntu-99"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *charmStateSuite) TestGetCharmDownloadInfoWithNoInfo(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, nil, false)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetCharmDownloadInfo(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsNil)
}

func (s *charmStateSuite) TestGetCharmDownloadInfoWithInfoForLocal(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "https://example.com/foo",
		DownloadSize:       42,
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.LocalSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, false)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetCharmDownloadInfo(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsNil)
}

func (s *charmStateSuite) TestGetCharmDownloadInfoWithInfoForCharmhub(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "https://example.com/foo",
		DownloadSize:       42,
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.CharmHubSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, false)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetCharmDownloadInfo(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, info)
}

func (s *charmStateSuite) TestGetAvailableCharmArchiveSHA256(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "https://example.com/foo",
		DownloadSize:       42,
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.CharmHubSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		Available:     true,
		ArchivePath:   "archive",
		Version:       "deadbeef",
	}, info, false)
	c.Assert(err, tc.ErrorIsNil)

	result, err := st.GetAvailableCharmArchiveSHA256(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, "hash")
}

func (s *charmStateSuite) TestGetAvailableCharmArchiveSHA256NotAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	info := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "https://example.com/foo",
		DownloadSize:       42,
	}

	id, _, err := st.AddCharm(c.Context(), charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",
		},
		Manifest:      s.minimalManifest(c),
		Source:        charm.CharmHubSource,
		Revision:      42,
		ReferenceName: "foo",
		Hash:          "hash",
		Version:       "deadbeef",
	}, info, false)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetAvailableCharmArchiveSHA256(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotResolved)
}

func (s *charmStateSuite) TestGetAvailableCharmArchiveSHA256NotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetAvailableCharmArchiveSHA256(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestResolveMigratingUploadedCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	_, err := st.ResolveMigratingUploadedCharm(c.Context(), charmtesting.GenCharmID(c), charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

// TestResolveMigratingUploadedCharmHashNotFound tests the contrived case where
// a migrating charm is set to available before it is resolved or the charm hash
// is inserted.
func (s *charmStateSuite) TestResolveMigratingUploadedCharmHashNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, charmID := s.createMigratingApplication(c, "foo")

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	err := st.SetCharmAvailable(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.ResolveMigratingUploadedCharm(c.Context(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmHashNotFound)
}

// TestResolveMigratingUploadedCharmAlreadyAvailable tests the contrived case
// where a migrating charm is set to available before it is resolved but after
// the charm hash is inserted.
func (s *charmStateSuite) TestResolveMigratingUploadedCharmAlreadyAvailable(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, charmID := s.createMigratingApplication(c, "foo")

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO charm_hash (charm_uuid, hash) VALUES (?, ?)`, charmID.String(), "hash")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = st.SetCharmAvailable(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.ResolveMigratingUploadedCharm(c.Context(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmAlreadyAvailable)
}

func (s *charmStateSuite) TestResolveMigratingUploaded(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, charmID := s.createMigratingApplication(c, "foo")

	objectStoreUUID := s.createObjectStoreBlob(c, "archive")

	info := &charm.DownloadInfo{
		Provenance: charm.ProvenanceLegacyMigration,
	}

	locator, err := st.ResolveMigratingUploadedCharm(c.Context(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
		ArchivePath:     "archive",
		Hash:            "hash",
		DownloadInfo:    info,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "foo",
		Source:       charm.CharmHubSource,
		Revision:     42,
		Architecture: architecture.AMD64,
	})

	available, err := st.IsCharmAvailable(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(available, tc.Equals, true)

	hash, err := st.GetAvailableCharmArchiveSHA256(c.Context(), charmID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hash, tc.Equals, "hash")
}

func (s *charmStateSuite) TestResolveMigratingUploadedPreservesCharmhubIdentifier(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	appID := tc.Must(c, coreapplication.NewUUID)
	err := st.InsertMigratingApplication(c.Context(), "foo", application.InsertApplicationArgs{
		ApplicationUUID: appID.String(),
		CharmDownloadInfo: &charm.DownloadInfo{
			Provenance:         charm.ProvenanceLegacyMigration,
			CharmhubIdentifier: "charmhub-id-123",
		},
		Platform: deployment.Platform{
			Channel:      "24.04",
			OSType:       deployment.Ubuntu,
			Architecture: architecture.AMD64,
		},
		Channel: &deployment.Channel{
			Track: "latest",
			Risk:  "stable",
		},
		Charm: charm.Charm{
			Metadata:      s.minimalMetadata(c, "foo"),
			Manifest:      s.minimalManifest(c),
			Source:        charm.CharmHubSource,
			ReferenceName: "foo",
			Revision:      42,
			Architecture:  architecture.AMD64,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	charmID, err := st.GetCharmIDByApplicationName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)

	objectStoreUUID := s.createObjectStoreBlob(c, "archive")

	_, err = st.ResolveMigratingUploadedCharm(c.Context(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
		ArchivePath:     "archive",
		Hash:            "recalculated-sha256",
		DownloadInfo: &charm.DownloadInfo{
			Provenance: charm.ProvenanceLegacyMigration,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	origin, err := st.GetApplicationCharmOrigin(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(origin.CharmhubIdentifier, tc.Equals, "charmhub-id-123")
	c.Check(origin.Hash, tc.Equals, "recalculated-sha256")
}

func (s *charmStateSuite) TestGetLatestPendingCharmhubCharmNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	_, err := st.GetLatestPendingCharmhubCharm(c.Context(), "foo", architecture.AMD64)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetLatestPendingCharmhubCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedLocator := charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     42,
		Source:       charm.CharmHubSource,
		Architecture: architecture.AMD64,
	}
	latest, err := st.GetLatestPendingCharmhubCharm(c.Context(), "ubuntu", architecture.AMD64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(latest, tc.DeepEquals, expectedLocator)
}

func (s *charmStateSuite) TestGetLatestPendingCharmhubCharmForAnotherArch(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetLatestPendingCharmhubCharm(c.Context(), "ubuntu", architecture.ARM64)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetLatestPendingCharmhubCharmWithMultipleCharms(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Revision doesn't matter here, we only care about the latest insertion
	// time.

	id0 := charmtesting.GenCharmID(c)
	uuid0 := id0.String()

	id1 := charmtesting.GenCharmID(c)
	uuid1 := id1.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmStateWithRevision(ctx, c, tx, uuid0, 2); err != nil {
			return errors.Capture(err)
		}
		if err := insertCharmStateWithRevision(ctx, c, tx, uuid1, 1); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedLocator := charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     1,
		Source:       charm.CharmHubSource,
		Architecture: architecture.AMD64,
	}
	latest, err := st.GetLatestPendingCharmhubCharm(c.Context(), "ubuntu", architecture.AMD64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(latest, tc.DeepEquals, expectedLocator)
}

func (s *charmStateSuite) TestGetLatestPendingCharmhubCharmWithAssignedApplication(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	// Ensure it's not already assigned to an application.

	appUUID := utils.MustNewUUID().String()

	id0 := charmtesting.GenCharmID(c)
	uuid0 := id0.String()

	id1 := charmtesting.GenCharmID(c)
	uuid1 := id1.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmStateWithRevision(ctx, c, tx, uuid0, 2); err != nil {
			return errors.Capture(err)
		}

		if err := insertCharmStateWithRevision(ctx, c, tx, uuid1, 1); err != nil {
			return errors.Capture(err)
		}

		if err := insertMinimalApplication(ctx, c, tx, appUUID, uuid1); err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedLocator := charm.CharmLocator{
		Name:         "ubuntu",
		Revision:     2,
		Source:       charm.CharmHubSource,
		Architecture: architecture.AMD64,
	}
	latest, err := st.GetLatestPendingCharmhubCharm(c.Context(), "ubuntu", architecture.AMD64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(latest, tc.DeepEquals, expectedLocator)
}

func (s *charmStateSuite) TestGetCharmLocatorForLatestPendingCharmhubCharm(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	latestLocator, err := st.GetLatestPendingCharmhubCharm(c.Context(), "ubuntu", architecture.AMD64)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(latestLocator, tc.DeepEquals, charm.CharmLocator{
		Name:         "ubuntu",
		Source:       charm.CharmHubSource,
		Revision:     42,
		Architecture: architecture.AMD64,
	})

}

func (s *charmStateSuite) TestGetCharmLocatorByIDNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)

	_, err := st.GetCharmLocatorByCharmID(c.Context(), id)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmStateSuite) TestGetCharmLocatorByID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	id := charmtesting.GenCharmID(c)
	uuid := id.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := insertCharmState(ctx, c, tx, uuid); err != nil {
			return errors.Capture(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	locator, err := st.GetCharmLocatorByCharmID(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "ubuntu",
		Source:       charm.CharmHubSource,
		Revision:     42,
		Architecture: architecture.AMD64,
	})
}

func (s *charmStateSuite) TestGetCharmIDByApplicationIDNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	err := s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		_, err := st.getCharmIDByApplicationUUID(c.Context(), tx, tc.Must(c, coreapplication.NewUUID).String())
		return err
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *charmStateSuite) TestGetCharmIDByApplicationID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	uuid := s.createIAASApplication(c, "foo", life.Alive)

	charmUUID, err := st.GetCharmIDByApplicationName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)

	var result string
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		result, err = st.getCharmIDByApplicationUUID(c.Context(), tx, uuid.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.Equals, charmUUID.String())
}

func insertCharmState(ctx context.Context, c *tc.C, tx *sql.Tx, uuid string) error {
	return insertCharmStateWithRevision(ctx, c, tx, uuid, 42)
}

func insertCharmStateWithRevision(ctx context.Context, c *tc.C, tx *sql.Tx, uuid string, revision int) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO charm (uuid, archive_path, available, reference_name, revision, version, architecture_id) 
VALUES (?, 'archive', false, 'ubuntu', ?, 'deadbeef', 0)
`, uuid, revision)
	if err != nil {
		return errors.Capture(err)
	}

	_, err = tx.ExecContext(ctx, `
INSERT INTO charm_metadata (charm_uuid, name, description, summary, subordinate, min_juju_version, run_as_id, assumes)
VALUES (?, 'ubuntu', 'description', 'summary', true, '4.0.0', 1, 'null')`, uuid)
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func insertCharmMetadata(ctx context.Context, c *tc.C, tx *sql.Tx, uuid string) (charm.Metadata, error) {
	if err := insertCharmState(ctx, c, tx, uuid); err != nil {
		return charm.Metadata{}, errors.Capture(err)
	}

	return charm.Metadata{
		Name:           "ubuntu",
		Summary:        "summary",
		Description:    "description",
		Subordinate:    true,
		RunAs:          charm.RunAsRoot,
		MinJujuVersion: semversion.MustParse("4.0.0"),
		Assumes:        []byte("null"),
	}, nil
}

func insertCharmManifest(ctx context.Context, c *tc.C, tx *sql.Tx, uuid string) (charm.Manifest, error) {
	if err := insertCharmState(ctx, c, tx, uuid); err != nil {
		return charm.Manifest{}, errors.Capture(err)
	}

	return charm.Manifest{}, nil
}

func insertMinimalApplication(ctx context.Context, c *tc.C, tx *sql.Tx, uuid, charm_uuid string) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO application (uuid, charm_uuid, name, life_id, space_uuid)
VALUES (?, ?, 'ubuntu', 0, ?);
`, uuid, charm_uuid, network.AlphaSpaceId)
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func assertCharmMetadata(c *tc.C, metadata charm.Metadata, expected func() charm.Metadata) {
	c.Check(metadata, tc.DeepEquals, expected())
}

func assertCharmManifest(c *tc.C, manifest charm.Manifest, expected func() charm.Manifest) {
	c.Check(manifest, tc.DeepEquals, expected())
}

func jujuInfoRelation() map[string]charm.Relation {
	return map[string]charm.Relation{
		corerelation.JujuInfo: {
			Name:      corerelation.JujuInfo,
			Role:      charm.RoleProvider,
			Interface: corerelation.JujuInfo,
			Scope:     charm.ScopeGlobal},
	}
}

type charmStateIsImportingSuite struct {
	schematesting.ControllerModelSuite

	modelUUID   model.UUID
	modelRunner coredatabase.TxnRunner
}

func TestCharmStateIsImportingSuite(t *testing.T) {
	tc.Run(t, &charmStateIsImportingSuite{})
}

func (s *charmStateIsImportingSuite) SetUpTest(c *tc.C) {
	s.ControllerModelSuite.SetUpTest(c)
	s.modelUUID = tc.Must0(c, model.NewUUID)
	s.modelRunner = s.ModelTxnRunner(c, s.modelUUID.String())
}

func (s *charmStateIsImportingSuite) TestIsImportingModelNotImporting(c *tc.C) {
	// Populate the model table in the model database
	err := s.modelRunner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type) 
VALUES (?, ?, 'test-model', 'admin', 'iaas', 'test-cloud', 'ec2')
		`, s.modelUUID, "controller-uuid")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	factory := func(context.Context) (coredatabase.TxnRunner, error) {
		return s.modelRunner, nil
	}
	st := NewState(factory, s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	isImporting, err := st.IsImportingModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isImporting, tc.Equals, false)
}

func (s *charmStateIsImportingSuite) TestIsImportingModelImporting(c *tc.C) {
	// Populate the model table in the model database
	err := s.modelRunner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type) 
VALUES (?, ?, 'test-model', 'admin', 'iaas', 'test-cloud', 'ec2')
		`, s.modelUUID, "controller-uuid")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Insert a migration record in the model_migrating table
	err = s.modelRunner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migrating (uuid, model_uuid) VALUES (?, ?)
		`, utils.MustNewUUID().String(), s.modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	factory := func(context.Context) (coredatabase.TxnRunner, error) {
		return s.modelRunner, nil
	}
	st := NewState(factory, s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	isImporting, err := st.IsImportingModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isImporting, tc.Equals, true)
}

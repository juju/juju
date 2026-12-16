// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/juju/clock"
	"github.com/juju/tc"

	coreobjectstore "github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/domain/life"
	domainobjectstore "github.com/juju/juju/domain/objectstore"
	objectstoreerrors "github.com/juju/juju/domain/objectstore/errors"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/internal/errors"
)

type stateSuite struct {
	schematesting.ControllerSuite
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

func (s *stateSuite) TestGetMetadataNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	_, err := st.GetMetadata(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
}

func (s *stateSuite) TestGetMetadataFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid, metadata)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.GetMetadata(c.Context(), metadata.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata)
}

func (s *stateSuite) TestGetMetadataBySHA256Found(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "41af286dc0b172ed2f1ca934fd2278de4a1192302ffa07087cea2682e7d372e3",
		SHA384: "sha384-1",
		Path:   "blah-foo",
		Size:   666,
	}

	metadata2 := coreobjectstore.Metadata{
		SHA256: "b867951a18e694f3415cbef36be5a05de2d43f795f87c87756749e7bb6545b11",
		SHA384: "sha384-2",
		Path:   "blah-foo-2",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.GetMetadataBySHA256(c.Context(), "41af286dc0b172ed2f1ca934fd2278de4a1192302ffa07087cea2682e7d372e3")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata1)

	received, err = st.GetMetadataBySHA256(c.Context(), "b867951a18e694f3415cbef36be5a05de2d43f795f87c87756749e7bb6545b11")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata2)
}

func (s *stateSuite) TestGetMetadataBySHA256NotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	_, err := st.GetMetadataBySHA256(c.Context(), "deadbeef")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
}

func (s *stateSuite) TestGetMetadataBySHA256PrefixFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "41af286dc0b172ed2f1ca934fd2278de4a1192302ffa07087cea2682e7d372e3",
		SHA384: "sha384-1",
		Path:   "blah-foo",
		Size:   666,
	}

	metadata2 := coreobjectstore.Metadata{
		SHA256: "b867951a18e694f3415cbef36be5a05de2d43f795f87c87756749e7bb6545b11",
		SHA384: "sha384-2",
		Path:   "blah-foo-2",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.GetMetadataBySHA256Prefix(c.Context(), "41af286")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata1)

	received, err = st.GetMetadataBySHA256Prefix(c.Context(), "b867951")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata2)

	received, err = st.GetMetadataBySHA256Prefix(c.Context(), "b867951a18e")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata2)
}

func (s *stateSuite) TestGetMetadataBySHA256PrefixNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	_, err := st.GetMetadataBySHA256Prefix(c.Context(), "deadbeef")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
}

func (s *stateSuite) TestListMetadataFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid, metadata)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.ListMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, []coreobjectstore.Metadata{metadata})
}

func (s *stateSuite) TestPutMetadata(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	uuid, err := st.PutMetadata(c.Context(), uuid, metadata)
	c.Assert(err, tc.ErrorIsNil)

	var received coreobjectstore.Metadata
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT path, size, sha_256, sha_384 FROM v_object_store_metadata WHERE uuid = $1`, uuid)
		return row.Scan(&received.Path, &received.Size, &received.SHA256, &received.SHA384)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata)
}

func (s *stateSuite) TestPutMetadataConflict(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUID does not matter in this test, because we are testing the conflict of
	// the hash and size, which is independent of the UUID.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata)
	c.Assert(err, tc.Not(tc.ErrorIsNil))
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrHashAndSizeAlreadyExists)
}

func (s *stateSuite) TestPutMetadataConflictDifferentHash(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUID does not matter in this test, because we are testing the conflict of
	// the hash and size, which is independent of the UUID.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256-a",
		SHA384: "sha384-a",
		Path:   "blah-foo",
		Size:   666,
	}

	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256-b",
		SHA384: "sha384-b",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.Not(tc.ErrorIsNil))
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrPathAlreadyExistsDifferentHash)

	// The rejected put is rolled back, leaving the original metadata.
	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)

	got, err := st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata1)
}

func (s *stateSuite) TestPutMetadataWithSameHashesAndSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUID does not matter in this test, because we are testing the conflict of
	// the hash and size, which is independent of the UUID.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	}

	rUUID1, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rUUID1, tc.Equals, uuid1)

	// The second put reuses the existing metadata, so only the path is added.
	rUUID2, err := st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rUUID2, tc.Equals, uuid1)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 2)

	got, err := st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata1)

	got, err = st.GetMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata2)
}

func (s *stateSuite) TestPutMetadataWithSameSHA256AndSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUID does not matter in this test, because we are testing the conflict of
	// the hash and size, which is independent of the UUID.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "foo",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "bar",
		Path:   "blah-foo-2",
		Size:   666,
	}

	rUUID1, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	rUUID2, err := st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(rUUID1, tc.Equals, uuid1)
	c.Check(rUUID2, tc.Equals, rUUID1)

	// The existing metadata is reused unchanged, so the new path reports the
	// original sha384 rather than the one supplied with the second put.
	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 2)

	got, err := st.GetMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "foo",
		Path:   "blah-foo-2",
		Size:   666,
	})
}

func (s *stateSuite) TestPutMetadataWithSameSHA384AndSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUID does not matter in this test, because we are testing the conflict of
	// the hash and size, which is independent of the UUID.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "foo",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "bar",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	}

	rUUID1, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	rUUID2, err := st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(rUUID1, tc.Equals, uuid1)
	c.Check(rUUID2, tc.Equals, rUUID1)

	// The existing metadata is reused unchanged, so the new path reports the
	// original sha256 rather than the one supplied with the second put.
	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 2)

	got, err := st.GetMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, coreobjectstore.Metadata{
		SHA256: "foo",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	})
}

func (s *stateSuite) TestPutMetadataWithSameHashDifferentSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// Test if the hash is the same but the size is different. The root
	// cause of this, is if the hash is the same, but the size is different.
	// There is a broken hash function somewhere.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   42,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrHashAndSizeAlreadyExists)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithSameSHA256DifferentSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// A matching hash with a different size is a broken hash function
	// somewhere, even if the other hash differs.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "foo",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "bar",
		Path:   "blah-foo-2",
		Size:   42,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrHashAndSizeAlreadyExists)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithSameSHA384DifferentSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// A matching hash with a different size is a broken hash function
	// somewhere, even if the other hash differs.

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "foo",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "bar",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   42,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrHashAndSizeAlreadyExists)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithSameUUIDDifferentHashes(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// UUIDs are generated fresh by callers, so a reused UUID with different
	// hashes is a caller bug. It must not replace or alias the existing
	// metadata, and it must not be reported as an existing hash.

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256-1",
		SHA384: "sha384-1",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256-2",
		SHA384: "sha384-2",
		Path:   "blah-foo-2",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid, metadata2)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrMetadataUUIDAlreadyExists)
	c.Check(err, tc.Not(tc.ErrorIs), objectstoreerrors.ErrHashAndSizeAlreadyExists)

	got, err := st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata1)

	_, err = st.GetMetadata(c.Context(), metadata2.Path)
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithSameUUIDDifferentSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)
	uuid := tc.Must(c, coreobjectstore.NewUUID).String()
	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "original",
		Size:   666,
	}
	_, err := st.PutMetadata(c.Context(), uuid, metadata)
	c.Assert(err, tc.ErrorIsNil)

	// A size-only UUID conflict is a caller bug, not deduplication.
	conflicting := metadata
	conflicting.Path = "rejected"
	conflicting.Size = 42
	_, err = st.PutMetadata(c.Context(), uuid, conflicting)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrMetadataUUIDAlreadyExists)
	c.Check(err, tc.Not(tc.ErrorIs), objectstoreerrors.ErrHashAndSizeAlreadyExists)

	got, err := st.GetMetadata(c.Context(), metadata.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata)
	_, err = st.GetMetadata(c.Context(), conflicting.Path)
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithSameUUIDSameHashes(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// A reused UUID with the hashes and size already stored is deduplicated
	// to the existing metadata, and the new path is added to it.

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	}

	rUUID1, err := st.PutMetadata(c.Context(), uuid, metadata1)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rUUID1, tc.Equals, uuid)

	rUUID2, err := st.PutMetadata(c.Context(), uuid, metadata2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rUUID2, tc.Equals, uuid)

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 2)

	got, err := st.GetMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata2)

	// Repeating an existing path is still a conflict.
	_, err = st.PutMetadata(c.Context(), uuid, metadata2)
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrHashAndSizeAlreadyExists)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 2)
}

func (s *stateSuite) TestPutMetadataWithControllerIDHintSameUUIDDifferentHashes(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// The conflict is detected before the placement hint is recorded, so the
	// hint for the rejected put must not be stored against the existing
	// metadata.

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256-1",
		SHA384: "sha384-1",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256-2",
		SHA384: "sha384-2",
		Path:   "blah-foo-2",
		Size:   666,
	}

	_, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata1, "1")
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata2, "2")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrMetadataUUIDAlreadyExists)
	c.Check(err, tc.Not(tc.ErrorIs), objectstoreerrors.ErrHashAndSizeAlreadyExists)

	got, err := st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata1)

	_, err = st.GetMetadata(c.Context(), metadata2.Path)
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)

	hints, err := st.GetControllerIDHints(c.Context(), metadata1.SHA384)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hints, tc.DeepEquals, []string{"1"})

	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataWithControllerIDHintSameUUIDDifferentSize(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)
	uuid := tc.Must(c, coreobjectstore.NewUUID).String()
	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "original",
		Size:   666,
	}
	_, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata, "1")
	c.Assert(err, tc.ErrorIsNil)

	// A size-only UUID conflict must not record the rejected placement hint.
	conflicting := metadata
	conflicting.Path = "rejected"
	conflicting.Size = 42
	_, err = st.PutMetadataWithControllerIDHint(c.Context(), uuid, conflicting, "2")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrMetadataUUIDAlreadyExists)
	c.Check(err, tc.Not(tc.ErrorIs), objectstoreerrors.ErrHashAndSizeAlreadyExists)

	got, err := st.GetMetadata(c.Context(), metadata.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, metadata)
	_, err = st.GetMetadata(c.Context(), conflicting.Path)
	c.Check(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
	hints, err := st.GetControllerIDHints(c.Context(), metadata.SHA384)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hints, tc.DeepEquals, []string{"1"})
	c.Check(s.countRows(c, "object_store_metadata"), tc.Equals, 1)
	c.Check(s.countRows(c, "object_store_metadata_path"), tc.Equals, 1)
}

func (s *stateSuite) TestPutMetadataMultipleTimes(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// Ensure that we can add the same metadata multiple times.
	metadatas := make([]coreobjectstore.Metadata, 10)

	for i := range 10 {
		uuid := tc.Must(c, coreobjectstore.NewUUID).String()

		metadatas[i] = coreobjectstore.Metadata{
			SHA256: fmt.Sprintf("hash-256-%d", i),
			SHA384: fmt.Sprintf("hash-384-%d", i),
			Path:   fmt.Sprintf("blah-foo-%d", i),
			Size:   666,
		}

		_, err := st.PutMetadata(c.Context(), uuid, metadatas[i])
		c.Assert(err, tc.ErrorIsNil)
	}

	for i := range 10 {
		metadata, err := st.GetMetadata(c.Context(), fmt.Sprintf("blah-foo-%d", i))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(metadata, tc.DeepEquals, metadatas[i])
	}
}

func (s *stateSuite) TestPutMetadataWithControllerIDHint(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	uuid, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata, "1")
	c.Assert(err, tc.ErrorIsNil)

	var nodeID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT node_id FROM object_store_placement WHERE uuid = $1`, uuid)
		return row.Scan(&nodeID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nodeID, tc.Equals, "1")
}

func (s *stateSuite) TestPutMetadataWithControllerIDHintMultipleTimes(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// Ensure that we can add the same metadata multiple times.
	metadatas := make([]coreobjectstore.Metadata, 10)

	for i := range 10 {
		uuid := tc.Must(c, coreobjectstore.NewUUID).String()

		metadatas[i] = coreobjectstore.Metadata{
			SHA256: fmt.Sprintf("hash-256-%d", i),
			SHA384: fmt.Sprintf("hash-384-%d", i),
			Path:   fmt.Sprintf("blah-foo-%d", i),
			Size:   666,
		}

		_, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadatas[i], "1")
		c.Assert(err, tc.ErrorIsNil)
	}

	for i := range 10 {
		metadata, err := st.GetMetadata(c.Context(), fmt.Sprintf("blah-foo-%d", i))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(metadata, tc.DeepEquals, metadatas[i])
	}
}

func (s *stateSuite) TestAddControllerIDHint(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata, "1")
	c.Assert(err, tc.ErrorIsNil)

	err = st.AddControllerIDHint(c.Context(), "sha384", "2")
	c.Assert(err, tc.ErrorIsNil)

	var nodes []string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		nodes = nil

		rows, err := tx.QueryContext(ctx, `
SELECT p.node_id
FROM object_store_placement AS p
JOIN object_store_metadata AS m ON p.uuid = m.uuid
WHERE m.sha_384 = $1`, "sha384")
		if err != nil {
			return errors.Errorf("querying placement hints: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var nodeID string
			if err := rows.Scan(&nodeID); err != nil {
				return errors.Errorf("scanning placement hint: %w", err)
			}
			nodes = append(nodes, nodeID)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nodes, tc.SameContents, []string{"1", "2"})
}

func (s *stateSuite) TestAddControllerIDHintNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := st.AddControllerIDHint(c.Context(), "non-existent-sha384", "1")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
}

func (s *stateSuite) TestGetControllerIDHints(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo",
		Size:   666,
	}

	_, err := st.PutMetadataWithControllerIDHint(c.Context(), uuid, metadata, "1")
	c.Assert(err, tc.ErrorIsNil)

	err = st.AddControllerIDHint(c.Context(), "sha384", "2")
	c.Assert(err, tc.ErrorIsNil)

	hints, err := st.GetControllerIDHints(c.Context(), "sha384")
	c.Assert(err, tc.ErrorIsNil)

	c.Check(hints, tc.SameContents, []string{"1", "2"})
}

func (s *stateSuite) TestGetControllerIDHintsNoHints(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	hints, err := st.GetControllerIDHints(c.Context(), "sha384")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hints, tc.HasLen, 0)
}

func (s *stateSuite) TestRemoveMetadataNotExists(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := st.RemoveMetadata(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
}

func (s *stateSuite) TestRemoveMetadataDoesNotRemoveMetadataIfReferenced(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	err = st.RemoveMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata1)
}

func (s *stateSuite) TestRemoveMetadataCleansUpEverything(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid3 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata1 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}
	metadata2 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-2",
		Size:   666,
	}

	// Add both metadata.
	_, err := st.PutMetadata(c.Context(), uuid1, metadata1)
	c.Assert(err, tc.ErrorIsNil)
	_, err = st.PutMetadata(c.Context(), uuid2, metadata2)
	c.Assert(err, tc.ErrorIsNil)

	// Remove both metadata.
	err = st.RemoveMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIsNil)
	err = st.RemoveMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIsNil)

	// Ensure that both metadata have been removed.
	_, err = st.GetMetadata(c.Context(), metadata1.Path)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)
	_, err = st.GetMetadata(c.Context(), metadata2.Path)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrNotFound)

	// Add a new metadata with the same hash and size.
	metadata3 := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-3",
		Size:   666,
	}
	_, err = st.PutMetadata(c.Context(), uuid3, metadata3)
	c.Assert(err, tc.ErrorIsNil)

	// We guarantee that the metadata has been added is unique, because
	// the UUID would be UUID from metadata1 if the metadata has not been
	// removed.
	received, err := st.GetMetadata(c.Context(), metadata3.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata3)
}

func (s *stateSuite) TestRemoveMetadataThenAddAgain(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()
	uuid2 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata)
	c.Assert(err, tc.ErrorIsNil)

	err = st.RemoveMetadata(c.Context(), metadata.Path)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.PutMetadata(c.Context(), uuid2, metadata)
	c.Assert(err, tc.ErrorIsNil)

	received, err := st.GetMetadata(c.Context(), metadata.Path)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(received, tc.DeepEquals, metadata)
}

func (s *stateSuite) TestListMetadata(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	uuid1 := tc.Must(c, coreobjectstore.NewUUID).String()

	metadata := coreobjectstore.Metadata{
		SHA256: "sha256",
		SHA384: "sha384",
		Path:   "blah-foo-1",
		Size:   666,
	}

	_, err := st.PutMetadata(c.Context(), uuid1, metadata)
	c.Assert(err, tc.ErrorIsNil)

	metadatas, err := st.ListMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(metadatas, tc.HasLen, 1)

	c.Check(metadatas[0], tc.DeepEquals, metadata)
}

func (s *stateSuite) TestListMetadataNoRows(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	metadatas, err := st.ListMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(metadatas, tc.HasLen, 0)
}

func (s *stateSuite) TestGetActiveDrainingInfo(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	_, err := st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrDrainingPhaseNotFound)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// TransitionBackendToS3 now atomically inserts drain info.
	err = st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Phase, tc.Equals, string(coreobjectstore.PhaseDraining))
	c.Check(info.UUID, tc.Equals, "drain-uuid")
	c.Check(info.ActiveBackendUUID, tc.Equals, backendUUID)

	var fromBackendUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT uuid FROM object_store_backend
WHERE life_id = 1`)
		return row.Scan(&fromBackendUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(info.FromBackendUUID, tc.NotNil)
	c.Check(*info.FromBackendUUID, tc.Equals, fromBackendUUID)
}

func (s *stateSuite) TestTransitionDrainingPhase(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// TransitionBackendToS3 atomically starts draining.
	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Phase, tc.Equals, string(coreobjectstore.PhaseDraining))

	// Transition from Draining → Completed.
	err = st.TransitionDrainingPhase(c.Context(), "drain-uuid", coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrDrainingPhaseNotFound)
}

func (s *stateSuite) TestTransitionDrainingPhaseToError(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// TransitionBackendToS3 atomically starts draining.
	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Transition from Draining → Error.
	err = st.TransitionDrainingPhase(c.Context(), "drain-uuid", coreobjectstore.PhaseError)
	c.Assert(err, tc.ErrorIsNil)

	// Error is terminal and is therefore no longer considered active.
	_, err = st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrDrainingPhaseNotFound)
}

func (s *stateSuite) TestHasDyingObjectStoreBackendTracksDrainOutcome(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	dying, err := st.HasDyingObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dying, tc.IsFalse)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err = st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)
	dying, err = st.HasDyingObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dying, tc.IsTrue)

	err = st.TransitionDrainingPhase(c.Context(), "drain-uuid", coreobjectstore.PhaseError)
	c.Assert(err, tc.ErrorIsNil)

	// A new state instance still sees the source backend left dying by the
	// failed drain.
	restarted := NewState(s.TxnRunnerFactory(), clock.WallClock)
	dying, err = restarted.HasDyingObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dying, tc.IsTrue)

	// A later successful drain marks the source backend dead.
	err = restarted.TransitionDrainingPhase(c.Context(), "drain-uuid-2", coreobjectstore.PhaseDraining)
	c.Assert(err, tc.ErrorIsNil)
	err = restarted.TransitionDrainingPhase(c.Context(), "drain-uuid-2", coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	dying, err = restarted.HasDyingObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dying, tc.IsFalse)
}

func (s *stateSuite) TestGetObjectStoreBackendCounts(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	total, alive, err := st.GetObjectStoreBackendCounts(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(total, tc.Equals, 1)
	c.Check(alive, tc.Equals, 1)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	err = st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	})
	c.Assert(err, tc.ErrorIsNil)

	total, alive, err = st.GetObjectStoreBackendCounts(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(total, tc.Equals, 2)
	c.Check(alive, tc.Equals, 1)
}

func (s *stateSuite) TestGetObjectStoreBackendCountsNoBackends(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM object_store_backend")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	total, alive, err := st.GetObjectStoreBackendCounts(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(total, tc.Equals, 0)
	c.Check(alive, tc.Equals, 0)
}

func (s *stateSuite) TestGetObjectStoreBackendCountsNoAliveBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE object_store_backend SET life_id = 2")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	total, alive, err := st.GetObjectStoreBackendCounts(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(total, tc.Equals, 1)
	c.Check(alive, tc.Equals, 0)
}

func (s *stateSuite) TestTransitionDrainingPhaseMissingFromBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := st.TransitionDrainingPhase(c.Context(), "foo", coreobjectstore.PhaseDraining)
	c.Assert(err, tc.ErrorMatches, ".*migrating from: backend not found")
}

func (s *stateSuite) TestTransitionDrainingPhaseMissingToBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE object_store_backend
SET life_id = 1`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	err = st.TransitionDrainingPhase(c.Context(), "foo", coreobjectstore.PhaseDraining)
	c.Assert(err, tc.ErrorMatches, ".*migrating to: backend not found")
}

func (s *stateSuite) TestTransitionDrainingPhaseAlreadyInProgress(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// TransitionBackendToS3 atomically starts draining.
	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Attempting to start another drain while one is active fails.
	err = st.TransitionDrainingPhase(c.Context(), "bar", coreobjectstore.PhaseDraining)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrDrainingAlreadyInProgress)
}

func (s *stateSuite) TestTransitionDrainingPhaseToCompleted(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// TransitionBackendToS3 atomically starts draining.
	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Transition from Draining → Completed.
	err = st.TransitionDrainingPhase(c.Context(), "drain-uuid", coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) TestTransitionBackendToS3CalledTwice(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// A repeated request has newly generated backend and drain UUIDs, but is
	// already satisfied by the in-progress transition.
	err = st.TransitionBackendToS3(c.Context(),
		tc.Must(c, coreobjectstore.NewUUID).String(), "drain-uuid-2", creds)
	c.Assert(err, tc.ErrorIsNil)

	var backendCount, drainCount, configCount int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM object_store_backend`).Scan(&backendCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM object_store_drain_info`).Scan(&drainCount); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM object_store_backend_s3_config`).Scan(&configCount)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(backendCount, tc.Equals, 2)
	c.Check(drainCount, tc.Equals, 1)
	c.Check(configCount, tc.Equals, 1)
}

func (s *stateSuite) TestTransitionBackendToS3CalledWhileDrainingWithDifferentConfig(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}
	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	tests := []struct {
		name  string
		creds domainobjectstore.S3Credentials
	}{
		{name: "bucket", creds: domainobjectstore.S3Credentials{
			Bucket: "other-bucket", Region: creds.Region, Endpoint: creds.Endpoint,
			AccessKey: creds.AccessKey, SecretKey: creds.SecretKey,
		}},
		{name: "region", creds: domainobjectstore.S3Credentials{
			Bucket: creds.Bucket, Region: "eu-west-1", Endpoint: creds.Endpoint,
			AccessKey: creds.AccessKey, SecretKey: creds.SecretKey,
		}},
		{name: "endpoint", creds: domainobjectstore.S3Credentials{
			Bucket: creds.Bucket, Region: creds.Region, Endpoint: "https://other.example.com",
			AccessKey: creds.AccessKey, SecretKey: creds.SecretKey,
		}},
		{name: "access key", creds: domainobjectstore.S3Credentials{
			Bucket: creds.Bucket, Region: creds.Region, Endpoint: creds.Endpoint,
			AccessKey: "other-access-key", SecretKey: creds.SecretKey,
		}},
		{name: "secret key", creds: domainobjectstore.S3Credentials{
			Bucket: creds.Bucket, Region: creds.Region, Endpoint: creds.Endpoint,
			AccessKey: creds.AccessKey, SecretKey: "other-secret-key",
		}},
	}
	for _, test := range tests {
		err := st.TransitionBackendToS3(c.Context(),
			tc.Must(c, coreobjectstore.NewUUID).String(), "other-drain-uuid", test.creds)
		c.Check(err, tc.ErrorIs, objectstoreerrors.ErrDrainingAlreadyInProgress,
			tc.Commentf("changed field: %s", test.name))
	}
}

func (s *stateSuite) TestTransitionBackendToS3FromS3NotSupported(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID0 := tc.Must(c, coreobjectstore.NewUUID).String()
	backendUUID1 := tc.Must(c, coreobjectstore.NewUUID).String()

	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// First transition: file → backendUUID0. This also starts draining.
	err := st.TransitionBackendToS3(c.Context(), backendUUID0, "drain-uuid-0", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Complete the drain so we can transition again.
	err = st.TransitionDrainingPhase(c.Context(), "drain-uuid-0", coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	// Force the file backend to be marked as dead.
	s.markBackendAsDead(c, "653813f9-2896-5332-8cbe-629a337a56a3")

	// A second transition from S3 is not yet supported.
	err = st.TransitionBackendToS3(c.Context(), backendUUID1, "drain-uuid-1", creds)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrBackendTransitionNotSupported)
}

func (s *stateSuite) TestTransitionBackendToS3WithActiveDrainingBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID0 := tc.Must(c, coreobjectstore.NewUUID).String()

	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// First transition starts draining atomically.
	err := st.TransitionBackendToS3(c.Context(), backendUUID0, "drain-uuid-0", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Verify the drain info was created by the transition.
	info, err := st.GetActiveDrainingInfo(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Phase, tc.Equals, string(coreobjectstore.PhaseDraining))
	c.Check(info.UUID, tc.Equals, "drain-uuid-0")
	c.Assert(info.FromBackendUUID, tc.NotNil)
	c.Check(*info.FromBackendUUID, tc.Equals, "653813f9-2896-5332-8cbe-629a337a56a3")
	c.Check(info.ActiveBackendUUID, tc.Equals, backendUUID0)
}

func (s *stateSuite) TestTransitionBackendToS3NoActiveBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	// Mark the seed file backend as dead so there is no active backend.
	s.markBackendAsDead(c, "653813f9-2896-5332-8cbe-629a337a56a3")

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorMatches, ".*no object store backend active.*")
}

func (s *stateSuite) TestTransitionBackendToS3(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	var lifeID, typeID int
	var dyingTypeID int
	var bucket, region, endpoint, accessKey, secretKey string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT life_id, type_id FROM object_store_backend
WHERE uuid = $1`, backendUUID)
		if err := row.Scan(&lifeID, &typeID); err != nil {
			return errors.Errorf("querying s3 backend: %w", err)
		}

		row = tx.QueryRowContext(ctx, `
SELECT type_id FROM object_store_backend
WHERE life_id = 1`)
		if err := row.Scan(&dyingTypeID); err != nil {
			return errors.Errorf("querying dying backend: %w", err)
		}

		row = tx.QueryRowContext(ctx, `
SELECT bucket, region, endpoint, static_key, static_secret
FROM object_store_backend_s3_config
WHERE object_store_backend_uuid = $1`, backendUUID)
		if err := row.Scan(&bucket, &region, &endpoint, &accessKey, &secretKey); err != nil {
			return errors.Errorf("querying backend credentials: %w", err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(lifeID, tc.Equals, 0)
	c.Check(typeID, tc.Equals, 1)

	c.Check(dyingTypeID, tc.Equals, 0)

	c.Check(bucket, tc.Equals, creds.Bucket)
	c.Check(region, tc.Equals, creds.Region)
	c.Check(endpoint, tc.Equals, creds.Endpoint)
	c.Check(accessKey, tc.Equals, creds.AccessKey)
	c.Check(secretKey, tc.Equals, creds.SecretKey)
}

func (s *stateSuite) TestTransitionDrainingPhaseCompletedMarksBackendDead(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	activeUUID := tc.Must(c, coreobjectstore.NewUUID).String()

	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// Transition to S3 atomically starts draining from the seed file backend
	// to the new S3 backend.
	err := st.TransitionBackendToS3(c.Context(), activeUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// Transition to PhaseCompleted should also mark the from-backend as dead.
	drainUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	err = st.TransitionDrainingPhase(c.Context(), drainUUID, coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	seedBackendUUID := "653813f9-2896-5332-8cbe-629a337a56a3"
	var drainingLifeID, activeLifeID int
	var credsCount int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT life_id FROM object_store_backend
WHERE uuid = $1`, seedBackendUUID)
		if err := row.Scan(&drainingLifeID); err != nil {
			return errors.Errorf("querying drained backend: %w", err)
		}

		row = tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM object_store_backend_s3_config
WHERE object_store_backend_uuid = $1`, seedBackendUUID)
		if err := row.Scan(&credsCount); err != nil {
			return errors.Errorf("counting drained backend credentials: %w", err)
		}

		row = tx.QueryRowContext(ctx, `
SELECT life_id FROM object_store_backend
WHERE uuid = $1`, activeUUID)
		if err := row.Scan(&activeLifeID); err != nil {
			return errors.Errorf("querying active backend: %w", err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(drainingLifeID, tc.Equals, 2)
	c.Check(credsCount, tc.Equals, 0)
	c.Check(activeLifeID, tc.Equals, 0)
}

func (s *stateSuite) TestTransitionDrainingPhaseCompletedIdempotent(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	activeUUID := tc.Must(c, coreobjectstore.NewUUID).String()

	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	// Transition to S3 atomically starts draining from the seed file backend.
	err := st.TransitionBackendToS3(c.Context(), activeUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	// First call: mark completed (which also marks the from-backend as dead).
	drainUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	err = st.TransitionDrainingPhase(c.Context(), drainUUID, coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	// Second call should be a no-op (already terminal).
	err = st.TransitionDrainingPhase(c.Context(), drainUUID, coreobjectstore.PhaseCompleted)
	c.Assert(err, tc.ErrorIsNil)

	seedBackendUUID := "653813f9-2896-5332-8cbe-629a337a56a3"
	var lifeID int
	var credsCount int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT life_id FROM object_store_backend
WHERE uuid = $1`, seedBackendUUID)
		if err := row.Scan(&lifeID); err != nil {
			return errors.Errorf("querying drained backend: %w", err)
		}

		row = tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM object_store_backend_s3_config
WHERE object_store_backend_uuid = $1`, seedBackendUUID)
		if err := row.Scan(&credsCount); err != nil {
			return errors.Errorf("counting drained backend credentials: %w", err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(lifeID, tc.Equals, 2)
	c.Check(credsCount, tc.Equals, 0)
}

func (s *stateSuite) TestGetActiveObjectStoreBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	var activeUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT uuid FROM object_store_backend
WHERE life_id = 0`)
		return row.Scan(&activeUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetActiveObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.UUID, tc.Equals, activeUUID)
	c.Check(info.ObjectStoreType, tc.Equals, "file")
	c.Check(info.LifeID, tc.Equals, life.Alive)
	c.Check(info.Bucket, tc.IsNil)
	c.Check(info.Region, tc.IsNil)
	c.Check(info.Endpoint, tc.IsNil)
	c.Check(info.AccessKey, tc.IsNil)
	c.Check(info.SecretKey, tc.IsNil)
}

func (s *stateSuite) TestGetActiveObjectStoreBackendS3(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Bucket:    "test-bucket",
		Region:    "us-east-1",
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetActiveObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.UUID, tc.Equals, backendUUID)
	c.Check(info.ObjectStoreType, tc.Equals, "s3")
	c.Check(info.LifeID, tc.Equals, life.Alive)
	c.Assert(info.Bucket, tc.NotNil)
	c.Check(*info.Bucket, tc.Equals, creds.Bucket)
	c.Assert(info.Region, tc.NotNil)
	c.Check(*info.Region, tc.Equals, creds.Region)
	c.Assert(info.Endpoint, tc.NotNil)
	c.Check(*info.Endpoint, tc.Equals, creds.Endpoint)
	c.Assert(info.AccessKey, tc.NotNil)
	c.Check(*info.AccessKey, tc.Equals, creds.AccessKey)
	c.Assert(info.SecretKey, tc.NotNil)
	c.Check(*info.SecretKey, tc.Equals, creds.SecretKey)
}

func (s *stateSuite) TestGetActiveObjectStoreBackendNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE object_store_backend
SET life_id = 1`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	_, err = st.GetActiveObjectStoreBackend(c.Context())
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrBackendNotFound)
}

func (s *stateSuite) TestGetObjectStoreBackend(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	var backendUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT uuid FROM object_store_backend
WHERE life_id = 0`)
		return row.Scan(&backendUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetObjectStoreBackend(c.Context(), backendUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.UUID, tc.Equals, backendUUID)
	c.Check(info.ObjectStoreType, tc.Equals, "file")
	c.Check(info.LifeID, tc.Equals, life.Alive)
	c.Check(info.Endpoint, tc.IsNil)
	c.Check(info.AccessKey, tc.IsNil)
	c.Check(info.SecretKey, tc.IsNil)
}

func (s *stateSuite) TestGetObjectStoreBackendS3(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	backendUUID := tc.Must(c, coreobjectstore.NewUUID).String()
	creds := domainobjectstore.S3Credentials{
		Endpoint:  "https://s3.example.com",
		AccessKey: "access-key",
		SecretKey: "secret-key",
	}

	err := st.TransitionBackendToS3(c.Context(), backendUUID, "drain-uuid", creds)
	c.Assert(err, tc.ErrorIsNil)

	info, err := st.GetObjectStoreBackend(c.Context(), backendUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.UUID, tc.Equals, backendUUID)
	c.Check(info.ObjectStoreType, tc.Equals, "s3")
	c.Check(info.LifeID, tc.Equals, life.Alive)

	c.Assert(info.Endpoint, tc.NotNil)
	c.Check(*info.Endpoint, tc.Equals, creds.Endpoint)
	c.Assert(info.AccessKey, tc.NotNil)
	c.Check(*info.AccessKey, tc.Equals, creds.AccessKey)
	c.Assert(info.SecretKey, tc.NotNil)
	c.Check(*info.SecretKey, tc.Equals, creds.SecretKey)
}

func (s *stateSuite) TestGetObjectStoreBackendNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory(), clock.WallClock)

	missingUUID := tc.Must(c, coreobjectstore.NewUUID).String()

	_, err := st.GetObjectStoreBackend(c.Context(), missingUUID)
	c.Assert(err, tc.ErrorIs, objectstoreerrors.ErrBackendNotFound)
}

func (s *stateSuite) TestDefaultFileBackendUUID(c *tc.C) {
	// Juju UUID namespace that we (should) use for all Juju well-known UUIDs.
	jujuUUIDNamespace := "96bb15e6-8b85-448b-9fce-ede1a1700e64"
	namespaceUUID, err := uuid.Parse(jujuUUIDNamespace)
	c.Assert(err, tc.ErrorIsNil)

	fileObjectStoreUUID := uuid.NewSHA1(namespaceUUID, []byte("juju.objectstore.file.backend"))
	c.Assert(fileObjectStoreUUID.String(), tc.Equals, defaultFileBackendUUID)

	var backendUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `
SELECT uuid FROM object_store_backend
WHERE type_id = 0`)
		return row.Scan(&backendUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(backendUUID, tc.Equals, defaultFileBackendUUID)
}

func (s *stateSuite) countRows(c *tc.C, table string) int {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	return count
}

func (s *stateSuite) markBackendAsDead(c *tc.C, uuid string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE object_store_backend
SET life_id = 2
WHERE uuid = $1`, uuid)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

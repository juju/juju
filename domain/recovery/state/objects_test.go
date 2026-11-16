// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state_test

import (
	"github.com/juju/tc"

	"github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/domain/recovery/state"
	"github.com/juju/juju/internal/database/txn"
)

func (s *modelSuite) TestObjectInventoryIncludesOnePathPerBlob(c *tc.C) {
	execSQL(c, s.DB(), `INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ('shared', '256a', '384a', 1), ('pathless', '256b', '384b', 2)`)
	execSQL(c, s.DB(), `INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ('second', 'shared'), ('first', 'shared')`)
	st := state.NewState(txn.NewSingularRunner(s.DB(), c.Context().Done()))
	got, err := st.GetObjectMetadataPaths(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.SameContents, []recovery.ObjectMetadataPath{
		{Path: "first", SHA256: "256a", SHA384: "384a", Size: 1},
		{SHA256: "256b", SHA384: "384b", Size: 2},
	})
}

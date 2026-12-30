// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"

	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

// GetObjectMetadataPaths retrieves every metadata row's blob digests and one
// representative path where available. Metadata rows without a path remain reachable
// by hash, so they are included with an empty path: the completeness check
// must cover them too.
func (st *State) GetObjectMetadataPaths(ctx context.Context) ([]domainrecovery.ObjectMetadataPath, error) {
	type path struct {
		Path   string `db:"path"`
		SHA256 string `db:"sha_256"`
		SHA384 string `db:"sha_384"`
		Size   int64  `db:"size"`
	}
	stmt, err := sqlair.Prepare(`
SELECT
    COALESCE(MIN(osmp.path), '') AS &path.path,
    osm.sha_256 AS &path.sha_256,
    osm.sha_384 AS &path.sha_384,
    osm.size AS &path.size
FROM object_store_metadata AS osm
LEFT JOIN object_store_metadata_path AS osmp ON osmp.metadata_uuid = osm.uuid
GROUP BY osm.uuid`, path{})
	if err != nil {
		return nil, errors.Capture(err)
	}
	var rows []path
	err = st.runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	result := make([]domainrecovery.ObjectMetadataPath, len(rows))
	for i, row := range rows {
		result[i] = domainrecovery.ObjectMetadataPath{Path: row.Path, SHA256: row.SHA256, SHA384: row.SHA384, Size: row.Size}
	}
	return result, nil
}

// RecordObjectPlacements records the replacement as the location of every
// restored object in this database. Replay has cleared archived placements.
func (st *State) RecordObjectPlacements(ctx context.Context, nodeID string) error {
	type placement struct {
		NodeID string `db:"node_id"`
	}
	stmt, err := sqlair.Prepare(`
INSERT INTO object_store_placement (uuid, node_id)
SELECT m.uuid, $placement.node_id FROM object_store_metadata AS m`, placement{})
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(st.runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, stmt, placement{NodeID: nodeID}).Run()
	}))
}

// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"time"

	"github.com/canonical/sqlair"
	"github.com/dustin/go-humanize"
	"github.com/juju/collections/transform"

	"github.com/juju/juju/internal/errors"
)

const (
	// UUIDs are stored as canonical hyphenated strings.
	uuidBytes = len("00000000-0000-0000-0000-000000000000")
	// Fixed allowances, not the database's actual stored representation.
	scalarBytes = 8 // integer or timestamp
	boolBytes   = 1

	// Field counts follow domain/schema/dqlite/model/sql/0350-operation.sql.
	operationRowBytes = uuidBytes + 4*scalarBytes + boolBytes // ID, timestamps, parallel
	taskRowBytes      = 2*uuidBytes + 3*scalarBytes           // UUIDs, timestamps
	logRowBytes       = uuidBytes + scalarBytes               // task UUID, timestamp
	actionRowBytes    = 2 * uuidBytes                         // operation and charm UUIDs
	parameterRowBytes = uuidBytes                             // operation UUID
	statusRowBytes    = uuidBytes + 2*scalarBytes             // task UUID, status ID, timestamp
	// Receiver links contain two UUIDs. Use the same allowance for outputs,
	// whose paths are also counted with object-store metadata.
	associationRowBytes = 2 * uuidBytes
)

// PruneOperations deletes operations older than maxAge and larger than maxSizeMB.
// It returns the paths from objectStore that should be freed
func (st *State) PruneOperations(ctx context.Context, maxAge time.Duration, maxSizeMB int) ([]string, error) {

	// Prune by age, completed only
	ageStorePath, err := st.pruneCompletedOperationsOlderThan(ctx, maxAge)
	if err != nil {
		return nil, errors.Errorf("pruning completed operation by age: %w", err)
	}

	// Prune by size
	sizeStorePath, err := st.pruneOperationsToKeepUnderSizeMiB(ctx, maxSizeMB)
	if err != nil {
		return nil, errors.Errorf("pruning operation to keep size under the Limit: %w", err)
	}

	storePaths, err := st.deleteStoreEntryByUUIDs(ctx, append(ageStorePath, sizeStorePath...))
	if err != nil {
		return nil, errors.Errorf("deleting store entry: %w", err)
	}

	return storePaths, nil
}

// pruneCompletedOperationsOlderThan deletes operations which have completed at
// a time older than age.
func (st *State) pruneCompletedOperationsOlderThan(ctx context.Context, age time.Duration) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var toDeleteStorePaths []string
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		toDelete, err := st.getCompletedOperationUUIDsOlderThan(ctx, tx, age)
		if err != nil {
			return errors.Errorf("getting operation UUIDs older than %s: %w", age, err)
		}

		toDeleteStorePaths, err = st.deleteOperationByUUIDs(ctx, tx, toDelete)
		if err != nil {
			return errors.Errorf("deleting operations with UUIDs %v: %w", toDelete, err)
		}
		return nil
	})
	return toDeleteStorePaths, errors.Capture(err)
}

// getCompletedOperationUUIDsOlderThan returns the UUIDs of operations older than age.
func (st *State) getCompletedOperationUUIDsOlderThan(ctx context.Context, tx *sqlair.TX, age time.Duration) ([]string, error) {
	if age <= 0 {
		// age shouldn't be negative, but zero age is valid. In any case, we ignore
		// the prune by age as done in 3.6
		st.logger.Warningf(ctx, "Ignoring pruning by age ignored: zero age (age: %s)", age)
		return nil, nil
	}

	type expires struct {
		At time.Time `db:"at"`
	}

	type operation uuid

	expiresAt := expires{At: st.clock.Now().UTC().Add(-age)}

	stmt, err := st.Prepare(`
	SELECT &operation.uuid 
	FROM   operation
	WHERE  completed_at IS NOT NULL
	AND    completed_at < $expires.at`,
		operation{}, expiresAt)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var operations []operation
	err = tx.Query(ctx, stmt, expiresAt).GetAll(&operations)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}

	return transform.Slice(operations, func(o operation) string { return o.UUID }), nil
}

// pruneOperationsToKeepUnderSizeMiB prunes operations to ensure the total size of
// operations stays below the specified Limit.
// It retrieves the database and calculates the total size and average size of
// operations. If pruning is required, it deletes a calculated number of
// operations to meet the size constraint.
// Returns the list of storeUUID to delete or an error if any issues occur during pruning.
func (st *State) pruneOperationsToKeepUnderSizeMiB(ctx context.Context, maxSizeMiB int) ([]string, error) {
	if maxSizeMiB <= 0 {
		// size shouldn't be negative, but zero size is valid. In any case, we ignore
		// the prune by size as done in 3.6
		st.logger.Warningf(ctx, "Ignoring pruning by age ignored: zero or negative size (size(MB): %s)", maxSizeMiB)
		return nil, nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	maxSizeKiB := maxSizeMiB * humanize.KiByte
	var toDeleteStorePaths []string
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		totalSizeKiB, averageOperationSizeKiB, err := st.estimateOperationSizeInKiB(ctx, tx)
		if err != nil {
			return errors.Errorf("estimating operation size: %w", err)
		}
		if totalSizeKiB <= maxSizeKiB {
			return nil // nothing to do.
		}
		if averageOperationSizeKiB <= 0 {
			// shouldn't happen since the only reason which would happen is that
			// there is no operation in the database, so the totalSizeKiB should be
			// zero and we would have already returned nil (it would be under maxSizeKiB
			// which is strictly positive at this point
			return errors.Errorf("estimated operation size is invalid: %d", averageOperationSizeKiB)
		}

		opsToDeleteCount := (totalSizeKiB - maxSizeKiB) / averageOperationSizeKiB

		toDeleteUUIDs, err := st.getOperationToPruneUpTo(ctx, tx, opsToDeleteCount)
		if err != nil {
			return errors.Errorf("getting operation UUIDs to delete: %w", err)
		}
		toDeleteStorePaths, err = st.deleteOperationByUUIDs(ctx, tx, toDeleteUUIDs)
		return errors.Capture(err)
	})
	return toDeleteStorePaths, errors.Capture(err)
}

// estimateOperationSizeInKiB estimates the total size and average size (in KiB)
// of operations in the database.
// It calculates size based on row counts and associated object store sizes
// for operations, tasks, and logs.
// The total size is rounded up to the next multiple of humanize.KiByte.
// The average size is rounded down to the next multiple of humanize.KiByte,
// but returns at least 1.
func (st *State) estimateOperationSizeInKiB(ctx context.Context, tx *sqlair.TX) (int, int, error) {
	type estimate struct {
		Count int `db:"count"`
		Size  int `db:"size"`
	}
	type rowSizes struct {
		Operation   int `db:"operation"`
		Task        int `db:"task"`
		Log         int `db:"log"`
		Action      int `db:"action"`
		Parameter   int `db:"parameter"`
		Status      int `db:"status"`
		Association int `db:"association"`
	}
	sizes := rowSizes{
		Operation:   operationRowBytes,
		Task:        taskRowBytes,
		Log:         logRowBytes,
		Action:      actionRowBytes,
		Parameter:   parameterRowBytes,
		Status:      statusRowBytes,
		Association: associationRowBytes,
	}
	// Variable-length text is measured separately; the fixed allowances also
	// count nullable fields. Schema changes must be reflected in the estimate.
	stmt, err := st.Prepare(`
WITH
operations AS (
    SELECT COUNT(*) AS count,
           COALESCE(SUM($rowSizes.operation +
               COALESCE(octet_length(o.summary), 0) +
               COALESCE(octet_length(o.execution_group), 0)), 0) AS size
    FROM operation AS o
),
tasks AS (
    SELECT COALESCE(SUM($rowSizes.task + octet_length(t.task_id)), 0) AS size
    FROM operation_task AS t
),
logs AS (
    SELECT COALESCE(SUM($rowSizes.log + octet_length(l.content)), 0) AS size
    FROM operation_task_log AS l
),
actions AS (
    SELECT COALESCE(SUM($rowSizes.action + octet_length(a.charm_action_key)), 0) AS size
    FROM operation_action AS a
),
parameters AS (
    SELECT COALESCE(SUM($rowSizes.parameter + octet_length(p.key) + octet_length(p.value)), 0) AS size
    FROM operation_parameter AS p
),
statuses AS (
    SELECT COALESCE(SUM($rowSizes.status + COALESCE(octet_length(s.message), 0)), 0) AS size
    FROM operation_task_status AS s
),
machine_tasks AS (
    SELECT COUNT(*) * $rowSizes.association AS size FROM operation_machine_task AS mt
),
unit_tasks AS (
    SELECT COUNT(*) * $rowSizes.association AS size FROM operation_unit_task AS ut
),
outputs AS (
    SELECT COUNT(*) * $rowSizes.association AS size FROM operation_task_output AS oto
),
totals AS (
    SELECT o.count AS count,
           o.size + t.size + l.size + a.size + p.size + s.size +
               mt.size + ut.size + oto.size AS size
    FROM operations AS o
    CROSS JOIN tasks AS t
    CROSS JOIN logs AS l
    CROSS JOIN actions AS a
    CROSS JOIN parameters AS p
    CROSS JOIN statuses AS s
    CROSS JOIN machine_tasks AS mt
    CROSS JOIN unit_tasks AS ut
    CROSS JOIN outputs AS oto
)
SELECT t.count AS &estimate.count, t.size AS &estimate.size
FROM totals AS t`, estimate{}, sizes)
	if err != nil {
		return 0, -1, errors.Capture(err)
	}
	var tableEstimate estimate
	if err := tx.Query(ctx, stmt, sizes).Get(&tableEstimate); err != nil {
		return 0, -1, errors.Errorf("estimating operation table sizes: %w", err)
	}
	if tableEstimate.Count == 0 {
		return 0, -1, nil
	}

	// Object store size
	objectStoreSizeB, err := st.computeObjectStoreSize(ctx, tx, humanize.Byte)
	if err != nil {
		return 0, -1, errors.Errorf("computing object store size: %w", err)
	}

	totalSizeB := tableEstimate.Size + objectStoreSizeB

	return roundUp(totalSizeB, humanize.KiByte),
		roundDownNonZero(totalSizeB/tableEstimate.Count, humanize.KiByte), nil
}

// computeObjectStoreSize computes the size of the content related to tasks in
// the object store. The sizeFactor allows to convert the size in bytes to the
// size in another ratio.
func (st *State) computeObjectStoreSize(ctx context.Context, tx *sqlair.TX, sizeFactor int) (int, error) {
	type result struct {
		Size int `db:"size"`
	}
	// Size of the operation_task_output table.
	stmtSizeOutputTable, err := st.Prepare(`
SELECT COALESCE(SUM(
    octet_length(oto.task_uuid) +
    octet_length(oto.store_path) +
    octet_length(osm.path) +
    octet_length(osm.metadata_uuid)              
),0) AS &result.size
FROM operation_task_output as oto
JOIN object_store_metadata_path AS osm ON oto.store_path = osm.path
`, result{})
	if err != nil {
		return 0, errors.Capture(err)
	}
	var resOutputTable result
	if err := tx.Query(ctx, stmtSizeOutputTable).Get(&resOutputTable); err != nil {
		return 0, errors.Errorf("querying object store size for task content: %w", err)
	}

	// Get the size of the content related to tasks in the object store.
	stmtObjectStore, err := st.Prepare(`
WITH
uuids AS (
    SELECT osmp.metadata_uuid
    FROM object_store_metadata_path AS osmp
    JOIN operation_task_output AS oto ON osmp.path = oto.store_path
)
SELECT COALESCE(SUM(
    osm.size +
    octet_length(osm.uuid) +
    octet_length(osm.sha_256) +
    octet_length(osm.sha_384) +
    octet_length(CAST(osm.size AS TEXT))), 0) AS &result.size
FROM   object_store_metadata AS osm 
WHERE  osm.uuid IN (SELECT u.metadata_uuid FROM uuids AS u)`, result{})
	if err != nil {
		return 0, errors.Capture(err)
	}
	var resObjStore result
	if err := tx.Query(ctx, stmtObjectStore).Get(&resObjStore); err != nil {
		return 0, errors.Errorf("querying object store size for task content: %w", err)
	}

	return roundUp(resObjStore.Size+resOutputTable.Size, sizeFactor), nil
}

// roundUp rounds up the size to the next multiple of sizeFactor.
func roundUp(size int, sizeFactor int) int {
	return (size + sizeFactor - 1) / sizeFactor
}

// roundDownNonZero rounds down the size to the next multiple of sizeFactor,
// but returns at least 1.
func roundDownNonZero(size int, sizeFactor int) int {
	res := size / sizeFactor
	if res > 0 {
		return res
	}
	return 1
}

// getOperationToPruneUpTo returns a list of UUIDs of operations to prune
// up to count. Operations are ordered by their completion date if any, then by
// their enqueued date (oldest first).
func (st *State) getOperationToPruneUpTo(ctx context.Context, tx *sqlair.TX, count int) ([]string, error) {
	type max struct {
		Limit int `db:"limit"`
	}
	limit := max{Limit: count}
	// Note: NULLS LAST is used to ensure that the oldest operation is deleted first.
	//  see https://sqlite.org/lang_select.html
	stmt, err := st.Prepare(`
SELECT &uuid.uuid
FROM   operation
ORDER  BY 
    completed_at ASC NULLS LAST, 
    enqueued_at ASC
LIMIT  $max.limit`, uuid{}, limit)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var uuids []uuid
	if err := tx.Query(ctx, stmt, limit).GetAll(&uuids); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	return transform.Slice(uuids, func(u uuid) string { return u.UUID }), nil
}

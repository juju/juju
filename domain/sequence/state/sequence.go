// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"

	"github.com/juju/juju/domain"
	domainsequence "github.com/juju/juju/domain/sequence"
	"github.com/juju/juju/internal/errors"
)

type sequence struct {
	Namespace string `db:"namespace"`
	Value     uint64 `db:"value"`
}

// NextValue returns a monotonically incrementing int value for the given
// namespace.
// The first such value starts at 0.
func NextValue(ctx context.Context, preparer domain.Preparer, tx *sqlair.TX, namespace domainsequence.Namespace) (uint64, error) {
	return NextValueWithStart(ctx, preparer, tx, namespace, 0)
}

// NextValueWithStart returns the next sequence value, initialising a new
// namespace at start. Existing namespaces are incremented regardless of start.
func NextValueWithStart(ctx context.Context, preparer domain.Preparer, tx *sqlair.TX, namespace domainsequence.Namespace, start uint64) (uint64, error) {
	return incrementSequence(ctx, preparer, tx, 1, namespace, start)
}

type count struct {
	N uint64 `db:"n"`
}

// EnsureAtLeast advances a sequence to value if it has not already reached
// it. This is used when an identity with an explicit ordinal is reserved.
func EnsureAtLeast(
	ctx context.Context,
	preparer domain.Preparer,
	tx *sqlair.TX,
	namespace domainsequence.Namespace,
	value uint64,
) error {
	seq := sequence{Namespace: namespace.String(), Value: value}
	stmt, err := preparer.Prepare(`
INSERT INTO sequence (*) VALUES ($sequence.*)
ON CONFLICT DO UPDATE SET value = $sequence.value
WHERE sequence.value < $sequence.value
`, seq)
	if err != nil {
		return errors.Capture(err)
	}
	if err := tx.Query(ctx, stmt, seq).Run(); err != nil {
		return errors.Errorf("advancing sequence for namespace %q: %w", namespace, err)
	}
	return nil
}

// NextNValues returns the next n monotonically incrementing uint64 values for
// the given namespace. The values returned by this function will never be
// available for use again.
//
// If zero is supplied to this func no values will be created with no error
// returned.
func NextNValues(
	ctx context.Context,
	preparer domain.Preparer,
	tx *sqlair.TX,
	n uint64,
	namespace domainsequence.Namespace,
) ([]uint64, error) {
	if n == 0 {
		return nil, nil
	}

	latest, err := incrementSequence(ctx, preparer, tx, n, namespace, 0)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// Be careful not to shoot ourselves in the foot.
	if latest+1 < n {
		return nil, errors.Errorf("cannot reticulate splines")
	}
	start := latest + 1
	start -= n

	rval := make([]uint64, 0, n)
	for i := range n {
		id := start + i
		rval = append(rval, id)
	}
	return rval, nil
}

// incrementSequence allocates n values and returns the last allocated value.
// Callers must supply a positive n.
func incrementSequence(
	ctx context.Context,
	preparer domain.Preparer,
	tx *sqlair.TX,
	n uint64,
	namespace domainsequence.Namespace,
	start uint64,
) (uint64, error) {
	seq := sequence{
		Namespace: namespace.String(),
		Value:     start + n - 1,
	}
	cnt := count{N: n}

	// Avoid RETURNING: dqlite can mask retryable write conflicts (see
	// https://github.com/canonical/dqlite/pull/918), and SQLair can lose row
	// iteration errors on SQLite. Review this workaround when both are fixed.
	updateStmt, err := preparer.Prepare(`
INSERT INTO sequence (*) VALUES ($sequence.*)
ON CONFLICT (namespace) DO UPDATE SET value = sequence.value + $count.n
`, seq, cnt)
	if err != nil {
		return 0, errors.Capture(err)
	}

	selectStmt, err := preparer.Prepare(`
SELECT s.value AS &sequence.value
FROM sequence AS s
WHERE s.namespace = $sequence.namespace
`, seq)
	if err != nil {
		return 0, errors.Capture(err)
	}

	var outcome sqlair.Outcome
	if err := tx.Query(ctx, updateStmt, seq, cnt).Get(&outcome); err != nil {
		return 0, errors.Errorf("updating sequence number for namespace %q: %w", namespace, err)
	}
	affected, err := outcome.Result().RowsAffected()
	if err != nil {
		return 0, errors.Errorf("getting affected rows for sequence number for namespace %q: %w", namespace, err)
	}
	if affected != 1 {
		return 0, errors.Errorf("updating sequence number for namespace %q: affected %d rows", namespace, affected)
	}

	if err := tx.Query(ctx, selectStmt, seq).Get(&seq); err != nil {
		return 0, errors.Errorf("reading sequence number for namespace %q: %w", namespace, err)
	}
	return seq.Value, nil
}

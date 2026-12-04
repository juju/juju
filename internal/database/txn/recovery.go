// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package txn

import (
	"context"
	"database/sql"
	"database/sql/driver"

	"github.com/canonical/sqlair"

	"github.com/juju/juju/internal/errors"
)

// RecoveryRunner runs each transaction once on an exclusively owned recovery
// database. The caller owns the database and supplies the context for starting
// the transaction and running statements. Dqlite uses a background context for
// commit and rollback, so finalisation can outlast the caller's deadline.
// A nil result means the transaction committed.
type RecoveryRunner struct {
	db    *sqlair.DB
	dying <-chan struct{}
}

// NewRecoveryRunner constructs a runner for db. Its owner closes dying when
// the database goes out of scope.
func NewRecoveryRunner(db *sql.DB, dying <-chan struct{}) *RecoveryRunner {
	return &RecoveryRunner{db: sqlair.NewDB(db), dying: dying}
}

// Dying signals the end of the recovery database's scope.
func (r *RecoveryRunner) Dying() <-chan struct{} {
	return r.dying
}

// Txn runs fn in a SQLair recovery transaction.
func (r *RecoveryRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	tx, err := r.db.Begin(ctx, nil)
	if err != nil {
		return errors.Capture(err)
	}
	return runRecoveryTxn(ctx, tx, fn)
}

// StdTxn runs fn in a standard library recovery transaction.
func (r *RecoveryRunner) StdTxn(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	tx, err := r.db.PlainDB().BeginTx(ctx, nil)
	if err != nil {
		return errors.Capture(err)
	}
	return runRecoveryTxn(ctx, tx, fn)
}

func runRecoveryTxn[T driver.Tx](ctx context.Context, tx T, fn func(context.Context, T) error) error {
	defer func() { _ = tx.Rollback() }()
	if err := fn(ctx, tx); err != nil {
		return errors.Capture(err)
	}
	err := tx.Commit()
	// database/sql can finish its automatic rollback before Commit runs.
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return errors.Capture(ctx.Err())
	}
	return errors.Capture(err)
}

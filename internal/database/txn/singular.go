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

// SingularRunner runs each transaction once, without retrying its callback.
// The caller owns the database and supplies the transaction context. Dqlite
// uses a background context for commit and rollback, so finalisation can
// outlast the caller's deadline.
// A nil result means the transaction committed.
type SingularRunner struct {
	db    *sqlair.DB
	dying <-chan struct{}
}

// NewSingularRunner constructs a runner for db. Its owner closes dying when
// the database goes out of scope.
func NewSingularRunner(db *sql.DB, dying <-chan struct{}) *SingularRunner {
	return &SingularRunner{db: sqlair.NewDB(db), dying: dying}
}

// Dying signals when the owner releases the database. A caller's context
// can still be active when its cached runner expires.
func (r *SingularRunner) Dying() <-chan struct{} {
	return r.dying
}

// Txn runs fn once in a SQLair transaction.
func (r *SingularRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	tx, err := r.db.Begin(ctx, nil)
	if err != nil {
		return errors.Capture(err)
	}
	return runSingularTxn(ctx, tx, fn)
}

// StdTxn runs fn once in a standard library transaction.
func (r *SingularRunner) StdTxn(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	tx, err := r.db.PlainDB().BeginTx(ctx, nil)
	if err != nil {
		return errors.Capture(err)
	}
	return runSingularTxn(ctx, tx, fn)
}

func runSingularTxn[T driver.Tx](ctx context.Context, tx T, fn func(context.Context, T) error) error {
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

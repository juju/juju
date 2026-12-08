// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package txn_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"
	"github.com/mattn/go-sqlite3"

	"github.com/juju/juju/internal/database/txn"
	coretesting "github.com/juju/juju/internal/testing"
)

type singularRunnerSuite struct {
	coretesting.BaseSuite

	db     *sql.DB
	runner *txn.SingularRunner
}

func TestSingularRunnerSuite(t *testing.T) {
	tc.Run(t, &singularRunnerSuite{})
}

func (s *singularRunnerSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)

	db, err := sql.Open("sqlite3", filepath.Join(c.MkDir(), "transactions.db"))
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(c.Context(), "CREATE TABLE replay (n INT)")
	c.Assert(err, tc.ErrorIsNil)
	s.db = db
	s.runner = txn.NewSingularRunner(db, c.Context().Done())
}

func (s *singularRunnerSuite) TestStdTxnUsesCallerDeadline(c *tc.C) {
	ctx, cancel := context.WithTimeout(c.Context(), time.Hour)
	defer cancel()
	deadline, _ := ctx.Deadline()
	var got time.Time
	var ok bool
	err := s.runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
		got, ok = ctx.Deadline()
		_, err := tx.ExecContext(ctx, "INSERT INTO replay VALUES (1)")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ok, tc.IsTrue)
	c.Check(got, tc.Equals, deadline)
	s.checkCount(c, 1)
}

func (s *singularRunnerSuite) TestTxnAfterAutomaticRollback(c *tc.C) {
	_, err := s.db.ExecContext(c.Context(), "INSERT INTO replay VALUES (1)")
	c.Assert(err, tc.ErrorIsNil)
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	deadline, hasDeadline := ctx.Deadline()
	var got time.Time
	var ok bool
	err = s.runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		got, ok = ctx.Deadline()
		if err := tx.Query(ctx, sqlair.MustPrepare("DELETE FROM replay")).Run(); err != nil {
			return err
		}
		cancel()
		// The single connection slot becomes available after automatic
		// rollback, forcing Commit to encounter sql.ErrTxDone.
		return s.db.PingContext(c.Context())
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)
	c.Check(ok, tc.Equals, hasDeadline)
	c.Check(got, tc.Equals, deadline)
	s.checkCount(c, 1)
}

func (s *singularRunnerSuite) TestCallbackErrorRollsBack(c *tc.C) {
	want := errors.New("invalid dump")
	err := s.runner.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (1)")).Run(); err != nil {
			return err
		}
		return want
	})
	c.Assert(err, tc.ErrorIs, want)
	// SQLite counts inserts on this connection even after rollback. A retry
	// would count a second insert.
	var changes int
	err = s.db.QueryRowContext(c.Context(), "SELECT total_changes()").Scan(&changes)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes, tc.Equals, 1)
	s.checkCount(c, 0)
}

func (s *singularRunnerSuite) TestCallbackPanicRollsBack(c *tc.C) {
	c.Check(func() {
		err := s.runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO replay VALUES (1)"); err != nil {
				return err
			}
			panic("interrupted")
		})
		c.Assert(err, tc.ErrorIsNil)
	}, tc.PanicMatches, "interrupted")
	s.checkCount(c, 0)
}

func (s *singularRunnerSuite) TestCancellationDuringSuccessfulCommit(c *tc.C) {
	err := s.cancelDuringCommit(c, 0)
	c.Assert(err, tc.ErrorIsNil)
	s.checkCount(c, 1)
}

func (s *singularRunnerSuite) TestCancellationDuringFailedCommit(c *tc.C) {
	err := s.cancelDuringCommit(c, 1)
	var constraint sqlite3.Error
	c.Assert(errors.As(err, &constraint), tc.IsTrue)
	c.Check(constraint.ExtendedCode, tc.Equals, sqlite3.ErrConstraintCommitHook)
	s.checkCount(c, 0)
}

func (s *singularRunnerSuite) cancelDuringCommit(c *tc.C, hookResult int) error {
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	// SQLite calls the hook from inside the driver's Commit. Returning zero
	// allows the commit to finish, while a non-zero result aborts it.
	conn, err := s.db.Conn(ctx)
	c.Assert(err, tc.ErrorIsNil)
	err = conn.Raw(func(driverConn any) error {
		driverConn.(*sqlite3.SQLiteConn).RegisterCommitHook(func() int {
			cancel()
			return hookResult
		})
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(conn.Close(), tc.ErrorIsNil)

	err = s.runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (1)")).Run()
	})
	c.Assert(ctx.Err(), tc.ErrorIs, context.Canceled)
	return err
}

func (s *singularRunnerSuite) checkCount(c *tc.C, want int) {
	var count int
	err := s.db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM replay").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, want)
}

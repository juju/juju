// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package txn_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/canonical/sqlair"
	"github.com/juju/errors"
	"github.com/juju/tc"
	"github.com/mattn/go-sqlite3"

	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/internal/database/testing"
	"github.com/juju/juju/internal/database/txn"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
)

type transactionRunnerSuite struct {
	testing.DqliteSuite

	clock *MockClock
}

func TestTransactionRunnerSuite(t *stdtesting.T) {
	tc.Run(t, &transactionRunnerSuite{})
}

func (s *transactionRunnerSuite) TestTxn(c *tc.C) {
	runner := txn.NewRetryingTxnRunner()

	err := runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT 1")
		if err != nil {
			return errors.Trace(err)
		}
		defer rows.Close()
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

type logRecorder struct {
	logger.Logger

	builder *strings.Builder

	c *tc.C
}

func (l logRecorder) IsLevelEnabled(level logger.Level) bool {
	return true
}

func (l logRecorder) Tracef(ctx context.Context, format string, args ...any) {
	l.c.Logf(format, args...)
	l.builder.WriteString(fmt.Sprintf(format, args...))
	l.builder.WriteString("\n")
}

func (s *transactionRunnerSuite) TestTxnLogging(c *tc.C) {
	if _, isSQLite := s.DB().Driver().(*sqlite3.SQLiteDriver); isSQLite {
		c.Skip("TODO: log tracer is broken on sqlite")
	}

	buffer := new(strings.Builder)
	runner := txn.NewRetryingTxnRunner(txn.WithLogger(logRecorder{
		builder: buffer,
		c:       c,
	}))

	err := runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT 1")
		if err != nil {
			return errors.Trace(err)
		}
		defer rows.Close()
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(buffer.String(), tc.Equals, `
running txn (id: 1) with query: BEGIN
running txn (id: 1) with query: SELECT 1
running txn (id: 1) with query: COMMIT
`[1:])
}

func (s *transactionRunnerSuite) TestTxnWithCancelledContext(c *tc.C) {
	ctx, cancel := context.WithCancel(c.Context())
	cancel()

	runner := txn.NewRetryingTxnRunner()

	err := runner.StdTxn(ctx, s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		c.Fatal("should not be called")
		return nil
	})
	c.Assert(err, tc.ErrorMatches, "context canceled")
}

func (s *transactionRunnerSuite) TestTxnParallelCancelledContext(c *tc.C) {
	runner := txn.NewRetryingTxnRunner()

	var wg sync.WaitGroup
	wg.Add(2)

	// The following two goroutines will attempt to start a transaction
	// concurrently. The first one will start, and the second one will be
	// blocked until the first one has completed. We can then ensure that
	// the second one is cancelled, because the context is cancelled.
	sync := make(chan struct{})
	step := make(chan struct{})
	go func() {
		defer wg.Done()

		err := runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
			close(sync)

			select {
			case <-time.After(testhelpers.ShortWait):
			case <-step:
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
	}()

	go func() {
		defer wg.Done()

		// Wait until the first transaction has started, before attempting a
		// second one.
		select {
		case <-sync:
		case <-time.After(testhelpers.ShortWait):
			c.Fatal("should not be called")
		}

		ctx, cancel := context.WithCancel(c.Context())

		// Force the cancel to happen after the transaction has started.
		cancel()
		err := runner.StdTxn(ctx, s.DB(), func(ctx context.Context, tx *sql.Tx) error {
			c.Fatal("should not be called")
			return nil
		})
		c.Assert(err, tc.ErrorMatches, "context canceled")

		close(step)
	}()

	// The following ensures that we don't block whilst waiting for the tests
	// to complete.
	wait := make(chan struct{})
	go func() {
		wg.Wait()
		close(wait)
	}()
	select {
	case <-wait:
	case <-time.After(testhelpers.LongWait):
		c.Fatal("failed waiting to complete")
	}
}

func (s *transactionRunnerSuite) TestTxnInserts(c *tc.C) {
	runner := txn.NewRetryingTxnRunner()

	s.createTable(c)

	err := runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO foo (id, name) VALUES (1, 'test')")
		if err != nil {
			return errors.Trace(err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	// Now verify that the transaction was rolled back.
	rows, err := s.DB().Query("SELECT COUNT(*) FROM foo")
	c.Assert(err, tc.ErrorIsNil)

	defer rows.Close()

	for !rows.Next() {
		var n int
		err := rows.Scan(&n)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(n, tc.Equals, 1)
	}
}

func (s *transactionRunnerSuite) TestTxnRollback(c *tc.C) {
	runner := txn.NewRetryingTxnRunner()

	s.createTable(c)

	err := runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO foo (id, name) VALUES (1, 'test')")
		if err != nil {
			return errors.Trace(err)
		}
		return errors.Errorf("fail")
	})
	c.Assert(err, tc.ErrorMatches, "fail")

	// Now verify that the transaction was rolled back.
	rows, err := s.DB().Query("SELECT COUNT(*) FROM foo")
	c.Assert(err, tc.ErrorIsNil)

	defer rows.Close()

	for !rows.Next() {
		var n int
		err := rows.Scan(&n)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(n, tc.Equals, 0)
	}
}

func (s *transactionRunnerSuite) TestRetryForNonRetryableError(c *tc.C) {
	runner := txn.NewRetryingTxnRunner()

	var count int
	err := runner.Retry(c.Context(), func() error {
		count++
		return errors.Errorf("fail")
	})
	c.Assert(err, tc.ErrorMatches, "fail")
	c.Assert(count, tc.Equals, 1)
}

func (s *transactionRunnerSuite) TestRetryWithACancelledContext(c *tc.C) {
	ctx, cancel := context.WithCancel(c.Context())

	runner := txn.NewRetryingTxnRunner()

	var count int
	err := runner.Retry(ctx, func() error {
		defer cancel()

		count++
		return errors.Errorf("fail")
	})
	c.Assert(err, tc.ErrorMatches, "fail")
	c.Assert(count, tc.Equals, 1)
}

func (s *transactionRunnerSuite) TestRetryForRetryableError(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.clock.EXPECT().Now().Return(time.Now()).AnyTimes()
	s.clock.EXPECT().After(gomock.Any()).DoAndReturn(func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time)
		close(ch)
		return ch
	}).AnyTimes()

	runner := txn.NewRetryingTxnRunner(txn.WithRetryStrategy(txn.DefaultRetryStrategy(s.clock, loggertesting.WrapCheckLog(c))))

	var count int
	err := runner.Retry(c.Context(), func() error {
		count++
		return sqlite3.ErrBusy
	})
	c.Assert(err, tc.ErrorMatches, "attempt count exceeded: .*")
	c.Assert(count, tc.Equals, 250)
}

func (s *transactionRunnerSuite) TestWithTimeoutZeroUsesCallerDeadline(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	runner := txn.NewRetryingTxnRunner(txn.WithTimeout(0))

	ctx, cancel := context.WithTimeout(c.Context(), time.Hour)
	defer cancel()
	wantDeadline, _ := ctx.Deadline()

	var gotDeadline time.Time
	var hasDeadline bool
	err := runner.StdTxn(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		gotDeadline, hasDeadline = ctx.Deadline()
		_, err := tx.ExecContext(ctx, "INSERT INTO replay VALUES (1)")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hasDeadline, tc.IsTrue)
	c.Check(gotDeadline, tc.Equals, wantDeadline)
	checkReplayCount(c, db, 1)

	// Without a caller deadline, WithTimeout(0) must not attach one.
	noDeadlineCtx := context.Background()
	err = runner.Txn(noDeadlineCtx, sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
		_, hasDeadline = ctx.Deadline()
		return tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (2)")).Run()
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hasDeadline, tc.IsFalse)
	checkReplayCount(c, db, 2)

	// Automatic rollback under WithTimeout(0) still returns context.Canceled.
	cancelCtx, cancel := context.WithCancel(c.Context())
	defer cancel()
	err = runner.Txn(cancelCtx, sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, sqlair.MustPrepare("DELETE FROM replay")).Run(); err != nil {
			return err
		}
		cancel()
		return db.PingContext(c.Context())
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)
	checkReplayCount(c, db, 2)
}

func (s *transactionRunnerSuite) TestCommitAfterAutomaticRollbackReturnsContextError(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	_, err := db.ExecContext(c.Context(), "INSERT INTO replay VALUES (1)")
	c.Assert(err, tc.ErrorIsNil)

	runner := txn.NewRetryingTxnRunner()
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()

	var attempts int
	err = runner.Retry(ctx, func() error {
		attempts++
		return runner.Txn(ctx, sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
			if err := tx.Query(ctx, sqlair.MustPrepare("DELETE FROM replay")).Run(); err != nil {
				return err
			}
			cancel()
			// The single connection slot becomes available after automatic
			// rollback, forcing Commit to encounter sql.ErrTxDone.
			return db.PingContext(c.Context())
		})
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)
	c.Check(attempts, tc.Equals, 1)
	checkReplayCount(c, db, 1)
}

func (s *transactionRunnerSuite) TestCommitAfterInternalTimeoutReturnsDeadlineExceeded(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	_, err := db.ExecContext(c.Context(), "INSERT INTO replay VALUES (1)")
	c.Assert(err, tc.ErrorIsNil)

	runner := txn.NewRetryingTxnRunner(txn.WithTimeout(20 * time.Millisecond))
	parentCtx := c.Context()

	var attempts int
	err = runner.Retry(parentCtx, func() error {
		attempts++
		return runner.Txn(parentCtx, sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
			if err := tx.Query(ctx, sqlair.MustPrepare("DELETE FROM replay")).Run(); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
			case <-parentCtx.Done():
				return parentCtx.Err()
			}
			return db.PingContext(parentCtx)
		})
	})
	c.Assert(err, tc.ErrorIs, context.DeadlineExceeded)
	c.Check(parentCtx.Err(), tc.ErrorIsNil)
	c.Check(attempts, tc.Equals, 1)
	checkReplayCount(c, db, 1)
}

func (s *transactionRunnerSuite) TestTxnCallbackErrorRollsBackWithoutRetry(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	runner := txn.NewRetryingTxnRunner()

	want := errors.New("invalid dump")
	var attempts int
	err := runner.Retry(c.Context(), func() error {
		attempts++
		return runner.Txn(c.Context(), sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
			if err := tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (1)")).Run(); err != nil {
				return err
			}
			return want
		})
	})
	c.Assert(err, tc.ErrorIs, want)
	c.Check(attempts, tc.Equals, 1)
	checkReplayCount(c, db, 0)
}

func (s *transactionRunnerSuite) TestCallbackPanicRollsBack(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	runner := txn.NewRetryingTxnRunner()

	c.Check(func() {
		err := runner.StdTxn(c.Context(), db, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "INSERT INTO replay VALUES (1)"); err != nil {
				return err
			}
			panic("interrupted-std")
		})
		c.Assert(err, tc.ErrorIsNil)
	}, tc.PanicMatches, "interrupted-std")
	checkReplayCount(c, db, 0)

	c.Check(func() {
		err := runner.Txn(c.Context(), sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
			if err := tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (2)")).Run(); err != nil {
				return err
			}
			panic("interrupted-sqlair")
		})
		c.Assert(err, tc.ErrorIsNil)
	}, tc.PanicMatches, "interrupted-sqlair")
	checkReplayCount(c, db, 0)
}

func (s *transactionRunnerSuite) TestCancellationDuringSuccessfulCommit(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	err := cancelDuringCommit(c, db, 0)
	c.Assert(err, tc.ErrorIsNil)
	checkReplayCount(c, db, 1)
}

func (s *transactionRunnerSuite) TestCancellationDuringFailedCommit(c *tc.C) {
	db := s.openSingleConnSQLite(c)
	err := cancelDuringCommit(c, db, 1)
	var constraint sqlite3.Error
	c.Assert(errors.As(err, &constraint), tc.IsTrue)
	c.Check(constraint.ExtendedCode, tc.Equals, sqlite3.ErrConstraintCommitHook)
	checkReplayCount(c, db, 0)
}

func (s *transactionRunnerSuite) TestRetryWithZeroMaxDurationIgnoresElapsedTime(c *tc.C) {
	defer s.setupMocks(c).Finish()

	now := time.Now()
	s.clock.EXPECT().Now().DoAndReturn(func() time.Time {
		now = now.Add(time.Minute)
		return now
	}).AnyTimes()
	s.clock.EXPECT().After(gomock.Any()).DoAndReturn(func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time)
		close(ch)
		return ch
	}).AnyTimes()

	log := loggertesting.WrapCheckLog(c)

	// Default 25s max duration stops once simulated elapsed time exceeds it.
	defaultRunner := txn.NewRetryingTxnRunner(
		txn.WithRetryStrategy(txn.DefaultRetryStrategy(s.clock, log)),
	)
	var defaultAttempts int
	err := defaultRunner.Retry(c.Context(), func() error {
		defaultAttempts++
		if defaultAttempts < 5 {
			return sqlite3.ErrBusy
		}
		return nil
	})
	c.Assert(err, tc.ErrorMatches, "max duration exceeded: .*")
	c.Check(defaultAttempts, tc.Equals, 1)

	// MaxDuration <= 0 disables the elapsed-time cap.
	unboundedRunner := txn.NewRetryingTxnRunner(
		txn.WithRetryStrategy(txn.NewRetryStrategy(s.clock, log, txn.RetryOptions{MaxDuration: 0})),
	)
	var unboundedAttempts int
	err = unboundedRunner.Retry(c.Context(), func() error {
		unboundedAttempts++
		if unboundedAttempts < 5 {
			return sqlite3.ErrBusy
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unboundedAttempts, tc.Equals, 5)
}

func (s *transactionRunnerSuite) TestRetryWithCustomAttempts(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.clock.EXPECT().Now().Return(time.Now()).AnyTimes()
	s.clock.EXPECT().After(gomock.Any()).DoAndReturn(func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time)
		close(ch)
		return ch
	}).AnyTimes()

	runner := txn.NewRetryingTxnRunner(
		txn.WithRetryStrategy(txn.NewRetryStrategy(
			s.clock, loggertesting.WrapCheckLog(c), txn.RetryOptions{MaxDuration: 0},
		)),
	)
	var attempts int
	err := runner.Retry(c.Context(), func() error {
		attempts++
		return sqlite3.ErrBusy
	})
	c.Assert(err, tc.ErrorMatches, "attempt count exceeded: .*")
	c.Check(attempts, tc.Equals, txn.DefaultMaxAttempts)
}

func (s *transactionRunnerSuite) TestWithQueryTracingFalseSkipsConstraintQueryLog(c *tc.C) {
	if _, isSQLite := s.DB().Driver().(*sqlite3.SQLiteDriver); isSQLite {
		c.Skip("log tracer only receives queries from dqlite driver")
	}

	_, err := s.DB().ExecContext(c.Context(), "CREATE TABLE tracked (id INT PRIMARY KEY)")
	c.Assert(err, tc.ErrorIsNil)

	buf := new(strings.Builder)
	runner := txn.NewRetryingTxnRunner(
		txn.WithLogger(errorLogRecorder{builder: buf, c: c}),
		txn.WithQueryTracing(false),
	)
	err = runner.StdTxn(c.Context(), s.DB(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO tracked VALUES (1)"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO tracked VALUES (1)")
		return err
	})
	c.Assert(err, tc.NotNil)
	c.Check(buf.String(), tc.Equals, "")
}

type errorLogRecorder struct {
	logger.Logger

	builder *strings.Builder
	c       *tc.C
}

func (l errorLogRecorder) IsLevelEnabled(level logger.Level) bool {
	return false
}

func (l errorLogRecorder) Errorf(ctx context.Context, format string, args ...any) {
	l.c.Logf(format, args...)
	l.builder.WriteString(fmt.Sprintf(format, args...))
	l.builder.WriteString("\n")
}

func (s *transactionRunnerSuite) openSingleConnSQLite(c *tc.C) *sql.DB {
	c.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(c.MkDir(), "transactions.db"))
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(c.Context(), "CREATE TABLE replay (n INT)")
	c.Assert(err, tc.ErrorIsNil)
	return db
}

func cancelDuringCommit(c *tc.C, db *sql.DB, hookResult int) error {
	c.Helper()
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	// SQLite calls the hook from inside the driver's Commit. Returning zero
	// allows the commit to finish, while a non-zero result aborts it.
	conn, err := db.Conn(ctx)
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

	runner := txn.NewRetryingTxnRunner()
	err = runner.Txn(ctx, sqlair.NewDB(db), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, sqlair.MustPrepare("INSERT INTO replay VALUES (1)")).Run()
	})
	c.Assert(ctx.Err(), tc.ErrorIs, context.Canceled)
	return err
}

func checkReplayCount(c *tc.C, db *sql.DB, want int) {
	c.Helper()
	var count int
	err := db.QueryRowContext(c.Context(), "SELECT COUNT(*) FROM replay").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, want)
}

func (s *transactionRunnerSuite) createTable(c *tc.C) {
	_, err := s.DB().Exec("CREATE TEMP TABLE foo (id INT PRIMARY KEY, name VARCHAR(255))")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *transactionRunnerSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.clock = NewMockClock(ctrl)

	return ctrl
}

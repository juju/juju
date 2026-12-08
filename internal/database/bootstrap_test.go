// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/mattn/go-sqlite3"

	"github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/internal/database/app"
	"github.com/juju/juju/internal/database/client"
	"github.com/juju/juju/internal/database/txn"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
)

type bootstrapSuite struct {
	testhelpers.IsolationSuite
}

func TestBootstrapSuite(t *testing.T) {
	tc.Run(t, &bootstrapSuite{})
}

func (s *bootstrapSuite) TestBootstrapSuccess(c *tc.C) {
	const bootstrapAddress = "10.0.0.1"
	mgr := &testNodeManager{c: c}

	// check tests the variadic operation functionality
	// and ensures that bootstrap applied the DDL.
	check := func(ctx context.Context, controller, model database.TxnRunner) error {
		return controller.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, "SELECT COUNT(*) FROM lease_type")
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()

			if !rows.Next() {
				return errors.New("no rows in lease_type")
			}

			var count int
			err = rows.Scan(&count)
			if err != nil {
				return err
			}

			if count != 3 {
				return fmt.Errorf("expected 3 rows, got %d", count)
			}

			// Ensure we have a nodeID in the controller node.
			row := tx.QueryRowContext(ctx, "SELECT controller_id, dqlite_node_id, dqlite_bind_address FROM controller_node")
			var controllerID, nodeID uint64
			var bindAddress string
			err = row.Scan(&controllerID, &nodeID, &bindAddress)
			if err != nil {
				return err
			}

			if controllerID != 0 {
				return fmt.Errorf("expected controller_id to be 0, got %d", controllerID)
			}
			if nodeID == 0 {
				return fmt.Errorf("expected dqlite_node_id to be non-zero")
			}
			if bindAddress != bootstrapAddress {
				return fmt.Errorf(
					"expected dqlite_bind_address to be %q", bootstrapAddress,
				)
			}

			return nil
		})
	}

	err := BootstrapDqlite(
		c.Context(), mgr, bootstrapAddress, tc.Must0(c, coremodel.NewUUID),
		loggertesting.WrapCheckLog(c), check,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(mgr.addressOption, tc.Equals, bootstrapAddress)
	c.Check(mgr.tlsOptionCalled, tc.IsTrue)
}

func (s *bootstrapSuite) TestBootstrapNoAddress(c *tc.C) {
	mgr := &testNodeManager{c: c}

	err := BootstrapDqlite(
		c.Context(), mgr, "", tc.Must0(c, coremodel.NewUUID),
		loggertesting.WrapCheckLog(c),
	)
	c.Check(err, tc.ErrorMatches, "Dqlite bootstrap address not found")
}

func (s *bootstrapSuite) TestBootstrapOperationsStopOnFailure(c *tc.C) {
	mgr := &testNodeManager{c: c}
	expected := errors.New("seed failed")
	var modelRunner database.TxnRunner
	seed := func(ctx context.Context, controller, model database.TxnRunner) error {
		modelRunner = model
		return model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO model_config (key, value) VALUES ('name', 'controller')`)
			return err
		})
	}
	fail := func(ctx context.Context, controller, model database.TxnRunner) error {
		var name string
		err := model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT value FROM model_config WHERE key = 'name'`).Scan(&name)
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(name, tc.Equals, "controller")
		return expected
	}
	notRun := func(context.Context, database.TxnRunner, database.TxnRunner) error {
		c.Fatal("seed operation ran after a failure")
		return nil
	}

	err := BootstrapDqlite(
		c.Context(), mgr, "10.0.0.1", tc.Must0(c, coremodel.NewUUID),
		loggertesting.WrapCheckLog(c), seed, fail, notRun,
	)
	c.Check(err, tc.ErrorIs, expected)
	c.Check(err, tc.ErrorMatches, "running bootstrap operation at index 1: seed failed")
	c.Assert(modelRunner, tc.NotNil)
	err = modelRunner.StdTxn(c.Context(), func(context.Context, *sql.Tx) error {
		return errors.New("model database remained usable after bootstrap failed")
	})
	c.Check(err, tc.ErrorMatches, ".*database is closed.*")
}

func (s *bootstrapSuite) TestInsertControllerNodeIDPersistsHostname(c *tc.C) {
	db, err := sql.Open("sqlite3", ":memory:")
	c.Assert(err, tc.ErrorIsNil)
	defer func() {
		c.Assert(db.Close(), tc.ErrorIsNil)
	}()

	_, err = db.Exec(`CREATE TABLE controller_node (
		controller_id TEXT PRIMARY KEY,
		dqlite_node_id TEXT NOT NULL,
		dqlite_bind_address TEXT NOT NULL
	)`)
	c.Assert(err, tc.ErrorIsNil)

	runner := &txnRunner{db: db}
	err = InsertControllerNodeID(
		c.Context(), runner, 42,
		"controller-0.controller-service-endpoints.test.svc.cluster.local",
	)
	c.Assert(err, tc.ErrorIsNil)

	var address string
	err = db.QueryRow(
		"SELECT dqlite_bind_address FROM controller_node WHERE controller_id = '0'",
	).Scan(&address)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(
		address, tc.Equals,
		"controller-0.controller-service-endpoints.test.svc.cluster.local",
	)
}

type testNodeManager struct {
	c               *tc.C
	dataDir         string
	port            int
	addressOption   string
	tlsOptionCalled bool
}

func (f *testNodeManager) EnsureDataDir() (string, error) {
	if f.dataDir == "" {
		f.dataDir = f.c.MkDir()
	}
	return f.dataDir, nil
}

func (f *testNodeManager) WithAddressOption(address string) app.Option {
	f.addressOption = address
	if f.port == 0 {
		l, err := net.Listen("tcp", ":0")
		f.c.Assert(err, tc.ErrorIsNil)
		f.c.Assert(l.Close(), tc.ErrorIsNil)
		f.port = l.Addr().(*net.TCPAddr).Port
	}
	// Bind the test Dqlite app to loopback so the provider address under test
	// does not need to exist on the host running the test.
	return app.WithAddress(fmt.Sprintf("127.0.0.1:%d", f.port))
}

func (f *testNodeManager) WithLogFuncOption() app.Option {
	return app.WithLogFunc(func(_ client.LogLevel, msg string, args ...any) {
		f.c.Logf(msg, args...)
	})
}

func (f *testNodeManager) WithTracingOption() app.Option {
	return app.WithTracing(client.LogNone)
}

func (f *testNodeManager) WithTLSOption() (app.Option, error) {
	f.tlsOptionCalled = true
	listen, dial, err := dqliteTLSConfig(
		jujutesting.CACert, jujutesting.ServerCert, jujutesting.ServerKey,
	)
	if err != nil {
		return nil, err
	}
	return app.WithTLS(listen, dial), nil
}

func (s *bootstrapSuite) TestInsertControllerNodeIDUnsignedRange(c *tc.C) {
	for _, nodeID := range []uint64{
		0, 42, 1 << 63, 0x2dc171858c3155be, math.MaxUint64,
	} {
		c.Logf("node ID %d", nodeID)

		db, err := sql.Open("sqlite3", ":memory:")
		c.Assert(err, tc.ErrorIsNil)

		_, err = db.Exec(`CREATE TABLE controller_node (
			controller_id TEXT PRIMARY KEY,
			dqlite_node_id TEXT NOT NULL,
			dqlite_bind_address TEXT NOT NULL
		)`)
		c.Assert(err, tc.ErrorIsNil)

		err = InsertControllerNodeID(
			c.Context(), &txnRunner{db: db}, nodeID, "127.0.0.1",
		)
		c.Assert(err, tc.ErrorIsNil)

		var stored, storedType string
		err = db.QueryRow(
			"SELECT dqlite_node_id, typeof(dqlite_node_id) FROM controller_node",
		).Scan(&stored, &storedType)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(stored, tc.Equals, strconv.FormatUint(nodeID, 10))
		c.Check(storedType, tc.Equals, "text")
		c.Assert(db.Close(), tc.ErrorIsNil)
	}
}

func (s *bootstrapSuite) TestRecoveryModelDatabaseScope(c *tc.C) {
	ctx := c.Context()
	app := &testInitialisationApp{c: c}
	session := &DqliteSession{app: app, logger: loggertesting.WrapCheckLog(c)}
	defer session.close(ctx)

	for i, replayErr := range []error{nil, errors.New("replay failed")} {
		modelUUID := tc.Must0(c, coremodel.NewUUID).String()
		var dying <-chan struct{}
		err := session.WithModelDatabase(ctx, modelUUID, func(runner database.TxnRunner) error {
			dying = runner.Dying()
			select {
			case <-dying:
				c.Fatal("recovery database closed inside the callback")
			default:
			}
			return runner.StdTxn(ctx, func(context.Context, *sql.Tx) error {
				return replayErr
			})
		})
		c.Check(err, tc.ErrorIs, replayErr)
		c.Assert(app.databases, tc.HasLen, i+1)
		c.Check(app.databases[i].PingContext(ctx), tc.ErrorMatches, "sql: database is closed")
		select {
		case <-dying:
		default:
			c.Fatal("recovery database lifetime outlasted the callback")
		}
	}
}

func (s *bootstrapSuite) TestRecoveryModelDatabaseRetriesAndUsesCallerDeadline(c *tc.C) {
	ctx, cancel := context.WithTimeout(c.Context(), time.Hour)
	defer cancel()
	wantDeadline, _ := ctx.Deadline()

	app := &testInitialisationApp{c: c}
	session := &DqliteSession{app: app, logger: loggertesting.WrapCheckLog(c)}
	defer session.close(ctx)

	modelUUID := tc.Must0(c, coremodel.NewUUID).String()
	var txnAttempts, stdTxnAttempts atomic.Int64
	var gotDeadline time.Time
	var hasDeadline bool

	err := session.WithModelDatabase(ctx, modelUUID, func(runner database.TxnRunner) error {
		err := runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			gotDeadline, hasDeadline = ctx.Deadline()
			if txnAttempts.Add(1) < 3 {
				return sqlite3.ErrBusy
			}
			return nil
		})
		if err != nil {
			return err
		}
		return runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if stdTxnAttempts.Add(1) < 2 {
				return sqlite3.ErrBusy
			}
			return nil
		})
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(txnAttempts.Load(), tc.Equals, int64(3))
	c.Check(stdTxnAttempts.Load(), tc.Equals, int64(2))
	c.Check(hasDeadline, tc.IsTrue)
	c.Check(gotDeadline, tc.Equals, wantDeadline)
}

func (s *bootstrapSuite) TestRecoveryModelDatabaseRetryCapAndRollback(c *tc.C) {
	ctx := c.Context()
	app := &testInitialisationApp{c: c}
	session := &DqliteSession{app: app, logger: loggertesting.WrapCheckLog(c)}
	defer session.close(ctx)

	modelUUID := tc.Must0(c, coremodel.NewUUID).String()
	err := session.WithModelDatabase(ctx, modelUUID, func(runner database.TxnRunner) error {
		var retryAttempts atomic.Int64
		err := runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO model_config (key, value) VALUES ('k', 'v')`); err != nil {
				return err
			}
			if retryAttempts.Add(1) < 3 {
				return sqlite3.ErrBusy
			}
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(retryAttempts.Load(), tc.Equals, int64(3))

		var rows int
		err = runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM model_config WHERE key = 'k'`).Scan(&rows)
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(rows, tc.Equals, 1)

		var persistentAttempts atomic.Int64
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			persistentAttempts.Add(1)
			return sqlite3.ErrBusy
		})
		c.Check(err, tc.ErrorMatches, "attempt count exceeded: .*")
		c.Check(persistentAttempts.Load(), tc.Equals, int64(txn.DefaultMaxAttempts))

		fatalErr := errors.New("fatal replay failure")
		var fatalAttempts atomic.Int64
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			fatalAttempts.Add(1)
			return fatalErr
		})
		c.Check(err, tc.ErrorIs, fatalErr)
		c.Check(fatalAttempts.Load(), tc.Equals, int64(1))
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *bootstrapSuite) TestRetryingDBRunnerCancelledDuringBackoffReturnsContextError(c *tc.C) {
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()

	db, err := sql.Open("sqlite3", ":memory:")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })

	runner := &retryingDBRunner{
		db: sqlair.NewDB(db),
		runner: txn.NewRetryingTxnRunner(
			txn.WithTimeout(0),
			txn.WithQueryTracing(false),
			txn.WithRetryStrategy(txn.NewRetryStrategy(
				&cancelOnAfterClock{cancel: cancel},
				loggertesting.WrapCheckLog(c),
				txn.RetryOptions{MaxDuration: 0},
			)),
		),
		dying: c.Context().Done(),
	}

	var attempts atomic.Int64
	err = runner.Txn(ctx, func(context.Context, *sqlair.TX) error {
		attempts.Add(1)
		return sqlite3.ErrBusy
	})
	c.Assert(err, tc.ErrorIs, context.Canceled)
	c.Check(attempts.Load(), tc.Equals, int64(1))
}

type cancelOnAfterClock struct {
	clock.Clock
	cancel context.CancelFunc
}

func (c *cancelOnAfterClock) Now() time.Time {
	return time.Now()
}

func (c *cancelOnAfterClock) After(time.Duration) <-chan time.Time {
	c.cancel()
	return make(chan time.Time)
}

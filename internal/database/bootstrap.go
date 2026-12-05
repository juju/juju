// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package database

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/canonical/sqlair"

	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/internal/database/app"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
)

// BootstrapNodeManager is an interface for managing the bootstrap of a Dqlite
// node.
type BootstrapNodeManager interface {
	// EnsureDataDir ensures that a directory for Dqlite data exists at
	// a path determined by the agent config, then returns that path.
	EnsureDataDir() (string, error)

	// WithAddressOption returns a Dqlite application Option for binding to the
	// supplied address.
	WithAddressOption(string) app.Option

	// WithTLSOption returns a Dqlite application Option for TLS encryption
	// of traffic between clients and clustered application nodes.
	WithTLSOption() (app.Option, error)

	// WithLogFuncOption returns a Dqlite application Option
	// that will proxy Dqlite log output via this factory's
	// logger where the level is recognised.
	WithLogFuncOption() app.Option

	// WithTracingOption returns a Dqlite application Option
	// that will enable tracing of Dqlite operations.
	WithTracingOption() app.Option
}

// BootstrapOpt is a function run when bootstrapping a database,
// used to insert initial data into the model.
type BootstrapOpt func(
	ctx context.Context,
	controller, model coredatabase.TxnRunner,
) error

// BootstrapDqlite opens a new database for the controller, and runs the
// DDL to create its schema. The bind address is both the local Dqlite listen
// identity and the address persisted for peers.
//
// It accepts an optional list of functions to perform operations on the
// controller database.
func BootstrapDqlite(
	ctx context.Context,
	mgr BootstrapNodeManager,
	bindAddress string,
	uuid model.UUID,
	logger logger.Logger,
	opts ...BootstrapOpt,
) error {
	return withControllerDatabase(ctx, mgr, bindAddress, logger,
		func(ctx context.Context, session *DqliteSession, controller coredatabase.TxnRunner) error {
			// The controller node must exist before the seed operations run,
			// as it is required for referential integrity.
			if err := InsertControllerNodeID(ctx, controller, session.NodeID(), session.BindAddress()); err != nil {
				return errors.Errorf("inserting controller node ID: %w", err)
			}

			model, err := session.OpenDatabase(ctx, uuid.String(), schema.ModelDDL())
			if err != nil {
				return errors.Errorf("running model migration: %w", err)
			}

			for i, op := range opts {
				if err := op(ctx, controller, model); err != nil {
					return errors.Errorf("running bootstrap operation at index %d: %w", i, err)
				}
			}

			return nil
		})
}

// ControllerNodeService records the Dqlite identity of a controller.
type ControllerNodeService interface {
	AddDqliteNode(ctx context.Context, controllerID string, nodeID uint64, bindAddress string) error
}

// ReplayFunc loads the controller and model databases in the recovery session.
// The controller runner is valid only for the duration of the callback.
type ReplayFunc func(context.Context, *DqliteSession, *txn.RecoveryRunner) error

// RecoverDqlite opens the replacement controller database, adds its
// controller node row, then calls replay within the same Dqlite session.
func RecoverDqlite(
	ctx context.Context,
	mgr BootstrapNodeManager,
	newControllerNodeService func(coredatabase.TxnRunner) ControllerNodeService,
	bindAddress string,
	machineName string,
	logger logger.Logger,
	replay ReplayFunc,
) error {
	return WithDqlite(ctx, mgr, bindAddress, logger, func(ctx context.Context, session *DqliteSession) error {
		return session.withRecoveryDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL(),
			func(controller *recoveryDatabase) error {
				nodes := newControllerNodeService(controller)
				if err := nodes.AddDqliteNode(
					ctx, machineName, session.NodeID(), session.BindAddress(),
				); err != nil {
					return errors.Capture(err)
				}
				return replay(ctx, session, controller.RecoveryRunner)
			})
	})
}

// WithRecoveryModelDatabase applies the model schema and opens its database
// for one replay. The runner is valid only during fn.
func (s *DqliteSession) WithRecoveryModelDatabase(
	ctx context.Context, modelUUID string, fn func(*txn.RecoveryRunner) error,
) error {
	return s.withRecoveryDatabase(ctx, modelUUID, schema.ModelDDL(), func(db *recoveryDatabase) error {
		return fn(db.RecoveryRunner)
	})
}

func (s *DqliteSession) withRecoveryDatabase(
	ctx context.Context, namespace string, schema Schema, fn func(*recoveryDatabase) error,
) error {
	db, err := s.openDatabase(ctx, namespace)
	if err != nil {
		return errors.Errorf("opening recovery database: %w", err)
	}
	defer s.closeDatabase(ctx, db)

	runner := &recoveryDatabase{RecoveryRunner: txn.NewRecoveryRunner(db), dying: make(chan struct{})}
	defer close(runner.dying)
	if err := NewDBMigration(runner, s.logger, schema).Apply(ctx); err != nil {
		return errors.Errorf("applying recovery schema: %w", err)
	}
	return fn(runner)
}

// recoveryDatabase supplies the session lifetime to schema and node services
// that consume a core database.TxnRunner.
type recoveryDatabase struct {
	*txn.RecoveryRunner
	dying chan struct{}
}

func (db *recoveryDatabase) Dying() <-chan struct{} {
	return db.dying
}

// withControllerDatabase runs fn inside a Dqlite initialisation session,
// with the controller database open and its schema applied.
func withControllerDatabase(
	ctx context.Context,
	mgr BootstrapNodeManager,
	bindAddress string,
	logger logger.Logger,
	fn func(ctx context.Context, session *DqliteSession, controller coredatabase.TxnRunner) error,
) error {
	return errors.Capture(WithDqlite(ctx, mgr, bindAddress, logger,
		func(ctx context.Context, session *DqliteSession) error {
			controller, err := session.OpenDatabase(
				ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return errors.Errorf("running controller migration: %w", err)
			}
			return fn(ctx, session, controller)
		}))
}

// InsertControllerNodeID inserts the node ID of the controller node
// into the controller_node table.
// Dqlite node IDs are derived from a hash, so they span the full uint64
// range and may have the high bit set. SQLite integers are signed 64-bit and
// database/sql refuses to bind such uint64 values, so the ID is stored as a
// decimal string in a TEXT column rather than as an INT.
func InsertControllerNodeID(
	ctx context.Context, runner coredatabase.TxnRunner, nodeID uint64, bindAddress string,
) error {
	q := `
INSERT INTO controller_node (controller_id, dqlite_node_id, dqlite_bind_address)
VALUES ('0', $1, $2);`
	return runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(
			ctx, q, strconv.FormatUint(nodeID, 10), bindAddress,
		)
		if err != nil {
			return errors.Capture(err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return errors.Capture(err)
		}
		if affected != 1 {
			return errors.Errorf("expected 1 row affected, got %d", affected)
		}
		return nil
	})
}

// txnRunner is the simplest implementation of TxnRunner, wrapping a
// sql.DB reference. It is recruited to run the bootstrap DB migration,
// where we do not yet have access to a transaction runner sourced from
// dbaccessor worker.
type txnRunner struct {
	db *sql.DB
}

func (r *txnRunner) Txn(ctx context.Context, f func(context.Context, *sqlair.TX) error) error {
	return errors.Capture(Txn(ctx, sqlair.NewDB(r.db), f))
}

func (r *txnRunner) StdTxn(ctx context.Context, f func(context.Context, *sql.Tx) error) error {
	return errors.Capture(StdTxn(ctx, r.db, f))
}

func (r *txnRunner) Dying() <-chan struct{} {
	return make(<-chan struct{})
}

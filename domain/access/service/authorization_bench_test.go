// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/openfga/openfga/pkg/storage"

	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/domain/access/service"
	"github.com/juju/juju/domain/access/state"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/app"
	"github.com/juju/juju/internal/uuid"
)

const readStore = "test-store"

// BenchmarkOpenFGABroadRead measures the latency and allocations of an
// unfiltered read of 1,000 tuples from one store, including materialising the
// rows, converting them to OpenFGA tuples, and consuming the iterator.
func BenchmarkOpenFGABroadRead(b *testing.B) {
	reader, db := newAuthorizationBenchmarkReader(b)
	ctx := b.Context()
	_, err := db.ExecContext(ctx, `
WITH RECURSIVE ids AS (
    SELECT 1 AS id
    UNION ALL SELECT i.id + 1 AS id FROM ids AS i WHERE i.id < 1000
)
INSERT INTO openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id,
                           user_relation, user_type, ulid)
SELECT ?, 'offer', printf('offer-%d', i.id), 'read', 'user', 'alice', '', 'user', printf('%026d', i.id)
FROM ids AS i`, readStore)
	if err != nil {
		b.Fatal(err)
	}
	benchmarkOpenFGARead(b, reader, storage.ReadFilter{}, 1000)
}

// BenchmarkOpenFGAParentRead measures the lookup used during inherited access
// checks: finding an offer's parent model when the same offer also has 4,096
// direct read grants. This shows the cost of the lookup on a heavily shared
// offer.
func BenchmarkOpenFGAParentRead(b *testing.B) {
	reader, db := newAuthorizationBenchmarkReader(b)
	ctx := b.Context()
	_, err := db.ExecContext(ctx, `
WITH RECURSIVE ids AS (
    SELECT 1 AS id
    UNION ALL SELECT i.id + 1 AS id FROM ids AS i WHERE i.id < 4096
)
INSERT INTO openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id,
                           user_relation, user_type, ulid)
SELECT ?, 'offer', 'offer-a', 'read', 'user', printf('user-%d', i.id), '', 'user', printf('%026d', i.id)
FROM ids AS i
UNION ALL
SELECT ?, 'offer', 'offer-a', 'parent_model', 'model', 'model-a', '', 'user', '00000000000000000000000000'`,
		readStore, readStore)
	if err != nil {
		b.Fatal(err)
	}
	benchmarkOpenFGARead(b, reader, storage.ReadFilter{
		Object: "offer:offer-a", Relation: "parent_model", User: "model:",
	}, 1)
}

func benchmarkOpenFGARead(b *testing.B, reader *service.AuthorizationService, filter storage.ReadFilter, want int) {
	b.Helper()
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		iter, err := reader.Read(ctx, readStore, filter, storage.ReadOptions{})
		if err != nil {
			b.Fatal(err)
		}
		for range want {
			if _, err := iter.Next(ctx); err != nil {
				iter.Stop()
				b.Fatal(err)
			}
		}
		iter.Stop()
	}
}

func newAuthorizationBenchmarkReader(b *testing.B) (*service.AuthorizationService, *sql.DB) {
	b.Helper()
	ctx := b.Context()
	node, err := app.New(b.TempDir(), app.WithAddress("@"+uuid.MustNewUUID().String()))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = node.Close() })
	if err := node.Ready(ctx); err != nil {
		b.Fatal(err)
	}
	db, err := node.Open(ctx, "controller")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	runner := authorizationBenchmarkRunner{db: sqlair.NewDB(db)}
	if _, err := schema.ControllerDDL().Ensure(ctx, runner); err != nil {
		b.Fatal(err)
	}
	reader := service.NewAuthorizationService(state.NewAuthorizationState(func(context.Context) (coredatabase.TxnRunner, error) {
		return runner, nil
	}))
	return reader, db
}

type authorizationBenchmarkRunner struct{ db *sqlair.DB }

func (r authorizationBenchmarkRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	return database.Txn(ctx, r.db, fn)
}

func (r authorizationBenchmarkRunner) StdTxn(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	return database.StdTxn(ctx, r.db.PlainDB(), fn)
}

func (authorizationBenchmarkRunner) Dying() <-chan struct{} { return nil }

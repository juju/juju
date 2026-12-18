// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"
	"github.com/openfga/openfga/pkg/tuple"

	coredatabase "github.com/juju/juju/core/database"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/internal"
	schematesting "github.com/juju/juju/domain/schema/testing"
)

const readStore = "test-store"

type authorizationStateSuite struct {
	schematesting.ControllerSuite
	st *AuthorizationState
}

func TestAuthorizationStateSuite(t *testing.T) {
	tc.Run(t, &authorizationStateSuite{})
}

func (s *authorizationStateSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)
	s.st = NewAuthorizationState(s.TxnRunnerFactory())
}

func (s *authorizationStateSuite) TestGetTuplesPartialFilters(c *tc.C) {
	s.insert(c, readStore, 1, "offer:a", "read", "group:ops#member", "", nil)
	s.insert(c, readStore, 2, "offer:b", "read", "group:ops#owner", "", nil)
	s.insert(c, readStore, 3, "model:b", "read", "group:ops#owner", "", nil)
	s.insert(c, readStore, 4, "offer:b", "read", "group:dev#member", "", nil)
	s.insert(c, "other-store", 1, "offer:b", "read", "group:ops#member", "", nil)

	ctx := c.Context()
	rows, err := s.st.GetTuples(ctx, readStore, internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			Subject:    internal.TupleSubject{ObjectType: "group", ObjectID: "ops"},
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.SameContents, []string{
		"offer:a#read@group:ops#member",
		"offer:b#read@group:ops#owner",
	})

	rows, err = s.st.GetTuples(ctx, readStore, internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "b",
			Subject:    internal.TupleSubject{ObjectType: "group", ObjectID: "ops", Relation: "owner"},
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.DeepEquals, []string{"offer:b#read@group:ops#owner"})

	rows, err = s.st.GetTuples(ctx, readStore, internal.TupleFilter{}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rows, tc.HasLen, 4)
}

func (s *authorizationStateSuite) TestGetTuplesParentWithSubjectTypeFilter(c *tc.C) {
	s.insert(c, readStore, 1, "offer:a", "parent_model", "model:parent", "", nil)
	s.insert(c, readStore, 2, "offer:a", "parent_model", "model:conditional", "active", nil)
	s.insert(c, readStore, 3, "offer:a", "parent_model", "controller:parent", "", nil)
	s.insert(c, readStore, 4, "offer:a", "read", "model:parent", "", nil)
	s.insert(c, readStore, 5, "offer:b", "parent_model", "model:parent", "", nil)
	s.insert(c, "other-store", 1, "offer:a", "parent_model", "model:other", "", nil)

	rows, err := s.st.GetTuples(c.Context(), readStore, internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "a",
			Relation:   "parent_model",
			Subject:    internal.TupleSubject{ObjectType: "model"},
		},
		Conditions: []string{""},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.DeepEquals, []string{"offer:a#parent_model@model:parent"})
}

func (s *authorizationStateSuite) TestGetTupleExactAndCondition(c *tc.C) {
	ctx := c.Context()
	data := []byte{0x0a, 0x0b, 0x0c}
	s.insert(c, readStore, 1, "offer:a", "read", "group:ops#member", "active", data)
	s.insert(c, readStore, 2, "offer:a", "read", "group:ops#owner", "", nil)
	s.insert(c, readStore, 3, "offer:a", "read", "user:alice", "", nil)

	filter := internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "a",
			Relation:   "read",
			Subject:    internal.TupleSubject{ObjectType: "group", ObjectID: "ops", Relation: "member"},
		},
		Conditions: []string{"active"},
	}
	got, err := s.st.GetTuple(ctx, readStore, filter, string(tuple.UserSet))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuple(got), tc.Equals, "offer:a#read@group:ops#member")
	c.Check(got.ConditionName, tc.Equals, "active")
	c.Check(got.ConditionContext, tc.DeepEquals, data)
	c.Check(got.ULID, tc.Equals, tupleULID(1))
	c.Check(got.InsertedAt, tc.DeepEquals, time.Date(2026, 12, 9, 9, 0, 0, 123000000, time.UTC))

	// Verify rows inserted with the schema's default TIMESTAMP expression also
	// scan cleanly into time.Time.
	_, err = s.DB().ExecContext(ctx, `
INSERT INTO openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id,
                           user_relation, user_type, condition_name, condition_context, ulid)
VALUES (?, 'offer', 'default-ts', 'read', 'user', 'bob', '', 'user', '', NULL, ?)`,
		readStore, tupleULID(99))
	c.Assert(err, tc.ErrorIsNil)
	gotDefault, err := s.st.GetTuple(ctx, readStore, internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "default-ts",
			Relation:   "read",
			Subject:    internal.TupleSubject{ObjectType: "user", ObjectID: "bob"},
		},
	}, string(tuple.User))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotDefault.InsertedAt.IsZero(), tc.IsFalse)

	filter.Conditions = []string{""}
	_, err = s.st.GetTuple(ctx, readStore, filter, string(tuple.UserSet))
	c.Check(err, tc.ErrorIs, accesserrors.TupleNotFound)

	filter.Key.Subject = internal.TupleSubject{ObjectType: "group", ObjectID: "ops"}
	_, err = s.st.GetTuple(ctx, readStore, filter, string(tuple.User))
	c.Check(err, tc.ErrorIs, accesserrors.TupleNotFound)

	filter.Key.Subject = internal.TupleSubject{ObjectType: "user", ObjectID: "alice"}
	got, err = s.st.GetTuple(ctx, readStore, filter, string(tuple.User))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got.ConditionName, tc.Equals, "")
	c.Check(got.ConditionContext, tc.HasLen, 0)
}

func (s *authorizationStateSuite) TestGetTuplesPagination(c *tc.C) {
	ctx := c.Context()
	for i, relation := range []string{"read", "write", "read", "read", "write"} {
		s.insert(c, readStore, i+1, fmt.Sprintf("offer:%d", i+1), relation, "user:*", "", nil)
	}
	s.insert(c, "other-store", 3, "offer:outside", "read", "user:*", "", nil)

	filter := internal.TupleFilter{
		Key:        internal.TupleKey{ObjectType: "offer", Relation: "read"},
		Conditions: []string{""},
	}
	rows, err := s.st.GetTuples(ctx, readStore, filter, &internal.TuplePage{Limit: 3})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(rows, tc.HasLen, 3)
	c.Check(rows[0].Key.ObjectID, tc.Equals, "1")
	c.Check(rows[1].Key.ObjectID, tc.Equals, "3")
	c.Check(rows[2].Key.ObjectID, tc.Equals, "4")
	c.Check(rows[2].ULID, tc.Equals, tupleULID(4))

	rows, err = s.st.GetTuples(ctx, readStore, filter, &internal.TuplePage{From: tupleULID(4), Limit: 3})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(rows, tc.HasLen, 1)
	c.Check(rows[0].Key.ObjectID, tc.Equals, "4")

	rows, err = s.st.GetTuples(ctx, readStore, filter, &internal.TuplePage{Limit: 0})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rows, tc.HasLen, 0)
}

func (s *authorizationStateSuite) TestGetUsersetTuples(c *tc.C) {
	s.insert(c, readStore, 1, "offer:a", "read", "user:*", "", nil)
	s.insert(c, readStore, 2, "offer:a", "read", "group:ops#member", "active", nil)
	s.insert(c, readStore, 3, "offer:a", "read", "group:ops#owner", "", nil)
	s.insert(c, readStore, 4, "offer:a", "read", "group:*", "", nil)
	s.insert(c, readStore, 5, "offer:a", "read", "user:alice", "", nil)
	s.insert(c, readStore, 6, "offer:b", "read", "group:dev#member", "", nil)
	s.insert(c, readStore, 7, "model:b", "read", "group:dev#member", "", nil)

	ctx := c.Context()
	filter := internal.TupleFilter{
		Key: internal.TupleKey{ObjectType: "offer", ObjectID: "a", Relation: "read"},
	}
	rows, err := s.st.GetUsersetTuples(ctx, readStore, filter, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rows, tc.HasLen, 4)

	restrictions := []internal.UsersetRestriction{
		{ObjectType: "user", Wildcard: true},
		{ObjectType: "group", Relation: "member"},
	}
	rows, err = s.st.GetUsersetTuples(ctx, readStore, filter, restrictions)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.SameContents, []string{
		"offer:a#read@user:*",
		"offer:a#read@group:ops#member",
	})

	filter.Conditions = []string{"active"}
	rows, err = s.st.GetUsersetTuples(ctx, readStore, filter, restrictions)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.DeepEquals, []string{"offer:a#read@group:ops#member"})

	filter.Key.ObjectID = ""
	filter.Conditions = []string{"active", ""}
	rows, err = s.st.GetUsersetTuples(ctx, readStore, filter, restrictions)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.SameContents, []string{
		"offer:a#read@user:*",
		"offer:a#read@group:ops#member",
		"offer:b#read@group:dev#member",
	})
}

func (s *authorizationStateSuite) TestGetTuplesBySubjects(c *tc.C) {
	s.insert(c, readStore, 1, "offer:z", "read", "user:*", "", nil)
	s.insert(c, readStore, 2, "offer:b", "read", "group:ops#member", "", nil)
	s.insert(c, readStore, 3, "offer:a", "read", "user:alice@external", "", nil)
	s.insert(c, readStore, 4, "offer:a", "read", "user:*", "", nil)
	s.insert(c, readStore, 5, "offer:c", "read", "group:ops#owner", "", nil)
	s.insert(c, readStore, 6, "offer:d", "read", "user:alice@external", "conditional", nil)
	s.insert(c, readStore, 7, "model:a", "read", "user:*", "", nil)

	ctx := c.Context()
	subjects := []internal.TupleSubject{
		{ObjectType: "group", ObjectID: "ops", Relation: "member"},
		{ObjectType: "user", ObjectID: "alice@external"},
		{ObjectType: "user", ObjectID: "*"},
		{ObjectType: "user", ObjectID: "*"},
	}
	objectIDs := []string{"a", "b", "c", "d"}
	rows, err := s.st.GetTuplesBySubjects(ctx, readStore, internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
		Subjects:   subjects,
		ObjectIDs:  objectIDs,
		Conditions: []string{""},
	})
	c.Assert(err, tc.ErrorIsNil)
	got := formatTuples(rows)
	c.Assert(got, tc.HasLen, 3)
	c.Check(got[:2], tc.SameContents, []string{"offer:a#read@user:*", "offer:a#read@user:alice@external"})
	c.Check(got[2], tc.Equals, "offer:b#read@group:ops#member")

	rows, err = s.st.GetTuplesBySubjects(ctx, readStore, internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
		Subjects:   []internal.TupleSubject{{ObjectType: "group", ObjectID: "ops"}},
		ObjectIDs:  objectIDs,
		Conditions: []string{""},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(formatTuples(rows), tc.DeepEquals, []string{
		"offer:b#read@group:ops#member",
		"offer:c#read@group:ops#owner",
	})

	rows, err = s.st.GetTuplesBySubjects(ctx, readStore, internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rows, tc.HasLen, 0)
}

// TestReadDiscardsFailedAttempt verifies that GetTuples and GetTuple do not
// leak results scanned during a failed or retried transaction attempt. It
// checks both a transaction that fails after scanning rows and a retried
// transaction whose second attempt sees the tuple deleted.
func (s *authorizationStateSuite) TestReadDiscardsFailedAttempt(c *tc.C) {
	s.insert(c, readStore, 1, "offer:a", "read", "user:alice", "", nil)
	failure := errors.New("read attempt failed after filling rows")
	runner := &retryReadRunner{TxnRunner: s.TxnRunner(), afterRead: func(ctx context.Context) error {
		return s.TxnRunner().StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "DELETE FROM openfga_tuple WHERE store_id = ?", readStore)
			return err
		})
	}, failure: failure}
	factory := func(context.Context) (coredatabase.TxnRunner, error) { return runner, nil }
	st := NewAuthorizationState(factory)

	rows, err := st.GetTuples(c.Context(), readStore, internal.TupleFilter{}, &internal.TuplePage{Limit: 10})
	c.Check(err, tc.ErrorIs, failure)
	c.Check(rows, tc.IsNil)

	runner.failure = nil
	rows, err = st.GetTuples(c.Context(), readStore, internal.TupleFilter{}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rows, tc.HasLen, 0)

	s.insert(c, readStore, 1, "offer:a", "read", "user:alice", "", nil)
	_, err = st.GetTuple(c.Context(), readStore, internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "a",
			Relation:   "read",
			Subject:    internal.TupleSubject{ObjectType: "user", ObjectID: "alice"},
		},
	}, string(tuple.User))
	c.Check(err, tc.ErrorIs, accesserrors.TupleNotFound)
}

// retryReadRunner wraps a TxnRunner to simulate transaction failures and
// retries after a read callback has already scanned rows. When failure is set,
// Txn runs fn once and then returns failure. Otherwise it runs fn, invokes
// afterRead to mutate state, and runs fn a second time.
type retryReadRunner struct {
	coredatabase.TxnRunner
	afterRead func(context.Context) error
	failure   error
}

func (r *retryReadRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	if err := r.TxnRunner.Txn(ctx, fn); err != nil {
		return err
	}
	if r.failure != nil {
		return r.failure
	}
	if err := r.afterRead(ctx); err != nil {
		return err
	}
	return r.TxnRunner.Txn(ctx, fn)
}

func (s *authorizationStateSuite) insert(c *tc.C, store string, id int, object, relation, subject, condition string, data []byte) {
	c.Helper()
	objType, objID := tuple.SplitObject(object)
	userType, userID, userRelation := tuple.ToUserParts(subject)
	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id,
                           user_relation, user_type, condition_name, condition_context, ulid, inserted_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '2026-12-09T09:00:00.123Z')`,
		store, objType, objID, relation, userType, userID, userRelation, string(tuple.GetUserTypeFromUser(subject)),
		condition, data, tupleULID(id))
	c.Assert(err, tc.ErrorIsNil)
}

func tupleULID(id int) string { return fmt.Sprintf("%026d", id) }

func formatTuple(t internal.Tuple) string {
	user := t.Key.Subject.ObjectType + ":" + t.Key.Subject.ObjectID
	if t.Key.Subject.Relation != "" {
		user += "#" + t.Key.Subject.Relation
	}
	return fmt.Sprintf("%s:%s#%s@%s", t.Key.ObjectType, t.Key.ObjectID, t.Key.Relation, user)
}

func formatTuples(rows []internal.Tuple) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = formatTuple(row)
	}
	return out
}

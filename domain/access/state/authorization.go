// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/canonical/sqlair"
	"github.com/openfga/openfga/pkg/tuple"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/domain"
	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/internal"
	"github.com/juju/juju/internal/errors"
)

// selectTupleRows projects openfga_tuple columns into tupleRow.
const selectTupleRows = `
SELECT (t.object_type, t.object_id, t.relation, t.user_object_type, t.user_object_id, t.user_relation,
        t.condition_name, t.condition_context, t.ulid, t.inserted_at) AS (&tupleRow.*)
FROM openfga_tuple AS t`

type tupleConditions []string
type tupleObjectIDs []string

type tupleQueryArgs struct {
	StoreID        string `db:"store_id"`
	ObjectType     string `db:"object_type"`
	ObjectID       string `db:"object_id"`
	Relation       string `db:"relation"`
	UserType       string `db:"user_type"`
	UserObjectType string `db:"user_object_type"`
	UserObjectID   string `db:"user_object_id"`
	UserRelation   string `db:"user_relation"`
	FromULID       string `db:"from_ulid"`
	RowLimit       int    `db:"row_limit"`
}

// AuthorizationState reads OpenFGA tuples from the controller database.
type AuthorizationState struct {
	*domain.StateBase
}

// NewAuthorizationState creates tuple state backed by the supplied controller
// database transaction runner.
func NewAuthorizationState(factory database.TxnRunnerFactory) *AuthorizationState {
	return &AuthorizationState{StateBase: domain.NewStateBase(factory)}
}

// GetTuples reads matching tuples. When page is non-nil, reads use ULID order
// with an optional inclusive continuation ULID and row limit (a Limit <= 0
// returns no rows); when page is nil, reads are unbounded and have no ordering
// guarantee.
func (st *AuthorizationState) GetTuples(ctx context.Context, store string, filter internal.TupleFilter, page *internal.TuplePage) ([]internal.Tuple, error) {
	if page != nil && page.Limit <= 0 {
		return nil, nil
	}

	var query strings.Builder
	query.WriteString(selectTupleRows)
	query.WriteString("\nWHERE t.store_id = $tupleQueryArgs.store_id")
	key := filter.Key
	args := tupleQueryArgs{
		StoreID:        store,
		ObjectType:     key.ObjectType,
		ObjectID:       key.ObjectID,
		Relation:       key.Relation,
		UserObjectType: key.Subject.ObjectType,
		UserObjectID:   key.Subject.ObjectID,
		UserRelation:   key.Subject.Relation,
	}
	if page != nil {
		args.FromULID = page.From
		args.RowLimit = page.Limit
	}
	appendEqualFilter(&query, "object_type", key.ObjectType)
	appendEqualFilter(&query, "object_id", key.ObjectID)
	appendEqualFilter(&query, "relation", key.Relation)
	appendEqualFilter(&query, "user_object_type", key.Subject.ObjectType)
	appendEqualFilter(&query, "user_object_id", key.Subject.ObjectID)
	appendEqualFilter(&query, "user_relation", key.Subject.Relation)

	inputs := []any{args}
	if len(filter.Conditions) > 0 {
		query.WriteString("\nAND t.condition_name IN ($tupleConditions[:])")
		inputs = append(inputs, tupleConditions(filter.Conditions))
	}
	if page != nil {
		if page.From != "" {
			query.WriteString("\nAND t.ulid >= $tupleQueryArgs.from_ulid")
		}
		query.WriteString("\nORDER BY t.ulid\nLIMIT $tupleQueryArgs.row_limit")
	}
	stmt, err := st.prepare(query.String(), true, inputs)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return st.readTupleRows(ctx, stmt, inputs...)
}

// GetTuple reads a tuple with an exact key and optional condition names.
// Returns [accesserrors.TupleNotFound] if no matching tuple exists.
func (st *AuthorizationState) GetTuple(ctx context.Context, store string, filter internal.TupleFilter, userType string) (internal.Tuple, error) {
	var query strings.Builder
	query.WriteString(selectTupleRows)
	query.WriteString(`
WHERE t.store_id = $tupleQueryArgs.store_id
AND t.object_type = $tupleQueryArgs.object_type
AND t.object_id = $tupleQueryArgs.object_id
AND t.relation = $tupleQueryArgs.relation
AND t.user_type = $tupleQueryArgs.user_type
AND t.user_object_type = $tupleQueryArgs.user_object_type
AND t.user_object_id = $tupleQueryArgs.user_object_id
AND t.user_relation = $tupleQueryArgs.user_relation`)
	key := filter.Key
	inputs := []any{tupleQueryArgs{
		StoreID:        store,
		ObjectType:     key.ObjectType,
		ObjectID:       key.ObjectID,
		Relation:       key.Relation,
		UserType:       userType,
		UserObjectType: key.Subject.ObjectType,
		UserObjectID:   key.Subject.ObjectID,
		UserRelation:   key.Subject.Relation,
	}}
	if len(filter.Conditions) > 0 {
		query.WriteString("\nAND t.condition_name IN ($tupleConditions[:])")
		inputs = append(inputs, tupleConditions(filter.Conditions))
	}
	stmt, err := st.prepare(query.String(), true, inputs)
	if err != nil {
		return internal.Tuple{}, errors.Capture(err)
	}
	return st.readTupleRow(ctx, stmt, inputs...)
}

// GetUsersetTuples reads usersets and wildcards, optionally restricted by
// subject type and relation or by subject type and wildcard.
func (st *AuthorizationState) GetUsersetTuples(ctx context.Context, store string, filter internal.TupleFilter, restrictions []internal.UsersetRestriction) ([]internal.Tuple, error) {
	var query strings.Builder
	query.WriteString(selectTupleRows)
	query.WriteString("\nWHERE t.store_id = $tupleQueryArgs.store_id AND t.user_type = 'userset'")
	key := filter.Key
	args := tupleQueryArgs{
		StoreID:    store,
		ObjectType: key.ObjectType,
		ObjectID:   key.ObjectID,
		Relation:   key.Relation,
	}
	appendEqualFilter(&query, "object_type", key.ObjectType)
	appendEqualFilter(&query, "object_id", key.ObjectID)
	appendEqualFilter(&query, "relation", key.Relation)

	inputs := []any{args}
	if len(restrictions) > 0 {
		predicates := make(sqlair.M, len(restrictions)*2)
		query.WriteString("\nAND (")
		for i, restriction := range restrictions {
			if i > 0 {
				query.WriteString(" OR ")
			}
			idx := strconv.Itoa(i)
			predicates["type"+idx] = restriction.ObjectType
			query.WriteString("(t.user_object_type = $M.type")
			query.WriteString(idx)
			if restriction.Wildcard {
				query.WriteString(" AND t.user_object_id = $M.id")
				query.WriteString(idx)
				predicates["id"+idx] = tuple.Wildcard
			} else {
				query.WriteString(" AND t.user_relation = $M.relation")
				query.WriteString(idx)
				predicates["relation"+idx] = restriction.Relation
			}
			query.WriteByte(')')
		}
		query.WriteByte(')')
		inputs = append(inputs, predicates)
	}
	if len(filter.Conditions) > 0 {
		query.WriteString("\nAND t.condition_name IN ($tupleConditions[:])")
		inputs = append(inputs, tupleConditions(filter.Conditions))
	}
	// A variable number of userset predicates produces an unbounded number of
	// query shapes, so bypass StateBase statement caching when restrictions are
	// present.
	stmt, err := st.prepare(query.String(), len(restrictions) == 0, inputs)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return st.readTupleRows(ctx, stmt, inputs...)
}

// GetTuplesBySubjects reads tuples for the given subjects, object type and
// relation in ascending object ID order. An empty ObjectIDs slice is
// unrestricted.
func (st *AuthorizationState) GetTuplesBySubjects(ctx context.Context, store string, filter internal.TuplesBySubjectsFilter) ([]internal.Tuple, error) {
	if len(filter.Subjects) == 0 {
		return nil, nil
	}

	var query strings.Builder
	query.WriteString(selectTupleRows)
	query.WriteString(`
WHERE t.store_id = $tupleQueryArgs.store_id
AND t.object_type = $tupleQueryArgs.object_type
AND t.relation = $tupleQueryArgs.relation`)
	args := tupleQueryArgs{
		StoreID:    store,
		ObjectType: filter.ObjectType,
		Relation:   filter.Relation,
	}
	predicates := make(sqlair.M, len(filter.Subjects)*3)
	query.WriteString("\nAND (")
	for i, subject := range filter.Subjects {
		if i > 0 {
			query.WriteString(" OR ")
		}
		idx := strconv.Itoa(i)
		predicates["type"+idx] = subject.ObjectType
		predicates["id"+idx] = subject.ObjectID
		query.WriteString("(t.user_object_type = $M.type")
		query.WriteString(idx)
		query.WriteString(" AND t.user_object_id = $M.id")
		query.WriteString(idx)
		if subject.Relation != "" {
			query.WriteString(" AND t.user_relation = $M.relation")
			query.WriteString(idx)
			predicates["relation"+idx] = subject.Relation
		}
		query.WriteByte(')')
	}
	query.WriteByte(')')
	inputs := []any{args, predicates}
	if len(filter.ObjectIDs) > 0 {
		query.WriteString("\nAND t.object_id IN ($tupleObjectIDs[:])")
		inputs = append(inputs, tupleObjectIDs(filter.ObjectIDs))
	}
	if len(filter.Conditions) > 0 {
		query.WriteString("\nAND t.condition_name IN ($tupleConditions[:])")
		inputs = append(inputs, tupleConditions(filter.Conditions))
	}
	query.WriteString("\nORDER BY t.object_id")
	// A variable number of subject predicates produces an unbounded number of
	// query shapes, so bypass StateBase statement caching.
	stmt, err := st.prepare(query.String(), false, inputs)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return st.readTupleRows(ctx, stmt, inputs...)
}

func appendEqualFilter(query *strings.Builder, column, value string) {
	if value == "" {
		return
	}
	query.WriteString("\nAND t.")
	query.WriteString(column)
	query.WriteString(" = $tupleQueryArgs.")
	query.WriteString(column)
}

func (st *AuthorizationState) prepare(query string, cache bool, inputs []any) (*sqlair.Statement, error) {
	samples := make([]any, len(inputs)+1)
	copy(samples, inputs)
	samples[len(inputs)] = tupleRow{}
	if cache {
		return st.Prepare(query, samples...)
	}
	return sqlair.Prepare(query, samples...)
}

func (st *AuthorizationState) readTupleRow(ctx context.Context, stmt *sqlair.Statement, inputs ...any) (internal.Tuple, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return internal.Tuple{}, errors.Capture(err)
	}
	var row tupleRow
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		row = tupleRow{}
		err := tx.Query(ctx, stmt, inputs...).Get(&row)
		if errors.Is(err, sqlair.ErrNoRows) {
			return accesserrors.TupleNotFound
		}
		return errors.Capture(err)
	})
	if errors.Is(err, accesserrors.TupleNotFound) {
		return internal.Tuple{}, err
	}
	if err != nil {
		return internal.Tuple{}, errors.Errorf("reading authorization tuple: %w", err)
	}
	return row.toTuple(), nil
}

func (st *AuthorizationState) readTupleRows(ctx context.Context, stmt *sqlair.Statement, inputs ...any) ([]internal.Tuple, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var rows []tupleRow
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, inputs...).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("reading authorization tuples: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	result := make([]internal.Tuple, len(rows))
	for i, row := range rows {
		result[i] = row.toTuple()
	}
	return result, nil
}

type tupleRow struct {
	ObjectType       string    `db:"object_type"`
	ObjectID         string    `db:"object_id"`
	Relation         string    `db:"relation"`
	UserObjectType   string    `db:"user_object_type"`
	UserObjectID     string    `db:"user_object_id"`
	UserRelation     string    `db:"user_relation"`
	ConditionName    string    `db:"condition_name"`
	ConditionContext []byte    `db:"condition_context"`
	ULID             string    `db:"ulid"`
	InsertedAt       time.Time `db:"inserted_at"`
}

func (r tupleRow) toTuple() internal.Tuple {
	return internal.Tuple{
		Key: internal.TupleKey{
			ObjectType: r.ObjectType,
			ObjectID:   r.ObjectID,
			Relation:   r.Relation,
			Subject: internal.TupleSubject{
				ObjectType: r.UserObjectType,
				ObjectID:   r.UserObjectID,
				Relation:   r.UserRelation,
			},
		},
		ConditionName:    r.ConditionName,
		ConditionContext: r.ConditionContext,
		ULID:             r.ULID,
		InsertedAt:       r.InsertedAt,
	}
}

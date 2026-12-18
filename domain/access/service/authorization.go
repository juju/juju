// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"math"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/adapter"
	"github.com/openfga/openfga/pkg/tuple"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/internal"
	internalerrors "github.com/juju/juju/internal/errors"
)

// AuthorizationState reads the rows used by the OpenFGA tuple reader.
type AuthorizationState interface {
	GetTuples(context.Context, string, internal.TupleFilter, *internal.TuplePage) ([]internal.Tuple, error)
	GetTuple(context.Context, string, internal.TupleFilter, string) (internal.Tuple, error)
	GetUsersetTuples(context.Context, string, internal.TupleFilter, []internal.UsersetRestriction) ([]internal.Tuple, error)
	GetTuplesBySubjects(context.Context, string, internal.TuplesBySubjectsFilter) ([]internal.Tuple, error)
}

// AuthorizationService exposes OpenFGA tuple reads backed by the controller
// database. It does not own or close the database.
type AuthorizationService struct {
	st AuthorizationState
}

var _ storage.RelationshipTupleReader = (*AuthorizationService)(nil)

// NewAuthorizationService creates an OpenFGA reader using the supplied state.
func NewAuthorizationService(st AuthorizationState) *AuthorizationService {
	return &AuthorizationService{st: st}
}

// Querier implements [storage.RelationshipTupleReader]. It is an upcoming feature
// in OpenFGA for further optimisations to queries.
//
// We return nil so OpenFGA uses Juju's SQLair tuple readers. The upstream SQLite
// querier runs directly on a database connection and returns a live cursor.
// Supporting it would require a Juju adapter that executes the full typed query interface
// through the transaction runner without letting a live SQL cursor escape.
//
// See https://github.com/openfga/openfga/blob/v1.23.0/CHANGELOG.md#1230---2026-11-20
// "Returning nil is safe (especially for non-SQL datastores) but skips future SQL optimizations."
func (*AuthorizationService) Querier(openfgav1.ConsistencyPreference) adapter.Querier {
	return nil
}

// Read implements [storage.RelationshipTupleReader].
func (s *AuthorizationService) Read(ctx context.Context, store string, filter storage.ReadFilter, _ storage.ReadOptions) (storage.TupleIterator, error) {
	rows, err := s.st.GetTuples(ctx, store, encodeTupleFilter(filter), nil)
	if err != nil {
		return nil, internalerrors.Capture(err)
	}
	return newTupleIterator(ctx, rows, false)
}

// ReadPage implements [storage.RelationshipTupleReader].
func (s *AuthorizationService) ReadPage(ctx context.Context, store string, filter storage.ReadFilter, options storage.ReadPageOptions) ([]*openfgav1.Tuple, string, error) {
	page := options.Pagination
	if page.PageSize <= 0 {
		page.PageSize = storage.DefaultPageSize
	}
	limit := page.PageSize
	if limit < math.MaxInt {
		limit++
	}
	rows, err := s.st.GetTuples(ctx, store, encodeTupleFilter(filter), &internal.TuplePage{
		From:  page.From,
		Limit: limit,
	})
	if err != nil {
		return nil, "", internalerrors.Capture(err)
	}
	var next string
	if len(rows) > page.PageSize {
		// OpenFGA's SQLite cursor identifies the first row of the next page.
		next = rows[page.PageSize].ULID
		rows = rows[:page.PageSize]
	}
	tuples, err := decodeTuples(ctx, rows)
	if err != nil {
		return nil, "", err
	}
	return tuples, next, nil
}

// ReadUserTuple implements [storage.RelationshipTupleReader].
func (s *AuthorizationService) ReadUserTuple(ctx context.Context, store string, filter storage.ReadUserTupleFilter, _ storage.ReadUserTupleOptions) (*openfgav1.Tuple, error) {
	row, err := s.st.GetTuple(ctx, store, encodeTupleFilter(filter), string(tuple.GetUserTypeFromUser(filter.User)))
	if internalerrors.Is(err, errors.TupleNotFound) {
		return nil, storage.ErrNotFound
	}
	if err != nil {
		return nil, internalerrors.Capture(err)
	}
	return decodeTuple(row)
}

// ReadUsersetTuples implements [storage.RelationshipTupleReader].
func (s *AuthorizationService) ReadUsersetTuples(ctx context.Context, store string, filter storage.ReadUsersetTuplesFilter, _ storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	var restrictions []internal.UsersetRestriction
	for _, ref := range filter.AllowedUserTypeRestrictions {
		switch ref.GetRelationOrWildcard().(type) {
		case *openfgav1.RelationReference_Relation:
			restrictions = append(restrictions, internal.UsersetRestriction{
				ObjectType: ref.GetType(),
				Relation:   ref.GetRelation(),
			})
		case *openfgav1.RelationReference_Wildcard:
			restrictions = append(restrictions, internal.UsersetRestriction{
				ObjectType: ref.GetType(),
				Wildcard:   true,
			})
		}
	}
	if len(filter.AllowedUserTypeRestrictions) > 0 && len(restrictions) == 0 {
		return newTupleIterator(ctx, nil, false)
	}
	rows, err := s.st.GetUsersetTuples(ctx, store, encodeTupleFilter(storage.ReadFilter{
		Object: filter.Object, Relation: filter.Relation, Conditions: filter.Conditions,
	}), restrictions)
	if err != nil {
		return nil, internalerrors.Capture(err)
	}
	return newTupleIterator(ctx, rows, false)
}

// ReadStartingWithUser implements [storage.RelationshipTupleReader].
func (s *AuthorizationService) ReadStartingWithUser(ctx context.Context, store string, filter storage.ReadStartingWithUserFilter, _ storage.ReadStartingWithUserOptions) (storage.TupleIterator, error) {
	subjects := make([]internal.TupleSubject, len(filter.UserFilter))
	for i, ref := range filter.UserFilter {
		objType, id, rel := tuple.ToUserPartsFromObjectRelation(ref)
		subjects[i] = internal.TupleSubject{ObjectType: objType, ObjectID: id, Relation: rel}
	}
	var objectIDs []string
	if filter.ObjectIDs != nil && filter.ObjectIDs.Size() > 0 {
		objectIDs = filter.ObjectIDs.Values()
	}
	rows, err := s.st.GetTuplesBySubjects(ctx, store, internal.TuplesBySubjectsFilter{
		ObjectType: filter.ObjectType,
		Relation:   filter.Relation,
		Subjects:   subjects,
		ObjectIDs:  objectIDs,
		Conditions: filter.Conditions,
	})
	if err != nil {
		return nil, internalerrors.Capture(err)
	}
	return newTupleIterator(ctx, rows, true)
}

func encodeTupleFilter(filter storage.ReadFilter) internal.TupleFilter {
	objType, objID := tuple.SplitObject(filter.Object)
	subjectType, subjectID, subjectRelation := tuple.ToUserParts(filter.User)
	return internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: objType, ObjectID: objID, Relation: filter.Relation,
			Subject: internal.TupleSubject{ObjectType: subjectType, ObjectID: subjectID, Relation: subjectRelation},
		},
		Conditions: filter.Conditions,
	}
}

func newTupleIterator(ctx context.Context, rows []internal.Tuple, ordered bool) (storage.TupleIterator, error) {
	tuples, err := decodeTuples(ctx, rows)
	if err != nil {
		return nil, err
	}
	return tupleIterator{TupleIterator: storage.NewStaticTupleIterator(tuples), ordered: ordered}, nil
}

// Only reverse reads are ordered by object ID; the static iterator cannot
// infer ordering from the slice it receives.
type tupleIterator struct {
	storage.TupleIterator
	ordered bool
}

func (i tupleIterator) IsOrdered() bool { return i.ordered }

func decodeTuples(ctx context.Context, rows []internal.Tuple) ([]*openfgav1.Tuple, error) {
	// Honour cancellation even when a read short-circuited before querying the
	// DB, as required by OpenFGA's storage contract tests.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	tuples := make([]*openfgav1.Tuple, len(rows))
	for i, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		decoded, err := decodeTuple(row)
		if err != nil {
			return nil, err
		}
		tuples[i] = decoded
	}
	return tuples, nil
}

func decodeTuple(row internal.Tuple) (*openfgav1.Tuple, error) {
	var conditionContext *structpb.Struct
	if row.ConditionName != "" && row.ConditionContext != nil {
		conditionContext = &structpb.Struct{}
		if err := proto.Unmarshal(row.ConditionContext, conditionContext); err != nil {
			return nil, internalerrors.Errorf("decoding tuple condition context: %w", err)
		}
	}
	record := storage.TupleRecord{
		ObjectType: row.Key.ObjectType, ObjectID: row.Key.ObjectID, Relation: row.Key.Relation,
		UserObjectType: row.Key.Subject.ObjectType, UserObjectID: row.Key.Subject.ObjectID,
		UserRelation: row.Key.Subject.Relation, ConditionName: row.ConditionName,
		ConditionContext: conditionContext, InsertedAt: row.InsertedAt,
	}
	return record.AsTuple(), nil
}

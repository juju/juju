// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/tuple"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	accesserrors "github.com/juju/juju/domain/access/errors"
	"github.com/juju/juju/domain/access/internal"
	"github.com/juju/juju/internal/errors"
	coretesting "github.com/juju/juju/internal/testing"
)

type authorizationServiceSuite struct {
	coretesting.BaseSuite

	state *MockAuthorizationState
	svc   *AuthorizationService
}

func TestAuthorizationServiceSuite(t *testing.T) {
	tc.Run(t, &authorizationServiceSuite{})
}

func (s *authorizationServiceSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)
	ctrl := gomock.NewController(c)
	s.state = NewMockAuthorizationState(ctrl)
	s.svc = NewAuthorizationService(s.state)
}

func (s *authorizationServiceSuite) TestQuerierReturnsNil(c *tc.C) {
	c.Check(s.svc.Querier(openfgav1.ConsistencyPreference_UNSPECIFIED), tc.IsNil)
	c.Check(s.svc.Querier(openfgav1.ConsistencyPreference_HIGHER_CONSISTENCY), tc.IsNil)
}

func (s *authorizationServiceSuite) TestRead(c *tc.C) {
	ctx := c.Context()
	expectedFilter := internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "a",
			Relation:   "read",
			Subject: internal.TupleSubject{
				ObjectType: "group",
				ObjectID:   "ops",
				Relation:   "member",
			},
		},
		Conditions: []string{"active"},
	}
	condStruct, err := structpb.NewStruct(map[string]any{"region": "eu"})
	c.Assert(err, tc.ErrorIsNil)
	condBytes, err := proto.Marshal(condStruct)
	c.Assert(err, tc.ErrorIsNil)

	s.state.EXPECT().GetTuples(ctx, "store-1", expectedFilter, nil).Return([]internal.Tuple{
		{
			Key:              expectedFilter.Key,
			ConditionName:    "active",
			ConditionContext: condBytes,
			InsertedAt:       time.Date(2026, 12, 9, 9, 0, 0, 123000000, time.UTC),
		},
		{
			Key:              expectedFilter.Key,
			ConditionName:    "active",
			ConditionContext: []byte{},
			InsertedAt:       time.Date(2026, 12, 9, 9, 0, 0, 123000000, time.UTC),
		},
	}, nil)

	iter, err := s.svc.Read(ctx, "store-1", storage.ReadFilter{
		Object:     "offer:a",
		Relation:   "read",
		User:       "group:ops#member",
		Conditions: []string{"active"},
	}, storage.ReadOptions{})
	c.Assert(err, tc.ErrorIsNil)
	defer iter.Stop()

	c.Check(iter.IsOrdered(), tc.IsFalse)
	got, err := iter.Next(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tuple.TupleKeyToString(got.GetKey()), tc.Equals, "offer:a#read@group:ops#member")
	c.Check(got.GetKey().GetCondition().GetName(), tc.Equals, "active")
	c.Check(got.GetKey().GetCondition().GetContext().AsMap(), tc.DeepEquals, condStruct.AsMap())
	c.Check(got.GetTimestamp().AsTime(), tc.DeepEquals, time.Date(2026, 12, 9, 9, 0, 0, 123000000, time.UTC))

	// A non-nil empty ConditionContext blob decodes to an empty structpb.Struct.
	gotEmptyCtx, err := iter.Next(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotEmptyCtx.GetKey().GetCondition().GetName(), tc.Equals, "active")
	c.Assert(gotEmptyCtx.GetKey().GetCondition().GetContext(), tc.NotNil)
	c.Check(gotEmptyCtx.GetKey().GetCondition().GetContext().AsMap(), tc.HasLen, 0)

	_, err = iter.Next(ctx)
	c.Check(err, tc.ErrorIs, storage.ErrIteratorDone)
}

func (s *authorizationServiceSuite) TestReadStateError(c *tc.C) {
	ctx := c.Context()
	boom := errors.New("boom")
	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, nil).Return(nil, boom)

	iter, err := s.svc.Read(ctx, "store-1", storage.ReadFilter{}, storage.ReadOptions{})
	c.Check(err, tc.ErrorIs, boom)
	c.Check(iter, tc.IsNil)
}

func (s *authorizationServiceSuite) TestReadDecodeErrorsAndCancellation(c *tc.C) {
	ctx := c.Context()

	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, nil).Return([]internal.Tuple{
		{
			Key:              internal.TupleKey{ObjectType: "offer", ObjectID: "a", Relation: "read", Subject: internal.TupleSubject{ObjectType: "user", ObjectID: "alice"}},
			ConditionName:    "active",
			ConditionContext: []byte{0xff},
			InsertedAt:       time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC),
		},
	}, nil)
	iter, err := s.svc.Read(ctx, "store-1", storage.ReadFilter{}, storage.ReadOptions{})
	c.Check(err, tc.ErrorMatches, ".*decoding tuple condition context.*")
	c.Check(iter, tc.IsNil)

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	s.state.EXPECT().GetTuples(cancelledCtx, "store-1", internal.TupleFilter{}, nil).Return(nil, nil)
	iter, err = s.svc.Read(cancelledCtx, "store-1", storage.ReadFilter{}, storage.ReadOptions{})
	c.Check(err, tc.ErrorIs, context.Canceled)
	c.Check(iter, tc.IsNil)
}

func (s *authorizationServiceSuite) TestReadPage(c *tc.C) {
	ctx := c.Context()
	row1 := testInternalTuple("offer", "1", "read", "user", "alice", "", "ulid-1")
	row2 := testInternalTuple("offer", "2", "read", "user", "bob", "", "ulid-2")
	row3 := testInternalTuple("offer", "3", "read", "user", "carol", "", "ulid-3")

	// PageSize <= 0 falls back to storage.DefaultPageSize and requests one extra row.
	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, &internal.TuplePage{Limit: storage.DefaultPageSize + 1}).Return([]internal.Tuple{row1}, nil)
	got, next, err := s.svc.ReadPage(ctx, "store-1", storage.ReadFilter{}, storage.ReadPageOptions{})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 1)
	c.Check(tuple.TupleKeyToString(got[0].GetKey()), tc.Equals, "offer:1#read@user:alice")
	c.Check(next, tc.Equals, "")

	// More rows than PageSize trims the extra row and returns its ULID as cursor.
	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, &internal.TuplePage{From: "ulid-1", Limit: 3}).Return([]internal.Tuple{row1, row2, row3}, nil)
	got, next, err = s.svc.ReadPage(ctx, "store-1", storage.ReadFilter{}, storage.ReadPageOptions{
		Pagination: storage.PaginationOptions{PageSize: 2, From: "ulid-1"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 2)
	c.Check(tuple.TupleKeyToString(got[0].GetKey()), tc.Equals, "offer:1#read@user:alice")
	c.Check(tuple.TupleKeyToString(got[1].GetKey()), tc.Equals, "offer:2#read@user:bob")
	c.Check(next, tc.Equals, "ulid-3")

	// PageSize == math.MaxInt does not overflow limit.
	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, &internal.TuplePage{Limit: math.MaxInt}).Return(nil, nil)
	got, next, err = s.svc.ReadPage(ctx, "store-1", storage.ReadFilter{}, storage.ReadPageOptions{
		Pagination: storage.PaginationOptions{PageSize: math.MaxInt},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.IsNil)
	c.Check(next, tc.Equals, "")
}

func (s *authorizationServiceSuite) TestReadPageErrors(c *tc.C) {
	ctx := c.Context()
	boom := errors.New("boom")

	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, &internal.TuplePage{Limit: 2}).Return(nil, boom)
	got, next, err := s.svc.ReadPage(ctx, "store-1", storage.ReadFilter{}, storage.ReadPageOptions{
		Pagination: storage.PaginationOptions{PageSize: 1},
	})
	c.Check(err, tc.ErrorIs, boom)
	c.Check(got, tc.IsNil)
	c.Check(next, tc.Equals, "")

	badRow := testInternalTuple("offer", "1", "read", "user", "alice", "", "ulid-1")
	badRow.ConditionName = "active"
	badRow.ConditionContext = []byte{0xff}
	s.state.EXPECT().GetTuples(ctx, "store-1", internal.TupleFilter{}, &internal.TuplePage{Limit: 2}).Return([]internal.Tuple{badRow}, nil)
	got, next, err = s.svc.ReadPage(ctx, "store-1", storage.ReadFilter{}, storage.ReadPageOptions{
		Pagination: storage.PaginationOptions{PageSize: 1},
	})
	c.Check(err, tc.ErrorMatches, ".*decoding tuple condition context.*")
	c.Check(got, tc.IsNil)
	c.Check(next, tc.Equals, "")
}

func (s *authorizationServiceSuite) TestReadUserTuple(c *tc.C) {
	ctx := c.Context()
	expectedFilter := internal.TupleFilter{
		Key: internal.TupleKey{
			ObjectType: "offer",
			ObjectID:   "a",
			Relation:   "read",
			Subject:    internal.TupleSubject{ObjectType: "user", ObjectID: "alice"},
		},
		Conditions: []string{""},
	}
	row := testInternalTuple("offer", "a", "read", "user", "alice", "", "ulid-1")

	s.state.EXPECT().GetTuple(ctx, "store-1", expectedFilter, string(tuple.User)).Return(row, nil)
	got, err := s.svc.ReadUserTuple(ctx, "store-1", storage.ReadUserTupleFilter{
		Object:     "offer:a",
		Relation:   "read",
		User:       "user:alice",
		Conditions: []string{""},
	}, storage.ReadUserTupleOptions{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tuple.TupleKeyToString(got.GetKey()), tc.Equals, "offer:a#read@user:alice")

	// TupleNotFound translates to storage.ErrNotFound.
	s.state.EXPECT().GetTuple(ctx, "store-1", expectedFilter, string(tuple.User)).Return(internal.Tuple{}, accesserrors.TupleNotFound)
	got, err = s.svc.ReadUserTuple(ctx, "store-1", storage.ReadUserTupleFilter{
		Object:     "offer:a",
		Relation:   "read",
		User:       "user:alice",
		Conditions: []string{""},
	}, storage.ReadUserTupleOptions{})
	c.Check(err, tc.ErrorIs, storage.ErrNotFound)
	c.Check(got, tc.IsNil)

	// State error is propagated.
	boom := errors.New("boom")
	s.state.EXPECT().GetTuple(ctx, "store-1", expectedFilter, string(tuple.User)).Return(internal.Tuple{}, boom)
	got, err = s.svc.ReadUserTuple(ctx, "store-1", storage.ReadUserTupleFilter{
		Object:     "offer:a",
		Relation:   "read",
		User:       "user:alice",
		Conditions: []string{""},
	}, storage.ReadUserTupleOptions{})
	c.Check(err, tc.ErrorIs, boom)
	c.Check(got, tc.IsNil)
}

func (s *authorizationServiceSuite) TestReadUsersetTuples(c *tc.C) {
	ctx := c.Context()
	expectedFilter := internal.TupleFilter{
		Key:        internal.TupleKey{ObjectType: "offer", ObjectID: "a", Relation: "read"},
		Conditions: []string{"active"},
	}
	expectedRestrictions := []internal.UsersetRestriction{
		{ObjectType: "group", Relation: "member"},
		{ObjectType: "user", Wildcard: true},
	}
	row := testInternalTuple("offer", "a", "read", "group", "ops", "member", "ulid-1")

	s.state.EXPECT().GetUsersetTuples(ctx, "store-1", expectedFilter, expectedRestrictions).Return([]internal.Tuple{row}, nil)
	iter, err := s.svc.ReadUsersetTuples(ctx, "store-1", storage.ReadUsersetTuplesFilter{
		Object:     "offer:a",
		Relation:   "read",
		Conditions: []string{"active"},
		AllowedUserTypeRestrictions: []*openfgav1.RelationReference{
			{Type: "group", RelationOrWildcard: &openfgav1.RelationReference_Relation{Relation: "member"}},
			{Type: "user", RelationOrWildcard: &openfgav1.RelationReference_Wildcard{Wildcard: &openfgav1.Wildcard{}}},
			{Type: "user"}, // direct user type is ignored for userset queries
		},
	}, storage.ReadUsersetTuplesOptions{})
	c.Assert(err, tc.ErrorIsNil)
	defer iter.Stop()
	c.Check(iter.IsOrdered(), tc.IsFalse)
	got, err := iter.Next(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tuple.TupleKeyToString(got.GetKey()), tc.Equals, "offer:a#read@group:ops#member")

	// Restrictions containing only direct user types short-circuit without calling state.
	iter, err = s.svc.ReadUsersetTuples(ctx, "store-1", storage.ReadUsersetTuplesFilter{
		Object:   "offer:a",
		Relation: "read",
		AllowedUserTypeRestrictions: []*openfgav1.RelationReference{
			{Type: "user"},
		},
	}, storage.ReadUsersetTuplesOptions{})
	c.Assert(err, tc.ErrorIsNil)
	defer iter.Stop()
	c.Check(iter.IsOrdered(), tc.IsFalse)
	_, err = iter.Next(ctx)
	c.Check(err, tc.ErrorIs, storage.ErrIteratorDone)

	// State error is propagated.
	boom := errors.New("boom")
	s.state.EXPECT().GetUsersetTuples(ctx, "store-1", expectedFilter, nil).Return(nil, boom)
	iter, err = s.svc.ReadUsersetTuples(ctx, "store-1", storage.ReadUsersetTuplesFilter{
		Object:     "offer:a",
		Relation:   "read",
		Conditions: []string{"active"},
	}, storage.ReadUsersetTuplesOptions{})
	c.Check(err, tc.ErrorIs, boom)
	c.Check(iter, tc.IsNil)
}

func (s *authorizationServiceSuite) TestReadStartingWithUser(c *tc.C) {
	ctx := c.Context()
	expectedSubjects := []internal.TupleSubject{
		{ObjectType: "group", ObjectID: "ops", Relation: "member"},
		{ObjectType: "user", ObjectID: "alice"},
	}
	row := testInternalTuple("offer", "a", "read", "user", "alice", "", "ulid-1")

	s.state.EXPECT().GetTuplesBySubjects(ctx, "store-1", internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
		Subjects:   expectedSubjects,
		ObjectIDs:  []string{"a", "b"},
		Conditions: []string{""},
	}).Return([]internal.Tuple{row}, nil)

	iter, err := s.svc.ReadStartingWithUser(ctx, "store-1", storage.ReadStartingWithUserFilter{
		ObjectType: "offer",
		Relation:   "read",
		UserFilter: []*openfgav1.ObjectRelation{
			{Object: "group:ops", Relation: "member"},
			{Object: "user:alice"},
		},
		ObjectIDs:  storage.NewSortedSet("b", "a"),
		Conditions: []string{""},
	}, storage.ReadStartingWithUserOptions{})
	c.Assert(err, tc.ErrorIsNil)
	defer iter.Stop()
	c.Check(iter.IsOrdered(), tc.IsTrue)
	got, err := iter.Next(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tuple.TupleKeyToString(got.GetKey()), tc.Equals, "offer:a#read@user:alice")

	// Empty ObjectIDs set is unrestricted (matching upstream OpenFGA).
	s.state.EXPECT().GetTuplesBySubjects(ctx, "store-1", internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
		Subjects:   []internal.TupleSubject{{ObjectType: "user", ObjectID: "alice"}},
	}).Return([]internal.Tuple{row}, nil)
	iter, err = s.svc.ReadStartingWithUser(ctx, "store-1", storage.ReadStartingWithUserFilter{
		ObjectType: "offer",
		Relation:   "read",
		UserFilter: []*openfgav1.ObjectRelation{{Object: "user:alice"}},
		ObjectIDs:  storage.NewSortedSet(),
	}, storage.ReadStartingWithUserOptions{})
	c.Assert(err, tc.ErrorIsNil)
	defer iter.Stop()
	c.Check(iter.IsOrdered(), tc.IsTrue)
	got, err = iter.Next(ctx)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tuple.TupleKeyToString(got.GetKey()), tc.Equals, "offer:a#read@user:alice")

	// State error is propagated.
	boom := errors.New("boom")
	s.state.EXPECT().GetTuplesBySubjects(ctx, "store-1", internal.TuplesBySubjectsFilter{
		ObjectType: "offer",
		Relation:   "read",
		Subjects:   []internal.TupleSubject{{ObjectType: "user", ObjectID: "alice"}},
	}).Return(nil, boom)
	iter, err = s.svc.ReadStartingWithUser(ctx, "store-1", storage.ReadStartingWithUserFilter{
		ObjectType: "offer",
		Relation:   "read",
		UserFilter: []*openfgav1.ObjectRelation{{Object: "user:alice"}},
	}, storage.ReadStartingWithUserOptions{})
	c.Check(err, tc.ErrorIs, boom)
	c.Check(iter, tc.IsNil)
}

func testInternalTuple(objType, objID, relation, subjType, subjID, subjRel, ulid string) internal.Tuple {
	return internal.Tuple{
		Key: internal.TupleKey{
			ObjectType: objType,
			ObjectID:   objID,
			Relation:   relation,
			Subject: internal.TupleSubject{
				ObjectType: subjType,
				ObjectID:   subjID,
				Relation:   subjRel,
			},
		},
		ULID:       ulid,
		InsertedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC),
	}
}

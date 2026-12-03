// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package relation_test

import (
	stdcontext "context"

	"github.com/juju/tc"

	"github.com/juju/juju/core/life"
	"github.com/juju/juju/domain/deployment/charm/hooks"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/worker/uniter/hook"
	"github.com/juju/juju/internal/worker/uniter/operation"
	"github.com/juju/juju/internal/worker/uniter/relation"
	"github.com/juju/juju/internal/worker/uniter/remotestate"
	"github.com/juju/juju/internal/worker/uniter/resolver"
	"github.com/juju/juju/internal/worker/uniter/runner/context"
	"github.com/juju/juju/rpc/params"
)

func (s *mockRelationResolverSuite) TestHookReadsIntermediateSettingsBeforeRevert(c *tc.C) {
	const (
		relationID = 1
		remoteUnit = "wordpress/0"
	)
	defer s.setupMocks(c).Finish()

	acknowledged := relation.NewState(relationID)
	acknowledged.Members[remoteUnit] = 1
	s.expectIsKnown(relationID)
	s.expectIsImplicitFalse(relationID)
	s.mockRelStTracker.EXPECT().IsPeerRelation(relationID).Return(false, nil).AnyTimes()
	s.mockRelStTracker.EXPECT().State(relationID).Return(acknowledged, nil).Times(2)

	r := s.newRelationResolver(c, s.mockRelStTracker, s.mockSupDestroyer)
	local := resolver.LocalState{State: operation.State{Kind: operation.Continue}}
	nextHook := func(version int64) hook.Info {
		remote := remotestate.Snapshot{
			Relations: map[int]remotestate.RelationSnapshot{
				relationID: {Life: life.Alive, Members: map[string]int64{remoteUnit: version}},
			},
		}
		s.expectSyncScopes(c, remote)
		op, err := r.NextOp(c.Context(), local, remote, &mockOperations{})
		c.Assert(err, tc.ErrorIsNil)
		hi := op.(*mockOperation).HookInfo()
		c.Assert(hi.Kind, tc.Equals, hooks.RelationChanged)
		c.Assert(hi.RemoteUnit, tc.Equals, remoteUnit)
		c.Check(hi.ChangeVersion, tc.Equals, version)
		return hi
	}

	token := "A"
	cache := context.NewRelationCache(func(_ stdcontext.Context, name string) (params.Settings, error) {
		c.Check(name, tc.Equals, remoteUnit)
		return params.Settings{"token": token}, nil
	}, []string{remoteUnit})

	first := nextHook(2)
	cache.InvalidateMember(first.RemoteUnit)
	token = "B"
	settings, err := cache.Settings(c.Context(), first.RemoteUnit)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(settings["token"], tc.Equals, "B")

	token = "A"
	acknowledged.UpdateStateForHook(first, loggertesting.WrapCheckLog(c))

	// Deliver only the restored A; the resolver never gets a snapshot for B.
	second := nextHook(4)
	cache.InvalidateMember(second.RemoteUnit)
	settings, err = cache.Settings(c.Context(), second.RemoteUnit)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(settings["token"], tc.Equals, "A")
}

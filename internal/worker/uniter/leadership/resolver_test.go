// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package leadership_test

import (
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	"github.com/juju/juju/core/life"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/uniter/leadership"
	"github.com/juju/juju/internal/worker/uniter/operation"
	"github.com/juju/juju/internal/worker/uniter/operation/mocks"
	"github.com/juju/juju/internal/worker/uniter/remotestate"
	"github.com/juju/juju/internal/worker/uniter/resolver"
)

func TestResolverSuite(t *testing.T) {
	tc.Run(t, &resolverSuite{})
}

type resolverSuite struct {
	coretesting.BaseSuite
}

func (s *resolverSuite) TestNextOpNotInstalled(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	f := mocks.NewMockFactory(ctrl)
	logger := loggertesting.WrapCheckLog(c)

	r := leadership.NewResolver(logger)
	_, err := r.NextOp(c.Context(), resolver.LocalState{}, remotestate.Snapshot{}, f)
	c.Assert(err, tc.Equals, resolver.ErrNoOperation)
}

func (s *resolverSuite) TestNextOpAcceptLeader(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	f := mocks.NewMockFactory(ctrl)
	op := mocks.NewMockOperation(ctrl)
	logger := loggertesting.WrapCheckLog(c)

	f.EXPECT().NewAcceptLeadership().Return(op, nil)

	r := leadership.NewResolver(logger)
	result, err := r.NextOp(c.Context(), resolver.LocalState{
		State: operation.State{Installed: true, Kind: operation.Continue},
	}, remotestate.Snapshot{
		Leader: true,
		Life:   life.Alive,
	}, f)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.Equals, op)
}

func (s *resolverSuite) TestNextOpRecoverUnacknowledgedElection(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	f := mocks.NewMockFactory(ctrl)
	op := mocks.NewMockOperation(ctrl)
	f.EXPECT().NewAcceptLeadership().Return(op, nil)
	r := leadership.NewResolver(loggertesting.WrapCheckLog(c))
	result, err := r.NextOp(c.Context(), resolver.LocalState{
		State: operation.State{
			Installed: true,
			Kind:      operation.Continue,
			Leader:    true,
		},
	}, remotestate.Snapshot{Leader: true, Life: life.Alive}, f)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.Equals, op)
}

func (s *resolverSuite) TestNextOpElectionNotRequired(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	f := mocks.NewMockFactory(ctrl)
	r := leadership.NewResolver(loggertesting.WrapCheckLog(c))
	for _, test := range []struct {
		name         string
		installed    bool
		kind         operation.Kind
		acknowledged bool
		shutdown     bool
	}{
		{name: "not installed", kind: operation.Continue},
		{name: "acknowledged", installed: true, kind: operation.Continue, acknowledged: true},
		{name: "hook still recorded", installed: true, kind: operation.RunHook},
		{name: "action running", installed: true, kind: operation.RunAction},
		{name: "shutting down", installed: true, kind: operation.Continue, shutdown: true},
	} {
		c.Logf("%s", test.name)
		result, err := r.NextOp(c.Context(), resolver.LocalState{
			State: operation.State{
				Installed:          test.installed,
				Kind:               test.kind,
				Leader:             true,
				LeaderAcknowledged: test.acknowledged,
			},
		}, remotestate.Snapshot{
			Leader: true, Life: life.Alive, Shutdown: test.shutdown,
		}, f)
		c.Assert(err, tc.ErrorIs, resolver.ErrNoOperation)
		c.Check(result, tc.IsNil)
	}
}

func (s *resolverSuite) TestNextOpDoNotAcceptLeadershipWhenShuttingDown(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	f := mocks.NewMockFactory(ctrl)
	r := leadership.NewResolver(loggertesting.WrapCheckLog(c))
	for _, remote := range []remotestate.Snapshot{
		{Leader: true, Life: life.Alive, Shutdown: true},
		{Leader: true, Life: life.Dying},
		{Leader: true, Life: life.Dead},
		{Leader: false, Life: life.Alive},
	} {
		result, err := r.NextOp(c.Context(), resolver.LocalState{
			State: operation.State{Installed: true, Kind: operation.Continue},
		}, remote, f)
		c.Assert(err, tc.ErrorIs, resolver.ErrNoOperation)
		c.Check(result, tc.IsNil)
	}
}

func (s *resolverSuite) TestNextOpResignLeader(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	f := mocks.NewMockFactory(ctrl)
	op := mocks.NewMockOperation(ctrl)
	logger := loggertesting.WrapCheckLog(c)

	f.EXPECT().NewResignLeadership().Return(op, nil)

	r := leadership.NewResolver(logger)
	result, err := r.NextOp(c.Context(), resolver.LocalState{
		State: operation.State{Installed: true, Leader: true, Kind: operation.Continue},
	}, remotestate.Snapshot{}, f)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.Equals, op)
}

func (s *resolverSuite) TestNextOpResignLeaderDying(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	f := mocks.NewMockFactory(ctrl)
	op := mocks.NewMockOperation(ctrl)
	logger := loggertesting.WrapCheckLog(c)

	f.EXPECT().NewResignLeadership().Return(op, nil)

	r := leadership.NewResolver(logger)
	result, err := r.NextOp(c.Context(), resolver.LocalState{
		State: operation.State{Installed: true, Leader: true, Kind: operation.Continue},
	}, remotestate.Snapshot{
		Leader: true, Life: life.Dying,
	}, f)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.Equals, op)
}

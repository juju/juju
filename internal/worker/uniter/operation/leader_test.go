// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package operation_test

import (
	"context"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/tc"

	"github.com/juju/juju/core/life"
	"github.com/juju/juju/domain/deployment/charm/hooks"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/worker/uniter/hook"
	"github.com/juju/juju/internal/worker/uniter/leadership"
	"github.com/juju/juju/internal/worker/uniter/operation"
	"github.com/juju/juju/internal/worker/uniter/operation/mocks"
	"github.com/juju/juju/internal/worker/uniter/remotestate"
	"github.com/juju/juju/internal/worker/uniter/resolver"
	"github.com/juju/juju/rpc/params"
)

type LeaderSuite struct {
	testhelpers.IsolationSuite
}

func TestLeaderSuite(t *testing.T) {
	tc.Run(t, &LeaderSuite{})
}

func (s *LeaderSuite) newFactory(c *tc.C) operation.Factory {
	return operation.NewFactory(operation.FactoryParams{
		Logger: loggertesting.WrapCheckLog(c),
	})
}

func (s *LeaderSuite) TestAcceptLeadership_Prepare_BadState(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Prepare(c.Context(), operation.State{})
	c.Check(newState, tc.IsNil)
	// accept is only valid in Continue mode, when we're sure nothing is queued
	// or in progress.
	c.Check(err, tc.Equals, operation.ErrCannotAcceptLeadership)
}

func (s *LeaderSuite) TestAcceptLeadership_Prepare_NotLeader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Prepare(c.Context(), operation.State{Kind: operation.Continue})
	c.Check(newState, tc.IsNil)
	// *execute* is currently just a no-op -- all the meat happens in commit.
	c.Check(err, tc.Equals, operation.ErrSkipExecute)
}

func (s *LeaderSuite) TestAcceptLeadership_Prepare_AlreadyLeader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Prepare(c.Context(), operation.State{
		Kind:   operation.Continue,
		Leader: true,
	})
	c.Check(newState, tc.IsNil)
	// *execute* is currently just a no-op -- all the meat happens in commit.
	c.Check(err, tc.Equals, operation.ErrSkipExecute)
}

func (s *LeaderSuite) TestAcceptLeadership_Commit_NotLeader_BlankSlate(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)
	_, err = op.Prepare(c.Context(), operation.State{Kind: operation.Continue})
	c.Check(err, tc.Equals, operation.ErrSkipExecute)

	newState, err := op.Commit(c.Context(), operation.State{
		Kind: operation.Continue,
	})
	c.Check(err, tc.ErrorIsNil)
	c.Check(newState, tc.DeepEquals, &operation.State{
		Kind:   operation.RunHook,
		Step:   operation.Queued,
		Hook:   &hook.Info{Kind: hooks.LeaderElected},
		Leader: true,
	})
}

func (s *LeaderSuite) TestAcceptLeadership_Commit_NotLeader_Preserve(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)
	_, err = op.Prepare(c.Context(), operation.State{Kind: operation.Continue})
	c.Check(err, tc.Equals, operation.ErrSkipExecute)

	newState, err := op.Commit(c.Context(), operation.State{
		Kind:    operation.Continue,
		Started: true,
		Hook:    &hook.Info{Kind: hooks.Install},
	})
	c.Check(err, tc.ErrorIsNil)
	c.Check(newState, tc.DeepEquals, &operation.State{
		Kind:    operation.RunHook,
		Step:    operation.Queued,
		Hook:    &hook.Info{Kind: hooks.LeaderElected},
		Leader:  true,
		Started: true,
	})
}

func (s *LeaderSuite) TestAcceptLeadership_Commit_AlreadyLeader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)
	_, err = op.Prepare(c.Context(), operation.State{Kind: operation.Continue})
	c.Check(err, tc.Equals, operation.ErrSkipExecute)

	newState, err := op.Commit(c.Context(), operation.State{
		Kind:               operation.Continue,
		Leader:             true,
		LeaderAcknowledged: true,
	})
	c.Check(newState, tc.IsNil)
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestAcceptLeadership_Commit_Unacknowledged(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Commit(c.Context(), operation.State{
		Kind:      operation.Continue,
		Leader:    true,
		Installed: true,
		Started:   true,
		Stopped:   true,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(newState, tc.DeepEquals, &operation.State{
		Kind:      operation.RunHook,
		Step:      operation.Queued,
		Hook:      &hook.Info{Kind: hooks.LeaderElected},
		Leader:    true,
		Installed: true,
		Started:   true,
		Stopped:   true,
	})
}

func (s *LeaderSuite) TestAcceptLeadership_DoesNotNeedGlobalMachineLock(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewAcceptLeadership()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(op.NeedsGlobalMachineLock(), tc.IsFalse)
}

func (s *LeaderSuite) TestResignLeadership_Prepare_Leader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Prepare(c.Context(), operation.State{Leader: true})
	c.Check(newState, tc.IsNil)
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestResignLeadership_Prepare_NotLeader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Prepare(c.Context(), operation.State{})
	c.Check(newState, tc.IsNil)
	c.Check(err, tc.Equals, operation.ErrSkipExecute)
}

func (s *LeaderSuite) TestResignLeadership_Execute(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	_, err = op.Prepare(c.Context(), operation.State{Leader: true})
	c.Check(err, tc.ErrorIsNil)

	// Execute is a no-op (which logs that we should run leader-deposed)
	newState, err := op.Execute(c.Context(), operation.State{})
	c.Check(newState, tc.IsNil)
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestResignLeadership_Commit_ClearLeader(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Commit(c.Context(), operation.State{Leader: true})
	c.Check(newState, tc.DeepEquals, &operation.State{})
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestResignLeadership_Commit_PreserveOthers(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	newState, err := op.Commit(c.Context(), overwriteState)
	c.Check(newState, tc.DeepEquals, &overwriteState)
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestResignLeadership_Commit_All(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)

	leaderState := overwriteState
	leaderState.Leader = true
	leaderState.LeaderAcknowledged = true
	newState, err := op.Commit(c.Context(), leaderState)
	c.Check(newState, tc.DeepEquals, &overwriteState)
	c.Check(err, tc.ErrorIsNil)
}

func (s *LeaderSuite) TestResignLeadership_DoesNotNeedGlobalMachineLock(c *tc.C) {
	factory := s.newFactory(c)
	op, err := factory.NewResignLeadership()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(op.NeedsGlobalMachineLock(), tc.IsFalse)
}

func (s *LeaderSuite) TestLeaderElectedRecoveredAfterStop(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	var saved string
	rw := mocks.NewMockUnitStateReadWriter(ctrl)
	rw.EXPECT().State(gomock.Any()).DoAndReturn(func(context.Context) (params.UnitStateResult, error) {
		return params.UnitStateResult{UniterState: saved}, nil
	}).AnyTimes()
	rw.EXPECT().SetState(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, arg params.SetUnitStateArg) error {
		saved = *arg.UniterState
		return nil
	}).AnyTimes()
	logger := loggertesting.WrapCheckLog(c)
	newExecutor := func() operation.Executor {
		executor, err := operation.NewExecutor(c.Context(), "test/0", operation.ExecutorConfig{
			StateReadWriter: rw,
			InitialState: operation.State{
				Installed: true,
				Started:   true,
				Kind:      operation.Continue,
				Step:      operation.Pending,
			},
			AcquireLock: func(_, _ string) (func(), error) { return func() {}, nil },
			Logger:      logger,
		})
		c.Assert(err, tc.ErrorIsNil)
		return executor
	}
	callbacks := mocks.NewMockCallbacks(ctrl)
	callbacks.EXPECT().PrepareHook(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, info hook.Info) (string, error) {
		return string(info.Kind), nil
	}).AnyTimes()
	callbacks.EXPECT().SetExecutingStatus(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	callbacks.EXPECT().NotifyHookFailed(string(hooks.LeaderElected), gomock.Any())
	callbacks.EXPECT().NotifyHookCompleted(string(hooks.Stop), gomock.Any())
	callbacks.EXPECT().NotifyHookCompleted(string(hooks.LeaderElected), gomock.Any())
	callbacks.EXPECT().CommitHook(gomock.Any(), hook.Info{Kind: hooks.Stop}).Return(nil)
	callbacks.EXPECT().CommitHook(gomock.Any(), hook.Info{Kind: hooks.LeaderElected}).Return(nil)
	runnerFactory := NewRunHookRunnerFactory(errors.New("election hook failed"))
	factory := newOpFactory(c, runnerFactory, callbacks)
	r := leadership.NewResolver(logger)
	remote := remotestate.Snapshot{Leader: true, Life: life.Alive}
	executor := newExecutor()

	// Accept leadership, then fail the election hook.
	op, err := r.NextOp(c.Context(), resolver.LocalState{State: executor.State()}, remote, factory)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	c.Check(executor.State().LeaderAcknowledged, tc.IsFalse)
	op, err = factory.NewRunHook(*executor.State().Hook)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIs, operation.ErrHookFailed)
	executor = newExecutor()
	c.Check(executor.State().Step, tc.Equals, operation.Pending)
	c.Check(executor.State().Hook.Kind, tc.Equals, hooks.LeaderElected)
	c.Check(executor.State().LeaderAcknowledged, tc.IsFalse)

	// Graceful shutdown replaces the failed election hook with stop.
	runnerFactory.MockNewHookRunner.runner.MockRunHook.err = nil
	op, err = factory.NewRunHook(hook.Info{Kind: hooks.Stop})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	executor = newExecutor()
	c.Check(executor.State().Stopped, tc.IsTrue)
	c.Check(executor.State().Hook, tc.IsNil)
	c.Check(executor.State().Leader, tc.IsTrue)
	c.Check(executor.State().LeaderAcknowledged, tc.IsFalse)

	// Reloaded state must recover the election, then remember its completion.
	op, err = r.NextOp(c.Context(), resolver.LocalState{State: executor.State()}, remote, factory)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	c.Assert(executor.State().Hook, tc.NotNil)
	c.Check(executor.State().Hook.Kind, tc.Equals, hooks.LeaderElected)
	op, err = factory.NewRunHook(*executor.State().Hook)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	executor = newExecutor()
	c.Check(executor.State().LeaderAcknowledged, tc.IsTrue)
	_, err = r.NextOp(c.Context(), resolver.LocalState{State: executor.State()}, remote, factory)
	c.Assert(err, tc.ErrorIs, resolver.ErrNoOperation)

	// A later loss of leadership clears the acknowledgement for re-election.
	remote.Leader = false
	op, err = r.NextOp(c.Context(), resolver.LocalState{State: executor.State()}, remote, factory)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	executor = newExecutor()
	c.Check(executor.State().Leader, tc.IsFalse)
	c.Check(executor.State().LeaderAcknowledged, tc.IsFalse)
	remote.Leader = true
	op, err = r.NextOp(c.Context(), resolver.LocalState{State: executor.State()}, remote, factory)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(executor.Run(c.Context(), op, nil), tc.ErrorIsNil)
	c.Check(executor.State().Leader, tc.IsTrue)
	c.Check(executor.State().LeaderAcknowledged, tc.IsFalse)
	c.Check(executor.State().Hook.Kind, tc.Equals, hooks.LeaderElected)
}

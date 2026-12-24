// Copyright 2015 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package leadership

import (
	"context"

	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/internal/worker/uniter/operation"
	"github.com/juju/juju/internal/worker/uniter/remotestate"
	"github.com/juju/juju/internal/worker/uniter/resolver"
)

type leadershipResolver struct {
	logger logger.Logger
}

// NewResolver returns a new leadership resolver.
func NewResolver(logger logger.Logger) resolver.Resolver {
	return &leadershipResolver{logger: logger}
}

// NextOp is defined on the Resolver interface.
func (l *leadershipResolver) NextOp(
	ctx context.Context,
	localState resolver.LocalState,
	remoteState remotestate.Snapshot,
	opFactory operation.Factory,
) (operation.Operation, error) {
	if !localState.Installed {
		return nil, resolver.ErrNoOperation
	}

	// Check for any leadership change, and enact it if possible.
	l.logger.Tracef(ctx, "checking leadership status")

	// Accept leadership, or recover an unacknowledged election hook replaced
	// by another operation, such as stop during graceful shutdown. Wait until
	// any existing operation is complete and the unit is no longer shutting
	// down.
	canAcceptLeader := (!localState.Leader || !localState.LeaderAcknowledged) &&
		localState.Kind == operation.Continue &&
		remoteState.Life == life.Alive && !remoteState.Shutdown

	switch {
	case remoteState.Leader && canAcceptLeader:
		return opFactory.NewAcceptLeadership()

	// If we're the leader but should not be any longer, or
	// if the unit is dying, we should resign leadership.
	case localState.Leader && (!remoteState.Leader || remoteState.Life == life.Dying):
		return opFactory.NewResignLeadership()
	}

	l.logger.Tracef(ctx, "leadership status is up-to-date")
	return nil, resolver.ErrNoOperation
}

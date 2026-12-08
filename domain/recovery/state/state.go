// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import "github.com/juju/juju/internal/database/txn"

// State supplies persistence for one exclusively owned recovery database.
type State struct {
	runner *txn.SingularRunner
}

// NewState constructs persistence for the supplied recovery transaction runner.
func NewState(runner *txn.SingularRunner) *State {
	return &State{runner: runner}
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import coredatabase "github.com/juju/juju/core/database"

// State supplies persistence for one exclusively owned recovery database.
type State struct {
	runner coredatabase.TxnRunner
}

// NewState constructs persistence for the supplied recovery transaction runner.
func NewState(runner coredatabase.TxnRunner) *State {
	return &State{runner: runner}
}

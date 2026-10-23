// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"github.com/juju/juju/core/database"
)

// State describes the persistence layer for macaroon bakery storage.
type State struct {
	*BakeryConfigState

	cmrRootKeyState  *RootKeyState
	userRootKeyState *RootKeyState
}

// NewState returns a state with separate CMR and user root key stores.
func NewState(factory database.TxnRunnerFactory) *State {
	return &State{
		BakeryConfigState: NewBakeryConfigState(factory),
		cmrRootKeyState:   NewRootKeyState(factory, cmrNamespace),
		userRootKeyState:  NewRootKeyState(factory, userNamespace),
	}
}

// GetCMRRootKeyState returns the root key state for CMR macaroons.
func (s *State) GetCMRRootKeyState() *RootKeyState {
	return s.cmrRootKeyState
}

// GetUserRootKeyState returns the root key state for user macaroons.
func (s *State) GetUserRootKeyState() *RootKeyState {
	return s.userRootKeyState
}

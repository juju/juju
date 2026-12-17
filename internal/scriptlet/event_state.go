// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"github.com/canonical/sqlair"
	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
)

// ApplicationInfo describes the deployed application receiving an event.
type ApplicationInfo struct {
	// Name is the deployed application name.
	Name string

	Revision *int

	// Channel is the followed "<track>/<risk>" channel. An empty value
	// is exposed as None on the Starlark side.
	Channel string
}

// EventState is the state of a dispatched event: the read-only
// transaction it executes within, and its intent collectors.
type EventState struct {
	// Txn is the read-only transaction open for the event's execution.
	Txn *sqlair.TX

	// Collectors holds the event's intent collectors.
	Collectors *IntentCollectors
}

// eventStateForThread returns the state of the given thread's event,
// or starform.ErrUnavailable without an observed event.
func eventStateForThread(thread *starlark.Thread) (*EventState, error) {
	event := starform.Event(thread)
	state, ok := event.State.(*EventState)
	if !ok || state == nil {
		return nil, starform.ErrUnavailable
	}
	return state, nil
}

// readTxnForThread returns the read-only transaction of the given
// thread's event, or starform.ErrUnavailable without one.
func readTxnForThread(thread *starlark.Thread) (*sqlair.TX, error) {
	state, err := eventStateForThread(thread)
	if err != nil {
		return nil, err
	}
	if state.Txn == nil {
		return nil, starform.ErrUnavailable
	}
	return state.Txn, nil
}

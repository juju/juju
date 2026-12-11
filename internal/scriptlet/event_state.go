// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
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

// EventState is the state available to builtins while handling one event.
type EventState struct {
	IntentCollector   IntentCollector
	ApplicationInfo   ApplicationInfo
	ApplicationConfig map[string]any
}

// eventStateForThread returns the event's EventState from the thread.
func eventStateForThread(thread *starlark.Thread) (*EventState, error) {
	event := starform.Event(thread)
	state, ok := event.State.(*EventState)
	if !ok || state == nil {
		return nil, starform.ErrUnavailable
	}
	return state, nil
}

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

	// RevisionPresent indicates whether a charm revision is recorded.
	RevisionPresent bool

	// Revision is the charm revision, only meaningful when
	// RevisionPresent is true.
	Revision int

	// Channel is the followed "<track>/<risk>" channel. An empty value
	// is exposed as None on the Starlark side.
	Channel string
}

// EventState is the state available to builtins while handling one event.
type EventState struct {
	// IntentCollector accumulates the intents declared while handling the
	// event.
	IntentCollector IntentCollector

	// ApplicationInfo describes the deployed application.
	ApplicationInfo ApplicationInfo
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

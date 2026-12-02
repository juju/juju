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

	// Revision is the charmhub revision, or the local revision for local
	// charms. It is only meaningful when RevisionPresent is true.
	Revision int

	// RevisionPresent indicates whether a charm revision is recorded.
	RevisionPresent bool

	// Channel is the "<track>/<risk>" charmhub channel being followed. It
	// is empty if no channel is available, for example for local charms.
	Channel string
}

// EventState is the state available to scriptlet builtins while handling one
// event. It accumulates intents and describes the deployed application
// receiving the event.
type EventState struct {
	*IntentCollector

	// Application describes the deployed application receiving the event.
	Application ApplicationInfo
}

// eventStateForThread returns the EventState for the event being handled on
// the given thread.
func eventStateForThread(thread *starlark.Thread) (*EventState, error) {
	event := starform.Event(thread)
	state, ok := event.State.(*EventState)
	if !ok || state == nil {
		return nil, starform.ErrUnavailable
	}
	return state, nil
}

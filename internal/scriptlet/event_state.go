// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

// ApplicationInfo describes the deployed application receiving an event.
type ApplicationInfo struct {
	// Name is the deployed application name.
	Name string

	RevisionPresent bool
	Revision        int

	// Channel is the followed "<track>/<risk>" channel. An empty value
	// is exposed as None on the Starlark side.
	Channel string
}


// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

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

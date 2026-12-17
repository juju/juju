// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"

	"github.com/canonical/sqlair"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/watcher"
	domainunitless "github.com/juju/juju/domain/unitless"
)

// ScriptletService supplies the worker with scriptlet application state.
type ScriptletService interface {
	// WatchScriptletApplications emits application UUIDs whose scriptlet
	// execution should be scheduled.
	WatchScriptletApplications(context.Context) (watcher.StringsWatcher, error)

	// WatchScriptletApplication emits when an application changes life or
	// charm, or is removed. Its initial event indicates that the subscription
	// is active.
	WatchScriptletApplication(
		ctx context.Context, applicationUUID coreapplication.UUID,
	) (watcher.NotifyWatcher, error)

	// GetScriptletApplication returns the Starform scriptlet application for an
	// application.
	GetScriptletApplication(ctx context.Context, applicationUUID coreapplication.UUID) (domainunitless.ScriptletApplication, error)

	// WatchApplicationEvents emits event names that should be dispatched for
	// the application.
	WatchApplicationEvents(ctx context.Context, applicationUUID coreapplication.UUID) (watcher.StringsWatcher, error)

	// ReadTxn opens a new read-only transaction, in which writes are
	// prevented, and calls fn with it. fn must not retain either.
	ReadTxn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error

	// GetScriptletEvent returns the event snapshot for the dispatch,
	// read from the given read-only transaction.
	GetScriptletEvent(ctx context.Context, tx *sqlair.TX, applicationUUID coreapplication.UUID, eventType domainunitless.EventType) (domainunitless.Event, error)

	// GetApplicationInfo returns the deployed application's name,
	// charm revision and followed channel, read from tx.
	GetApplicationInfo(ctx context.Context, tx *sqlair.TX, applicationUUID coreapplication.UUID) (domainunitless.ApplicationInfo, error)
}

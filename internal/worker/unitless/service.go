// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/watcher"
	domainapplication "github.com/juju/juju/domain/application"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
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

	// GetScriptletEvent returns an Event with attributes related to input
	// event type, relevant to the application with the input UUID.
	GetScriptletEvent(ctx context.Context, applicationUUID coreapplication.UUID, eventType domainunitless.EventType) (domainunitless.Event, error)
}

// ApplicationInfoService provides information about deployed applications.
type ApplicationInfoService interface {
	// GetApplicationInfo returns the deployed name, charm revision and
	// channel of the application, or [applicationerrors.ApplicationNotFound].
	GetApplicationInfo(ctx context.Context, applicationUUID coreapplication.UUID) (domainapplication.ApplicationInfo, error)
}

// ApplicationConfigService supplies application charm configuration.
type ApplicationConfigService interface {
	// GetApplicationConfigWithDefaults returns the application config
	// attributes, or their charm default if not set.
	GetApplicationConfigWithDefaults(
		ctx context.Context, applicationUUID coreapplication.UUID,
	) (internalcharm.Config, error)
}

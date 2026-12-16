// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"fmt"

	"github.com/juju/collections/transform"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	domainlife "github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/unitless"
	unitlessinternal "github.com/juju/juju/domain/unitless/internal"
	"github.com/juju/juju/internal/errors"
)

// State describes the persistence operations required by the unitless service.
type State interface {
	// GetScriptletApplication returns the scriptlet application associated with the
	// application identified by applicationUUID.
	GetScriptletApplication(
		ctx context.Context,
		applicationUUID string,
	) (unitlessinternal.ScriptletApplication, error)

	// GetScriptletEvent returns the named event for the application identified
	// by applicationUUID.
	GetScriptletEvent(
		ctx context.Context,
		applicationUUID string,
		eventName string,
	) (unitless.Event, error)

	// InitialWatchStatementScriptletApplications returns the initial query and
	// namespace used to watch applications backed by scriptlets.
	InitialWatchStatementScriptletApplications() (string, eventsource.NamespaceQuery)

	// ScriptletApplicationNamespace returns the namespace used to watch an
	// application's lifecycle and charm.
	ScriptletApplicationNamespace() string

	// InitialWatchStatementApplicationConfigHash returns the initial query and
	// namespace used to watch an application's config hash.
	InitialWatchStatementApplicationConfigHash(applicationUUID string) (string, eventsource.NamespaceQuery)

	// GetApplicationConfigHash returns the SHA256 hash of the application
	// config for the application identified by applicationUUID. If the
	// application has no config hash, an empty string is returned.
	GetApplicationConfigHash(ctx context.Context, applicationUUID string) (string, error)

	// GetApplicationRelationUUIDs returns the UUIDs of relations that have
	// an endpoint on the application identified by applicationUUID.
	GetApplicationRelationUUIDs(ctx context.Context, applicationUUID string) ([]string, error)

	// GetApplicationRelatedUnitUUIDs returns the UUIDs of units in relations
	// that have an endpoint on the application identified by applicationUUID.
	GetApplicationRelatedUnitUUIDs(ctx context.Context, applicationUUID string) ([]string, error)

	// GetRelationLifeForApplication returns the relation's life and whether
	// it has an endpoint on the application.
	GetRelationLifeForApplication(
		ctx context.Context, relationUUID, applicationUUID string,
	) (domainlife.Life, bool, error)

	// GetRelationUnitForApplication reports whether the unit identified by
	// unitUUID is in a relation of the application.
	GetRelationUnitForApplication(
		ctx context.Context, unitUUID, applicationUUID string,
	) (bool, error)

	// GetRelationUnitSettingsForApplication reports whether the relation
	// unit with changed settings is in a relation of the application.
	GetRelationUnitSettingsForApplication(
		ctx context.Context, relationUnitUUID, applicationUUID string,
	) (bool, error)

	// FilterScriptletApplications returns the input application UUIDs whose
	// charms have scriptlet sources.
	FilterScriptletApplications(ctx context.Context, applicationUUIDs []string) ([]string, error)
}

// WatcherFactory creates watchers over model database changes.
type WatcherFactory interface {
	NewNamespaceMapperWatcher(
		ctx context.Context,
		initialQuery eventsource.NamespaceQuery,
		summary string,
		mapper eventsource.Mapper,
		filterOption eventsource.FilterOption,
		filterOptions ...eventsource.FilterOption,
	) (watcher.StringsWatcher, error)

	NewNotifyWatcher(
		ctx context.Context,
		summary string,
		filterOption eventsource.FilterOption,
		filterOptions ...eventsource.FilterOption,
	) (watcher.NotifyWatcher, error)
}

// Service provides access to unitless application scriptlets and events.
type Service struct {
	st State
}

// NewService returns a new unitless service.
func NewService(st State) *Service {
	return &Service{st: st}
}

// GetScriptletApplication returns the scriptlet application associated with an
// application.
func (s *Service) GetScriptletApplication(
	ctx context.Context,
	applicationUUID coreapplication.UUID,
) (unitless.ScriptletApplication, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := applicationUUID.Validate(); err != nil {
		return unitless.ScriptletApplication{}, errors.Errorf("application UUID: %w", err)
	}
	result, err := s.st.GetScriptletApplication(ctx, applicationUUID.String())
	if err != nil {
		return unitless.ScriptletApplication{}, errors.Capture(err)
	}
	if result.UUID == "" {
		return unitless.ScriptletApplication{}, nil
	}
	life, err := result.Life.Value()
	if err != nil {
		return unitless.ScriptletApplication{}, errors.Errorf("decoding application life: %w", err)
	}
	return unitless.ScriptletApplication{
		UUID:      coreapplication.UUID(result.UUID),
		Name:      result.Name,
		Life:      life,
		CharmUUID: corecharm.ID(result.CharmUUID),
		Sources: transform.Slice(result.Sources, func(source unitlessinternal.ScriptSource) unitless.ScriptSource {
			return unitless.ScriptSource{
				LoadPath: source.LoadPath,
				Source:   source.Source,
			}
		}),
	}, nil
}

// GetScriptletEvent returns the event payload for an application event.
func (s *Service) GetScriptletEvent(
	ctx context.Context,
	applicationUUID coreapplication.UUID,
	eventType unitless.EventType,
) (unitless.Event, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := applicationUUID.Validate(); err != nil {
		return unitless.Event{}, errors.Errorf("application UUID: %w", err)
	}
	if eventType == "" {
		return unitless.Event{}, errors.New("empty event type not valid").Add(coreerrors.NotValid)
	}
	return s.st.GetScriptletEvent(ctx, applicationUUID.String(), string(eventType))
}

// WatchableService provides access to unitless application scriptlets and
// events, including watchers for changes.
type WatchableService struct {
	Service
	watcherFactory WatcherFactory
}

// NewWatchableService returns a new watchable unitless service.
func NewWatchableService(st State, watcherFactory WatcherFactory) *WatchableService {
	return &WatchableService{
		Service:        *NewService(st),
		watcherFactory: watcherFactory,
	}
}

// WatchScriptletApplications returns a watcher for applications that have a
// scriptlet.
func (s *WatchableService) WatchScriptletApplications(ctx context.Context) (watcher.StringsWatcher, error) {
	namespace, initialQuery := s.st.InitialWatchStatementScriptletApplications()
	mapper := func(ctx context.Context, changes []changestream.ChangeEvent) ([]string, error) {
		applicationIDs := make([]string, len(changes))
		for i, change := range changes {
			applicationIDs[i] = change.Changed()
		}

		filtered, err := s.st.FilterScriptletApplications(ctx, applicationIDs)
		if err != nil {
			return nil, errors.Capture(err)
		}
		included := make(map[string]struct{}, len(filtered))
		for _, applicationID := range filtered {
			included[applicationID] = struct{}{}
		}

		result := make([]string, 0, len(filtered))
		for _, applicationID := range applicationIDs {
			if _, ok := included[applicationID]; ok {
				result = append(result, applicationID)
			}
		}
		return result, nil
	}
	return s.watcherFactory.NewNamespaceMapperWatcher(
		ctx,
		initialQuery,
		"scriptlet applications watcher",
		mapper,
		eventsource.NamespaceFilter(namespace, changestream.Changed),
	)
}

// WatchScriptletApplication returns a watcher that emits when the
// application changes life or charm, or is removed. Its initial event indicates
// that the subscription is active.
func (s *WatchableService) WatchScriptletApplication(
	ctx context.Context, applicationUUID coreapplication.UUID,
) (watcher.NotifyWatcher, error) {
	if err := applicationUUID.Validate(); err != nil {
		return nil, errors.Errorf("application UUID: %w", err)
	}
	return s.watcherFactory.NewNotifyWatcher(
		ctx,
		"scriptlet application watcher",
		eventsource.PredicateFilter(
			s.st.ScriptletApplicationNamespace(),
			changestream.All,
			eventsource.EqualsPredicate(applicationUUID.String()),
		),
	)
}

// WatchApplicationEvents returns a watcher for events associated with an
// application. The watcher emits event names that should be dispatched for
// the application.
//
// The [unitless.EventConfigChanged] event is emitted when the application's
// config hash changes. The first config hash is always dispatched, so the
// application receives a config changed event for its current config when
// the watcher starts. Changes to another application's config hash are not
// reported. When the config hash row is deleted, as happens when the
// application is destroyed, no event is emitted.
// The relation events correspond to the jujuc relation hooks; relations
// and units existing at subscription time are not replayed.
func (s *WatchableService) WatchApplicationEvents(
	ctx context.Context,
	applicationUUID coreapplication.UUID,
) (watcher.StringsWatcher, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := applicationUUID.Validate(); err != nil {
		return nil, errors.Errorf("application UUID: %w", err)
	}

	// sha256 is the current config hash for the application. It is seeded
	// by the initial query and updated as changes are dispatched.
	var sha256 string

	// relations holds the UUIDs of relations that have an endpoint on the
	// application and whose creation has been reported, if it occurred
	// after the watcher started. It is seeded by the initial query so
	// existing relations do not replay their creation.
	relations := make(map[string]struct{})

	// relatedUnits holds the UUIDs of remote units in relations of the
	// application. It is seeded by the initial query, and used to resolve
	// relation unit deletions, whose rows are gone by the time the change
	// is seen.
	relatedUnits := make(map[string]struct{})

	table, query := s.st.InitialWatchStatementApplicationConfigHash(applicationUUID.String())
	return s.watcherFactory.NewNamespaceMapperWatcher(
		ctx,
		func(ctx context.Context, txn database.TxnRunner) ([]string, error) {
			initialResults, err := query(ctx, txn)
			if err != nil {
				return nil, errors.Capture(err)
			}
			if len(initialResults) == 1 {
				sha256 = initialResults[0]
			}

			// Seed the relations and related units that exist at
			// subscription time, so their creation and joining are not
			// replayed as events.
			relationUUIDs, err := s.st.GetApplicationRelationUUIDs(ctx, applicationUUID.String())
			if err != nil {
				return nil, errors.Capture(err)
			}
			for _, relationUUID := range relationUUIDs {
				relations[relationUUID] = struct{}{}
			}
			unitUUIDs, err := s.st.GetApplicationRelatedUnitUUIDs(ctx, applicationUUID.String())
			if err != nil {
				return nil, errors.Capture(err)
			}
			for _, unitUUID := range unitUUIDs {
				relatedUnits[unitUUID] = struct{}{}
			}

			// The first config hash is always dispatched, so the application
			// receives a config changed event for its current config.
			return []string{unitless.EventConfigChanged.String()}, nil
		},
		fmt.Sprintf("application events watcher for %q", applicationUUID),
		func(ctx context.Context, changes []changestream.ChangeEvent) ([]string, error) {
			ctx, span := trace.Start(ctx, trace.NameFromFunc())
			defer span.End()

			// If there are no changes, return no changes.
			if len(changes) == 0 {
				return nil, nil
			}

			// events holds the event names to dispatch for this batch.
			// Consecutive duplicates are dropped: a remote unit joining a
			// relation writes both a relation unit and its settings hash,
			// and the resulting second "relation_changed" is redundant.
			var events []string
			emit := func(name string) {
				if len(events) > 0 && events[len(events)-1] == name {
					return
				}
				events = append(events, name)
			}

			configChanged := false
			for _, change := range changes {
				switch change.Namespace() {
				case table:
					configChanged = true

				case "relation":
					relationUUID := change.Changed()
					if change.Type()&changestream.Deleted != 0 {
						// The relation row is gone, so involvement cannot be
						// resolved; a known relation necessarily had an
						// endpoint on the application.
						if _, ok := relations[relationUUID]; ok {
							delete(relations, relationUUID)
							emit("relation_broken")
						}
						continue
					}
					life, involved, err := s.st.GetRelationLifeForApplication(
						ctx, relationUUID, applicationUUID.String())
					if err != nil {
						return nil, errors.Capture(err)
					}
					if !involved {
						continue
					}
					_, seen := relations[relationUUID]
					switch {
					case life == domainlife.Alive && !seen:
						relations[relationUUID] = struct{}{}
						emit("relation_created")
					case life != domainlife.Alive && seen:
						// The relation is going away. Once broken is
						// reported, no further events name the relation.
						delete(relations, relationUUID)
						emit("relation_broken")
					}

				case "relation_unit":
					// The change log records the unit UUID for the
					// relation_unit namespace.
					unitUUID := change.Changed()
					if change.Type()&changestream.Deleted != 0 {
						// The relation unit row is gone, so involvement
						// cannot be resolved; a known unit necessarily
						// belonged to a relation of the application.
						if _, ok := relatedUnits[unitUUID]; ok {
							delete(relatedUnits, unitUUID)
							emit("relation_departed")
						}
						continue
					}
					if _, ok := relatedUnits[unitUUID]; ok {
						continue
					}
					involved, err := s.st.GetRelationUnitForApplication(
						ctx, unitUUID, applicationUUID.String())
					if err != nil {
						return nil, errors.Capture(err)
					}
					if !involved {
						continue
					}
					relatedUnits[unitUUID] = struct{}{}
					// The changed event always follows the joined event
					// for a unit, mirroring jujuc's hook ordering.
					emit("relation_joined")
					emit("relation_changed")

				case "relation_unit_settings_hash":
					// Settings deletions accompany departures, which the
					// relation_unit namespace reports.
					if change.Type()&changestream.Deleted != 0 {
						continue
					}
					involved, err := s.st.GetRelationUnitSettingsForApplication(
						ctx, change.Changed(), applicationUUID.String())
					if err != nil {
						return nil, errors.Capture(err)
					}
					if involved {
						emit("relation_changed")
					}
				}
			}

			if configChanged {
				currentSHA256, err := s.st.GetApplicationConfigHash(ctx, applicationUUID.String())
				if err != nil {
					return nil, errors.Capture(err)
				}
				// An empty hash means the application's config hash row has
				// been deleted, i.e. the application is going away. No event
				// is dispatched: the initial dispatch is unconditional, so
				// the empty case never needs one.
				if currentSHA256 != "" && currentSHA256 != sha256 {
					sha256 = currentSHA256
					events = append(events, unitless.EventConfigChanged.String())
				}
			}

			return events, nil
		},
		eventsource.NamespaceFilter(table, changestream.All),
		eventsource.NamespaceFilter("relation", changestream.All),
		eventsource.NamespaceFilter("relation_unit", changestream.All),
		eventsource.NamespaceFilter("relation_unit_settings_hash", changestream.All),
	)
}

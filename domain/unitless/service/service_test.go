// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	corelife "github.com/juju/juju/core/life"
	corerelation "github.com/juju/juju/core/relation"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/unitless"
	unitlessinternal "github.com/juju/juju/domain/unitless/internal"
	coretesting "github.com/juju/juju/internal/testing"
)

type serviceSuite struct {
	coretesting.BaseSuite

	state *MockState
}

func TestServiceSuite(t *testing.T) {
	tc.Run(t, &serviceSuite{})
}

func (s *serviceSuite) TestWatchScriptletApplications(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().InitialWatchStatementScriptletApplications().Return(
		"application", func(context.Context, database.TxnRunner) ([]string, error) {
			return nil, nil
		},
	)

	w, err := NewWatchableService(s.state, &stubWatcherFactory{}).
		WatchScriptletApplications(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	c.Check(<-w.Changes(), tc.HasLen, 0)
}

func (s *serviceSuite) TestGetScriptletApplication(c *tc.C) {
	defer s.setupMocks(c).Finish()

	charmUUID := tc.Must(c, corecharm.NewID)
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().GetScriptletApplication(gomock.Any(), applicationUUID.String()).Return(
		unitlessinternal.ScriptletApplication{
			UUID:      applicationUUID.String(),
			Name:      "foo",
			Life:      life.Alive,
			CharmUUID: charmUUID.String(),
			Sources: []unitlessinternal.ScriptSource{{
				LoadPath: "hook.star",
				Source:   "def init(): pass",
			}},
		}, nil,
	)

	scriptlet, err := NewService(s.state).GetScriptletApplication(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(scriptlet, tc.DeepEquals, unitless.ScriptletApplication{
		UUID:      applicationUUID,
		Name:      "foo",
		Life:      corelife.Alive,
		CharmUUID: charmUUID,
		Sources: []unitless.ScriptSource{{
			LoadPath: "hook.star",
			Source:   "def init(): pass",
		}},
	})
}

func (s *serviceSuite) TestGetScriptletApplicationInvalidApplicationUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := NewService(s.state).GetScriptletApplication(
		c.Context(), coreapplication.UUID("not-valid"),
	)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `application UUID: uuid "not-valid" not valid`)
}

func (s *serviceSuite) TestWatchApplicationEvents(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)
	s.expectRelationSeeding(c, applicationUUID, nil, nil)
	s.state.EXPECT().GetApplicationConfigHash(gomock.Any(), applicationUUID.String()).Return("hash-2", nil).Times(2)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	// The first config hash is always dispatched as a config changed event.
	initialEvents, err := factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialEvents, tc.DeepEquals, []string{unitless.EventConfigChanged.String()})

	changes := []changestream.ChangeEvent{changeEvent{
		namespace: "application_config_hash", changed: applicationUUID.String(),
	}}

	// A config hash change emits a config changed event.
	events, err := factory.mapper(c.Context(), changes)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{unitless.EventConfigChanged.String()})

	// A change that leaves the application's config hash untouched emits no
	// events. This covers changes to another application's config hash.
	events, err = factory.mapper(c.Context(), changes)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)
}

func (s *serviceSuite) TestWatchApplicationEventsRelationLifecycle(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)

	// The relation exists at subscription time, so its creation is not
	// replayed as an event.
	existingRelationUUID := tc.Must(c, corerelation.NewUUID)
	s.expectRelationSeeding(c, applicationUUID, []string{existingRelationUUID.String()}, nil)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)
	initialEvents, err := factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialEvents, tc.DeepEquals, []string{unitless.EventConfigChanged.String()})

	// A life change of an existing relation to a state that is still alive
	// emits nothing.
	s.state.EXPECT().GetRelationLifeForApplication(
		gomock.Any(), existingRelationUUID.String(), applicationUUID.String(),
	).Return(life.Alive, true, nil)
	events, err := factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation", changed: existingRelationUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)

	// A new relation with an endpoint on the application emits
	// relation_created.
	newRelationUUID := tc.Must(c, corerelation.NewUUID)
	s.state.EXPECT().GetRelationLifeForApplication(
		gomock.Any(), newRelationUUID.String(), applicationUUID.String(),
	).Return(life.Alive, true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation", changed: newRelationUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_created"})

	// The same relation changing again while alive emits nothing.
	s.state.EXPECT().GetRelationLifeForApplication(
		gomock.Any(), newRelationUUID.String(), applicationUUID.String(),
	).Return(life.Alive, true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation", changed: newRelationUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)

	// The relation dying emits relation_broken.
	s.state.EXPECT().GetRelationLifeForApplication(
		gomock.Any(), newRelationUUID.String(), applicationUUID.String(),
	).Return(life.Dying, true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation", changed: newRelationUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_broken"})
}

func (s *serviceSuite) TestWatchApplicationEventsRelationRemoved(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)

	relationUUID := tc.Must(c, corerelation.NewUUID)
	s.expectRelationSeeding(c, applicationUUID, []string{relationUUID.String()}, nil)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)
	_, err = factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)

	// Deleting a relation of the application emits relation_broken.
	events, err := factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation", changed: relationUUID.String(),
			changeType: changestream.Deleted,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_broken"})

	// Deleting a relation that was never reported emits nothing.
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation", changed: tc.Must(c, corerelation.NewUUID).String(),
			changeType: changestream.Deleted,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)
}

func (s *serviceSuite) TestWatchApplicationEventsRelationNotInvolved(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)
	s.expectRelationSeeding(c, applicationUUID, nil, nil)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)
	_, err = factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)

	// Changes to another application's relations are not reported.
	relationUUID := tc.Must(c, corerelation.NewUUID)
	s.state.EXPECT().GetRelationLifeForApplication(
		gomock.Any(), relationUUID.String(), applicationUUID.String(),
	).Return(0, false, nil)
	events, err := factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation", changed: relationUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)
}

func (s *serviceSuite) TestWatchApplicationEventsRelationUnits(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)

	// A unit that has already joined a relation of the application when the
	// watcher starts does not replay its joining.
	existingUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.expectRelationSeeding(c, applicationUUID, nil, []string{existingUnitUUID.String()})

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)
	_, err = factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)

	// An existing relation unit changing emits nothing.
	events, err := factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation_unit", changed: existingUnitUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)

	// A new remote unit in a relation of the application emits
	// relation_joined followed by relation_changed, mirroring jujuc's
	// hook ordering.
	newUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.state.EXPECT().GetRelationUnitForApplication(
		gomock.Any(), newUnitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation_unit", changed: newUnitUUID.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_joined", "relation_changed"})

	// A settings change of a remote unit in a relation of the application
	// emits relation_changed. It does not re-emit the joined event. The
	// settings hash change records the relation unit UUID.
	newRelationUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.state.EXPECT().GetRelationUnitSettingsForApplication(
		gomock.Any(), newRelationUnitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation_unit_settings_hash", changed: newRelationUnitUUID.String(),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_changed"})

	// A settings change of a unit in another application's relation emits
	// nothing.
	otherRelationUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.state.EXPECT().GetRelationUnitSettingsForApplication(
		gomock.Any(), otherRelationUnitUUID.String(), applicationUUID.String(),
	).Return(false, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation_unit_settings_hash", changed: otherRelationUnitUUID.String(),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)

	// The new unit leaving the relation emits relation_departed.
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation_unit", changed: newUnitUUID.String(),
			changeType: changestream.Deleted,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_departed"})

	// Deleting a relation unit that was never reported emits nothing.
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation_unit", changed: tc.Must(c, coreunit.NewUUID).String(),
			changeType: changestream.Deleted,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)
}

func (s *serviceSuite) TestWatchApplicationEventsJoinDeduplicatesChanged(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)
	s.expectRelationSeeding(c, applicationUUID, nil, nil)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)
	_, err = factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)

	// A remote unit joining writes both a relation unit and its settings
	// hash in one change; the redundant second relation_changed is
	// dropped, but the joined and changed pair is kept. The relation unit
	// change records the unit UUID and the settings hash change records
	// the relation unit UUID.
	unitUUID := tc.Must(c, coreunit.NewUUID)
	relationUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.state.EXPECT().GetRelationUnitForApplication(
		gomock.Any(), unitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	s.state.EXPECT().GetRelationUnitSettingsForApplication(
		gomock.Any(), relationUnitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	events, err := factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{namespace: "relation_unit", changed: unitUUID.String()},
		changeEvent{
			namespace: "relation_unit_settings_hash", changed: relationUnitUUID.String(),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_joined", "relation_changed"})

	// Two distinct remote units changing their settings in one change
	// collapse to a single relation_changed.
	secondRelationUnitUUID := tc.Must(c, coreunit.NewUUID)
	s.state.EXPECT().GetRelationUnitSettingsForApplication(
		gomock.Any(), relationUnitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	s.state.EXPECT().GetRelationUnitSettingsForApplication(
		gomock.Any(), secondRelationUnitUUID.String(), applicationUUID.String(),
	).Return(true, nil)
	events, err = factory.mapper(c.Context(), []changestream.ChangeEvent{
		changeEvent{
			namespace: "relation_unit_settings_hash", changed: relationUnitUUID.String(),
		},
		changeEvent{
			namespace: "relation_unit_settings_hash", changed: secondRelationUnitUUID.String(),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.DeepEquals, []string{"relation_changed"})
}

func (s *serviceSuite) expectRelationSeeding(
	c *tc.C, applicationUUID coreapplication.UUID, relations, relationUnits []string,
) {
	s.state.EXPECT().GetApplicationRelationUUIDs(gomock.Any(), applicationUUID.String()).Return(relations, nil)
	s.state.EXPECT().GetApplicationRelatedUnitUUIDs(gomock.Any(), applicationUUID.String()).Return(relationUnits, nil)
}

func (s *serviceSuite) TestWatchApplicationEventsConfigHashDeleted(c *tc.C) {
	defer s.setupMocks(c).Finish()

	factory := &stubWatcherFactory{}
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().InitialWatchStatementApplicationConfigHash(applicationUUID.String()).Return(
		"application_config_hash", func(context.Context, database.TxnRunner) ([]string, error) {
			return []string{"hash-1"}, nil
		},
	)
	s.expectRelationSeeding(c, applicationUUID, nil, nil)
	s.state.EXPECT().GetApplicationConfigHash(gomock.Any(), applicationUUID.String()).Return("", nil)

	w, err := NewWatchableService(s.state, factory).WatchApplicationEvents(
		c.Context(), applicationUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	// The first config hash is always dispatched as a config changed event.
	_, err = factory.initialQuery(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)

	// When the application is destroyed, its config hash row is deleted and
	// the current hash is empty. No event is dispatched for the deletion;
	// the dying watcher stops the application without a final spurious
	// config changed event.
	changes := []changestream.ChangeEvent{changeEvent{
		namespace: "application_config_hash", changed: applicationUUID.String(),
	}}
	events, err := factory.mapper(c.Context(), changes)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(events, tc.HasLen, 0)
}

func (s *serviceSuite) TestWatchApplicationEventsInvalidApplicationUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := NewWatchableService(s.state, &stubWatcherFactory{}).WatchApplicationEvents(
		c.Context(), coreapplication.UUID("not-valid"),
	)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `application UUID: uuid "not-valid" not valid`)
}

func (s *serviceSuite) TestGetScriptletEvent(c *tc.C) {
	defer s.setupMocks(c).Finish()

	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().GetScriptletEvent(gomock.Any(), applicationUUID.String(), "config-changed").Return(unitless.Event{}, nil)

	event, err := NewService(s.state).GetScriptletEvent(
		c.Context(), applicationUUID, "config-changed",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(event, tc.DeepEquals, unitless.Event{})
}

func (s *serviceSuite) TestGetScriptletEventInvalidApplicationUUID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := NewService(s.state).GetScriptletEvent(
		c.Context(), coreapplication.UUID("not-valid"), "config-changed",
	)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `application UUID: uuid "not-valid" not valid`)
}

func (s *serviceSuite) TestGetScriptletEventEmptyEventType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := NewService(s.state).GetScriptletEvent(
		c.Context(), tc.Must(c, coreapplication.NewUUID), "",
	)
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "empty event type not valid")
}

func (s *serviceSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.state = NewMockState(ctrl)

	c.Cleanup(func() {
		s.state = nil
	})

	return ctrl
}

type changeEvent struct {
	namespace  string
	changed    string
	changeType changestream.ChangeType
}

func (e changeEvent) Changed() string               { return e.changed }
func (e changeEvent) Namespace() string             { return e.namespace }
func (e changeEvent) Type() changestream.ChangeType { return e.changeType }

type stubWatcherFactory struct {
	initialQuery eventsource.NamespaceQuery
	summary      string
	mapper       eventsource.Mapper
}

func (f *stubWatcherFactory) NewNamespaceMapperWatcher(
	_ context.Context,
	initialQuery eventsource.NamespaceQuery,
	summary string,
	mapper eventsource.Mapper,
	_ eventsource.FilterOption,
	_ ...eventsource.FilterOption,
) (watcher.StringsWatcher, error) {
	f.initialQuery = initialQuery
	f.summary = summary
	f.mapper = mapper
	return watcher.TODO[[]string](), nil
}

func (f *stubWatcherFactory) NewNotifyWatcher(
	_ context.Context,
	_ string,
	_ eventsource.FilterOption,
	_ ...eventsource.FilterOption,
) (watcher.NotifyWatcher, error) {
	return watcher.TODO[struct{}](), nil
}

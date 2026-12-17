// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"context"

	"github.com/canonical/sqlair"
	"github.com/canonical/starform/formtest"
	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
	"github.com/canonical/starlark/startest"
	"github.com/juju/tc"
)

func (s *scriptletSuite) TestAppTypical(c *tc.C) {
	revision := 42
	state := newEventState(ApplicationInfo{
		Name:     "test-app",
		Revision: &revision,
		Channel:  "latest/stable",
	})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    app = juju.app()
		    dir_snapshot = ["channel", "name", "revision"]
		    assert.eq(dir(app), dir_snapshot)
		    assert.eq(app.name, "test-app")
		    assert.eq(app.revision, 42)
		    assert.eq(app.channel, "latest/stable")
		    assert.eq(str(app), "<application test-app>")
		    assert.eq(repr(app), "<application test-app>")
	`)
}

func (s *scriptletSuite) TestAppUnavailableValues(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    app = juju.app()
		    assert.eq(app.name, "test-app")
		    assert.eq(app.revision, None)
		    assert.eq(app.channel, None)
	`)
}

func (s *scriptletSuite) TestAppUnknownAttr(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    app = juju.app()
		    assert.fails(lambda: app.nonexistent, 'ApplicationInfo has no .nonexistent')
	`)
}

func (s *scriptletSuite) TestAppMemSafe(c *tc.C) {
	assertAppSafety(c, starlark.MemSafe, nil)
}

func (s *scriptletSuite) TestAppCPUSafe(c *tc.C) {
	assertAppSafety(c, starlark.CPUSafe, nil)
}

func (s *scriptletSuite) TestAppTimeSafe(c *tc.C) {
	assertAppSafety(c, starlark.TimeSafe, nil)
}

func (s *scriptletSuite) TestAppIOSafe(c *tc.C) {
	assertAppSafety(c, starlark.IOSafe, nil)
}

// TestAppResolvesLazily asserts that the application info is only
// resolved when the scriptlet calls juju.app, and at most once per event.
func (s *scriptletSuite) TestAppResolvesLazily(c *tc.C) {
	var calls int
	resolve := func() (ApplicationInfo, error) {
		calls++
		return ApplicationInfo{Name: "test-app"}, nil
	}

	// An event that does not call juju.app resolves nothing.
	state := newEmptyEventState()
	state.Collectors.Get[ApplicationInfoCollector]().Resolve =
		func(_ context.Context, tx *sqlair.TX) (ApplicationInfo, error) {
			c.Check(tx, tc.Equals, state.Txn)
			return resolve()
		}
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    pass
	`)
	c.Check(calls, tc.Equals, 0)

	// Repeated juju.app calls within one event resolve once, each
	// resolver receiving the event state's transaction.
	state = newEmptyEventState()
	state.Collectors.Get[ApplicationInfoCollector]().Resolve =
		func(_ context.Context, tx *sqlair.TX) (ApplicationInfo, error) {
			c.Check(tx, tc.Equals, state.Txn)
			return resolve()
		}
	ft = formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    app = juju.app()
		    app = juju.app()
		    assert.eq(app.name, "test-app")
	`)
	c.Check(calls, tc.Equals, 1)
}

// newEventState returns an event state whose application info
// resolves to the given value.
func newEventState(appInfo ApplicationInfo) *EventState {
	state := newEmptyEventState()
	state.Collectors.Get[ApplicationInfoCollector]().Resolve =
		func(context.Context, *sqlair.TX) (ApplicationInfo, error) {
			return appInfo, nil
		}
	return state
}

// testTxn returns an opaque transaction token for tests; nothing
// queries through it, and any attempt panics.
func testTxn() *sqlair.TX {
	return &sqlair.TX{}
}

// newEmptyEventState returns an event state with fresh collectors and
// an opaque transaction.
func newEmptyEventState() *EventState {
	return &EventState{
		Txn:        testTxn(),
		Collectors: newTestEnv().IntentCollectors(),
	}
}

// newEventObject returns a config_changed event object for the given state.
func newEventObject(state *EventState) *starform.EventObject {
	return &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}
}

func assertAppSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	revision := 42
	state := newEventState(ApplicationInfo{
		Name:     "test-app",
		Revision: &revision,
		Channel:  "latest/stable",
	})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RequireSafety(safety)
	if configure != nil {
		configure(ft.ST)
	}
	ft.RunThread(func(thread *starlark.Thread) {
		for i := 0; i < ft.N; i++ {
			result, err := starlark.Call(thread, appBuiltin, nil, nil)
			if err != nil {
				ft.Error(err)
				return
			}
			ft.KeepAlive(result)
		}
	})
}

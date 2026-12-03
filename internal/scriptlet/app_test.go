// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"github.com/canonical/starform/formtest"
	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
	"github.com/canonical/starlark/startest"
	"github.com/juju/tc"
)

func (s *scriptletSuite) TestAppTypical(c *tc.C) {
	state := newEventState(ApplicationInfo{
		Name:            "test-app",
		RevisionPresent: true,
		Revision:        42,
		Channel:         "latest/stable",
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

// newEventState returns collectors for tests, carrying the given
// application.
func newEventState(appInfo ApplicationInfo) *IntentCollectors {
	collectors := newTestEnv().IntentCollectors()
	*collectors.Get[ApplicationInfo]() = appInfo
	return collectors

}

// newEventObject returns a config_changed event object for the given state.
func newEventObject(state *IntentCollectors) *starform.EventObject {
	return &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}
}

func assertAppSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	state := newEventState(ApplicationInfo{
		Name:            "test-app",
		RevisionPresent: true,
		Revision:        42,
		Channel:         "latest/stable",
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
			// The result must stay alive so its allocations remain
			// accounted for.
			ft.KeepAlive(result)
		}
	})
}

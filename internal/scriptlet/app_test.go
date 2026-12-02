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

func (s *scriptletSuite) TestAppReturnsApplicationInfo(c *tc.C) {
	state := newEventState(ApplicationInfo{
		Name:            "test-app",
		Revision:        42,
		RevisionPresent: true,
		Channel:         "latest/stable",
	})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunThread(func(thread *starlark.Thread) {
		result, err := starlark.Call(thread, appBuiltin, nil, nil)
		if err != nil {
			ft.Error(err)
			return
		}
		assertAppDict(c, result, map[string]starlark.Value{
			"name":     starlark.String("test-app"),
			"revision": starlark.MakeInt(42),
			"channel":  starlark.String("latest/stable"),
		})
	})
}

func (s *scriptletSuite) TestAppReturnsDefaultsWhenUnavailable(c *tc.C) {
	// Local charms follow no channel, and may have no recorded revision.
	state := newEventState(ApplicationInfo{Name: "test-app"})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunThread(func(thread *starlark.Thread) {
		result, err := starlark.Call(thread, appBuiltin, nil, nil)
		if err != nil {
			ft.Error(err)
			return
		}
		assertAppDict(c, result, map[string]starlark.Value{
			"name":     starlark.String("test-app"),
			"revision": starlark.None,
			"channel":  starlark.None,
		})
	})
}

func (s *scriptletSuite) TestAppObserveEvent(c *tc.C) {
	// The scriptlet reads the application information from the juju.app
	// builtin during an observed event.
	state := newEventState(ApplicationInfo{
		Name:            "test-app",
		Revision:        42,
		RevisionPresent: true,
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
    assert.eq(app["name"], "test-app")
    assert.eq(app["revision"], 42)
    assert.eq(app["channel"], "latest/stable")
`)
}

func (s *scriptletSuite) TestAppObserveEventDefaults(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    app = juju.app()
    assert.eq(app["name"], "test-app")
    assert.eq(app["revision"], None)
    assert.eq(app["channel"], None)
`)
}

func (s *scriptletSuite) TestAppRejectsArguments(c *tc.C) {
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(newEventState(ApplicationInfo{Name: "test-app"})))

	var callErr error
	ft.RunThread(func(thread *starlark.Thread) {
		_, callErr = starlark.Call(
			thread, appBuiltin, starlark.Tuple{starlark.String("unexpected")}, nil)
	})
	c.Check(callErr, tc.ErrorMatches, `app: got 1 arguments, want at most 0`)
}

func (s *scriptletSuite) TestAppRequiresEventState(c *tc.C) {
	// A thread state other than the collectors is unavailable to juju.app.
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "config_changed",
		State: starlark.NewDict(0),
	})

	var callErr error
	ft.RunThread(func(thread *starlark.Thread) {
		_, callErr = starlark.Call(thread, appBuiltin, nil, nil)
	})
	c.Check(callErr, tc.ErrorMatches, `getting ApplicationInfo from thread.*`)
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
// application information.
func newEventState(info ApplicationInfo) *IntentCollectors {
	collectors := newTestEnv().IntentCollectors()
	*collectors.Get[ApplicationInfo]() = info
	return collectors
}

// newEventObject returns a config_changed event object for the given state.
func newEventObject(state *IntentCollectors) *starform.EventObject {
	return &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}
}

func assertAppDict(c *tc.C, result starlark.Value, expected map[string]starlark.Value) {
	dict, ok := result.(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	c.Assert(dict.Len(), tc.Equals, len(expected))
	for key, want := range expected {
		got, found, err := dict.Get(starlark.String(key))
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(found, tc.IsTrue)
		c.Check(got, tc.DeepEquals, want)
	}
}

func assertAppSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	state := newEventState(ApplicationInfo{
		Name:            "test-app",
		Revision:        42,
		RevisionPresent: true,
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

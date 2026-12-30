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

func (s *scriptletSuite) TestConfigTypical(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	*state.Get[ApplicationConfig]() = map[string]any{
		"zebra":   "last",
		"alpha":   "a string",
		"bravo":   42,
		"charlie": 1.5,
		"delta":   true,
		"echo":    nil,
	}

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    config = juju.config()
		    keys = [key for key in config]
		    assert.eq(keys, ["alpha", "bravo", "charlie", "delta", "echo", "zebra"])
		    assert.eq(config["alpha"], "a string")
		    assert.eq(config["bravo"], 42)
		    assert.eq(config["charlie"], 1.5)
		    assert.eq(config["delta"], True)
		    assert.eq(config["echo"], None)
		    assert.eq(len(config), 6)
	`)
}

func (s *scriptletSuite) TestConfigEmpty(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})

	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(newEventObject(state))
	ft.RunString(`
		def init():
		    juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
		    config = juju.config()
		    assert.eq(len(config), 0)
		    assert.eq(list(config), [])
	`)
}

func (s *scriptletSuite) TestConfigFreshDictPerCall(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	*state.Get[ApplicationConfig]() = map[string]any{"opt": "value"}

	thread := configThread(c, state)
	first, err := starlark.Call(thread, configBuiltin, nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	second, err := starlark.Call(thread, configBuiltin, nil, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(first == second, tc.IsFalse)
}

func (s *scriptletSuite) TestConfigMissingEventState(c *tc.C) {
	thread := &starlark.Thread{}
	_, err := starlark.Call(thread, configBuiltin, nil, nil)
	c.Check(err, tc.ErrorMatches, ".*getting ApplicationConfig from thread.*")
}

func (s *scriptletSuite) TestConfigAllocBudgetExceeded(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	*state.Get[ApplicationConfig]() = map[string]any{"opt": "value"}

	thread := configThread(c, state)
	thread.SetMaxAllocs(1)
	_, err := starlark.Call(thread, configBuiltin, nil, nil)
	// Exceeding the budget cancels the thread; the allocation error
	// surfaces in place of the builtin's wrapped error.
	c.Check(err, tc.ErrorMatches, "exceeded memory allocation limits")
	c.Check(err, tc.ErrorIs, starlark.ErrSafety)
}

func (s *scriptletSuite) TestConfigMemSafe(c *tc.C) {
	assertConfigSafety(c, starlark.MemSafe, nil)
}

func (s *scriptletSuite) TestConfigCPUSafe(c *tc.C) {
	assertConfigSafety(c, starlark.CPUSafe, nil)
}

func (s *scriptletSuite) TestConfigTimeSafe(c *tc.C) {
	assertConfigSafety(c, starlark.TimeSafe, nil)
}

func (s *scriptletSuite) TestConfigIOSafe(c *tc.C) {
	assertConfigSafety(c, starlark.IOSafe, nil)
}

func assertConfigSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	*state.Get[ApplicationConfig]() = map[string]any{
		"opt":   "value",
		"count": 42,
		"ratio": 0.5,
		"on":    true,
		"unset": nil,
	}

	st := startest.From(c)
	st.AddLocal(starformEventObjectLocalKey, &starformEventObjectStorage{Event: &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}})
	st.RequireSafety(safety)
	if configure != nil {
		configure(st)
	}

	st.RunThread(func(thread *starlark.Thread) {
		for i := 0; i < st.N; i++ {
			result, err := starlark.Call(thread, configBuiltin, nil, nil)
			if err != nil {
				st.Error(err)
				return
			}
			st.KeepAlive(result)
		}
	})
}

// configThread returns a thread whose event object holds the given state.
func configThread(c *tc.C, state *IntentCollectors) *starlark.Thread {
	c.Helper()
	thread := &starlark.Thread{}
	thread.SetLocal(starformEventObjectLocalKey, &starformEventObjectStorage{Event: &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}})
	return thread
}

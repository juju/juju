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

// These must match Starform's event object thread-local bridge.
const starformEventObjectLocalKey = "starform-event-object"

type starformEventObjectStorage = struct {
	Event *starform.EventObject
}

func (s *scriptletSuite) TestSetStatusCollectsIntent(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name: "config_changed",
		Attrs: starlark.StringDict{
			"message": starlark.String("updated"),
		},
		State: state,
	})

	ft.RunString(`
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    juju.set_status("active", message=event.message)
`)

	assertStatusIntents(c, state.IntentCollector.Intents(), Intent{
		Type: IntentSetStatus,
		Args: map[string]any{
			"status":  "active",
			"message": "updated",
		},
	})
}

func (s *scriptletSuite) TestSetStatusUnobservedEventHasNoIntent(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "update_status",
		State: state,
	})

	ft.RunString(`
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    juju.set_status("active")
`)

	c.Check(state.IntentCollector.Intents(), tc.DeepEquals, []Intent{})
}

func (s *scriptletSuite) TestSetStatusCPUSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.CPUSafe, func(st *startest.ST) {
		st.SetMinSteps(1)
	})
}

func (s *scriptletSuite) TestSetStatusMemSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.MemSafe, nil)
}

func (s *scriptletSuite) TestSetStatusTimeSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.TimeSafe, nil)
}

func (s *scriptletSuite) TestSetStatusIOSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.IOSafe, nil)
}

func app() *starform.AppObject {
	return &starform.AppObject{
		Name:    "juju",
		Methods: []*starlark.Builtin{appBuiltin, setStatusBuiltin},
	}
}

func assertStatusIntents(c *tc.C, intents []Intent, expected Intent) {
	c.Assert(len(intents), tc.Not(tc.Equals), 0)
	for _, intent := range intents {
		c.Check(intent, tc.DeepEquals, expected)
	}
}

func assertSetStatusSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	st := startest.From(c)
	st.AddLocal(starformEventObjectLocalKey, &starformEventObjectStorage{Event: &starform.EventObject{
		Name:  "config_changed",
		State: state,
	}})
	st.RequireSafety(safety)
	if configure != nil {
		configure(st)
	}

	args := starlark.Tuple{starlark.String("active")}
	kwargs := []starlark.Tuple{{
		starlark.String("message"),
		starlark.String("updated"),
	}}
	st.RunThread(func(thread *starlark.Thread) {
		previousNumIntents := len(state.IntentCollector.Intents())
		for i := 0; i < st.N; i++ {
			result, err := starlark.Call(thread, setStatusBuiltin, args, kwargs)
			if err != nil {
				st.Error(err)
				return
			}
			if result != starlark.None {
				st.Errorf("expected None, got %v", result)
				return
			}
		}

		expectedNumIntents := previousNumIntents + st.N
		intents := state.IntentCollector.Intents()
		if len(intents) != expectedNumIntents {
			st.Errorf("expected %d intents, got %d", expectedNumIntents, len(intents))
			return
		}
		if st.N > 0 {
			assertSetStatusIntent(st, intents[len(intents)-1])
		}
		st.KeepAlive(state)
	})
}

func assertSetStatusIntent(st *startest.ST, intent Intent) {
	if intent.Type != IntentSetStatus {
		st.Errorf("expected intent type %q, got %q", IntentSetStatus, intent.Type)
		return
	}
	if status := intent.Args["status"]; status != "active" {
		st.Errorf(`expected status "active", got %q`, status)
	}
	if message := intent.Args["message"]; message != "updated" {
		st.Errorf(`expected message "updated", got %q`, message)
	}
}

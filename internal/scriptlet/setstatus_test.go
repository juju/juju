// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"
	"testing"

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
		Name:  "config_changed",
		State: state,
	})
	ft.RunString(`
		def init():
			juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
			juju.set_status("updated", kind="active")
	`)

	assertStatusIntents(c, state.IntentCollector.Intents(), Intent{
		Type: IntentSetStatus,
		Args: map[string]any{
			"status":  "active",
			"message": "updated",
		},
	})
}

func (s *scriptletSuite) TestSetStatusDefaultKind(c *tc.C) {
	state := newEventState(ApplicationInfo{Name: "test-app"})
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "config_changed",
		State: state,
	})
	ft.RunString(`
		def init():
			juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
			juju.set_status("updated")
	`)

	assertStatusIntents(c, state.IntentCollector.Intents(), Intent{
		Type: IntentSetStatus,
		Args: map[string]any{
			"status":  "active",
			"message": "updated",
		},
	})
}

func (s *scriptletSuite) TestSetStatusKinds(c *tc.C) {
	tests := []struct {
		name      string
		kind      starlark.Value
		expectErr bool
	}{{
		name: "active",
		kind: starlark.String("active"),
	}, {
		name: "blocked",
		kind: starlark.String("blocked"),
	}, {
		name: "maintenance",
		kind: starlark.String("maintenance"),
	}, {
		name: "waiting",
		kind: starlark.String("waiting"),
	}, {
		name:      "unknown",
		kind:      starlark.String("unknown"),
		expectErr: true,
	}, {
		name:      "terminated",
		kind:      starlark.String("terminated"),
		expectErr: true,
	}, {
		name:      "invalid-name",
		kind:      starlark.String("asdf"),
		expectErr: true,
	}, {
		name:      "empty",
		kind:      starlark.String(""),
		expectErr: true,
	}, {
		name:      "wrong-kind",
		kind:      starlark.None,
		expectErr: true,
	}}
	for _, testCase := range tests {
		c.Run(testCase.name, func(t *testing.T) {
			state := newEventState(ApplicationInfo{Name: "test-app"})
			ft := formtest.From(t)
			ft.SetApp(app())
			ft.SetEvent(&starform.EventObject{
				Name:  "config_changed",
				State: state,
			})

			var err error
			ft.RunThread(func(thread *starlark.Thread) {
				_, err = starlark.Call(thread, setStatusBuiltin,
					starlark.Tuple{starlark.String("message")},
					[]starlark.Tuple{{starlark.String("kind"), testCase.kind}},
				)
			})

			if testCase.expectErr {
				tc.Assert(t, err, tc.NotNil)
				if kind, ok := testCase.kind.(starlark.String); ok {
					tc.Check(t, err.Error(), tc.Contains,
						fmt.Sprintf("invalid status kind %q", string(kind)))
				} else {
					tc.Check(t, err.Error(), tc.Contains, `for parameter "kind"`)
				}
				tc.Check(t, state.IntentCollector.Intents(), tc.HasLen, 0)
				return
			}
			tc.Check(t, err, tc.ErrorIsNil)
			expected := Intent{
				Type: IntentSetStatus,
				Args: map[string]any{
					"status":  string(testCase.kind.(starlark.String)),
					"message": "message",
				},
			}
			for _, intent := range state.IntentCollector.Intents() {
				tc.Check(t, intent, tc.DeepEquals, expected)
			}
		})
	}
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
			juju.set_status("busy")
	`)

	c.Check(state.IntentCollector.Intents(), tc.HasLen, 0)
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
		Methods: []*starlark.Builtin{appBuiltin, configBuiltin, setStatusBuiltin},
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

	args := starlark.Tuple{starlark.String("updated")}
	kwargs := []starlark.Tuple{{
		starlark.String("kind"),
		starlark.String("active"),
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

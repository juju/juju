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

	corestatus "github.com/juju/juju/core/status"
)

// These must match Starform's event object thread-local bridge.
const starformEventObjectLocalKey = "starform-event-object"

type starformEventObjectStorage = struct {
	Event *starform.EventObject
}

func (s *scriptletSuite) TestSetStatusCollectsIntent(c *tc.C) {
	collectors := newTestEnv().IntentCollectors()
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "config_changed",
		State: &EventState{Txn: testTxn(), Collectors: collectors},
	})
	ft.RunString(`
		def init():
			juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
			juju.set_status("updated", kind="active")
	`)

	statusCollector := collectors.Get[StatusCollector]()
	c.Check(statusCollector.Set, tc.IsTrue)
	c.Check(statusCollector.Status, tc.Equals, corestatus.Active)
	c.Check(statusCollector.Message, tc.Equals, "updated")
}

func (s *scriptletSuite) TestSetStatusDefaultKind(c *tc.C) {
	collectors := newTestEnv().IntentCollectors()
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "config_changed",
		State: &EventState{Txn: testTxn(), Collectors: collectors},
	})
	ft.RunString(`
		def init():
			juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
			juju.set_status("updated")
	`)

	statusCollector := collectors.Get[StatusCollector]()
	c.Check(statusCollector.Status, tc.Equals, corestatus.Active)
	c.Check(statusCollector.Message, tc.Equals, "updated")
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
			collectors := newTestEnv().IntentCollectors()
			ft := formtest.From(t)
			ft.SetApp(app())
			ft.SetEvent(&starform.EventObject{
				Name:  "config_changed",
				State: &EventState{Txn: testTxn(), Collectors: collectors},
			})

			var err error
			ft.RunThread(func(thread *starlark.Thread) {
				_, err = starlark.Call(thread, setStatusBuiltin,
					starlark.Tuple{starlark.String("message")},
					[]starlark.Tuple{{starlark.String("kind"), testCase.kind}},
				)
			})

			statusCollector := collectors.Get[StatusCollector]()
			if testCase.expectErr {
				tc.Assert(t, err, tc.NotNil)
				if kind, ok := testCase.kind.(starlark.String); ok {
					tc.Check(t, err.Error(), tc.Contains,
						fmt.Sprintf("invalid status kind %q", string(kind)))
				} else {
					tc.Check(t, err.Error(), tc.Contains, `for parameter "kind"`)
				}
				// The rejected call left the collector untouched.
				tc.Check(t, statusCollector.Status, tc.Equals, corestatus.Status(""))
				tc.Check(t, statusCollector.Message, tc.Equals, "")
				return
			}
			tc.Check(t, err, tc.ErrorIsNil)
			tc.Check(t, statusCollector.Status, tc.Equals, corestatus.Status(string(testCase.kind.(starlark.String))))
			tc.Check(t, statusCollector.Message, tc.Equals, "message")
		})
	}
}

func (s *scriptletSuite) TestSetStatusUnobservedEventHasNoIntent(c *tc.C) {
	collectors := newTestEnv().IntentCollectors()
	ft := formtest.From(c)
	ft.SetApp(app())
	ft.SetEvent(&starform.EventObject{
		Name:  "update_status",
		State: &EventState{Txn: testTxn(), Collectors: collectors},
	})
	ft.RunString(`
		def init():
			juju.observe("config_changed", on_config_changed)

		def on_config_changed(event):
			juju.set_status("busy")
	`)

	statusCollector := collectors.Get[StatusCollector]()
	c.Check(statusCollector.Set, tc.IsFalse)
	c.Check(statusCollector.Status, tc.Equals, corestatus.Status(""))
	c.Check(statusCollector.Message, tc.Equals, "")
}

func (s *scriptletSuite) TestSetStatusWithoutCollectors(c *tc.C) {
	st := startest.From(c)
	st.AddLocal(starformEventObjectLocalKey, &starformEventObjectStorage{Event: &starform.EventObject{
		Name: "config_changed",
	}})

	args := starlark.Tuple{starlark.String("active")}
	st.RunThread(func(thread *starlark.Thread) {
		_, err := starlark.Call(thread, setStatusBuiltin, args, nil)
		c.Assert(err, tc.ErrorMatches, `.*getting status collector from thread: unavailable`)
	})
}

func (s *scriptletSuite) TestCollectorNotRegistered(c *tc.C) {
	collectors := (&EnvRegistry{}).IntentCollectors()
	c.Check(func() {
		collectors.Get[StatusCollector]()
	}, tc.PanicMatches, `internal error: intent collector \*scriptlet\.StatusCollector not registered`)
}

func (s *scriptletSuite) TestSetStatusCPUSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.CPUSafe, func(st *startest.ST) {
		st.SetMaxSteps(0)
	})
}

func (s *scriptletSuite) TestSetStatusMemSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.MemSafe, func(st *startest.ST) {
		st.SetMaxAllocs(0)
	})
}

func (s *scriptletSuite) TestSetStatusTimeSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.TimeSafe, nil)
}

func (s *scriptletSuite) TestSetStatusIOSafe(c *tc.C) {
	assertSetStatusSafety(c, starlark.IOSafe, nil)
}

func newTestEnv() *EnvRegistry {
	env := &EnvRegistry{}
	RegisterEnv(env)
	return env
}

func app() *starform.AppObject {
	return &starform.AppObject{
		Name:    "juju",
		Methods: []*starlark.Builtin{appBuiltin, setStatusBuiltin},
	}
}

func assertSetStatusSafety(c *tc.C, safety starlark.SafetyFlags, configure func(*startest.ST)) {
	collectors := newTestEnv().IntentCollectors()
	st := startest.From(c)
	st.AddLocal(starformEventObjectLocalKey, &starformEventObjectStorage{Event: &starform.EventObject{
		Name:  "config_changed",
		State: &EventState{Txn: testTxn(), Collectors: collectors},
	}})
	st.RequireSafety(safety)
	if configure != nil {
		configure(st)
	}

	// Incoming values are already accounted for by the interpreter, so
	// they are allocated before the measured region; each iteration
	// passes a distinct message.
	messages := []string{"updated", "renewed", "refreshed"}
	argsByMessage := make([]starlark.Tuple, len(messages))
	kwargsByMessage := make([][]starlark.Tuple, len(messages))
	for i, message := range messages {
		argsByMessage[i] = starlark.Tuple{starlark.String(message)}
		kwargsByMessage[i] = []starlark.Tuple{{
			starlark.String("kind"),
			starlark.String("active"),
		}}
	}
	st.RunThread(func(thread *starlark.Thread) {
		for i := 0; i < st.N; i++ {
			args := argsByMessage[i%len(argsByMessage)]
			kwargs := kwargsByMessage[i%len(kwargsByMessage)]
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

		statusCollector := collectors.Get[StatusCollector]()
		expectedMessage := messages[(st.N-1)%len(messages)]
		if statusCollector.Status != "active" || statusCollector.Message != expectedMessage {
			st.Errorf(`expected last status "active"/%q, got %q/%q`,
				expectedMessage, statusCollector.Status, statusCollector.Message)
			return
		}
		st.KeepAlive(statusCollector)
	})
}

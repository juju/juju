// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/canonical/starlark/starlark"
	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	corestatus "github.com/juju/juju/core/status"
	domainunitless "github.com/juju/juju/domain/unitless"
	internallogger "github.com/juju/juju/internal/logger"
	"github.com/juju/juju/internal/scriptlet"
	coretesting "github.com/juju/juju/internal/testing"
)

type starformSuite struct {
	coretesting.BaseSuite
}

func TestStarformSuite(t *testing.T) {
	tc.Run(t, &starformSuite{})
}

func (s *starformSuite) TestExecutorConfigValidate(c *tc.C) {
	config := validExecutorConfig()
	c.Assert(config.Validate(), tc.ErrorIsNil)

	config.Scriptlet = domainunitless.ScriptletApplication{}
	err := config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "no scriptlet sources not valid")

	config = validExecutorConfig()
	config.MaxAllocs = -1
	err = config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "negative MaxAllocs not valid")

	config = validExecutorConfig()
	config.MaxSteps = -1
	err = config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "negative MaxSteps not valid")

	config = validExecutorConfig()
	config.MaxDuration = 0
	err = config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "non-positive MaxDuration not valid")

	config = validExecutorConfig()
	config.MaxDuration = -1
	err = config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "non-positive MaxDuration not valid")

	config = validExecutorConfig()
	config.Logger = nil
	err = config.Validate()
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, "nil Logger not valid")
}

func (s *starformSuite) TestNewStarformExecutorRejectsInvalidConfig(c *tc.C) {
	config := validExecutorConfig()
	config.Logger = nil

	executor, err := NewStarformExecutor(c.Context(), config)
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(executor, tc.IsNil)
}

func (s *starformSuite) TestNewStarformExecutorRejectsUndeclaredObservedEvents(c *tc.C) {
	config := validExecutorConfig()
	config.Scriptlet.Sources = []domainunitless.ScriptSource{{
		LoadPath: "hooks.star",
		Source: `
def init():
    juju.observe("non_existent_event", on_non_existent_event)

def on_non_existent_event(event):
    pass
`,
	}}

	executor, err := NewStarformExecutor(c.Context(), config)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `validating observed events: event "non_existent_event" not supported`)
	c.Check(executor, tc.IsNil)
}

func (s *starformSuite) TestNewStarformExecutorTimesOutLongRunningInit(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    for i in range(1000000000000):
        print(i)
`,
			}},
		},
		MaxAllocs:   1 << 40,
		MaxSteps:    1 << 40,
		MaxDuration: 10 * time.Millisecond,
		Logger:      NewStarformLogAdapter(internallogger.Noop()),
	})
	c.Assert(err, tc.ErrorMatches, `.*Starlark computation cancelled: context deadline exceeded.*`)
	c.Check(executor, tc.IsNil)
}

func (s *starformSuite) TestHandleCollectsIntents(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    juju.set_status(event.message, kind="active")
`,
			}},
		},
		MaxAllocs:   defaultMaxAllocs,
		MaxSteps:    defaultMaxSteps,
		MaxDuration: defaultMaxDuration,
		Logger:      NewStarformLogAdapter(newRecordingLogger()),
	})
	c.Assert(err, tc.ErrorIsNil)

	collectors, err := executor.Handle(c.Context(), domainunitless.Event{
		Name: "config_changed",
		Attrs: map[string]any{
			"message": "updated",
			"config": map[string]any{
				"refresh-token": "abc123",
			},
		},
	}, testTxn(), testResolveApplicationInfo())
	c.Assert(err, tc.ErrorIsNil)
	statusCollector := collectors.Get[scriptlet.StatusCollector]()
	c.Check(statusCollector.Set, tc.IsTrue)
	c.Check(statusCollector.Status, tc.Equals, corestatus.Active)
	c.Check(statusCollector.Message, tc.Equals, "updated")
}

// TestHandleYieldsFreshCollectorsPerEvent asserts that each event gets
// independently minted collectors, so state recorded while handling one
// event does not leak into the next.
func (s *starformSuite) TestHandleYieldsFreshCollectorsPerEvent(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    juju.observe("config_changed", on_config_changed)
    juju.observe("update_status", on_update_status)

def on_config_changed(event):
    juju.set_status("updated", kind="active")

def on_update_status(event):
    pass
`,
			}},
		},
		MaxAllocs:   defaultMaxAllocs,
		MaxSteps:    defaultMaxSteps,
		MaxDuration: defaultMaxDuration,
		Logger:      NewStarformLogAdapter(newRecordingLogger()),
	})
	c.Assert(err, tc.ErrorIsNil)

	first, err := executor.Handle(
		c.Context(), domainunitless.Event{Name: "config_changed"}, testTxn(), testResolveApplicationInfo())
	c.Assert(err, tc.ErrorIsNil)
	second, err := executor.Handle(
		c.Context(), domainunitless.Event{Name: "update_status"}, testTxn(), testResolveApplicationInfo())
	c.Assert(err, tc.ErrorIsNil)

	// The status set while handling the first event reaches its own
	// collectors, and the second event's collectors start from zero.
	firstCollector := first.Get[scriptlet.StatusCollector]()
	c.Check(firstCollector.Set, tc.IsTrue)
	c.Check(firstCollector.Status, tc.Equals, corestatus.Active)
	c.Check(firstCollector.Message, tc.Equals, "updated")
	secondCollector := second.Get[scriptlet.StatusCollector]()
	c.Check(secondCollector.Set, tc.IsFalse)
	c.Check(secondCollector.Status, tc.Equals, corestatus.Status(""))
	c.Check(secondCollector.Message, tc.Equals, "")
	// Minting the second event's collectors left the first's untouched.
	c.Check(firstCollector.Set, tc.IsTrue)
	c.Check(firstCollector.Status, tc.Equals, corestatus.Active)
	c.Check(firstCollector.Message, tc.Equals, "updated")
}

func (s *starformSuite) TestHandleExposesApplicationInfo(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    app = juju.app()
    juju.set_status(
        "%s|%s|%s" % (app.name, app.revision, app.channel),
        kind="active",
    )
`,
			}},
		},
		MaxAllocs:   defaultMaxAllocs,
		MaxSteps:    defaultMaxSteps,
		MaxDuration: defaultMaxDuration,
		Logger:      NewStarformLogAdapter(newRecordingLogger()),
	})
	c.Assert(err, tc.ErrorIsNil)

	revision := 42
	resolutions := make(chan struct{}, 8)
	resolve := func(context.Context, *sqlair.TX) (scriptlet.ApplicationInfo, error) {
		resolutions <- struct{}{}
		return scriptlet.ApplicationInfo{
			Name:     "app",
			Revision: &revision,
			Channel:  "/stable",
		}, nil
	}
	collectors, err := executor.Handle(c.Context(), domainunitless.Event{
		Name: "config_changed",
	}, testTxn(), resolve)
	c.Assert(err, tc.ErrorIsNil)
	statusCollector := collectors.Get[scriptlet.StatusCollector]()
	c.Check(statusCollector.Set, tc.IsTrue)
	c.Check(statusCollector.Status, tc.Equals, corestatus.Active)
	c.Check(statusCollector.Message, tc.Equals, "app|42|/stable")

	// juju.app was called once, so the info was resolved once.
	waitFor(c, resolutions)
	c.Check(len(resolutions), tc.Equals, 0)

	// The resolver is cleared before the collectors escape Handle, so
	// a post-transaction Value call cannot re-run the query.
	appCollector := collectors.Get[scriptlet.ApplicationInfoCollector]()
	c.Check(appCollector.Resolve, tc.IsNil)
	info, err := appCollector.Value(c.Context(), testTxn())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Name, tc.Equals, "app")
}

func (s *starformSuite) TestHandleScriptErrorDiscardsIntents(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    juju.set_status("before failure", kind="active")
    1 / 0
`,
			}},
		},
		MaxAllocs:   defaultMaxAllocs,
		MaxSteps:    defaultMaxSteps,
		MaxDuration: defaultMaxDuration,
		Logger:      NewStarformLogAdapter(newRecordingLogger()),
	})
	c.Assert(err, tc.ErrorIsNil)

	collectors, err := executor.Handle(
		c.Context(), domainunitless.Event{Name: "config_changed"}, testTxn(), testResolveApplicationInfo())
	c.Assert(err, tc.ErrorMatches, `.*division by zero.*`)
	c.Check(collectors, tc.IsNil)
}

func (s *starformSuite) TestHandleTimesOutLongRunningScriptlet(c *tc.C) {
	executor, err := NewStarformExecutor(c.Context(), ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source: `
def init():
    juju.observe("config_changed", on_config_changed)

def on_config_changed(event):
    for i in range(1000000000000):
        print(i)
`,
			}},
		},
		MaxAllocs:   1 << 40,
		MaxSteps:    1 << 40,
		MaxDuration: 10 * time.Millisecond,
		Logger:      NewStarformLogAdapter(internallogger.Noop()),
	})
	c.Assert(err, tc.ErrorIsNil)

	intents, err := executor.Handle(
		c.Context(), domainunitless.Event{Name: "config_changed"}, testTxn(), testResolveApplicationInfo())
	c.Assert(err, tc.ErrorMatches, `.*Starlark computation cancelled: context deadline exceeded.*`)
	c.Check(intents, tc.IsNil)
}

func (s *starformSuite) TestValueToStarlarkConvertsTypedSlices(c *tc.C) {
	value, err := valueToStarlark([]map[string]any{{
		"names":   []string{"juju", "unitless"},
		"enabled": true,
	}, {
		"ports": []int{80, 443},
	}})
	c.Assert(err, tc.ErrorIsNil)

	list, ok := value.(*starlark.List)
	c.Assert(ok, tc.IsTrue)
	c.Assert(list.Len(), tc.Equals, 2)

	first, ok := list.Index(0).(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	names, found, err := first.Get(starlark.String("names"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.IsTrue)
	c.Check(names.String(), tc.Equals, `["juju", "unitless"]`)

	second, ok := list.Index(1).(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	ports, found, err := second.Get(starlark.String("ports"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.IsTrue)
	c.Check(ports.String(), tc.Equals, `[80, 443]`)
}

func (s *starformSuite) TestValueToStarlarkConvertsTypedMaps(c *tc.C) {
	value, err := valueToStarlark(map[string][]string{
		"names": {"juju", "unitless"},
	})
	c.Assert(err, tc.ErrorIsNil)

	dict, ok := value.(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	names, found, err := dict.Get(starlark.String("names"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.IsTrue)
	c.Check(names.String(), tc.Equals, `["juju", "unitless"]`)

	value, err = valueToStarlark(map[string]map[string]bool{
		"features": {
			"enabled": true,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	dict, ok = value.(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	featuresValue, found, err := dict.Get(starlark.String("features"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.IsTrue)
	features, ok := featuresValue.(*starlark.Dict)
	c.Assert(ok, tc.IsTrue)
	enabled, found, err := features.Get(starlark.String("enabled"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.IsTrue)
	c.Check(enabled, tc.Equals, starlark.True)
}

func (s *starformSuite) TestValueToStarlarkRejectsNonStringMapKeys(c *tc.C) {
	_, err := valueToStarlark(map[int]string{1: "one"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(err, tc.ErrorMatches, `unsupported map key type int.*`)
}

// testTxn returns an opaque transaction token for tests; nothing
// queries through it, and any attempt panics.
func testTxn() *sqlair.TX {
	return &sqlair.TX{}
}

// testResolveApplicationInfo returns a resolver that serves the given
// application info without reading through the transaction.
func testResolveApplicationInfo() scriptlet.ApplicationInfoResolver {
	return func(context.Context, *sqlair.TX) (scriptlet.ApplicationInfo, error) {
		return scriptlet.ApplicationInfo{}, nil
	}
}

func validExecutorConfig() ExecutorConfig {
	return ExecutorConfig{
		Scriptlet: domainunitless.ScriptletApplication{
			Sources: []domainunitless.ScriptSource{{
				LoadPath: "hooks.star",
				Source:   "def init(): pass",
			}},
		},
		MaxAllocs:   defaultMaxAllocs,
		MaxSteps:    defaultMaxSteps,
		MaxDuration: defaultMaxDuration,
		Logger:      NewStarformLogAdapter(newRecordingLogger()),
	}
}

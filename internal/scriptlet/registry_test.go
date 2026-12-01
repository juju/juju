// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"

	"github.com/canonical/starlark/starlark"
	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/semversion"
	corestatus "github.com/juju/juju/core/status"
)

func (s *scriptletSuite) TestRegisterEnv(c *tc.C) {
	registry := &EnvRegistry{}
	RegisterEnv(registry)

	snapshot := []string{"app", "set_status"}
	var names []string
	for _, method := range registry.App().Methods {
		names = append(names, method.Name())
	}
	c.Check(names, tc.DeepEquals, snapshot)
}

func (s *scriptletSuite) TestRegistryApp(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddAppMethod(builtin)

	app := registry.App()
	c.Check(app.Name, tc.Equals, "juju")
	c.Check(app.Methods, tc.DeepEquals, []*starlark.Builtin{builtin})

	// Later additions rejected once an app object has been exposed.
	c.Check(func() {
		registry.AddAppMethod(builtin)
	}, tc.PanicMatches, ".*frozen.*")
}

func (s *scriptletSuite) TestRegistryRejectsSameNameBuiltins(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddAppMethod(builtin)

	expected := fmt.Sprintf(".*%s.*", builtin.Name())
	c.Check(func() {
		registry.AddAppMethod(sameNameBuiltin)
	}, tc.PanicMatches, expected)
}

func (s *scriptletSuite) TestRegistryIntentCollectors(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddIntentCollector[StatusCollector]()

	collectors := registry.IntentCollectors()
	statusCollector := collectors.Get[StatusCollector]()
	statusCollector.Set = true
	statusCollector.Status = "active"

	// Each call yields fresh, independent collectors.
	fresh := registry.IntentCollectors().Get[StatusCollector]()
	c.Check(fresh.Set, tc.IsFalse)
	c.Check(fresh.Status, tc.Equals, corestatus.Status(""))
	c.Check(fresh.Message, tc.Equals, "")
}

func (s *scriptletSuite) TestIntentCollectorDuplicatePanics(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddIntentCollector[testCollector]()

	// Duplicates are rejected at registration time.
	c.Check(func() { registry.AddIntentCollector[testCollector]() },
		tc.PanicMatches, `internal error: intent collector \*scriptlet\.testCollector already registered`)
}

// TestIntentCollectorsFreezes asserts that the first IntentCollectors
// call freezes the registry against further collector registration.
func (s *scriptletSuite) TestIntentCollectorsFreezes(c *tc.C) {
	registry := &EnvRegistry{}
	registry.IntentCollectors()

	c.Check(func() {
		registry.AddIntentCollector[testCollector]()
	}, tc.PanicMatches, ".*frozen.*")
}

// testCollector is a second collector type, distinct from StatusCollector,
// used to exercise registration, duplicate and freezing behaviour.
type testCollector struct{}

var builtin = starlark.NewBuiltinWithSafety("builtin", starlark.NotSafe, func(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	return starlark.None, nil
})

var sameNameBuiltin = starlark.NewBuiltinWithSafety("builtin", starlark.NotSafe, func(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	return starlark.None, nil
})

func (s *scriptletSuite) TestAddEvent(c *tc.C) {
	registry := &EnvRegistry{}
	event := registry.AddEvent("config_changed")

	// Setters return the registration, so they may be chained.
	c.Check(event.SetMinVersion("4.2.0"), tc.Equals, event)
	c.Check(event.SetMaxVersion("5.0.0"), tc.Equals, event)
	registry.Validate()
}

func (s *scriptletSuite) TestAddEventPanics(c *tc.C) {
	// Additions are rejected once an app object has been exposed.
	registry := &EnvRegistry{}
	registry.App()
	c.Check(func() { registry.AddEvent("config_changed") },
		tc.PanicMatches, ".*frozen.*")

	// Duplicate event names are rejected.
	registry = &EnvRegistry{}
	registry.AddEvent("config_changed")
	c.Check(func() { registry.AddEvent("config_changed") }, tc.PanicMatches,
		"internal error: event 'config_changed' added twice")

	// Invalid version strings panic.
	c.Check(func() {
		registry.AddEvent("another_event").SetMinVersion("nope")
	}, tc.PanicMatches, `invalid version "nope".*`)
}

func (s *scriptletSuite) TestValidate(c *tc.C) {
	// Events missing their minimum version fail validation.
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: event 'config_changed' missing MinVersion")

	// A maximum version before the minimum version fails validation.
	registry = &EnvRegistry{}
	registry.AddEvent("config_changed").
		SetMinVersion("4.2.0").
		SetMaxVersion("4.1.0")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: event 'config_changed' MaxVersion before MinVersion")

	// Valid declarations validate without panic.
	registry = &EnvRegistry{}
	registry.AddEvent("config_changed").SetMinVersion("4.2.0")
	registry.Validate()
}

func (s *scriptletSuite) TestCheckObservedEvents(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed").
		SetMinVersion("4.2.0").
		SetMaxVersion("5.0.0")
	registry.Validate()
	current := semversion.MustParse("4.2.0")

	// No observed events is a subset of any supported set.
	err := registry.CheckObservedEvents(nil, current)
	c.Assert(err, tc.ErrorIsNil)

	// Observed events must be declared in the registry.
	err = registry.CheckObservedEvents([]string{"non_existent_event"}, current)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)

	// The running version must meet the event's minimum version.
	err = registry.CheckObservedEvents([]string{"config_changed"}, semversion.MustParse("4.1.5"))
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches,
		`event "config_changed" not available before Juju 4\.2\.0 \(current version 4\.1\.5\)`)

	// Versions at or after the event's exclusive maximum version
	// no longer support it.
	err = registry.CheckObservedEvents([]string{"config_changed"}, semversion.MustParse("5.1.0"))
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches,
		`event "config_changed" not available as of Juju 5\.0\.0 \(current version 5\.1\.0\)`)

	// The maximum version is exclusive: the version itself is
	// not supported.
	err = registry.CheckObservedEvents([]string{"config_changed"}, semversion.MustParse("5.0.0"))
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	// Observed events are checked individually.
	err = registry.CheckObservedEvents([]string{
		"config_changed", "non_existent_event",
	}, current)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)

	// Per convention, a pre-release version supports everything its
	// eventual release supports.
	err = registry.CheckObservedEvents([]string{"config_changed"}, semversion.MustParse("4.3-beta1"))
	c.Assert(err, tc.ErrorIsNil)
}

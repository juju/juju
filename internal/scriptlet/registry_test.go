// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"

	"github.com/canonical/starlark/starlark"
	"github.com/juju/tc"

	"github.com/juju/juju/core/assumes"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/semversion"
	corestatus "github.com/juju/juju/core/status"
)

func (s *scriptletSuite) TestRegisterEnv(c *tc.C) {
	registry := &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	RegisterEnv(registry)

	snapshot := []string{"app", "config", "set_status"}
	var names []string
	for _, method := range registry.App().Methods {
		names = append(names, method.Name())
	}
	c.Check(names, tc.DeepEquals, snapshot)

	// RegisterEnv's intent collectors are retrievable per type.
	collectors := registry.IntentCollectors()
	c.Check(collectors.Get[ApplicationInfo](), tc.NotNil)
	c.Check(collectors.Get[ApplicationConfig](), tc.NotNil)
	c.Check(collectors.Get[StatusCollector](), tc.NotNil)
}

func (s *scriptletSuite) TestRegistryFreezesAfterApp(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddAppMethod(builtin)
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())

	app := registry.App()
	c.Check(app.Name, tc.Equals, "juju")
	c.Check(app.Methods, tc.DeepEquals, []*starlark.Builtin{builtin})

	// Later additions rejected once an app object has been exposed.
	c.Check(func() {
		registry.AddAppMethod(builtin)
	}, tc.PanicMatches, ".*frozen.*")
	c.Check(func() {
		registry.AddEvent("config_changed")
	}, tc.PanicMatches, ".*frozen.*")
	c.Check(func() {
		registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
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

func (s *scriptletSuite) TestAddEventRegistersObservableEvent(c *tc.C) {
	registry := &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed").
		SetMinVersion("1.0.0").
		SetMaxVersion("2.0.0")

	// The chained setters bound the declaration; it validates and is
	// available at the current feature version.
	registry.Validate()
	err := registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIsNil)

	// The event is unavailable at versions at or past its maximum.
	registry.SetFeatureVersion(semversion.MustParse("2.0.0"))
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

func (s *scriptletSuite) TestVersionSettersPanicOnInvalidVersion(c *tc.C) {
	registry := &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	event := registry.AddEvent("config_changed")

	c.Check(func() { event.SetMinVersion("not-a-version") },
		tc.PanicMatches, `invalid version "not-a-version"`)
	c.Check(func() { event.SetMaxVersion("not-a-version") },
		tc.PanicMatches, `invalid version "not-a-version"`)
}

func (s *scriptletSuite) TestAppPanicsWithoutFeatureVersion(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddAppMethod(builtin)

	c.Check(func() { registry.App() }, tc.PanicMatches,
		"internal error: missing FeatureVersion")
}

func (s *scriptletSuite) TestCheckObservedEventsWithoutFeatureVersion(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed").SetMinVersion("1.0.0")

	err := registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *scriptletSuite) TestRegistryRejectsDuplicateEventNames(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed")
	c.Check(func() { registry.AddEvent("config_changed") }, tc.PanicMatches,
		"internal error: event 'config_changed' added twice")
}

func (s *scriptletSuite) TestValidate(c *tc.C) {
	// A missing feature version fails validation.
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed").SetMinVersion("1.0.0")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: missing FeatureVersion")

	// Events missing their minimum version fail validation.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: event 'config_changed' missing MinVersion")

	// A maximum version before the minimum version fails validation.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed").
		SetMinVersion("1.0.0").
		SetMaxVersion("0.9.0")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: event 'config_changed' MaxVersion must be after MinVersion")

	// A maximum version equal to the minimum version is an empty range.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed").
		SetMinVersion("1.0.0").
		SetMaxVersion("1.0.0")
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: event 'config_changed' MaxVersion must be after MinVersion")

	// Methods are validated the same way as events.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddAppMethod(builtin)
	c.Check(func() { registry.Validate() }, tc.PanicMatches,
		"internal error: method 'builtin' missing MinVersion")

	// Valid declarations validate without panic.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed").SetMinVersion("1.0.0")
	registry.AddAppMethod(builtin).SetMinVersion("1.0.0")
	registry.Validate()
}

func (s *scriptletSuite) TestAppFiltersUnavailableMethods(c *tc.C) {
	// Methods are unavailable before their minimum version.
	registry := &EnvRegistry{}
	registry.SetFeatureVersion(semversion.MustParse("1.0.0"))
	registry.AddAppMethod(builtin).SetMinVersion("2.0.0")

	app := registry.App()
	c.Check(app.Methods, tc.HasLen, 0)

	// Methods are available from their minimum version.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(semversion.MustParse("2.0.0"))
	registry.AddAppMethod(builtin).SetMinVersion("2.0.0")

	app = registry.App()
	c.Check(app.Methods, tc.DeepEquals, []*starlark.Builtin{builtin})

	// Retired methods are unavailable from their exclusive maximum
	// version.
	registry = &EnvRegistry{}
	registry.SetFeatureVersion(semversion.MustParse("1.9.0"))
	registry.AddAppMethod(builtin).
		SetMinVersion("1.0.0").
		SetMaxVersion("2.0.0")

	app = registry.App()
	c.Check(app.Methods, tc.DeepEquals, []*starlark.Builtin{builtin})

	registry = &EnvRegistry{}
	registry.SetFeatureVersion(semversion.MustParse("2.0.0"))
	registry.AddAppMethod(builtin).
		SetMinVersion("1.0.0").
		SetMaxVersion("2.0.0")

	app = registry.App()
	c.Check(app.Methods, tc.HasLen, 0)
}

func (s *scriptletSuite) TestCheckObservedEvents(c *tc.C) {
	registry := &EnvRegistry{}
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	registry.AddEvent("config_changed").
		SetMinVersion("1.0.0").
		SetMaxVersion("2.0.0")
	registry.Validate()

	// No observed events is a subset of any declared set.
	err := registry.CheckObservedEvents(nil)
	c.Assert(err, tc.ErrorIsNil)

	// Observed events must be declared in the registry.
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIsNil)

	err = registry.CheckObservedEvents([]string{"non_existent_event"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)

	// The feature version must meet the event's minimum version.
	registry.SetFeatureVersion(semversion.MustParse("0.9.0"))
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches,
		`event "config_changed" not available before unitless 1\.0\.0 \(current version 0\.9\.0\)`)

	// Versions at or after the event's exclusive maximum version
	// no longer support it.
	registry.SetFeatureVersion(semversion.MustParse("2.1.0"))
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches,
		`event "config_changed" not available as of unitless 2\.0\.0 \(current version 2\.1\.0\)`)

	// The maximum version is exclusive: the version itself is
	// not supported.
	registry.SetFeatureVersion(semversion.MustParse("2.0.0"))
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)

	// Observed events are checked individually.
	registry.SetFeatureVersion(assumes.UnitlessFeatureVersion())
	err = registry.CheckObservedEvents([]string{
		"config_changed", "non_existent_event",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)
}

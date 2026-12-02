// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"

	"github.com/canonical/starlark/starlark"
	"github.com/juju/tc"

	coreerrors "github.com/juju/juju/core/errors"
)

func (s *scriptletSuite) TestRegisterEnv(c *tc.C) {
	registry := &EnvRegistry{}
	RegisterEnv(registry)

	var names []string
	for _, method := range registry.App().Methods {
		names = append(names, method.Name())
	}
	c.Check(names, tc.DeepEquals, []string{"set_status"})
}

func (s *scriptletSuite) TestRegistryFreezesAfterApp(c *tc.C) {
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

var builtin = starlark.NewBuiltinWithSafety("builtin", starlark.NotSafe, func(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	return starlark.None, nil
})

var sameNameBuiltin = starlark.NewBuiltinWithSafety("builtin", starlark.NotSafe, func(_ *starlark.Thread, _ *starlark.Builtin, _ starlark.Tuple, _ []starlark.Tuple) (starlark.Value, error) {
	return starlark.None, nil
})

func (s *scriptletSuite) TestAddEventRegistersObservableEvent(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed")

	// Registered events pass the observed-events check.
	err := registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *scriptletSuite) TestRegistryRejectsDuplicateEventNames(c *tc.C) {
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
}

func (s *scriptletSuite) TestCheckObservedEventsAcceptsDeclaredEvents(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed")

	// No observed events is a subset of any declared set.
	err := registry.CheckObservedEvents(nil)
	c.Assert(err, tc.ErrorIsNil)

	// Observed events must be declared in the registry.
	err = registry.CheckObservedEvents([]string{"config_changed"})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *scriptletSuite) TestCheckObservedEventsRejectsUndeclaredEvents(c *tc.C) {
	registry := &EnvRegistry{}
	registry.AddEvent("config_changed")

	// Undeclared events are not supported.
	err := registry.CheckObservedEvents([]string{"non_existent_event"})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)

	// Observed events are checked individually.
	err = registry.CheckObservedEvents([]string{
		"config_changed", "non_existent_event",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `event "non_existent_event" not supported`)
}

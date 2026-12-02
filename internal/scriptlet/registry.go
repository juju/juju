// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"
	"sync/atomic"

	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
)

// RegisterEnv registers the common scriptlet environment features.
func RegisterEnv(env *EnvRegistry) {
	env.AddAppMethod(setStatusBuiltin)
}

// EnvRegistry holds declarations which define the scriptlet environment.
// It is frozen by its first App call.
type EnvRegistry struct {
	frozen          atomic.Bool
	jujuMethods     []*starlark.Builtin
	jujuMethodNames map[string]struct{}
	events          map[string]struct{}
}

// AddAppMethod registers the given app method. It is not thread-safe and
// cannot be called on a frozen registry.
func (er *EnvRegistry) AddAppMethod(method *starlark.Builtin) {
	if er.frozen.Load() {
		panic("internal error: environment frozen")
	}

	if er.jujuMethodNames == nil {
		er.jujuMethodNames = make(map[string]struct{})
	}

	name := method.Name()
	if _, ok := er.jujuMethodNames[name]; ok {
		panic(fmt.Sprintf("internal error: method '%s' added twice", name))
	}
	er.jujuMethodNames[name] = struct{}{}
	er.jujuMethods = append(er.jujuMethods, method)
}

// AddEvent registers an event that scriptlets may observe. It is not
// thread-safe and cannot be called on a frozen registry.
func (er *EnvRegistry) AddEvent(name string) {
	if er.frozen.Load() {
		panic("internal error: environment frozen")
	}

	if _, ok := er.events[name]; ok {
		panic(fmt.Sprintf("internal error: event '%s' added twice", name))
	}

	if er.events == nil {
		er.events = make(map[string]struct{})
	}
	er.events[name] = struct{}{}
}

// CheckObservedEvents checks that the observed events are all
// declared in the registry. An undeclared event is NotSupported.
func (er *EnvRegistry) CheckObservedEvents(observedEvents []string) error {
	for _, event := range observedEvents {
		if _, ok := er.events[event]; !ok {
			return errors.Errorf("event %q not supported", event).Add(coreerrors.NotSupported)
		}
	}
	return nil
}

// App constructs an app object and freezes this registry.
func (er *EnvRegistry) App() *starform.AppObject {
	er.frozen.Store(true)

	return &starform.AppObject{
		Name:    "juju",
		Methods: er.jujuMethods,
	}
}

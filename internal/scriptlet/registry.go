// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/internal/errors"
)

// RegisterEnv registers the common scriptlet environment features.
func RegisterEnv(env *EnvRegistry) {
	env.AddAppMethod(appBuiltin)
	env.AddAppMethod(setStatusBuiltin)
	env.AddIntentCollector[ApplicationInfo]()
	env.AddIntentCollector[StatusCollector]()
}

// EnvRegistry holds declarations which define the scriptlet environment.
// It is frozen by its first App or IntentCollectors call.
type EnvRegistry struct {
	frozen               atomic.Bool
	jujuMethods          []*starlark.Builtin
	jujuMethodNames      map[string]struct{}
	intentCollectorFuncs map[reflect.Type]func() any
	events               map[string]*eventRegistration
}

// eventRegistration is an event declaration returned by AddEvent; its
// version bounds are set with SetMinVersion and SetMaxVersion.
type eventRegistration struct {
	name       string
	minVersion semversion.Number
	hasMax     bool
	maxVersion semversion.Number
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

// AddIntentCollector registers the T collector, instantiated fresh (as
// *T) for each IntentCollectors call. It cannot be called on a frozen
// registry. Consumers retrieve the instance with Get[T].
func (er *EnvRegistry) AddIntentCollector[T any]() {
	if er.frozen.Load() {
		panic("internal error: environment frozen")
	}

	if er.intentCollectorFuncs == nil {
		er.intentCollectorFuncs = make(map[reflect.Type]func() any)
	}
	typ := reflect.TypeFor[*T]()
	if _, ok := er.intentCollectorFuncs[typ]; ok {
		panic(fmt.Sprintf("internal error: intent collector %v already registered", typ))
	}
	er.intentCollectorFuncs[typ] = func() any {
		return new(T)
	}
}

// AddEvent registers an event and returns its registration. It is
// not thread-safe and cannot be called on a frozen registry.
func (er *EnvRegistry) AddEvent(name string) *eventRegistration {
	if er.frozen.Load() {
		panic("internal error: environment frozen")
	}

	if _, ok := er.events[name]; ok {
		panic(fmt.Sprintf("internal error: event '%s' added twice", name))
	}

	event := &eventRegistration{name: name}
	if er.events == nil {
		er.events = make(map[string]*eventRegistration)
	}
	er.events[name] = event
	return event
}

// SetMinVersion sets the minimum Juju version supporting the event;
// it panics if the version string is invalid.
func (e *eventRegistration) SetMinVersion(version string) *eventRegistration {
	e.minVersion = semversion.MustParse(version)
	return e
}

// SetMaxVersion sets the maximum Juju version supporting the event;
// it panics if the version string is invalid.
func (e *eventRegistration) SetMaxVersion(version string) *eventRegistration {
	e.maxVersion = semversion.MustParse(version)
	e.hasMax = true
	return e
}

// Validate checks the registry's event declarations, panicking if any
// event is missing its minimum version or has inconsistent bounds.
func (er *EnvRegistry) Validate() {
	for name, event := range er.events {
		if event.minVersion.IsZero() {
			panic(fmt.Sprintf("internal error: event '%s' missing MinVersion", name))
		}
		if event.hasMax && event.maxVersion.Compare(event.minVersion) < 0 {
			panic(fmt.Sprintf("internal error: event '%s' MaxVersion before MinVersion", name))
		}
	}
}

// CheckObservedEvents checks that the observed event names are
// declared in the registry, within the supported version bounds.
// An event is NotSupported if it is undeclared, or if the given Juju
// version falls outside its bounds.
func (er *EnvRegistry) CheckObservedEvents(events []string, version semversion.Number) error {
	// A pre-release Juju version supports everything its eventual
	// release supports; drop the tag and build before comparing.
	current := version
	current.Tag = ""
	current.Build = 0

	for _, name := range events {
		event, ok := er.events[name]
		if !ok {
			return errors.Errorf("event %q not supported", name).Add(coreerrors.NotSupported)
		}
		if event.minVersion.Compare(current) > 0 {
			return errors.Errorf("event %q not supported before Juju %s, got %s",
				name, event.minVersion, current).Add(coreerrors.NotSupported)
		}
		if event.hasMax && event.maxVersion.Compare(current) < 0 {
			return errors.Errorf("event %q no longer supported as of Juju %s, got %s",
				name, event.maxVersion, current).Add(coreerrors.NotSupported)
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

// IntentCollectors returns fresh collectors, freezing this registry.
func (er *EnvRegistry) IntentCollectors() *IntentCollectors {
	er.frozen.Store(true)

	collectorByType := make(map[reflect.Type]any, len(er.intentCollectorFuncs))
	for typ, intentCollectorFunc := range er.intentCollectorFuncs {
		collectorByType[typ] = intentCollectorFunc()
	}
	return &IntentCollectors{collectorByType: collectorByType}
}

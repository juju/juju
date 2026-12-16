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
	env.AddAppMethod(appBuiltin).SetMinVersion("1.0.0")
	env.AddAppMethod(configBuiltin).SetMinVersion("1.0.0")
	env.AddAppMethod(setStatusBuiltin).SetMinVersion("1.0.0")
	env.AddIntentCollector[ApplicationInfo]()
	env.AddIntentCollector[ApplicationConfig]()
	env.AddIntentCollector[StatusCollector]()
}

// EnvRegistry holds declarations which define the scriptlet environment.
// It is frozen by its first App or IntentCollectors call.
type EnvRegistry struct {
	frozen               atomic.Bool
	featureVersion       semversion.Number
	jujuMethods          []*methodRegistration
	jujuMethodNames      map[string]struct{}
	events               map[string]*eventRegistration
	intentCollectorFuncs map[reflect.Type]func() any
}

// versionBounds are the unitless feature versions between
// which a declaration is available.
type versionBounds struct {
	minVersion semversion.Number
	hasMax     bool
	maxVersion semversion.Number
}

// methodRegistration is a builtin declaration returned by AddAppMethod;
// its version bounds are set with SetMinVersion and SetMaxVersion.
type methodRegistration struct {
	name   string
	method *starlark.Builtin
	versionBounds
}

// eventRegistration is an event declaration returned by AddEvent; its
// version bounds are set with SetMinVersion and SetMaxVersion.
type eventRegistration struct {
	name string
	versionBounds
}

// SetMinVersion sets the minimum unitless feature version at which
// the declaration is available (inclusive); it panics on invalid input.
func (b *versionBounds) SetMinVersion(version string) *versionBounds {
	b.minVersion = semversion.MustParse(version)
	return b
}

// SetMaxVersion sets the maximum unitless feature version at which
// the declaration is available (exclusive); it panics on invalid input.
func (b *versionBounds) SetMaxVersion(version string) *versionBounds {
	b.maxVersion = semversion.MustParse(version)
	b.hasMax = true
	return b
}

// available returns whether the declaration is available at the given
// unitless feature version.
func (b versionBounds) available(version semversion.Number) bool {
	if b.minVersion.Compare(version) > 0 {
		return false
	}
	return !b.hasMax || b.maxVersion.Compare(version) > 0
}

func (b versionBounds) validate(kind, name string) {
	if b.minVersion.IsZero() {
		panic(fmt.Sprintf("internal error: %s '%s' missing MinVersion", kind, name))
	}
	if b.hasMax && b.maxVersion.Compare(b.minVersion) <= 0 {
		panic(fmt.Sprintf("internal error: %s '%s' MaxVersion must be after MinVersion", kind, name))
	}
}

// AddAppMethod registers the given builtin and returns its registration.
// It is not thread-safe and cannot be called on a frozen registry.
func (er *EnvRegistry) AddAppMethod(method *starlark.Builtin) *methodRegistration {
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

	registration := &methodRegistration{name: name, method: method}
	er.jujuMethods = append(er.jujuMethods, registration)
	return registration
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

// AddEvent registers an event that scriptlets may observe and returns
// its registration. It is not thread-safe and panics once frozen.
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

// SetFeatureVersion sets the unitless feature version the registry's
// declarations are gated on. It panics on a frozen registry.
func (er *EnvRegistry) SetFeatureVersion(version semversion.Number) {
	if er.frozen.Load() {
		panic("internal error: environment frozen")
	}
	er.featureVersion = version
}

// Validate panics if the feature version is unset or any declaration
// is missing a minimum version or has inconsistent bounds.
func (er *EnvRegistry) Validate() {
	if er.featureVersion.IsZero() {
		panic("internal error: missing FeatureVersion")
	}
	for name, event := range er.events {
		event.validate("event", name)
	}
	for _, method := range er.jujuMethods {
		method.validate("method", method.name)
	}
}

// CheckObservedEvents checks that the observed events are all declared
// in the registry and available at the feature version.
func (er *EnvRegistry) CheckObservedEvents(events []string) error {
	if er.featureVersion.IsZero() {
		return errors.New("registry feature version not set").Add(coreerrors.NotValid)
	}
	for _, name := range events {
		event, ok := er.events[name]
		if !ok {
			return errors.Errorf("event %q not supported", name).Add(coreerrors.NotSupported)
		}
		if event.available(er.featureVersion) {
			continue
		}
		if event.minVersion.Compare(er.featureVersion) > 0 {
			return errors.Errorf("event %q not available before unitless %s (current version %s)",
				name, event.minVersion, er.featureVersion).Add(coreerrors.NotSupported)
		}
		return errors.Errorf("event %q not available as of unitless %s (current version %s)",
			name, event.maxVersion, er.featureVersion).Add(coreerrors.NotSupported)
	}
	return nil
}

// App constructs an app object exposing the builtins available at the
// feature version, and freezes this registry.
func (er *EnvRegistry) App() *starform.AppObject {
	if er.featureVersion.IsZero() {
		panic("internal error: missing FeatureVersion")
	}
	er.frozen.Store(true)

	methods := make([]*starlark.Builtin, 0, len(er.jujuMethods))
	for _, registration := range er.jujuMethods {
		if registration.available(er.featureVersion) {
			methods = append(methods, registration.method)
		}
	}
	return &starform.AppObject{
		Name:    "juju",
		Methods: methods,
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

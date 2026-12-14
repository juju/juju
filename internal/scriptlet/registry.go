// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"
	"reflect"
	"sync/atomic"

	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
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

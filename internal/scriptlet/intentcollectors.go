// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"
	"reflect"

	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
)

// IntentCollectors holds the intent collectors for one event.
type IntentCollectors struct {
	collectorByType map[reflect.Type]any
}

// Get returns the collector registered for T. It panics if none
// is registered.
func (ic *IntentCollectors) Get[T any]() *T {
	typ := reflect.TypeFor[*T]()
	ret, ok := ic.collectorByType[typ]
	if !ok {
		panic(fmt.Sprintf("internal error: intent collector %v not registered", typ))
	}
	return ret.(*T)
}

// intentCollectorForThread returns the T collector of the given thread's
// event state, or starform.ErrUnavailable without an observed event.
func intentCollectorForThread[T any](thread *starlark.Thread) (*T, error) {
	event := starform.Event(thread)
	collectors, ok := event.State.(*IntentCollectors)
	if !ok || collectors == nil {
		return nil, starform.ErrUnavailable
	}
	return collectors.Get[T](), nil
}

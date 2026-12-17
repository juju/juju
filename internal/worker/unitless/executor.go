// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"context"
	"reflect"
	"sort"
	"time"

	"github.com/canonical/sqlair"
	"github.com/canonical/starform/starform"
	"github.com/canonical/starlark/starlark"
	"github.com/juju/collections/transform"

	coreerrors "github.com/juju/juju/core/errors"
	domainunitless "github.com/juju/juju/domain/unitless"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/scriptlet"
)

const requiredSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

// ExecutorConfig is passed to an ExecutorFactory.
type ExecutorConfig struct {
	// Scriptlet is the scriptlet to be staged and executed.
	Scriptlet domainunitless.ScriptletApplication

	// MaxAllocs limits the allocations that can be made
	// during a single scriptlet function execution.
	MaxAllocs int64

	// MaxSteps limits the execution steps that can be made
	// during a single scriptlet function execution.
	MaxSteps int64

	// MaxDuration limits the wall-clock time that can elapse during
	// a single scriptlet function execution.
	MaxDuration time.Duration

	// Logger logs scriptlet output.
	Logger starform.Logger
}

func (cfg ExecutorConfig) Validate() error {
	if err := cfg.Scriptlet.Validate(); err != nil {
		return errors.Capture(err)
	}
	if cfg.MaxAllocs < 0 {
		return errors.New("negative MaxAllocs not valid").Add(coreerrors.NotValid)
	}
	if cfg.MaxSteps < 0 {
		return errors.New("negative MaxSteps not valid").Add(coreerrors.NotValid)
	}
	if cfg.MaxDuration <= 0 {
		return errors.New("non-positive MaxDuration not valid").Add(coreerrors.NotValid)
	}
	if cfg.Logger == nil {
		return errors.New("nil Logger not valid").Add(coreerrors.NotValid)
	}
	return nil
}

// Executor handles events and returns the collected intents.
type Executor interface {
	// Handle dispatches an event to its observers and returns the fresh
	// intent collectors, resolving the application info lazily via resolve.
	Handle(
		ctx context.Context, event domainunitless.Event,
		tx *sqlair.TX, resolve scriptlet.ApplicationInfoResolver,
	) (*scriptlet.IntentCollectors, error)
}

// ExecutorFactory creates an executor for a loaded application scriptlet.
type ExecutorFactory func(context.Context, ExecutorConfig) (Executor, error)

// NewStarformExecutor creates an executor backed by a Starform ScriptSet.
func NewStarformExecutor(ctx context.Context, cfg ExecutorConfig) (Executor, error) {
	if err := cfg.Validate(); err != nil {
		return nil, errors.Capture(err)
	}

	registry := globalEnv()
	scriptSet, err := starform.NewScriptSet(&starform.ScriptSetOptions{
		App:            registry.App(),
		Logger:         cfg.Logger,
		RequiredSafety: requiredSafety,
		MaxAllocs:      cfg.MaxAllocs,
		MaxSteps:       cfg.MaxSteps,
	})
	if err != nil {
		return nil, errors.Errorf("creating Starform script set: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, cfg.MaxDuration)
	defer cancel()

	if err := scriptSet.LoadSources(ctx, transform.Slice(cfg.Scriptlet.Sources, func(s domainunitless.ScriptSource) starform.ScriptSource {
		return s
	})); err != nil {
		return nil, errors.Errorf("loading Starform script sources: %w", err)
	}

	// Events observed by the scriptlet must be declared in the registry.
	if err := registry.CheckObservedEvents(scriptSet.ObservedEventNames()); err != nil {
		return nil, errors.Errorf("validating observed events: %w", err)
	}

	ret := &starformExecutor{
		scriptSet:   scriptSet,
		maxDuration: cfg.MaxDuration,
	}
	return ret, nil
}

type starformExecutor struct {
	scriptSet   *starform.ScriptSet
	maxDuration time.Duration
}

// Handle dispatches an event to its observers and returns the fresh
// intent collectors, resolving the application info lazily via resolve.
func (e *starformExecutor) Handle(
	ctx context.Context, event domainunitless.Event,
	tx *sqlair.TX, resolve scriptlet.ApplicationInfoResolver,
) (*scriptlet.IntentCollectors, error) {
	ctx, cancel := context.WithTimeout(ctx, e.maxDuration)
	defer cancel()

	attrs, err := attrsToStarlark(event.Attrs)
	if err != nil {
		return nil, errors.Errorf("serialising event attrs: %w", err)
	}
	registry := globalEnv()
	collectors := registry.IntentCollectors()
	state := &scriptlet.EventState{Txn: tx, Collectors: collectors}
	collectors.Get[scriptlet.ApplicationInfoCollector]().Resolve = resolve
	// The resolver is bound to the caller's transaction, so clear
	// it before the collectors escape Handle.
	defer func() {
		collectors.Get[scriptlet.ApplicationInfoCollector]().Resolve = nil
	}()
	eo := starform.EventObject{
		Name:  event.Name.String(),
		Attrs: attrs,
		State: state,
	}

	if err := e.scriptSet.Handle(ctx, &eo); err != nil {
		// Rephrase deadline-exceeded errors as Starlark execution errors.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.Errorf("handling event %q: too much time taken: %w", event.Name, err)
		}
		return nil, errors.Errorf("handling event %q: %w", event.Name, err)
	}
	return collectors, nil
}

func attrsToStarlark(attrs map[string]any) (starlark.StringDict, error) {
	result := make(starlark.StringDict, len(attrs))
	keys := make([]string, 0, len(attrs))
	for key := range attrs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value, err := valueToStarlark(attrs[key])
		if err != nil {
			return nil, errors.Errorf("attr %q: %w", key, err)
		}
		result[key] = value
	}
	return result, nil
}

func valueToStarlark(value any) (starlark.Value, error) {
	switch v := value.(type) {
	case nil:
		return starlark.None, nil
	case starlark.Value:
		return v, nil
	case string:
		return starlark.String(v), nil
	case bool:
		return starlark.Bool(v), nil
	case int:
		return starlark.MakeInt(v), nil
	case int64:
		return starlark.MakeInt64(v), nil
	case float64:
		return starlark.Float(v), nil
	default:
		reflected := reflect.ValueOf(value)
		switch reflected.Kind() {
		case reflect.Map:
			return mapToStarlark(reflected)
		case reflect.Slice:
			return sliceToStarlark(reflected)
		}
		return nil, errors.Errorf("unsupported value type %T", value).Add(coreerrors.NotValid)
	}
}

// mapToStarlark converts a valid map to a starlark.Dict.
// A valid map at this point means string keys.
func mapToStarlark(value reflect.Value) (starlark.Value, error) {
	if value.Type().Key().Kind() != reflect.String {
		return nil, errors.Errorf("unsupported map key type %s", value.Type().Key()).Add(coreerrors.NotValid)
	}

	dict := starlark.NewDict(value.Len())
	keys := value.MapKeys()
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].String() < keys[j].String()
	})
	for _, key := range keys {
		item, err := valueToStarlark(value.MapIndex(key).Interface())
		if err != nil {
			return nil, errors.Errorf("%q: %w", key.String(), err)
		}
		if err := dict.SetKey(starlark.String(key.String()), item); err != nil {
			return nil, err
		}
	}
	return dict, nil
}

func sliceToStarlark(value reflect.Value) (starlark.Value, error) {
	result := make([]starlark.Value, value.Len())
	for i := 0; i < value.Len(); i++ {
		item, err := valueToStarlark(value.Index(i).Interface())
		if err != nil {
			return nil, errors.Errorf("[%d]: %w", i, err)
		}
		result[i] = item
	}
	return starlark.NewList(result), nil
}

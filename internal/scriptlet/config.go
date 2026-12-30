// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"maps"
	"slices"

	"github.com/canonical/starlark/starlark"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
)

// ApplicationConfig holds the application's charm config values, decoded
// per the charm schema. It is exposed to scriptlets by juju.config.
type ApplicationConfig map[string]any

const configSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

var configBuiltin = starlark.NewBuiltinWithSafety("config", configSafety, appConfig)

func appConfig(
	thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs); err != nil {
		return nil, err
	}

	config, err := intentCollectorForThread[ApplicationConfig](thread)
	if err != nil {
		return nil, errors.Errorf("getting ApplicationConfig from thread: %w", err)
	}

	dict, err := configDict(thread, *config)
	if err != nil {
		return nil, errors.Errorf("building config dict: %w", err)
	}
	return dict, nil
}

func configDict(thread *starlark.Thread, config ApplicationConfig) (*starlark.Dict, error) {
	dict, err := starlark.SafeNewDict(thread, len(config))
	if err != nil {
		return nil, errors.Errorf("creating config dict: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(config)) {
		keyString := starlark.String(key)
		if err := thread.AddAllocs(starlark.SafeAdd(starlark.StringTypeOverhead, starlark.SafeInt(len(key)))); err != nil {
			return nil, errors.Errorf("allocating key %q: %w", key, err)
		}

		var value starlark.Value
		switch v := config[key].(type) {
		case nil:
			value = starlark.None
		case bool:
			if err := thread.AddAllocs(starlark.EstimateSize(starlark.Bool(v))); err != nil {
				return nil, errors.Errorf("allocating value for key %q: %w", key, err)
			}
			value = starlark.Bool(v)
		case int:
			if err := thread.AddAllocs(starlark.EstimateSize(starlark.MakeInt(v))); err != nil {
				return nil, errors.Errorf("allocating value for key %q: %w", key, err)
			}
			value = starlark.MakeInt(v)
		case int64:
			if err := thread.AddAllocs(starlark.EstimateSize(starlark.MakeInt64(v))); err != nil {
				return nil, errors.Errorf("allocating value for key %q: %w", key, err)
			}
			value = starlark.MakeInt64(v)
		case float64:
			if err := thread.AddAllocs(starlark.EstimateSize(starlark.Float(v))); err != nil {
				return nil, errors.Errorf("allocating value for key %q: %w", key, err)
			}
			value = starlark.Float(v)
		case string:
			if err := thread.AddAllocs(starlark.SafeAdd(starlark.StringTypeOverhead, starlark.SafeInt(len(v)))); err != nil {
				return nil, errors.Errorf("allocating value for key %q: %w", key, err)
			}
			value = starlark.String(v)
		default:
			return nil, errors.Errorf(
				"unsupported value type %T for key %q", config[key], key,
			).Add(coreerrors.NotValid)
		}
		if err := dict.SafeSetKey(thread, keyString, value); err != nil {
			return nil, errors.Errorf("setting key %q: %w", key, err)
		}
	}
	return dict, nil
}

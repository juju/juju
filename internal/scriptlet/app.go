// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"github.com/canonical/starlark/starlark"

	"github.com/juju/juju/internal/errors"
)

const appSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

var appBuiltin = starlark.NewBuiltinWithSafety("app", appSafety, appInfo)

// appInfo implements the juju.app builtin, returning a dict of the
// application's name, charm revision and channel.
func appInfo(
	thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs); err != nil {
		return nil, err
	}

	state, err := eventStateForThread(thread)
	if err != nil {
		return nil, errors.Errorf("getting EventState from thread: %w", err)
	}

	appInfo := state.ApplicationInfo
	dict := starlark.NewDict(3)
	if err := dict.SetKey(starlark.String("name"), starlark.String(appInfo.Name)); err != nil {
		return nil, errors.Errorf("setting name: %w", err)
	}

	var revision starlark.Value = starlark.None
	if appInfo.RevisionPresent {
		revision = starlark.MakeInt(appInfo.Revision)
	}
	if err := dict.SetKey(starlark.String("revision"), revision); err != nil {
		return nil, errors.Errorf("setting revision: %w", err)
	}

	var channel starlark.Value = starlark.None
	if appInfo.Channel != "" {
		channel = starlark.String(appInfo.Channel)
	}
	if err := dict.SetKey(starlark.String("channel"), channel); err != nil {
		return nil, errors.Errorf("setting channel: %w", err)
	}

	if err := thread.AddAllocs(starlark.EstimateSize(dict)); err != nil {
		return nil, errors.Errorf("adding allocations for app result: %w", err)
	}
	return dict, nil
}

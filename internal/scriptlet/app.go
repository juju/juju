// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"github.com/canonical/starlark/starlark"

	"github.com/juju/juju/internal/errors"
)

const appSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

var appBuiltin = starlark.NewBuiltinWithSafety("app", appSafety, appInfo)

// appInfo implements the juju.app builtin. It returns a dict describing
// the deployed application: its name, charm revision and followed
// channel.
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

	info := state.Application
	dict := starlark.NewDict(3)
	if err := setAppValue(dict, "name", starlark.String(info.Name)); err != nil {
		return nil, errors.Capture(err)
	}

	var revision starlark.Value = starlark.None
	if info.RevisionPresent {
		revision = starlark.MakeInt(info.Revision)
	}
	if err := setAppValue(dict, "revision", revision); err != nil {
		return nil, errors.Capture(err)
	}

	var channel starlark.Value = starlark.None
	if info.Channel != "" {
		channel = starlark.String(info.Channel)
	}
	if err := setAppValue(dict, "channel", channel); err != nil {
		return nil, errors.Capture(err)
	}

	if err := thread.AddAllocs(starlark.EstimateSize(dict)); err != nil {
		return nil, errors.Errorf("adding allocations for app result: %w", err)
	}
	return dict, nil
}

// setAppValue sets a key of the juju.app result dict.
func setAppValue(dict *starlark.Dict, key string, value starlark.Value) error {
	if err := dict.SetKey(starlark.String(key), value); err != nil {
		return errors.Errorf("setting %q: %w", key, err)
	}
	return nil
}

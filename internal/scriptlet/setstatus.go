// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"slices"
	"strings"

	"github.com/canonical/starlark/starlark"
	"github.com/juju/collections/transform"

	corestatus "github.com/juju/juju/core/status"
	"github.com/juju/juju/internal/errors"
)

// IntentSetStatus indicates an application status update.
const IntentSetStatus IntentType = "set-status"

const setStatusSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

// allowedStatusKinds is the set of workload status kinds a scriptlet may
// set. The kinds accepted by corestatus.ValidWorkloadStatus that are not
// included here ("unknown", "terminated") are reserved for Juju itself.
var allowedStatusKinds = []corestatus.Status{
	corestatus.Active,
	corestatus.Blocked,
	corestatus.Maintenance,
	corestatus.Waiting,
}

// allowedStatusKindNames is the comma-separated list of
// allowedStatusKinds names, for use in error messages.
var allowedStatusKindNames = strings.Join(transform.Slice(allowedStatusKinds, corestatus.Status.String), ", ")

var setStatusBuiltin = starlark.NewBuiltinWithSafety("set_status", setStatusSafety, setStatus)

func setStatus(
	thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var message string
	kind := corestatus.Active.String()
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "message", &message, "kind?", &kind); err != nil {
		return nil, err
	}
	if !slices.Contains(allowedStatusKinds, corestatus.Status(kind)) {
		return nil, errors.Errorf(
			"invalid status kind %q: expected one of %s",
			kind, allowedStatusKindNames)
	}

	collector, err := intentCollectorForThread(thread)
	if err != nil {
		return nil, errors.Errorf("getting IntentCollector from thread: %w", err)
	}
	intentArgs := map[string]any{
		"status":  kind,
		"message": message,
	}
	if err := thread.AddAllocs(starlark.EstimateSize(intentArgs)); err != nil {
		return nil, errors.Errorf("adding allocations for set-status arguments: %w", err)
	}
	err = collector.append(thread, Intent{
		Type: IntentSetStatus,
		Args: intentArgs,
	})
	if err != nil {
		return nil, errors.Errorf("appending set-status intent: %w", err)
	}
	return starlark.None, nil
}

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

// StatusCollector retains the last status set during an event.
type StatusCollector struct {
	// Indicates whether any call to setStatus has been made.
	Set     bool
	Status  corestatus.Status
	Message string
}

func setStatus(
	thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	var message string
	rawKind := corestatus.Active.String()
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs, "message", &message, "kind?", &rawKind); err != nil {
		return nil, err
	}
	kind := corestatus.Status(rawKind)
	if !slices.Contains(allowedStatusKinds, kind) {
		return nil, errors.Errorf(
			"invalid status kind %q: expected one of %s",
			kind, allowedStatusKindNames)
	}

	statusCollector, err := intentCollectorForThread[StatusCollector](thread)
	if err != nil {
		return nil, errors.Errorf("getting status collector from thread: %w", err)
	}
	statusCollector.Set = true
	statusCollector.Status = kind
	statusCollector.Message = message
	return starlark.None, nil
}

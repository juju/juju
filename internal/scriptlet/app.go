// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package scriptlet

import (
	"fmt"

	"github.com/canonical/starlark/starlark"

	"github.com/juju/juju/internal/errors"
)

const appSafety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe

var appBuiltin = starlark.NewBuiltinWithSafety("app", appSafety, appInfo)

func appInfo(
	thread *starlark.Thread, fn *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple,
) (starlark.Value, error) {
	if err := starlark.UnpackArgs(fn.Name(), args, kwargs); err != nil {
		return nil, err
	}

	appInfo, err := intentCollectorForThread[ApplicationInfo](thread)
	if err != nil {
		return nil, errors.Errorf("getting ApplicationInfo from thread: %w", err)
	}
	result := appInfo.Value()
	if err := thread.AddAllocs(starlark.EstimateSize(result)); err != nil {
		return nil, errors.Errorf("adding allocations for app result: %w", err)
	}
	return result, nil
}

// ApplicationInfoValue is the Starlark value returned by juju.app,
// exposing the application's name, charm revision and followed channel.
type ApplicationInfoValue struct {
	name      starlark.String
	revision  starlark.Value
	channel   starlark.Value
	attrNames []string
}

var _ starlark.Value = (*ApplicationInfoValue)(nil)
var _ starlark.SafeStringer = (*ApplicationInfoValue)(nil)
var _ starlark.HasSafeAttrs = (*ApplicationInfoValue)(nil)

// Value returns the Starlark value exposing the application.
func (app ApplicationInfo) Value() *ApplicationInfoValue {
	var revision starlark.Value = starlark.None
	if app.Revision != nil {
		revision = starlark.MakeInt(*app.Revision)
	}
	var channel starlark.Value = starlark.None
	if app.Channel != "" {
		channel = starlark.String(app.Channel)
	}
	return &ApplicationInfoValue{
		name:      starlark.String(app.Name),
		revision:  revision,
		channel:   channel,
		attrNames: []string{"channel", "name", "revision"},
	}
}

// String returns the string representation of the value.
func (info *ApplicationInfoValue) String() string {
	return fmt.Sprintf("<application %s>", string(info.name))
}

// Type returns the Starlark-side type name of the value.
func (info *ApplicationInfoValue) Type() string { return "ApplicationInfo" }

// Freeze prevents further modification of the value.
func (info *ApplicationInfoValue) Freeze() {}

// Truth reports that the value is truthy.
func (info *ApplicationInfoValue) Truth() starlark.Bool { return true }

// Hash returns a hash of the value, used only by dictionaries.
func (info *ApplicationInfoValue) Hash() (uint32, error) {
	return 0, fmt.Errorf("unhashable type: %s", info.Type())
}

// SafeString safely writes the string representation to the given
// builder.
func (info *ApplicationInfoValue) SafeString(thread *starlark.Thread, sb starlark.StringBuilder) error {
	const safety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe
	if err := starlark.CheckSafety(thread, safety); err != nil {
		return err
	}
	_, err := sb.WriteString(info.String())
	return err
}

// AttrNames returns the value's attribute names; callers must not
// modify the result.
func (info *ApplicationInfoValue) AttrNames() []string {
	return info.attrNames
}

// Attr returns the value of the attribute read by a dot expression.
func (info *ApplicationInfoValue) Attr(name string) (starlark.Value, error) {
	return info.SafeAttr(nil, name)
}

// SafeAttr returns the attribute read by a dot expression.
func (info *ApplicationInfoValue) SafeAttr(thread *starlark.Thread, name string) (starlark.Value, error) {
	if thread != nil {
		const safety = starlark.MemSafe | starlark.CPUSafe | starlark.TimeSafe | starlark.IOSafe
		if err := starlark.CheckSafety(thread, safety); err != nil {
			return nil, err
		}
	}
	switch name {
	case "name":
		return info.name, nil
	case "revision":
		return info.revision, nil
	case "channel":
		return info.channel, nil
	}
	return nil, starlark.ErrNoAttr
}

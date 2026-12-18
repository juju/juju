// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"sync"

	"github.com/juju/juju/core/assumes"
	"github.com/juju/juju/internal/scriptlet"
)

var globalEnv = sync.OnceValue(func() *scriptlet.EnvRegistry {
	env := &scriptlet.EnvRegistry{}
	scriptlet.RegisterEnv(env)

	// The environment gates its declarations on the unitless
	// feature version.
	env.SetFeatureVersion(assumes.UnitlessFeatureVersion())

	// Events are declared here by the packages that emit them.
	env.AddEvent("config_changed").SetMinVersion("1.0.0")
	env.AddEvent("update_status").SetMinVersion("1.0.0")
	env.AddEvent("relation_created").SetMinVersion("1.0.0")
	env.AddEvent("relation_joined").SetMinVersion("1.0.0")
	env.AddEvent("relation_changed").SetMinVersion("1.0.0")
	env.AddEvent("relation_departed").SetMinVersion("1.0.0")
	env.AddEvent("relation_broken").SetMinVersion("1.0.0")
	env.Validate()
	return env
})

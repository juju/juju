// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package unitless

import (
	"sync"

	domainunitless "github.com/juju/juju/domain/unitless"
	"github.com/juju/juju/internal/scriptlet"
)

var globalEnv = sync.OnceValue(func() *scriptlet.EnvRegistry {
	env := &scriptlet.EnvRegistry{}
	scriptlet.RegisterEnv(env)

	// Events are declared here by the packages that emit them.
	env.AddEvent(domainunitless.EventConfigChanged.String()).
		SetMinVersion("4.2.0")
	env.AddEvent("update_status").SetMinVersion("4.2.0")
	env.Validate()
	return env
})

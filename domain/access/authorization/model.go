// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package authorization

import (
	_ "embed"
)

// StoreID is the ID of Juju's bootstrapped OpenFGA store.
const StoreID = "01J00000000000000000000000"

// ModelV1ID is the ID of the first Juju authorisation model.
const ModelV1ID = "01J00000000000000000000001"

// ModelDSL is the DSL source of the current Juju authorisation model.
//
//go:embed model.fga
var ModelDSL string

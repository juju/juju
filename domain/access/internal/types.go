// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package internal

import (
	"time"

	"github.com/juju/juju/core/user"
)

// ModelLastLogin holds a user's login time for a model for batch persistence.
type ModelLastLogin struct {
	ModelUUID string
	UserName  string
	// Time is supplied by the service in UTC with second precision.
	Time time.Time
}

// ModelLastLoginResult identifies the outcome of a model login update.
type ModelLastLoginResult struct {
	ModelUUID string
	UserName  string
	// Dropped is set in results for unavailable users or models.
	Dropped bool
}

// ExternalUserImport holds the data needed to recreate an external user during
// model migration import. Permission granting is handled separately by the
// migration operation.
type ExternalUserImport struct {
	Name        user.Name
	DisplayName string
	DateCreated time.Time
}

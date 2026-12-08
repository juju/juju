// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/internal/errors"
	internaluuid "github.com/juju/juju/internal/uuid"
)

// UUID is the unique identifier of a generation.
type UUID string

// NewUUID returns a new generation UUID.
func NewUUID() (UUID, error) {
	id, err := internaluuid.NewUUID()
	if err != nil {
		return "", errors.Capture(err)
	}
	return UUID(id.String()), nil
}

// String returns the UUID in string form.
func (u UUID) String() string {
	return string(u)
}

// Validate returns an error if the UUID is empty or malformed. The error
// returned satisfies [coreerrors.NotValid].
func (u UUID) Validate() error {
	if u == "" {
		return errors.New("empty uuid").Add(coreerrors.NotValid)
	}
	if !internaluuid.IsValidUUIDString(string(u)) {
		return errors.Errorf("invalid uuid %q", u).Add(coreerrors.NotValid)
	}
	return nil
}

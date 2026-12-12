// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package errors

import "github.com/juju/juju/internal/errors"

const (
	// GenerationAlreadyExists describes an error that occurs when an in-flight
	// generation with the same name already exists in the model.
	GenerationAlreadyExists = errors.ConstError("generation already exists")

	// GenerationNameNotValid describes an error that occurs when a generation
	// name is empty, reserved or syntactically invalid.
	GenerationNameNotValid = errors.ConstError("generation name not valid")
)

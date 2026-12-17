// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package generation

import (
	"regexp"

	generationerrors "github.com/juju/juju/domain/generation/errors"
	"github.com/juju/juju/internal/errors"
)

const (
	// MainName is the reserved name of the committed state of an application.
	// It can never be used as the name of a generation.
	MainName = "main"

	// MaxNameLength is the maximum allowed length of a generation name.
	MaxNameLength = 50
)

const (
	// generationNameSnippet is a non-compiled regexp that matches a valid
	// generation name: lowercase letters and digits separated by single
	// hyphens, starting with a lowercase letter.
	generationNameSnippet = `[a-z][a-z0-9]*(?:-[a-z0-9]+)*`
)

var (
	// validGenerationName matches a valid generation name.
	validGenerationName = regexp.MustCompile("^" + generationNameSnippet + "$")
)

// ValidateName returns an error satisfying
// [generationerrors.GenerationNameNotValid] if the name is reserved, exceeds
// [MaxNameLength] or is not a valid generation name.
func ValidateName(name string) error {
	if len(name) > MaxNameLength {
		return errors.Errorf(
			"generation name cannot exceed %d characters", MaxNameLength,
		).Add(generationerrors.GenerationNameNotValid)
	}
	if name == MainName {
		return errors.Errorf("generation name %q is reserved", name).Add(
			generationerrors.GenerationNameNotValid,
		)
	}
	if !validGenerationName.MatchString(name) {
		return errors.Errorf("generation name %q is not valid", name).Add(
			generationerrors.GenerationNameNotValid,
		)
	}
	return nil
}

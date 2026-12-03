// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"io"

	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	domainexport "github.com/juju/juju/domain/export"
	"github.com/juju/juju/internal/errors"
)

// LoadControllerDump checks the YAML dump's export version and requires at
// least one controller row. It restores the selected tables in one transaction
// and preserves the replacement's Dqlite node identity.
func (s *Service) LoadControllerDump(ctx context.Context, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	dump, err := readDump(ctx, r)
	if err != nil {
		return errors.Capture(err)
	}
	if err := checkDumpVersion(dump, domainexport.LatestControllerExportVersion()); err != nil {
		return errors.Errorf("controller dump: %w", err)
	}
	if len(dump.Tables["controller"]) == 0 {
		return errors.New("controller dump has no controller row")
	}
	decoded, err := decodeControllerDump(dump)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(s.controller.LoadControllerDump(ctx, decoded))
}

// LoadModelDump requires a native dump with exactly one model row matching the
// requested UUID. It validates the dump before opening the model database, then
// restores the selected tables in one transaction.
func (s *Service) LoadModelDump(ctx context.Context, model coremodel.UUID, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	if err := model.Validate(); err != nil {
		return errors.Capture(err)
	}
	dump, err := readDump(ctx, r)
	if err != nil {
		return errors.Capture(err)
	}
	if err := checkDumpVersion(dump, domainexport.LatestSupportedPayloadVersion()); err != nil {
		return errors.Errorf("model dump: %w", err)
	}
	decoded, err := decodeModelDump(dump)
	if err != nil {
		return errors.Capture(err)
	}
	if len(decoded.Model) != 1 {
		return errors.Errorf("model dump must contain exactly one model row, found %d", len(decoded.Model))
	}
	if decoded.Model[0].UUID != model.String() {
		return errors.Errorf("dump contains model %q, expected %q", decoded.Model[0].UUID, model)
	}
	err = s.withModelState(ctx, model.String(), func(st State) error {
		return st.LoadModelDump(ctx, decoded)
	})
	if err != nil {
		return errors.Errorf("model %q: %w", model, err)
	}
	return nil
}

// checkDumpVersion requires the dump envelope to match the export format this
// binary produces for the database being restored.
func checkDumpVersion(dump *dump, expected semversion.Number) error {
	if dump.Version == "" {
		return errors.Errorf("dump records no format version")
	}
	parsed, err := semversion.Parse(dump.Version)
	if err != nil {
		return errors.Errorf("dump records unparseable format version %q", dump.Version)
	}
	if parsed != expected {
		return errors.Errorf("unsupported dump format version %q: expected %q", dump.Version, expected)
	}
	return nil
}

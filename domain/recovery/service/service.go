// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	coredatabase "github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

// State supplies recovery persistence for one database. Load methods
// atomically replace tables selected by service policy.
type State interface {
	// LoadControllerDump atomically replaces the selected controller database
	// tables from the decoded dump.
	LoadControllerDump(context.Context, *domainrecovery.ControllerDump) error

	// LoadModelDump atomically replaces the selected model database tables from
	// the decoded dump.
	LoadModelDump(context.Context, *domainrecovery.ModelDump) error

	// GetObjectMetadataPaths describes the files required by this database.
	GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error)

	// RecordObjectPlacements publishes the target node after file verification.
	RecordObjectPlacements(context.Context, string) error
}

// Service coordinates persistence during exclusive recovery bootstrap. Each
// model state is valid for one load. Loading is sequential: controller, then
// models in sorted order. A failure can leave earlier databases committed.
type Service struct {
	controller     State
	withModelState func(context.Context, string, func(State) error) error
}

// NewService requires controller state and a callback that opens model state
// for the duration of a load.
func NewService(controller State, withModelState func(context.Context, string, func(State) error) error) (*Service, error) {
	if controller == nil || withModelState == nil {
		return nil, errors.New("recovery requires controller state and a model state factory")
	}
	return &Service{controller: controller, withModelState: withModelState}, nil
}

// GetObjectInventory retrieves blob metadata for each replayed database,
// including one representative path per metadata row where available.
func (s *Service) GetObjectInventory(ctx context.Context, models []coremodel.UUID) ([]domainrecovery.ObjectInventory, error) {
	var inventory []domainrecovery.ObjectInventory
	err := s.forEachDatabaseState(ctx, models, func(namespace string, st State) error {
		paths, err := st.GetObjectMetadataPaths(ctx)
		if err != nil {
			return err
		}
		inventory = append(inventory, domainrecovery.ObjectInventory{Namespace: namespace, Paths: paths})
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return inventory, nil
}

// RecordObjectPlacements records the replacement node in each database once
// the entire file inventory has been verified and installed.
func (s *Service) RecordObjectPlacements(ctx context.Context, models []coremodel.UUID, nodeID string) error {
	if nodeID == "" {
		return errors.New("missing replacement object store node ID")
	}
	return errors.Capture(s.forEachDatabaseState(ctx, models, func(_ string, st State) error {
		return st.RecordObjectPlacements(ctx, nodeID)
	}))
}

func (s *Service) forEachDatabaseState(ctx context.Context, models []coremodel.UUID, visit func(string, State) error) error {
	if err := visit(coredatabase.ControllerNS, s.controller); err != nil {
		return errors.Errorf("controller object store: %w", err)
	}
	for _, model := range models {
		if err := model.Validate(); err != nil {
			return errors.Capture(err)
		}
		err := s.withModelState(ctx, model.String(), func(st State) error {
			return visit(model.String(), st)
		})
		if err != nil {
			return errors.Errorf("model %q object store: %w", model, err)
		}
	}
	return nil
}

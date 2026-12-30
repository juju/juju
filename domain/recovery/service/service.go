// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

// State supplies recovery dump persistence for one database. Load methods
// atomically replace tables selected by service policy.
type State interface {
	// LoadControllerDump atomically replaces the selected controller database
	// tables from the decoded dump.
	LoadControllerDump(context.Context, *domainrecovery.ControllerDump) error

	// LoadModelDump atomically replaces the selected model database tables from
	// the decoded dump.
	LoadModelDump(context.Context, *domainrecovery.ModelDump) error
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

// ObjectStoreState supplies object metadata and placement persistence for one
// database.
type ObjectStoreState interface {
	// GetObjectMetadataPaths describes the files required by this database.
	GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error)

	// RecordObjectPlacements publishes the target node after file verification.
	RecordObjectPlacements(context.Context, string) error
}

// ObjectStoreService queries object metadata and records placements for one
// recovery database.
type ObjectStoreService struct {
	st ObjectStoreState
}

// NewObjectStoreService constructs a single-database object store service
// backed by the supplied state.
func NewObjectStoreService(st ObjectStoreState) (*ObjectStoreService, error) {
	if st == nil {
		return nil, errors.New("recovery object store requires state")
	}
	return &ObjectStoreService{st: st}, nil
}

// GetObjectMetadataPaths retrieves blob metadata for this database, including
// one representative path per metadata row where available.
func (s *ObjectStoreService) GetObjectMetadataPaths(ctx context.Context) ([]domainrecovery.ObjectMetadataPath, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Capture(err)
	}
	paths, err := s.st.GetObjectMetadataPaths(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return paths, nil
}

// RecordObjectPlacements records the replacement node in this database once
// the entire file inventory has been verified and installed.
func (s *ObjectStoreService) RecordObjectPlacements(ctx context.Context, nodeID string) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	if nodeID == "" {
		return errors.New("missing replacement object store node ID")
	}
	return errors.Capture(s.st.RecordObjectPlacements(ctx, nodeID))
}

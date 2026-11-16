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
	LoadControllerDump(context.Context, *domainrecovery.ControllerDump) error
	LoadModelDump(context.Context, *domainrecovery.ModelDump) error

	// GetControllerMachineName returns the first live machine hosting a live
	// controller unit, in name order.
	GetControllerMachineName(context.Context) (string, error)

	// PatchControllerMachine applies the replacement's physical facts.
	// Failure rolls back.
	PatchControllerMachine(context.Context, domainrecovery.MachinePatch) error

	// PatchControllerUnitAddresses targets the live controller unit on the
	// named machine, or the lowest-named live controller unit when the name
	// is empty.
	PatchControllerUnitAddresses(context.Context, string, domainrecovery.ControllerUnitAddressPatch) error

	// PatchControllerCredential rebinds archived authentication to the
	// replacement's.
	PatchControllerCredential(context.Context, string, string, map[string]string) error

	// GetObjectMetadataPaths describes the files required by this database.
	GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error)

	// RecordObjectPlacements publishes the target node after file verification.
	RecordObjectPlacements(context.Context, string) error
}

// Service coordinates persistence during exclusive recovery bootstrap. Each
// model state is scoped to one callback. Loading is sequential: controller, then
// models in sorted order. A failure can leave earlier databases committed.
type Service struct {
	controller     State
	withModelState func(context.Context, string, func(State) error) error
}

// NewService requires controller state and a callback that opens model state
// for the duration of each operation.
func NewService(controller State, withModelState func(context.Context, string, func(State) error) error) (*Service, error) {
	if controller == nil || withModelState == nil {
		return nil, errors.New("recovery requires controller state and a model state factory")
	}
	return &Service{controller: controller, withModelState: withModelState}, nil
}

// PatchControllerMachine applies the replacement's physical facts to the named
// machine, resolving the live controller machine when no name is supplied.
func (s *Service) PatchControllerMachine(ctx context.Context, model coremodel.UUID, patch domainrecovery.MachinePatch) (string, error) {
	if err := model.Validate(); err != nil {
		return "", errors.Capture(err)
	}
	err := s.withModelState(ctx, model.String(), func(st State) error {
		if patch.MachineName == "" {
			name, err := st.GetControllerMachineName(ctx)
			if err != nil {
				return errors.Capture(err)
			}
			patch.MachineName = name
		}
		return st.PatchControllerMachine(ctx, patch)
	})
	if err != nil {
		return "", errors.Errorf("patching controller machine %q in model %q: %w", patch.MachineName, model, err)
	}
	return patch.MachineName, nil
}

// PatchControllerUnitAddresses replaces the controller unit's IP and DNS
// observations. A machine name selects its controller unit. On Kubernetes
// the empty name selects the lowest-named live controller unit.
func (s *Service) PatchControllerUnitAddresses(ctx context.Context, model coremodel.UUID, machineName string, values []string) error {
	if err := model.Validate(); err != nil {
		return errors.Capture(err)
	}
	patch, err := NewControllerUnitAddressPatch(values)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(s.withModelState(ctx, model.String(), func(st State) error {
		return st.PatchControllerUnitAddresses(ctx, machineName, patch)
	}))
}

// PatchControllerCredential rebinds the controller model credential's
// authentication, retaining its archived identity.
func (s *Service) PatchControllerCredential(ctx context.Context, model coremodel.UUID, authType string, attributes map[string]string) error {
	if err := model.Validate(); err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(s.controller.PatchControllerCredential(ctx, model.String(), authType, attributes))
}

// GetObjectInventory retrieves the required files from the replayed databases.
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

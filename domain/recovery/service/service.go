// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

// State supplies recovery persistence for one database. Load methods
// atomically replace tables selected by service policy.
type State interface {
	LoadControllerDump(context.Context, *domainrecovery.ControllerDump) error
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

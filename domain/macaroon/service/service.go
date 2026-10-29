// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/dbrootkeystore"

	"github.com/juju/juju/domain/macaroon"
)

// State provides bakery configuration and separate CMR and user root-key
// persistence for the macaroon service.
type State interface {
	BakeryConfigState

	// GetCMRRootKeyState returns the CMR root-key persistence layer.
	GetCMRRootKeyState() RootKeyState

	// GetUserRootKeyState returns the user root-key persistence layer.
	GetUserRootKeyState() RootKeyState
}

// Service manages bakery configuration and separate CMR and user root keys.
type Service struct {
	*BakeryConfigService

	cmrRootKeyService  *RootKeyService
	userRootKeyService *RootKeyService
}

// NewService creates a macaroon service with distinct CMR and user root-key
// services backed by their corresponding state stores.
func NewService(st State, clock macaroon.Clock) *Service {
	return &Service{
		BakeryConfigService: NewBakeryConfigService(st),

		cmrRootKeyService:  NewRootKeyService(st.GetCMRRootKeyState(), clock),
		userRootKeyService: NewRootKeyService(st.GetUserRootKeyState(), clock),
	}
}

// GetCMRRootKeyBacking returns the root-key service for cross-model relations.
func (s *Service) GetCMRRootKeyBacking() dbrootkeystore.ContextBacking {
	return s.cmrRootKeyService
}

// GetUserRootKeyBacking returns the root-key service for user macaroons.
func (s *Service) GetUserRootKeyBacking() dbrootkeystore.ContextBacking {
	return s.userRootKeyService
}

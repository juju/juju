// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/dbrootkeystore"

	"github.com/juju/juju/domain/macaroon"
)

// Service manages bakery configuration and separate CMR and user root keys.
type Service struct {
	*BakeryConfigService

	cmrRootKeyService  *RootKeyService
	userRootKeyService *RootKeyService
}

// NewService creates a macaroon service with distinct CMR and user root-key
// services backed by their corresponding state stores.
func NewService(
	bakeryState BakeryConfigState,
	cmrState RootKeyState,
	userState RootKeyState,
	clock macaroon.Clock,
) *Service {
	return &Service{
		BakeryConfigService: NewBakeryConfigService(bakeryState),

		cmrRootKeyService:  NewRootKeyService(cmrState, clock),
		userRootKeyService: NewRootKeyService(userState, clock),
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

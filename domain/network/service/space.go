// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"fmt"
	"net"

	"github.com/google/uuid"
	"github.com/juju/collections/set"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/trace"
	domainnetwork "github.com/juju/juju/domain/network"
	networkerrors "github.com/juju/juju/domain/network/errors"
	"github.com/juju/juju/internal/errors"
)

// AddSpace creates and returns a new space.
//
// CIDR format is validated here; the existence check (each CIDR must match an
// existing subnet) is performed atomically by the state layer alongside the
// space creation.
func (s *Service) AddSpace(ctx context.Context, args domainnetwork.AddSpaceArgs) (network.SpaceUUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := args.Name.Validate(); err != nil {
		return "", errors.Errorf("%w", err).Add(networkerrors.SpaceNameNotValid)
	}
	for _, cidr := range args.CIDRs {
		if !network.IsValidCIDR(cidr) {
			return "", errors.Errorf("%q is not a valid CIDR", cidr).Add(networkerrors.SubnetCIDRNotValid)
		}
	}

	spaceUUID := args.UUID
	if spaceUUID == "" {
		var err error
		spaceUUID, err = network.NewSpaceUUID()
		if err != nil {
			return "", errors.Errorf("creating uuid for new space %q: %w", args.Name, err)
		}
	}

	if err := s.st.AddSpace(ctx, spaceUUID, args.Name, args.ProviderID, args.CIDRs); err != nil {
		return "", errors.Capture(err)
	}
	return spaceUUID, nil
}

// UpdateSpace updates the space name identified by the passed uuid. If the
// space is not found, an error is returned matching
// [github.com/juju/juju/domain/network/errors.SpaceNotFound].
func (s *Service) UpdateSpace(ctx context.Context, uuid network.SpaceUUID, name network.SpaceName) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return errors.Capture(s.st.UpdateSpace(ctx, uuid, name))
}

// Space returns a space from state that matches the input ID. If the space is
// not found, an error is returned matching
// [github.com/juju/juju/domain/network/errors.SpaceNotFound].
func (s *Service) Space(ctx context.Context, uuid network.SpaceUUID) (*network.SpaceInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	sp, err := s.st.GetSpace(ctx, uuid)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return sp, nil
}

// SpaceByName returns a space from state that matches the input name. If the
// space is not found, an error is returned matching
// [github.com/juju/juju/domain/network/errors.SpaceNotFound].
func (s *Service) SpaceByName(ctx context.Context, name network.SpaceName) (*network.SpaceInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	sp, err := s.st.GetSpaceByName(ctx, name)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return sp, nil
}

// GetAllSpaces returns all spaces for the model.
func (s *Service) GetAllSpaces(ctx context.Context) (network.SpaceInfos, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	spaces, err := s.st.GetAllSpaces(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return spaces, nil
}

// RemoveSpace removes a space identified by the given name. It can handle forced removal and supports dry-run mode.
func (s *Service) RemoveSpace(ctx context.Context, name network.SpaceName, force bool,
	dryRun bool) (domainnetwork.RemoveSpaceViolations, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	violations, err := s.st.RemoveSpace(ctx, name, force, dryRun)
	return violations, errors.Capture(err)
}

// ReloadSpaces loads spaces and subnets from the provider into state.
func (s *ProviderService) ReloadSpaces(ctx context.Context) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	networkProvider, err := s.providerWithNetworking(ctx)
	if errors.Is(err, coreerrors.NotSupported) {
		return errors.Errorf("spaces discovery in a non-networking environ %w", coreerrors.NotSupported)
	}
	if err != nil {
		return errors.Capture(err)
	}

	canDiscoverSpaces, err := networkProvider.SupportsSpaceDiscovery()
	if err != nil {
		return errors.Capture(err)
	}

	if canDiscoverSpaces {
		spaces, err := networkProvider.Spaces(ctx)
		if err != nil {
			return errors.Capture(err)
		}

		s.logger.Infof(ctx, "discovered spaces: %s", spaces.String())

		providerSpaces := NewProviderSpaces(s, s.logger)
		if err := providerSpaces.saveSpaces(ctx, spaces); err != nil {
			return errors.Capture(err)
		}
		warnings, err := providerSpaces.deleteSpaces(ctx)
		if err != nil {
			return errors.Capture(err)
		}
		for _, warning := range warnings {
			s.logger.Tracef(ctx, warning)
		}
		return nil
	}

	s.logger.Debugf(ctx, "environ does not support space discovery, falling back to subnet discovery")
	subnets, err := networkProvider.Subnets(ctx, nil)
	if err != nil {
		return errors.Capture(err)
	}
	// An empty space UUID preserves existing space assignments. New subnets
	// default to the alpha space in state.
	return errors.Capture(s.saveProviderSubnets(ctx, subnets, ""))
}

// SaveProviderSubnets loads subnets into state.
// Currently it does not delete removed subnets.
func (s *ProviderService) saveProviderSubnets(
	ctx context.Context,
	subnets []network.SubnetInfo,
	spaceUUID network.SpaceUUID,
) error {
	var subnetsToUpsert []network.SubnetInfo
	for _, subnet := range subnets {
		ip, _, err := net.ParseCIDR(subnet.CIDR)
		if err != nil {
			return errors.Capture(err)
		}
		if ip.IsInterfaceLocalMulticast() || ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast() {
			continue
		}

		// Add the subnet with the provided space UUID to the upsert list.
		subnetToUpsert := subnet
		subnetToUpsert.SpaceID = spaceUUID
		subnetsToUpsert = append(subnetsToUpsert, subnetToUpsert)
	}

	if len(subnetsToUpsert) > 0 {
		return errors.Capture(s.upsertProviderSubnets(ctx, subnetsToUpsert))
	}

	return nil
}

// upsertProviderSubnets shims the state method for upserting subnets, and also
// makes sure a uuid is inserted by checking if one was provided otherwise
// create a new UUID v7.
func (s *ProviderService) upsertProviderSubnets(ctx context.Context, subnetsToUpsert network.SubnetInfos) error {
	// Duplicate CIDRs within a provider network make reconciliation depend on
	// discovery order. Reject them before assigning UUIDs or mutating state.
	type cidrNetwork struct {
		cidr              string
		providerNetworkID network.Id
	}
	seenCIDRs := make(map[cidrNetwork]struct{}, len(subnetsToUpsert))
	for _, sn := range subnetsToUpsert {
		ipNet, err := sn.ParsedCIDRNetwork()
		if err != nil {
			return errors.Capture(err)
		}
		key := cidrNetwork{
			cidr:              ipNet.String(),
			providerNetworkID: sn.ProviderNetworkId,
		}
		if _, ok := seenCIDRs[key]; ok {
			if sn.ProviderNetworkId == "" {
				return errors.Errorf("duplicate provider subnet CIDR %q", key.cidr).Add(coreerrors.NotValid)
			}
			return errors.Errorf(
				"duplicate provider subnet CIDR %q in provider network %q",
				key.cidr, sn.ProviderNetworkId,
			).Add(coreerrors.NotValid)
		}
		seenCIDRs[key] = struct{}{}
	}

	for i, sn := range subnetsToUpsert {
		if sn.ID.String() == "" {
			uuid, err := uuid.NewV7()
			if err != nil {
				return errors.Capture(err)
			}
			subnetsToUpsert[i].ID = network.Id(uuid.String())
		}

	}
	if err := s.st.UpsertSubnets(ctx, subnetsToUpsert); err != nil {
		return errors.Capture(err)
	}
	return nil
}

// SupportsSpaces returns whether the provider supports spaces.
func (s *ProviderService) SupportsSpaces(ctx context.Context) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	networkProvider, err := s.providerWithNetworking(ctx)
	if errors.Is(err, coreerrors.NotSupported) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	return networkProvider.SupportsSpaces()
}

// SupportsSpaceDiscovery returns whether the provider supports discovering
// spaces from the provider.
func (s *ProviderService) SupportsSpaceDiscovery(ctx context.Context) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	networkProvider, err := s.providerWithNetworking(ctx)
	if errors.Is(err, coreerrors.NotSupported) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	return networkProvider.SupportsSpaceDiscovery()
}

// ProviderSpaces defines a set of operations to perform when dealing with
// provider spaces. SaveSpaces, DeleteSpaces are operations for setting state
// in the persistence layer.
type ProviderSpaces struct {
	modelSpaceMap map[network.Id]network.SpaceInfo
	updatedSpaces network.IDSet
	spaceService  *ProviderService
	logger        logger.Logger
}

// NewProviderSpaces creates a new ProviderSpaces to perform a series of
// operations.
func NewProviderSpaces(spaceService *ProviderService, logger logger.Logger) *ProviderSpaces {
	return &ProviderSpaces{
		spaceService: spaceService,
		logger:       logger,

		modelSpaceMap: make(map[network.Id]network.SpaceInfo),
		updatedSpaces: network.MakeIDSet(),
	}
}

// SaveSpaces consumes provider spaces and saves the spaces as subnets on a
// provider.
func (s *ProviderSpaces) saveSpaces(ctx context.Context, providerSpaces []network.SpaceInfo) error {
	stateSpaces, err := s.spaceService.GetAllSpaces(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	spaceNames := set.NewStrings()
	for _, space := range stateSpaces {
		s.modelSpaceMap[space.ProviderId] = space
		spaceNames.Add(string(space.Name))
	}

	for _, spaceInfo := range providerSpaces {
		// Check if the space is already in state,
		// in which case we know its name.
		var spaceID network.SpaceUUID
		stateSpace, ok := s.modelSpaceMap[spaceInfo.ProviderId]
		if ok {
			spaceID = stateSpace.ID
		} else {
			// The space is new, we need to create a valid name for it in state.
			// Convert the name into a valid name that is not already in use.
			spaceName := network.ConvertSpaceName(string(spaceInfo.Name), spaceNames)

			s.logger.Debugf(ctx, "Adding space %s from providerWithNetworking %s", spaceName, string(spaceInfo.ProviderId))
			spaceUUID, err := s.spaceService.AddSpace(
				ctx,
				domainnetwork.AddSpaceArgs{
					Name:       network.SpaceName(spaceName),
					ProviderID: spaceInfo.ProviderId,
				},
			)
			if err != nil {
				return errors.Capture(err)
			}

			spaceNames.Add(spaceName)

			// To ensure that we can remove spaces, we back-fill the new spaces
			// onto the modelSpaceMap.
			s.modelSpaceMap[spaceInfo.ProviderId] = network.SpaceInfo{
				ID:         spaceUUID,
				Name:       network.SpaceName(spaceName),
				ProviderId: spaceInfo.ProviderId,
			}
			spaceID = spaceUUID
		}

		err = s.spaceService.saveProviderSubnets(ctx, spaceInfo.Subnets, spaceID)
		if err != nil {
			return errors.Capture(err)
		}

		s.updatedSpaces.Add(spaceInfo.ProviderId)
	}

	return nil
}

// DeltaSpaces returns all the spaces that haven't been updated.
func (s *ProviderSpaces) deltaSpaces() network.IDSet {
	// Workout the difference between all the current spaces vs what was
	// actually changed.
	allStateSpaces := network.MakeIDSet()
	for providerID := range s.modelSpaceMap {
		allStateSpaces.Add(providerID)
	}

	return allStateSpaces.Difference(s.updatedSpaces)
}

// DeleteSpaces will attempt to delete any unused spaces after a SaveSpaces has
// been called.
// If there are no spaces to be deleted, it will exit out early.
func (s *ProviderSpaces) deleteSpaces(ctx context.Context) ([]string, error) {
	// Exit early if there is nothing to do.
	if len(s.modelSpaceMap) == 0 {
		return nil, nil
	}

	// Then check if the delta spaces are empty, if it's also empty, exit again.
	// We do it after modelSpaceMap as we create a types to create this, which
	// seems pretty wasteful.
	remnantSpaces := s.deltaSpaces()
	if len(remnantSpaces) == 0 {
		return nil, nil
	}

	// TODO (manadart 2024-01-29): The alpha space ID here is scaffolding and
	// should be replaced with the configured model default space upon
	// migrating this logic to Dqlite.
	defaultEndpointBinding := network.AlphaSpaceId

	var warnings []string
	for _, providerID := range remnantSpaces.SortedValues() {
		// If the space is not in state or the name is not in space names, then
		// we can ignore it.
		space, ok := s.modelSpaceMap[providerID]
		if !ok {
			// No warning here, the space was just not found.
			continue
		} else if space.Name == network.AlphaSpaceName ||
			space.ID == defaultEndpointBinding {

			warning := fmt.Sprintf("Unable to delete space %q. Space is used as the default space.", space.Name)
			warnings = append(warnings, warning)
			continue
		}

		violations, err := s.spaceService.st.RemoveSpace(ctx, space.Name, false, false)
		if err != nil {
			return warnings, errors.Errorf("removing space %q: %w", space.Name, err)
		}
		if !violations.IsEmpty() {
			warning := fmt.Sprintf("Unable to delete space %q: %s", space.Name, violations)
			warnings = append(warnings, warning)
		}
	}

	return warnings, nil
}

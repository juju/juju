// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"context"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/network"
	coreresource "github.com/juju/juju/core/resource"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/resource"
	"github.com/juju/juju/environs/config"
)

// AgentPasswordService provides access to agent password management.
type AgentPasswordService interface {
	// SetUnitPassword sets the password for the given unit. If the unit does
	// not exist, an error satisfying [applicationerrors.UnitNotFound] is
	// returned.
	SetUnitPassword(ctx context.Context, unitName unit.Name, password string) error
}

type ApplicationService interface {
	// ResolveControllerCharmDownload resolves the controller charm download
	// slot.
	ResolveControllerCharmDownload(
		ctx context.Context,
		resolve application.ResolveControllerCharmDownload,
	) (application.ResolvedControllerCharmDownload, error)

	// IsApplicationExposed reports whether the application is exposed.
	IsApplicationExposed(ctx context.Context, appName string) (bool, error)

	// MergeExposeSettings exposes the application and merges endpoint settings.
	// An empty map exposes all endpoints to all IPv4 and IPv6 networks.
	MergeExposeSettings(ctx context.Context, appName string, endpoints map[string]application.ExposedEndpoint) error

	// GetApplicationUUIDByName returns the UUID of the named application. It
	// returns [applicationerrors.ApplicationNotFound] if the application does
	// not exist.
	GetApplicationUUIDByName(ctx context.Context, name string) (coreapplication.UUID, error)
}

// IAASApplicationService instances create an IAAS application.
type IAASApplicationService interface {
	// CreateIAASApplication creates a new application with the given name and
	// charm.
	CreateIAASApplication(
		context.Context, string, charm.Charm, corecharm.Origin,
		applicationservice.AddApplicationArgs, ...applicationservice.AddIAASUnitArg,
	) (coreapplication.UUID, error)
}

// CharmService persists the controller charm before its resources are staged.
type CharmService interface {
	// AddCharm persists the charm metadata, actions, config and manifest,
	// including its resource declarations. It returns
	// [applicationerrors.CharmAlreadyExists] when the charm reference name and
	// revision are already persisted.
	AddCharm(ctx context.Context, args applicationcharm.AddCharmArgs) (corecharm.ID, []string, error)
}

// ResourceService delivers the controller charm's file resources before the
// controller application exists.
type ResourceService interface {
	// AddResourcesBeforeApplication stages the given resources for the
	// application name and returns their UUIDs.
	AddResourcesBeforeApplication(ctx context.Context, arg resource.AddResourcesBeforeApplicationArgs) ([]coreresource.UUID, error)

	// StoreResource uploads and verifies a resource blob. It is valid before
	// an application exists.
	StoreResource(ctx context.Context, args resource.StoreResourceArgs) (coreresource.Resource, error)

	// RemoveUnattachedPendingResources removes resources staged for the
	// application name that were never attached.
	RemoveUnattachedPendingResources(ctx context.Context, applicationName string, resourceNames []string) error
}

// K8sApplicationService creates and configures a Kubernetes application.
type K8sApplicationService interface {
	// CreateCAASApplication creates a new application with the given name and
	// charm.
	CreateCAASApplication(
		context.Context, string, charm.Charm, corecharm.Origin,
		applicationservice.AddApplicationArgs, ...applicationservice.AddUnitArg,
	) (coreapplication.UUID, error)

	// UpdateApplication updates the application with the given name.
	UpdateCAASUnit(ctx context.Context, unitName unit.Name, params applicationservice.UpdateCAASUnitParams) error

	// UpdateK8sService updates the cloud service for the specified application, returning an error
	// satisfying [applicationerrors.ApplicationNotFoundError] if the application doesn't exist.
	UpdateK8sService(ctx context.Context, appName, providerID string, sAddrs network.ProviderAddresses) error
}

// ModelConfigService provides access to the model configuration.
type ModelConfigService interface {
	// ModelConfig returns the current config for the model.
	ModelConfig(context.Context) (*config.Config, error)
}

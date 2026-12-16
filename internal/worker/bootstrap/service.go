// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"context"
	"io"

	"github.com/juju/juju/controller"
	coreagentbinary "github.com/juju/juju/core/agentbinary"
	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	coreresource "github.com/juju/juju/core/resource"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/user"
	userservice "github.com/juju/juju/domain/access/service"
	"github.com/juju/juju/domain/application"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/controllernode"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/resource"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/environs/config"
)

// AgentPasswordService provides access to agent password management.
type AgentPasswordService interface {
	// SetApplicationPassword sets the password for the given application.
	SetApplicationPassword(ctx context.Context, appID coreapplication.UUID, password string) error
	// SetUnitPassword sets the password for the given unit.
	SetUnitPassword(ctx context.Context, unitName unit.Name, password string) error
	// SetMachinePassword sets the password for the given machine.
	SetMachinePassword(ctx context.Context, machineName machine.Name, password string) error
	// SetControllerNodePassword sets the password for the controller node.
	SetControllerNodePassword(ctx context.Context, controllerID string, password string) error
	// EnsureControllerNodeNonce returns the persisted introduction nonce for a
	// controller node, creating it from nonce only when it is not already set.
	EnsureControllerNodeNonce(ctx context.Context, controllerID, nonce string) (string, error)
}

// AgentBinaryStore is responsible for persisting agent binary's into a long
// term store for later retrival.
type AgentBinaryStore interface {
	// AddAgentBinaryWithSHA256 adds a new agent binary to the object store and saves its
	// metadata to the database.
	AddAgentBinaryWithSHA256(
		_ context.Context,
		data io.Reader,
		varions coreagentbinary.Version,
		size int64,
		sha256 string,
	) error
}

// ApplicationService instances save an application to dqlite state.
type ApplicationService interface {
	// GetApplicationUUIDByName returns the UUID for the named application.
	GetApplicationUUIDByName(ctx context.Context, name string) (coreapplication.UUID, error)

	// AddControllerCharm persists the controller charm metadata, actions,
	// config, and manifest, including its resource declarations, before the
	// controller application exists. It returns
	// [applicationerrors.CharmAlreadyExists] when the charm reference name
	// and revision are already persisted.
	AddControllerCharm(ctx context.Context, args applicationcharm.AddCharmArgs) (corecharm.ID, []string, error)

	// IsApplicationExposed reports whether the application is exposed.
	IsApplicationExposed(ctx context.Context, appName string) (bool, error)

	// MergeExposeSettings exposes the application and merges endpoint settings.
	// An empty map exposes all endpoints to all IPv4 and IPv6 networks.
	MergeExposeSettings(ctx context.Context, appName string, endpoints map[string]application.ExposedEndpoint) error

	// CreateIAASApplication creates a new IAAS application with the given name
	// and charm.
	CreateIAASApplication(
		context.Context, string, charm.Charm, corecharm.Origin,
		applicationservice.AddApplicationArgs, ...applicationservice.AddIAASUnitArg,
	) (coreapplication.UUID, error)

	// CreateCAASApplication creates a new application with the given name and
	// charm.
	CreateCAASApplication(
		context.Context, string, charm.Charm, corecharm.Origin,
		applicationservice.AddApplicationArgs, ...applicationservice.AddUnitArg,
	) (coreapplication.UUID, error)

	// ResolveControllerCharmDownload resolves the controller charm download
	// slot.
	ResolveControllerCharmDownload(
		ctx context.Context,
		resolve application.ResolveControllerCharmDownload,
	) (application.ResolvedControllerCharmDownload, error)

	// UpdateApplication updates the application with the given name.
	UpdateCAASUnit(ctx context.Context, unitName unit.Name, params applicationservice.UpdateCAASUnitParams) error

	// UpdateK8sService updates the cloud service for the specified application, returning an error
	// satisfying [applicationerrors.ApplicationNotFoundError] if the application doesn't exist.
	UpdateK8sService(ctx context.Context, appName, providerID string, sAddrs network.ProviderAddresses) error
}

// BakeryConfigService describes the service used to initialise the
// maccaroon bakery config
type BakeryConfigService interface {
	InitialiseBakeryConfig(context.Context) error
}

// ControllerConfigService is the interface that is used to get the
// controller configuration.
type ControllerConfigService interface {
	ControllerConfig(context.Context) (controller.Config, error)
}

// ControllerNodeService provides access to controller nodes.
type ControllerNodeService interface {
	// SetAPIAddresses sets the provided addresses associated with the provided
	// controller IDs.
	//
	// The following errors can be expected:
	// - [controllernodeerrors.StaleControllerMembership] if controller membership
	// changed before the addresses were published.
	SetAPIAddresses(ctx context.Context, args controllernode.SetAPIAddressArgs) error
}

// KeyManagerService provides access to the authorised keys for individual users
// of a model.
type KeyManagerService interface {
	// AddPublicKeysForUser is responsible for adding public keys to a user in
	// this model. If no keys are supplied then no operation will take place.
	AddPublicKeysForUser(context.Context, user.UUID, ...string) error
}

// ModelConfigService provides access to the model configuration.
type ModelConfigService interface {
	// ModelConfig returns the current config for the model.
	ModelConfig(context.Context) (*config.Config, error)
}

// ModelInfoService provides access to the underlying model being bootstrapped.
type ModelInfoService interface {
	// SeedDefaultStoragePools ensures that all of the default storage pools
	// available to the model have been seeded for use.
	SeedDefaultStoragePools(context.Context) error
}

// MachineService provides access to the machine domain. Used here to set
// the machine cloud instance data.
type MachineService interface {
	// GetMachineUUID returns the UUID of a machine identified by its name.
	GetMachineUUID(ctx context.Context, name machine.Name) (machine.UUID, error)
	// SetMachineCloudInstance sets an entry in the machine cloud instance table
	// along with the instance tags.
	SetMachineCloudInstance(
		ctx context.Context,
		machineUUID machine.UUID,
		instanceID instance.Id,
		displayName, nonce string,
		hardwareCharacteristics *instance.HardwareCharacteristics,
	) error
	// GetInstanceIDAndName returns the cloud specific instance ID and display name for
	// this machine.
	GetInstanceIDAndName(ctx context.Context, machineUUID machine.UUID) (instance.Id, string, error)
}

// ModelService provides a means for interacting with the models of this
// controller
type ModelService interface {
	// ControllerModel returns the representation of the model that is used for
	// running the Juju controller.
	// Should this model not have been established yet an error satisfying
	// [github.com/juju/juju/domain/model/errors.NotFound] will be returned.
	ControllerModel(context.Context) (model.Model, error)
}

// NetworkService is the interface that is used to interact with the
// network spaces/subnets.
type NetworkService interface {
	// SpaceByName returns a space from state that matches the input name.
	SpaceByName(ctx context.Context, name network.SpaceName) (*network.SpaceInfo, error)
	// GetAllSpaces returns all spaces for the model.
	GetAllSpaces(ctx context.Context) (network.SpaceInfos, error)
	// ReloadSpaces loads spaces and subnets from the provider into state.
	ReloadSpaces(ctx context.Context) error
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

// StorageService describes the interface required for configuring storage in a
// model during bootstrap.
type StorageService interface {
	// CreateStoragePool creates a new storage pool with the given name and
	// provider in the model. Returned is the unique uuid for the new storage
	// pool.
	//
	// The following errors may be returned:
	// - [github.com/juju/juju/domain/storage/errors.StoragePoolNameInvalid]
	// when the supplied storage pool name is considered invalid or empty.
	// - [github.com/juju/juju/domain/storage/errors.ProviderTypeInvalid] when
	// the supplied provider type value is invalid for further use.
	// - [github.com/juju/juju/domain/storage/errors.ProviderTypeNotFound] when
	// the supplied provider type is not known to the controller.
	// - [github.com/juju/juju/domain/storage/errors.StoragePoolAlreadyExists]
	// when a storage pool for the supplied name already exists in the model.
	// - [github.com/juju/juju/domain/storage/errors.StoragePoolAttributeInvalid]
	// when one of the supplied storage pool attributes is invalid.
	CreateStoragePool(
		context.Context,
		string,
		domainstorage.ProviderType,
		map[string]any,
	) (domainstorage.StoragePoolUUID, error)
}

// UserService is the interface that is used to add a new user to the
// database.
type UserService interface {
	// AddUser will add a new user to the database and return the UUID of the
	// user if successful. If no password is set in the incoming argument,
	// the user will be added with an activation key.
	AddUser(ctx context.Context, arg userservice.AddUserArg) (user.UUID, []byte, error)

	// AddExternalUser adds a new external user to the database and does not set a
	// password or activation key.
	// The following error types are possible from this function:
	//   - accesserrors.UserNameNotValid: When the username supplied is not
	//     valid.
	//   - accesserrors.UserAlreadyExists: If a user with the supplied name
	//     already exists.
	//   - accesserrors.CreatorUUIDNotFound: If the creator supplied for the
	//     user does not exist.
	AddExternalUser(ctx context.Context, name user.Name, displayName string, creatorUUID user.UUID) error

	// GetUserByName will return the user with the given name.
	GetUserByName(ctx context.Context, name user.Name) (user.User, error)
}

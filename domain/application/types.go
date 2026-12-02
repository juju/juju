// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package application

import (
	"github.com/juju/collections/set"

	"github.com/juju/juju/core/application"
	"github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/devices"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/core/resource"
	coreunit "github.com/juju/juju/core/unit"
	domaincharm "github.com/juju/juju/domain/application/charm"
	"github.com/juju/juju/domain/constraints"
	"github.com/juju/juju/domain/deployment"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/ipaddress"
	"github.com/juju/juju/domain/life"
	domainnetwork "github.com/juju/juju/domain/network"
	"github.com/juju/juju/domain/status"
	domainstorage "github.com/juju/juju/domain/storage"
	internalstorage "github.com/juju/juju/internal/storage"
)

// BaseAddApplicationArg contains parameters for saving an application to state
// that are common to all application types (IAAS and CAAS).
type BaseAddApplicationArg struct {
	// Charm is the charm to add to the application. This is required to
	// be able to add the application.
	Charm domaincharm.Charm
	// CharmDownloadInfo contains the download information for the charm.
	// This information is used to download the charm from the charm store if
	// required.
	CharmDownloadInfo *domaincharm.DownloadInfo
	// Constraints contains the application constraints.
	Constraints constraints.Constraints
	// Platform contains the platform information for the application. The
	// operating system and architecture.
	Platform deployment.Platform
	// Channel contains the channel information for the application. The track,
	// risk and branch of the charm when it was downloaded from the charm store.
	Channel *deployment.Channel
	// Resources defines the list of resources to add to an application.
	// They should match all the resources defined in the Charm.
	Resources []AddApplicationResourceArg
	// PendingResources are the uuids of resources added before the
	// application is created.
	PendingResources []resource.UUID
	// StorageDirectives defines the list of storage directives to add to an
	// application. The Name values must match the storage defined in the Charm.
	StorageDirectives []domainstorage.DirectiveArg
	// Config contains the configuration for the application, overlaid on top
	// of the charm's default configuration.
	Config map[string]AddApplicationConfig
	// Settings contains the settings for the application. This includes the
	// trust setting.
	Settings ApplicationSettings
	// Status contains the status of the application.
	Status *status.StatusInfo[status.WorkloadStatusType]
	// EndpointBindings is a map to bind application endpoint by name to a
	// specific space. The default space is referenced by an empty key, if any.
	EndpointBindings map[string]network.SpaceName
	// Devices contains the device constraints for the application.
	Devices map[string]devices.Constraints
	// IsController indicates whether the application is a controller
	// application.
	IsController bool
}

// AddIAASApplicationArg contains parameters for saving an IAAS application to
// state.
// This is split out to allow for specific IAAS application properties to be
// added *just* for IAAS applications.
type AddIAASApplicationArg struct {
	BaseAddApplicationArg
}

// AddCAASApplicationArg contains parameters for saving a CAAS application to
// state.
// This is split out to allow for specific CAAS application properties to be
// added *just* for CAAS applications.
type AddCAASApplicationArg struct {
	BaseAddApplicationArg
	// Scale contains the scale information for the application.
	Scale int
	// StartOrdinal is the first ordinal in the application's StatefulSet range.
	StartOrdinal int
}

// AddApplicationResourceArg defines the arguments required to add a resource to
// an application.
type AddApplicationResourceArg struct {
	Name     string
	Revision *int
	Origin   charmresource.Origin
}

// CharmOrigin represents the origin of a charm.
type CharmOrigin struct {
	Name               string
	Source             domaincharm.CharmSource
	Channel            *deployment.Channel
	Platform           deployment.Platform
	Revision           int
	Hash               string
	CharmhubIdentifier string
}

// ApplicationInfo describes a deployed application and the charm it runs.
type ApplicationInfo struct {
	// Name is the deployed name of the application.
	Name string

	// Revision is the revision of the application's charm: the charmhub
	// revision for charmhub charms, or the local revision for local
	// charms. It is only meaningful when RevisionPresent is true.
	Revision int

	// RevisionPresent indicates whether a charm revision is recorded.
	RevisionPresent bool

	// Channel is the "<track>/<risk>" charmhub channel being followed. It
	// is empty if the application follows no channel, for example when
	// running a local charm.
	Channel string
}

// ScaleState describes the scale status of a k8s application.
type ScaleState struct {
	StartOrdinal int
	Scaling      bool
	Scale        int
	ScaleTarget  int
}

// K8sService contains parameters for an application's cloud service.
type K8sService struct {
	ProviderID string
	Address    *ServiceAddress
}

// ServiceAddress contains parameters for a cloud service address.
// This may be from a load balancer, or cluster service etc.
type ServiceAddress struct {
	Device      K8sServiceDevice
	Value       string
	AddressType ipaddress.AddressType
	Scope       ipaddress.Scope
	Origin      ipaddress.Origin
	ConfigType  ipaddress.ConfigType
}

// K8sServiceDevice is the placeholder link layer device
// used to tie the cloud service IP address to the application.
type K8sServiceDevice struct {
	Name              string
	DeviceTypeID      domainnetwork.DeviceType
	VirtualPortTypeID domainnetwork.VirtualPortType
}

// Origin contains parameters for an application's origin.
type Origin struct {
	ID       string
	Channel  deployment.Channel
	Platform deployment.Platform
	Revision int
}

const (
	// HashAlgorithmSHA256 is the sha256 hash algorithm.
	// Currently it's the only one.
	HashAlgorithmSHA256 = 0
)

// PasswordInfo contains password parameters.
type PasswordInfo struct {
	PasswordHash  string
	HashAlgorithm int
}

// K8sPod contains parameters for a unit's k8s pod.
type K8sPod struct {
	ProviderID string
	Address    *K8sPodAddress
	Ports      *[]string

	// FQDN, when set, is the stable, cluster-resolvable per-pod DNS name to
	// persist as the unit's network identity (an fqdn_address row linked to
	// the unit's net_node). It is currently only supplied for controller
	// units.
	FQDN *string

	// FQDNScope is the network_address_scope id to persist for FQDN. It is
	// only meaningful when FQDN is set, and is defaulted in makeK8sPodArg
	// alongside the pod address scope.
	FQDNScope int
}

// K8sPodDevice is the placeholder link layer device
// used to tie the k8s pod IP address to the pod.
type K8sPodDevice struct {
	Name              string
	DeviceTypeID      domainnetwork.DeviceType
	VirtualPortTypeID domainnetwork.VirtualPortType
}

// K8sPodAddress contains parameters for a k8s pod address.
// Device is an attribute of address rather than k8s pod
// since it's a placeholder used to tie the address to the
// k8s pod and is only needed if the address exists.
type K8sPodAddress struct {
	Device      K8sPodDevice
	Value       string
	AddressType ipaddress.AddressType
	Scope       ipaddress.Scope
	Origin      ipaddress.Origin
	ConfigType  ipaddress.ConfigType
}

// AddCAASUnitArg contains parameters for adding a CAAS unit to state.
type AddCAASUnitArg struct {
	AddUnitArg
	K8sPod *K8sPod
}

// AddUnitArg contains parameters for adding a unit to state.
type AddUnitArg struct {
	domainstorage.CreateUnitStorageArg
	UnitStatusArg
	Constraints constraints.Constraints
	Placement   deployment.Placement

	// NetNodeUUID is the new network node uuid to assign to this unit.
	NetNodeUUID domainnetwork.NetNodeUUID
	// UnitUUID is the new unit uuid to assign to this unit.
	UnitUUID coreunit.UUID
}

// AddIAASUnitArg contains parameters for adding a IAAS unit to state.
type AddIAASUnitArg struct {
	domainstorage.CreateIAASUnitStorageArg
	AddUnitArg
	Platform deployment.Platform

	// MachineNetNodeUUID either represents the new netnode uuid to give a
	// machine that is created by this struct or if the placement is onto an
	// existing machine the existing netnode uuid of the machine.
	MachineNetNodeUUID domainnetwork.NetNodeUUID

	// MachineUUID either represents the new machine uuid to give a machine that
	// is created by this struct or if the placement is onto an existing machine
	// the existing machine uuid of the machine.
	MachineUUID machine.UUID

	Nonce *string
}

// RegisterCAASUnitParams contains parameters for introducing
// a k8s unit representing a new pod to the model.
type RegisterCAASUnitParams struct {
	ApplicationName string
	ProviderID      string
}

// RegisterCAASUnitArg contains parameters for introducing
// a k8s unit representing a new pod to the model.
type RegisterCAASUnitArg struct {
	UnitName     coreunit.Name
	PasswordHash string
	ProviderID   string
	Address      *string
	Ports        *[]string
	UnitUUID     coreunit.UUID
	NetNodeUUID  domainnetwork.NetNodeUUID
	OrderedScale bool
	OrderedId    int

	// FQDN, when set, is the stable, cluster-resolvable per-pod DNS name to
	// persist as the unit's network identity. It is currently only supplied
	// for controller units.
	FQDN *string

	// RegisterUnitStorageArg contains parameters for creating storage and also
	// attaching existing storage to the unit. Described as well is the set of
	// storage directives the unit should use if it is being created for the
	// first time.
	domainstorage.RegisterUnitStorageArg
}

// UnitStatusArg contains parameters for updating a unit status in state.
type UnitStatusArg struct {
	AgentStatus    *status.StatusInfo[status.UnitAgentStatusType]
	WorkloadStatus *status.StatusInfo[status.WorkloadStatusType]
}

type SubordinateUnitArg struct {
	domainstorage.CreateUnitStorageArg
	UnitStatusArg
	SubordinateAppID application.UUID
	// NetNodeUUID describes the network node uuid for this subordinate unit.
	NetNodeUUID domainnetwork.NetNodeUUID

	// PrincipalUnitUUID describes the unique id of the principal unit for this
	// subordinate.
	PrincipalUnitUUID string
}

type SubordinateIAASUnitArg struct {
	SubordinateUnitArg
	domainstorage.CreateIAASUnitStorageArg
}

// UpdateCAASUnitParams contains parameters for updating a CAAS unit.
type UpdateCAASUnitParams struct {
	ProviderID     *string
	Address        *string
	Ports          *[]string
	AgentStatus    *status.StatusInfo[status.UnitAgentStatusType]
	WorkloadStatus *status.StatusInfo[status.WorkloadStatusType]
	K8sPodStatus   *status.StatusInfo[status.K8sPodStatusType]

	// FQDN, when set, is the stable, cluster-resolvable per-pod DNS name to
	// persist as the unit's network identity. It is currently only supplied
	// for controller units.
	FQDN *string
}

// K8sPodParams contains parameters for a unit k8s pod.
type K8sPodParams struct {
	ProviderID    string
	Address       *network.SpaceAddress
	AddressOrigin *network.Origin
	Ports         *[]string

	// FQDN, when set, is the stable, cluster-resolvable per-pod DNS name to
	// persist as the unit's network identity. It is currently only supplied
	// for controller units.
	FQDN *string
}

// CharmDownloadInfo contains parameters for downloading a charm.
type CharmDownloadInfo struct {
	CharmUUID    charm.ID
	Name         string
	SHA256       string
	DownloadInfo domaincharm.DownloadInfo
}

// ResolveCharmDownload contains parameters for resolving a charm download.
type ResolveCharmDownload struct {
	CharmUUID charm.ID
	SHA256    string
	SHA384    string
	Path      string
	Size      int64
}

// ResolveControllerCharmDownload contains parameters for resolving a charm
// download.
type ResolveControllerCharmDownload struct {
	SHA256 string
	SHA384 string
	Path   string
	Size   int64
}

// ResolvedCharmDownload contains parameters for a resolved charm download.
type ResolvedCharmDownload struct {
	ObjectStoreUUID objectstore.UUID
	ArchivePath     string
}

// ResolvedControllerCharmDownload contains parameters for a resolved controller
// charm download.
type ResolvedControllerCharmDownload struct {
	Charm           internalcharm.Charm
	ArchivePath     string
	ObjectStoreUUID objectstore.UUID
}

// RevisionUpdaterApplication is responsible for updating the revision of an
// application.
type RevisionUpdaterApplication struct {
	Name         string
	CharmLocator domaincharm.CharmLocator
	Origin       Origin
	NumUnits     int
}

// ApplicationConfig contains the configuration for the application config.
// This will include the charm config type.
type ApplicationConfig struct {
	// Type dictates the type of the config value. The value is derived from
	// the charm config.
	Type domaincharm.OptionType
	// Value can be nil, which indicates the config value is unset.
	Value *string
}

// AddApplicationConfig is used to update an application's config.
// Value is a string and not a pointer because it can't be unset.
type AddApplicationConfig struct {
	// Type dictates the type of the config value. The value is derived from
	// the charm config.
	Type domaincharm.OptionType
	// Value is the string representation of the config value.
	// It can't be nil because we use this type just to set config values.
	Value string
}

// ApplicationSettings contains the settings for an application.
type ApplicationSettings struct {
	Trust bool
}

// UpdateApplicationSettingsArg is the argument used to update an application's
// settings
type UpdateApplicationSettingsArg struct {
	Trust *bool
}

// ExposedEndpoint encapsulates the expose-related details of a particular
// application endpoint with respect to the sources (CIDRs or space IDs) that
// should be able to access the ports opened by the application charm for an
// endpoint.
type ExposedEndpoint struct {
	// A list of spaces that should be able to reach the opened ports
	// for an exposed application's endpoint.
	ExposeToSpaceIDs set.Strings
	// A list of CIDRs that should be able to reach the opened ports
	// for an exposed application's endpoint.
	ExposeToCIDRs set.Strings
}

// ImportUnitArg is used to import a unit.
type ImportUnitArg struct {
	UnitStatusArg
	UnitName        coreunit.Name
	Password        *PasswordInfo
	Constraints     constraints.Constraints
	WorkloadVersion string
}

// ImportIAASUnitArg is used to import a IAAS unit.
type ImportIAASUnitArg struct {
	ImportUnitArg
	Machine machine.Name
	// Principal contains the name of the units principal unit. If the unit is
	// not a subordinate, this field is empty.
	Principal coreunit.Name
}

// ImportCAASUnitArg is used to import a CAAS unit.
type ImportCAASUnitArg struct {
	ImportUnitArg
	K8sPod *K8sPod
}

// UnitAttributes contains parameters for exporting a unit.
type UnitAttributes struct {
	Life        life.Life
	ProviderID  string
	ResolveMode string
}

// K8sPodInfo contains information about a unit's k8s pod.
type K8sPodInfo struct {
	ProviderID network.Id
	Address    string
	Ports      []string
}

// InsertApplicationArgs contains arguments for importing an application to the
// model.
type InsertApplicationArgs struct {
	// ApplicationUUID is the unique identifier for the application.
	ApplicationUUID string
	// Charm is the charm to add to the application. This is required to
	// be able to add the application.
	Charm domaincharm.Charm
	// Platform contains the platform information for the application. The
	// operating system and architecture.
	Platform deployment.Platform
	// Channel contains the channel information for the application. The track,
	// risk and branch of the charm when it was downloaded from the charm store.
	Channel *deployment.Channel
	// Resources defines the list of resources to add to an application.
	// They should match all the resources defined in the Charm.
	Resources []AddApplicationResourceArg
	// Config contains the configuration for the application, overlaid on top
	// of the charm's default configuration.
	Config map[string]AddApplicationConfig
	// Settings contains the settings for the application. This includes the
	// trust setting.
	Settings ApplicationSettings
	// Scale contains the scale information for the application.
	Scale int
	// StartOrdinal is the first ordinal in the application's StatefulSet range.
	StartOrdinal int
	// StoragePoolKind holds a mapping of the kind of storage supported
	// by the named storage pool / provider type.
	StoragePoolKind map[string]internalstorage.StorageKind
	// EndpointBindings is a map to bind application endpoint by name to a
	// specific space. The default space is referenced by an empty key, if any.
	EndpointBindings map[string]network.SpaceName
	// StorageDirectives defines the list of storage directives to add to an
	// application during migration import. The Name values must match the
	// storage defined in the Charm. The pool is referenced by name and is
	// resolved to a storage pool UUID by the state layer.
	StorageDirectives []MigratingStorageDirectiveArg
}

// MigratingStorageDirectiveArg describes a storage directive to be inserted
// during migration import. Unlike [domainstorage.DirectiveArg], the storage
// pool is referenced by name; the state layer resolves it to a storage pool
// UUID.
type MigratingStorageDirectiveArg struct {
	// Name relates to the charm storage name definition and must match up.
	Name string

	// PoolName is the name of the storage pool the directive uses.
	PoolName string

	// Size defines the size of the storage directive in MiB.
	Size uint64

	// Count represents the number of storage instances that should be made for
	// this directive.
	Count uint32
}

// SetCharmParams contains the parameters for updating
// an application's charm and storage.
type SetCharmParams struct {
	// CharmOrigin contains the origin information for the new charm.
	CharmOrigin charm.Origin

	// CharmUpgradeOnError indicates whether the charm must be upgraded
	// even when on error.
	CharmUpgradeOnError bool

	// ForceBase allows a refresh to continue even if the requested base is
	// incompatible with the currently deployed application base.
	ForceBase bool

	// EndpointBindings is an operator-defined map of endpoint names to
	// space names that should be merged with any existing bindings.
	EndpointBindings map[string]network.SpaceName

	// StorageDirectiveOverrides is a map of storage names to storage directives to
	// update during the upgrade.
	StorageDirectiveOverrides map[string]ApplicationStorageDirectiveOverride

	// ResourceIDs contains destination-charm resource UUIDs keyed by resource
	// name. These resources remain pending until the charm change is committed.
	ResourceIDs map[string]resource.UUID
}

// SetCharmStateParams contains the parameters for updating
// an application's charm and storage in the state.
type SetCharmStateParams struct {
	// Channel contains the channel information for the application. The track,
	// risk and branch of the charm when it was downloaded from the charm store.
	Channel *deployment.Channel

	// Platform contains the platform information for the application. The
	// operating system and architecture.
	Platform *deployment.Platform

	// EndpointBindings is an operator-defined map of endpoint names to
	// space names that should be merged with any existing bindings.
	EndpointBindings map[string]network.SpaceName

	// StorageDirectivesToCreate contains storage directives that need to be
	// created based on the new charm's storage requirements.
	StorageDirectivesToCreate []domainstorage.DirectiveArg

	// StorageDirectivesToUpdate contains storage directives that need to be
	// applied based on the new charm's storage requirements.
	StorageDirectivesToUpdate []domainstorage.DirectiveArg

	// ReplacementResourceUUIDs contains pre-generated UUIDs keyed by resource
	// name for immutable replacements required by a charm change.
	ReplacementResourceUUIDs map[string]string

	// ResourceIDs contains destination-charm resource UUIDs keyed by resource
	// name to activate with the charm change.
	ResourceIDs map[string]string

	// RepositoryResourceUUIDs contains pre-generated UUIDs keyed by resource
	// name for destination-charm repository resource placeholders.
	RepositoryResourceUUIDs map[string]string
}

// ApplicationDetails contains details about an application.
type ApplicationDetails struct {
	UUID                   application.UUID
	Life                   life.Life
	Name                   string
	IsApplicationSynthetic bool
}

// ApplicationStorageDirectiveOverride represents override instructions in the
// application domain for application storage directives to alter the default
// values a new application will receive.
type ApplicationStorageDirectiveOverride struct {
	// Count is the number of storage instances to create for each unit. This
	// value must be greater or equal to the minimum defined by the charm. This
	// value must also be less or equal to the maximum defined by the charm.
	Count *uint32

	// PoolUUID defines the storage pool to use when provisioning storage for
	// this directive.
	PoolUUID *domainstorage.StoragePoolUUID

	// Size defines the size of the storage to provision as a minimum value in
	// MiB. What gets provisioned by the provider for each unit may be larger
	// then this value.
	Size *uint64
}

// UnitNameAndUUID pairs a unit name with its UUID.
type UnitNameAndUUID struct {
	Name coreunit.Name
	UUID coreunit.UUID
}

// AddUnitStorageOverride represents override instructions in the application
// domain for adding storage to a unit.
type AddUnitStorageOverride struct {
	// StoragePoolUUID is the storage pool UUID.
	StoragePoolUUID *domainstorage.StoragePoolUUID

	// SizeMiB is the size of the storage instance, in MiB.
	SizeMiB *uint64
}

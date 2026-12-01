// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package params

import (
	"time"

	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/devices"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/storage"
)

// ApplicationsDeploy holds the parameters for deploying one or more applications.
type ApplicationsDeploy struct {
	Applications []ApplicationDeploy `json:"applications"`
}

// CharmOrigin holds the parameters for the optional location of the source of
// the charm.
type CharmOrigin struct {
	// Source is where the charm came from, Local, CharmStore or CharmHub.
	Source string `json:"source"`
	Type   string `json:"type"`

	// ID is the CharmHub ID for this charm
	ID   string `json:"id"`
	Hash string `json:"hash,omitempty"`

	// Risk is the CharmHub channel risk, or the CharmStore channel value.
	Risk string `json:"risk,omitempty"`

	// Revision is the charm revision number.
	Revision *int    `json:"revision,omitzero"`
	Track    *string `json:"track,omitzero"`
	Branch   *string `json:"branch,omitzero"`

	Architecture string `json:"architecture,omitempty"`
	Base         Base   `json:"base,omitempty"`

	// InstanceKey is a unique string associated with the application. To
	// assist with keeping KPI data in charmhub, it must be the same for every
	// charmhub Refresh action related to an application. Create with the
	// charmhub.CreateInstanceKey method. LP: 1944582
	InstanceKey string `json:"instance-key,omitempty"`
}

// ApplicationDeploy holds the parameters for making the application Deploy
// call.
type ApplicationDeploy struct {
	ApplicationName  string                         `json:"application"`
	CharmURL         string                         `json:"charm-url"`
	CharmOrigin      *CharmOrigin                   `json:"charm-origin,omitzero"`
	Channel          string                         `json:"channel"`
	NumUnits         int                            `json:"num-units"`
	Config           map[string]string              `json:"config,omitempty"` // Takes precedence over yaml entries if both are present.
	ConfigYAML       string                         `json:"config-yaml"`
	Constraints      constraints.Value              `json:"constraints"`
	Placement        []*instance.Placement          `json:"placement,omitempty"`
	Policy           string                         `json:"policy,omitempty"`
	Storage          map[string]storage.Directive   `json:"storage,omitempty"`
	Devices          map[string]devices.Constraints `json:"devices,omitempty"`
	AttachStorage    []string                       `json:"attach-storage,omitempty"`
	EndpointBindings map[string]string              `json:"endpoint-bindings,omitempty"`
	Resources        map[string]string              `json:"resources,omitempty"`
	Force            bool
}

// ApplicationSetCharmV2 sets the charm for a given application.
type ApplicationSetCharmV2 struct {
	// ApplicationName is the name of the application to set the charm on.
	ApplicationName string `json:"application"`

	// Generation is the generation version that this
	// request will set the application charm for.
	Generation string `json:"generation"`

	// CharmURL is the new url for the charm.
	CharmURL string `json:"charm-url"`

	// CharmOrigin is the charm origin
	CharmOrigin *CharmOrigin `json:"charm-origin,omitzero"`

	// Channel is the charm store channel from which the charm came.
	Channel string `json:"channel"`

	// ConfigSettings is the charm settings to set during the upgrade.
	// This field is only understood by Application facade version 2
	// and greater.
	ConfigSettings map[string]string `json:"config-settings,omitempty"`

	// ConfigSettingsYAML is the charm settings in YAML format to set
	// during the upgrade. If this is non-empty, it will take precedence
	// over ConfigSettings. This field is only understood by Application
	// facade version 2
	ConfigSettingsYAML string `json:"config-settings-yaml,omitempty"`

	// Force forces the lxd profile validation overriding even if it's fails.
	Force bool `json:"force"`

	// ForceUnits forces the upgrade on units in an error state.
	ForceUnits bool `json:"force-units"`

	// ForceBase forces the use of the charm even if it doesn't match the
	// series of the unit.
	ForceBase bool `json:"force-base"`

	// ResourceIDs is a map of resource names to resource IDs to activate during
	// the upgrade.
	ResourceIDs map[string]string `json:"resource-ids,omitempty"`

	// StorageDirectives is a map of storage names to storage directives to
	// update during the upgrade.
	StorageDirectives map[string]StorageDirectives `json:"storage-directives,omitempty"`

	// EndpointBindings is a map of operator-defined endpoint names to
	// space names to be merged with any existing endpoint bindings. This
	// field is only understood by Application facade version 10 and greater.
	EndpointBindings map[string]string `json:"endpoint-bindings,omitempty"`
}

// ApplicationSetCharmV1 sets the charm for a given application.
type ApplicationSetCharmV1 struct {
	ApplicationSetCharmV2 `json:",inline"`

	// StorageDirectives is a map of storage names to storage directives to
	// update during the upgrade. This field is only understood by Application
	// facade version < 20. After that it is renamed to "storage-directives" on the wire.
	StorageDirectives map[string]StorageDirectives `json:"storage-constraints,omitempty"`
}

// ApplicationExpose holds the parameters for making the application Expose call.
type ApplicationExpose struct {
	ApplicationName string `json:"application"`

	// Expose parameters grouped by endpoint name. An empty ("") endpoint
	// name key represents all application endpoints. For compatibility
	// with pre 2.9 clients, if this field is empty, all opened ports
	// for the application will be exposed to 0.0.0.0/0.
	ExposedEndpoints map[string]ExposedEndpoint `json:"exposed-endpoints,omitempty"`
}

// ExposedEndpoint describes the spaces and/or CIDRs that should be able to
// reach the ports opened by an application for a particular endpoint.
type ExposedEndpoint struct {
	ExposeToSpaces []string `json:"expose-to-spaces,omitempty"`
	ExposeToCIDRs  []string `json:"expose-to-cidrs,omitempty"`
}

// ApplicationSet holds the parameters for an application Set
// command. Options contains the configuration data.
type ApplicationSet struct {
	ApplicationName string `json:"application"`

	// BranchName identifies the "in-flight" branch that this
	// request will set configuration for.
	BranchName string `json:"branch"`

	Options map[string]string `json:"options"`
}

// ApplicationUnset holds the parameters for an application Unset
// command. Options contains the option attribute names
// to unset.
type ApplicationUnset struct {
	ApplicationName string `json:"application"`

	// BranchName identifies the "in-flight" branch that this
	// request will unset configuration for.
	BranchName string `json:"branch"`

	Options []string `json:"options"`
}

// ApplicationGetArgs is used to request config for
// multiple application/generation pairs.
type ApplicationGetArgs struct {
	Args []ApplicationGet `json:"args"`
}

// ApplicationGet holds parameters for making the singular Get or GetCharmURLOrigin
// calls, and bulk calls to CharmConfig in the V9 API.
type ApplicationGet struct {
	ApplicationName string `json:"application"`

	// BranchName identifies the "in-flight" branch that this
	// request will retrieve application data for.
	BranchName string `json:"branch"`
}

// ApplicationGetResults holds results of the application Get call.
type ApplicationGetResults struct {
	Application       string            `json:"application"`
	Charm             string            `json:"charm"`
	CharmConfig       map[string]any    `json:"config"`
	ApplicationConfig map[string]any    `json:"application-config,omitempty"`
	Constraints       constraints.Value `json:"constraints"`
	Base              Base              `json:"base"`
	Channel           string            `json:"channel"`
	EndpointBindings  map[string]string `json:"endpoint-bindings,omitempty"`
}

// ConfigSetArgs holds the parameters for setting application and
// charm config values for specified applications.
type ConfigSetArgs struct {
	Args []ConfigSet
}

// ConfigSet holds the parameters for an application and charm
// config set command.
type ConfigSet struct {
	ApplicationName string `json:"application"`

	// Generation is the generation version that this request
	// will set application configuration for.
	Generation string `json:"generation"`

	Config     map[string]string `json:"config"`
	ConfigYAML string            `json:"config-yaml"`
}

// ApplicationConfigUnsetArgs holds the parameters for
// resetting application config values for specified applications.
type ApplicationConfigUnsetArgs struct {
	Args []ApplicationUnset
}

// ApplicationCharmRelations holds parameters for making the application CharmRelations call.
type ApplicationCharmRelations struct {
	ApplicationName string `json:"application"`
}

// ApplicationCharmRelationsResults holds the results of the application CharmRelations call.
type ApplicationCharmRelationsResults struct {
	CharmRelations []string `json:"charm-relations"`
}

// ApplicationUnexpose holds parameters for the application Unexpose call.
type ApplicationUnexpose struct {
	ApplicationName string `json:"application"`

	// A list of endpoints to unexpose. If empty, the entire application
	// will be unexposed.
	ExposedEndpoints []string `json:"exposed-endpoints"`
}

// ApplicationMetricCredential holds parameters for the SetApplicationCredentials call.
type ApplicationMetricCredential struct {
	ApplicationName   string `json:"application"`
	MetricCredentials []byte `json:"metrics-credentials"`
}

// ApplicationMetricCredentials holds multiple ApplicationMetricCredential parameters.
type ApplicationMetricCredentials struct {
	Creds []ApplicationMetricCredential `json:"creds"`
}

// ApplicationGetConfigResults holds the return values for application GetConfig.
type ApplicationGetConfigResults struct {
	Results []ConfigResult
}

// UpdateApplicationServiceArgs holds the parameters for
// updating application services.
type UpdateApplicationServiceArgs struct {
	Args []UpdateApplicationServiceArg `json:"args"`
}

// UpdateApplicationServiceArg holds parameters used to update
// an application's service definition for the cloud.
type UpdateApplicationServiceArg struct {
	ApplicationTag string    `json:"application-tag"`
	ProviderId     string    `json:"provider-id"`
	Addresses      []Address `json:"addresses"`
	Scale          *int      `json:"scale,omitzero"`
}

// ApplicationDestroy holds the parameters for making the deprecated
// Application.Destroy call.
type ApplicationDestroy struct {
	ApplicationName string `json:"application"`
}

// DestroyApplicationsParams holds bulk parameters for the
// Application.DestroyApplication call.
type DestroyApplicationsParamsV15 struct {
	Applications []DestroyApplicationParamsV15 `json:"applications"`
}

// DestroyApplicationsParams holds bulk parameters for the
// Application.DestroyApplication call.
type DestroyApplicationsParams struct {
	Applications []DestroyApplicationParams `json:"applications"`
}

// DestroyApplicationParamsV15 holds parameters for the
// Application.DestroyApplication call on the v15 facade.
type DestroyApplicationParamsV15 struct {
	// ApplicationTag holds the tag of the application to destroy.
	ApplicationTag string `json:"application-tag"`

	// DestroyStorage controls whether or not storage attached to
	// units of the application should be destroyed.
	DestroyStorage bool `json:"destroy-storage,omitzero"`

	// Force controls whether or not the destruction of an application
	// will be forced, i.e. ignore operational errors.
	Force bool `json:"force"`

	// MaxWait specifies the amount of time that each step in application removal
	// will wait before forcing the next step to kick-off. This parameter
	// only makes sense in combination with 'force' set to 'true'.
	MaxWait *time.Duration `json:"max-wait,omitzero"`
}

// DestroyApplicationParams holds parameters for the
// Application.DestroyApplication call.
type DestroyApplicationParams struct {
	// ApplicationTag holds the tag of the application to destroy.
	ApplicationTag string `json:"application-tag"`

	// DestroyStorage controls whether or not storage attached to
	// units of the application should be destroyed.
	DestroyStorage bool `json:"destroy-storage,omitzero"`

	// Force controls whether or not the destruction of an application
	// will be forced, i.e. ignore operational errors.
	Force bool `json:"force"`

	// MaxWait specifies the amount of time that each step in application removal
	// will wait before forcing the next step to kick-off. This parameter
	// only makes sense in combination with 'force' set to 'true'.
	MaxWait *time.Duration `json:"max-wait,omitzero"`

	// DryRun specifies whether this should perform this destroy
	// action or just return what this action will destroy
	DryRun bool `json:"dry-run,omitzero"`
}

// DestroyConsumedApplicationsParams holds bulk parameters for the
// Application.DestroyConsumedApplication call.
type DestroyConsumedApplicationsParams struct {
	Applications []DestroyConsumedApplicationParams `json:"applications"`
}

// DestroyConsumedApplicationParams holds the parameters for the
// RemoteApplication.Destroy call.
type DestroyConsumedApplicationParams struct {
	ApplicationTag string `json:"application-tag"`

	// Force controls whether or not the destruction process ignores
	// operational errors. When true, the process will ignore them.
	Force *bool `json:"force,omitzero"`

	// MaxWait specifies the amount of time that each step in application removal
	// will wait before forcing the next step to kick-off. This parameter
	// only makes sense in combination with 'force' set to 'true'.
	MaxWait *time.Duration `json:"max-wait,omitzero"`
}

// GetApplicationConstraints stores parameters for making the GetApplicationConstraints call.
type GetApplicationConstraints struct {
	ApplicationName string `json:"application"`
}

// ApplicationGetConstraintsResults holds the multiple return values for GetConstraints call.
type ApplicationGetConstraintsResults struct {
	Results []ApplicationConstraint `json:"results"`
}

// ApplicationConstraint holds the constraints value for a single application, or
// an error for trying to get it.
type ApplicationConstraint struct {
	Constraints constraints.Value `json:"constraints"`
	Error       *Error            `json:"error,omitzero"`
}

// DestroyApplicationResults contains the results of a DestroyApplication
// API request.
type DestroyApplicationResults struct {
	Results []DestroyApplicationResult `json:"results,omitempty"`
}

// DestroyApplicationResult contains one of the results of a
// DestroyApplication API request.
type DestroyApplicationResult struct {
	Error *Error                  `json:"error,omitzero"`
	Info  *DestroyApplicationInfo `json:"info,omitzero"`
}

// DestroyApplicationInfo contains information related to the removal of
// an application.
type DestroyApplicationInfo struct {
	// DetachedStorage is the tags of storage instances that will be
	// detached from the application's units, and will remain in the
	// model after the units are removed.
	DetachedStorage []Entity `json:"detached-storage,omitempty"`

	// DestroyedStorage is the tags of storage instances that will be
	// destroyed as a result of destroying the application.
	DestroyedStorage []Entity `json:"destroyed-storage,omitempty"`

	// DestroyedUnits is the tags of units that will be destroyed
	// as a result of destroying the application.
	DestroyedUnits []Entity `json:"destroyed-units,omitempty"`
}

// ScaleApplicationsParams holds bulk parameters for the Application.ScaleApplication call.
type ScaleApplicationsParams struct {
	Applications []ScaleApplicationParams `json:"applications"`
}

// ScaleApplicationsParamsV2 holds bulk parameters for the Application.ScaleApplication call.
type ScaleApplicationsParamsV2 struct {
	Applications []ScaleApplicationParamsV2 `json:"applications"`
}

// ScaleApplicationParams holds parameters for the Application.ScaleApplication call.
type ScaleApplicationParams struct {
	// ApplicationTag holds the tag of the application to scale.
	ApplicationTag string `json:"application-tag"`

	// Scale is the number of units which should be running.
	Scale int `json:"scale"`

	// Scale is the number of units which should be added/removed from the existing count.
	ScaleChange int `json:"scale-change,omitzero"`

	// Force controls whether or not scaling of an application
	// will be forced, i.e. ignore operational errors.
	Force bool `json:"force"`
}

// ScaleApplicationParamsV2 holds parameters for the Application.ScaleApplication call.
// V2 support attach storage.
type ScaleApplicationParamsV2 struct {
	// ApplicationTag holds the tag of the application to scale.
	ApplicationTag string `json:"application-tag"`

	// Scale is the number of units which should be running.
	Scale int `json:"scale"`

	// Scale is the number of units which should be added/removed from the existing count.
	ScaleChange int `json:"scale-change,omitzero"`

	// Force controls whether or not scaling of an application
	// will be forced, i.e. ignore operational errors.
	Force bool `json:"force"`

	// AttachStorage contains IDs of existing storage that should be
	// attached to the application unit that will be deployed. This
	// may be non-empty only if NumUnits is 1.
	AttachStorage []string `json:"attach-storage,omitempty"`
}

// ScaleApplicationResults contains the results of a ScaleApplication
// API request.
type ScaleApplicationResults struct {
	Results []ScaleApplicationResult `json:"results,omitempty"`
}

// ScaleApplicationResult contains one of the results of a
// ScaleApplication API request.
type ScaleApplicationResult struct {
	Error *Error                `json:"error,omitzero"`
	Info  *ScaleApplicationInfo `json:"info,omitzero"`
}

// ScaleApplicationInfo contains information related to the scaling of
// an application.
type ScaleApplicationInfo struct {
	// Scale is the number of units which should be running.
	Scale int `json:"num-units"`
}

// ApplicationResult holds an application info.
// NOTE: we should look to combine ApplicationResult and ApplicationInfo.
type ApplicationResult struct {
	Tag              string                     `json:"tag"`
	Charm            string                     `json:"charm,omitempty"`
	Base             Base                       `json:"base,omitempty"`
	Channel          string                     `json:"channel,omitempty"`
	Constraints      constraints.Value          `json:"constraints,omitempty"`
	Principal        bool                       `json:"principal"`
	Exposed          bool                       `json:"exposed"`
	Remote           bool                       `json:"remote"`
	Life             string                     `json:"life"`
	EndpointBindings map[string]string          `json:"endpoint-bindings,omitempty"`
	ExposedEndpoints map[string]ExposedEndpoint `json:"exposed-endpoints,omitempty"`
}

// ApplicationInfoResults holds an application info result or a retrieval error.
type ApplicationInfoResult struct {
	Result *ApplicationResult `json:"result,omitzero"`
	Error  *Error             `json:"error,omitzero"`
}

// ApplicationInfoResults holds applications associated with entities.
type ApplicationInfoResults struct {
	Results []ApplicationInfoResult `json:"results"`
}

// RelationData holds information about a unit's relation.
type RelationData struct {
	InScope  bool           `yaml:"in-scope"`
	UnitData map[string]any `yaml:"data"`
}

// EndpointRelationData holds information about a relation to a given endpoint.
type EndpointRelationData struct {
	RelationId       int                     `json:"relation-id"`
	Endpoint         string                  `json:"endpoint"`
	CrossModel       bool                    `json:"cross-model"`
	RelatedEndpoint  string                  `json:"related-endpoint"`
	ApplicationData  map[string]any          `yaml:"application-relation-data"`
	UnitRelationData map[string]RelationData `json:"unit-relation-data"`
}

// UnitResult holds unit info.
type UnitResult struct {
	Tag             string                 `json:"tag"`
	WorkloadVersion string                 `json:"workload-version"`
	Machine         string                 `json:"machine,omitempty"`
	OpenedPorts     []string               `json:"opened-ports"`
	PublicAddress   string                 `json:"public-address,omitempty"`
	Charm           string                 `json:"charm"`
	Leader          bool                   `json:"leader,omitzero"`
	Life            string                 `json:"life,omitempty"`
	RelationData    []EndpointRelationData `json:"relation-data,omitempty"`

	// The following are for CAAS models.
	ProviderId string `json:"provider-id,omitempty"`
	Address    string `json:"address,omitempty"`
}

// UnitInfoResults holds an unit info result or a retrieval error.
type UnitInfoResult struct {
	Result *UnitResult `json:"result,omitzero"`
	Error  *Error      `json:"error,omitzero"`
}

// UnitInfoResults holds units associated with entities.
type UnitInfoResults struct {
	Results []UnitInfoResult `json:"results"`
}

// ExposeInfoResults the expose info for a list of applications.
type ExposeInfoResults struct {
	Results []ExposeInfoResult `json:"results"`
}

// ExposeInfoResult holds the result of a GetExposeInfo call.
type ExposeInfoResult struct {
	Error *Error `json:"error,omitzero"`

	Exposed bool `json:"exposed,omitzero"`

	// Expose parameters grouped by endpoint name. An empty ("") endpoint
	// name key represents all application endpoints. For compatibility
	// with pre 2.9 clients, if this field is empty, all opened ports
	// for the application will be exposed to 0.0.0.0/0.
	ExposedEndpoints map[string]ExposedEndpoint `json:"exposed-endpoints,omitempty"`
}

// DeployFromRepositoryArgs holds arguments for multiple charms
// to be deployed.
type DeployFromRepositoryArgs struct {
	Args []DeployFromRepositoryArg
}

// DeployFromRepositoryArg is all data required to deploy a
// charm from a repository.
type DeployFromRepositoryArg struct {
	// CharmName is a string identifying the name of the thing to deploy.
	// Required.
	CharmName string

	// ApplicationName is the name to give the application. Optional. By
	// default, the charm name and the application name will be the same.
	ApplicationName string

	// AttachStorage contains IDs of existing storage that should be
	// attached to the application unit that will be deployed. This
	// may be non-empty only if NumUnits is 1.
	AttachStorage []string

	// Base describes the OS base intended to be used by the charm.
	Base *Base `json:"base,omitzero"`

	// Channel is the channel in the repository to deploy from.
	// This is an optional value. Required if revision is provided.
	// Defaults to “stable” if not defined nor required.
	Channel *string `json:"channel,omitzero"`

	// ConfigYAML is a string that overrides the default config.yml.
	ConfigYAML string

	// Cons contains constraints on where units of this application
	// may be placed.
	Cons constraints.Value

	// Devices contains Constraints specifying how devices should be
	// handled.
	Devices map[string]devices.Constraints

	// DryRun just shows what the deploy would do, including finding the
	// charm; determining version, channel and base to use; validation
	// of the config. Does not actually download or deploy the charm.
	DryRun bool

	// EndpointBindings
	EndpointBindings map[string]string `json:"endpoint-bindings,omitempty"`

	// Force can be set to true to bypass any checks for charm-specific
	// requirements ("assumes" sections in charm metadata, supported series,
	// LXD profile allow list)
	Force bool `json:"force,omitzero"`

	// NumUnits is the number of units to deploy. Defaults to 1 if no
	// value provided. Synonymous with scale for kubernetes charms.
	NumUnits *int `json:"num-units,omitzero"`

	// Placement directives define on which machines the unit(s) must be
	// created.
	Placement []*instance.Placement

	// Revision is the charm revision number. Requires the channel
	// be explicitly set.
	Revision *int `json:"revision,omitzero"`

	// Resources is a collection of resource names for the
	// application, with the value being the revision of the
	// resource to use if default revision is not desired.
	Resources map[string]string `json:"resources,omitempty"`

	// Storage contains Directives specifying how storage should be
	// handled.
	Storage map[string]storage.Directive `json:"storage"`

	//  Trust allows charm to run hooks that require access credentials
	Trust bool
}

type DeployFromRepositoryResults struct {
	Results []DeployFromRepositoryResult
}

// DeployFromRepositoryResult contains the result of deploying
// a repository charm.
type DeployFromRepositoryResult struct {
	// Errors holds errors accumulated during validation of
	// deployment, or errors during deployment
	Errors []*Error

	// Info
	Info DeployFromRepositoryInfo

	// PendingResourceUploads returns a collection of data
	// required to upload a specific resource for this charm.
	// Deploy will validate the resource request against the
	// charm, but not the upload data. Only resources indicated
	// as local upload will be included. They have already been
	// added as Pending.
	PendingResourceUploads []*PendingResourceUpload
}

// DeployFromRepositoryInfo describes the charm deployed.
type DeployFromRepositoryInfo struct {
	// Architecture is the architecture used to deploy the charm.
	Architecture string `json:"architecture"`
	// Base is the base used to deploy the charm.
	Base Base `json:"base,omitempty"`
	// Channel is a string representation of the channel used to
	// deploy the charm.
	Channel string `json:"channel"`
	// EffectiveChannel is the channel actually deployed from as determined
	// by the charmhub response.
	EffectiveChannel *string `json:"effective-channel,omitzero"`
	// Is the name of the application deployed. This may vary from
	// the charm name provided if differs in the metadata.yaml and
	// no provided on the cli.
	Name string `json:"name"`
	// Revision is the revision of the charm deployed.
	Revision int `json:"revision"`
	// Warnings holds advisory, non-blocking messages about the deployment
	// (e.g. a charm/model-type mismatch) for the client to surface to the user.
	Warnings []string `json:"warnings,omitempty"`
}

// PendingResourceUpload holds data required to upload a
// local resource if required.
type PendingResourceUpload struct {
	// Name is the name of the resource.
	Name string

	// Filename is the name of the file as it exists on disk.
	// Sometimes referred to as the path.
	Filename string

	// Type of the resource, a string matching one of the resource.Type
	Type string
}

// ApplicationStorageGetResult holds the storage constraints and any
// error information for a single application.
type ApplicationStorageGetResult struct {
	StorageConstraints map[string]StorageDirectives `json:"storage-constraints"`
	Error              *Error
}

// ApplicationStorageGetResults aggregates the per-application results
// for a bulk storage get request. The number and order of results should match
// the number and order of input entities.
type ApplicationStorageGetResults struct {
	Results []ApplicationStorageGetResult `json:"results"`
}

// ApplicationStorageUpdateRequest defines the parameters for updating
// storage constraints on one or more applications in bulk.
type ApplicationStorageUpdateRequest struct {
	ApplicationStorageUpdates []ApplicationStorageUpdate `json:"storage-updates"`
}

// ApplicationStorageUpdate holds the desired storage constraint
// updates for a single application.
type ApplicationStorageUpdate struct {
	ApplicationTag string `json:"application-tag"`

	// Holds the application storage constraints where the key is the storage name.
	StorageDirectives map[string]StorageDirectives `json:"storage-constraints"`
}

// ApplicationStorageDirectivesQuery specifies an application, and an optional
// storage name, whose persisted storage directives should be retrieved.
type ApplicationStorageDirectivesQuery struct {
	ApplicationName string `json:"application"`
	StorageName     string `json:"storage-name,omitempty"`
}

// ApplicationStorageDirectivesArgs holds bulk queries for reading application
// storage directives.
type ApplicationStorageDirectivesArgs struct {
	Args []ApplicationStorageDirectivesQuery `json:"args"`
}

// ApplicationStorageDirective describes a persisted storage directive for a
// named storage definition on an application's current charm.
type ApplicationStorageDirective struct {
	Name    string `json:"name"`
	Pool    string `json:"pool"`
	SizeMiB uint64 `json:"size"`
	Count   uint32 `json:"count"`
}

// ApplicationStorageDirectivesResult holds the storage directives or error for
// a single query.
type ApplicationStorageDirectivesResult struct {
	Directives []ApplicationStorageDirective `json:"directives,omitempty"`
	Error      *Error                        `json:"error,omitzero"`
}

// ApplicationStorageDirectivesResults aggregates per-query results in input
// order.
type ApplicationStorageDirectivesResults struct {
	Results []ApplicationStorageDirectivesResult `json:"results"`
}

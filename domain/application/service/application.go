// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"maps"
	"strconv"

	"github.com/juju/collections/set"
	"github.com/juju/collections/transform"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	coreconstraints "github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/devices"
	coreerrors "github.com/juju/juju/core/errors"
	corelife "github.com/juju/juju/core/life"
	coremachine "github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/os/ostype"
	"github.com/juju/juju/core/resource"
	"github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/trace"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/application/internal"
	"github.com/juju/juju/domain/application/service/storage"
	"github.com/juju/juju/domain/constraints"
	"github.com/juju/juju/domain/deployment"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/life"
	objectstoreerrors "github.com/juju/juju/domain/objectstore/errors"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/uuid"
)

// ApplicationState describes retrieval and persistence methods for
// applications.
type ApplicationState interface {
	// GetApplicationName returns the name of the specified application.
	// The following errors may be returned:
	// - [applicationerrors.ApplicationNotFound] if the application does not exist
	GetApplicationName(context.Context, coreapplication.UUID) (string, error)

	// GetApplicationInfo returns the deployed name, charm revision and
	// followed channel for the specified application.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationInfo(context.Context, coreapplication.UUID) (application.ApplicationInfo, error)

	// GetApplicationUUIDByName returns the application UUID for the named
	// application.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationUUIDByName(ctx context.Context, name string) (coreapplication.UUID, error)

	// CreateIAASApplication creates an application. Returns the application UUID,
	// along with any machine names created.
	CreateIAASApplication(
		context.Context,
		string,
		application.AddIAASApplicationArg,
		[]application.AddIAASUnitArg,
	) (coreapplication.UUID, []coremachine.Name, error)

	// CreateCAASApplication creates an application, returning an error
	// satisfying [applicationerrors.ApplicationAlreadyExists] if the
	// application already exists. If returns as error satisfying
	// [applicationerrors.CharmNotFound] if the charm for the application is not
	// found.
	CreateCAASApplication(context.Context, string, application.AddCAASApplicationArg, []application.AddCAASUnitArg) (coreapplication.UUID, error)

	// UpsertK8sService updates the cloud service for the specified application.
	// The following errors may be returned:
	// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
	UpsertK8sService(ctx context.Context, appName, providerID string, args internal.UpsertK8sServiceArgs) error

	// DeleteK8sServiceAddresses deletes an application's Service addresses after
	// the provider reports that the Service no longer exists.
	// An application without a recorded Service is a no-op.
	DeleteK8sServiceAddresses(ctx context.Context, appUUID string) error

	// SetApplicationHasK8sResources records that the provisioner is managing
	// k8s resources for the given application. This blocks removal until
	// cleared.
	// The following errors may be returned:
	// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
	SetApplicationHasK8sResources(ctx context.Context, appUUID coreapplication.UUID) error

	// DeleteAppHasK8sResourcesEntry records that the provisioner has
	// finished managing k8s resources for the given application, unblocking
	// removal. It is a no-op if no entry exists for the application.
	DeleteAppHasK8sResourcesEntry(ctx context.Context, appUUID coreapplication.UUID) error

	// IsSubordinateApplication returns true if the application is a subordinate
	// application.
	IsSubordinateApplication(context.Context, coreapplication.UUID) (bool, error)

	// IsUnitlessApplication returns whether the application's charm is unitless.
	// It returns [applicationerrors.ApplicationNotFound] if the application
	// does not exist.
	IsUnitlessApplication(ctx context.Context, appUUID string) (bool, error)

	// IsUnitlessApplicationByName returns whether the named application's charm
	// is unitless. It returns [applicationerrors.ApplicationNotFound] if the
	// application does not exist.
	IsUnitlessApplicationByName(ctx context.Context, appName string) (bool, error)

	// GetApplicationScaleState looks up the scale state of the specified
	// application, returning an error satisfying
	// [applicationerrors.ApplicationNotFound] if the application is not found.
	GetApplicationScaleState(context.Context, coreapplication.UUID) (application.ScaleState, error)

	// GetApplicationUnitLife returns the life values for the specified units of
	// the given application. The supplied ids may belong to a different
	// application; the application name is used to filter.
	GetApplicationUnitLife(ctx context.Context, appName string, unitUUIDs ...coreunit.UUID) (map[string]int, error)

	// GetApplicationLife looks up the life of the specified application,
	// returning an error satisfying
	// [applicationerrors.ApplicationNotFound] if the application is not
	// found.
	GetApplicationLife(ctx context.Context, appUUID coreapplication.UUID) (life.Life, error)

	// GetApplicationLifeByName looks up the life of the specified application,
	// returning an error satisfying
	// [applicationerrors.ApplicationNotFound] if the application is not
	// found.
	GetApplicationLifeByName(ctx context.Context, appName string) (coreapplication.UUID, life.Life, error)

	// GetApplicationDetails returns the application details for the given
	// appUUID. This includes the life status and the name of the application.
	// Returns an error satisfying [applicationerrors.ApplicationNotFound] if
	// the application does not exist.
	GetApplicationDetails(ctx context.Context, appUUID coreapplication.UUID) (application.ApplicationDetails, error)

	// GetApplicationDetailsByName returns the application details for the given
	// application name. This includes the UUID, life status, name, and whether
	// the application is synthetic.
	// Returns an error satisfying [applicationerrors.ApplicationNotFound] if
	// the application does not exist.
	GetApplicationDetailsByName(ctx context.Context, name string) (application.ApplicationDetails, error)

	// CheckApplicationsForMigration checks that all applications are ready
	// for migration. All applications and units in the model are alive and no
	// units are in the process of upgrading.
	// The following errors may be returned:
	// - [applicationerrors.ApplicationNotAlive] if any applications are not alive.
	// - [applicationerrors.UnitNotAlive] if any units are not alive.
	// - [applicationerrors.UnitUpgrading] if any units are still upgrading.
	CheckApplicationsForMigration(context.Context) error

	// SetApplicationScalingState sets the scaling details for the given caas
	// application Scale is optional and is only set if not nil.
	SetApplicationScalingState(ctx context.Context, appName string, targetScale int, scaling bool) error

	// SetApplicationScalingStateWithStart sets the scaling details for the
	// given CAAS application including the start ordinal for the StatefulSet.
	// The startOrdinal defines the lowest ordinal index that the StatefulSet
	// should use. This shifts upward when a lower-indexed unit is removed to
	// prevent stale ordinals from being reused (e.g. after removing unit 0
	// from {0,1,2}, the start ordinal becomes 1 so the range is {1,2,3}).
	SetApplicationScalingStateWithStart(ctx context.Context, appName string, targetScale, startOrdinal int, scaling bool) error

	// SetDesiredApplicationScale updates the desired scale of the specified
	// application.
	SetDesiredApplicationScale(context.Context, coreapplication.UUID, int) error

	// UpdateApplicationScale updates the desired scale of an application by a
	// delta.
	// If the resulting scale is less than zero, an error satisfying
	// [applicationerrors.ScaleChangeInvalid] is returned.
	UpdateApplicationScale(ctx context.Context, appUUID coreapplication.UUID, currentScale, delta int) (int, error)

	// GetCharmByApplicationUUID returns the charm, charm origin and charm
	// platform for the specified application UUID.
	//
	// If the application does not exist, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetCharmByApplicationUUID(context.Context, coreapplication.UUID) (charm.Charm, error)

	// GetCharmIDByApplicationName returns a charm ID by application name. It
	// returns an error if the charm can not be found by the name. This can also
	// be used as a cheap way to see if a charm exists without needing to load
	// the charm metadata.
	GetCharmIDByApplicationName(context.Context, string) (corecharm.ID, error)

	// GetCharmIDByUnitName returns the charm ID for the charm the named unit is
	// currently running. It returns an error if the unit can not be found. This
	// can also be used as a cheap way to see if a unit exists without needing to
	// load the charm metadata.
	GetCharmIDByUnitName(context.Context, coreunit.Name) (corecharm.ID, error)

	// SetApplicationCharm sets a new charm for the specified application using
	// the provided parameters and validates changes.
	SetApplicationCharm(ctx context.Context, appUUID coreapplication.UUID, charmID corecharm.ID, params application.SetCharmStateParams) error

	// GetApplicationUUIDByUnitName returns the application UUID for the named unit,
	// returning an error satisfying [applicationerrors.UnitNotFound] if the
	// unit doesn't exist.
	GetApplicationUUIDByUnitName(ctx context.Context, name coreunit.Name) (coreapplication.UUID, error)

	// GetApplicationUUIDAndNameByUnitName returns the application UUID and name for
	// the named unit, returning an error satisfying
	// [applicationerrors.UnitNotFound] if the unit doesn't exist.
	GetApplicationUUIDAndNameByUnitName(ctx context.Context, name coreunit.Name) (coreapplication.UUID, string, error)

	// GetCharmModifiedVersion looks up the charm modified version of the given
	// application. Returns [applicationerrors.ApplicationNotFound] if the
	// application is not found.
	GetCharmModifiedVersion(ctx context.Context, id coreapplication.UUID) (int, error)

	// GetApplicationsWithPendingCharmsFromUUIDs returns the applications
	// with pending charms for the specified UUIDs. If the application has a
	// different status, it's ignored.
	GetApplicationsWithPendingCharmsFromUUIDs(ctx context.Context, uuids []coreapplication.UUID) ([]coreapplication.UUID, error)

	// GetAsyncCharmDownloadInfo reserves the charm download for the specified
	// application, returning an error satisfying
	// [applicationerrors.AlreadyDownloadingCharm] if the application is already
	// downloading a charm.
	GetAsyncCharmDownloadInfo(ctx context.Context, appUUID coreapplication.UUID) (application.CharmDownloadInfo, error)

	// ResolveCharmDownload resolves the charm download for the specified
	// application, updating the charm with the specified charm information.
	ResolveCharmDownload(ctx context.Context, charmID corecharm.ID, info application.ResolvedCharmDownload) error

	// GetApplicationsForRevisionUpdater returns all the applications for the
	// revision updater. This will only return charmhub charms, for applications
	// that are alive.
	// This will return an empty slice if there are no applications.
	GetApplicationsForRevisionUpdater(ctx context.Context) ([]application.RevisionUpdaterApplication, error)

	// GetCharmConfigByApplicationUUID returns the charm config for the
	// specified application UUID.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	// If the charm for the application does not exist, an error satisfying
	// [applicationerrors.CharmNotFoundError] is returned.
	GetCharmConfigByApplicationUUID(ctx context.Context, appUUID coreapplication.UUID) (corecharm.ID, charm.Config, error)

	// GetApplicationConfigAndSettings returns the application config and
	// settings attributes for the application UUID.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationConfigAndSettings(ctx context.Context, appUUID coreapplication.UUID) (
		map[string]application.ApplicationConfig,
		application.ApplicationSettings,
		error,
	)

	// GetApplicationConfigWithDefaults returns the application config attributes
	// for the configuration, or their charm default if the config attribute is not
	// set.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationConfigWithDefaults(ctx context.Context, appUUID coreapplication.UUID) (
		map[string]application.ApplicationConfig,
		error,
	)

	// GetApplicationTrustSetting returns the application trust setting.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationTrustSetting(ctx context.Context, appUUID coreapplication.UUID) (bool, error)

	// UpdateApplicationConfigAndSettings sets the application config attributes
	// using the configuration, and sets the trust setting as part of the
	// application.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	UpdateApplicationConfigAndSettings(
		ctx context.Context,
		appUUID coreapplication.UUID,
		config map[string]application.AddApplicationConfig,
		settings application.UpdateApplicationSettingsArg,
	) error

	// UnsetApplicationConfigKeys removes the specified keys from the application
	// config. If the key does not exist, it is ignored.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	UnsetApplicationConfigKeys(ctx context.Context, appUUID coreapplication.UUID, keys []string) error

	// GetApplicationConfigHash returns the SHA256 hash of the application config
	// for the specified application UUID.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationConfigHash(ctx context.Context, appUUID coreapplication.UUID) (string, error)

	// InitialWatchStatementUnitLife returns the initial namespace query for the
	// application unit life watcher.
	InitialWatchStatementUnitLife(appName string) (string, eventsource.NamespaceQuery)

	// InitialWatchStatementApplicationsWithPendingCharms returns the initial
	// namespace query for the applications with pending charms watcher.
	InitialWatchStatementApplicationsWithPendingCharms() (string, eventsource.NamespaceQuery)

	// InitialWatchStatementApplicationConfigHash returns the initial namespace
	// query for the application config hash watcher.
	InitialWatchStatementApplicationConfigHash(appName string) (string, eventsource.NamespaceQuery)

	// InitialWatchStatementUnitAddressesHash returns the initial namespace query
	// for the unit addresses hash watcher as well as the tables to be watched
	// (ip_address and application_endpoint)
	InitialWatchStatementUnitAddressesHash(appUUID coreapplication.UUID, netNodeUUID string) (string, string, eventsource.NamespaceQuery)

	// InitialWatchStatementUnitInsertDeleteOnNetNode returns the initial namespace
	// query for unit insert and delete events on a specific net node, as well as
	// the watcher namespace to watch.
	InitialWatchStatementUnitInsertDeleteOnNetNode(netNodeUUID string) (string, eventsource.NamespaceQuery)

	// InitialWatchStatementApplications returns the initial namespace
	// query for applications events, as well as the watcher namespace to watch.
	InitialWatchStatementApplications() (string, eventsource.NamespaceQuery)

	// GetAddressesHash returns the sha256 hash of the application unit and cloud
	// service (if any) addresses along with the associated endpoint bindings.
	GetAddressesHash(ctx context.Context, appUUID coreapplication.UUID, netNodeUUID string) (string, error)

	// GetNetNodeUUIDByUnitName returns the net node UUID for the named unit or the
	// cloud service associated with the unit's application. This method is meant
	// to be used in the WatchUnitAddressesHash watcher as a filter for ip address
	// changes.
	//
	// If the unit does not exist an error satisfying
	// [applicationerrors.UnitNotFound] will be returned.
	GetNetNodeUUIDByUnitName(ctx context.Context, name coreunit.Name) (string, error)

	// GetApplicationConstraints returns the application constraints for the
	// specified application UUID.
	// Empty constraints are returned if no constraints exist for the given
	// application UUID.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationConstraints(ctx context.Context, appUUID coreapplication.UUID) (constraints.Constraints, error)

	// SetApplicationConstraints sets the application constraints for the
	// specified application UUID.
	// This method overwrites the full constraints on every call.
	// If invalid constraints are provided (e.g. invalid container type or
	// non-existing space), a [applicationerrors.InvalidApplicationConstraints]
	// error is returned.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	SetApplicationConstraints(ctx context.Context, appUUID coreapplication.UUID, cons constraints.Constraints) error

	// GetApplicationCharmOrigin returns the platform and channel for the
	// specified application UUID.
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationCharmOrigin(ctx context.Context, appUUID coreapplication.UUID) (application.CharmOrigin, error)

	// NamespaceForWatchApplication returns the namespace identifier
	// for application watchers.
	NamespaceForWatchApplication() string

	// NamespaceForWatchApplicationConfig returns the namespace string identifier
	// for application configuration changes.
	NamespaceForWatchApplicationConfig() string

	// NamespaceForWatchApplicationSetting returns the namespace string identifier
	// for application setting changes.
	NamespaceForWatchApplicationSetting() string

	// NamespaceForWatchApplicationScale returns the namespace identifier
	// for application scale change watchers.
	NamespaceForWatchApplicationScale() string

	// IsApplicationExposed returns whether the provided application is exposed or
	// not.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	IsApplicationExposed(ctx context.Context, appUUID coreapplication.UUID) (bool, error)

	// NamespaceForWatchApplicationExposed returns the namespace identifier
	// for application exposed endpoints changes. The first return value is the
	// namespace for the application exposed endpoints to spaces table, and the
	// second is the namespace for the application exposed endpoints to CIDRs
	// table.
	NamespaceForWatchApplicationExposed() (string, string)

	// NamespaceForWatchUnitForLegacyUniter returns the namespace identifiers
	// for unit changes needed for the uniter. The first return value is the
	// namespace for the unit's inherent properties, the second is the namespace
	// of unit principals (used to watch for changes in subordinates), and the
	// third is the namespace for the unit's resolved mode.
	NamespaceForWatchUnitForLegacyUniter() (string, string, string)

	// GetAllEndpointBindings returns the all endpoint bindings for the model, where
	// endpoints are indexed by the application UUID for the application which they
	// belong to.
	GetAllEndpointBindings(context.Context) (map[string]map[string]string, error)

	// GetApplicationEndpointBindings returns the mapping for each endpoint name and
	// the space ID it is bound to (or empty if unspecified). When no bindings are
	// stored for the application, defaults are returned.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetApplicationEndpointBindings(context.Context, coreapplication.UUID) (map[string]string, error)

	// GetApplicationsBoundToSpace returns the names of the applications bound to
	// the given space.
	GetApplicationsBoundToSpace(context.Context, string) ([]string, error)

	// GetApplicationEndpointNames returns the names of the endpoints for the given
	// application.
	// The following errors may be returned:
	//   - [applicationerrors.ApplicationNotFound] is returned if the application
	//     doesn't exist.
	GetApplicationEndpointNames(context.Context, coreapplication.UUID) ([]string, error)

	// MergeApplicationEndpointBindings merge the provided bindings into the bindings
	// for the specified application.
	// The following errors may be returned:
	// - [applicationerrors.ApplicationNotFound] if the application does not exist
	MergeApplicationEndpointBindings(ctx context.Context, appUUID string, bindings map[string]string, force bool) error

	// NamespaceForWatchNetNodeAddress returns the namespace identifier for
	// net node address changes, which is the ip_address table.
	NamespaceForWatchNetNodeAddress() string

	// GetExposedEndpoints returns map where keys are endpoint names (or the ""
	// value which represents all endpoints) and values are ExposedEndpoint
	// instances that specify which sources (spaces or CIDRs) can access the
	// opened ports for each endpoint once the application is exposed.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	GetExposedEndpoints(ctx context.Context, appUUID coreapplication.UUID) (map[string]application.ExposedEndpoint, error)

	// GetAllExposedEndpoints returns all exposed endpoints in the model,
	// grouped by application name and endpoint name.
	GetAllExposedEndpoints(ctx context.Context) (map[string]map[string]application.ExposedEndpoint, error)

	// UnsetExposeSettings removes the expose settings for the provided list of
	// endpoint names. If the resulting exposed endpoints map for the application
	// becomes empty after the settings are removed, the application will be
	// automatically unexposed.
	// If the provided set of endpoints is empty, all exposed endpoints of the
	// application will be removed.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	UnsetExposeSettings(ctx context.Context, appUUID coreapplication.UUID, exposedEndpoints set.Strings) error

	// MergeExposeSettings marks the application as exposed and merges the provided
	// ExposedEndpoint details into the current set of expose settings. The merge
	// operation will overwrite expose settings for each existing endpoint name.
	//
	// If no application is found, an error satisfying
	// [applicationerrors.ApplicationNotFound] is returned.
	MergeExposeSettings(ctx context.Context, appUUID coreapplication.UUID, exposedEndpoints map[string]application.ExposedEndpoint) error

	// EndpointsExist returns an error satisfying
	// [applicationerrors.EndpointNotFound] if any of the provided endpoints do not
	// exist.
	EndpointsExist(ctx context.Context, appUUID coreapplication.UUID, endpoints set.Strings) error

	// SpacesExist returns an error satisfying [networkerrors.SpaceNotFound] if any
	// of the provided spaces do not exist.
	SpacesExist(ctx context.Context, spaceUUIDs set.Strings) error

	// GetDeviceConstraints returns the device constraints for an application.
	GetDeviceConstraints(ctx context.Context, appUUID coreapplication.UUID) (map[string]devices.Constraints, error)

	// ShouldAllowCharmUpgradeOnError indicates if the units of an application
	// should upgrade to the latest version of the application charm even if
	// they are in error state.
	//
	// An error satisfying [applicationerrors.ApplicationNotFound]
	// is returned if the application doesn't exist.
	ShouldAllowCharmUpgradeOnError(ctx context.Context, appName string) (bool, error)

	// IsControllerApplication returns true when the application is the controller.
	IsControllerApplication(ctx context.Context, appUUID coreapplication.UUID) (bool, error)

	// GetMachinesForApplication returns the names of the machines which have a unit.
	// of the specified application deployed to it.
	GetMachinesForApplication(ctx context.Context, appUUID string) ([]string, error)

	// GetModelStoragePools returns the default storage pools
	// that have been set for the model.
	GetModelStoragePools(
		context.Context,
	) (internal.ModelStoragePools, error)

	// GetModelType returns the model type for the current model.
	GetModelType(ctx context.Context) (model.ModelType, error)
}

func validateCharmAndApplicationParams(
	name, referenceName string,
	charm internalcharm.Charm,
	origin corecharm.Origin,
) error {
	if !application.IsValidApplicationName(name) {
		return applicationerrors.ApplicationNameNotValid
	}

	// We require a valid charm metadata.
	if meta := charm.Meta(); meta == nil {
		return applicationerrors.CharmMetadataNotValid
	} else if !application.IsValidCharmName(meta.Name) {
		return applicationerrors.CharmNameNotValid
	}

	// We require a valid charm manifest.
	if manifest := charm.Manifest(); manifest == nil {
		return applicationerrors.CharmManifestNotFound
	} else if len(manifest.Bases) == 0 {
		return applicationerrors.CharmManifestNotValid
	}

	if err := validateCharmStorage(charm.Meta().Storage); err != nil {
		return errors.Capture(err)
	}

	// If the reference name is provided, it must be valid.
	if !application.IsValidReferenceName(referenceName) {
		return errors.Errorf("reference name: %w", applicationerrors.CharmNameNotValid)
	}

	// Validate the origin of the charm.
	if err := origin.Validate(); err != nil {
		return errors.Errorf("%w: %w", applicationerrors.CharmOriginNotValid, err)
	}

	return nil
}

// validateCharmStorage is responsible for looking over the storage requirements
// defined by a charm and making sure that it is able to be provisioned with the
// current model.
//
// The checks performed are:
// - Checks to see if the charm requires shared storage and if so is the min
// count greater than 0. While we might not support shared storage we can
// support it if we don't have to provision it.
// - Checks to see that the minimum count for a storage definition is not less
// than zero. Negative storage counts are impossible to achieve.
// - Checks to see that the maximum count for a storage definition is not less
// than zero.
// - Checks to see that the min is not greater than the max.
func validateCharmStorage(charmStorage map[string]internalcharm.Storage) error {
	for name, storage := range charmStorage {
		if storage.Shared && storage.CountMin > 0 {
			return errors.Errorf(
				"charm storage %q requires shared storage which is not implemented",
				name,
			)
		}

		if storage.CountMin < 0 {
			return errors.Errorf(
				"charm storage %q has a minimum count %d less than zero, negative storage count cannot be achieved",
				name, storage.CountMin,
			)
		}

		if storage.CountMax >= 0 && storage.CountMin > storage.CountMax {
			return errors.Errorf(
				"charm storage %q has a minimum count %d greater than maximum count %d, this can't be achieved",
				name, storage.CountMin, storage.CountMax,
			)
		}
	}
	return nil
}

func validateDownloadInfoParams(
	source corecharm.Source,
	downloadInfo *charm.DownloadInfo,
) error {
	// If the origin is from charmhub, then we require the download info
	// to deploy.
	if source != corecharm.CharmHub {
		return nil
	}
	if downloadInfo == nil {
		return applicationerrors.CharmDownloadInfoNotFound
	}
	if err := downloadInfo.Validate(); err != nil {
		return errors.Errorf("download info: %w", err)
	}
	return nil
}

func validateCreateApplicationResourceParams(
	charm internalcharm.Charm,
	resolvedResources ResolvedResources,
	pendingResources []resource.UUID,
) error {
	charmResources := charm.Meta().Resources

	switch {
	case len(charmResources) == 0 && (len(resolvedResources) != 0 || len(pendingResources) != 0):
		return errors.Errorf("charm has resources which have not provided: %w",
			applicationerrors.InvalidResourceArgs)
	case len(charmResources) == 0:
		return nil
	case len(pendingResources) != 0 && len(resolvedResources) != 0:
		return errors.Errorf("cannot have both pending and resolved resources: %w",
			applicationerrors.InvalidResourceArgs)
	case len(pendingResources) > 0:
		// resolvedResources and pendingResources are mutually exclusive.
		// Only one should be provided based on the code path to CreateApplication.
		// AddCharm requires pending resources, resolved by the client.
		// DeployFromRepository requires resources resolved on the controller.
		return validatePendingResource(len(charmResources), pendingResources)
	case len(resolvedResources) > 0:
		return validateResolvedResources(charmResources, resolvedResources)
	default:
		return errors.Errorf("charm has resources which have not provided: %w",
			applicationerrors.InvalidResourceArgs)
	}
}

func validatePendingResource(charmResourceCount int, pendingResources []resource.UUID) error {
	if len(pendingResources) != charmResourceCount {
		return errors.Errorf("pending and charm resource counts are different: %w",
			applicationerrors.InvalidResourceArgs)
	}
	return nil
}

func validateResolvedResources(charmResources map[string]charmresource.Meta, resolvedResources ResolvedResources) error {
	// Validate consistency of resources origin and revision
	if err := resolvedResources.Validate(); err != nil {
		return err
	}

	// Validates that all charm resources are resolved
	appResourceSet := set.NewStrings()
	charmResourceSet := set.NewStrings()
	for _, res := range charmResources {
		charmResourceSet.Add(res.Name)
	}
	for _, res := range charmResources {
		appResourceSet.Add(res.Name)
	}
	unexpectedResources := appResourceSet.Difference(charmResourceSet)
	missingResources := charmResourceSet.Difference(appResourceSet)
	if !unexpectedResources.IsEmpty() {
		// This needs to be an error because it will cause a foreign constraint
		// failure on insert, which is less easy to understand.
		return errors.Errorf("unexpected resources %v: %w", unexpectedResources.Values(),
			applicationerrors.InvalidResourceArgs)
	}
	if !missingResources.IsEmpty() {
		// Some resources are defined in the charm but not given when trying
		// to create the application.
		return errors.Errorf("charm resources not resolved %v: %w", missingResources.Values(),
			applicationerrors.InvalidResourceArgs)
	}

	return nil
}

func validateDeviceConstraints(cons map[string]devices.Constraints, charmMeta *internalcharm.Meta) error {
	// For each provided device constraint, we must check that the charm for the
	// application to be created has the same device (same name) defined.
	for name, deviceConstraint := range cons {
		charmDevice, ok := charmMeta.Devices[name]
		if !ok {
			return errors.Errorf("charm %q has no device called %q", charmMeta.Name, name)
		}
		// Ensure the provided count is valid.
		if charmDevice.CountMin > 0 && int64(deviceConstraint.Count) < charmDevice.CountMin {
			return errors.Errorf("minimum device count is %d, %d specified", charmDevice.CountMin, deviceConstraint.Count)
		}
	}

	// Ensure all charm devices have device constraint specified.
	for name, charmDevice := range charmMeta.Devices {
		if _, ok := cons[name]; !ok && charmDevice.CountMin > 0 {
			return errors.Errorf("no constraints specified for device %q", name)
		}
	}
	return nil
}

// GetApplicationUUIDByUnitName returns the application UUID for the named unit,
// returning an error satisfying [applicationerrors.UnitNotFound] if the unit
// doesn't exist.
func (s *Service) GetApplicationUUIDByUnitName(
	ctx context.Context,
	unitName coreunit.Name,
) (coreapplication.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	id, err := s.st.GetApplicationUUIDByUnitName(ctx, unitName)
	if err != nil {
		return "", errors.Errorf("getting application UUID: %w", err)
	}
	return id, nil
}

// makeResourcesArgs creates a slice of AddApplicationResourceArg from ResolvedResources.
func makeResourcesArgs(resolvedResources ResolvedResources) []application.AddApplicationResourceArg {
	var result []application.AddApplicationResourceArg
	for _, res := range resolvedResources {
		result = append(result, application.AddApplicationResourceArg{
			Name:     res.Name,
			Revision: res.Revision,
			Origin:   res.Origin,
		})
	}
	return result
}

// GetApplicationName returns the name of the specified application.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application does not exist
func (s *Service) GetApplicationName(ctx context.Context, appUUID coreapplication.UUID) (string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return "", errors.Errorf("application UUID: %w", err)
	}

	name, err := s.st.GetApplicationName(ctx, appUUID)
	if err != nil {
		return "", errors.Errorf("getting application name: %w", err)
	}
	return name, nil
}

// GetApplicationInfo returns the deployed name, charm revision and followed
// channel for the specified application.
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) GetApplicationInfo(ctx context.Context, appUUID coreapplication.UUID) (application.ApplicationInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return application.ApplicationInfo{}, errors.Errorf("application UUID: %w", err)
	}

	info, err := s.st.GetApplicationInfo(ctx, appUUID)
	if err != nil {
		return application.ApplicationInfo{}, errors.Errorf("getting application info: %w", err)
	}
	return info, nil
}

// GetApplicationUUIDByName returns an application UUID by application name. It
// returns an error if the application can not be found by the name.
//
// Deprecated: Use GetApplicationDetailsByName instead, which provides UUID along with
// other application details in a single call.
//
// Returns [applicationerrors.ApplicationNameNotValid] if the name is not valid,
// and [applicationerrors.ApplicationNotFound] if the application is not found.
func (s *Service) GetApplicationUUIDByName(ctx context.Context, name string) (coreapplication.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if !application.IsValidApplicationName(name) {
		return "", applicationerrors.ApplicationNameNotValid
	}

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, name)
	if err != nil {
		return "", errors.Capture(err)
	}
	return appUUID, nil
}

// GetApplicationDetailsByName returns the application details for the named application.
// This includes the UUID, life status, name, and whether the application is synthetic.
// If no application is found, an error satisfying [applicationerrors.ApplicationNotFound]
// is returned.
func (s *Service) GetApplicationDetailsByName(ctx context.Context, name string) (application.ApplicationDetails, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if !application.IsValidApplicationName(name) {
		return application.ApplicationDetails{}, applicationerrors.ApplicationNameNotValid
	}

	details, err := s.st.GetApplicationDetailsByName(ctx, name)
	if err != nil {
		return application.ApplicationDetails{}, errors.Capture(err)
	}
	return details, nil
}

// GetCharmLocatorByApplicationName returns a CharmLocator by application name.
// It returns an error if the charm can not be found by the name. This can also
// be used as a cheap way to see if a charm exists without needing to load the
// charm metadata.
//
// Returns [applicationerrors.ApplicationNameNotValid] if the name is not valid,
// [applicationerrors.ApplicationNotFound] if the application is not found, and
// [applicationerrors.CharmNotFound] if the charm is not found.
func (s *Service) GetCharmLocatorByApplicationName(ctx context.Context, name string) (charm.CharmLocator, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if !application.IsValidApplicationName(name) {
		return charm.CharmLocator{}, applicationerrors.ApplicationNameNotValid
	}

	charmID, err := s.st.GetCharmIDByApplicationName(ctx, name)
	if err != nil {
		return charm.CharmLocator{}, errors.Capture(err)
	}

	locator, err := s.getCharmLocatorByID(ctx, charmID)
	return locator, errors.Capture(err)
}

// GetCharmLocatorByUnitName returns a CharmLocator for the charm the named
// unit is currently running. It returns an error if the unit or the charm
// can not be found. The unit's charm differs from the application's charm
// while a unit of the application has not yet upgraded, such as during a
// rolling charm refresh.
//
// Returns [coreunit.InvalidUnitName] if the unit name is not valid,
// [applicationerrors.UnitNotFound] if the unit is not found, and
// [applicationerrors.CharmNotFound] if the charm is not found.
func (s *Service) GetCharmLocatorByUnitName(ctx context.Context, name coreunit.Name) (charm.CharmLocator, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := name.Validate(); err != nil {
		return charm.CharmLocator{}, errors.Errorf("unit name: %w", err)
	}

	charmID, err := s.st.GetCharmIDByUnitName(ctx, name)
	if err != nil {
		return charm.CharmLocator{}, errors.Capture(err)
	}

	locator, err := s.getCharmLocatorByID(ctx, charmID)
	return locator, errors.Capture(err)
}

// GetCharmModifiedVersion looks up the charm modified version of the given
// application.
//
// Returns [applicationerrors.ApplicationNotFound] if the application is not found.
func (s *Service) GetCharmModifiedVersion(ctx context.Context, id coreapplication.UUID) (int, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	charmModifiedVersion, err := s.st.GetCharmModifiedVersion(ctx, id)
	if err != nil {
		return -1, errors.Errorf("getting the application charm modified version: %w", err)
	}
	return charmModifiedVersion, nil
}

// GetCharmByApplicationUUID returns the charm for the specified application
// UUID.
//
// If the application does not exist, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned. If the application name
// is not valid, an error satisfying [applicationerrors.ApplicationNameNotValid]
// is returned.
func (s *Service) GetCharmByApplicationUUID(ctx context.Context, id coreapplication.UUID) (
	internalcharm.Charm,
	charm.CharmLocator,
	error,
) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := id.Validate(); err != nil {
		return nil, charm.CharmLocator{}, errors.Errorf("application UUID: %w", err).Add(applicationerrors.ApplicationUUIDNotValid)
	}

	ch, err := s.st.GetCharmByApplicationUUID(ctx, id)
	if err != nil {
		return nil, charm.CharmLocator{}, errors.Capture(err)
	}

	// The charm needs to be decoded into the internalcharm.Charm type.

	metadata, err := decodeMetadata(ch.Metadata)
	if err != nil {
		return nil, charm.CharmLocator{}, errors.Capture(err)
	}

	manifest, err := decodeManifest(ch.Manifest)
	if err != nil {
		return nil, charm.CharmLocator{}, errors.Capture(err)
	}

	actions, err := decodeActions(ch.Actions)
	if err != nil {
		return nil, charm.CharmLocator{}, errors.Capture(err)
	}

	config, err := application.DecodeConfig(ch.Config)
	if err != nil {
		return nil, charm.CharmLocator{}, errors.Capture(err)
	}

	locator := charm.CharmLocator{
		Name:         ch.ReferenceName,
		Revision:     ch.Revision,
		Source:       ch.Source,
		Architecture: ch.Architecture,
	}

	return internalcharm.NewCharmBase(
		&metadata,
		&manifest,
		&config,
		&actions,
	), locator, nil
}

// ClearK8sServiceAddresses clears the addresses of a missing Kubernetes Service.
// The Service record and net node are retained for subsequent reconciliation.
// An application without a recorded Service is a no-op.
func (s *Service) ClearK8sServiceAddresses(ctx context.Context, appUUID coreapplication.UUID) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	if err := appUUID.Validate(); err != nil {
		return errors.Capture(err)
	}
	if err := s.st.DeleteK8sServiceAddresses(ctx, appUUID.String()); err != nil {
		return errors.Errorf("clearing Kubernetes Service addresses for application %q: %w", appUUID, err)
	}
	return nil
}

// UpdateK8sService replaces the cloud Service address snapshot for an
// application. An empty snapshot removes all previously recorded addresses.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
func (s *Service) UpdateK8sService(ctx context.Context, appName, providerID string, sAddrs network.ProviderAddresses) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if providerID == "" {
		return errors.Errorf("empty provider ID %w", coreerrors.NotValid)
	}
	serviceUUID, err := uuid.NewUUID()
	if err != nil {
		return errors.Capture(err)
	}
	netNodeUUID, err := uuid.NewUUID()
	if err != nil {
		return errors.Capture(err)
	}
	deviceUUID, err := uuid.NewUUID()
	if err != nil {
		return errors.Capture(err)
	}
	args := internal.UpsertK8sServiceArgs{
		ServiceUUID: serviceUUID.String(),
		NetNodeUUID: netNodeUUID.String(),
		DeviceUUID:  deviceUUID.String(),
	}
	for _, addr := range sAddrs {
		if addr.AddressType() == network.HostName {
			if addr.Scope != network.ScopeCloudLocal && addr.Scope != network.ScopePublic {
				return errors.Errorf("unsupported Service hostname scope %q", addr.Scope).Add(coreerrors.NotValid)
			}
		}
		id, err := uuid.NewUUID()
		if err != nil {
			return errors.Capture(err)
		}
		args.Addresses = append(args.Addresses, internal.Address{
			UUID: id.String(), ProviderAddress: addr,
		})
	}
	if err := s.st.UpsertK8sService(ctx, appName, providerID, args); err != nil {
		return errors.Errorf("updating cloud service for application %q: %w", appName, err)
	}
	return nil
}

// SetApplicationHasK8sResources records that the provisioner is managing k8s
// resources for the given application. This blocks removal until cleared.
func (s *Service) SetApplicationHasK8sResources(ctx context.Context, appUUID coreapplication.UUID) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return errors.Capture(s.st.SetApplicationHasK8sResources(ctx, appUUID))
}

// ClearApplicationHasK8sResources records that the provisioner has finished
// managing k8s resources for the given application, unblocking removal.
func (s *Service) ClearApplicationHasK8sResources(ctx context.Context, appUUID coreapplication.UUID) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return errors.Capture(s.st.DeleteAppHasK8sResourcesEntry(ctx, appUUID))
}

// GetApplicationLife looks up the life of the specified application, returning
// an error satisfying [applicationerrors.ApplicationNotFound] if the
// application is not found.
func (s *Service) GetApplicationLife(ctx context.Context, appUUID coreapplication.UUID) (corelife.Value, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return "", errors.Errorf("application UUID: %w", err).Add(applicationerrors.ApplicationUUIDNotValid)
	}

	appLife, err := s.st.GetApplicationLife(ctx, appUUID)
	if err != nil {
		return "", errors.Errorf("getting life for %q: %w", appUUID, err)
	}
	return appLife.Value()
}

// GetApplicationLifeByName looks up the life of the specified application, returning
// an error satisfying [applicationerrors.ApplicationNotFound] if the
// application is not found.
func (s *Service) GetApplicationLifeByName(ctx context.Context, appName string) (corelife.Value, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	_, appLife, err := s.st.GetApplicationLifeByName(ctx, appName)
	if err != nil {
		return "", errors.Errorf("getting life for %q: %w", appName, err)
	}
	return appLife.Value()
}

// GetApplicationDetails looks up the details of the specified application,
// which includes the life and name. Returns an error satisfying
// [applicationerrors.ApplicationNotFound] if the application is not found.
func (s *Service) GetApplicationDetails(ctx context.Context, appUUID coreapplication.UUID) (application.ApplicationDetails, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return application.ApplicationDetails{}, errors.Errorf("application UUID: %w", err).Add(applicationerrors.ApplicationUUIDNotValid)
	}

	details, err := s.st.GetApplicationDetails(ctx, appUUID)
	if err != nil {
		return application.ApplicationDetails{}, errors.Errorf("getting life for %q: %w", appUUID, err)
	}
	return details, nil
}

// CheckApplicationsForMigration checks that all applications are ready
// for migration. All applications and units in the model are alive and no
// units are in the process of upgrading.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotAlive] if any applications are not alive.
// - [applicationerrors.UnitNotAlive] if any units are not alive.
// - [applicationerrors.UnitUpgrading] if any units are still upgrading.
func (s *Service) CheckApplicationsForMigration(ctx context.Context) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.st.CheckApplicationsForMigration(ctx)
}

// IsSubordinateApplication returns true if the application is a subordinate
// application.
// The following errors may be returned:
// - [appliationerrors.ApplicationNotFound] if the application does not exist
func (s *Service) IsSubordinateApplication(ctx context.Context, appUUID coreapplication.UUID) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	subordinate, err := s.st.IsSubordinateApplication(ctx, appUUID)
	if err != nil {
		return false, errors.Capture(err)
	}
	return subordinate, nil
}

// IsSubordinateApplicationByName returns true if the application is a subordinate
// application.
// The following errors may be returned:
// - [appliationerrors.ApplicationNotFound] if the application does not exist
func (s *Service) IsSubordinateApplicationByName(ctx context.Context, appName string) (bool, error) {
	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return false, errors.Capture(err)
	}
	return s.IsSubordinateApplication(ctx, appUUID)
}

// SetApplicationScale sets the application's desired scale value.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
// - [applicationerrors.UnitlessApplicationCannotHaveUnits] if it is unitless
// - an error if attempting to scale a controller application to 0 units
func (s *Service) SetApplicationScale(ctx context.Context, appName string, scale int) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if scale < 0 {
		return errors.Errorf("application scale %d not valid", scale).Add(applicationerrors.ScaleChangeInvalid)
	}
	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return errors.Capture(err)
	}
	if err := s.checkApplicationSupportsUnits(ctx, appUUID); err != nil {
		return err
	}
	if scale == 0 {
		isController, err := s.st.IsControllerApplication(ctx, appUUID)
		if err != nil {
			return errors.Capture(err)
		}
		if isController {
			return errors.Errorf("cannot scale controller application to 0 units")
		}
	}
	appScale, err := s.st.GetApplicationScaleState(ctx, appUUID)
	if err != nil {
		return errors.Errorf("getting application scale state for app %q: %w", appUUID, err)
	}
	s.logger.Tracef(ctx,
		"SetScale DesiredScale %v -> %v", appScale.Scale, scale,
	)
	err = s.st.SetDesiredApplicationScale(ctx, appUUID, scale)
	if err != nil {
		return errors.Errorf("setting scale for application %q: %w", appName, err)
	}
	return nil
}

// GetApplicationScale returns the desired scale of an application,
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
func (s *Service) GetApplicationScale(ctx context.Context, appName string) (int, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return -1, errors.Capture(err)
	}
	scaleState, err := s.st.GetApplicationScaleState(ctx, appUUID)
	if err != nil {
		return -1, errors.Errorf("getting scaling state for %q: %w", appName, err)
	}
	return scaleState.Scale, nil
}

// ShouldAllowCharmUpgradeOnError indicates if the units of an application should
// upgrade to the latest version of the application charm even if they are in
// error state.
//
// An error satisfying [applicationerrors.ApplicationNotFound]
// is returned if the application doesn't exist.
func (s *Service) ShouldAllowCharmUpgradeOnError(ctx context.Context, appName string) (bool, error) {
	ok, err := s.st.ShouldAllowCharmUpgradeOnError(ctx, appName)
	if err != nil {
		return false, errors.Capture(err)
	}

	return ok, nil
}

// ChangeApplicationScale alters the desired scale by the provided amount and
// returns the new scale. This is used on Kubernetes models.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
// - [applicationerrors.UnitlessApplicationCannotHaveUnits] if it is unitless
// - an error if attempting to scale a controller application to 0 units
func (s *Service) ChangeApplicationScale(ctx context.Context, appName string, scaleChange int) (int, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return -1, errors.Capture(err)
	}
	if err := s.checkApplicationSupportsUnits(ctx, appUUID); err != nil {
		return -1, err
	}

	scaleState, err := s.st.GetApplicationScaleState(ctx, appUUID)
	if err != nil {
		return -1, errors.Capture(err)
	}
	if scaleChange < 0 {
		newScale := scaleState.Scale + scaleChange
		if newScale <= 0 {
			isController, err := s.st.IsControllerApplication(ctx, appUUID)
			if err != nil {
				return -1, errors.Capture(err)
			}
			if isController {
				return -1, errors.Errorf("cannot scale controller application to 0 units")
			}
		}
	}

	newScale, err := s.st.UpdateApplicationScale(ctx, appUUID, scaleState.Scale, scaleChange)
	if err != nil {
		return -1, errors.Errorf("changing scaling state for %q: %w", appName, err)
	}
	return newScale, nil
}

// SetApplicationScalingState updates the scale state of a Kubernetes
// application. The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
// - [applicationerrors.UnitlessApplicationCannotHaveUnits] if the application
// is unitless and the target is positive
func (s *Service) SetApplicationScalingState(ctx context.Context, appName string, scaleTarget int, scaling bool) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := s.validateApplicationScaleTarget(ctx, appName, scaleTarget); err != nil {
		return err
	}
	if err := s.st.SetApplicationScalingState(ctx, appName, scaleTarget, scaling); err != nil {
		return errors.Errorf("updating scaling state for %q: %w", appName, err)
	}
	return nil
}

// SetApplicationScalingStateWithStart updates the scale state and desired
// StatefulSet start ordinal of a Kubernetes application. It returns
// [applicationerrors.UnitlessApplicationCannotHaveUnits] if the application is
// unitless and the target is positive.
func (s *Service) SetApplicationScalingStateWithStart(ctx context.Context, appName string, scaleTarget, startOrdinal int, scaling bool) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := s.validateApplicationScaleTarget(ctx, appName, scaleTarget); err != nil {
		return err
	}
	if err := s.st.SetApplicationScalingStateWithStart(ctx, appName, scaleTarget, startOrdinal, scaling); err != nil {
		return errors.Errorf("updating scaling state for %q: %w", appName, err)
	}
	return nil
}

func (s *Service) validateApplicationScaleTarget(ctx context.Context, appName string, scaleTarget int) error {
	// The provisioner can reconcile a target of zero during removal.
	if scaleTarget <= 0 {
		return nil
	}
	unitless, err := s.st.IsUnitlessApplicationByName(ctx, appName)
	if err != nil {
		return errors.Errorf("checking if application %q is unitless: %w", appName, err)
	}
	if unitless {
		return errors.Errorf("%w", applicationerrors.UnitlessApplicationCannotHaveUnits).Add(coreerrors.NotSupported)
	}
	return nil
}

func (s *Service) checkApplicationSupportsUnits(ctx context.Context, appUUID coreapplication.UUID) error {
	unitless, err := s.st.IsUnitlessApplication(ctx, appUUID.String())
	if err != nil {
		return errors.Errorf("checking if application is unitless: %w", err)
	}
	if unitless {
		return errors.Errorf("%w", applicationerrors.UnitlessApplicationCannotHaveUnits).Add(coreerrors.NotSupported)
	}
	return nil
}

// GetApplicationScalingState returns the scale state of an application,
// returning an error satisfying [applicationerrors.ApplicationNotFound] if
// the application doesn't exist. This is used on CAAS models.
func (s *Service) GetApplicationScalingState(ctx context.Context, appName string) (ScalingState, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return ScalingState{}, errors.Capture(err)
	}
	scaleState, err := s.st.GetApplicationScaleState(ctx, appUUID)
	if err != nil {
		return ScalingState{}, errors.Errorf("getting scaling state for %q: %w", appName, err)
	}
	return ScalingState{
		StartOrdinal: scaleState.StartOrdinal,
		ScaleTarget:  scaleState.ScaleTarget,
		Scaling:      scaleState.Scaling,
	}, nil
}

// GetApplicationsWithPendingCharmsFromUUIDs returns the application UUIDs that
// have pending charms from the provided UUIDs. If there are no applications
// with pending status charms, then those applications are ignored.
func (s *Service) GetApplicationsWithPendingCharmsFromUUIDs(ctx context.Context, uuids []coreapplication.UUID) ([]coreapplication.UUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if len(uuids) == 0 {
		return nil, nil
	}
	return s.st.GetApplicationsWithPendingCharmsFromUUIDs(ctx, uuids)
}

// GetAsyncCharmDownloadInfo returns a charm download info for the specified
// application. If the charm is already being downloaded, the method will
// return [applicationerrors.CharmAlreadyAvailable]. The charm download
// information is returned which includes the charm name, origin and the
// digest.
func (s *Service) GetAsyncCharmDownloadInfo(ctx context.Context, appUUID coreapplication.UUID) (application.CharmDownloadInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return application.CharmDownloadInfo{}, errors.Errorf("application UUID: %w", err)
	}

	return s.st.GetAsyncCharmDownloadInfo(ctx, appUUID)
}

// ResolveCharmDownload resolves the charm download slot for the specified
// application. The method will update the charm with the specified charm
// information.
// This returns [applicationerrors.CharmNotResolved] if the charm UUID isn't
// the same as the one that was reserved.
func (s *Service) ResolveCharmDownload(ctx context.Context, appUUID coreapplication.UUID, resolve application.ResolveCharmDownload) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return errors.Errorf("application UUID: %w", err)
	}

	// Although, we're resolving the charm download, we're calling the
	// reserve method to ensure that the charm download slot is still valid.
	// This has the added benefit of returning the charm hash, so that we can
	// verify the charm download. We don't want it to be passed in the resolve
	// charm download, in case the caller has the wrong hash.
	info, err := s.st.GetAsyncCharmDownloadInfo(ctx, appUUID)
	// There is nothing to do if the charm is already downloaded or resolved.
	if errors.Is(err, applicationerrors.CharmAlreadyAvailable) {
		return nil
	} else if err != nil {
		return errors.Capture(err)
	}

	// If the charm UUID doesn't match, what was downloaded then we need to
	// return an error.
	if info.CharmUUID != resolve.CharmUUID {
		return applicationerrors.CharmNotResolved
	}

	// We need to ensure that charm sha256 hash matches the one that was
	// requested. If this is valid, we can then trust the sha384 hash, as we
	// have no provenance for it. In other words, we trust the sha384 hash, if
	// the sha256 hash is valid.
	if info.SHA256 != resolve.SHA256 {
		return applicationerrors.CharmHashMismatch
	}

	// Use the hash from the reservation, incase the caller has the wrong hash.
	// The resulting objectStoreUUID will enable RI between the charm and the
	// object store.
	result, err := s.charmStore.Store(ctx, resolve.Path, resolve.Size, resolve.SHA384)
	if errors.Is(err, objectstoreerrors.ErrHashAndSizeAlreadyExists) {
		// If the hash already exists but has a different size, then we've
		// got a hash conflict. There isn't anything we can do about this, so
		// we'll return an error.
		return applicationerrors.CharmAlreadyExistsWithDifferentSize
	} else if err != nil {
		return errors.Capture(err)
	}

	// We must ensure that the objectstore UUID is valid.
	if err := result.ObjectStoreUUID.Validate(); err != nil {
		return errors.Errorf("invalid object store UUID: %w", err)
	}

	// Resolve the charm download, which will set itself to available.
	return s.st.ResolveCharmDownload(ctx, info.CharmUUID, application.ResolvedCharmDownload{
		ObjectStoreUUID: result.ObjectStoreUUID,

		// This is correct, we want to use the unique name of the stored charm
		// as the archive path. Once every blob is storing the UUID, we can
		// remove the archive path, until, just use the unique name.
		ArchivePath: result.UniqueName,
	})
}

// ResolveControllerCharmDownload resolves the controller charm download slot.
func (s *Service) ResolveControllerCharmDownload(ctx context.Context, resolve application.ResolveControllerCharmDownload) (application.ResolvedControllerCharmDownload, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	// Make sure it's actually a valid charm.
	charm, err := internalcharm.ReadCharmArchive(resolve.Path)
	if err != nil {
		return application.ResolvedControllerCharmDownload{}, errors.Errorf("reading charm archive %q: %w", resolve.Path, err)
	}

	// Use the hash from the reservation, in case the caller has the wrong hash.
	// The resulting objectStoreUUID will enable RI between the charm and the
	// object store.
	result, err := s.charmStore.Store(ctx, resolve.Path, resolve.Size, resolve.SHA384)
	if errors.Is(err, objectstoreerrors.ErrHashAndSizeAlreadyExists) {
		// If the hash already exists but has a different size, then we've
		// got a hash conflict. There isn't anything we can do about this, so
		// we'll return an error.
		return application.ResolvedControllerCharmDownload{}, applicationerrors.CharmAlreadyExistsWithDifferentSize
	} else if err != nil {
		return application.ResolvedControllerCharmDownload{}, errors.Capture(err)
	}

	// We must ensure that the objectstore UUID is valid.
	if err := result.ObjectStoreUUID.Validate(); err != nil {
		return application.ResolvedControllerCharmDownload{}, errors.Errorf("invalid object store UUID: %w", err)
	}

	// Resolve the charm download, which will set itself to available.
	return application.ResolvedControllerCharmDownload{
		Charm:           charm,
		ObjectStoreUUID: result.ObjectStoreUUID,

		// This is correct, we want to use the unique name of the stored charm
		// as the archive path. Once every blob is storing the UUID, we can
		// remove the archive path, until, just use the unique name.
		ArchivePath: result.UniqueName,
	}, nil
}

// GetApplicationsForRevisionUpdater returns all the applications for the
// revision updater. This will only return charmhub charms, for applications
// that are alive.
// This will return an empty slice if there are no applications.
func (s *Service) GetApplicationsForRevisionUpdater(ctx context.Context) ([]application.RevisionUpdaterApplication, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.st.GetApplicationsForRevisionUpdater(ctx)
}

// GetApplicationConfigWithDefaults returns the application config attributes
// for the configuration, or their charm default if the config attribute is not
// set.
//
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) GetApplicationConfigWithDefaults(ctx context.Context, appUUID coreapplication.UUID) (internalcharm.Config, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return nil, errors.Errorf("application UUID: %w", err)
	}

	cfg, err := s.st.GetApplicationConfigWithDefaults(ctx, appUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}

	appConfig, err := decodeApplicationConfig(cfg)
	if err != nil {
		return nil, errors.Errorf("decoding application config: %w", err)
	}
	return appConfig, nil
}

// GetApplicationTrustSetting returns the application trust setting.
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application doesn't exist
func (s *Service) GetApplicationTrustSetting(ctx context.Context, appName string) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return false, errors.Capture(err)
	}

	return s.st.GetApplicationTrustSetting(ctx, appUUID)
}

// GetApplicationCharmOrigin returns the charm origin for the specified
// application name. If the application does not exist, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) GetApplicationCharmOrigin(ctx context.Context, name string) (corecharm.Origin, error) {
	if !application.IsValidApplicationName(name) {
		return corecharm.Origin{}, applicationerrors.ApplicationNameNotValid
	}

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, name)
	if err != nil {
		return corecharm.Origin{}, errors.Capture(err)
	}

	origin, err := s.st.GetApplicationCharmOrigin(ctx, appUUID)
	if err != nil {
		return corecharm.Origin{}, errors.Capture(err)
	}

	return decodeCharmOrigin(origin)
}

// GetApplicationAndCharmConfig returns the application and charm config for the
// specified application UUID.
func (s *Service) GetApplicationAndCharmConfig(ctx context.Context, appUUID coreapplication.UUID) (ApplicationConfig, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return ApplicationConfig{}, errors.Errorf("application UUID: %w", err)
	}

	appConfig, settings, err := s.st.GetApplicationConfigAndSettings(ctx, appUUID)
	if err != nil {
		return ApplicationConfig{}, errors.Capture(err)
	}

	applicationConfig, err := decodeApplicationConfig(appConfig)
	if err != nil {
		return ApplicationConfig{}, errors.Errorf("decoding application config: %w", err)
	}

	charmID, charmConfig, err := s.st.GetCharmConfigByApplicationUUID(ctx, appUUID)
	if err != nil {
		return ApplicationConfig{}, errors.Capture(err)
	}

	decodedCharmConfig, err := application.DecodeConfig(charmConfig)
	if err != nil {
		return ApplicationConfig{}, errors.Errorf("decoding charm config: %w", err)
	}

	subordinate, err := s.st.IsSubordinateCharm(ctx, charmID)
	if err != nil {
		return ApplicationConfig{}, errors.Errorf("checking if charm is subordinate: %w", err)
	}

	origin, err := s.st.GetApplicationCharmOrigin(ctx, appUUID)
	if err != nil {
		return ApplicationConfig{}, errors.Errorf("getting charm origin: %w", err)
	}

	decodedCharmOrigin, err := decodeCharmOrigin(origin)
	if err != nil {
		return ApplicationConfig{}, errors.Errorf("decoding charm origin: %w", err)
	}

	return ApplicationConfig{
		CharmName:         origin.Name,
		CharmOrigin:       decodedCharmOrigin,
		CharmConfig:       decodedCharmConfig,
		ApplicationConfig: applicationConfig,
		Trust:             settings.Trust,
		Principal:         !subordinate,
	}, nil
}

// UnsetApplicationConfigKeys removes the specified keys from the application
// config. If the key does not exist, it is ignored.
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) UnsetApplicationConfigKeys(ctx context.Context, appUUID coreapplication.UUID, keys []string) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return errors.Errorf("application UUID: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}
	return s.st.UnsetApplicationConfigKeys(ctx, appUUID, keys)
}

// UpdateApplicationConfig updates the application config with the specified
// values. If the key does not exist, it is created. If the key already exists,
// it is updated, if there is no value it is removed. With the caveat that
// application trust will be set to false.
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
// If the application config is not valid, an error satisfying
// [applicationerrors.InvalidApplicationConfig] is returned.
func (s *Service) UpdateApplicationConfig(ctx context.Context, appUUID coreapplication.UUID, newConfig map[string]string) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return errors.Errorf("application UUID: %w", err)
	}

	// Get the charm config. This should be safe to do outside of a singular
	// transaction, as the charm config is immutable. So it will either be there
	// or not, and if it's not there we can return an error stating that.
	// Otherwise if it is there, but then is removed before we set the config, a
	// foreign key constraint will be violated, and we can return that as an
	// error.

	// Return back the charm UUID, so that we can verify that the charm
	// hasn't changed between this call and the transaction to set it.

	_, cfg, err := s.st.GetCharmConfigByApplicationUUID(ctx, appUUID)
	if err != nil {
		return errors.Capture(err)
	}

	charmConfig, err := application.DecodeConfig(cfg)
	if err != nil {
		return errors.Capture(err)
	}

	// Grab the application settings, which is currently just the trust setting.
	trust, err := getTrustSettingFromConfig(newConfig)
	if err != nil {
		return errors.Capture(err)
	}

	// Everything else from the newConfig is just application config. Treat it
	// as such.
	coercedConfig, err := charmConfig.ParseSettingsStrings(newConfig)
	if errors.Is(err, internalcharm.ErrUnknownOption) {
		return errors.Errorf("%w: %w", applicationerrors.InvalidApplicationConfig, err)
	} else if err != nil {
		return errors.Capture(err)
	}

	// Validate the secret config.
	if err := validateSecretConfig(charmConfig, coercedConfig); err != nil {
		return errors.Capture(err)
	}

	encodedConfig, err := application.EncodeApplicationConfig(coercedConfig, cfg)
	if err != nil {
		return errors.Capture(err)
	}

	return s.st.UpdateApplicationConfigAndSettings(ctx, appUUID, encodedConfig, application.UpdateApplicationSettingsArg{
		Trust: trust,
	})
}

// GetApplicationConstraints returns the application constraints for the
// specified application UUID.
// Empty constraints are returned if no constraints exist for the given
// application UUID.
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) GetApplicationConstraints(ctx context.Context, appUUID coreapplication.UUID) (coreconstraints.Value, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := appUUID.Validate(); err != nil {
		return coreconstraints.Value{}, errors.Errorf("application UUID: %w", err)
	}

	cons, err := s.st.GetApplicationConstraints(ctx, appUUID)
	return constraints.EncodeConstraints(cons), errors.Capture(err)
}

// GetAllEndpointBindings returns the all endpoint bindings for the model, where
// endpoints are indexed by the application name for the application which they
// belong to.
func (s *Service) GetAllEndpointBindings(ctx context.Context) (map[string]map[string]network.SpaceName, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	allBindings, err := s.st.GetAllEndpointBindings(ctx)

	ret := make(map[string]map[string]network.SpaceName, len(allBindings))
	for appName, bindings := range allBindings {
		ret[appName] = transform.Map(bindings, func(k string, v string) (string, network.SpaceName) {
			return k, network.SpaceName(v)
		})
	}

	return ret, errors.Capture(err)
}

// GetApplicationEndpointBindings returns the mapping for each endpoint name and
// the space ID it is bound to (or empty if unspecified). When no bindings are
// stored for the application, defaults are returned.
//
// If no application is found, an error satisfying
// [applicationerrors.ApplicationNotFound] is returned.
func (s *Service) GetApplicationEndpointBindings(ctx context.Context, appName string) (map[string]network.SpaceUUID, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return nil, errors.Capture(err)
	}

	bindings, err := s.st.GetApplicationEndpointBindings(ctx, appUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return transform.Map(bindings, func(k, v string) (string, network.SpaceUUID) { return k, network.SpaceUUID(v) }), nil
}

// GetApplicationsBoundToSpace returns the names of the applications bound to
// the given space.
func (s *Service) GetApplicationsBoundToSpace(ctx context.Context, uuid network.SpaceUUID) ([]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := uuid.Validate(); err != nil {
		return nil, errors.Errorf("validating space UUID: %w", err)
	}

	apps, err := s.st.GetApplicationsBoundToSpace(ctx, uuid.String())
	return apps, errors.Capture(err)
}

// GetApplicationEndpointNames returns the names of the endpoints for the given
// application.
// The following errors may be returned:
//   - [applicationerrors.ApplicationNotFound] is returned if the application
//     doesn't exist.
func (s *Service) GetApplicationEndpointNames(ctx context.Context, appUUID coreapplication.UUID) ([]string, error) {
	if err := appUUID.Validate(); err != nil {
		return nil, errors.Errorf("validating application UUID: %w", err)
	}

	eps, err := s.st.GetApplicationEndpointNames(ctx, appUUID)
	return eps, errors.Capture(err)
}

// MergeApplicationEndpointBindings merge the provided bindings into the bindings
// for the specified application.
func (s *Service) MergeApplicationEndpointBindings(ctx context.Context, appUUID coreapplication.UUID, bindings map[string]network.SpaceName, force bool) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	b := transform.Map(bindings, func(k string, v network.SpaceName) (string, string) {
		return k, v.String()
	})
	return s.st.MergeApplicationEndpointBindings(ctx, appUUID.String(), b, force)
}

// GetDeviceConstraints returns the device constraints for an application.
//
// If the application is dead, [applicationerrors.ApplicationIsDead] is returned.
// If the application is not found, [applicationerrors.ApplicationNotFound]
// is returned.
func (s *Service) GetDeviceConstraints(ctx context.Context, name string) (map[string]devices.Constraints, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, name)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return s.st.GetDeviceConstraints(ctx, appUUID)
}

// IsControllerApplication returns true when the application with the given
// name is the controller application.
//
// Only the application named "controller" is a plausible candidate. The
// durable controller-application marker arbitrates: bootstrap creates the
// marker alongside the controller application, and the marker is a singleton
// per model database, so an unmarked application named "controller" is not
// the controller application.
//
// The following errors may be returned:
// - [applicationerrors.ApplicationNotFound] if the application does not exist
func (s *Service) IsControllerApplication(ctx context.Context, appName string) (bool, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if appName != coreapplication.ControllerApplicationName {
		return false, nil
	}

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return false, errors.Capture(err)
	}
	return s.st.IsControllerApplication(ctx, appUUID)
}

// GetMachinesForApplication returns the names of the machines which have a unit.
// of the specified application deployed to it.
func (s *Service) GetMachinesForApplication(ctx context.Context, appName string) ([]coremachine.Name, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return nil, errors.Errorf("getting application UUID for application %q: %w", appName, err)
	}

	machineNames, err := s.st.GetMachinesForApplication(ctx, appUUID.String())
	if err != nil {
		return nil, errors.Errorf("getting machine names for application %q: %w", appName, err)
	}

	return transform.Slice(machineNames, func(v string) coremachine.Name {
		return coremachine.Name(v)
	}), nil
}

func overrideStorageDirectives(
	toCreate []domainstorage.DirectiveArg,
	toUpdate []domainstorage.DirectiveArg,
	overrides map[string]storage.StorageDirectiveOverride,
) ([]domainstorage.DirectiveArg, []domainstorage.DirectiveArg) {
	created := append([]domainstorage.DirectiveArg{}, toCreate...)
	updated := append([]domainstorage.DirectiveArg{}, toUpdate...)

	for i, dir := range created {
		override, exists := overrides[dir.Name.String()]
		if !exists {
			continue
		}
		if override.PoolUUID != nil {
			created[i].PoolUUID = *override.PoolUUID
		}
		if override.Count != nil {
			created[i].Count = *override.Count
		}
		if override.Size != nil {
			created[i].Size = *override.Size
		}
	}
	for i, dir := range updated {
		override, exists := overrides[dir.Name.String()]
		if !exists {
			continue
		}
		if override.PoolUUID != nil {
			updated[i].PoolUUID = *override.PoolUUID
		}
		if override.Count != nil {
			updated[i].Count = *override.Count
		}
		if override.Size != nil {
			updated[i].Size = *override.Size
		}
	}
	return created, updated
}

// SetApplicationCharm sets a new charm for the application, validating that
// aspects such as storage are still viable with the new charm. It reconciles
// existing resources and storage directives with the new charm's requirements.
func (s *ProviderService) SetApplicationCharm(ctx context.Context, appName string, charmLocator charm.CharmLocator, params application.SetCharmParams) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	for name, resourceUUID := range params.ResourceIDs {
		if name == "" {
			return errors.Errorf("resource name is empty: %w", applicationerrors.InvalidResourceArgs)
		}
		if err := resourceUUID.Validate(); err != nil {
			return errors.Errorf("resource %q UUID: %w", name, err)
		}
	}

	appUUID, err := s.st.GetApplicationUUIDByName(ctx, appName)
	if err != nil {
		return errors.Errorf("getting application UUID: %w", err)
	}
	charmID, err := s.st.GetCharmID(ctx, charmLocator.Name, charmLocator.Revision, charmLocator.Source)
	if err != nil {
		return errors.Errorf("getting charm ID: %w", err)
	}

	if err := s.validateCharmBaseCompatibility(ctx, appUUID, params); err != nil {
		return errors.Capture(err)
	}

	// 1. Validate storage requirements between the existing and new charm.
	// Prevent refresh if the new charm’s storage configuration is incompatible.
	// For example, removing previously defined storage names is disallowed,
	// as it may cause important hooks (e.g., storage-attached) to be skipped.

	// Get new charm's storage requirements.
	newCharmMetadataStorage, err := s.st.GetCharmMetadataStorage(ctx, charmID)
	if err != nil {
		return errors.Errorf("getting charm storage metadata: %w", err)
	}
	newCharmStorage, err := decodeMetadataStorage(newCharmMetadataStorage)
	if err != nil {
		return errors.Errorf("decoding charm storage: %w", err)
	}
	// Initial validation for the new charm's storage requirements.
	if err := validateCharmStorage(newCharmStorage); err != nil {
		return errors.Errorf("validating charm storage: %w", err)
	}
	// Retrieve the current charm storage metadata.
	currentCharm, err := s.st.GetCharmByApplicationUUID(ctx, appUUID)
	if err != nil {
		return errors.Errorf("getting current application charm ID: %w", err)
	}
	currentCharmMetadataStorage := currentCharm.Metadata.Storage
	currentCharmStorage, err := decodeMetadataStorage(currentCharmMetadataStorage)
	if err != nil {
		return errors.Errorf("decoding current charm storage: %w", err)
	}
	// Validate new charm storage against existing charm storage.
	modelType, err := s.st.GetModelType(ctx)
	if err != nil {
		return errors.Errorf("getting model type: %w", err)
	}
	if modelType == model.CAAS {
		sameStorage := maps.EqualFunc(
			newCharmStorage, currentCharmStorage, internalcharm.Storage.Equal,
		)
		if !sameStorage {
			return errors.Errorf(
				"updating storage directives on a k8s application %s",
				"during charm upgrade is not supported",
			).Add(coreerrors.NotSupported)
		}
	}
	err = storage.ValidateNewCharmStorageAgainstExistingCharmStorage(newCharmStorage, currentCharmStorage)
	if err != nil {
		return errors.Errorf("validating new charm storage against existing charm storage: %w", err)
	}

	// 2. Reconcile existing storage directives with the new charm’s storage definitions
	// and handle any newly added storage definitions.

	// Retrieve the current storage directives for the application.
	storageDirectives, err := s.storageService.GetApplicationStorageDirectives(ctx, appUUID)
	if err != nil {
		return errors.Errorf("getting application storage directives: %w", err)
	}
	// Reconcile storage directives between existing and new charm storage.
	toCreate, toUpdate, err := s.storageService.ReconcileStorageDirectivesAgainstCharmStorage(ctx, storageDirectives, newCharmStorage)
	if err != nil {
		return errors.Errorf("reconciling storage directives: %w", err)
	}

	// 3. Validate and apply any user provided storage directive overrides.

	// Validate that the user provided storage directive overrides are valid
	// against the new charm storage requirements.
	userStorageDirectiveOverrides := params.StorageDirectiveOverrides
	charmStorageDefsForValidation := internal.StorageDefinitionsForValidationFromCharm(
		newCharmStorage,
	)
	if err := s.storageService.ValidateApplicationStorageDirectiveOverrides(
		ctx, charmStorageDefsForValidation, userStorageDirectiveOverrides,
	); err != nil {
		return errors.Errorf("validating storage directives: %w", err)
	}
	// Apply user-provided overrides to the reconciled directives.
	toCreate, toUpdate = overrideStorageDirectives(
		toCreate, toUpdate, params.StorageDirectiveOverrides,
	)

	// 4. Do a final sanity validation to ensure that the final storage directives are valid against the new charm storage requirements.
	finalStorageDirectives := append(toCreate, toUpdate...)
	if err := storage.ValidateApplicationStorageDirectives(newCharmStorage, finalStorageDirectives); err != nil {
		return errors.Errorf("validating final storage directives against charm storage: %w", err)
	}
	paramsState, err := s.makeSetCharmStateArg(
		ctx, charmID, params, toCreate, toUpdate,
	)
	if err != nil {
		return errors.Capture(err)
	}

	err = s.st.SetApplicationCharm(ctx, appUUID, charmID, paramsState)
	if err != nil {
		return errors.Errorf("setting application %q charm: %w", appName, err)
	}
	return nil
}

func (s *ProviderService) validateCharmBaseCompatibility(
	ctx context.Context,
	appUUID coreapplication.UUID,
	params application.SetCharmParams,
) error {
	if params.ForceBase {
		return nil
	}

	requestedPlatform := params.CharmOrigin.Platform
	if requestedPlatform.OS == "" || requestedPlatform.Channel == "" {
		return nil
	}

	currentOrigin, err := s.st.GetApplicationCharmOrigin(ctx, appUUID)
	if err != nil {
		return errors.Errorf("getting application charm origin: %w", err)
	}

	currentPlatform := currentOrigin.Platform
	if currentPlatform.OSType == deployment.Unknown || currentPlatform.Channel == "" {
		return nil
	}

	currentBase, err := corebase.ParseBase(currentPlatform.OSType.String(), currentPlatform.Channel)
	if err != nil {
		return errors.Errorf("parsing current application base: %w", err)
	}
	requestedBase, err := corebase.ParseBase(requestedPlatform.OS, requestedPlatform.Channel)
	if err != nil {
		return errors.Errorf("parsing requested charm base: %w", err)
	}

	if currentBase.Empty() || requestedBase.Empty() || currentBase.IsCompatible(requestedBase) {
		return nil
	}

	return errors.Errorf(
		"refreshing application from base %q to %q",
		currentBase.DisplayString(),
		requestedBase.DisplayString(),
	).Add(applicationerrors.IncompatibleBase)
}

func getTrustSettingFromConfig(cfg map[string]string) (*bool, error) {
	trust, ok := cfg[coreapplication.TrustConfigOptionName]
	if !ok {
		// trust is not included, so we should not update it.
		return nil, nil
	}

	// Once we've got the trust value, we can remove it from the config.
	// Everything else is just application config.
	delete(cfg, coreapplication.TrustConfigOptionName)

	b, err := strconv.ParseBool(trust)
	if err != nil {
		return nil, errors.Errorf("parsing trust setting: %w", err)
	}
	return &b, nil
}

func validateSecretConfig(chCfg internalcharm.ConfigSpec, cfg internalcharm.Config) error {
	for name, value := range cfg {
		option, ok := chCfg.Options[name]
		if !ok {
			// This should never happen.
			return errors.Errorf("unsupported option %q %w", name, coreerrors.NotValid)
		}
		if option.Type == "secret" {
			uriStr, ok := value.(string)
			if !ok {
				return applicationerrors.InvalidSecretConfig
			}
			if uriStr == "" {
				return nil
			}
			_, err := secrets.ParseURI(uriStr)
			if err != nil {
				return errors.Errorf("invalid secret URI for option %q: %w", name, err)
			}
			return nil
		}
	}
	return nil
}

func decodeCharmOrigin(origin application.CharmOrigin) (corecharm.Origin, error) {
	decodedSource, err := decodeCharmSource(origin.Source)
	if err != nil {
		return corecharm.Origin{}, errors.Errorf("decoding charm source: %w", err)
	}

	decodePlatform, err := decodePlatform(origin.Platform)
	if err != nil {
		return corecharm.Origin{}, errors.Errorf("decoding platform: %w", err)
	}

	decodedChannel, err := decodeChannel(origin.Channel)
	if err != nil {
		return corecharm.Origin{}, errors.Errorf("decoding channel: %w", err)
	}

	var rev *int
	if origin.Revision >= 0 {
		rev = &origin.Revision
	}

	return corecharm.Origin{
		Source:   decodedSource,
		ID:       origin.CharmhubIdentifier,
		Hash:     origin.Hash,
		Revision: rev,
		Channel:  decodedChannel,
		Platform: decodePlatform,
	}, nil
}

func decodeCharmSource(source charm.CharmSource) (corecharm.Source, error) {
	switch source {
	case charm.CharmHubSource:
		return corecharm.CharmHub, nil
	case charm.LocalSource:
		return corecharm.Local, nil
	default:
		return "", errors.Errorf("unsupported charm source type %q", source)
	}
}

func decodePlatform(platform deployment.Platform) (corecharm.Platform, error) {
	decodedArch, err := decodeArchitecture(platform.Architecture)
	if err != nil {
		return corecharm.Platform{}, errors.Errorf("decoding architecture: %w", err)
	}

	decodedOS, err := decodeOS(platform.OSType)
	if err != nil {
		return corecharm.Platform{}, errors.Errorf("decoding OS: %w", err)
	}

	return corecharm.Platform{
		OS:           decodedOS.String(),
		Architecture: decodedArch,
		Channel:      platform.Channel,
	}, nil
}

func decodeArchitecture(a architecture.Architecture) (arch.Arch, error) {
	switch a {
	case architecture.AMD64:
		return arch.AMD64, nil
	case architecture.ARM64:
		return arch.ARM64, nil
	case architecture.PPC64EL:
		return arch.PPC64EL, nil
	case architecture.RISCV64:
		return arch.RISCV64, nil
	case architecture.S390X:
		return arch.S390X, nil
	case architecture.Unknown:
		return "", nil
	default:
		return "", errors.Errorf("unsupported architecture %d", a)
	}
}

func decodeOS(osType deployment.OSType) (ostype.OSType, error) {
	switch osType {
	case deployment.Ubuntu:
		return ostype.Ubuntu, nil
	default:
		return -1, errors.Errorf("unsupported OS type %q", osType)
	}
}

func decodeChannel(channel *deployment.Channel) (*internalcharm.Channel, error) {
	if channel == nil {
		return nil, nil
	}

	risk, err := decodeRisk(channel.Risk)
	if err != nil {
		return nil, errors.Errorf("decoding risk: %w", err)
	}

	ch, err := internalcharm.MakeChannel(channel.Track, risk.String(), channel.Branch)
	if err != nil {
		return nil, errors.Errorf("making channel: %w", err)
	}
	return &ch, nil
}

func decodeRisk(r deployment.ChannelRisk) (internalcharm.Risk, error) {
	switch r {
	case deployment.RiskStable:
		return internalcharm.Stable, nil
	case deployment.RiskCandidate:
		return internalcharm.Candidate, nil
	case deployment.RiskBeta:
		return internalcharm.Beta, nil
	case deployment.RiskEdge:
		return internalcharm.Edge, nil
	default:
		return "", errors.Errorf("unsupported risk %q", r)
	}
}

// decodeApplicationConfig decodes the application config from the domain
// representation into the internal charm config representation.
func decodeApplicationConfig(cfg map[string]application.ApplicationConfig) (internalcharm.Config, error) {
	if len(cfg) == 0 {
		return nil, nil
	}

	result := make(internalcharm.Config)
	for k, v := range cfg {
		if v.Value == nil {
			result[k] = nil
			continue
		}
		coercedV, err := coerceValue(v.Type, *v.Value)
		if err != nil {
			return nil, errors.Errorf("coerce config value for key %q: %w", k, err)
		}
		result[k] = coercedV
	}
	return result, nil
}

func coerceValue(t charm.OptionType, value string) (any, error) {
	switch t {
	case charm.OptionString, charm.OptionSecret:
		return value, nil
	case charm.OptionInt:
		intValue, err := strconv.Atoi(value)
		if err != nil {
			return nil, errors.Errorf("cannot convert string %q to int: %w", value, err)
		}
		return intValue, nil
	case charm.OptionFloat:
		floatValue, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, errors.Errorf("cannot convert string %q to float: %w", value, err)
		}
		return floatValue, nil
	case charm.OptionBool:
		boolValue, err := strconv.ParseBool(value)
		if err != nil {
			return nil, errors.Errorf("cannot convert string %q to bool: %w", value, err)
		}
		return boolValue, nil
	default:
		return nil, errors.Errorf("unknown config type %q", t)
	}
}

func (s *ProviderService) makeSetCharmStateArg(
	ctx context.Context,
	charmID corecharm.ID,
	setCharmParams application.SetCharmParams,
	toCreate []domainstorage.DirectiveArg,
	toUpdate []domainstorage.DirectiveArg,
) (application.SetCharmStateParams, error) {
	newCharmResources, err := s.st.GetCharmMetadataResources(ctx, charmID)
	if err != nil {
		return application.SetCharmStateParams{}, errors.Errorf(
			"getting charm resource metadata: %w", err,
		)
	}
	replacementResourceUUIDs := make(map[string]string, len(newCharmResources))
	repositoryResourceUUIDs := make(map[string]string, len(newCharmResources))
	for name := range newCharmResources {
		replacementUUID, err := resource.NewUUID()
		if err != nil {
			return application.SetCharmStateParams{}, errors.Errorf(
				"generating replacement resource UUID: %w", err,
			)
		}
		replacementResourceUUIDs[name] = replacementUUID.String()
		repositoryUUID, err := resource.NewUUID()
		if err != nil {
			return application.SetCharmStateParams{}, errors.Errorf(
				"generating repository resource UUID: %w", err,
			)
		}
		repositoryResourceUUIDs[name] = repositoryUUID.String()
	}
	channel, err := encodeChannel(setCharmParams.CharmOrigin.Channel)
	if err != nil {
		return application.SetCharmStateParams{}, errors.Errorf("encoding charm channel: %w", err)
	}

	var platform *deployment.Platform
	if setCharmParams.CharmOrigin.Platform != (corecharm.Platform{}) {
		encodedPlatform, err := encodePlatform(setCharmParams.CharmOrigin.Platform)
		if err != nil {
			return application.SetCharmStateParams{}, errors.Errorf("encoding charm platform: %w", err)
		}
		platform = &encodedPlatform
	}

	return application.SetCharmStateParams{
		Channel:                   channel,
		Platform:                  platform,
		EndpointBindings:          setCharmParams.EndpointBindings,
		StorageDirectivesToCreate: toCreate,
		StorageDirectivesToUpdate: toUpdate,
		ReplacementResourceUUIDs:  replacementResourceUUIDs,
		RepositoryResourceUUIDs:   repositoryResourceUUIDs,
		ResourceIDs: transform.Map(setCharmParams.ResourceIDs,
			func(k string, v resource.UUID) (string, string) { return k, v.String() }),
	}, nil
}

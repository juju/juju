// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/juju/caas"
	coreapplication "github.com/juju/juju/core/application"
	corestorage "github.com/juju/juju/core/storage"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/internal"
	"github.com/juju/juju/domain/application/service/storage"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	domainnetwork "github.com/juju/juju/domain/network"
	domainstorage "github.com/juju/juju/domain/storage"
)

// StorageDirectiveOverrides represents override instructions for application
// storage directives to alter the default values a new application will
// receive.
type StorageDirectiveOverrides = storage.StorageDirectiveOverride

type StorageService interface {
	// GetApplicationStorageDirectivesInfo returns the persisted storage
	// directives for an application's current charm, ordered by storage name.
	// If the application has no storage directives, an empty slice is returned.
	//
	// The following errors may be expected:
	// - [coreerrors.NotValid] when the supplied application UUID is not valid.
	// - [applicationerrors.ApplicationNotFound] when the application does not
	// exist.
	GetApplicationStorageDirectivesInfo(
		ctx context.Context,
		appUUID coreapplication.UUID,
	) ([]application.ApplicationStorageDirective, error)

	// GetApplicationStorageDirectiveInfoByName returns the persisted storage
	// directive for a single named storage on an application's current charm.
	//
	// The following errors may be expected:
	// - [coreerrors.NotValid] when the supplied application UUID is not valid.
	// - [corestorage.InvalidStorageName] when the supplied storage name is not
	// valid.
	// - [applicationerrors.ApplicationNotFound] when the application does not
	// exist.
	// - [applicationerrors.StorageNameNotSupported] when no storage directive
	// exists for the named storage on the application.
	GetApplicationStorageDirectiveInfoByName(
		ctx context.Context,
		appUUID coreapplication.UUID,
		storageName corestorage.Name,
	) (application.ApplicationStorageDirective, error)

	// GetApplicationStorageDirectives returns the storage directives and
	// associated charm storage metadata set for an application's current charm.
	// If the application does not have any storage directives set then an empty
	// result is returned.
	//
	// The following error types can be expected:
	// - [github.com/juju/juju/domain/application/errors.ApplicationNotFound]
	// when the application no longer exists.
	GetApplicationStorageDirectives(
		context.Context, coreapplication.UUID,
	) ([]internal.StorageDirective, error)

	// MakeRegisterExistingCAASUnitStorageArg is responsible for constructing the
	// storage arguments for registering an existing caas unit in the model. This
	// ends up being a set of arguments that are making sure eventual consistency
	// of the unit's storage.MakeRegisterExistingCAASUnitStorageArg
	//
	// The following errors may be expected:
	// - [applicationerrors.UnitNotFound] when the unit no longer exists.
	MakeRegisterExistingCAASUnitStorageArg(
		ctx context.Context,
		unitUUID coreunit.UUID,
		attachmentNetNodeUUID domainnetwork.NetNodeUUID,
		providerFilesystemInfo []caas.FilesystemInfo,
	) (domainstorage.RegisterUnitStorageArg, error)

	// MakeRegisterNewCAASUnitStorageArg is responsible for constructing the storage
	// arguments for registering a new caas unit in the model.
	//
	// The following errors may be expected:
	// - [applicationerrors.ApplicationNotFound] when the application no longer
	// exists.
	MakeRegisterNewCAASUnitStorageArg(
		ctx context.Context,
		appUUID coreapplication.UUID,
		attachmentNetNodeUUID domainnetwork.NetNodeUUID,
		providerFilesystemInfo []caas.FilesystemInfo,
	) (domainstorage.RegisterUnitStorageArg, error)

	// MakeApplicationStorageDirectiveArgs creates a slice of
	// [domainstorage.DirectiveArg] from a set of overrides
	// and the charm storage information. The resultant directives are a merging of
	// all the data sources to form an approximation of what the storage directives
	// for an application should be.
	//
	// The directives SHOULD still be validated.
	MakeApplicationStorageDirectiveArgs(
		ctx context.Context,
		directiveOverrides map[string]storage.StorageDirectiveOverride,
		charmMetaStorage map[string]internalcharm.Storage,
	) ([]domainstorage.DirectiveArg, error)

	// MakeUnitStorageArgs creates the storage arguments required for a unit in
	// the model. This func looks at the set of directives for the unit and the
	// existing storage available. From this any new instances that need to be
	// created are calculated and all storage attachments are added.
	//
	// The attach netnode uuid argument tell this func what enitities are being
	// attached to in the model.
	//
	// Existing storage supplied to this function will not be included in the
	// storage ownership of the unit. It is expected the unit owns or will own
	// this storage.
	//
	// No guarantee is made that existing storage supplied to this func will be
	// used in its entirety. If a storage directive has less demand then what
	// is supplied it is possible that some existing storage will be unused. It
	// is up to the caller to validate what storage was and wasn't used by
	// looking at the storage attachments.
	MakeUnitStorageArgs(
		ctx context.Context,
		attachNetNodeUUID domainnetwork.NetNodeUUID,
		storageDirectives []internal.StorageDirective,
		existingStorage []internal.StorageInstanceComposition,
		existingStorageAttachments []domainstorage.StorageAttachmentComposition,
	) (domainstorage.CreateUnitStorageArg, error)

	// MakeIAASUnitStorageArgs returns [domainstorage.CreateIAASUnitStorageArg]
	// that
	// complement the unit storage arguments provided for IAAS units.
	MakeIAASUnitStorageArgs(
		ctx context.Context,
		storageInst []domainstorage.CreateUnitStorageInstanceArg,
	) (domainstorage.CreateIAASUnitStorageArg, error)

	// MakeUnitAddStorageArgs creates the storage arguments required to
	// add storage to a unit. This is similar to [MakeUnitStorageArgs]
	// but without processing existing storage.
	// The details of the new instances are calculated and all the
	// required storage attachments are added.
	MakeUnitAddStorageArgs(
		ctx context.Context,
		unitUUID coreunit.UUID,
		addCount uint32,
		storageDirectives internal.StorageDirective,
	) (domainstorage.UnitAddStorageArg, error)

	// ValidateApplicationStorageDirectiveOverrides checks a set of storage
	// directive overrides to make sure they are valid with respect to the charms
	// storage definitions.
	ValidateApplicationStorageDirectiveOverrides(
		ctx context.Context,
		charmStorageDefs map[string]internal.CharmStorageDefinitionForValidation,
		overrides map[string]storage.StorageDirectiveOverride,
	) error

	// ValidateCharmStorage is responsible for iterating over all of a charms
	// storage requirements and making sure they are valid for deploying as an
	// application.
	//
	// The following errors may be returned:
	// - [domainapplicationerrors].CharmStorageLocationProhibited when one of
	// the charms storage definitions request a location that is prohibited by
	// Juju.
	ValidateCharmStorage(
		ctx context.Context,
		charmStorageDefs map[string]internalcharm.Storage,
	) error

	// GetUnitStorageDirectiveByName returns the named storage directive for the unit.
	// The following errors may be expected:
	// - [coreerrors.NotValid] when the supplied unit uuid is not valid.
	// - [applicationerrors.StorageNameNotSupported] if the named storage does not exist.
	GetUnitStorageDirectiveByName(
		ctx context.Context,
		uuid coreunit.UUID,
		storageName corestorage.Name,
	) (internal.StorageDirective, error)

	// ReconcileStorageDirectivesAgainstCharmStorage reconciles existing application storage directives
	// and adds any new storage definitions.
	ReconcileStorageDirectivesAgainstCharmStorage(
		ctx context.Context,
		existingStorageDirectives []internal.StorageDirective,
		newCharmStorages map[string]internalcharm.Storage,
	) (
		toCreate []domainstorage.DirectiveArg,
		toUpdate []domainstorage.DirectiveArg,
		err error,
	)

	// MakeAttachStorageInstanceToUnitArg builds the arguments required to attach
	// an existing storage instance to a unit. It constructs the attachment
	// details, expected attachment checks, and unit precondition checks.
	//
	// This function does not perform validation; callers must validate inputs
	// before invoking it.
	MakeAttachStorageInstanceToUnitArg(
		context.Context,
		domainstorage.StorageInstanceInfoForUnitAttach,
	) (domainstorage.AttachStorageInstanceToUnitArg, error)
}

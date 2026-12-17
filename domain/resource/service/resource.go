// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"io"
	"regexp"
	"slices"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/logger"
	coreresource "github.com/juju/juju/core/resource"
	coreresourcestore "github.com/juju/juju/core/resource/store"
	coreunit "github.com/juju/juju/core/unit"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	containerimageresourcestoreerrors "github.com/juju/juju/domain/containerimageresourcestore/errors"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/removal"
	"github.com/juju/juju/domain/resource"
	resourceerrors "github.com/juju/juju/domain/resource/errors"
	"github.com/juju/juju/internal/errors"
	objectstoreerrors "github.com/juju/juju/internal/objectstore/errors"
)

// State describes retrieval and persistence methods for resource.
type State interface {
	// AddResourcesBeforeApplication adds the details of which resource
	// revision to use before the application exists in the model. The
	// charm and resource metadata must exist.
	AddResourcesBeforeApplication(ctx context.Context, arg resource.AddResourcesBeforeApplicationArgs) ([]coreresource.UUID, error)

	// VerifyApplicationExistsForResource returns whether an application
	// exists for the given resource UUID.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ApplicationNotFound] is returned if the
	//     application is not found.
	VerifyApplicationExistsForResource(ctx context.Context, resourceUUID coreresource.UUID) error

	// DeleteApplicationResources removes all associated resources of a given
	// application identified by its UUID.
	DeleteApplicationResources(ctx context.Context, applicationID coreapplication.UUID) error

	// DeleteResourcesAddedBeforeApplication removes all resources for the
	// given resource UUIDs. These resource UUIDs must have been returned
	// by AddResourcesBeforeApplication.
	DeleteResourcesAddedBeforeApplication(ctx context.Context, resUUIDs []coreresource.UUID) error

	// DeleteUnattachedPendingResources deletes resources staged for the given
	// application name that have no application link, together with their file
	// and container image store links and their own object store path aliases.
	// Object store or container image metadata is deleted only when no
	// remaining path alias, resource or charm references it.
	DeleteUnattachedPendingResources(ctx context.Context, applicationName string, resourceNames []string) error

	// DeleteUnitResources deletes the association of resources with a specific
	// unit.
	DeleteUnitResources(ctx context.Context, uuid coreunit.UUID) error

	// GetApplicationResourceID returns the ID of the application resource
	// specified by natural key of application and resource name.
	GetApplicationResourceID(ctx context.Context, args resource.GetApplicationResourceIDArgs) (coreresource.UUID, error)

	// GetUnitResourceID returns the ID of the resource selected by a unit for a
	// logical resource name.
	GetUnitResourceID(ctx context.Context, unitName, resourceName string) (coreresource.UUID, error)

	// GetResourceUUIDByApplicationAndResourceName returns the UUID of the
	// application resource specified by natural key of application and resource
	// name.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ApplicationNotFound] is returned if the
	//     application is not found.
	//   - [resourceerrors.ResourceNotFound] if no resource with name exists for
	//     given application.
	GetResourceUUIDByApplicationAndResourceName(ctx context.Context, appName, resName string) (coreresource.UUID, error)

	// ListResources returns the list of resource for the given application.
	ListResources(ctx context.Context, applicationID coreapplication.UUID) (coreresource.ApplicationResources, error)

	// ListAllModelResources returns the application resources to export for
	// all applications in the model.
	ListAllModelResources(ctx context.Context) ([]coreresource.Resource, error)

	// GetResource returns the identified resource linked to an application.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ResourceNotFound] if no resource is found or its
	//  application is not found.
	GetResource(ctx context.Context, resourceUUID coreresource.UUID) (coreresource.Resource, error)

	// GetResourceWithoutApplication returns the identified resource without
	// requiring it to be linked to an application. The application name will
	// be included if available.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ResourceNotFound] if no resource is found.
	GetResourceWithoutApplication(
		ctx context.Context,
		resourceUUID coreresource.UUID,
	) (coreresource.Resource, error)

	// GetResourceNameAndType returns the name and resource type for the given
	// resource UUID.
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ResourceNotFound] if no resource with name exists for
	//     given application.
	GetResourceNameAndType(ctx context.Context, resourceUUID coreresource.UUID) (string, string, error)

	// GetResourcesByApplicationUUID returns the list of resource for the given
	// application.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ApplicationNotFound] if the application UUID is not an
	//     existing one.
	//
	// If the application exists but doesn't have any resources, no error are
	// returned, the result just contains an empty list.
	GetResourcesByApplicationUUID(
		ctx context.Context,
		applicationID coreapplication.UUID,
	) ([]coreresource.Resource, error)

	// GetResourceStorageKey returns the key used to retrieve the resource's
	// content from its resource store.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.StoredResourceNotFound] if the resource has no stored
	//     content.
	GetResourceStorageKey(ctx context.Context, resourceUUID coreresource.UUID) (string, error)

	// RecordStoredResource records a stored resource along with who retrieved
	// it.
	//
	// The following error types can be expected to be returned:
	// - [resourceerrors.StoredResourceNotFound] if the stored resource at the
	//   storageID cannot be found.
	// - [resourceerrors.StoredResourceAlreadyExists] if a resource is already
	// stored for this resource UUID.
	RecordStoredResource(ctx context.Context, args resource.RecordStoredResourceArgs) error

	// SetUnitResource sets the resource metadata for a specific unit.
	//
	// The following error types can be expected to be returned:
	//  - [resourceerrors.UnitNotFound] if the unit id doesn't belong to an
	//    existing unit.
	//  - [resourceerrors.ResourceNotFound] if the resource id doesn't belong
	//    to an existing resource.
	SetUnitResource(ctx context.Context, resourceUUID coreresource.UUID, unitUUID coreunit.UUID) error

	// SetRepositoryResources sets the "polled" resource for the
	// application to the provided values. A changed revision or charm creates
	// an immutable replacement; only last-polled time is updated in place.
	SetRepositoryResources(ctx context.Context, config resource.StateSetRepositoryResourcesArgs) error

	// UpdateUploadResource creates and selects an immutable replacement for an
	// uploaded resource. The previous resource and its stored content are
	// retained.
	UpdateUploadResource(
		ctx context.Context,
		arg resource.StateUpdateUploadResourceArgs,
	) error

	// ImportResources sets resources imported in migration. It first builds all the
	// resources to insert from the arguments, then inserts them at the end so as to
	// wait as long as possible before turning into a write transaction.
	//
	// The following error types can be expected to be returned:
	//   - [resourceerrors.ResourceNotFound] if the resource metadata cannot be
	//     found on the charm.
	//   - [resourceerrors.ApplicationNotFound] if the application name of an
	//     application resource cannot be found in the database.
	//   - [resourceerrors.UnitNotFound] if the unit name of a unit resource cannot
	//     be found in the database.
	//   - [resourceerrors.OriginNotValid] if the resource origin is not valid.
	ImportResources(ctx context.Context, args resource.ImportResourcesArgs) error
}

type ResourceStoreGetter interface {
	// GetResourceStore returns the appropriate  ResourceStore for the
	// given resource type.
	GetResourceStore(context.Context, charmresource.Type) (coreresourcestore.ResourceStore, error)
}

const (
	// applicationSnippet is a non-compiled regexp that can be composed with
	// other snippets to form a valid application regexp.
	applicationSnippet = "(?:[a-z][a-z0-9]*(?:-[a-z0-9]*[a-z][a-z0-9]*)*)"
)

var validApplication = regexp.MustCompile("^" + applicationSnippet + "$")

// Service provides the API for working with resources.
type Service struct {
	st     State
	logger logger.Logger

	resourceStoreGetter ResourceStoreGetter
}

// NewService returns a new service reference wrapping the input state.
func NewService(
	st State,
	resourceStoreGetter ResourceStoreGetter,
	logger logger.Logger,
) *Service {
	return &Service{
		st:                  st,
		resourceStoreGetter: resourceStoreGetter,
		logger:              logger,
	}
}

// DeleteApplicationResources removes the resources of a specified application.
// It should be called after all resources have been unlinked from potential
// units by DeleteUnitResources and their associated data removed from store.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] is returned if the application
//     ID is not valid.
//   - [resourceerrors.CleanUpStateNotValid] is returned is there is
//     remaining units or stored resources which are still associated with
//     application resources.
func (s *Service) DeleteApplicationResources(
	ctx context.Context,
	applicationID coreapplication.UUID,
) error {
	if err := applicationID.Validate(); err != nil {
		return applicationerrors.ApplicationUUIDNotValid
	}
	return s.st.DeleteApplicationResources(ctx, applicationID)
}

// DeleteUnitResources unlinks the resources associated to a unit by its UUID.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.UnitUUIDNotValid] is returned if the unit ID is not
//     valid.
func (s *Service) DeleteUnitResources(
	ctx context.Context,
	uuid coreunit.UUID,
) error {
	if err := uuid.Validate(); err != nil {
		return applicationerrors.UnitUUIDNotValid
	}
	return s.st.DeleteUnitResources(ctx, uuid)
}

// GetApplicationResourceID returns the ID of the application resource specified
// by natural key of application and resource name.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNameNotValid] if no resource name is provided
//     in the args.
//   - [coreerrors.NotValid] is returned if the application UUID is not valid.
//   - [resourceerrors.ResourceNotFound] if no resource with name exists for
//     given application.
func (s *Service) GetApplicationResourceID(
	ctx context.Context,
	args resource.GetApplicationResourceIDArgs,
) (coreresource.UUID, error) {
	if err := args.ApplicationUUID.Validate(); err != nil {
		return "", errors.Errorf("application UUID: %w", err)
	}
	if args.Name == "" {
		return "", resourceerrors.ResourceNameNotValid
	}
	return s.st.GetApplicationResourceID(ctx, args)
}

// GetUnitResourceID returns the ID of the resource selected by a unit for a
// logical resource name.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNameNotValid] if no resource name is provided.
//   - [coreunit.InvalidUnitName] if the unit name is not valid.
//   - [applicationerrors.UnitNotFound] if the unit does not exist.
//   - [resourceerrors.ResourceNotFound] if the unit has no resource with the
//     supplied name.
func (s *Service) GetUnitResourceID(
	ctx context.Context,
	args resource.GetUnitResourceIDArgs,
) (coreresource.UUID, error) {
	if err := args.UnitName.Validate(); err != nil {
		return "", errors.Errorf("unit name: %w", err)
	}
	if args.Name == "" {
		return "", resourceerrors.ResourceNameNotValid
	}
	return s.st.GetUnitResourceID(ctx, args.UnitName.String(), args.Name)
}

// GetResourceUUIDByApplicationAndResourceName returns the ID of the application
// resource specified by natural key of application and resource name.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ApplicationNotFound] is returned if the application is
//     not found.
//   - [resourceerrors.ResourceNotFound] if no resource with name exists for
//     given application.
//   - [resourceerrors.ResourceNameNotValid] if no resource name is provided
//     in the args.
//   - [applicationerrors.ApplicationNameNotValid] if the application name is
//     invalid.
func (s *Service) GetResourceUUIDByApplicationAndResourceName(
	ctx context.Context,
	appName, resName string,
) (coreresource.UUID, error) {
	if resName == "" {
		return "", resourceerrors.ResourceNameNotValid
	}
	if !isValidApplicationName(appName) {
		return "", applicationerrors.ApplicationNameNotValid
	}
	return s.st.GetResourceUUIDByApplicationAndResourceName(ctx, appName, resName)
}

// ListResources returns the resource data for the given application including
// application, unit and repository resource data. Unit data is only included
// for machine units. Repository resource data is included if it exists.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] is returned if the application UUID
//     is not valid.
//   - [resourceerrors.ApplicationNotFound] when the specified application
//     does not exist.
//
// No error is returned if the provided application has no resource.
func (s *Service) ListResources(
	ctx context.Context,
	applicationID coreapplication.UUID,
) (coreresource.ApplicationResources, error) {
	if err := applicationID.Validate(); err != nil {
		return coreresource.ApplicationResources{}, errors.Errorf("%w: %w", err, applicationerrors.ApplicationUUIDNotValid)
	}
	return s.st.ListResources(ctx, applicationID)
}

// ListAllModelResources returns the application resources to export for all
// applications in the model. This gives the migration worker the resource
// references it needs for the binary transfer path.
func (s *Service) ListAllModelResources(ctx context.Context) ([]coreresource.Resource, error) {
	resources, err := s.st.ListAllModelResources(ctx)
	return resources, errors.Capture(err)
}

// GetResourcesByApplicationUUID retrieves resources associated with a specific
// application UUID.
// Returns a slice of resources or an error if the operation fails.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] is returned if the application UUID
//     is not valid.
//   - [resourceerrors.ApplicationNotFound] is returned if the application UUID
//     is not an existing one.
//
// If the application doesn't have any resources, no error are
// returned, the result just contain an empty list.
func (s *Service) GetResourcesByApplicationUUID(
	ctx context.Context, applicationID coreapplication.UUID,
) ([]coreresource.Resource, error) {
	if err := applicationID.Validate(); err != nil {
		return nil, errors.Errorf("%w: %w", err, applicationerrors.ApplicationUUIDNotValid)
	}
	return s.st.GetResourcesByApplicationUUID(ctx, applicationID)
}

// GetResource returns the identified resource linked to an application.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if resource does
//     exist, or does not have a linked application.
func (s *Service) GetResource(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (coreresource.Resource, error) {
	if err := resourceUUID.Validate(); err != nil {
		return coreresource.Resource{}, errors.Errorf("resource id: %w", err)
	}
	return s.st.GetResource(ctx, resourceUUID)
}

// GetResourceWithoutApplication returns the identified resource,
// without validation of its application.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if resource does
//     exist, or does not have a linked application.
func (s *Service) GetResourceWithoutApplication(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (coreresource.Resource, error) {
	if err := resourceUUID.Validate(); err != nil {
		return coreresource.Resource{}, errors.Errorf("resource id: %w", err)
	}
	return s.st.GetResourceWithoutApplication(ctx, resourceUUID)
}

// StoreResource adds the resource to blob storage and updates the metadata.
// It also sets the retrieval information for the resource. The identified
// resource is returned. An application is not required, as it may not
// exist yet, e.g. when uploading a local resource during deploy.
//
// For file resources, Size and Fingerprint must match the bytes stored.
// Container image resources are parsed and their canonical values are used.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if the resource UUID cannot be
//     found.
//   - [resourceerrors.RetrievedByTypeNotValid] if the retrieved by type is
//     invalid.
//   - [resourceerrors.StoredResourceAlreadyExists] if a resource is already
//     stored for this resource UUID.
//   - [containerimageresourcestoreerrors.ContainerImageResourceTooLarge] if
//     a container image metadata blob exceeds its maximum size.
func (s *Service) StoreResource(
	ctx context.Context,
	args resource.StoreResourceArgs,
) (coreresource.Resource, error) {
	if err := args.Validate(); err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	err := s.storeResource(ctx, args, false)
	if err != nil {
		return coreresource.Resource{}, err
	}

	return s.st.GetResourceWithoutApplication(ctx, args.ResourceUUID)
}

// StoreResourceAndIncrementCharmModifiedVersion adds the application resource
// to blob storage and updates the metadata. It sets the retrieval information
// for the resource and also increments the charm modified version for the
// resources' application. The identified resource is returned.
//
// For file resources, Size and Fingerprint must match the bytes stored.
// Container image resources are parsed and their canonical values are used.
//
// If storing a blob for a resource that already has a blob stored, the old blob
// will be replaced and removed from the store.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationNotFound] if the application UUID is not an
//     existing one.
//   - [resourceerrors.ResourceNotFound] if the resource UUID cannot be
//     found.
//   - [resourceerrors.RetrievedByTypeNotValid] if the retrieved by type is
//     invalid.
//   - [containerimageresourcestoreerrors.ContainerImageResourceTooLarge] if
//     a container image metadata blob exceeds its maximum size.
func (s *Service) StoreResourceAndIncrementCharmModifiedVersion(
	ctx context.Context,
	args resource.StoreResourceArgs,
) (coreresource.Resource, error) {
	if err := args.Validate(); err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	if err := s.st.VerifyApplicationExistsForResource(ctx, args.ResourceUUID); err != nil {
		return coreresource.Resource{}, errors.Capture(err)
	}

	err := s.storeResource(ctx, args, true)
	if err != nil {
		return coreresource.Resource{}, err
	}

	return s.st.GetResource(ctx, args.ResourceUUID)
}

func (s *Service) storeResource(
	ctx context.Context,
	args resource.StoreResourceArgs,
	incrementCharmModifiedVersion bool,
) (err error) {
	resName, resType, err := s.st.GetResourceNameAndType(ctx, args.ResourceUUID)
	if err != nil {
		return errors.Errorf("getting resource: %w", err)
	}

	resourceType, err := charmresource.ParseType(resType)
	if err != nil {
		return errors.Errorf("parsing resource type %q: %w", resType, err)
	}

	store, err := s.resourceStoreGetter.GetResourceStore(ctx, resourceType)
	if err != nil {
		return errors.Errorf("getting resource store for %s: %w", resourceType.String(), err)
	}

	path := args.ResourceUUID.String()
	storageUUID, size, fingerprint, err := store.Put(
		ctx,
		path,
		args.Reader,
		args.Size,
		coreresourcestore.NewFingerprint(args.Fingerprint.Fingerprint),
	)
	if errors.Is(err, objectstoreerrors.ObjectAlreadyExists) ||
		errors.Is(err, containerimageresourcestoreerrors.ContainerImageMetadataAlreadyStored) {
		return resourceerrors.StoredResourceAlreadyExists
	} else if err != nil {
		return errors.Errorf("putting resource %q in store: %w", resName, err)
	}

	// Remove the blob if recording fails or a claims mismatch is detected.
	defer func() {
		if err != nil {
			rErr := store.Remove(ctx, path)
			if rErr != nil {
				s.logger.Errorf(ctx, "removing resource %s from store: %w", rErr)
			}
		}
	}()

	// Container image storage parses and re-serializes metadata, so its derived
	// values can differ from claims provided by Charmhub or older controllers.
	// Keep the canonical values and log the divergence at info level. Other
	// resource types must match their claims; reject a mismatch instead of
	// recording inconsistent metadata.
	if size != args.Size || fingerprint.String() != args.Fingerprint.String() {
		if resourceType == charmresource.TypeContainerImage {
			s.logger.Infof(ctx,
				"stored container image resource %q with derived size %d and fingerprint %s; claimed size %d and fingerprint %s",
				resName, size, fingerprint.String(), args.Size, args.Fingerprint.String())
		} else {
			return errors.Errorf(
				"stored resource %q has size %d and fingerprint %s, expected size %d and fingerprint %s",
				resName, size, fingerprint.String(), args.Size, args.Fingerprint.String())
		}
	}

	err = s.st.RecordStoredResource(
		ctx,
		resource.RecordStoredResourceArgs{
			ResourceUUID:                  args.ResourceUUID,
			StorageID:                     storageUUID,
			RetrievedBy:                   args.RetrievedBy,
			RetrievedByType:               args.RetrievedByType,
			ResourceType:                  resourceType,
			IncrementCharmModifiedVersion: incrementCharmModifiedVersion,
			Size:                          size,
			SHA384:                        fingerprint.String(),
		},
	)
	if err != nil {
		return errors.Errorf("recording stored resource %q: %w", resName, err)
	}

	return err
}

// OpenResource returns the details of and a reader for the resource.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if the specified resource does not
//     exist.
//   - [resourceerrors.StoredResourceNotFound] if the specified resource is not
//     in the resource store.
func (s *Service) OpenResource(
	ctx context.Context,
	resourceUUID coreresource.UUID,
) (coreresource.Resource, io.ReadCloser, error) {
	if err := resourceUUID.Validate(); err != nil {
		return coreresource.Resource{}, nil, errors.Errorf("resource id: %w", err)
	}

	res, err := s.st.GetResourceWithoutApplication(ctx, resourceUUID)
	if err != nil {
		return coreresource.Resource{}, nil, err
	}

	store, err := s.resourceStoreGetter.GetResourceStore(ctx, res.Type)
	if err != nil {
		return coreresource.Resource{}, nil, errors.Errorf("getting resource store for %s: %w", res.Type.String(), err)
	}

	storageKey, err := s.st.GetResourceStorageKey(ctx, resourceUUID)
	if err != nil {
		return coreresource.Resource{}, nil, errors.Capture(err)
	}

	reader, size, err := store.Get(ctx, storageKey)
	if errors.Is(err, objectstoreerrors.ObjectNotFound) ||
		errors.Is(err, containerimageresourcestoreerrors.ContainerImageMetadataNotFound) {
		return coreresource.Resource{}, nil, resourceerrors.StoredResourceNotFound
	} else if err != nil {
		return coreresource.Resource{}, nil, errors.Errorf("getting resource from store: %w", err)
	}

	if res.Size != size {
		return coreresource.Resource{}, nil, errors.Errorf("unexpected size for stored resource %s: expected %d, got %d", res.Name, res.Size, size)
	}

	return res, reader, nil
}

// SetUnitResource sets the unit as using the resource.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.UnitNotFound] if the unit id doesn't belong to an
//     existing unit.
//   - [resourceerrors.ResourceNotFound] if the resource id doesn't belong
//     to an existing resource.
func (s *Service) SetUnitResource(
	ctx context.Context,
	resourceUUID coreresource.UUID,
	unitUUID coreunit.UUID,
) error {
	if err := resourceUUID.Validate(); err != nil {
		return errors.Errorf("resource id: %w", err)
	}

	if err := unitUUID.Validate(); err != nil {
		return errors.Errorf("unit uuid: %w", err)
	}

	err := s.st.SetUnitResource(ctx, resourceUUID, unitUUID)
	if err != nil {
		return errors.Errorf("recording resource for unit: %w", err)
	}
	return nil
}

// SetRepositoryResources updates the last available revision of resources
// from charm repository for a specific application.
// Updates are last-write-wins; callers must submit them in polling order.
//
// The following error types can be expected to be returned:
//   - [applicationerrors.ApplicationUUIDNotValid] is returned if the
//     Application UUID is not valid.
//   - [resourceerrors.CharmIDNotValid] is returned if the charm ID is not
//     valid.
//   - [resourceerrors.ArgumentNotValid] is returned if LastPolled is zero,
//     if the length of Info is zero or if any info are invalid.
//   - [resourceerrors.ApplicationNotFound] if the specified application does
//     not exist.
func (s *Service) SetRepositoryResources(
	ctx context.Context,
	args resource.SetRepositoryResourcesArgs,
) error {
	if err := args.ApplicationUUID.Validate(); err != nil {
		return errors.Errorf("%w: %w", applicationerrors.ApplicationUUIDNotValid, err)
	}
	if err := args.CharmID.Validate(); err != nil {
		return errors.Errorf("%w: %w", resourceerrors.CharmIDNotValid, err)
	}
	if len(args.Info) == 0 {
		return errors.Errorf("empty Info: %w", resourceerrors.ArgumentNotValid)
	}
	for _, info := range args.Info {
		if err := info.Validate(); err != nil {
			return errors.Errorf("%w: resource: %w", resourceerrors.ArgumentNotValid, err)
		}
	}
	if args.LastPolled.IsZero() {
		return errors.Errorf("zero LastPolled: %w", resourceerrors.ArgumentNotValid)
	}
	replacementUUIDs := make(map[string]string, len(args.Info))
	removalJobUUIDs := make(map[string]string, len(args.Info))
	for _, info := range args.Info {
		replacementUUID, err := coreresource.NewUUID()
		if err != nil {
			return errors.Capture(err)
		}
		replacementUUIDs[info.Name] = replacementUUID.String()
		removalJobUUID, err := removal.NewUUID()
		if err != nil {
			return errors.Capture(err)
		}
		removalJobUUIDs[info.Name] = removalJobUUID.String()
	}
	return s.st.SetRepositoryResources(ctx, resource.StateSetRepositoryResourcesArgs{
		SetRepositoryResourcesArgs: args,
		ReplacementUUIDs:           replacementUUIDs,
		RemovalJobUUIDs:            removalJobUUIDs,
	})
}

// AddResourcesBeforeApplication stages the resource revisions to use before an
// application is created or its charm is changed. The charm and resource
// metadata must exist. The resources are activated by the application
// operation using the returned UUIDs.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ArgumentNotValid] is returned if the origin is store and
//     the revision is empty; or the CharmLocator is zero.
//   - [resourceerrors.ResourceNameNotValid] is returned if resource name is
//     empty.
//   - [applicationerrors.ApplicationNameNotFound] if the specified application
//     does not exist.
func (s *Service) AddResourcesBeforeApplication(ctx context.Context, arg resource.AddResourcesBeforeApplicationArgs) ([]coreresource.UUID, error) {
	if arg.CharmLocator.IsZero() {
		return nil, errors.Errorf("charm locator is zero: %w", resourceerrors.ArgumentNotValid)
	}
	if !isValidApplicationName(arg.ApplicationName) {
		return nil, errors.Errorf("application name : %w", applicationerrors.ApplicationNameNotValid)
	}
	for _, res := range arg.ResourceDetails {
		if res.Name == "" {
			return nil, errors.Errorf("resource name is empty: %w", resourceerrors.ResourceNameNotValid)
		}
		if res.Origin == charmresource.OriginStore && res.Revision == nil {
			return nil, errors.Errorf("revision is empty for store resource: %w", resourceerrors.ArgumentNotValid)
		}
		if res.Origin == charmresource.OriginUpload && res.Revision != nil {
			return nil, errors.Errorf("revision is set for upload resource: %w", resourceerrors.ArgumentNotValid)
		}
	}
	resourceUUIDs, err := s.st.AddResourcesBeforeApplication(ctx, arg)
	if err != nil {
		return nil, errors.Errorf("failed to add resources: %w", err)
	}
	return resourceUUIDs, nil
}

// UpdateUploadResource adds a new entry for an uploaded blob in the resource
// table with the desired parameters and sets it on the application. The prior
// immutable resource and its stored content are retained. The new resource UUID
// is returned.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceUUIDNotValid] is returned if the Resource ID is not valid.
func (s *Service) UpdateUploadResource(
	ctx context.Context,
	resourceToUpdate coreresource.UUID,
) (coreresource.UUID, error) {
	if err := resourceToUpdate.Validate(); err != nil {
		return "", errors.Errorf("%w: %w", resourceerrors.ResourceUUIDNotValid, err)
	}

	newResourceUUID, err := coreresource.NewUUID()
	if err != nil {
		return "", errors.Capture(err)
	}
	removalJobUUID, err := removal.NewUUID()
	if err != nil {
		return "", errors.Capture(err)
	}

	stateArgs := resource.StateUpdateUploadResourceArgs{
		ResourceUUID:    resourceToUpdate.String(),
		NewResourceUUID: newResourceUUID.String(),
		RemovalJobUUID:  removalJobUUID.String(),
	}
	err = s.st.UpdateUploadResource(ctx, stateArgs)
	if err != nil {
		return "", err
	}
	return newResourceUUID, nil
}

// DeleteResourcesAddedBeforeApplication removes all resources for the
// given resource UUIDs. These resource UUIDs must have been returned
// by AddResourcesBeforeApplication.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceUUIDNotValid] is returned if the Resource ID is not valid.
func (s *Service) DeleteResourcesAddedBeforeApplication(ctx context.Context, resUUIDs []coreresource.UUID) error {
	for _, resUUID := range resUUIDs {
		if err := resUUID.Validate(); err != nil {
			return errors.Errorf("%w: %w", resourceerrors.ResourceUUIDNotValid, err)
		}
	}
	return s.st.DeleteResourcesAddedBeforeApplication(ctx, resUUIDs)
}

// RemoveUnattachedPendingResources removes resources that were staged for the
// named application and never attached to it. Resources named in resourceNames
// are removed; when resourceNames is empty every resource staged for the
// application is removed.
//
// The caller must hold the application-creation responsibility for the named
// application: concurrent staging for the same application name is not
// supported, and this operation is not safe to run against an application name
// another workflow is actively staging resources for.
//
// The operation removes the pending link, the resource, its file or container
// image store link, and the resource's own object store path alias. Object
// store or container image metadata is removed only when no remaining path
// alias, resource or charm references it, so metadata shared with another
// owner is retained. A resource with an application link is always retained,
// so the operation is safe to repeat after an application creation whose
// result is unknown. The stored payload is reclaimed by the object store once
// its metadata is gone.
func (s *Service) RemoveUnattachedPendingResources(
	ctx context.Context,
	applicationName string,
	resourceNames []string,
) error {
	if !isValidApplicationName(applicationName) {
		return errors.Errorf("application name %q: %w",
			applicationName, applicationerrors.ApplicationNameNotValid)
	}
	if slices.Contains(resourceNames, "") {
		return errors.Errorf("resource name is empty: %w",
			resourceerrors.ResourceNameNotValid)
	}
	return errors.Capture(s.st.DeleteUnattachedPendingResources(ctx, applicationName, resourceNames))
}

// ImportResources sets resources imported in migration. It first builds all the
// resources to insert from the arguments, then inserts them at the end so as to
// wait as long as possible before turning into a write transaction.
//
// The following error types can be expected to be returned:
//   - [resourceerrors.ResourceNotFound] if the resource metadata cannot be
//     found on the charm.
//   - [resourceerrors.ApplicationNotFound] if the application name of an
//     application resource cannot be found in the database.
//   - [resourceerrors.UnitNotFound] if the unit name of a unit resource cannot
//     be found in the database.
//   - [resourceerrors.OriginNotValid] if the resource origin is not valid.
func (s *Service) ImportResources(ctx context.Context, args resource.ImportResourcesArgs) error {
	for _, appArg := range args {
		resourceNames := make(map[string]bool)
		for _, res := range appArg.Resources {
			if res.Name == "" {
				return errors.Errorf("resource on application %s: %w",
					appArg.ApplicationName, resourceerrors.ResourceNameNotValid)
			}
			if _, ok := resourceNames[res.Name]; ok {
				return errors.Errorf("found multiple resources with the name %s: %w", res.Name, resourceerrors.ResourceNameNotValid)
			}
			resourceNames[res.Name] = true

			err := res.Origin.Validate()
			if err != nil {
				return errors.Errorf("origin %s of resource %s on application %s: %w",
					res.Origin, res.Name, appArg.ApplicationName, resourceerrors.OriginNotValid)
			}
		}
	}
	return s.st.ImportResources(ctx, args)
}

// isValidApplicationName returns whether name is a valid application name.
func isValidApplicationName(name string) bool {
	return validApplication.MatchString(name)
}

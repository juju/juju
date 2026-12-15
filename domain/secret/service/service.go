// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"maps"
	"time"

	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/retry"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/trace"
	coreunit "github.com/juju/juju/core/unit"
	domainsecret "github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	backenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/uuid"
)

// NewSecretService returns a new secret service wrapping the specified state.
func NewSecretService(
	secretState State,
	secretBackendState SecretBackendState,
	leaderEnsurer leadership.Ensurer,
	logger logger.Logger,
) *SecretService {
	return &SecretService{
		secretState:        secretState,
		secretBackendState: secretBackendState,
		leaderEnsurer:      leaderEnsurer,
		uuidGenerator:      uuid.NewUUID,
		clock:              clock.WallClock,
		logger:             logger,
	}
}

// SecretService provides the API for working with secrets.
type SecretService struct {
	secretState        State
	secretBackendState SecretBackendState

	uuidGenerator func() (uuid.UUID, error)

	leaderEnsurer leadership.Ensurer

	clock  clock.Clock
	logger logger.Logger
}

// CreateSecretURIs returns the specified number of new secret URIs,
// reserving them for the given accessor so that backend write authority
// can be validated server-side before the secret is persisted.
func (s *SecretService) CreateSecretURIs(ctx context.Context, accessor domainsecret.SecretAccessor, count int) ([]*secrets.URI, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if count <= 0 {
		return nil, errors.Errorf("secret URi count %d %w", count, coreerrors.NotValid)
	}

	modelUUID, err := s.secretState.GetModelUUID(ctx)
	if err != nil {
		return nil, errors.Errorf("getting model uuid: %w", err)
	}

	result := make([]*secrets.URI, count)
	secretIDs := make([]string, count)
	for i := range count {
		result[i] = secrets.NewURI().WithSource(modelUUID.String())
		secretIDs[i] = result[i].ID
	}

	if accessor.Kind == domainsecret.UnitAccessor {
		unitUUID, err := s.secretState.GetUnitUUID(ctx, coreunit.Name(accessor.ID))
		if err != nil {
			return nil, errors.Errorf("getting unit UUID for accessor %q: %w", accessor.ID, err)
		}
		if err := s.secretState.ReserveSecretURIs(ctx, unitUUID, secretIDs); err != nil {
			return nil, errors.Errorf("reserving secret URIs: %w", err)
		}
	}

	return result, nil
}

// GetReservedSecretIDs returns the IDs of secrets that have been reserved
// by the given accessor but not yet persisted to state.
func (s *SecretService) GetReservedSecretIDs(ctx context.Context, accessor domainsecret.SecretAccessor) ([]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if accessor.Kind != domainsecret.UnitAccessor {
		return nil, nil
	}
	unitUUID, err := s.secretState.GetUnitUUID(ctx, coreunit.Name(accessor.ID))
	if err != nil {
		return nil, errors.Errorf("getting unit UUID for accessor %q: %w", accessor.ID, err)
	}
	return s.secretState.GetUnitReservedSecretIDs(ctx, unitUUID)
}

// CreateUserSecret creates a user secret with the specified parameters, returning an error
// satisfying [secreterrors.SecretLabelAlreadyExists] if the secret owner already has
// a secret with the same label.
func (s *SecretService) CreateUserSecret(ctx context.Context, uri *secrets.URI, params CreateUserSecretParams) (errOut error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer func() {
		span.RecordError(errOut)
		span.End()
	}()

	if len(params.Data) == 0 {
		return errors.Errorf("empty secret value %w", coreerrors.NotValid)
	}
	if params.BackendGetter == nil {
		return errors.Errorf("missing user secret backend getter %w", coreerrors.NotValid)
	}

	// TODO(secrets): Generate and reserve a secret URI, instead of accepting
	// one via an argument.

	now := s.clock.Now()
	p := domainsecret.UpsertSecretParams{
		Description: params.Description,
		Label:       params.Label,
		AutoPrune:   params.AutoPrune,
		Checksum:    params.Checksum,
		CreateTime:  now,
		UpdateTime:  now,
	}
	// Take a copy as we may set it to nil below
	// if the content is saved to a backend.
	p.Data = make(map[string]string)
	maps.Copy(p.Data, params.Data)

	backend, backendID, err := params.BackendGetter(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	revId, err := backend.SaveContent(ctx, uri, 1, secrets.NewSecretValue(params.Data))
	if err != nil && !errors.Is(err, coreerrors.NotSupported) {
		return errors.Errorf("saving secret content to backend: %w", err)
	}
	if err == nil {
		defer func() {
			if errOut != nil {
				// If we failed to create the secret, we should delete the
				// secret value from the backend.
				if err2 := backend.DeleteContent(ctx, revId); err2 != nil &&
					!errors.Is(err2, coreerrors.NotSupported) &&
					!errors.Is(err2, secreterrors.SecretRevisionNotFound) {
					s.logger.Warningf(ctx, "failed to delete secret %q: %v", revId, err2)
				}
			}
		}()
		p.Data = nil
		p.ValueRef = &secrets.ValueRef{
			BackendID:  backendID,
			RevisionID: revId,
		}
	}
	revisionID, err := s.uuidGenerator()
	if err != nil {
		return errors.Capture(err)
	}
	p.RevisionUUID = new(revisionID.String())

	modelID, err := s.secretState.GetModelUUID(ctx)
	if err != nil {
		return errors.Errorf("getting model uuid: %w", err)
	}
	rollBack, err := s.secretBackendState.AddSecretBackendReference(ctx, p.ValueRef, modelID, revisionID.String(), uri.ID)
	if err != nil {
		return errors.Capture(err)
	}
	defer func() {
		if errOut != nil {
			if err := rollBack(); err != nil {
				s.logger.Warningf(ctx, "failed to roll back secret reference count: %v", err)
			}
		}
	}()

	if err := s.secretState.CreateUserSecret(ctx, params.Version, uri, p); err != nil {
		return errors.Errorf("creating user secret: %w", err)
	}
	return nil
}

// UpdateUserSecret updates a user secret with the specified parameters, returning an error
// satisfying [secreterrors.SecretNotFound] if the secret does not exist.
// It also returns an error satisfying [secreterrors.SecretLabelAlreadyExists] if
// the secret owner already has a secret with the same label.
// It returns [secreterrors.PermissionDenied] if the secret cannot be managed by the accessor.
func (s *SecretService) UpdateUserSecret(ctx context.Context, uri *secrets.URI, params UpdateUserSecretParams) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if len(params.Data) > 0 && params.BackendGetter == nil {
		return errors.Errorf("missing user secret backend getter %w", coreerrors.NotValid)
	}

	withCaveat, err := s.getManagementCaveat(ctx, uri, params.Accessor)
	if err != nil {
		return errors.Capture(err)
	}

	p := domainsecret.UpsertSecretParams{
		Description: params.Description,
		Label:       params.Label,
		AutoPrune:   params.AutoPrune,
		Checksum:    params.Checksum,
		UpdateTime:  s.clock.Now(),
	}

	return withCaveat(ctx, func(innerCtx context.Context) (errOut error) {
		// Take a copy as we may set it to nil below
		// if the content is saved to a backend.
		if len(params.Data) > 0 {
			p.Data = make(map[string]string)
			maps.Copy(p.Data, params.Data)

			backend, backendID, err := params.BackendGetter(innerCtx)
			if err != nil {
				return errors.Capture(err)
			}

			latestRevision, err := s.secretState.GetLatestRevision(innerCtx, uri)
			if err != nil {
				// Check if the uri exists or not.
				return errors.Capture(err)
			}
			revId, err := backend.SaveContent(innerCtx, uri, latestRevision+1, secrets.NewSecretValue(params.Data))
			if err != nil && !errors.Is(err, coreerrors.NotSupported) {
				return errors.Errorf("saving secret content to backend: %w", err)
			}
			if err == nil {
				defer func() {
					if errOut != nil {
						// If we failed to update the secret, we should delete the
						// secret value from the backend for the new revision.
						if err2 := backend.DeleteContent(innerCtx, revId); err2 != nil &&
							!errors.Is(err2, coreerrors.NotSupported) &&
							!errors.Is(err2, secreterrors.SecretRevisionNotFound) {
							s.logger.Warningf(ctx, "failed to delete secret %q: %v", revId, err2)
						}
					}
				}()
				p.Data = nil
				p.ValueRef = &secrets.ValueRef{
					BackendID:  backendID,
					RevisionID: revId,
				}
			}
		}

		if p.ValueRef != nil || len(p.Data) != 0 {
			revisionID, err := s.uuidGenerator()
			if err != nil {
				return errors.Capture(err)
			}
			p.RevisionUUID = new(revisionID.String())

			modelID, err := s.secretState.GetModelUUID(innerCtx)
			if err != nil {
				return errors.Errorf("getting model uuid: %w", err)
			}
			rollBack, err := s.secretBackendState.AddSecretBackendReference(
				innerCtx, p.ValueRef, modelID, revisionID.String(), uri.ID)
			if err != nil {
				return errors.Capture(err)
			}
			defer func() {
				if errOut != nil {
					if err := rollBack(); err != nil {
						s.logger.Warningf(ctx, "failed to roll back secret reference count: %v", err)
					}
				}
			}()
		}

		err := s.secretState.UpdateSecret(innerCtx, uri, p)
		if err != nil {
			return errors.Errorf("updating user secret %q: %w", uri.ID, err)
		}
		return nil
	})
}

// ListSecrets returns the secrets matching the specified terms.
func (s *SecretService) ListSecrets(ctx context.Context, uri *secrets.URI,
	revision *int,
	labels domainsecret.Labels,
) (
	metadataList []*secrets.SecretMetadata,
	revisionsList [][]*secrets.SecretRevisionMetadata,
	err error,
) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	// We look for secret either by URI or by label.
	if uri != nil && len(labels) > 0 {
		return nil, nil, errors.Errorf("cannot specify both URI and labels")
	}

	if uri != nil {
		var metadata *secrets.SecretMetadata
		var revisions []*secrets.SecretRevisionMetadata

		metadata, revisions, err = s.secretState.GetSecretByURI(ctx, *uri, revision)
		if err != nil {
			return nil, nil, errors.Errorf("getting secret by URI %q: %w", uri.ID, err)
		}

		metadataList = []*secrets.SecretMetadata{metadata}
		revisionsList = [][]*secrets.SecretRevisionMetadata{revisions}
		return
	}

	if len(labels) > 0 {
		metadataList, revisionsList, err = s.secretState.ListSecretsByLabels(ctx, labels, revision)
		if err != nil {
			return nil, nil, errors.Errorf("getting secrets by labels: %w", err)
		}
		return
	}

	// If there is no URI or labels, we will list all secrets. In this case, a
	// revision cannot be specified.
	if revision != nil {
		return nil, nil, errors.Errorf("cannot specify revision without URI or labels")
	}

	metadataList, revisionsList, err = s.secretState.ListAllSecrets(ctx)
	if err != nil {
		return nil, nil, errors.Errorf("listing all secrets: %w", err)
	}
	return
}

func splitCharmSecretOwners(owners ...domainsecret.CharmSecretOwner) (domainsecret.ApplicationOwners, domainsecret.UnitOwners) {
	var (
		appOwners  domainsecret.ApplicationOwners
		unitOwners domainsecret.UnitOwners
	)
	for _, owner := range owners {
		if owner.Kind == domainsecret.ApplicationCharmSecretOwner {
			appOwners = append(appOwners, owner.ID)
		} else {
			unitOwners = append(unitOwners, owner.ID)
		}
	}
	return appOwners, unitOwners
}

// ListCharmSecrets returns the secret metadata and revision metadata for any secrets matching the specified owner.
// The result contains secrets owned by any of the non nil owner attributes.
// The count of secret and revisions in the result must match.
func (s *SecretService) ListCharmSecrets(
	ctx context.Context, owners ...domainsecret.CharmSecretOwner,
) ([]*secrets.SecretMetadata, [][]*secrets.SecretRevisionMetadata, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appOwners, unitOwners := splitCharmSecretOwners(owners...)
	metadataList, revisionsList, err := s.secretState.ListCharmSecrets(ctx, appOwners, unitOwners)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	return metadataList, revisionsList, nil
}

// GetSecret returns the secret with the specified URI.
// If returns [secreterrors.SecretNotFound] is there's no such secret.
func (s *SecretService) GetSecret(ctx context.Context, uri *secrets.URI) (*secrets.SecretMetadata, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.secretState.GetSecret(ctx, uri)
}

// GetSecretOwnerKinds returns the owner kind for each of the given secret
// URIs. Secrets that no longer exist are silently omitted from the result.
func (s *SecretService) GetSecretOwnerKinds(ctx context.Context, uris []*secrets.URI) ([]domainsecret.SecretOwnerInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.secretState.GetSecretOwnerKinds(ctx, uris)
}

// GetUserSecretURIByLabel returns the user secret URI with the specified label.
// If returns [secreterrors.SecretNotFound] is there's no such secret.
func (s *SecretService) GetUserSecretURIByLabel(ctx context.Context, label string) (*secrets.URI, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.secretState.GetUserSecretURIByLabel(ctx, label)
}

// ListCharmSecretsToDrain returns secret drain revision info for
// the secrets owned by the specified apps and units.
func (s *SecretService) ListCharmSecretsToDrain(
	ctx context.Context,
	owners ...domainsecret.CharmSecretOwner,
) ([]*secrets.SecretMetadataForDrain, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	appOwners, unitOwners := splitCharmSecretOwners(owners...)
	return s.secretState.ListCharmSecretsToDrain(ctx, appOwners, unitOwners)
}

// ListUserSecretsToDrain returns secret drain revision info for any user secrets.
func (s *SecretService) ListUserSecretsToDrain(ctx context.Context) ([]*secrets.SecretMetadataForDrain, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.secretState.ListUserSecretsToDrain(ctx)
}

// GetSecretValue returns the value of the specified secret revision.
// If returns [secreterrors.SecretRevisionNotFound] is there's no such secret revision.
func (s *SecretService) GetSecretValue(ctx context.Context, uri *secrets.URI, rev int, accessor domainsecret.SecretAccessor) (secrets.SecretValue, *secrets.ValueRef, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := s.canRead(ctx, uri, accessor); err != nil {
		return nil, nil, errors.Capture(err)
	}
	data, ref, err := s.secretState.GetSecretValue(ctx, uri, rev)
	return secrets.NewSecretValue(data), ref, errors.Capture(err)
}

const (
	secretContentReadAttempts = 5
	secretContentReadDelay    = 10 * time.Millisecond
	secretContentReadMaxDelay = 100 * time.Millisecond
)

// errSecretContentMoved is returned by readSecretContent when the revision
// may have moved to another backend, so the read should be retried.
var errSecretContentMoved = errors.New("secret content moved to another backend")

// GetSecretContentFromBackend retrieves the content for the specified secret
// revision. Backend clients are obtained from getBackends only when the
// content is held in an external backend. If the content is missing from its
// backend, the revision may have been drained to another backend, so the read
// is retried with backoff.
func (s *SecretService) GetSecretContentFromBackend(
	ctx context.Context, uri *secrets.URI, rev int, getBackends ModelBackendsGetter,
) (secrets.SecretValue, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if getBackends == nil {
		return nil, errors.Errorf("missing model backends getter %w", coreerrors.NotValid)
	}

	backends := &modelBackends{getBackends: getBackends}
	tried := set.NewStrings()
	var val secrets.SecretValue
	err := retry.Call(retry.CallArgs{
		Func: func() error {
			var err error
			val, err = s.readSecretContent(ctx, uri, rev, backends, tried)
			return err
		},
		IsFatalError: func(err error) bool {
			return !errors.Is(err, errSecretContentMoved)
		},
		Attempts:    secretContentReadAttempts,
		Delay:       secretContentReadDelay,
		MaxDelay:    secretContentReadMaxDelay,
		BackoffFunc: retry.DoubleDelay,
		Clock:       s.clock,
		Stop:        ctx.Done(),
	})
	switch {
	case retry.IsRetryStopped(err):
		return nil, errors.Capture(ctx.Err())
	case retry.IsAttemptsExceeded(err):
		return nil, secretRevisionNotFound(uri, rev)
	}
	return val, errors.Capture(err)
}

// readSecretContent makes one attempt to read the revision content. It
// returns errSecretContentMoved if the revision may have moved to another
// backend while it was read, so that it should be read again.
func (s *SecretService) readSecretContent(
	ctx context.Context, uri *secrets.URI, rev int,
	backends *modelBackends, tried set.Strings,
) (secrets.SecretValue, error) {
	data, ref, err := s.secretState.GetSecretValue(ctx, uri, rev)
	if errors.IsOneOf(err, secreterrors.SecretNotFound, secreterrors.SecretRevisionNotFound) {
		return nil, secretRevisionNotFound(uri, rev)
	}
	if err != nil {
		return nil, errors.Capture(err)
	}
	if ref == nil {
		return secrets.NewSecretValue(data), nil
	}
	// Read each backend at most once, so a revision that keeps moving
	// between backends cannot be retried forever.
	if tried.Contains(ref.BackendID) {
		return nil, secretRevisionNotFound(uri, rev)
	}
	tried.Add(ref.BackendID)

	if backends.clients == nil {
		if err := backends.load(ctx, false); err != nil {
			return nil, errors.Capture(err)
		}
	}
	backend, ok := backends.clients[ref.BackendID]
	if !ok {
		// The backends may have been loaded before this backend was added
		// to the model, so load them again before treating it as unknown.
		// This only happens when the backends change during a request.
		if err := backends.load(ctx, true); err != nil {
			return nil, errors.Capture(err)
		}
		backend, ok = backends.clients[ref.BackendID]
	}
	if !ok {
		return nil, errors.Errorf(
			"external secret backend %q not found, have %q",
			ref.BackendID, backends.clients,
		).Add(backenderrors.NotFound)
	}

	val, err := backend.GetContent(ctx, ref.RevisionID)
	if !errors.IsOneOf(err, secreterrors.SecretNotFound, secreterrors.SecretRevisionNotFound) {
		return val, errors.Capture(err)
	}

	// Retry: a revision in an inactive backend may have been drained to
	// the active one.
	if ref.BackendID != backends.activeID {
		return nil, errSecretContentMoved
	}
	// Retry: the active backend may have changed, moving the revision
	// with it.
	if err := backends.load(ctx, true); err != nil {
		return nil, errors.Capture(err)
	}
	if backends.activeID != ref.BackendID {
		return nil, errSecretContentMoved
	}
	return nil, secretRevisionNotFound(uri, rev)
}

func secretRevisionNotFound(uri *secrets.URI, rev int) error {
	return errors.Errorf(
		"secret %s revision %d not found", uri.ID, rev,
	).Add(secreterrors.SecretRevisionNotFound)
}

// modelBackends caches the model's secret backend clients across the
// attempts of one read.
type modelBackends struct {
	getBackends ModelBackendsGetter
	activeID    string
	clients     map[string]provider.SecretsBackend
}

// load gets the model's backends, refreshing them if refresh is set.
func (b *modelBackends) load(ctx context.Context, refresh bool) error {
	activeID, clients, err := b.getBackends(ctx, refresh)
	if err != nil {
		return errors.Errorf("getting model secret backends: %w", err)
	}
	b.activeID, b.clients = activeID, clients
	return nil
}

// ProcessCharmSecretConsumerLabel takes a secret consumer, a uri and label
// which have been used to consume the secret. If the uri is empty, the label
// and consumer are used to look up the consumed secret uri.
// This method returns the resulting uri, and optionally the label to update for
// the consumer.
func (s *SecretService) ProcessCharmSecretConsumerLabel(
	ctx context.Context, unitName coreunit.Name, uri *secrets.URI, label string,
) (*secrets.URI, *string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	modelUUID, err := s.secretState.GetModelUUID(ctx)
	if err != nil {
		return nil, nil, errors.Errorf("getting model uuid: %w", err)
	}

	// label could be the consumer label for consumers or the owner label for owners.
	var labelToUpdate *string
	if label != "" && uri != nil {
		labelToUpdate = &label
	}

	// For local secrets, check those which may be owned by the caller.
	if uri == nil || uri.IsLocal(modelUUID.String()) {
		md, err := s.getAppOwnedOrUnitOwnedSecretMetadata(ctx, uri, unitName, label)
		if err != nil && !errors.Is(err, secreterrors.SecretNotFound) {
			return nil, nil, errors.Capture(err)
		}
		if md != nil {
			// If the label has is to be changed by the secret owner, update the secret metadata.
			// TODO(wallyworld) - the label staying the same should be asserted in a txn.
			if labelToUpdate != nil && *labelToUpdate != md.Label {
				isOwner, err := checkUnitOwner(unitName.String(), md.Owner, s.leaderEnsurer)
				if err != nil {
					return nil, nil, errors.Capture(err)
				}
				if isOwner {
					err := s.secretState.UpdateSecret(ctx, uri, domainsecret.UpsertSecretParams{
						Label:      &label,
						UpdateTime: s.clock.Now(),
					})
					if err != nil {
						return nil, nil, errors.Capture(err)
					}
				}
			}
			// 1. secrets can be accessed by the owner;
			// 2. application owned secrets can be accessed by all the units of
			//    the application using owner label or URI.
			uri = md.URI
			// We don't update the consumer label in this case since the label
			// comes from the owner metadata, and we don't want to violate
			// uniqueness checks.
			// 1. owners use owner label;
			// 2. the leader and peer units use the owner label for
			//    application-owned secrets.
			// So, no need to update the consumer label.
			labelToUpdate = nil
		}
	}

	if uri == nil {
		var err error
		uri, err = s.GetURIByConsumerLabel(ctx, label, unitName)
		if errors.Is(err, secreterrors.SecretNotFound) {
			return nil, nil, errors.Errorf("secret URI for consumer label %q %w", label, coreerrors.NotFound)
		}
		if err != nil {
			return nil, nil, errors.Capture(err)
		}
	}
	return uri, labelToUpdate, nil
}

func checkUnitOwner(unitName string, owner secrets.Owner, ensurer leadership.Ensurer) (bool, error) {
	if owner.Kind == secrets.UnitOwner && owner.ID == unitName {
		return true, nil
	}

	// Only unit leaders can "own" application secrets.
	if ensurer == nil {
		return false, secreterrors.PermissionDenied
	}

	if err := ensurer.LeadershipCheck(owner.ID, unitName).Check(); err != nil {
		if leadership.IsNotLeaderError(err) {
			return false, nil
		}
		return false, errors.Capture(err)
	}
	return true, nil
}

func (s *SecretService) getAppOwnedOrUnitOwnedSecretMetadata(
	ctx context.Context, uri *secrets.URI, unitName coreunit.Name, label string,
) (*secrets.SecretMetadata, error) {
	notFoundErr := errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
	if label != "" {
		notFoundErr = errors.Errorf("secret with label %q not found", label).Add(secreterrors.SecretNotFound)
	}

	appName := unitName.Application()
	owners := []domainsecret.CharmSecretOwner{{
		Kind: domainsecret.ApplicationCharmSecretOwner,
		ID:   appName,
	}, {
		Kind: domainsecret.UnitCharmSecretOwner,
		ID:   unitName.String(),
	}}
	metadata, _, err := s.ListCharmSecrets(ctx, owners...)
	if err != nil {
		return nil, errors.Capture(err)
	}

	for _, md := range metadata {
		if uri != nil && md.URI.ID == uri.ID {
			return md, nil
		}
		if label != "" && md.Label == label {
			return md, nil
		}
	}
	return nil, notFoundErr
}

// ChangeSecretBackend sets the secret backend where the specified secret revision is stored.
// It returns [secreterrors.SecretNotFound] is there's no such secret.
// It returns [secreterrors.PermissionDenied] if the secret cannot be managed by the accessor.
func (s *SecretService) ChangeSecretBackend(
	ctx context.Context, uri *secrets.URI, revision int, params ChangeSecretBackendParams,
) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	withCaveat, err := s.getManagementCaveat(ctx, uri, params.Accessor)
	if err != nil {
		return errors.Capture(err)
	}

	revisionIDStr, err := s.secretState.GetSecretRevisionUUID(ctx, uri, revision)
	if err != nil {
		return errors.Capture(err)
	}
	revisionID, err := uuid.UUIDFromString(revisionIDStr)
	if err != nil {
		return errors.Capture(err)
	}

	modelID, err := s.secretState.GetModelUUID(ctx)
	if err != nil {
		return errors.Errorf("getting model uuid: %w", err)
	}

	return withCaveat(ctx, func(innerCtx context.Context) (errOut error) {
		rollBack, err := s.secretBackendState.UpdateSecretBackendReference(
			innerCtx, params.ValueRef, modelID, revisionID.String(), uri.ID)
		if err != nil {
			return errors.Capture(err)
		}

		defer func() {
			if errOut != nil {
				if err := rollBack(); err != nil {
					s.logger.Warningf(ctx, "failed to roll back secret reference count: %v", err)
				}
			}
		}()

		err = s.secretState.ChangeSecretBackend(innerCtx, revisionID, params.ValueRef, params.Data)
		if err != nil {
			return errors.Capture(err)
		}
		return nil
	})
}

// SecretRotated rotates the secret with the specified URI.
func (s *SecretService) SecretRotated(ctx context.Context, uri *secrets.URI, params SecretRotatedParams) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	withCaveat, err := s.getManagementCaveat(ctx, uri, params.Accessor)
	if err != nil {
		return errors.Capture(err)
	}

	info, err := s.secretState.GetRotationExpiryInfo(ctx, uri)
	if err != nil {
		return errors.Capture(err)
	}
	if !info.RotatePolicy.WillRotate() {
		s.logger.Debugf(ctx, "secret %q was rotated but now is set to not rotate", uri.String())
		return nil
	}
	lastRotateTime := info.NextRotateTime
	if lastRotateTime == nil {
		now := s.clock.Now()
		lastRotateTime = &now
	}

	nextRotateTime := *info.RotatePolicy.NextRotateTime(*lastRotateTime)
	s.logger.Debugf(ctx, "secret %q was rotated: rev was %d, now %d", uri.ID, params.OriginalRevision, info.LatestRevision)

	// If the secret will expire before it is due to be next rotated, rotate sooner to allow
	// the charm a chance to update it before it expires.
	willExpire := info.LatestExpireTime != nil && info.LatestExpireTime.Before(nextRotateTime)
	forcedRotateTime := lastRotateTime.Add(secrets.RotateRetryDelay)
	if willExpire {
		s.logger.Warningf(ctx, "secret %q rev %d will expire before next scheduled rotation", uri.ID, info.LatestRevision)
	}

	if willExpire && forcedRotateTime.Before(*info.LatestExpireTime) || !params.Skip && info.LatestRevision == params.OriginalRevision {
		nextRotateTime = forcedRotateTime
	}
	s.logger.Debugf(ctx, "secret %q next rotate time is now: %s", uri.ID, nextRotateTime.UTC().Format(time.RFC3339))

	return withCaveat(ctx, func(innerCtx context.Context) (errOut error) {
		return s.secretState.SecretRotated(innerCtx, uri, nextRotateTime)
	})
}

// GetLatestRevisions returns the latest secret revisions for the specified URIs, keyed on secret ID.
// It returns [secreterrors.SecretNotFound] if any of the specified URIs do not exist.
func (s *SecretService) GetLatestRevisions(ctx context.Context, uris []*secrets.URI) (map[string]int, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if len(uris) == 0 {
		return nil, nil
	}
	return s.secretState.GetLatestRevisions(ctx, uris)
}

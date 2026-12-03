// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"

	"github.com/juju/clock"
	"github.com/juju/collections/set"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/secret"
	"github.com/juju/juju/domain/secretbackend"
	"github.com/juju/juju/domain/secretbackend/internal"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/uuid"
)

// SecretBackendAccessService provides secret backend config and clients
// for a single model, restricted to the secrets an accessor may access.
type SecretBackendAccessService struct {
	backends   *Service
	modelState ModelState
	modelUUID  coremodel.UUID
}

// NewSecretBackendAccessService returns a SecretBackendAccessService for the
// given model. Backend configuration is read from the controller state and
// secret access from the model state.
func NewSecretBackendAccessService(
	modelUUID coremodel.UUID, controllerState State, modelState ModelState,
	logger logger.Logger,
) *SecretBackendAccessService {
	return newSecretBackendAccessService(
		modelUUID, controllerState, modelState, logger,
		clock.WallClock, provider.Provider,
	)
}

func newSecretBackendAccessService(
	modelUUID coremodel.UUID, controllerState State, modelState ModelState,
	logger logger.Logger, clk clock.Clock, registry SecretProviderRegistry,
) *SecretBackendAccessService {
	return &SecretBackendAccessService{
		backends:   newService(controllerState, logger, clk, registry),
		modelState: modelState,
		modelUUID:  modelUUID,
	}
}

// GetLocalBackendConfig returns the config to create a secret backend on the
// same controller for the specified backend IDs.
// This is called to provide config to a client like a unit agent which
// needs to access secrets. The accessor is the agent which needs access.
// The client is expected to be restricted to write only those secrets
// owned by the agent, and read only those secrets shared with the agent.
// The result includes config for all relevant backends, including the id
// of the current active backend.
func (s *SecretBackendAccessService) GetLocalBackendConfig(
	ctx context.Context, p BackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.getBackendConfig(ctx, p, true)
}

// GetRemoteBackendConfig returns the config to create a secret backend on a
// remote controller for the specified backend IDs.
func (s *SecretBackendAccessService) GetRemoteBackendConfig(
	ctx context.Context, p BackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.getBackendConfig(ctx, p, false)
}

func (s *SecretBackendAccessService) getBackendConfig(
	ctx context.Context, p BackendConfigParams, sameController bool,
) (*provider.ModelBackendConfigInfo, error) {

	if err := validateBackendAccessor(p.Accessor); err != nil {
		return nil, errors.Capture(err)
	}

	adminModelCfg, err := s.backends.GetSecretBackendConfigForAdmin(ctx, s.modelUUID)
	if err != nil {
		return nil, errors.Errorf("getting configured secrets providers: %w", err)
	}
	result := provider.ModelBackendConfigInfo{
		ActiveID: adminModelCfg.ActiveID,
		Configs:  make(map[string]provider.ModelBackendConfig),
	}
	if len(p.BackendIDs) == 0 {
		p.BackendIDs = []string{adminModelCfg.ActiveID}
	}
	for _, backendID := range p.BackendIDs {
		cfg, ok := adminModelCfg.Configs[backendID]
		if !ok {
			return nil, errors.Errorf("missing secret backend %q", backendID)
		}
		backendCfg, err := s.restrictedBackendConfig(
			ctx, backendID, &cfg, p.Accessor,
			p.LeaderToken, sameController, false, p.ReservedSecretIDs,
		)
		if err != nil {
			return nil, errors.Capture(err)
		}
		result.Configs[backendID] = *backendCfg
	}
	return &result, nil
}

// GetDrainBackendConfig returns the secret backend config for the drain
// worker to use. The config grants access to the accessor's secrets
// wherever they are held, so that they can be moved to the backend.
func (s *SecretBackendAccessService) GetDrainBackendConfig(
	ctx context.Context, p DrainBackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := validateBackendAccessor(p.Accessor); err != nil {
		return nil, errors.Capture(err)
	}

	adminModelCfg, err := s.backends.GetSecretBackendConfigForAdmin(ctx, s.modelUUID)
	if err != nil {
		return nil, errors.Errorf("getting admin config for secret backend %q: %w", p.BackendID, err)
	}
	result := provider.ModelBackendConfigInfo{
		ActiveID: adminModelCfg.ActiveID,
		Configs:  make(map[string]provider.ModelBackendConfig),
	}
	if p.BackendID == "" {
		p.BackendID = adminModelCfg.ActiveID
	}

	cfg, ok := adminModelCfg.Configs[p.BackendID]
	if !ok {
		return nil, errors.Errorf("missing secret backend %q", p.BackendID)
	}
	backendCfg, err := s.restrictedBackendConfig(
		ctx, p.BackendID, &cfg, p.Accessor, p.LeaderToken,
		true, true, nil,
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	result.Configs[p.BackendID] = *backendCfg
	return &result, nil
}

// GetBackendForUserSecrets returns a client for the model's active secret
// backend, restricted to the user secrets the accessor may manage, along
// with the ID of that backend.
func (s *SecretBackendAccessService) GetBackendForUserSecrets(
	ctx context.Context, accessor secret.SecretAccessor, newSecretIDs ...string,
) (provider.SecretsBackend, string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := validateBackendAccessor(accessor); err != nil {
		return nil, "", errors.Capture(err)
	}
	info, err := s.backends.GetSecretBackendConfigForAdmin(ctx, s.modelUUID)
	if err != nil {
		return nil, "", errors.Errorf("getting model secret backend: %w", err)
	}
	activeBackendID := info.ActiveID
	cfg := info.Configs[activeBackendID]
	restrictedCfg, err := s.restrictedBackendConfig(
		ctx, activeBackendID, &cfg, accessor,
		nil, true, false, newSecretIDs,
	)
	if err != nil {
		return nil, "", errors.Capture(err)
	}
	backend, err := s.backends.newBackend(restrictedCfg)
	if err != nil {
		return nil, "", errors.Capture(err)
	}
	return backend, activeBackendID, nil
}

// restrictedBackendConfig returns config for the backend, restricted so
// that the accessor can manage the secrets it owns and read those shared
// with it. The backend ID selects which revisions are granted, unless
// forDrain is set, when revisions are granted whichever backend holds them.
func (s *SecretBackendAccessService) restrictedBackendConfig(
	ctx context.Context,
	backendID string,
	cfg *provider.ModelBackendConfig,
	accessor secret.SecretAccessor, token leadership.Token, sameController, forDrain bool,
	reservedSecretIDs []string,
) (*provider.ModelBackendConfig, error) {
	p, err := s.backends.registry(cfg.BackendType)
	if err != nil {
		return nil, errors.Capture(err)
	}
	err = p.Initialise(cfg)
	if err != nil {
		return nil, errors.Errorf("initialising secrets provider: %w", err)
	}

	var coreAccessor coresecrets.Accessor
	access := newSecretAccess()
	switch accessor.Kind {
	case secret.UnitAccessor:
		unitName, err := unit.NewName(accessor.ID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		coreAccessor = coresecrets.Accessor{
			Kind: coresecrets.UnitAccessor,
			ID:   unitName.String(),
		}
		access, err = s.unitSecretAccess(ctx, backendID, forDrain, unitName, token)
		if err != nil {
			return nil, errors.Capture(err)
		}
	case secret.ModelAccessor:
		coreAccessor = coresecrets.Accessor{
			Kind: coresecrets.ModelAccessor,
			ID:   accessor.ID,
		}
		revs, err := s.grantedSecrets(
			ctx, backendID, forDrain, coresecrets.RoleManage, accessor,
		)
		if err != nil {
			return nil, errors.Capture(err)
		}
		for _, r := range revs {
			access.ownedRevisions.Add(r.URI, r.RevisionID)
			access.owned.Add(r.URI.ID)
		}
	}

	// Include any secrets reserved by the accessor but not yet persisted.
	// Reserved secrets have no revision IDs, so we only add them to the
	// owned set (URI-only). This is sufficient for the backend to
	// pre-create placeholders and grant access by name.
	for _, id := range reservedSecretIDs {
		access.owned.Add(id)
	}

	// Revisions held in the internal backend have no external revision ID,
	// so they name no object on the backend being configured. Drop them; the
	// owned set still records the secret IDs.
	// On non-drain paths, the backend filter ensures revision IDs are never
	// empty, so this stripping only takes effect during drain.
	for id, revisions := range access.ownedRevisions {
		revisions.Remove("")
		if revisions.IsEmpty() {
			delete(access.ownedRevisions, id)
		}
	}
	// Also drop any read revision for a secret the accessor owns: it is
	// already covered by the owned rules. Keeping it breaks vault, where an
	// exact path rule takes precedence over the owner glob rule and so
	// shadows the write capability needed to update or drain the secret.
	// This applies to both drain and non-drain paths: RoleView queries expand
	// to include RoleManage, so owned secrets also surface in read queries.
	for id, revisions := range access.readRevisions {
		revisions.Remove("")
		if access.owned.Contains(id) || revisions.IsEmpty() {
			delete(access.readRevisions, id)
		}
	}

	issuedTokenUUID := ""
	if p.ShouldIssueTokens() {
		issuedTokenUUID, err = s.recordIssuedToken(
			ctx, backendID, accessor, forDrain, access,
		)
		if err != nil {
			return nil, errors.Capture(err)
		}
	}

	s.backends.logger.Debugf(ctx, "secrets for %s:\nowned: %v\nconsumed:%v",
		accessor, access.ownedRevisions, access.readRevisions)
	restrictedConfig, err := p.RestrictedConfig(
		ctx, cfg, sameController, forDrain, issuedTokenUUID, coreAccessor,
		access.owned.SortedValues(), access.ownedRevisions, access.readRevisions,
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	info := &provider.ModelBackendConfig{
		ControllerUUID: cfg.ControllerUUID,
		ModelUUID:      cfg.ModelUUID,
		ModelName:      cfg.ModelName,
		BackendConfig:  *restrictedConfig,
	}
	return info, nil
}

// recordIssuedToken mints a UUID for a credential issued to the accessor
// for the backend, and records it with the issued token validity and the
// hash of the access scope. The record is written before the credential is
// handed to its consumer, so the consumer can be attributed, and the
// credential revoked, from the moment it is usable.
func (s *SecretBackendAccessService) recordIssuedToken(
	ctx context.Context, backendID string, accessor secret.SecretAccessor,
	forDrain bool, access secretAccess,
) (string, error) {
	scopeHash, err := secretbackend.SecretBackendIssuedTokenScopeHash(
		forDrain, access.owned.SortedValues(),
		access.ownedRevisions.RevisionIDs(), access.readRevisions.RevisionIDs(),
	)
	if err != nil {
		return "", errors.Capture(err)
	}
	tokenUUID, err := uuid.NewUUID()
	if err != nil {
		return "", errors.Errorf("generating issued token uuid: %w", err)
	}
	err = s.modelState.CreateSecretBackendIssuedToken(ctx, secretbackend.SecretBackendIssuedToken{
		TokenUUID:    tokenUUID.String(),
		BackendUUID:  backendID,
		ConsumerKind: accessor.Kind,
		ConsumerID:   accessor.ID,
		ExpireTime:   s.backends.clock.Now().Add(coresecrets.IssuedTokenValidity),
		ScopeHash:    scopeHash,
	})
	if err != nil {
		return "", errors.Errorf("recording issued token: %w", err)
	}
	return tokenUUID.String(), nil
}

// secretAccess holds the secrets an accessor owns and the revisions it may
// manage or read.
type secretAccess struct {
	owned          set.Strings
	ownedRevisions provider.SecretRevisions
	readRevisions  provider.SecretRevisions
}

func newSecretAccess() secretAccess {
	return secretAccess{
		owned:          set.NewStrings(),
		ownedRevisions: provider.SecretRevisions{},
		readRevisions:  provider.SecretRevisions{},
	}
}

// unitSecretAccess returns the secrets the unit may access. A unit manages
// the secrets it owns, and those owned by its application if it is the
// leader. Otherwise it may read the application's secrets. It may also read
// secrets shared with it or its application.
func (s *SecretBackendAccessService) unitSecretAccess(
	ctx context.Context, backendID string, forDrain bool,
	unitName unit.Name, token leadership.Token,
) (secretAccess, error) {
	access := newSecretAccess()

	unitAccessor := secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   unitName.String(),
	}
	appAccessor := secret.SecretAccessor{
		Kind: secret.ApplicationAccessor,
		ID:   unitName.Application(),
	}

	isLeader := false
	if token != nil {
		err := token.Check()
		if err != nil && !leadership.IsNotLeaderError(err) {
			return secretAccess{}, errors.Capture(err)
		}
		isLeader = err == nil
	}

	owners := []secret.SecretAccessor{unitAccessor}
	if isLeader {
		// The leader unit owns application level secrets.
		owners = append(owners, appAccessor)
	} else {
		// Non leader units can read application level secrets.
		revs, err := s.grantedSecrets(
			ctx, backendID, forDrain, coresecrets.RoleView, appAccessor,
		)
		if err != nil {
			return secretAccess{}, errors.Capture(err)
		}
		for _, r := range revs {
			access.readRevisions.Add(r.URI, r.RevisionID)
		}
	}
	revs, err := s.grantedSecrets(
		ctx, backendID, forDrain, coresecrets.RoleManage, owners...,
	)
	if err != nil {
		return secretAccess{}, errors.Capture(err)
	}
	for _, r := range revs {
		access.ownedRevisions.Add(r.URI, r.RevisionID)
		access.owned.Add(r.URI.ID)
	}

	// Granted secrets can be consumed at application level by all units,
	// so include secrets shared with the application or just this unit.
	revs, err = s.grantedSecrets(
		ctx, backendID, forDrain, coresecrets.RoleView,
		unitAccessor, appAccessor,
	)
	if err != nil {
		return secretAccess{}, errors.Capture(err)
	}
	for _, r := range revs {
		access.readRevisions.Add(r.URI, r.RevisionID)
	}
	return access, nil
}

// validateBackendAccessor returns an error satisfying
// [coreerrors.NotSupported] if secret backend access cannot be restricted
// to the accessor.
func validateBackendAccessor(accessor secret.SecretAccessor) error {
	if accessor.Kind != secret.UnitAccessor && accessor.Kind != secret.ModelAccessor {
		return errors.Errorf(
			"secret accessor kind %q %w", accessor.Kind, coreerrors.NotSupported,
		)
	}
	return nil
}

// grantedSecrets returns the revisions for which any of the consumers have
// been granted at least the role. Only revisions held in the backend are
// returned, unless forDrain is set, when they are returned whichever backend
// holds them.
func (s *SecretBackendAccessService) grantedSecrets(
	ctx context.Context, backendID string, forDrain bool,
	role coresecrets.SecretRole, consumers ...secret.SecretAccessor,
) ([]coresecrets.SecretRevisionRef, error) {
	accessors, err := secretAccessors(consumers...)
	if err != nil {
		return nil, errors.Capture(err)
	}
	roles := secretRolesSatisfying(role)
	if forDrain {
		return s.modelState.GetGrantedSecretsForDrain(ctx, accessors, roles)
	}
	return s.modelState.GetGrantedSecretsForBackend(
		ctx, backendID, accessors, roles,
	)
}

func secretAccessors(
	consumers ...secret.SecretAccessor,
) ([]internal.SecretAccessor, error) {
	accessors := make([]internal.SecretAccessor, len(consumers))
	for i, consumer := range consumers {
		accessors[i].SubjectID = consumer.ID
		switch consumer.Kind {
		case secret.UnitAccessor:
			accessors[i].SubjectType = internal.SecretSubjectUnit
		case secret.ApplicationAccessor:
			accessors[i].SubjectType = internal.SecretSubjectApplication
		case secret.ModelAccessor:
			accessors[i].SubjectType = internal.SecretSubjectModel
		default:
			return nil, errors.Errorf(
				"consumer kind %q %w", consumer.Kind, coreerrors.NotValid,
			)
		}
	}
	return accessors, nil
}

// secretRolesSatisfying returns the roles that grant at least the given role.
func secretRolesSatisfying(role coresecrets.SecretRole) []internal.SecretRole {
	switch role {
	case coresecrets.RoleView:
		// Manage implies view, so include both.
		return []internal.SecretRole{
			internal.SecretRoleView, internal.SecretRoleManage,
		}
	case coresecrets.RoleManage:
		return []internal.SecretRole{internal.SecretRoleManage}
	default:
		return nil
	}
}

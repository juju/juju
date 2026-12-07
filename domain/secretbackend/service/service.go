// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"maps"
	"time"

	"github.com/juju/clock"
	"github.com/juju/collections/set"

	"github.com/juju/juju/core/changestream"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/status"
	"github.com/juju/juju/core/trace"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/domain/secret"
	secretservice "github.com/juju/juju/domain/secret/service"
	"github.com/juju/juju/domain/secretbackend"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/internal/errors"
	internalsecrets "github.com/juju/juju/internal/secrets"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/kubernetes"
	"github.com/juju/juju/internal/uuid"
)

// SecretProviderRegistry is a function that returns a secret backend provider for the given backend type.
type SecretProviderRegistry func(backendType string) (provider.SecretBackendProvider, error)

type Service struct {
	st       State
	logger   logger.Logger
	clock    clock.Clock
	registry SecretProviderRegistry
}

// NewService creates a new Service for interacting with the secret backend state.
func NewService(
	st State, logger logger.Logger,
) *Service {
	return newService(
		st, logger, clock.WallClock, provider.Provider,
	)
}

func newService(
	st State, logger logger.Logger,
	clk clock.Clock,
	registry SecretProviderRegistry,
) *Service {
	return &Service{
		st:       st,
		logger:   logger,
		clock:    clk,
		registry: registry,
	}
}

// GetSecretBackendConfigForAdmin returns the secret backend configuration for the given backend ID for an admin user,
// returning an error satisfying [secretbackenderrors.NotFound] if the backend is not found.
func (s *Service) GetSecretBackendConfigForAdmin(ctx context.Context, modelUUID coremodel.UUID) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	modelSecretBackend, err := s.st.GetModelSecretBackendDetails(ctx, modelUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}

	// We need to include builtin backends for secret draining and accessing those secrets while drain is in progress.
	// TODO(secrets) - only use those in use by model
	// For now, we'll return all backends on the controller.
	backends, err := s.st.ListSecretBackendsForModel(ctx, modelUUID, true)
	if err != nil {
		return nil, errors.Capture(err)
	}
	currentBackendName := modelSecretBackend.SecretBackendName

	var info provider.ModelBackendConfigInfo
	info.Configs = make(map[string]provider.ModelBackendConfig)
	for _, b := range backends {
		if b.Name == currentBackendName {
			info.ActiveID = b.ID
		}
		info.Configs[b.ID] = provider.ModelBackendConfig{
			ControllerUUID: modelSecretBackend.ControllerUUID,
			ModelUUID:      modelSecretBackend.ModelID.String(),
			ModelName:      modelSecretBackend.ModelName,
			BackendConfig: provider.BackendConfig{
				BackendType: b.BackendType,
				Config:      b.Config,
			},
		}
	}
	if info.ActiveID == "" {
		return nil, errors.Errorf("%w: %q", secretbackenderrors.NotFound, currentBackendName)
	}
	return &info, nil
}

// DrainBackendConfigInfo returns the secret backend config for the drain worker to use.
func (s *Service) DrainBackendConfigInfo(
	ctx context.Context, p DrainBackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if p.Accessor.Kind != secret.UnitAccessor && p.Accessor.Kind != secret.ModelAccessor {
		return nil, errors.Errorf("secret accessor kind %q %w", p.Accessor.Kind, coreerrors.NotSupported)
	}

	adminModelCfg, err := s.GetSecretBackendConfigForAdmin(ctx, p.ModelUUID)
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
	if p.GrantedSecretsForDrainGetter == nil {
		return nil, errors.Errorf("unexpected nil value for GrantedSecretsForDrainGetter")
	}
	backendCfg, err := s.backendConfigInfo(ctx,
		p.GrantedSecretsForDrainGetter, &cfg, p.Accessor, p.LeaderToken, true, true, nil)
	if err != nil {
		return nil, errors.Capture(err)
	}
	result.Configs[p.BackendID] = *backendCfg
	return &result, nil
}

// GetLocalBackendConfig returns the config to create a secret backend on the
// same controller for the specified backend IDs.
// This is called to provide config to a client like a unit agent which
// needs to access secretService. The accessor is the agent which needs access.
// The client is expected to be restricted to write only those secretService
// owned by the agent, and read only those secretService shared with the agent.
// The result includes config for all relevant backends, including the id
// of the current active backend.
func (s *Service) GetLocalBackendConfig(
	ctx context.Context, p BackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.getBackendConfig(ctx, p, true)
}

// GetRemoteBackendConfig returns the config to create a secret backend on a
// remote controller for the specified backend IDs.
func (s *Service) GetRemoteBackendConfig(
	ctx context.Context, p BackendConfigParams,
) (*provider.ModelBackendConfigInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	return s.getBackendConfig(ctx, p, false)
}

func (s *Service) getBackendConfig(
	ctx context.Context, p BackendConfigParams, sameController bool,
) (*provider.ModelBackendConfigInfo, error) {
	if p.Accessor.Kind != secret.UnitAccessor && p.Accessor.Kind != secret.ModelAccessor {
		return nil, errors.Errorf("secret accessor kind %q %w", p.Accessor.Kind, coreerrors.NotSupported)
	}

	adminModelCfg, err := s.GetSecretBackendConfigForAdmin(ctx, p.ModelUUID)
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
	if p.GrantedSecretsGetter == nil {
		return nil, errors.Errorf("unexpected nil value for GrantedSecretsGetter")
	}
	for _, backendID := range p.BackendIDs {
		cfg, ok := adminModelCfg.Configs[backendID]
		if !ok {
			return nil, errors.Errorf("missing secret backend %q", backendID)
		}
		getter := func(ctx context.Context, role coresecrets.SecretRole, consumers ...secret.SecretAccessor) ([]*coresecrets.SecretRevisionRef, error) {
			return p.GrantedSecretsGetter(ctx, backendID, role, consumers...)
		}
		backendCfg, err := s.backendConfigInfo(ctx,
			getter, &cfg, p.Accessor, p.LeaderToken, sameController, false, p.ReservedSecretIDs)
		if err != nil {
			return nil, errors.Capture(err)
		}
		result.Configs[backendID] = *backendCfg
	}
	return &result, nil
}

// GetBackendForUserSecrets returns a backend client restricted to the
// user secrets the accessor may manage, along with the ID of that
// backend.
func (s *Service) GetBackendForUserSecrets(
	ctx context.Context, p UserSecretBackendParams,
) (provider.SecretsBackend, string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if p.Accessor.Kind != secret.UnitAccessor && p.Accessor.Kind != secret.ModelAccessor {
		return nil, "", errors.Errorf("secret accessor kind %q %w", p.Accessor.Kind, coreerrors.NotSupported)
	}
	if p.GrantedSecretsGetter == nil {
		return nil, "", errors.Errorf(
			"unexpected nil value for GrantedSecretsGetter",
		)
	}
	info, err := s.GetSecretBackendConfigForAdmin(ctx, p.ModelUUID)
	if err != nil {
		return nil, "", errors.Errorf(
			"getting model secret backend: %w", err,
		)
	}
	activeBackendID := info.ActiveID
	cfg := info.Configs[activeBackendID]
	getter := func(
		ctx context.Context, role coresecrets.SecretRole,
		consumers ...secret.SecretAccessor,
	) ([]*coresecrets.SecretRevisionRef, error) {
		return p.GrantedSecretsGetter(ctx, activeBackendID, role, consumers...)
	}
	restrictedCfg, err := s.backendConfigInfo(
		ctx, getter, &cfg, p.Accessor, nil, true, false, p.NewSecretIDs,
	)
	if err != nil {
		return nil, "", errors.Capture(err)
	}
	backend, err := s.newBackend(restrictedCfg)
	if err != nil {
		return nil, "", errors.Capture(err)
	}
	return backend, activeBackendID, nil
}

// GetSecretBackendNames returns the names of all secret backends keyed by
// backend UUID.
func (s *Service) GetSecretBackendNames(
	ctx context.Context,
) (map[string]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	names, err := s.st.GetSecretBackendNamesByUUID(ctx)
	if err != nil {
		return nil, errors.Errorf("getting secret backend names: %w", err)
	}
	return names, nil
}

// GetModelSecretBackends returns the ID of the model's active secret backend
// and admin clients for the model's secret backends, keyed by backend ID.
// A non-active Kubernetes backend that cannot be constructed is omitted.
func (s *Service) GetModelSecretBackends(
	ctx context.Context, modelUUID coremodel.UUID,
) (string, map[string]provider.SecretsBackend, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	info, err := s.GetSecretBackendConfigForAdmin(ctx, modelUUID)
	if err != nil {
		return "", nil, errors.Capture(err)
	}
	backends := make(map[string]provider.SecretsBackend, len(info.Configs))
	for id, cfg := range info.Configs {
		backend, err := s.newBackend(&cfg)
		if err == nil {
			backends[id] = backend
			continue
		}
		if id != info.ActiveID && cfg.BackendType == kubernetes.BackendType {
			// TODO(secrets) - on a machine controller, getting the
			// "model" K8s backend fails. The root cause is not filtering
			// backends to those that are in use.
			s.logger.Debugf(ctx,
				"skipping secret backend %s (%s): %v", id, cfg.BackendType, err,
			)
			continue
		}
		return "", nil, errors.Errorf("acquiring secret backend %s: %w", id, err)
	}
	return info.ActiveID, backends, nil
}

// newBackend returns a backend client for the given configuration.
func (s *Service) newBackend(
	cfg *provider.ModelBackendConfig,
) (provider.SecretsBackend, error) {
	p, err := s.registry(cfg.BackendType)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return p.NewBackend(cfg)
}

func (s *Service) backendConfigInfo(
	ctx context.Context,
	grantedSecretsGetter secretservice.GrantedSecretsForDrainGetter,
	cfg *provider.ModelBackendConfig,
	accessor secret.SecretAccessor, token leadership.Token, sameController, forDrain bool,
	reservedSecretIDs []string,
) (*provider.ModelBackendConfig, error) {
	p, err := s.registry(cfg.BackendType)
	if err != nil {
		return nil, errors.Capture(err)
	}
	err = p.Initialise(cfg)
	if err != nil {
		return nil, errors.Errorf("initialising secrets provider: %w", err)
	}

	owned := set.NewStrings()
	ownedRevisions := provider.SecretRevisions{}
	readRevisions := provider.SecretRevisions{}

	var coreAccessor coresecrets.Accessor

	switch accessor.Kind {
	case secret.UnitAccessor:
		// Find secretService owned by the agent
		// (or its app if the agent is a leader).
		unitName, err := unit.NewName(accessor.ID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		coreAccessor = coresecrets.Accessor{
			Kind: coresecrets.UnitAccessor,
			ID:   unitName.String(),
		}
		owners := []secret.SecretAccessor{accessor}
		appName := unitName.Application()
		isLeader := false
		if token != nil {
			err := token.Check()
			if err != nil && !leadership.IsNotLeaderError(err) {
				return nil, errors.Capture(err)
			}
			isLeader = err == nil
		}
		if isLeader {
			// Leader unit owns application level secretService.
			owners = append(owners, secret.SecretAccessor{
				Kind: secret.ApplicationAccessor,
				ID:   appName,
			})
		} else {
			// Non leader units can read application level secretService.
			// Find secretService owned by the application.
			readOnlyOwner := secret.SecretAccessor{
				Kind: secret.ApplicationAccessor,
				ID:   appName,
			}
			revInfo, err := grantedSecretsGetter(ctx, coresecrets.RoleView, readOnlyOwner)
			if err != nil {
				return nil, errors.Capture(err)
			}
			for _, r := range revInfo {
				readRevisions.Add(r.URI, r.RevisionID)
			}
		}
		revInfo, err := grantedSecretsGetter(ctx, coresecrets.RoleManage, owners...)
		if err != nil {
			return nil, errors.Capture(err)
		}
		for _, r := range revInfo {
			ownedRevisions.Add(r.URI, r.RevisionID)
			owned.Add(r.URI.ID)
		}

		// Granted secretService can be consumed in application level for all units.
		// We include secretService shared with the app or just the specified unit.
		consumers := []secret.SecretAccessor{{
			Kind: secret.UnitAccessor,
			ID:   unitName.String(),
		}, {
			Kind: secret.ApplicationAccessor,
			ID:   appName,
		}}
		revInfo, err = grantedSecretsGetter(ctx, coresecrets.RoleView, consumers...)
		if err != nil {
			return nil, errors.Capture(err)
		}
		for _, r := range revInfo {
			readRevisions.Add(r.URI, r.RevisionID)
		}

		// Include any secrets reserved by the unit accessor (not yet in state).
		// Reserved secrets have no revision IDs because they haven't been
		// persisted yet, so we only add them to the owned set (URI-only).
		// This is sufficient for the backend to pre-create placeholders and
		// grant access by name.
		for _, id := range reservedSecretIDs {
			owned.Add(id)
		}
	case secret.ModelAccessor:
		coreAccessor = coresecrets.Accessor{
			Kind: coresecrets.ModelAccessor,
			ID:   accessor.ID,
		}
		revInfo, err := grantedSecretsGetter(ctx, coresecrets.RoleManage, accessor)
		if err != nil {
			return nil, errors.Capture(err)
		}
		for _, r := range revInfo {
			ownedRevisions.Add(r.URI, r.RevisionID)
			owned.Add(r.URI.ID)
		}
		// Include any secrets reserved by the accessor but not yet
		// persisted, so creating them into an external backend is
		// permitted by name.
		for _, id := range reservedSecretIDs {
			owned.Add(id)
		}
	}

	// Revisions held in the internal backend have no external revision ID,
	// so they name no object on the backend being configured. Drop them; the
	// owned set still records the secret IDs.
	// On non-drain paths, the backend filter ensures revision IDs are never
	// empty, so this stripping only takes effect during drain.
	for id, revisions := range ownedRevisions {
		revisions.Remove("")
		if revisions.IsEmpty() {
			delete(ownedRevisions, id)
		}
	}
	// Also drop any read revision for a secret the accessor owns: it is
	// already covered by the owned rules. Keeping it breaks vault, where an
	// exact path rule takes precedence over the owner glob rule and so
	// shadows the write capability needed to update or drain the secret.
	// This applies to both drain and non-drain paths: RoleView queries expand
	// to include RoleManage, so owned secrets also surface in read queries.
	for id, revisions := range readRevisions {
		revisions.Remove("")
		if owned.Contains(id) || revisions.IsEmpty() {
			delete(readRevisions, id)
		}
	}

	issuedTokenUUID := ""
	if p.IssuesTokens() {
		// TODO(secrets): call state to save an issued token uuid.
		u, err := uuid.NewUUID()
		if err != nil {
			return nil, errors.Errorf(
				"generating issued token uuid: %w", err,
			)
		}
		issuedTokenUUID = u.String()
	}

	s.logger.Debugf(ctx, "secrets for %s:\nowned: %v\nconsumed:%v", accessor, ownedRevisions, readRevisions)
	restrictedConfig, err := p.RestrictedConfig(
		ctx, cfg, sameController, forDrain, issuedTokenUUID, coreAccessor,
		owned.SortedValues(), ownedRevisions, readRevisions,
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

// BackendSummaryInfoForModel returns a summary of the secret backends
// which contain secrets from the specified model.
func (s *Service) BackendSummaryInfoForModel(ctx context.Context, modelUUID coremodel.UUID) ([]*SecretBackendInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	backends, err := s.st.ListSecretBackendsForModel(ctx, modelUUID, false)
	if err != nil {
		return nil, errors.Capture(err)
	}
	backendInfos := make([]*SecretBackendInfo, 0, len(backends))
	for _, b := range backends {
		backendInfos = append(backendInfos, &SecretBackendInfo{
			SecretBackend: coresecrets.SecretBackend{
				ID:                  b.ID,
				Name:                b.Name,
				BackendType:         b.BackendType,
				TokenRotateInterval: b.TokenRotateInterval,
				Config:              b.Config,
			},
			NumSecrets: b.NumSecrets,
		})
	}
	return s.composeBackendInfoResults(backendInfos, false)
}

// BackendSummaryInfo returns a summary of the secret backends.
// If names are specified, just those backends are included, else all.
func (s *Service) BackendSummaryInfo(ctx context.Context, reveal bool, names ...string) ([]*SecretBackendInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()
	backends, err := s.st.ListSecretBackends(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	backendInfos := make([]*SecretBackendInfo, 0, len(backends))
	for _, b := range backends {
		backendInfos = append(backendInfos, &SecretBackendInfo{
			SecretBackend: coresecrets.SecretBackend{
				ID:                  b.ID,
				Name:                b.Name,
				BackendType:         b.BackendType,
				TokenRotateInterval: b.TokenRotateInterval,
				Config:              b.Config,
			},
			NumSecrets: b.NumSecrets,
		})
	}
	return s.composeBackendInfoResults(backendInfos, reveal, names...)
}

func (s *Service) composeBackendInfoResults(backendInfos []*SecretBackendInfo, reveal bool, names ...string) ([]*SecretBackendInfo, error) {
	wanted := set.NewStrings(names...)
	for i := 0; i < len(backendInfos); {
		b := backendInfos[i]
		if !wanted.IsEmpty() && !wanted.Contains(b.Name) {
			backendInfos = append(backendInfos[:i], backendInfos[i+1:]...)
			continue
		} else {
			i++
		}
		p, err := s.registry(b.BackendType)
		if err != nil {
			return nil, errors.Capture(err)
		}
		b.Status = status.Active.String()
		if b.BackendType != juju.BackendType && b.BackendType != kubernetes.BackendType {
			if err := pingBackend(p, b.Config); err != nil {
				b.Status = status.Error.String()
				b.Message = err.Error()
			}
		}
		if len(b.Config) == 0 {
			continue
		}
		configValidator, ok := p.(provider.ProviderConfig)
		if !ok {
			continue
		}
		for n, f := range configValidator.ConfigSchema() {
			if !f.Secret || reveal {
				continue
			}
			delete(b.Config, n)
		}
	}
	return backendInfos, nil
}

// pingBackend instantiates a backend and pings it.
func pingBackend(p provider.SecretBackendProvider, cfg provider.ConfigAttrs) error {
	b, err := p.NewBackend(&provider.ModelBackendConfig{
		BackendConfig: provider.BackendConfig{BackendType: p.Type(), Config: cfg},
	})
	if err != nil {
		return errors.Capture(err)
	}
	return b.Ping()
}

func validateExternalBackendName(name string) error {
	if name == provider.Auto ||
		name == provider.Internal ||
		name == kubernetes.BackendName ||
		kubernetes.IsBuiltInName(name) {
		return errors.Errorf("%w: reserved name %q", secretbackenderrors.NotValid, name)
	}
	return nil
}

// GetBuiltInCaaSBackendID returns the ID of the built-in CaaS backend.
func (s *Service) GetBuiltInKubernetesBackendID(ctx context.Context) (string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	result, err := s.st.GetSecretBackend(ctx, secretbackend.BackendIdentifier{Name: kubernetes.BackendName})
	if err != nil {
		return "", errors.Capture(err)
	}
	return result.ID, nil
}

// ListBackendIDs returns the IDs of all the secret backends.
func (s *Service) ListBackendIDs(ctx context.Context) ([]string, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	result, err := s.st.ListSecretBackendIDs(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return result, nil
}

// CreateSecretBackend creates a new secret backend.
func (s *Service) CreateSecretBackend(ctx context.Context, backend coresecrets.SecretBackend) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if backend.ID == "" {
		return errors.Errorf("%w: missing ID", secretbackenderrors.NotValid)
	}
	if backend.Name == "" {
		return errors.Errorf("%w: missing name", secretbackenderrors.NotValid)
	}
	if err := validateExternalBackendName(backend.Name); err != nil {
		return errors.Capture(err)
	}
	p, err := s.registry(backend.BackendType)
	if err != nil {
		return errors.Errorf("getting backend provider type %q: %w", backend.BackendType, err)
	}
	configValidator, ok := p.(provider.ProviderConfig)
	if ok {
		defaults := configValidator.ConfigDefaults()
		if backend.Config == nil && len(defaults) > 0 {
			backend.Config = make(map[string]any)
		}
		for k, v := range defaults {
			if _, ok := backend.Config[k]; !ok {
				backend.Config[k] = v
			}
		}
		err = configValidator.ValidateConfig(nil, backend.Config, backend.TokenRotateInterval)
		if err != nil {
			return errors.Errorf("%w: config for provider %q: %w", secretbackenderrors.NotValid, backend.BackendType, err)
		}
	}
	if err := pingBackend(p, backend.Config); err != nil {
		return errors.Capture(err)
	}

	var nextRotateTime *time.Time
	if backend.TokenRotateInterval != nil && *backend.TokenRotateInterval > 0 {
		if !provider.HasAuthRefresh(p) {
			return errors.Errorf("%w: token refresh on secret backend of type %q", secretbackenderrors.NotSupported, p.Type())
		}
		nextRotateTime, err = coresecrets.NextBackendRotateTime(s.clock.Now(), *backend.TokenRotateInterval)
		if err != nil {
			return errors.Capture(err)
		}
	}
	_, err = s.st.CreateSecretBackend(
		ctx, secretbackend.CreateSecretBackendParams{
			BackendIdentifier: secretbackend.BackendIdentifier{
				ID:   backend.ID,
				Name: backend.Name,
			},
			BackendType:         backend.BackendType,
			TokenRotateInterval: backend.TokenRotateInterval,
			Config:              backend.Config,
			NextRotateTime:      nextRotateTime,
		},
	)
	return errors.Capture(err)
}

// UpdateSecretBackend updates an existing secret backend.
func (s *Service) UpdateSecretBackend(ctx context.Context, params UpdateSecretBackendParams) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if err := params.Validate(); err != nil {
		return errors.Capture(err)
	}

	if params.NewName != nil {
		if err := validateExternalBackendName(*params.NewName); err != nil {
			return errors.Capture(err)
		}
	}

	existing, err := s.st.GetSecretBackend(ctx, params.BackendIdentifier)
	if err != nil {
		return errors.Capture(err)
	}

	p, err := s.registry(existing.BackendType)
	if err != nil {
		return errors.Capture(err)
	}

	cfgToApply := make(map[string]any)
	maps.Copy(cfgToApply, existing.Config)
	maps.Copy(cfgToApply, params.Config)
	for _, k := range params.Reset {
		delete(cfgToApply, k)
	}
	configValidator, ok := p.(provider.ProviderConfig)
	if ok {
		defaults := configValidator.ConfigDefaults()
		for _, k := range params.Reset {
			if defaultVal, ok := defaults[k]; ok {
				cfgToApply[k] = defaultVal
			}
		}
		err = configValidator.ValidateConfig(existing.Config, cfgToApply, params.TokenRotateInterval)
		if err != nil {
			return errors.Errorf("%w: config for provider %q: %w", secretbackenderrors.NotValid, existing.BackendType, err)
		}
	}
	if !params.SkipPing {
		if err := pingBackend(p, cfgToApply); err != nil {
			return errors.Capture(err)
		}
	}
	params.Config = cfgToApply

	if params.TokenRotateInterval != nil && *params.TokenRotateInterval > 0 {
		if !provider.HasAuthRefresh(p) {
			return errors.Errorf("token refresh on secret backend of type %q %w", p.Type(), coreerrors.NotSupported)
		}
		params.NextRotateTime, err = coresecrets.NextBackendRotateTime(s.clock.Now(), *params.TokenRotateInterval)
		if err != nil {
			return errors.Capture(err)
		}
	}
	_, err = s.st.UpdateSecretBackend(ctx, params.UpdateSecretBackendParams)
	return errors.Capture(err)
}

// DeleteSecretBackend deletes a secret backend.
func (s *Service) DeleteSecretBackend(ctx context.Context, params DeleteSecretBackendParams) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	return s.st.DeleteSecretBackend(ctx, params.BackendIdentifier, params.DeleteInUse)
}

// AddSecretBackendReference adds a reference to track that a secret revision
// is stored in the specified backend. It returns a rollback function to remove
// the reference if needed. If valueRef is nil, the reference is to the internal
// backend.
func (s *Service) AddSecretBackendReference(
	ctx context.Context, valueRef *coresecrets.ValueRef, modelID coremodel.UUID, revisionID string, secretID string,
) (func() error, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	if modelID == "" {
		return nil, errors.Errorf("missing model ID")
	}
	if revisionID == "" {
		return nil, errors.Errorf("missing revision ID")
	}
	if secretID == "" {
		return nil, errors.Errorf("missing secret ID")
	}

	return s.st.AddSecretBackendReference(ctx, valueRef, modelID, revisionID, secretID)
}

// RotateBackendToken rotates the token for the given secret backend.
func (s *Service) RotateBackendToken(ctx context.Context, backendID string) error {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	backendInfo, err := s.st.GetSecretBackend(ctx, secretbackend.BackendIdentifier{ID: backendID})
	if err != nil {
		return errors.Capture(err)
	}
	p, err := s.registry(backendInfo.BackendType)
	if err != nil {
		return errors.Capture(err)
	}
	if !provider.HasAuthRefresh(p) {
		return nil
	}

	if backendInfo.TokenRotateInterval == nil || *backendInfo.TokenRotateInterval == 0 {
		s.logger.Debugf(ctx, "not rotating token for secret backend %q", backendInfo.Name)
		return nil
	}

	s.logger.Debugf(ctx, "refresh token for backend %v", backendInfo.Name)
	cfg := provider.BackendConfig{
		BackendType: backendInfo.BackendType,
		Config:      backendInfo.Config,
	}
	// Ideally, we should do this in a transaction, but it's not critical.
	// Because it's called by a single worker at a time.
	var nextRotateTime time.Time
	auth, err := p.(provider.SupportAuthRefresh).RefreshAuth(ctx, cfg, *backendInfo.TokenRotateInterval)
	if err != nil {
		s.logger.Debugf(ctx, "refreshing auth token for %q: %v", backendInfo.Name, err)
		// If there's a permission error, we can't recover from that.
		if errors.Is(err, internalsecrets.PermissionDenied) {
			return errors.Capture(err)
		}
	} else {
		_, err = s.st.UpdateSecretBackend(ctx, secretbackend.UpdateSecretBackendParams{
			BackendIdentifier: secretbackend.BackendIdentifier{ID: backendID},
			Config:            auth.Config,
		})
		if err == nil {
			next, _ := coresecrets.NextBackendRotateTime(s.clock.Now(), *backendInfo.TokenRotateInterval)
			nextRotateTime = *next
		}
	}

	if nextRotateTime.IsZero() {
		nextRotateTime = s.clock.Now().Add(2 * time.Minute)
	}
	s.logger.Debugf(ctx, "updating token rotation for %q, next: %s", backendInfo.Name, nextRotateTime)
	err = s.st.SecretBackendRotated(ctx, backendID, nextRotateTime)
	return errors.Capture(err)
}

// GetRevisionsToDrain looks at the supplied revisions and returns any which should be
// drained to a different backend for the specified model.
func (s *Service) GetRevisionsToDrain(ctx context.Context, modelUUID coremodel.UUID, revs []coresecrets.SecretExternalRevision) ([]RevisionInfo, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	internalBackendUUID, activeBackendUUID, err := s.st.GetInternalAndActiveBackendUUIDs(ctx, modelUUID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var result []RevisionInfo
	for _, r := range revs {
		if r.ValueRef != nil {
			if r.ValueRef.BackendID == activeBackendUUID {
				// The secret is in the active backend, so we don't need to drain.
				continue
			}
		} else {
			// Only internal backend secrets have nil ValueRef.
			if internalBackendUUID == activeBackendUUID {
				// The nil valueRef means the secret is in the internal backend,
				// and if the internal backend is already the active backend, we don't need to drain.
				continue
			}
		}
		result = append(result, RevisionInfo{
			Revision: r.Revision,
			ValueRef: r.ValueRef,
		})
	}
	return result, nil
}

// WatcherFactory describes methods for creating watchers.
type WatcherFactory interface {
	// NewNamespaceWatcher returns a new watcher that filters changes from the
	// input base watcher's db/queue. Change-log events will be emitted only if
	// the filter accepts them, and dispatching the notifications via the
	// Changes channel. A filter option is required, though additional filter
	// options can be provided.
	NewNamespaceWatcher(
		ctx context.Context,
		initialQuery eventsource.NamespaceQuery,
		summary string,
		filterOption eventsource.FilterOption, filterOptions ...eventsource.FilterOption,
	) (watcher.StringsWatcher, error)

	// NewNotifyWatcher returns a new watcher that filters changes from the input
	// base watcher's db/queue. A single filter option is required, though
	// additional filter options can be provided.
	NewNotifyWatcher(
		ctx context.Context,
		summary string,
		filter eventsource.FilterOption,
		filterOpts ...eventsource.FilterOption,
	) (watcher.NotifyWatcher, error)
}

// WatchableService defines a service that can be watched for changes.
type WatchableService struct {
	Service
	watcherFactory WatcherFactory
}

// NewWatchableService creates a new WatchableService for interacting with the secret backend state and watching for changes.
func NewWatchableService(
	st State, logger logger.Logger,
	wf WatcherFactory,
) *WatchableService {
	return newWatchableService(
		st, logger, wf, clock.WallClock, provider.Provider,
	)
}

func newWatchableService(
	st State, logger logger.Logger,
	wf WatcherFactory,
	clk clock.Clock,
	registry SecretProviderRegistry,
) *WatchableService {
	return &WatchableService{
		Service: Service{
			st:       st,
			logger:   logger,
			clock:    clk,
			registry: registry,
		},
		watcherFactory: wf,
	}
}

// It's for testing.
var InitialNamespaceChanges = eventsource.InitialNamespaceChanges

// WatchSecretBackendRotationChanges returns a watcher for secret backend rotation changes.
func (s *WatchableService) WatchSecretBackendRotationChanges(ctx context.Context) (watcher.SecretBackendRotateWatcher, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	tableName, initialQ := s.st.InitialWatchStatementForSecretBackendRotationChanges()
	w, err := s.watcherFactory.NewNamespaceWatcher(
		ctx,
		InitialNamespaceChanges(initialQ),
		"secret backend rotation watcher",
		eventsource.NamespaceFilter(tableName, changestream.All),
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return newSecretBackendRotateWatcher(w, s.logger, s.st.GetSecretBackendRotateChanges)
}

// WatchSecretBackendChanged notifies when the model secret backend has changed.
func (s *WatchableService) WatchModelSecretBackendChanged(ctx context.Context, modelUUID coremodel.UUID) (watcher.NotifyWatcher, error) {
	ctx, span := trace.Start(ctx, trace.NameFromFunc())
	defer span.End()

	w, err := s.watcherFactory.NewNotifyWatcher(
		ctx,
		"model secret backend changed watcher",
		eventsource.PredicateFilter(
			s.st.NamespaceForWatchModelSecretBackend(),
			changestream.Changed,
			eventsource.EqualsPredicate(modelUUID.String()),
		),
	)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return w, nil
}

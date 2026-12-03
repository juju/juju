// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"slices"

	"github.com/juju/collections/set"
	"github.com/juju/tc"
	"go.uber.org/mock/gomock"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/leadership"
	coremodel "github.com/juju/juju/core/model"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/secret"
	"github.com/juju/juju/domain/secretbackend"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/domain/secretbackend/internal"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/secrets/provider/juju"
	"github.com/juju/juju/internal/secrets/provider/vault"
	jujutesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

func (s *serviceSuite) newSecretBackendAccessService(
	modelUUID coremodel.UUID, registry SecretProviderRegistry,
) *SecretBackendAccessService {
	return newSecretBackendAccessService(
		modelUUID, s.mockState, s.mockModelState, s.logger, s.clock, registry,
	)
}

func (s *serviceSuite) TestGetBackendForUserSecretsIncludesNewSecret(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	modelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	svc := s.newSecretBackendAccessService(modelUUID,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)
	accessor := secret.SecretAccessor{
		Kind: secret.ModelAccessor,
		ID:   modelUUID.String(),
	}
	adminCfg := &provider.ModelBackendConfig{
		ControllerUUID: jujutesting.ControllerTag.Id(),
		ModelUUID:      modelUUID.String(),
		ModelName:      "fred",
		BackendConfig: provider.BackendConfig{
			BackendType: vault.BackendType,
			Config:      provider.ConfigAttrs{"endpoint": "http://vault"},
		},
	}
	s.expectModelSecretBackends(modelUUID, "myvault",
		&secretbackend.SecretBackend{
			ID: jujuBackendID, Name: juju.BackendName, BackendType: juju.BackendType,
		},
		&secretbackend.SecretBackend{
			ID: vaultBackendID, Name: "myvault", BackendType: vault.BackendType,
			Config: map[string]any{"endpoint": "http://vault"},
		},
	)
	s.mockRegistry.EXPECT().Initialise(adminCfg).Return(nil)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(false)
	s.mockRegistry.EXPECT().RestrictedConfig(
		gomock.Any(), adminCfg, true, false, "",
		coresecrets.Accessor{
			Kind: coresecrets.ModelAccessor,
			ID:   modelUUID.String(),
		},
		[]string{"new-secret"}, provider.SecretRevisions{}, provider.SecretRevisions{},
	).Return(&adminCfg.BackendConfig, nil)
	s.mockRegistry.EXPECT().NewBackend(adminCfg).Return(s.mockSecretProvider, nil)

	s.mockModelState.EXPECT().GetGrantedSecretsForBackend(
		gomock.Any(), vaultBackendID,
		[]internal.SecretAccessor{{
			SubjectType: internal.SecretSubjectModel,
			SubjectID:   accessor.ID,
		}},
		[]internal.SecretRole{internal.SecretRoleManage},
	).Return(nil, nil)

	got, backendID, err := svc.GetBackendForUserSecrets(
		c.Context(), accessor, "new-secret",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.Equals, provider.SecretsBackend(s.mockSecretProvider))
	c.Check(backendID, tc.Equals, vaultBackendID)
}

func (s *serviceSuite) TestGetBackendForUserSecretsActiveBackendNotFound(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	modelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	svc := s.newSecretBackendAccessService(modelUUID,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)
	s.expectModelSecretBackends(modelUUID, "missing",
		&secretbackend.SecretBackend{
			ID: jujuBackendID, Name: juju.BackendName, BackendType: juju.BackendType,
		},
	)

	_, _, err := svc.GetBackendForUserSecrets(c.Context(), secret.SecretAccessor{
		Kind: secret.ModelAccessor,
		ID:   modelUUID.String(),
	})
	c.Assert(err, tc.ErrorIs, secretbackenderrors.NotFound)
}

func (s *serviceSuite) TestGetBackendForUserSecretsInvalidAccessor(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	svc := s.newSecretBackendAccessService(
		coremodel.UUID(jujutesting.ModelTag.Id()),
		func(string) (provider.SecretBackendProvider, error) {
			c.Fatalf("unexpected call to backend registry")
			return nil, nil
		},
	)

	_, _, err := svc.GetBackendForUserSecrets(c.Context(), secret.SecretAccessor{
		Kind: secret.ApplicationAccessor,
		ID:   "someapp",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
	c.Check(err, tc.ErrorMatches, `secret accessor kind "application" not supported`)
}

func (s *serviceSuite) TestSecretAccessors(c *tc.C) {
	got, err := secretAccessors(
		secret.SecretAccessor{Kind: secret.UnitAccessor, ID: "app/0"},
		secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "app"},
		secret.SecretAccessor{Kind: secret.ModelAccessor, ID: "model-uuid"},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []internal.SecretAccessor{
		{SubjectType: internal.SecretSubjectUnit, SubjectID: "app/0"},
		{SubjectType: internal.SecretSubjectApplication, SubjectID: "app"},
		{SubjectType: internal.SecretSubjectModel, SubjectID: "model-uuid"},
	})

	_, err = secretAccessors(secret.SecretAccessor{Kind: "bogus", ID: "x"})
	c.Check(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *serviceSuite) TestSecretRolesSatisfying(c *tc.C) {
	c.Check(secretRolesSatisfying(coresecrets.RoleView), tc.DeepEquals,
		[]internal.SecretRole{internal.SecretRoleView, internal.SecretRoleManage})
	c.Check(secretRolesSatisfying(coresecrets.RoleManage), tc.DeepEquals,
		[]internal.SecretRole{internal.SecretRoleManage})
	c.Check(secretRolesSatisfying(coresecrets.RoleNone), tc.HasLen, 0)
}

func (s *serviceSuite) TestGetDrainBackendConfigQueriesAllBackends(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	modelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	svc := s.newSecretBackendAccessService(modelUUID,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)
	s.expectModelSecretBackends(modelUUID, "myvault",
		&secretbackend.SecretBackend{
			ID: vaultBackendID, Name: "myvault", BackendType: vault.BackendType,
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(false)
	s.mockRegistry.EXPECT().RestrictedConfig(
		gomock.Any(), gomock.Any(), true, true, "",
		coresecrets.Accessor{Kind: coresecrets.ModelAccessor, ID: modelUUID.String()},
		[]string{"internal-secret"}, provider.SecretRevisions{},
		provider.SecretRevisions{},
	).Return(&provider.BackendConfig{BackendType: vault.BackendType}, nil)

	s.mockModelState.EXPECT().GetGrantedSecretsForDrain(
		gomock.Any(),
		[]internal.SecretAccessor{{
			SubjectType: internal.SecretSubjectModel,
			SubjectID:   modelUUID.String(),
		}},
		[]internal.SecretRole{internal.SecretRoleManage},
	).Return([]coresecrets.SecretRevisionRef{{
		URI: &coresecrets.URI{ID: "internal-secret"},
	}}, nil)

	info, err := svc.GetDrainBackendConfig(c.Context(), DrainBackendConfigParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   modelUUID.String(),
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.ActiveID, tc.Equals, vaultBackendID)
	c.Check(info.Configs, tc.HasLen, 1)
}

// grantedSecretsModelState is a [ModelState] which serves granted secrets
// from functions written in terms of domain accessors and roles, so that
// tests can assert on the accessors and role requested by the service.
type grantedSecretsModelState struct {
	forBackend func(
		ctx context.Context, backendID string, role coresecrets.SecretRole,
		consumers ...secret.SecretAccessor,
	) ([]coresecrets.SecretRevisionRef, error)
	forDrain func(
		ctx context.Context, role coresecrets.SecretRole,
		consumers ...secret.SecretAccessor,
	) ([]coresecrets.SecretRevisionRef, error)
	createIssuedToken func(
		ctx context.Context, token secretbackend.SecretBackendIssuedToken,
	) error
}

func (m *grantedSecretsModelState) CreateSecretBackendIssuedToken(
	ctx context.Context, token secretbackend.SecretBackendIssuedToken,
) error {
	if m.createIssuedToken == nil {
		return errors.New("unexpected call to CreateSecretBackendIssuedToken")
	}
	return m.createIssuedToken(ctx, token)
}

func (m *grantedSecretsModelState) GetGrantedSecretsForBackend(
	ctx context.Context, backendID string,
	accessors []internal.SecretAccessor, roles []internal.SecretRole,
) ([]coresecrets.SecretRevisionRef, error) {
	return m.forBackend(ctx, backendID, secretRole(roles), domainAccessors(accessors)...)
}

func (m *grantedSecretsModelState) GetGrantedSecretsForDrain(
	ctx context.Context,
	accessors []internal.SecretAccessor, roles []internal.SecretRole,
) ([]coresecrets.SecretRevisionRef, error) {
	return m.forDrain(ctx, secretRole(roles), domainAccessors(accessors)...)
}

func secretRole(roles []internal.SecretRole) coresecrets.SecretRole {
	switch {
	case slices.Contains(roles, internal.SecretRoleView):
		return coresecrets.RoleView
	case slices.Contains(roles, internal.SecretRoleManage):
		return coresecrets.RoleManage
	default:
		return coresecrets.RoleNone
	}
}

func domainAccessors(accessors []internal.SecretAccessor) []secret.SecretAccessor {
	result := make([]secret.SecretAccessor, len(accessors))
	for i, a := range accessors {
		result[i].ID = a.SubjectID
		switch a.SubjectType {
		case internal.SecretSubjectUnit:
			result[i].Kind = secret.UnitAccessor
		case internal.SecretSubjectApplication:
			result[i].Kind = secret.ApplicationAccessor
		case internal.SecretSubjectModel:
			result[i].Kind = secret.ModelAccessor
		}
	}
	return result
}

func (s *serviceSuite) TestGetLocalBackendConfigQueriesGrantsByRole(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	modelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	svc := s.newSecretBackendAccessService(modelUUID,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)
	s.expectModelSecretBackends(modelUUID, "myvault",
		&secretbackend.SecretBackend{
			ID: vaultBackendID, Name: "myvault", BackendType: vault.BackendType,
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(false)
	s.mockRegistry.EXPECT().RestrictedConfig(
		gomock.Any(), gomock.Any(), true, false, "", gomock.Any(),
		gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(&provider.BackendConfig{BackendType: vault.BackendType}, nil)

	unit := internal.SecretAccessor{
		SubjectType: internal.SecretSubjectUnit, SubjectID: "mysql/0",
	}
	app := internal.SecretAccessor{
		SubjectType: internal.SecretSubjectApplication, SubjectID: "mysql",
	}
	viewOrManage := []internal.SecretRole{
		internal.SecretRoleView, internal.SecretRoleManage,
	}
	manage := []internal.SecretRole{internal.SecretRoleManage}

	s.mockModelState.EXPECT().GetGrantedSecretsForBackend(gomock.Any(),
		vaultBackendID, []internal.SecretAccessor{app}, viewOrManage,
	).Return(nil, nil)
	s.mockModelState.EXPECT().GetGrantedSecretsForBackend(gomock.Any(),
		vaultBackendID, []internal.SecretAccessor{unit}, manage,
	).Return(nil, nil)
	s.mockModelState.EXPECT().GetGrantedSecretsForBackend(gomock.Any(),
		vaultBackendID, []internal.SecretAccessor{unit, app}, viewOrManage,
	).Return(nil, nil)

	_, err := svc.GetLocalBackendConfig(c.Context(), BackendConfigParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor, ID: "mysql/0",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *serviceSuite) TestGetLocalBackendConfigMultipleBackends(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	const otherBackendID = "other-vault-id"
	modelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	svc := s.newSecretBackendAccessService(modelUUID,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)
	s.expectModelSecretBackends(modelUUID, "myvault",
		&secretbackend.SecretBackend{
			ID: vaultBackendID, Name: "myvault", BackendType: vault.BackendType,
		},
		&secretbackend.SecretBackend{
			ID: otherBackendID, Name: "othervault", BackendType: vault.BackendType,
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil).Times(2)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(false).Times(2)

	accessor := []internal.SecretAccessor{{
		SubjectType: internal.SecretSubjectModel, SubjectID: modelUUID.String(),
	}}
	manage := []internal.SecretRole{internal.SecretRoleManage}
	modelAccessor := coresecrets.Accessor{
		Kind: coresecrets.ModelAccessor, ID: modelUUID.String(),
	}
	for backendID, secretID := range map[string]string{
		vaultBackendID: "secret-a",
		otherBackendID: "secret-b",
	} {
		uri := &coresecrets.URI{ID: secretID}
		s.mockModelState.EXPECT().GetGrantedSecretsForBackend(gomock.Any(),
			backendID, accessor, manage,
		).Return([]coresecrets.SecretRevisionRef{{
			URI: uri, RevisionID: "rev-" + secretID,
		}}, nil)

		owned := provider.SecretRevisions{}
		owned.Add(uri, "rev-"+secretID)
		s.mockRegistry.EXPECT().RestrictedConfig(
			gomock.Any(), gomock.Any(), true, false, "", modelAccessor,
			[]string{secretID}, owned, provider.SecretRevisions{},
		).Return(&provider.BackendConfig{
			BackendType: vault.BackendType,
			Config:      provider.ConfigAttrs{"secret": secretID},
		}, nil)
	}

	info, err := svc.GetLocalBackendConfig(c.Context(), BackendConfigParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.ModelAccessor, ID: modelUUID.String(),
		},
		BackendIDs: []string{vaultBackendID, otherBackendID},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.ActiveID, tc.Equals, vaultBackendID)
	c.Assert(info.Configs, tc.HasLen, 2)
	c.Check(info.Configs[vaultBackendID].Config["secret"], tc.Equals, "secret-a")
	c.Check(info.Configs[otherBackendID].Config["secret"], tc.Equals, "secret-b")
}

func (s *serviceSuite) TestGetRemoteBackendConfigRecordsIssuedToken(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	var (
		recorded               secretbackend.SecretBackendIssuedToken
		recordCalled           bool
		recordedBeforeHandover bool
		issuedTokenUUID        string
	)
	grants := &grantedSecretsModelState{
		forBackend: func(
			_ context.Context, _ string, role coresecrets.SecretRole,
			_ ...secret.SecretAccessor,
		) ([]coresecrets.SecretRevisionRef, error) {
			if role == coresecrets.RoleManage {
				return []coresecrets.SecretRevisionRef{{
					URI: &coresecrets.URI{ID: "owned-1"}, RevisionID: "owned-rev-1",
				}}, nil
			}
			return []coresecrets.SecretRevisionRef{{
				URI: &coresecrets.URI{ID: "read-1"}, RevisionID: "read-rev-1",
			}}, nil
		},
		createIssuedToken: func(
			_ context.Context, token secretbackend.SecretBackendIssuedToken,
		) error {
			recorded = token
			recordCalled = true
			return nil
		},
	}
	svc := newSecretBackendAccessService(
		coremodel.UUID(jujutesting.ModelTag.Id()),
		s.mockState, grants, s.logger, s.clock,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)

	coreAccessor := coresecrets.Accessor{
		Kind: coresecrets.UnitAccessor,
		ID:   "gitlab/0",
	}
	token := NewMockToken(ctrl)
	ownedIDs := []string{"owned-1", "reserved-1"}
	adminCfg := provider.ModelBackendConfig{
		ControllerUUID: jujutesting.ControllerTag.Id(),
		ModelUUID:      jujutesting.ModelTag.Id(),
		ModelName:      "fred",
		BackendConfig: provider.BackendConfig{
			BackendType: "some-backend",
		},
	}
	backendUUID := uuid.MustNewUUID().String()
	s.expectGetSecretBackendConfigForAdminDefault("iaas",
		secretbackend.BackendIdentifier{ID: backendUUID, Name: "backend1"},
		&secretbackend.SecretBackend{
			ID: backendUUID, Name: "backend1", BackendType: "some-backend",
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil)
	token.EXPECT().Check().Return(nil)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(true)

	// The credential is handed over by RestrictedConfig; by the time it
	// runs, the record must already have been written.
	s.mockRegistry.EXPECT().RestrictedConfig(
		gomock.Any(), &adminCfg, false, false, gomock.Any(), coreAccessor,
		ownedIDs,
		provider.SecretRevisions{"owned-1": set.NewStrings("owned-rev-1")},
		provider.SecretRevisions{"read-1": set.NewStrings("read-rev-1")},
	).DoAndReturn(func(
		_ context.Context, _ *provider.ModelBackendConfig, _, _ bool,
		tokenUUID string, _ coresecrets.Accessor, _ []string,
		_, _ provider.SecretRevisions,
	) (*provider.BackendConfig, error) {
		recordedBeforeHandover = recordCalled
		issuedTokenUUID = tokenUUID
		return &adminCfg.BackendConfig, nil
	})

	_, err := svc.GetRemoteBackendConfig(c.Context(), BackendConfigParams{
		LeaderToken: token,
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor,
			ID:   coreAccessor.ID,
		},
		BackendIDs:        []string{backendUUID},
		ReservedSecretIDs: []string{"reserved-1"},
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(recordedBeforeHandover, tc.IsTrue,
		tc.Commentf("the token record must be written before the credential is handed over"))
	c.Check(issuedTokenUUID, tc.Not(tc.Equals), "")
	c.Check(recorded.TokenUUID, tc.Equals, issuedTokenUUID)
	c.Check(recorded.BackendUUID, tc.Equals, backendUUID)
	c.Check(recorded.ConsumerKind, tc.Equals, secret.UnitAccessor)
	c.Check(recorded.ConsumerID, tc.Equals, "gitlab/0")
	c.Check(recorded.ExpireTime.Sub(s.clock.Now()), tc.Equals, coresecrets.IssuedTokenValidity)

	// The scope hash is deterministic over the request's access scope.
	expectedHash, err := secretbackend.SecretBackendIssuedTokenScopeHash(
		false, ownedIDs, []string{"owned-rev-1"}, []string{"read-rev-1"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(recorded.ScopeHash, tc.Equals, expectedHash)
}

func (s *serviceSuite) TestGetRemoteBackendConfigIssuedTokenRecordFailed(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	grants := &grantedSecretsModelState{
		forBackend: func(
			context.Context, string, coresecrets.SecretRole, ...secret.SecretAccessor,
		) ([]coresecrets.SecretRevisionRef, error) {
			return nil, nil
		},
		createIssuedToken: func(
			context.Context, secretbackend.SecretBackendIssuedToken,
		) error {
			return errors.New("boom")
		},
	}
	svc := newSecretBackendAccessService(
		coremodel.UUID(jujutesting.ModelTag.Id()),
		s.mockState, grants, s.logger, s.clock,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)

	token := NewMockToken(ctrl)
	backendUUID := uuid.MustNewUUID().String()
	s.expectGetSecretBackendConfigForAdminDefault("iaas",
		secretbackend.BackendIdentifier{ID: backendUUID, Name: "backend1"},
		&secretbackend.SecretBackend{
			ID: backendUUID, Name: "backend1", BackendType: "some-backend",
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil)
	token.EXPECT().Check().Return(nil)
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(true)
	// RestrictedConfig must not be reached when recording fails, so no
	// expectation is set for it.

	_, err := svc.GetRemoteBackendConfig(c.Context(), BackendConfigParams{
		LeaderToken: token,
		Accessor:    secret.SecretAccessor{Kind: secret.UnitAccessor, ID: "gitlab/0"},
		BackendIDs:  []string{backendUUID},
	})
	c.Assert(err, tc.ErrorMatches, "recording issued token: boom")
}

func (s *serviceSuite) TestGetDrainBackendConfigRecordsIssuedToken(c *tc.C) {
	ctrl := s.setupMocks(c)
	defer ctrl.Finish()

	var recorded secretbackend.SecretBackendIssuedToken
	grants := &grantedSecretsModelState{
		forDrain: func(
			_ context.Context, role coresecrets.SecretRole,
			_ ...secret.SecretAccessor,
		) ([]coresecrets.SecretRevisionRef, error) {
			if role == coresecrets.RoleManage {
				return []coresecrets.SecretRevisionRef{{
					URI: &coresecrets.URI{ID: "owned-1"}, RevisionID: "owned-rev-1",
				}}, nil
			}
			return nil, nil
		},
		createIssuedToken: func(
			_ context.Context, token secretbackend.SecretBackendIssuedToken,
		) error {
			recorded = token
			return nil
		},
	}
	svc := newSecretBackendAccessService(
		coremodel.UUID(jujutesting.ModelTag.Id()),
		s.mockState, grants, s.logger, s.clock,
		func(string) (provider.SecretBackendProvider, error) {
			return s.mockRegistry, nil
		},
	)

	coreAccessor := coresecrets.Accessor{
		Kind: coresecrets.UnitAccessor,
		ID:   "gitlab/0",
	}
	token := NewMockToken(ctrl)
	ownedIDs := []string{"owned-1"}
	adminCfg := provider.ModelBackendConfig{
		ControllerUUID: jujutesting.ControllerTag.Id(),
		ModelUUID:      jujutesting.ModelTag.Id(),
		ModelName:      "fred",
		BackendConfig: provider.BackendConfig{
			BackendType: "some-backend",
		},
	}
	backendUUID := uuid.MustNewUUID().String()
	s.expectGetSecretBackendConfigForAdminDefault("iaas",
		secretbackend.BackendIdentifier{ID: backendUUID, Name: "backend1"},
		&secretbackend.SecretBackend{
			ID: backendUUID, Name: "backend1", BackendType: "some-backend",
		},
	)
	s.mockRegistry.EXPECT().Initialise(gomock.Any()).Return(nil)
	token.EXPECT().Check().Return(leadership.NewNotLeaderError("", ""))
	s.mockRegistry.EXPECT().ShouldIssueTokens().Return(true)

	// forDrain is true, so the provider is told this is a drain credential.
	s.mockRegistry.EXPECT().RestrictedConfig(
		gomock.Any(), &adminCfg, true, true, gomock.Any(), coreAccessor,
		ownedIDs,
		provider.SecretRevisions{"owned-1": set.NewStrings("owned-rev-1")},
		provider.SecretRevisions{},
	).Return(&adminCfg.BackendConfig, nil)

	_, err := svc.GetDrainBackendConfig(c.Context(), DrainBackendConfigParams{
		LeaderToken: token,
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor,
			ID:   coreAccessor.ID,
		},
		BackendID: backendUUID,
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(recorded.ConsumerKind, tc.Equals, secret.UnitAccessor)
	c.Check(recorded.ConsumerID, tc.Equals, "gitlab/0")
	c.Check(recorded.BackendUUID, tc.Equals, backendUUID)

	drainHash, err := secretbackend.SecretBackendIssuedTokenScopeHash(
		true, ownedIDs, []string{"owned-rev-1"}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(recorded.ScopeHash, tc.Equals, drainHash)

	// The drain flag changes the hash, so a drain credential is not reused
	// for a normal access scope and vice versa.
	plainHash, err := secretbackend.SecretBackendIssuedTokenScopeHash(
		false, ownedIDs, []string{"owned-rev-1"}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(recorded.ScopeHash, tc.Not(tc.Equals), plainHash)
}

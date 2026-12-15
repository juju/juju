// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secrets_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/apiserver/authentication"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	facademocks "github.com/juju/juju/apiserver/facade/mocks"
	apisecrets "github.com/juju/juju/apiserver/facades/client/secrets"
	"github.com/juju/juju/apiserver/facades/client/secrets/mocks"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/permission"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	secretservice "github.com/juju/juju/domain/secret/service"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

type SecretsSuite struct {
	testhelpers.IsolationSuite

	authorizer               *facademocks.MockAuthorizer
	authTag                  names.Tag
	secretService            *mocks.MockSecretService
	secretBackendService     *mocks.MockSecretBackendService
	userSecretBackendService *mocks.MockUserSecretBackendService
	modelName                string
}

func TestSecretsSuite(t *testing.T) {
	tc.Run(t, &SecretsSuite{})
}

func (s *SecretsSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.authTag = names.NewUserTag("foo")
	s.modelName = "testmodel"
}

func (s *SecretsSuite) setup(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.authorizer = facademocks.NewMockAuthorizer(ctrl)
	s.secretService = mocks.NewMockSecretService(ctrl)
	s.secretBackendService = mocks.NewMockSecretBackendService(ctrl)
	s.userSecretBackendService = mocks.NewMockUserSecretBackendService(ctrl)
	return ctrl
}

func (s *SecretsSuite) expectAuthClient() {
	s.authorizer.EXPECT().AuthClient().Return(true)
}

func (s *SecretsSuite) TestListSecrets(c *tc.C) {
	s.assertListSecrets(c, false)
}

func (s *SecretsSuite) TestListSecretsBackendNamesError(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.ReadAccess, coretesting.ModelTag).Return(nil)
	s.secretService.EXPECT().ListSecrets(gomock.Any(), nil, secret.NilRevision, secret.NilLabels).Return(
		[]*coresecrets.SecretMetadata{{URI: coresecrets.NewURI()}},
		[][]*coresecrets.SecretRevisionMetadata{{}},
		nil,
	)
	s.secretBackendService.EXPECT().GetSecretBackendNames(gomock.Any()).
		Return(nil, errors.New("boom"))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.ListSecrets(c.Context(), params.ListSecretsArgs{})
	c.Assert(err, tc.ErrorMatches, "boom")
}

func (s *SecretsSuite) TestListSecretsReveal(c *tc.C) {
	s.assertListSecrets(c, true)
}

func (s *SecretsSuite) assertListSecrets(c *tc.C, reveal bool) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	if reveal {
		s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.SuperuserAccess, coretesting.ControllerTag).Return(nil)
	} else {
		s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.ReadAccess, coretesting.ModelTag).Return(nil)
	}

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	now := time.Now()
	uri := coresecrets.NewURI()
	metadata := []*coresecrets.SecretMetadata{{
		URI:                    uri,
		Version:                1,
		Owner:                  coresecrets.Owner{Kind: coresecrets.ApplicationOwner, ID: "mysql"},
		RotatePolicy:           coresecrets.RotateHourly,
		LatestRevision:         2,
		LatestRevisionChecksum: "7a38bf81f383f69433ad6e900d35b3e2385593f76a7b7ab5d4355b8ba41ee24b",
		LatestExpireTime:       new(now),
		NextRotateTime:         new(now.Add(time.Hour)),
		Description:            "shhh",
		Label:                  "foobar",
		CreateTime:             now,
		UpdateTime:             now.Add(time.Second),
	}}
	revisions := [][]*coresecrets.SecretRevisionMetadata{
		{{
			// Content without a value reference is in the internal backend.
			Revision:   666,
			CreateTime: now,
			UpdateTime: now.Add(time.Second),
			ExpireTime: new(now.Add(time.Hour)),
		}, {
			// A backend that no longer exists is reported as unknown.
			Revision: 667,
			ValueRef: &coresecrets.ValueRef{
				BackendID: "not-a-valid-backend-id",
			},
			CreateTime: now,
			UpdateTime: now.Add(2 * time.Second),
			ExpireTime: new(now.Add(2 * time.Hour)),
		}, {
			Revision:   668,
			ValueRef:   &coresecrets.ValueRef{BackendID: "vault-id"},
			CreateTime: now,
			UpdateTime: now.Add(2 * time.Second),
			ExpireTime: new(now.Add(2 * time.Hour)),
		}, {
			// The kubernetes backend is reported by the built-in name
			// (model_name-local).
			Revision:   669,
			ValueRef:   &coresecrets.ValueRef{BackendID: "k8s-id"},
			CreateTime: now,
			UpdateTime: now.Add(2 * time.Second),
			ExpireTime: new(now.Add(2 * time.Hour)),
		}, {
			Revision:   670,
			ValueRef:   &coresecrets.ValueRef{BackendID: "internal-id"},
			CreateTime: now,
			UpdateTime: now.Add(2 * time.Second),
			ExpireTime: new(now.Add(2 * time.Hour)),
		}},
		{},
	}

	s.secretBackendService.EXPECT().GetSecretBackendNames(gomock.Any()).Return(
		map[string]string{
			"vault-id":    "some backend",
			"k8s-id":      "kubernetes",
			"internal-id": "internal",
		}, nil,
	)
	s.secretService.EXPECT().ListSecrets(gomock.Any(), nil, secret.NilRevision, secret.NilLabels).Return(
		metadata, revisions, nil,
	)
	s.secretService.EXPECT().GetSecretGrants(gomock.Any(), uri, coresecrets.RoleView).Return([]secretservice.SecretAccess{
		{
			Scope: secret.SecretAccessScope{
				Kind: secret.RelationAccessScope,
				ID:   "gitlab:server mysql:db",
			},
			Subject: secret.SecretAccessor{
				Kind: secret.ApplicationAccessor,
				ID:   "gitlab",
			},
			Role: coresecrets.RoleView,
		},
	}, nil)

	var valueResult *params.SecretValueResult
	if reveal {
		valueResult = &params.SecretValueResult{
			Data: map[string]string{"foo": "bar"},
		}
		// The facade supplies the secret service with backends obtained
		// from the secret backend service for this model.
		s.secretBackendService.EXPECT().GetModelSecretBackends(
			gomock.Any(), coremodel.UUID(coretesting.ModelTag.Id()),
		).Return("backend-id", nil, nil)
		s.secretService.EXPECT().GetSecretContentFromBackend(gomock.Any(), uri, 2, gomock.Any()).DoAndReturn(
			func(
				ctx context.Context, _ *coresecrets.URI, _ int,
				getBackends secretservice.ModelBackendsGetter,
			) (coresecrets.SecretValue, error) {
				activeBackendID, _, err := getBackends(ctx, false)
				c.Assert(err, tc.ErrorIsNil)
				c.Check(activeBackendID, tc.Equals, "backend-id")
				return coresecrets.NewSecretValue(valueResult.Data), nil
			},
		)
	}

	results, err := facade.ListSecrets(c.Context(), params.ListSecretsArgs{ShowSecrets: reveal})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.ListSecretResults{
		Results: []params.ListSecretResult{{
			URI:                    uri.String(),
			Version:                1,
			OwnerTag:               "application-mysql",
			RotatePolicy:           string(coresecrets.RotateHourly),
			LatestExpireTime:       new(now),
			NextRotateTime:         new(now.Add(time.Hour)),
			Description:            "shhh",
			Label:                  "foobar",
			LatestRevision:         2,
			LatestRevisionChecksum: "7a38bf81f383f69433ad6e900d35b3e2385593f76a7b7ab5d4355b8ba41ee24b",
			CreateTime:             now,
			UpdateTime:             now.Add(time.Second),
			Value:                  valueResult,
			Revisions: []params.SecretRevision{{
				Revision:    666,
				BackendName: new("internal"),
				CreateTime:  now,
				UpdateTime:  now.Add(time.Second),
				ExpireTime:  new(now.Add(time.Hour)),
			}, {
				Revision:    667,
				BackendName: new("<unknown>"),
				CreateTime:  now,
				UpdateTime:  now.Add(2 * time.Second),
				ExpireTime:  new(now.Add(2 * time.Hour)),
			}, {
				Revision:    668,
				BackendName: new("some backend"),
				CreateTime:  now,
				UpdateTime:  now.Add(2 * time.Second),
				ExpireTime:  new(now.Add(2 * time.Hour)),
			}, {
				Revision:    669,
				BackendName: new("testmodel-local"),
				CreateTime:  now,
				UpdateTime:  now.Add(2 * time.Second),
				ExpireTime:  new(now.Add(2 * time.Hour)),
			}, {
				Revision:    670,
				BackendName: new("internal"),
				CreateTime:  now,
				UpdateTime:  now.Add(2 * time.Second),
				ExpireTime:  new(now.Add(2 * time.Hour)),
			}},
			Access: []params.AccessInfo{
				{TargetTag: "application-gitlab", ScopeTag: "relation-gitlab.server#mysql.db", Role: "view"},
			},
		}},
	})
}

func (s *SecretsSuite) TestListSecretsRevealResolvesBackendsOnce(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.SuperuserAccess, coretesting.ControllerTag).Return(nil)

	uri1, uri2 := coresecrets.NewURI(), coresecrets.NewURI()
	s.secretService.EXPECT().ListSecrets(gomock.Any(), nil, secret.NilRevision, secret.NilLabels).Return(
		[]*coresecrets.SecretMetadata{
			{URI: uri1, Owner: coresecrets.Owner{Kind: coresecrets.ModelOwner, ID: coretesting.ModelTag.Id()}, LatestRevision: 1},
			{URI: uri2, Owner: coresecrets.Owner{Kind: coresecrets.ModelOwner, ID: coretesting.ModelTag.Id()}, LatestRevision: 1},
		},
		[][]*coresecrets.SecretRevisionMetadata{{}, {}},
		nil,
	)
	s.secretBackendService.EXPECT().GetSecretBackendNames(gomock.Any()).Return(nil, nil)
	s.secretService.EXPECT().GetSecretGrants(gomock.Any(), gomock.Any(), coresecrets.RoleView).Return(nil, nil).Times(2)

	// The backends are resolved for the first secret and reused for the
	// second. A refresh while reading a secret resolves them again.
	s.secretBackendService.EXPECT().GetModelSecretBackends(
		gomock.Any(), coremodel.UUID(coretesting.ModelTag.Id()),
	).Return("backend-id", nil, nil).Times(2)
	s.secretService.EXPECT().GetSecretContentFromBackend(gomock.Any(), uri1, 1, gomock.Any()).DoAndReturn(
		func(
			ctx context.Context, _ *coresecrets.URI, _ int,
			getBackends secretservice.ModelBackendsGetter,
		) (coresecrets.SecretValue, error) {
			_, _, err := getBackends(ctx, false)
			c.Assert(err, tc.ErrorIsNil)
			return coresecrets.NewSecretValue(map[string]string{"foo": "bar"}), nil
		},
	)
	s.secretService.EXPECT().GetSecretContentFromBackend(gomock.Any(), uri2, 1, gomock.Any()).DoAndReturn(
		func(
			ctx context.Context, _ *coresecrets.URI, _ int,
			getBackends secretservice.ModelBackendsGetter,
		) (coresecrets.SecretValue, error) {
			for _, refresh := range []bool{false, true} {
				activeBackendID, _, err := getBackends(ctx, refresh)
				c.Assert(err, tc.ErrorIsNil)
				c.Check(activeBackendID, tc.Equals, "backend-id")
			}
			return coresecrets.NewSecretValue(map[string]string{"foo": "bar"}), nil
		},
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	results, err := facade.ListSecrets(c.Context(), params.ListSecretsArgs{ShowSecrets: true})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results.Results, tc.HasLen, 2)
	c.Check(results.Results[0].Value.Error, tc.IsNil)
	c.Check(results.Results[1].Value.Error, tc.IsNil)
}

func (s *SecretsSuite) TestListSecretsPermissionDenied(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.ReadAccess, coretesting.ModelTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.ListSecrets(c.Context(), params.ListSecretsArgs{})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestListSecretsPermissionDeniedShow(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.SuperuserAccess, coretesting.ControllerTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission))
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.AdminAccess, coretesting.ModelTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.ListSecrets(c.Context(), params.ListSecretsArgs{ShowSecrets: true})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestCreateSecretsPermissionDenied(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.CreateSecrets(c.Context(), params.CreateSecretArgs{})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestCreateSecretsEmptyData(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	uriStrPtr := new(uri.String())

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.CreateSecrets(c.Context(), params.CreateSecretArgs{
		Args: []params.CreateSecretArg{
			{
				OwnerTag: coretesting.ModelTag.Id(),
				URI:      uriStrPtr,
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Results[0].Error.Message, tc.DeepEquals, "empty secret value not valid")
}

func (s *SecretsSuite) TestCreateSecrets(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	s.userSecretBackendService.EXPECT().GetBackendForUserSecrets(
		gomock.Any(), secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   coretesting.ModelTag.Id(),
		}, gomock.Any(),
	).DoAndReturn(func(
		_ context.Context, _ secret.SecretAccessor, newSecretIDs ...string,
	) (provider.SecretsBackend, string, error) {
		c.Check(newSecretIDs, tc.HasLen, 1)
		return nil, "backend-id", nil
	})
	s.secretService.EXPECT().CreateUserSecret(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, arg1 *coresecrets.URI, params secretservice.CreateUserSecretParams) error {
		c.Assert(arg1, tc.NotZero)
		c.Assert(params.Version, tc.Equals, 1)
		c.Assert(params.UpdateUserSecretParams.Description, tc.DeepEquals, new("this is a user secret."))
		c.Assert(params.UpdateUserSecretParams.Label, tc.DeepEquals, new("label"))
		c.Assert(params.UpdateUserSecretParams.Data, tc.DeepEquals, coresecrets.SecretData(map[string]string{"foo": "bar"}))
		c.Assert(params.UpdateUserSecretParams.Checksum, tc.Equals, "7a38bf81f383f69433ad6e900d35b3e2385593f76a7b7ab5d4355b8ba41ee24b")
		// The backend getter obtains the client from the secret backend
		// service, naming the new secret.
		_, backendID, err := params.BackendGetter(ctx)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(backendID, tc.Equals, "backend-id")
		return nil
	})
	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.CreateSecrets(c.Context(), params.CreateSecretArgs{
		Args: []params.CreateSecretArg{
			{
				OwnerTag: coretesting.ModelTag.Id(),
				UpsertSecretArg: params.UpsertSecretArg{
					Description: new("this is a user secret."),
					Label:       new("label"),
					Content: params.SecretContentParams{
						Data: map[string]string{"foo": "bar"},
					},
				},
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Results[0].Result, tc.NotZero)
}

func (s *SecretsSuite) assertUpdateSecrets(c *tc.C, uri *coresecrets.URI) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	var (
		uriString, existingLabel string
	)
	if uri == nil {
		existingLabel = "my-secret"
		uri = coresecrets.NewURI()
		s.secretService.EXPECT().GetUserSecretURIByLabel(gomock.Any(), "my-secret").Return(uri, nil)
	} else {
		uriString = uri.String()
	}
	s.userSecretBackendService.EXPECT().GetBackendForUserSecrets(
		gomock.Any(), secret.SecretAccessor{
			Kind: secret.ModelAccessor,
			ID:   coretesting.ModelTag.Id(),
		},
	).Return(nil, "backend-id", nil)
	s.secretService.EXPECT().UpdateUserSecret(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, arg1 *coresecrets.URI, params secretservice.UpdateUserSecretParams) error {
		c.Assert(arg1, tc.DeepEquals, uri)
		c.Assert(params.Description, tc.DeepEquals, new("this is a user secret."))
		c.Assert(params.Label, tc.DeepEquals, new("label"))
		c.Assert(params.AutoPrune, tc.DeepEquals, new(true))
		c.Assert(params.Data, tc.DeepEquals, coresecrets.SecretData(map[string]string{"foo": "bar"}))
		c.Assert(params.Checksum, tc.Equals, "7a38bf81f383f69433ad6e900d35b3e2385593f76a7b7ab5d4355b8ba41ee24b")
		_, backendID, err := params.BackendGetter(ctx)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(backendID, tc.Equals, "backend-id")
		return nil
	})
	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.UpdateSecrets(c.Context(), params.UpdateUserSecretArgs{
		Args: []params.UpdateUserSecretArg{
			{
				AutoPrune:     new(true),
				URI:           uriString,
				ExistingLabel: existingLabel,
				UpsertSecretArg: params.UpsertSecretArg{
					Description: new("this is a user secret."),
					Label:       new("label"),
					Content: params.SecretContentParams{
						Data: map[string]string{"foo": "bar"},
					},
				},
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result.Results[0].Error, tc.IsNil)
}

func (s *SecretsSuite) TestUpdateSecrets(c *tc.C) {
	s.assertUpdateSecrets(c, coresecrets.NewURI())
}

func (s *SecretsSuite) TestUpdateSecretsByName(c *tc.C) {
	s.assertUpdateSecrets(c, nil)
}

func (s *SecretsSuite) TestRemoveSecrets(c *tc.C) {
	defer s.setup(c).Finish()
	s.expectAuthClient()

	uri := coresecrets.NewURI()
	expectURI := *uri
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)
	s.secretService.EXPECT().DeleteSecret(gomock.Any(), &expectURI, secret.DeleteSecretParams{
		Accessor:  secret.SecretAccessor{Kind: secret.ModelAccessor, ID: coretesting.ModelTag.Id()},
		Revisions: []int{666},
	}).Return(nil)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)
	results, err := facade.RemoveSecrets(c.Context(), params.DeleteSecretArgs{
		Args: []params.DeleteSecretArg{{
			URI:       expectURI.String(),
			Revisions: []int{666},
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.ErrorResults{
		Results: []params.ErrorResult{{}},
	})
}

func (s *SecretsSuite) TestRemoveSecretsFailedNotModelAdmin(c *tc.C) {
	defer s.setup(c).Finish()
	s.expectAuthClient()

	uri := coresecrets.NewURI()
	expectURI := *uri
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(apiservererrors.ErrPerm)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)
	_, err = facade.RemoveSecrets(c.Context(), params.DeleteSecretArgs{
		Args: []params.DeleteSecretArg{{
			URI:       expectURI.String(),
			Revisions: []int{666},
		}},
	})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestRemoveSecretRevision(c *tc.C) {
	defer s.setup(c).Finish()
	s.expectAuthClient()

	uri := coresecrets.NewURI()
	expectURI := *uri
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)
	s.secretService.EXPECT().DeleteSecret(gomock.Any(), &expectURI, secret.DeleteSecretParams{
		Accessor:  secret.SecretAccessor{Kind: secret.ModelAccessor, ID: coretesting.ModelTag.Id()},
		Revisions: []int{666},
	}).Return(nil)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)
	results, err := facade.RemoveSecrets(c.Context(), params.DeleteSecretArgs{
		Args: []params.DeleteSecretArg{{
			URI:       expectURI.String(),
			Revisions: []int{666},
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.ErrorResults{
		Results: []params.ErrorResult{{}},
	})
}

func (s *SecretsSuite) TestRemoveSecretNotFound(c *tc.C) {
	defer s.setup(c).Finish()
	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	expectURI := *uri
	s.secretService.EXPECT().DeleteSecret(gomock.Any(), &expectURI, secret.DeleteSecretParams{
		Accessor:  secret.SecretAccessor{Kind: secret.ModelAccessor, ID: coretesting.ModelTag.Id()},
		Revisions: []int{666},
	}).Return(secreterrors.SecretNotFound)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)
	results, err := facade.RemoveSecrets(c.Context(), params.DeleteSecretArgs{
		Args: []params.DeleteSecretArg{{
			URI:       expectURI.String(),
			Revisions: []int{666},
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results.Results[0].Error, tc.Satisfies, params.IsCodeSecretNotFound)
}

func (s *SecretsSuite) TestGrantSecret(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	s.secretService.EXPECT().GrantSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "gitlab"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)
	s.secretService.EXPECT().GrantSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "mysql"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.GrantSecret(c.Context(), params.GrantRevokeUserSecretArg{
		URI: uri.String(),
		Applications: []string{
			"gitlab", "mysql",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{Results: []params.ErrorResult{{Error: nil}, {Error: nil}}})
}

func (s *SecretsSuite) TestGrantSecretByName(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	s.secretService.EXPECT().GetUserSecretURIByLabel(gomock.Any(), "my-secret").Return(uri, nil)
	s.secretService.EXPECT().GrantSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "gitlab"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)
	s.secretService.EXPECT().GrantSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "mysql"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.GrantSecret(c.Context(), params.GrantRevokeUserSecretArg{
		Label: "my-secret",
		Applications: []string{
			"gitlab", "mysql",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{Results: []params.ErrorResult{{Error: nil}, {Error: nil}}})
}

func (s *SecretsSuite) TestGrantSecretPermissionDenied(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission),
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.GrantSecret(c.Context(), params.GrantRevokeUserSecretArg{Label: "my-secret"})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestRevokeSecret(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	s.secretService.EXPECT().RevokeSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "gitlab"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)
	s.secretService.EXPECT().RevokeSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg *coresecrets.URI, params secret.SecretAccessParams) error {
			c.Assert(arg, tc.DeepEquals, uri)
			c.Assert(params.Scope, tc.DeepEquals,
				secret.SecretAccessScope{Kind: secret.ModelAccessScope, ID: coretesting.ModelTag.Id()})
			c.Assert(params.Subject, tc.DeepEquals,
				secret.SecretAccessor{Kind: secret.ApplicationAccessor, ID: "mysql"})
			c.Assert(params.Role, tc.Equals, coresecrets.RoleView)
			return nil
		},
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	result, err := facade.RevokeSecret(c.Context(), params.GrantRevokeUserSecretArg{
		URI: uri.String(),
		Applications: []string{
			"gitlab", "mysql",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{Results: []params.ErrorResult{{Error: nil}, {Error: nil}}})
}

func (s *SecretsSuite) TestRevokeSecretPermissionDenied(c *tc.C) {
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(
		errors.WithType(apiservererrors.ErrPerm, authentication.ErrorEntityMissingPermission),
	)

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	_, err = facade.RevokeSecret(c.Context(), params.GrantRevokeUserSecretArg{Label: "my-secret"})
	c.Assert(err, tc.ErrorMatches, "permission denied")
}

func (s *SecretsSuite) TestListSecretsGrantsNotFound(c *tc.C) {
	// Arrange: GetSecretGrants reports the secret has gone away.
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.ReadAccess, coretesting.ModelTag).Return(nil)

	uri := coresecrets.NewURI()
	s.secretService.EXPECT().ListSecrets(gomock.Any(), nil, secret.NilRevision, secret.NilLabels).Return(
		[]*coresecrets.SecretMetadata{{
			URI:   uri,
			Owner: coresecrets.Owner{Kind: coresecrets.ModelOwner, ID: coretesting.ModelTag.Id()},
		}},
		[][]*coresecrets.SecretRevisionMetadata{{}},
		nil,
	)
	s.secretBackendService.EXPECT().GetSecretBackendNames(gomock.Any()).Return(nil, nil)
	s.secretService.EXPECT().GetSecretGrants(gomock.Any(), uri, coresecrets.RoleView).
		Return(nil, fmt.Errorf("boom: %w", secreterrors.SecretNotFound))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	// Act:
	_, err = facade.ListSecrets(c.Context(), params.ListSecretsArgs{})

	// Assert:
	c.Assert(err, tc.DeepEquals, &params.Error{
		Code:    params.CodeSecretNotFound,
		Message: fmt.Sprintf("secret %q not found", uri),
	})
}

func (s *SecretsSuite) TestListSecretsRevealErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
		message  string
	}{{
		sentinel: secreterrors.SecretRevisionNotFound,
		code:     params.CodeSecretRevisionNotFound,
		message:  "boom: secret revision not found",
	}, {
		sentinel: secretbackenderrors.NotFound,
		code:     params.CodeSecretBackendNotFound,
		message:  "boom: secret backend not found",
	}} {
		func() {
			// Arrange: reading the revision content from the backend fails.
			defer s.setup(c).Finish()

			s.expectAuthClient()
			s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.SuperuserAccess, coretesting.ControllerTag).Return(nil)

			uri := coresecrets.NewURI()
			s.secretService.EXPECT().ListSecrets(gomock.Any(), nil, secret.NilRevision, secret.NilLabels).Return(
				[]*coresecrets.SecretMetadata{{
					URI:            uri,
					Owner:          coresecrets.Owner{Kind: coresecrets.ModelOwner, ID: coretesting.ModelTag.Id()},
					LatestRevision: 2,
				}},
				[][]*coresecrets.SecretRevisionMetadata{{}},
				nil,
			)
			s.secretBackendService.EXPECT().GetSecretBackendNames(gomock.Any()).Return(nil, nil)
			s.secretService.EXPECT().GetSecretGrants(gomock.Any(), uri, coresecrets.RoleView).Return(nil, nil)
			s.secretService.EXPECT().GetSecretContentFromBackend(gomock.Any(), uri, 2, gomock.Any()).
				Return(nil, fmt.Errorf("boom: %w", t.sentinel))

			facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
			c.Assert(err, tc.ErrorIsNil)

			// Act:
			results, err := facade.ListSecrets(c.Context(), params.ListSecretsArgs{ShowSecrets: true})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Check(results.Results[0].Value, tc.DeepEquals, &params.SecretValueResult{
				Error: &params.Error{
					Code:    t.code,
					Message: fmt.Sprintf("getting content for secret %q: %s", uri, t.message),
				},
			})
		}()
	}
}

func (s *SecretsSuite) TestUpdateSecretsErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
		message  string
	}{{
		sentinel: secreterrors.SecretNotFound,
		code:     params.CodeSecretNotFound,
		message:  "secret %q not found",
	}, {
		sentinel: secreterrors.PermissionDenied,
		code:     params.CodeUnauthorized,
		message:  "cannot update secret %q: boom: permission denied",
	}} {
		func() {
			// Arrange:
			defer s.setup(c).Finish()

			s.expectAuthClient()
			s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

			uri := coresecrets.NewURI()
			s.secretService.EXPECT().UpdateUserSecret(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(fmt.Errorf("boom: %w", t.sentinel))

			facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
			c.Assert(err, tc.ErrorIsNil)

			// Act:
			results, err := facade.UpdateSecrets(c.Context(), params.UpdateUserSecretArgs{
				Args: []params.UpdateUserSecretArg{{
					URI: uri.String(),
					UpsertSecretArg: params.UpsertSecretArg{
						Description: new("this is a user secret."),
					},
				}},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
				Code:    t.code,
				Message: fmt.Sprintf(t.message, uri),
			})
		}()
	}
}

func (s *SecretsSuite) TestUpdateSecretsLabelNotFound(c *tc.C) {
	// Arrange: resolving the existing label fails, exercising secretURI.
	defer s.setup(c).Finish()

	s.expectAuthClient()
	s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)
	s.secretService.EXPECT().GetUserSecretURIByLabel(gomock.Any(), "my-secret").
		Return(nil, fmt.Errorf("boom: %w", secreterrors.SecretNotFound))

	facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
	c.Assert(err, tc.ErrorIsNil)

	// Act:
	results, err := facade.UpdateSecrets(c.Context(), params.UpdateUserSecretArgs{
		Args: []params.UpdateUserSecretArg{{
			ExistingLabel: "my-secret",
			UpsertSecretArg: params.UpsertSecretArg{
				Description: new("this is a user secret."),
			},
		}},
	})

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results.Results, tc.HasLen, 1)
	c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
		Code:    params.CodeSecretNotFound,
		Message: `getting user secret for label "my-secret": boom: secret not found`,
	})
}

func (s *SecretsSuite) TestRemoveSecretsErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
		message  string
	}{{
		sentinel: secreterrors.SecretNotFound,
		code:     params.CodeSecretNotFound,
		message:  "secret %q not found",
	}, {
		sentinel: secreterrors.PermissionDenied,
		code:     params.CodeUnauthorized,
		message:  "cannot remove secret %q: boom: permission denied",
	}} {
		func() {
			// Arrange:
			defer s.setup(c).Finish()

			s.expectAuthClient()
			s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

			uri := coresecrets.NewURI()
			s.secretService.EXPECT().DeleteSecret(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(fmt.Errorf("boom: %w", t.sentinel))

			facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
			c.Assert(err, tc.ErrorIsNil)

			// Act:
			results, err := facade.RemoveSecrets(c.Context(), params.DeleteSecretArgs{
				Args: []params.DeleteSecretArg{{URI: uri.String()}},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
				Code:    t.code,
				Message: fmt.Sprintf(t.message, uri),
			})
		}()
	}
}

func (s *SecretsSuite) TestGrantSecretErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
		message  string
	}{{
		sentinel: secreterrors.SecretNotFound,
		code:     params.CodeSecretNotFound,
		message:  "secret %q not found",
	}, {
		sentinel: secreterrors.PermissionDenied,
		code:     params.CodeUnauthorized,
		message:  `cannot change access to %q for "gitlab": boom: permission denied`,
	}} {
		func() {
			// Arrange:
			defer s.setup(c).Finish()

			s.expectAuthClient()
			s.authorizer.EXPECT().HasPermission(gomock.Any(), permission.WriteAccess, coretesting.ModelTag).Return(nil)

			uri := coresecrets.NewURI()
			s.secretService.EXPECT().GrantSecretAccess(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(fmt.Errorf("boom: %w", t.sentinel))

			facade, err := apisecrets.NewTestAPI(s.authTag, s.authorizer, s.secretService, s.secretBackendService, s.userSecretBackendService, s.modelName)
			c.Assert(err, tc.ErrorIsNil)

			// Act:
			results, err := facade.GrantSecret(c.Context(), params.GrantRevokeUserSecretArg{
				URI:          uri.String(),
				Applications: []string{"gitlab"},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
				Code:    t.code,
				Message: fmt.Sprintf(t.message, uri),
			})
		}()
	}
}

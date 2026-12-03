// Copyright 2021 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package secretsmanager_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/clock/testclock"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"gopkg.in/macaroon.v2"

	apiservererrors "github.com/juju/juju/apiserver/errors"
	facademocks "github.com/juju/juju/apiserver/facade/mocks"
	"github.com/juju/juju/apiserver/facades/agent/secretsmanager"
	"github.com/juju/juju/apiserver/facades/agent/secretsmanager/mocks"
	"github.com/juju/juju/core/application"
	"github.com/juju/juju/core/model"
	relationtesting "github.com/juju/juju/core/relation/testing"
	coresecrets "github.com/juju/juju/core/secrets"
	unittesting "github.com/juju/juju/core/unit/testing"
	corewatcher "github.com/juju/juju/core/watcher"
	"github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	secretservice "github.com/juju/juju/domain/secret/service"
	secretbackenderrors "github.com/juju/juju/domain/secretbackend/errors"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	"github.com/juju/juju/internal/secrets"
	"github.com/juju/juju/internal/secrets/provider"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
	apitesting "github.com/juju/juju/juju/testing"
	"github.com/juju/juju/rpc/params"
)

type SecretsManagerSuite struct {
	testhelpers.IsolationSuite

	authorizer      *facademocks.MockAuthorizer
	watcherRegistry *facademocks.MockWatcherRegistry

	leadership                *mocks.MockChecker
	token                     *mocks.MockToken
	secretBackendService      *mocks.MockSecretBackendService
	secretService             *mocks.MockSecretService
	secretsConsumer           *mocks.MockSecretsConsumer
	secretsWatcher            *mocks.MockStringsWatcher
	secretTriggers            *mocks.MockSecretTriggers
	secretsTriggerWatcher     *mocks.MockSecretTriggerWatcher
	applicationService        *mocks.MockApplicationService
	crossModelRelationService *mocks.MockCrossModelRelationService
	remoteClient              *mocks.MockCrossModelSecretsClient
	authTag                   names.Tag
	clock                     clock.Clock

	facade *secretsmanager.SecretsManagerAPI
}

func TestSecretsManagerSuite(t *testing.T) {
	tc.Run(t, &SecretsManagerSuite{})
}

func (s *SecretsManagerSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.authTag = names.NewUnitTag("mariadb/0")
}

func (s *SecretsManagerSuite) setup(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.authorizer = facademocks.NewMockAuthorizer(ctrl)
	s.watcherRegistry = facademocks.NewMockWatcherRegistry(ctrl)

	s.leadership = mocks.NewMockChecker(ctrl)
	s.token = mocks.NewMockToken(ctrl)
	s.secretService = mocks.NewMockSecretService(ctrl)
	s.secretBackendService = mocks.NewMockSecretBackendService(ctrl)
	s.secretsConsumer = mocks.NewMockSecretsConsumer(ctrl)
	s.secretsWatcher = mocks.NewMockStringsWatcher(ctrl)
	s.secretTriggers = mocks.NewMockSecretTriggers(ctrl)
	s.secretsTriggerWatcher = mocks.NewMockSecretTriggerWatcher(ctrl)
	s.applicationService = mocks.NewMockApplicationService(ctrl)
	s.crossModelRelationService = mocks.NewMockCrossModelRelationService(ctrl)
	s.remoteClient = mocks.NewMockCrossModelSecretsClient(ctrl)
	s.expectAuthUnitAgent()

	s.clock = testclock.NewClock(time.Now())

	var err error
	s.facade, err = secretsmanager.NewTestAPI(
		c,
		s.authorizer, s.watcherRegistry, s.leadership, s.secretService, s.secretsConsumer,
		s.secretTriggers, s.secretBackendService, s.applicationService, s.crossModelRelationService,
		s.remoteClient,
		s.authTag, s.clock,
	)
	c.Assert(err, tc.ErrorIsNil)

	return ctrl
}

func (s *SecretsManagerSuite) expectAuthUnitAgent() {
	s.authorizer.EXPECT().AuthUnitAgent().Return(true)
}

type backendConfigParamsMatcher struct {
	c        *tc.C
	expected any
}

func (m backendConfigParamsMatcher) Matches(x any) bool {
	if obtained, ok := x.(secretbackendservice.BackendConfigParams); ok {
		m.c.Assert(obtained.GrantedSecretsGetter, tc.NotNil)
		obtained.GrantedSecretsGetter = nil
		m.c.Assert(obtained.IssuedTokenRecorder, tc.NotNil)
		obtained.IssuedTokenRecorder = nil
		m.c.Assert(obtained, tc.DeepEquals, m.expected)
		return true
	}
	obtained, ok := x.(secretbackendservice.DrainBackendConfigParams)
	if !ok {
		return false
	}
	m.c.Assert(obtained.GrantedSecretsForDrainGetter, tc.NotNil)
	obtained.GrantedSecretsForDrainGetter = nil
	m.c.Assert(obtained.IssuedTokenRecorder, tc.NotNil)
	obtained.IssuedTokenRecorder = nil
	m.c.Assert(obtained, tc.DeepEquals, m.expected)
	return true
}

func (m backendConfigParamsMatcher) String() string {
	return "Match the contents of BackendConfigParams"
}

func (s *SecretsManagerSuite) TestGetSecretBackendConfigs(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.secretService.EXPECT().GetReservedSecretIDs(gomock.Any(), gomock.Any()).Return([]string{"secret-x"}, nil)
	s.secretBackendService.EXPECT().BackendConfigInfo(gomock.Any(), backendConfigParamsMatcher{c: c,
		expected: secretbackendservice.BackendConfigParams{
			LeaderToken: s.token,
			Accessor: secret.SecretAccessor{
				Kind: secret.UnitAccessor,
				ID:   "mariadb/0",
			},
			ModelUUID:         model.UUID(coretesting.ModelTag.Id()),
			BackendIDs:        []string{"backend-id"},
			SameController:    true,
			ReservedSecretIDs: []string{"secret-x"},
		}}).Return(&provider.ModelBackendConfigInfo{
		ActiveID: "backend-id",
		Configs: map[string]provider.ModelBackendConfig{
			"backend-id": {
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				BackendConfig: provider.BackendConfig{
					BackendType: "some-backend",
					Config:      map[string]any{"foo": "bar"},
				},
			},
		},
	}, nil)

	result, err := s.facade.GetSecretBackendConfigs(c.Context(), params.SecretBackendArgs{
		BackendIDs: []string{"backend-id"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.SecretBackendConfigResults{
		ActiveID: "backend-id",
		Results: map[string]params.SecretBackendConfigResult{
			"backend-id": {
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       false,
				Config: params.SecretBackendConfig{
					BackendType: "some-backend",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		},
	})
}

func (s *SecretsManagerSuite) TestGetSecretBackendConfigsForDrain(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.secretBackendService.EXPECT().DrainBackendConfigInfo(gomock.Any(), backendConfigParamsMatcher{c: c,
		expected: secretbackendservice.DrainBackendConfigParams{
			LeaderToken: s.token,
			Accessor: secret.SecretAccessor{
				Kind: secret.UnitAccessor,
				ID:   "mariadb/0",
			},
			ModelUUID: model.UUID(coretesting.ModelTag.Id()),
			BackendID: "backend-id",
		}}).Return(&provider.ModelBackendConfigInfo{
		ActiveID: "backend-id",
		Configs: map[string]provider.ModelBackendConfig{
			"backend-id": {
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				BackendConfig: provider.BackendConfig{
					BackendType: "some-backend",
					Config:      map[string]any{"foo": "admin"},
				},
			},
		},
	}, nil)

	result, err := s.facade.GetSecretBackendConfigs(c.Context(), params.SecretBackendArgs{
		ForDrain:   true,
		BackendIDs: []string{"backend-id"},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.SecretBackendConfigResults{
		ActiveID: "backend-id",
		Results: map[string]params.SecretBackendConfigResult{
			"backend-id": {
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "some-backend",
					Params:      map[string]any{"foo": "admin"},
				},
			},
		},
	})
}

func (s *SecretsManagerSuite) TestCreateSecretURIs(c *tc.C) {
	defer s.setup(c).Finish()

	uri1 := coresecrets.NewURI()
	uri2 := coresecrets.NewURI()
	s.secretService.EXPECT().CreateSecretURIs(gomock.Any(), gomock.Any(), 2).Return([]*coresecrets.URI{uri1, uri2}, nil)

	results, err := s.facade.CreateSecretURIs(c.Context(), params.CreateSecretURIsArg{
		Count: 2,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results.Results, tc.HasLen, 2)
	for _, r := range results.Results {
		_, err := coresecrets.ParseURI(r.Result)
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoHavingConsumerLabel(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretsConsumer.EXPECT().GetSecretConsumerAndLatest(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0")).Return(
		&coresecrets.SecretConsumerMetadata{
			Label: "label",
		}, 666, nil)

	results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
		ConsumerTag: "unit-mariadb/0",
		URIs:        []string{uri.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{
		Results: []params.SecretConsumerInfoResult{{
			Label:    "label",
			Revision: 666,
		}},
	})
}

func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoHavingNoConsumerLabel(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretsConsumer.EXPECT().GetSecretConsumerAndLatest(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0")).Return(
		&coresecrets.SecretConsumerMetadata{
			CurrentRevision: 665,
		}, 666, nil)

	results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
		ConsumerTag: "unit-mariadb/0",
		URIs:        []string{uri.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{
		Results: []params.SecretConsumerInfoResult{{
			Revision: 666,
		}},
	})
}

func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoForPeerUnitsAccessingAppOwnedSecrets(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretsConsumer.EXPECT().GetSecretConsumerAndLatest(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0")).Return(
		&coresecrets.SecretConsumerMetadata{
			CurrentRevision: 665,
			Label:           "owner-label",
		}, 666, nil)

	results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
		ConsumerTag: "unit-mariadb/0",
		URIs:        []string{uri.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{
		Results: []params.SecretConsumerInfoResult{{
			Label:    "owner-label",
			Revision: 666,
		}},
	})
}

func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoForPeerUnitInSameApplication(c *tc.C) {
	defer s.setup(c).Finish()

	// The caller authenticates as mariadb/0 and asks about a peer unit in
	// the same application. The same application guard must let this
	// through so the consumer lookup runs for mariadb/1.
	uri := coresecrets.NewURI()
	s.secretsConsumer.EXPECT().GetSecretConsumerAndLatest(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/1")).Return(
		&coresecrets.SecretConsumerMetadata{
			CurrentRevision: 666,
			Label:           "peer-label",
		}, 666, nil)

	results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
		ConsumerTag: "unit-mariadb/1",
		URIs:        []string{uri.String()},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{
		Results: []params.SecretConsumerInfoResult{{
			Label:    "peer-label",
			Revision: 666,
		}},
	})
}

func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoForOtherApplicationDenied(c *tc.C) {
	defer s.setup(c).Finish()

	// The caller authenticates as mariadb/0, so naming a consumer in a
	// different application must be refused before any consumer lookup
	// runs. No GetSecretConsumerAndLatest expectation is registered, so
	// the mock controller fails if the read is reached.
	uri := coresecrets.NewURI()
	results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
		ConsumerTag: "unit-othersql/0",
		URIs:        []string{uri.String()},
	})
	c.Assert(err, tc.ErrorIs, apiservererrors.ErrPerm)
	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{})
}

func (s *SecretsManagerSuite) TestGetSecretMetadata(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.token.EXPECT().Check().Return(nil)

	now := time.Now()
	uri := coresecrets.NewURI()
	s.secretService.EXPECT().ListCharmSecrets(gomock.Any(), []secret.CharmSecretOwner{{
		Kind: secret.UnitCharmSecretOwner,
		ID:   "mariadb/0",
	}, {
		Kind: secret.ApplicationCharmSecretOwner,
		ID:   "mariadb",
	}}).Return([]*coresecrets.SecretMetadata{{
		URI:                    uri,
		Owner:                  coresecrets.Owner{Kind: coresecrets.ApplicationOwner, ID: "mariadb"},
		Description:            "description",
		Label:                  "label",
		RotatePolicy:           coresecrets.RotateHourly,
		LatestRevision:         666,
		LatestRevisionChecksum: "deadbeef",
		LatestExpireTime:       &now,
		NextRotateTime:         &now,
	}}, [][]*coresecrets.SecretRevisionMetadata{{
		{
			Revision: 666,
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, {
			Revision: 667,
		},
	}}, nil)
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

	results, err := s.facade.GetSecretMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.ListSecretMetadataResults{
		Results: []params.ListSecretMetadataResult{{
			URI:                    uri.String(),
			OwnerTag:               "application-mariadb",
			Description:            "description",
			Label:                  "label",
			RotatePolicy:           coresecrets.RotateHourly.String(),
			LatestRevision:         666,
			LatestRevisionChecksum: "deadbeef",
			LatestExpireTime:       &now,
			NextRotateTime:         &now,
			Access: []params.AccessInfo{
				{TargetTag: "application-gitlab", ScopeTag: "relation-gitlab.server#mysql.db", Role: "view"},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentInvalidArg(c *tc.C) {
	defer s.setup(c).Finish()

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{{}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results.Results[0].Error, tc.ErrorMatches, `both uri and label are empty`)
}

func (s *SecretsManagerSuite) TestGetSecretContentForOwnerSecretURIArg(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), uri, "").Return(uri, nil, nil)

	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(668, nil)

	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String()},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentForOwnerSecretLabelArg(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), nil, "foo").Return(uri, nil, nil)

	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(668, nil)

	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{Label: "foo"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentForAppSecretUpdateLabel(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), uri, "foo").Return(uri, nil, nil)

	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(668, nil)
	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Label: "foo"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentForUnitAccessApplicationOwnedSecretByLabel(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), nil, "foo").Return(uri, nil, nil)

	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(668, nil)

	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{Label: "foo"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentConsumerUnitAgent(c *tc.C) {
	s.authTag = names.NewUnitTag("mariadb/0")

	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), uri, "").Return(uri, nil, nil)
	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(666, nil)
	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String()},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentConsumerLabelOnly(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), nil, "label").Return(uri, nil, nil)
	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, false, nil).
		Return(666, nil)
	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{Label: "label"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentConsumerUpdateArg(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), uri, "label").Return(uri, new("label"), nil)
	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), true, false, new("label")).
		Return(668, nil)

	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Label: "label", Refresh: true},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentConsumerPeekArg(c *tc.C) {
	defer s.setup(c).Finish()

	data := map[string]string{"foo": "bar"}
	val := coresecrets.NewSecretValue(data)
	uri := coresecrets.NewURI()

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unittesting.GenNewName(c, "mariadb/0"), uri, "").Return(uri, nil, nil)
	s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"), false, true, nil).
		Return(668, nil)
	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		val, nil, nil,
	)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Peek: true},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{Data: data},
		}},
	})
}

func (s *SecretsManagerSuite) TestWatchConsumedSecretsChanges(c *tc.C) {
	defer s.setup(c).Finish()

	s.secretsConsumer.EXPECT().WatchConsumedSecretsChanges(gomock.Any(), unittesting.GenNewName(c, "mariadb/0")).Return(
		s.secretsWatcher, nil,
	)
	s.watcherRegistry.EXPECT().Register(gomock.Any(), s.secretsWatcher).Return("1", nil)

	uri := coresecrets.NewURI()
	watchChan := make(chan []string, 1)
	watchChan <- []string{uri.String()}
	s.secretsWatcher.EXPECT().Changes().Return(watchChan)

	result, err := s.facade.WatchConsumedSecretsChanges(c.Context(), params.Entities{
		Entities: []params.Entity{{
			Tag: "unit-mariadb-0",
		}, {
			Tag: "unit-foo-0",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.StringsWatchResults{
		Results: []params.StringsWatchResult{{
			StringsWatcherId: "1",
			Changes:          []string{uri.String()},
		}, {
			Error: &params.Error{Code: "unauthorized access", Message: "permission denied"},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretRevisionContentInfo(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, secret.SecretAccessor{
		Kind: secret.UnitAccessor,
		ID:   "mariadb/0",
	}).Return(
		nil, &coresecrets.ValueRef{
			BackendID:  "backend-id",
			RevisionID: "rev-id",
		}, nil,
	)
	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.secretBackendService.EXPECT().BackendConfigInfo(gomock.Any(), backendConfigParamsMatcher{c: c,
		expected: secretbackendservice.BackendConfigParams{
			LeaderToken: s.token,
			Accessor: secret.SecretAccessor{
				Kind: secret.UnitAccessor,
				ID:   "mariadb/0",
			},
			ModelUUID:      model.UUID(coretesting.ModelTag.Id()),
			BackendIDs:     []string{"backend-id"},
			SameController: true,
		}}).Return(&provider.ModelBackendConfigInfo{
		ActiveID: "backend-id",
		Configs: map[string]provider.ModelBackendConfig{
			"backend-id": {
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				BackendConfig: provider.BackendConfig{
					BackendType: "some-backend",
					Config:      map[string]any{"foo": "bar"},
				},
			},
		},
	}, nil)

	results, err := s.facade.GetSecretRevisionContentInfo(c.Context(), params.SecretRevisionArg{
		URI:       uri.String(),
		Revisions: []int{666},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       false,
				Config: params.SecretBackendConfig{
					BackendType: "some-backend",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestWatchObsolete(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.token.EXPECT().Check().Return(nil)
	s.secretTriggers.EXPECT().WatchObsoleteSecrets(gomock.Any(), []secret.CharmSecretOwner{{
		Kind: secret.UnitCharmSecretOwner,
		ID:   "mariadb/0",
	}, {
		Kind: secret.ApplicationCharmSecretOwner,
		ID:   "mariadb",
	}}).Return(
		s.secretsWatcher, nil,
	)
	s.watcherRegistry.EXPECT().Register(gomock.Any(), s.secretsWatcher).Return("1", nil)

	uri := coresecrets.NewURI()
	watchChan := make(chan []string, 1)
	watchChan <- []string{uri.String()}
	s.secretsWatcher.EXPECT().Changes().Return(watchChan)

	result, err := s.facade.WatchObsolete(c.Context(), params.Entities{
		Entities: []params.Entity{{
			Tag: "unit-mariadb-0",
		}, {
			Tag: "application-mariadb",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.StringsWatchResult{
		StringsWatcherId: "1",
		Changes:          []string{uri.String()},
	})
}

func (s *SecretsManagerSuite) TestWatchDeleted(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.token.EXPECT().Check().Return(nil)
	s.secretTriggers.EXPECT().WatchDeletedSecrets(gomock.Any(), []secret.CharmSecretOwner{{
		Kind: secret.UnitCharmSecretOwner,
		ID:   "mariadb/0",
	}, {
		Kind: secret.ApplicationCharmSecretOwner,
		ID:   "mariadb",
	}}).Return(
		s.secretsWatcher, nil,
	)
	s.watcherRegistry.EXPECT().Register(gomock.Any(), s.secretsWatcher).Return("1", nil)

	uri := coresecrets.NewURI()
	watchChan := make(chan []string, 1)
	watchChan <- []string{uri.String()}
	s.secretsWatcher.EXPECT().Changes().Return(watchChan)

	result, err := s.facade.WatchDeleted(c.Context(), params.Entities{
		Entities: []params.Entity{{
			Tag: "unit-mariadb-0",
		}, {
			Tag: "application-mariadb",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.StringsWatchResult{
		StringsWatcherId: "1",
		Changes:          []string{uri.String()},
	})
}

func (s *SecretsManagerSuite) TestWatchSecretsRotationChanges(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.token.EXPECT().Check().Return(nil)
	s.secretTriggers.EXPECT().WatchSecretsRotationChanges(gomock.Any(),
		[]secret.CharmSecretOwner{{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mariadb/0",
		}, {
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mariadb",
		}}).Return(
		s.secretsTriggerWatcher, nil,
	)
	s.watcherRegistry.EXPECT().Register(gomock.Any(), s.secretsTriggerWatcher).Return("1", nil)

	next := time.Now().Add(time.Hour)
	uri := coresecrets.NewURI()
	rotateChan := make(chan []corewatcher.SecretTriggerChange, 1)
	rotateChan <- []corewatcher.SecretTriggerChange{{
		URI:             uri,
		NextTriggerTime: next,
	}}
	s.secretsTriggerWatcher.EXPECT().Changes().Return(rotateChan)

	result, err := s.facade.WatchSecretsRotationChanges(c.Context(), params.Entities{
		Entities: []params.Entity{{
			Tag: "unit-mariadb-0",
		}, {
			Tag: "application-mariadb",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.SecretTriggerWatchResult{
		WatcherId: "1",
		Changes: []params.SecretTriggerChange{{
			URI:             uri.ID,
			NextTriggerTime: next,
		}},
	})
}

func (s *SecretsManagerSuite) TestSecretsRotated(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretTriggers.EXPECT().SecretRotated(gomock.Any(), uri, secretservice.SecretRotatedParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor,
			ID:   "mariadb/0",
		},
		OriginalRevision: 666,
		Skip:             false,
	}).Return(errors.New("boom"))

	result, err := s.facade.SecretsRotated(c.Context(), params.SecretRotatedArgs{
		Args: []params.SecretRotatedArg{{
			URI:              uri.ID,
			OriginalRevision: 666,
		}, {
			URI: "bad",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{
		Results: []params.ErrorResult{
			{
				Error: &params.Error{Code: "", Message: `boom`},
			},
			{
				Error: &params.Error{Code: params.CodeNotValid, Message: `secret URI "bad" not valid`},
			},
		},
	})
}

func (s *SecretsManagerSuite) TestSecretsRotatedRetry(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretTriggers.EXPECT().SecretRotated(gomock.Any(), uri, secretservice.SecretRotatedParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor,
			ID:   "mariadb/0",
		},
		OriginalRevision: 666,
		Skip:             false,
	}).Return(errors.New("boom"))

	result, err := s.facade.SecretsRotated(c.Context(), params.SecretRotatedArgs{
		Args: []params.SecretRotatedArg{{
			URI:              uri.ID,
			OriginalRevision: 666,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{
		Results: []params.ErrorResult{
			{
				Error: &params.Error{Code: "", Message: `boom`},
			},
		},
	})
}

func (s *SecretsManagerSuite) TestSecretsRotatedForce(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI()
	s.secretTriggers.EXPECT().SecretRotated(gomock.Any(), uri, secretservice.SecretRotatedParams{
		Accessor: secret.SecretAccessor{
			Kind: secret.UnitAccessor,
			ID:   "mariadb/0",
		},
		OriginalRevision: 666,
		Skip:             false,
	}).Return(errors.New("boom"))

	result, err := s.facade.SecretsRotated(c.Context(), params.SecretRotatedArgs{
		Args: []params.SecretRotatedArg{{
			URI:              uri.ID,
			OriginalRevision: 666,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.ErrorResults{
		Results: []params.ErrorResult{
			{
				Error: &params.Error{Code: "", Message: `boom`},
			},
		},
	})
}

func (s *SecretsManagerSuite) TestWatchSecretRevisionsExpiryChanges(c *tc.C) {
	defer s.setup(c).Finish()

	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.token.EXPECT().Check().Return(nil)
	s.secretTriggers.EXPECT().WatchSecretRevisionsExpiryChanges(gomock.Any(),
		[]secret.CharmSecretOwner{{
			Kind: secret.UnitCharmSecretOwner,
			ID:   "mariadb/0",
		}, {
			Kind: secret.ApplicationCharmSecretOwner,
			ID:   "mariadb",
		}}).Return(
		s.secretsTriggerWatcher, nil,
	)
	s.watcherRegistry.EXPECT().Register(gomock.Any(), s.secretsTriggerWatcher).Return("1", nil)

	next := time.Now().Add(time.Hour)
	uri := coresecrets.NewURI()
	expiryChan := make(chan []corewatcher.SecretTriggerChange, 1)
	expiryChan <- []corewatcher.SecretTriggerChange{{
		URI:             uri,
		Revision:        666,
		NextTriggerTime: next,
	}}
	s.secretsTriggerWatcher.EXPECT().Changes().Return(expiryChan)

	result, err := s.facade.WatchSecretRevisionsExpiryChanges(c.Context(), params.Entities{
		Entities: []params.Entity{{
			Tag: "unit-mariadb-0",
		}, {
			Tag: "application-mariadb",
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, params.SecretTriggerWatchResult{
		WatcherId: "1",
		Changes: []params.SecretTriggerChange{{
			URI:             uri.ID,
			Revision:        666,
			NextTriggerTime: next,
		}},
	})
}

// func (s *SecretsManagerSuite) TestGetConsumerRemoteSecretsRevisionInfo(c *tc.C) {
//	defer s.setup(c).Finish()
//
//	uri := coresecrets.NewURI().WithSource("deadbeef-1bad-500d-9000-4b1d0d06f00d")
//	s.secretsConsumer.EXPECT().GetSecretConsumer(uri, names.NewApplicationTag("mariadb")).Return(
//		&coresecrets.SecretConsumerMetadata{
//			LatestRevision: 666,
//			Label:          "label",
//		}, nil)
//
//	results, err := s.facade.GetConsumerSecretsRevisionInfo(params.GetSecretConsumerInfoArgs{
//		ConsumerTag: "application-mariadb",
//		URIs:        []string{uri.String()},
//	})
//	c.Assert(err, tc.ErrorIsNil)
//	c.Assert(results, tc.DeepEquals, params.SecretConsumerInfoResults{
//		Results: []params.SecretConsumerInfoResult{{
//			Label:    "label",
//			Revision: 666,
//		}},
//	})
// }

func (s *SecretsManagerSuite) TestGetSecretContentCrossModelNewConsumer(c *tc.C) {
	ctrl := s.setup(c)
	defer ctrl.Finish()

	anotherUUID := "deadbeef-0bad-0666-8000-4b1d0d06f66d"
	uri := coresecrets.NewURI().WithSource(anotherUUID)

	consumer := unittesting.GenNewName(c, "mariadb/0")
	appUUID := tc.Must(c, application.NewUUID)
	relUUID := relationtesting.GenRelationUUID(c)
	mac := apitesting.MustNewMacaroon("id")

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), consumer, uri, "").
		Return(uri, nil, nil)

	s.remoteClient.EXPECT().Close()

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "mariadb").Return(appUUID, nil)
	s.secretsConsumer.EXPECT().GetSecretConsumer(gomock.Any(), uri, consumer).Return(nil, secreterrors.SecretConsumerNotFound)

	s.remoteClient.EXPECT().GetSecretAccessScope(gomock.Any(), uri, appUUID, 0).Return(relUUID, nil)
	s.crossModelRelationService.EXPECT().GetMacaroonForRelation(gomock.Any(), relUUID).Return(mac, nil)

	s.remoteClient.EXPECT().GetRemoteSecretContentInfo(
		gomock.Any(), uri, 0, true, false, coretesting.ControllerTag.Id(),
		appUUID, 0, macaroon.Slice{mac}).Return(
		&secrets.ContentParams{
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, &provider.ModelBackendConfig{
			ControllerUUID: coretesting.ControllerTag.Id(),
			ModelUUID:      coretesting.ModelTag.Id(),
			ModelName:      "fred",
			BackendConfig: provider.BackendConfig{
				BackendType: "vault",
				Config:      map[string]any{"foo": "bar"},
			},
		}, 666, true, nil)

	s.crossModelRelationService.EXPECT().SaveRemoteSecretConsumer(gomock.Any(), uri, consumer, coresecrets.SecretConsumerMetadata{
		CurrentRevision: 666,
	}, appUUID, relUUID)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Refresh: true},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "vault",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentCrossModelExistingConsumerNoRefresh(c *tc.C) {
	ctrl := s.setup(c)
	defer ctrl.Finish()

	anotherUUID := "deadbeef-0bad-0666-8000-4b1d0d06f66d"
	uri := coresecrets.NewURI().WithSource(anotherUUID)

	consumer := unittesting.GenNewName(c, "mariadb/0")
	appUUID := tc.Must(c, application.NewUUID)
	relUUID := relationtesting.GenRelationUUID(c)
	mac := apitesting.MustNewMacaroon("id")

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), consumer, uri, "").
		Return(uri, nil, nil)

	s.remoteClient.EXPECT().Close()

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "mariadb").Return(appUUID, nil)
	s.secretsConsumer.EXPECT().GetSecretConsumer(gomock.Any(), uri, consumer).Return(&coresecrets.SecretConsumerMetadata{
		CurrentRevision: 665,
	}, nil)

	s.remoteClient.EXPECT().GetSecretAccessScope(gomock.Any(), uri, appUUID, 0).Return(relUUID, nil)
	s.crossModelRelationService.EXPECT().GetMacaroonForRelation(gomock.Any(), relUUID).Return(mac, nil)

	s.remoteClient.EXPECT().GetRemoteSecretContentInfo(
		gomock.Any(), uri, 665, false, false, coretesting.ControllerTag.Id(),
		appUUID, 0, macaroon.Slice{mac}).Return(
		&secrets.ContentParams{
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, &provider.ModelBackendConfig{
			ControllerUUID: coretesting.ControllerTag.Id(),
			ModelUUID:      coretesting.ModelTag.Id(),
			ModelName:      "fred",
			BackendConfig: provider.BackendConfig{
				BackendType: "vault",
				Config:      map[string]any{"foo": "bar"},
			},
		}, 666, true, nil)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String()},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "vault",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentCrossModelExistingConsumerNoRefreshUpdateLabel(c *tc.C) {
	ctrl := s.setup(c)
	defer ctrl.Finish()

	anotherUUID := "deadbeef-0bad-0666-8000-4b1d0d06f66d"
	uri := coresecrets.NewURI().WithSource(anotherUUID)

	consumer := unittesting.GenNewName(c, "mariadb/0")
	appUUID := tc.Must(c, application.NewUUID)
	relUUID := relationtesting.GenRelationUUID(c)
	mac := apitesting.MustNewMacaroon("id")

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), consumer, uri, "foo").
		Return(uri, nil, nil)

	s.remoteClient.EXPECT().Close()

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "mariadb").Return(appUUID, nil)
	s.secretsConsumer.EXPECT().GetSecretConsumer(gomock.Any(), uri, consumer).Return(&coresecrets.SecretConsumerMetadata{
		CurrentRevision: 665,
	}, nil)

	s.remoteClient.EXPECT().GetSecretAccessScope(gomock.Any(), uri, appUUID, 0).Return(relUUID, nil)
	s.crossModelRelationService.EXPECT().GetMacaroonForRelation(gomock.Any(), relUUID).Return(mac, nil)

	s.remoteClient.EXPECT().GetRemoteSecretContentInfo(
		gomock.Any(), uri, 665, false, false, coretesting.ControllerTag.Id(),
		appUUID, 0, macaroon.Slice{mac}).Return(
		&secrets.ContentParams{
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, &provider.ModelBackendConfig{
			ControllerUUID: coretesting.ControllerTag.Id(),
			ModelUUID:      coretesting.ModelTag.Id(),
			ModelName:      "fred",
			BackendConfig: provider.BackendConfig{
				BackendType: "vault",
				Config:      map[string]any{"foo": "bar"},
			},
		}, 666, true, nil)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Label: "foo"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "vault",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentCrossModelExistingConsumerRefresh(c *tc.C) {
	ctrl := s.setup(c)
	defer ctrl.Finish()

	anotherUUID := "deadbeef-0bad-0666-8000-4b1d0d06f66d"
	uri := coresecrets.NewURI().WithSource(anotherUUID)

	consumer := unittesting.GenNewName(c, "mariadb/0")
	appUUID := tc.Must(c, application.NewUUID)
	relUUID := relationtesting.GenRelationUUID(c)
	mac := apitesting.MustNewMacaroon("id")

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), consumer, uri, "foo").
		Return(uri, new("foo"), nil)

	s.remoteClient.EXPECT().Close()

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "mariadb").Return(appUUID, nil)
	s.secretsConsumer.EXPECT().GetSecretConsumer(gomock.Any(), uri, consumer).Return(&coresecrets.SecretConsumerMetadata{
		CurrentRevision: 665,
	}, nil)

	s.remoteClient.EXPECT().GetSecretAccessScope(gomock.Any(), uri, appUUID, 0).Return(relUUID, nil)
	s.crossModelRelationService.EXPECT().GetMacaroonForRelation(gomock.Any(), relUUID).Return(mac, nil)

	s.remoteClient.EXPECT().GetRemoteSecretContentInfo(
		gomock.Any(), uri, 665, true, false, coretesting.ControllerTag.Id(),
		appUUID, 0, macaroon.Slice{mac}).Return(
		&secrets.ContentParams{
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, &provider.ModelBackendConfig{
			ControllerUUID: coretesting.ControllerTag.Id(),
			ModelUUID:      coretesting.ModelTag.Id(),
			ModelName:      "fred",
			BackendConfig: provider.BackendConfig{
				BackendType: "vault",
				Config:      map[string]any{"foo": "bar"},
			},
		}, 666, true, nil)

	s.crossModelRelationService.EXPECT().SaveRemoteSecretConsumer(gomock.Any(), uri, consumer, coresecrets.SecretConsumerMetadata{
		CurrentRevision: 666,
		Label:           "foo",
	}, appUUID, relUUID)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Refresh: true, Label: "foo"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "vault",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretContentCrossModelExistingConsumerMigrated(c *tc.C) {
	ctrl := s.setup(c)
	defer ctrl.Finish()

	anotherUUID := "deadbeef-0bad-0666-8000-4b1d0d06f66d"
	uri := coresecrets.NewURI().WithSource(anotherUUID)

	consumer := unittesting.GenNewName(c, "mariadb/0")
	appUUID := tc.Must(c, application.NewUUID)
	relUUID := relationtesting.GenRelationUUID(c)
	mac := apitesting.MustNewMacaroon("id")

	s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), consumer, uri, "").
		Return(uri, nil, nil)

	s.remoteClient.EXPECT().Close()

	s.applicationService.EXPECT().GetApplicationUUIDByName(gomock.Any(), "mariadb").Return(appUUID, nil)
	s.secretsConsumer.EXPECT().GetSecretConsumer(gomock.Any(), uri, consumer).Return(&coresecrets.SecretConsumerMetadata{
		CurrentRevision: 665,
		Migrated:        true,
	}, nil)

	s.remoteClient.EXPECT().GetSecretAccessScope(gomock.Any(), uri, appUUID, 0).Return(relUUID, nil)
	s.crossModelRelationService.EXPECT().GetMacaroonForRelation(gomock.Any(), relUUID).Return(mac, nil)

	// Note that even if Refresh is false in GetSecretContentArg,
	// GetRemoteSecretContentInfo is called with refresh=true
	// because consumerInfo.Migrated is true.
	s.remoteClient.EXPECT().GetRemoteSecretContentInfo(
		gomock.Any(), uri, 665, true, false, coretesting.ControllerTag.Id(),
		appUUID, 0, macaroon.Slice{mac}).Return(
		&secrets.ContentParams{
			ValueRef: &coresecrets.ValueRef{
				BackendID:  "backend-id",
				RevisionID: "rev-id",
			},
		}, &provider.ModelBackendConfig{
			ControllerUUID: coretesting.ControllerTag.Id(),
			ModelUUID:      coretesting.ModelTag.Id(),
			ModelName:      "fred",
			BackendConfig: provider.BackendConfig{
				BackendType: "vault",
				Config:      map[string]any{"foo": "bar"},
			},
		}, 666, true, nil)

	s.crossModelRelationService.EXPECT().SaveRemoteSecretConsumer(gomock.Any(), uri, consumer, coresecrets.SecretConsumerMetadata{
		CurrentRevision: 666,
		Migrated:        true,
	}, appUUID, relUUID)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
		Args: []params.GetSecretContentArg{
			{URI: uri.String(), Refresh: false},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, params.SecretContentResults{
		Results: []params.SecretContentResult{{
			Content: params.SecretContentParams{
				ValueRef: &params.SecretValueRef{
					BackendID:  "backend-id",
					RevisionID: "rev-id",
				},
			},
			BackendConfig: &params.SecretBackendConfigResult{
				ControllerUUID: coretesting.ControllerTag.Id(),
				ModelUUID:      coretesting.ModelTag.Id(),
				ModelName:      "fred",
				Draining:       true,
				Config: params.SecretBackendConfig{
					BackendType: "vault",
					Params:      map[string]any{"foo": "bar"},
				},
			},
		}},
	})
}

func (s *SecretsManagerSuite) TestGetSecretBackendConfigsNotFound(c *tc.C) {
	defer s.setup(c).Finish()

	// Arrange:
	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.secretService.EXPECT().GetReservedSecretIDs(gomock.Any(), gomock.Any()).Return(nil, nil)
	s.secretBackendService.EXPECT().BackendConfigInfo(gomock.Any(), gomock.Any()).
		Return(nil, fmt.Errorf("boom: %w", secretbackenderrors.NotFound))

	// Act:
	_, err := s.facade.GetSecretBackendConfigs(c.Context(), params.SecretBackendArgs{
		BackendIDs: []string{"backend-id"},
	})

	// Assert:
	pErr, ok := err.(*params.Error)
	c.Assert(ok, tc.IsTrue)
	c.Check(pErr.Code, tc.Equals, params.CodeSecretBackendNotFound)
}

func (s *SecretsManagerSuite) TestGetSecretBackendConfigsForDrainNotFound(c *tc.C) {
	defer s.setup(c).Finish()

	// Arrange:
	s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
	s.secretBackendService.EXPECT().DrainBackendConfigInfo(gomock.Any(), gomock.Any()).
		Return(nil, fmt.Errorf("boom: %w", secretbackenderrors.NotFound))

	// Act:
	_, err := s.facade.GetSecretBackendConfigs(c.Context(), params.SecretBackendArgs{
		ForDrain:   true,
		BackendIDs: []string{"backend-id"},
	})

	// Assert:
	pErr, ok := err.(*params.Error)
	c.Assert(ok, tc.IsTrue)
	c.Check(pErr.Code, tc.Equals, params.CodeSecretBackendNotFound)
}

// TestGetConsumerSecretsRevisionInfoErrorCodes covers the two sentinels
// GetSecretConsumerAndLatest documents.
func (s *SecretsManagerSuite) TestGetConsumerSecretsRevisionInfoErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
	}{
		{secreterrors.SecretNotFound, params.CodeSecretNotFound},
		{secreterrors.SecretConsumerNotFound, params.CodeSecretConsumerNotFound},
	} {
		c.Logf("sentinel %v", t.sentinel)
		func() {
			defer s.setup(c).Finish()

			// Arrange:
			uri := coresecrets.NewURI()
			s.secretsConsumer.EXPECT().GetSecretConsumerAndLatest(
				gomock.Any(), uri, unittesting.GenNewName(c, "mariadb/0"),
			).Return(nil, 0, fmt.Errorf("boom: %w", t.sentinel))

			// Act:
			results, err := s.facade.GetConsumerSecretsRevisionInfo(c.Context(), params.GetSecretConsumerInfoArgs{
				ConsumerTag: "unit-mariadb/0",
				URIs:        []string{uri.String()},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Assert(results.Results[0].Error, tc.NotNil)
			c.Check(results.Results[0].Error.Code, tc.Equals, t.code)
		}()
	}
}

// TestGetSecretContentInfoErrorCodes covers every sentinel reachable through
// getSecretContent: the consumer label/revision lookups and the revision read
// can fail with SecretNotFound, SecretRevisionNotFound or PermissionDenied,
// and the backend lookup with secretbackenderrors.NotFound.
func (s *SecretsManagerSuite) TestGetSecretContentInfoErrorCodes(c *tc.C) {
	unitName := unittesting.GenNewName(c, "mariadb/0")
	accessor := secret.SecretAccessor{Kind: secret.UnitAccessor, ID: "mariadb/0"}
	for _, t := range []struct {
		about  string
		expect func(*tc.C, *coresecrets.URI, error)
		err    error
		code   string
	}{{
		about: "secret not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unitName, uri, "").Return(nil, nil, err)
		},
		err:  secreterrors.SecretNotFound,
		code: params.CodeSecretNotFound,
	}, {
		about: "revision not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unitName, uri, "").Return(uri, nil, nil)
			s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unitName, false, false, nil).Return(668, nil)
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, accessor).Return(nil, nil, err)
		},
		err:  secreterrors.SecretRevisionNotFound,
		code: params.CodeSecretRevisionNotFound,
	}, {
		about: "read access denied",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unitName, uri, "").Return(uri, nil, nil)
			s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unitName, false, false, nil).Return(668, nil)
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, accessor).Return(nil, nil, err)
		},
		err:  secreterrors.PermissionDenied,
		code: params.CodeUnauthorized,
	}, {
		about: "backend not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().ProcessCharmSecretConsumerLabel(gomock.Any(), unitName, uri, "").Return(uri, nil, nil)
			s.secretsConsumer.EXPECT().GetConsumedRevision(gomock.Any(), uri, unitName, false, false, nil).Return(668, nil)
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 668, accessor).
				Return(nil, &coresecrets.ValueRef{BackendID: "backend-id", RevisionID: "rev-id"}, nil)
			s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token)
			s.secretBackendService.EXPECT().BackendConfigInfo(gomock.Any(), gomock.Any()).Return(nil, err)
		},
		err:  secretbackenderrors.NotFound,
		code: params.CodeSecretBackendNotFound,
	}} {
		c.Logf("%s", t.about)
		func() {
			defer s.setup(c).Finish()

			// Arrange:
			uri := coresecrets.NewURI()
			t.expect(c, uri, fmt.Errorf("boom: %w", t.err))

			// Act:
			results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetSecretContentArgs{
				Args: []params.GetSecretContentArg{{URI: uri.String()}},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Assert(results.Results[0].Error, tc.NotNil)
			c.Check(results.Results[0].Error.Code, tc.Equals, t.code)
		}()
	}
}

// TestGetSecretRevisionContentInfoErrorCodes covers the sentinels GetSecretValue
// can return plus the backend lookup for external revisions.
func (s *SecretsManagerSuite) TestGetSecretRevisionContentInfoErrorCodes(c *tc.C) {
	accessor := secret.SecretAccessor{Kind: secret.UnitAccessor, ID: "mariadb/0"}
	for _, t := range []struct {
		about  string
		expect func(*tc.C, *coresecrets.URI, error)
		err    error
		code   string
	}{{
		about: "secret not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, accessor).Return(nil, nil, err)
		},
		err:  secreterrors.SecretNotFound,
		code: params.CodeSecretNotFound,
	}, {
		about: "revision not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, accessor).Return(nil, nil, err)
		},
		err:  secreterrors.SecretRevisionNotFound,
		code: params.CodeSecretRevisionNotFound,
	}, {
		about: "read access denied",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, accessor).Return(nil, nil, err)
		},
		err:  secreterrors.PermissionDenied,
		code: params.CodeUnauthorized,
	}, {
		about: "backend not found",
		expect: func(c *tc.C, uri *coresecrets.URI, err error) {
			s.secretService.EXPECT().GetSecretValue(gomock.Any(), uri, 666, accessor).
				Return(nil, &coresecrets.ValueRef{BackendID: "backend-id", RevisionID: "rev-id"}, nil)
			s.secretBackendService.EXPECT().BackendConfigInfo(gomock.Any(), gomock.Any()).Return(nil, err)
		},
		err:  secretbackenderrors.NotFound,
		code: params.CodeSecretBackendNotFound,
	}} {
		c.Logf("%s", t.about)
		func() {
			defer s.setup(c).Finish()

			// Arrange: the leadership token is taken up front, before the
			// revisions are read.
			s.leadership.EXPECT().LeadershipCheck("mariadb", "mariadb/0").Return(s.token).AnyTimes()
			uri := coresecrets.NewURI()
			t.expect(c, uri, fmt.Errorf("boom: %w", t.err))

			// Act:
			results, err := s.facade.GetSecretRevisionContentInfo(c.Context(), params.SecretRevisionArg{
				URI:       uri.String(),
				Revisions: []int{666},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(results.Results, tc.HasLen, 1)
			c.Assert(results.Results[0].Error, tc.NotNil)
			c.Check(results.Results[0].Error.Code, tc.Equals, t.code)
		}()
	}
}

// TestSecretsRotatedErrorCodes covers the two sentinels the management access
// check in SecretRotated can return.
func (s *SecretsManagerSuite) TestSecretsRotatedErrorCodes(c *tc.C) {
	for _, t := range []struct {
		sentinel error
		code     string
	}{
		{secreterrors.SecretNotFound, params.CodeSecretNotFound},
		{secreterrors.PermissionDenied, params.CodeUnauthorized},
	} {
		c.Logf("sentinel %v", t.sentinel)
		func() {
			defer s.setup(c).Finish()

			// Arrange:
			uri := coresecrets.NewURI()
			s.secretTriggers.EXPECT().SecretRotated(gomock.Any(), uri, gomock.Any()).
				Return(fmt.Errorf("boom: %w", t.sentinel))

			// Act:
			result, err := s.facade.SecretsRotated(c.Context(), params.SecretRotatedArgs{
				Args: []params.SecretRotatedArg{{URI: uri.ID, OriginalRevision: 666}},
			})

			// Assert:
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(result.Results, tc.HasLen, 1)
			c.Assert(result.Results[0].Error, tc.NotNil)
			c.Check(result.Results[0].Error.Code, tc.Equals, t.code)
		}()
	}
}

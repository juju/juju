// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package crossmodelsecrets_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery/checkers"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"gopkg.in/macaroon.v2"

	"github.com/juju/juju/apiserver/facades/controller/crossmodelsecrets"
	"github.com/juju/juju/core/application"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/offer"
	"github.com/juju/juju/core/relation"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/core/unit"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/crossmodelrelation"
	domainsecret "github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	secretbackendservice "github.com/juju/juju/domain/secretbackend/service"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/secrets/provider"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

type CrossModelSecretsSuite struct {
	coretesting.BaseSuite

	bakery *mockBakery

	modelUUID model.UUID

	authContext   *MockCrossModelAuthContext
	authenticator *MockMacaroonAuthenticator

	secretBackendService      *MockSecretBackendService
	secretBackendModels       []model.UUID
	crossModelRelationService *MockCrossModelRelationService

	facade *crossmodelsecrets.CrossModelSecretsAPI
}

func TestCrossModelSecretsSuite(t *testing.T) {
	tc.Run(t, &CrossModelSecretsSuite{})
}

type testLocator struct {
	PublicKey bakery.PublicKey
}

func (b testLocator) ThirdPartyInfo(ctx context.Context, loc string) (bakery.ThirdPartyInfo, error) {
	if loc != "http://thirdparty" {
		return bakery.ThirdPartyInfo{}, errors.NotFoundf("location %v", loc)
	}
	return bakery.ThirdPartyInfo{
		PublicKey: b.PublicKey,
		Version:   bakery.LatestVersion,
	}, nil
}

type mockBakery struct {
	*bakery.Bakery
}

func (m *mockBakery) NewMacaroon(ctx context.Context, version bakery.Version, caveats []checkers.Caveat, ops ...bakery.Op) (*bakery.Macaroon, error) {
	return m.Bakery.Oven.NewMacaroon(ctx, version, caveats, ops...)
}

func (s *CrossModelSecretsSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)

	key, err := bakery.GenerateKey()
	c.Assert(err, tc.ErrorIsNil)
	locator := testLocator{key.Public}
	s.bakery = &mockBakery{Bakery: bakery.New(bakery.BakeryParams{
		Locator: locator,
		Key:     bakery.MustGenerateKey(),
	})}
}

func (s *CrossModelSecretsSuite) setup(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.modelUUID = tc.Must0(c, model.NewUUID)

	s.authenticator = NewMockMacaroonAuthenticator(ctrl)
	s.authContext = NewMockCrossModelAuthContext(ctrl)
	s.authContext.EXPECT().Authenticator().Return(s.authenticator).AnyTimes()

	s.secretBackendService = NewMockSecretBackendService(ctrl)
	s.secretBackendModels = nil
	s.crossModelRelationService = NewMockCrossModelRelationService(ctrl)

	secretBackendServiceGetter := func(_ context.Context, modelUUID model.UUID) (crossmodelsecrets.SecretBackendService, error) {
		s.secretBackendModels = append(s.secretBackendModels, modelUUID)
		return s.secretBackendService, nil
	}
	crossModelServiceGetter := func(_ context.Context, modelUUID model.UUID) (crossmodelsecrets.CrossModelRelationService, error) {
		return s.crossModelRelationService, nil
	}

	var err error
	s.facade, err = crossmodelsecrets.NewCrossModelSecretsAPI(
		coretesting.ControllerTag.Id(),
		s.modelUUID,
		s.authContext,
		secretBackendServiceGetter,
		crossModelServiceGetter,
		loggertesting.WrapCheckLog(c),
	)
	c.Assert(err, tc.ErrorIsNil)

	s.AddCleanup(func(_ *tc.C) {
		s.authenticator = nil
		s.authContext = nil
		s.secretBackendService = nil
		s.secretBackendModels = nil
		s.crossModelRelationService = nil
	})

	return ctrl
}

func (s *CrossModelSecretsSuite) TestGetSecretContentInfo(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())

	appUUID := tc.Must(c, application.NewUUID)
	appUUID2 := tc.Must(c, application.NewUUID)

	offerUUID := tc.Must(c, offer.NewUUID)
	offerUUID2 := tc.Must(c, offer.NewUUID)
	relUUID := tc.Must(c, relation.NewUUID)
	relUUID2 := tc.Must(c, relation.NewUUID)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		[]crossmodelrelation.RemoteConsumerSecretGrant{{
			ApplicationName: "mediawiki",
			RelationUUID:    relUUID,
			OfferUUID:       offerUUID,
		}}, nil)
	s.crossModelRelationService.EXPECT().ProcessRemoteConsumerGetSecret(gomock.Any(), uri, unit.Name("mediawiki/666"), new(667), false, true).Return(
		nil,
		&coresecrets.ValueRef{
			BackendID:  "backend-id",
			RevisionID: "rev-id",
		}, 668, nil,
	)
	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID2).Return(
		[]crossmodelrelation.RemoteConsumerSecretGrant{{
			ApplicationName: "wordpress",
			RelationUUID:    relUUID2,
			OfferUUID:       offerUUID2,
		}}, nil)
	s.crossModelRelationService.EXPECT().ProcessRemoteConsumerGetSecret(gomock.Any(), uri, unit.Name("wordpress/666"), nil, false, true).Return(
		nil, nil, 0, secreterrors.PermissionDenied,
	)

	mac, err := s.bakery.NewMacaroon(
		c.Context(),
		bakery.LatestVersion,
		[]checkers.Caveat{
			checkers.DeclaredCaveat("username", "mary"),
			checkers.DeclaredCaveat("offer-uuid", offerUUID.String()),
			checkers.DeclaredCaveat("source-model-uuid", uri.SourceUUID),
			checkers.DeclaredCaveat("relation-key", "mediawkik:server mysql:database"),
		}, bakery.Op{Entity: "consume", Action: "mysql-uuid"})
	c.Assert(err, tc.ErrorIsNil)
	mac2, err := s.bakery.NewMacaroon(
		c.Context(),
		bakery.LatestVersion,
		[]checkers.Caveat{
			checkers.DeclaredCaveat("username", "mary"),
			checkers.DeclaredCaveat("offer-uuid", offerUUID2.String()),
			checkers.DeclaredCaveat("source-model-uuid", uri.SourceUUID),
			checkers.DeclaredCaveat("relation-key", "wordpress:server mysql:database"),
		}, bakery.Op{Entity: "consume", Action: "mysql-uuid"})
	c.Assert(err, tc.ErrorIsNil)

	relKey := tc.Must1(c, relation.NewKeyFromString, "mediawkik:server mysql:database")
	relTag := names.NewRelationTag(relKey.String())
	relKey2 := tc.Must1(c, relation.NewKeyFromString, "wordpress:server mysql:database")
	relTag2 := names.NewRelationTag(relKey2.String())
	s.crossModelRelationService.EXPECT().IsCrossModelRelationValidForApplication(gomock.Any(), relKey, "mediawiki").Return(true, nil)
	s.crossModelRelationService.EXPECT().IsCrossModelRelationValidForApplication(gomock.Any(), relKey2, "wordpress").Return(true, nil)
	s.authenticator.EXPECT().CheckRelationMacaroons(
		gomock.Any(), s.modelUUID.String(), offerUUID.String(), relTag, macaroon.Slice{mac.M()}, bakery.LatestVersion)
	s.authenticator.EXPECT().CheckRelationMacaroons(
		gomock.Any(), s.modelUUID.String(), offerUUID2.String(), relTag2, macaroon.Slice{mac2.M()}, bakery.LatestVersion)

	s.secretBackendService.EXPECT().GetBackendConfig(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, params secretbackendservice.BackendConfigParams) (*provider.ModelBackendConfigInfo, error) {
			c.Assert(params, tc.DeepEquals, secretbackendservice.BackendConfigParams{
				Accessor: domainsecret.SecretAccessor{
					Kind: domainsecret.UnitAccessor,
					ID:   "mediawiki/666",
				},
				BackendIDs:     []string{"backend-id"},
				SameController: false,
			})
			return &provider.ModelBackendConfigInfo{
				ActiveID: "active-id",
				Configs: map[string]provider.ModelBackendConfig{
					"backend-id": {
						ControllerUUID: coretesting.ControllerTag.Id(),
						ModelUUID:      uri.SourceUUID,
						ModelName:      "fred",
						BackendConfig: provider.BackendConfig{
							BackendType: "vault",
							Config:      map[string]any{"foo": "bar"},
						},
					},
				},
			}, nil
		})

	args := params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     appUUID.String(),
			UnitId:               666,
			BakeryVersion:        3,
			Macaroons:            macaroon.Slice{mac.M()},
			URI:                  uri.String(),
			Revision:             new(667),
			Refresh:              true,
		}, {
			URI: coresecrets.NewURI().String(),
		}, {
			URI: uri.String(),
		}, {
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     appUUID2.String(),
			UnitId:               666,
			BakeryVersion:        3,
			Macaroons:            macaroon.Slice{mac2.M()},
			URI:                  uri.String(),
			Refresh:              true,
		}},
	}
	results, err := s.facade.GetSecretContentInfo(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)
	// Backend config is restricted using the grants of the model which
	// holds the secret.
	c.Check(s.secretBackendModels, tc.DeepEquals, []model.UUID{model.UUID(uri.SourceUUID)})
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
			LatestRevision: new(668),
		}, {
			Error: &params.Error{
				Code:    "not valid",
				Message: "secret URI with empty source UUID not valid",
			},
		}, {
			Error: &params.Error{
				Code:    "not valid",
				Message: "empty secret revision not valid",
			},
		}, {
			Error: &params.Error{
				Code:    "unauthorized access",
				Message: "permission denied",
			},
		}},
	})
}

// TestGetSecretAccessScope checks that the access scope reported for a
// remote consumer of a secret is the relation scoping the grant of the
// secret to the consuming application, resolved for the first grant of
// the deterministic grants ordering.
func (s *CrossModelSecretsSuite) TestGetSecretAccessScope(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	appUUID := tc.Must(c, application.NewUUID)
	relUUID1 := tc.Must(c, relation.NewUUID)
	relUUID2 := tc.Must(c, relation.NewUUID)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		[]crossmodelrelation.RemoteConsumerSecretGrant{
			{
				ApplicationName: "remote-aaa",
				RelationUUID:    relUUID1,
				OfferUUID:       tc.Must(c, offer.NewUUID),
			}, {
				ApplicationName: "remote-zzz",
				RelationUUID:    relUUID2,
				OfferUUID:       tc.Must(c, offer.NewUUID),
			},
		}, nil)

	results, err := s.facade.GetSecretAccessScope(c.Context(), params.GetRemoteSecretAccessArgs{
		Args: []params.GetRemoteSecretAccessArg{{
			ApplicationToken: appUUID.String(),
			UnitId:           666,
			URI:              uri.String(),
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.DeepEquals, params.StringResults{
		Results: []params.StringResult{{Result: relUUID1.String()}},
	})
	c.Check(results.Results[0].Result, tc.Not(tc.Equals), relUUID2.String())
}

// TestGetSecretAccessScopeErrors checks the error codes returned for a
// remote secret access scope lookup: a missing secret reports the secret,
// a consuming application holding no grant of the secret reports the
// missing access scope.
func (s *CrossModelSecretsSuite) TestGetSecretAccessScopeErrors(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	appUUID := tc.Must(c, application.NewUUID)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		nil, secreterrors.SecretNotFound)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		nil, secreterrors.SecretAccessScopeNotFound)

	results, err := s.facade.GetSecretAccessScope(c.Context(), params.GetRemoteSecretAccessArgs{
		Args: []params.GetRemoteSecretAccessArg{{
			ApplicationToken: appUUID.String(),
			UnitId:           666,
			URI:              uri.String(),
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error.Code, tc.Equals, params.CodeNotFound)
	c.Check(results.Results[0].Error.Message, tc.Equals, fmt.Sprintf("secret %q not found", uri.String()))

	results, err = s.facade.GetSecretAccessScope(c.Context(), params.GetRemoteSecretAccessArgs{
		Args: []params.GetRemoteSecretAccessArg{{
			ApplicationToken: appUUID.String(),
			UnitId:           666,
			URI:              uri.String(),
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error.Code, tc.Equals, params.CodeNotFound)
	c.Check(results.Results[0].Error.Message, tc.Equals, "secret access scope not found")
}

// TestGetSecretContentInfoMultipleOfferConnections checks that the
// consuming application of a secret granted over several offer connections
// of the same consuming application is resolved for the connection the
// macaroons identify, not for an arbitrary one: the consuming application
// token is shared by every connection of the application, so the unit the
// content is tracked for, and the relation the macaroons are checked
// against, are those of the connection identified by the macaroons.
func (s *CrossModelSecretsSuite) TestGetSecretContentInfoMultipleOfferConnections(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	consumeAppUUID := tc.Must(c, application.NewUUID)

	relUUID1 := tc.Must(c, relation.NewUUID)
	relUUID2 := tc.Must(c, relation.NewUUID)
	offerUUID1 := tc.Must(c, offer.NewUUID)
	offerUUID2 := tc.Must(c, offer.NewUUID)

	// The secret is granted over both connections of the consuming
	// application, in synthetic application name order.
	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, consumeAppUUID).Return(
		[]crossmodelrelation.RemoteConsumerSecretGrant{
			{
				ApplicationName: "mediawiki",
				RelationUUID:    relUUID1,
				OfferUUID:       offerUUID1,
			}, {
				ApplicationName: "wordpress",
				RelationUUID:    relUUID2,
				OfferUUID:       offerUUID2,
			},
		}, nil).AnyTimes()

	// The macaroons identify the second connection.
	mac, err := s.bakery.NewMacaroon(
		c.Context(),
		bakery.LatestVersion,
		[]checkers.Caveat{
			checkers.DeclaredCaveat("username", "mary"),
			checkers.DeclaredCaveat("offer-uuid", offerUUID2.String()),
			checkers.DeclaredCaveat("source-model-uuid", uri.SourceUUID),
			checkers.DeclaredCaveat("relation-key", "wordpress:server mysql:database"),
		}, bakery.Op{Entity: "consume", Action: "mysql-uuid"})
	c.Assert(err, tc.ErrorIsNil)

	relKey2 := tc.Must1(c, relation.NewKeyFromString, "wordpress:server mysql:database")
	relTag2 := names.NewRelationTag(relKey2.String())
	s.crossModelRelationService.EXPECT().IsCrossModelRelationValidForApplication(gomock.Any(), relKey2, "wordpress").Return(true, nil)
	s.authenticator.EXPECT().CheckRelationMacaroons(
		gomock.Any(), s.modelUUID.String(), offerUUID2.String(), relTag2, macaroon.Slice{mac.M()}, bakery.LatestVersion)

	// The content must be processed for the synthetic unit of the
	// connection identified by the macaroons, not the first connection.
	s.crossModelRelationService.EXPECT().ProcessRemoteConsumerGetSecret(
		gomock.Any(), uri, unit.Name("wordpress/666"), nil, false, true).Return(
		nil, nil, 0, secreterrors.SecretNotFound)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     consumeAppUUID.String(),
			UnitId:               666,
			BakeryVersion:        3,
			Macaroons:            macaroon.Slice{mac.M()},
			URI:                  uri.String(),
			Refresh:              true,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error.Code, tc.Equals, params.CodeNotFound)
	c.Check(results.Results[0].Error.Message, tc.Equals, fmt.Sprintf("secret %q not found", uri))
}

// TestGetSecretContentInfoMacaroonOfferNotInGrants checks the resolution
// of the consuming application when the macaroons identify an offer the
// secret was not granted over: the grant of the first connection of the
// deterministic ordering is used, so a unit holding a valid relation key
// for that connection is served, while one holding a relation key of an
// unrelated relation is denied.
func (s *CrossModelSecretsSuite) TestGetSecretContentInfoMacaroonOfferNotInGrants(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	consumeAppUUID := tc.Must(c, application.NewUUID)

	relUUID1 := tc.Must(c, relation.NewUUID)
	relUUID2 := tc.Must(c, relation.NewUUID)
	offerUUID1 := tc.Must(c, offer.NewUUID)
	offerUUID2 := tc.Must(c, offer.NewUUID)
	offerUUID3 := tc.Must(c, offer.NewUUID)
	offerUUID4 := tc.Must(c, offer.NewUUID)

	// The secret is granted over both connections of the consuming
	// application, in synthetic application name order.
	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, consumeAppUUID).Return(
		[]crossmodelrelation.RemoteConsumerSecretGrant{
			{
				ApplicationName: "mediawiki",
				RelationUUID:    relUUID1,
				OfferUUID:       offerUUID1,
			}, {
				ApplicationName: "wordpress",
				RelationUUID:    relUUID2,
				OfferUUID:       offerUUID2,
			},
		}, nil).AnyTimes()

	// Both macaroons identify offers the secret was not granted over.
	mac, err := s.bakery.NewMacaroon(
		c.Context(),
		bakery.LatestVersion,
		[]checkers.Caveat{
			checkers.DeclaredCaveat("username", "mary"),
			checkers.DeclaredCaveat("offer-uuid", offerUUID3.String()),
			checkers.DeclaredCaveat("source-model-uuid", uri.SourceUUID),
			checkers.DeclaredCaveat("relation-key", "mediawiki:server mysql:database"),
		}, bakery.Op{Entity: "consume", Action: "mysql-uuid"})
	c.Assert(err, tc.ErrorIsNil)
	mac2, err := s.bakery.NewMacaroon(
		c.Context(),
		bakery.LatestVersion,
		[]checkers.Caveat{
			checkers.DeclaredCaveat("username", "mary"),
			checkers.DeclaredCaveat("offer-uuid", offerUUID4.String()),
			checkers.DeclaredCaveat("source-model-uuid", uri.SourceUUID),
			checkers.DeclaredCaveat("relation-key", "unrelated:server mysql:database"),
		}, bakery.Op{Entity: "consume", Action: "mysql-uuid"})
	c.Assert(err, tc.ErrorIsNil)

	// The relation key of the first macaroon is valid for the application
	// of the first grant, so the content is processed for its unit.
	relKey := tc.Must1(c, relation.NewKeyFromString, "mediawiki:server mysql:database")
	relTag := names.NewRelationTag(relKey.String())
	s.crossModelRelationService.EXPECT().IsCrossModelRelationValidForApplication(gomock.Any(), relKey, "mediawiki").Return(true, nil)
	s.authenticator.EXPECT().CheckRelationMacaroons(
		gomock.Any(), s.modelUUID.String(), offerUUID3.String(), relTag, macaroon.Slice{mac.M()}, bakery.LatestVersion)
	s.crossModelRelationService.EXPECT().ProcessRemoteConsumerGetSecret(
		gomock.Any(), uri, unit.Name("mediawiki/666"), nil, false, true).Return(
		nil, nil, 0, secreterrors.SecretNotFound)

	// The relation key of the second macaroon is not valid for the
	// application of the first grant, so the request is denied.
	relKey2 := tc.Must1(c, relation.NewKeyFromString, "unrelated:server mysql:database")
	s.crossModelRelationService.EXPECT().IsCrossModelRelationValidForApplication(gomock.Any(), relKey2, "mediawiki").Return(false, nil)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     consumeAppUUID.String(),
			UnitId:               666,
			BakeryVersion:        3,
			Macaroons:            macaroon.Slice{mac.M()},
			URI:                  uri.String(),
			Refresh:              true,
		}, {
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     consumeAppUUID.String(),
			UnitId:               666,
			BakeryVersion:        3,
			Macaroons:            macaroon.Slice{mac2.M()},
			URI:                  uri.String(),
			Refresh:              true,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error.Code, tc.Equals, params.CodeNotFound)
	c.Check(results.Results[0].Error.Message, tc.Equals, fmt.Sprintf("secret %q not found", uri))
	c.Check(results.Results[1].Error, tc.DeepEquals, &params.Error{
		Code:    params.CodeUnauthorized,
		Message: "permission denied",
	})
}

// TestGetSecretContentInfoInvalidApplicationToken checks the error
// surfaced for an invalid application token: the token is validated by
// the cross model relation service, and the service error is reported
// as is.
func (s *CrossModelSecretsSuite) TestGetSecretContentInfoInvalidApplicationToken(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, application.UUID("invalid")).Return(
		nil, applicationerrors.ApplicationUUIDNotValid)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			ApplicationToken: "invalid",
			UnitId:           666,
			URI:              uri.String(),
			Refresh:          true,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
		Message: "application UUID not valid",
	})
}

// TestGetSecretContentInfoNoGrant checks that a consuming application
// holding no grant of the secret cannot read it.
func (s *CrossModelSecretsSuite) TestGetSecretContentInfoNoGrant(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	appUUID := tc.Must(c, application.NewUUID)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		nil, secreterrors.SecretAccessScopeNotFound)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			SourceControllerUUID: "deadbeef-1bad-500d-9000-4b1d0d06f666",
			ApplicationToken:     appUUID.String(),
			UnitId:               666,
			BakeryVersion:        3,
			URI:                  uri.String(),
			Refresh:              true,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error, tc.DeepEquals, &params.Error{
		Code:    params.CodeUnauthorized,
		Message: "permission denied",
	})
}

// TestGetSecretContentInfoSecretNotFound checks that requesting the
// content of a secret that does not exist reports the missing secret
// with a not found error code.
func (s *CrossModelSecretsSuite) TestGetSecretContentInfoSecretNotFound(c *tc.C) {
	defer s.setup(c).Finish()

	uri := coresecrets.NewURI().WithSource(coretesting.ModelTag.Id())
	appUUID := tc.Must(c, application.NewUUID)

	s.crossModelRelationService.EXPECT().GetRemoteConsumerSecretGrants(gomock.Any(), uri, appUUID).Return(
		nil, secreterrors.SecretNotFound)

	results, err := s.facade.GetSecretContentInfo(c.Context(), params.GetRemoteSecretContentArgs{
		Args: []params.GetRemoteSecretContentArg{{
			ApplicationToken: appUUID.String(),
			UnitId:           666,
			URI:              uri.String(),
			Refresh:          true,
		}},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results.Results[0].Error.Code, tc.Equals, params.CodeNotFound)
	c.Check(results.Results[0].Error.Message, tc.Equals, fmt.Sprintf("secret %q not found", uri))
}

// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/collections/set"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	coremodel "github.com/juju/juju/core/model"
	coreoffer "github.com/juju/juju/core/offer"
	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/crossmodelrelation"
	crossmodelrelationerrors "github.com/juju/juju/domain/crossmodelrelation/errors"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/life"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	internaluuid "github.com/juju/juju/internal/uuid"
)

type modelRemoteApplicationSuite struct {
	baseSuite
}

func TestModelRemoteApplicationSuite(t *testing.T) {
	tc.Run(t, &modelRemoteApplicationSuite{})
}

func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationAndCharm(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteOfferer(c, applicationUUID)
	s.assertApplicationRemoteOffererStatus(c, applicationUUID)
	s.assertApplication(c, applicationUUID)
	s.assertCharmMetadata(c, applicationUUID, charmUUID, charm)
}

func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationEndpointBindings(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	// This should contain three endpoints:
	// - cache (requirer)
	// - db (provider)
	// - juju-info (provider, automatically added)

	endpoints := s.fetchApplicationEndpoints(c, applicationUUID)
	c.Assert(endpoints, tc.HasLen, 3)

	c.Check(endpoints[0].charmRelationName, tc.Equals, "cache")
	c.Check(endpoints[1].charmRelationName, tc.Equals, "db")
	c.Check(endpoints[2].charmRelationName, tc.Equals, "juju-info")
}

func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationAndCharmWithNoRelations(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteOfferer(c, applicationUUID)
	s.assertApplication(c, applicationUUID)
	s.assertCharmMetadata(c, applicationUUID, charmUUID, charm)

	// This should contain one endpoint:
	// - juju-info (provider, automatically added)

	endpoints := s.fetchApplicationEndpoints(c, applicationUUID)
	c.Assert(endpoints, tc.HasLen, 1)

	c.Check(endpoints[0].charmRelationName, tc.Equals, "juju-info")
}

func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationAndCharmTwice(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteOfferer(c, applicationUUID)
	s.assertApplication(c, applicationUUID)
	s.assertCharmMetadata(c, applicationUUID, charmUUID, charm)

	err = s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationAlreadyExists)
}

func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationAndCharmTwiceSameOfferUUIDDifferentName(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             offerUUID,
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteOfferer(c, applicationUUID)
	s.assertApplication(c, applicationUUID)
	s.assertCharmMetadata(c, applicationUUID, charmUUID, charm)

	err = s.state.AddRemoteApplicationOfferer(c.Context(), "bar", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             offerUUID,
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.OfferAlreadyConsumed)
}

// TestAddRemoteApplicationOffererInsertsApplicationAndCharmTwiceSameOfferUUIDSameName
// tests the scenario where a client attempts to consume an offer which has
// already been consumed.
func (s *modelRemoteApplicationSuite) TestAddRemoteApplicationOffererInsertsApplicationAndCharmTwiceSameOfferUUIDSameName(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             offerUUID,
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteOfferer(c, applicationUUID)
	s.assertApplication(c, applicationUUID)
	s.assertCharmMetadata(c, applicationUUID, charmUUID, charm)

	err = s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             offerUUID,
		Charm:                 charm,
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.OfferAlreadyConsumed)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationOfferers(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	offererModelUUID := tc.Must(c, internaluuid.NewUUID).String()

	mac := newMacaroon(c, "encoded macaroon")
	macBytes := tc.Must(c, mac.MarshalJSON)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             offerUUID,
		Charm:                 charm,
		OffererModelUUID:      offererModelUUID,
		OfferURL:              "controller:qualifier/model.offername",
		EncodedMacaroon:       macBytes,
	})
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetRemoteApplicationOfferers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.DeepEquals, []crossmodelrelation.RemoteApplicationOfferer{{
		ApplicationUUID:  applicationUUID,
		ApplicationName:  "foo",
		Life:             life.Alive,
		OfferUUID:        offerUUID,
		OfferURL:         "controller:qualifier/model.offername",
		OffererModelUUID: offererModelUUID,
		Macaroon:         mac,
	}})
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationOfferersOrderedByName(c *tc.C) {
	mac := newMacaroon(c, "encoded macaroon")
	macBytes := tc.Must(c, mac.MarshalJSON)

	addOfferer := func(applicationName, charmReferenceName string) {
		ch := charm.Charm{
			ReferenceName: charmReferenceName,
			Source:        charm.CMRSource,
			Metadata: charm.Metadata{
				Name:        applicationName,
				Description: "remote offerer application",
				Provides: map[string]charm.Relation{
					"db": {
						Name:      "db",
						Role:      charm.RoleProvider,
						Interface: "db",
						Limit:     1,
						Scope:     charm.ScopeGlobal,
					},
				},
			},
		}
		err := s.state.AddRemoteApplicationOfferer(c.Context(), applicationName, crossmodelrelation.AddRemoteApplicationOffererArgs{
			ApplicationUUID:       tc.Must(c, internaluuid.NewUUID).String(),
			CharmUUID:             tc.Must(c, internaluuid.NewUUID).String(),
			RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
			OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
			Charm:                 ch,
			OffererModelUUID:      tc.Must(c, internaluuid.NewUUID).String(),
			OfferURL:              "controller:qualifier/model." + applicationName,
			EncodedMacaroon:       macBytes,
		})
		c.Assert(err, tc.ErrorIsNil)
	}
	// Insert in reverse name order.
	addOfferer("zed-app", "zed-charm")
	addOfferer("alpha-app", "alpha-charm")

	results, err := s.state.GetRemoteApplicationOfferers(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// Offerers are returned ordered by application name, regardless of
	// insertion order.
	c.Assert(results, tc.HasLen, 2)
	c.Check(results[0].ApplicationName, tc.Equals, "alpha-app")
	c.Check(results[1].ApplicationName, tc.Equals, "zed-app")
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationOfferersEmpty(c *tc.C) {
	// Initially there are no remote application offerers.
	results, err := s.state.GetRemoteApplicationOfferers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationOffererByApplicationName(c *tc.C) {
	applicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	offererModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	mac := newMacaroon(c, "encoded macaroon")
	macBytes := tc.Must(c, mac.MarshalJSON)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: remoteApplicationUUID,
		OfferUUID:             offerUUID,
		Charm:                 charm,
		OffererModelUUID:      offererModelUUID,
		OfferURL:              "controller:qualifier/model.offername",
		EncodedMacaroon:       macBytes,
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := s.state.GetRemoteApplicationOffererByApplicationName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.Equals, remoteApplicationUUID)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationOffererByApplicationNameNotFound(c *tc.C) {
	// Initially there are no remote application offerers.
	result, err := s.state.GetRemoteApplicationOffererByApplicationName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RemoteApplicationNotFound)
	c.Check(result, tc.Equals, "")
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelation(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	charmRelationUUID := s.createCharmRelation(c, offerCharmUUID, "offer-endpoint")
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)
	s.addApplicationEndpoint(c, offerApplicationUUID, charmRelationUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		OfferEndpointName:           "offer-endpoint",
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteConsumer(c, consumerApplicationUUID)
	s.assertApplication(c, synthApplicationUUID)
	s.assertCharmMetadata(c, synthApplicationUUID, charmUUID, charm)

	endpoints := s.fetchApplicationEndpoints(c, synthApplicationUUID)
	if c.Check(endpoints, tc.HasLen, 2) {
		c.Check(endpoints[0].charmRelationName, tc.Equals, "db")
		c.Check(endpoints[1].charmRelationName, tc.Equals, "juju-info")
	}

	// Check that the synthetic relation has been created with the expected
	// UUID and ID 0 (the first relation created in the model).
	s.assertRelation(c, relationUUID, 0)
	s.assertRelationSuspended(c, relationUUID, false, "")

	s.assertRelationEndpoints(c, relationUUID, offerApplicationUUID.String(), synthApplicationUUID)

	s.assertRelationStatusJoining(c, relationUUID)
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelationApplicationNotFound(c *tc.C) {
	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"seven": {
					Name:      "seven",
					Role:      charm.RoleProvider,
					Interface: "seven",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		ConsumerApplicationEndpoint: "db",
		Charm:                       charm,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelationTwice(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	s.assertApplicationRemoteConsumer(c, consumerApplicationUUID)
	s.assertApplication(c, synthApplicationUUID)
	s.assertCharmMetadata(c, synthApplicationUUID, charmUUID, charm)

	err = s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RemoteRelationAlreadyRegistered)
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelationMultiple(c *tc.C) {
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	charmUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	relationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	synthApplicationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm1 := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	charm2 := charm.Charm{
		ReferenceName: "baz",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "bar",
			Description: "remote consumer application 2",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID0,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID0,
		CharmUUID:                   charmUUID0,
		Charm:                       charm1,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Should succeed since different applications can consume same offer
	err = s.state.AddConsumedRelation(c.Context(), "bar", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID1,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID1,
		CharmUUID:                   charmUUID1,
		Charm:                       charm2,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelationDyingApplication(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	charmRelationUUID := s.createCharmRelation(c, offerCharmUUID, "offer-endpoint")
	// Create an application in the database.
	s.createDyingApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)
	s.addApplicationEndpoint(c, offerApplicationUUID, charmRelationUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive)

	// No synthetic application should have been created.
	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*) FROM application WHERE uuid = ?
`, synthApplicationUUID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// TestAddConsumedRelationTwiceDyingApplication checks that a relation which
// is already registered can be registered again once the offer application
// is dying. The consuming model relies on this to remove the relation.
func (s *modelRemoteApplicationSuite) TestAddConsumedRelationTwiceDyingApplication(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	args := crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", args)
	c.Assert(err, tc.ErrorIsNil)

	s.query(c, `UPDATE application SET life_id = ? WHERE uuid = ?`, int(life.Dying), offerApplicationUUID)

	err = s.state.AddConsumedRelation(c.Context(), "foo", args)
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RemoteRelationAlreadyRegistered)
}

func (s *modelRemoteApplicationSuite) TestAddConsumedRelationDeadApplication(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	charmRelationUUID := s.createCharmRelation(c, offerCharmUUID, "offer-endpoint")
	// Create an application in the database.
	s.createDeadApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)
	s.addApplicationEndpoint(c, offerApplicationUUID, charmRelationUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive)
}

func (s *modelRemoteApplicationSuite) TestGetApplicationUUIDByOfferUUID(c *tc.C) {
	// Create application, charm and offer first
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	// Retrieve application UUID by offer UUID - should return the correct UUID
	gotName, gotUUID, err := s.state.GetApplicationNameAndUUIDByOfferUUID(c.Context(), offerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotName, tc.Equals, applicationUUID.String())
	c.Check(gotUUID, tc.Equals, applicationUUID.String())
}

func (s *modelRemoteApplicationSuite) TestGetApplicationUUIDByOfferUUIDNotExists(c *tc.C) {
	// Test with non-existing offer UUID - should return application not found (no linked application)
	nonExistentUUID := tc.Must(c, internaluuid.NewUUID).String()
	_, _, err := s.state.GetApplicationNameAndUUIDByOfferUUID(c.Context(), nonExistentUUID)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenNoOfferConnection(c *tc.C) {
	// Create application, charm and offer first
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	remRelationUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	// Retrieve application UUID by offer UUID - should return the correct UUID
	_, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), offerUUID, remRelationUUID)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenWithApplicationUUIDNotFound(c *tc.C) {
	// Create application, charm and offer first
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	remRelationUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	// Retrieve application UUID by offer UUID - should return the correct UUID
	_, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), applicationUUID.String(), remRelationUUID)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *baseSuite) setupRemoteApplicationConsumer(c *tc.C) (offerUUID, relationUUID, appUUID, synthAppUUID, consumeAppUUID string) {
	var (
		synthApplicationUUID    = tc.Must(c, coreapplication.NewUUID)
		realApplicationUUID     = tc.Must(c, coreapplication.NewUUID)
		synthCharmUUID          = tc.Must(c, internaluuid.NewUUID).String()
		realCharmUUID           = tc.Must(c, internaluuid.NewUUID).String()
		offUUID                 = tc.Must(c, internaluuid.NewUUID).String()
		consumerApplicationUUID = tc.Must(c, coreapplication.NewUUID).String()
	)

	s.createOffer(c, offUUID)
	s.createCharm(c, synthCharmUUID)
	s.createCharm(c, realCharmUUID)
	s.createApplication(c, synthApplicationUUID, synthCharmUUID, offUUID)
	s.query(c, `UPDATE application SET name = ? WHERE uuid = ?`,
		coreapplication.RemoteApplicationNameFromUUID(synthApplicationUUID), synthApplicationUUID)
	s.createApplication(c, realApplicationUUID, realCharmUUID, "")
	relUUID := s.addRelation(c).String()

	s.query(c, `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
VALUES (?, ?, ?, 'bob')`, synthApplicationUUID, offUUID, relUUID)

	s.query(c, `
INSERT INTO application_remote_consumer (
    offer_connection_uuid,
    offerer_application_uuid,
    consumer_application_uuid,
    consumer_model_uuid,
    life_id)
VALUES (?, ?, ?, ?, 0)`,
		synthApplicationUUID,
		realApplicationUUID,
		consumerApplicationUUID,
		tc.Must(c, coremodel.NewUUID),
	)

	return offUUID, relUUID, realApplicationUUID.String(), synthApplicationUUID.String(), consumerApplicationUUID
}

func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenWithOfferConnection(c *tc.C) {
	offerUUID, relUUID, _, synthApplicationUUID, _ := s.setupRemoteApplicationConsumer(c)

	// Retrieve application UUID by offer UUID and remote relation UUID - should return the correct UUID
	uuid, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), offerUUID, relUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, synthApplicationUUID)
}

func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenWithApplication(c *tc.C) {
	_, relUUID, _, synthApplicationUUID, consumeAppUUID := s.setupRemoteApplicationConsumer(c)
	// A legacy consumer only identifies the consuming application, so the
	// synthetic application is resolved by the relation UUID.
	uuid, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), consumeAppUUID, relUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, synthApplicationUUID)
}

// TestGetSyntheticApplicationUUIDByRemoteTokenMultipleOfferConnections
// checks that the synthetic application is resolved by the relation when a
// consuming application holds several offer connections, as migrated from
// a 3.6 consumer proxy relating to several offered applications. The
// consuming application token is shared by every connection, so it cannot
// identify the synthetic application on its own.
func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenMultipleOfferConnections(c *tc.C) {
	_, relUUID1, offererAppUUID, synthApplicationUUID1, consumeAppUUID := s.setupRemoteApplicationConsumer(c)

	// Add a second offer connection of the same consuming application, with
	// its own offer, synthetic application and relation.
	offerUUID2 := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID2 := tc.Must(c, coreapplication.NewUUID)
	charmUUID2 := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, offerUUID2)
	s.createCharm(c, charmUUID2)
	s.createApplication(c, synthApplicationUUID2, charmUUID2, offerUUID2)
	relUUID2 := s.addRelation(c).String()

	s.query(c, `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
VALUES (?, ?, ?, 'bob')`, synthApplicationUUID2, offerUUID2, relUUID2)

	s.query(c, `
INSERT INTO application_remote_consumer (
    offer_connection_uuid,
    offerer_application_uuid,
    consumer_application_uuid,
    consumer_model_uuid,
    life_id)
VALUES (?, ?, ?, ?, 0)`,
		synthApplicationUUID2,
		offererAppUUID,
		consumeAppUUID,
		tc.Must(c, coremodel.NewUUID),
	)

	// A legacy consumer identifies only the consuming application, which is
	// shared by both connections; each relation must resolve to its own
	// synthetic application.
	uuid, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), consumeAppUUID, relUUID1)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, synthApplicationUUID1)

	uuid, err = s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), consumeAppUUID, relUUID2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, synthApplicationUUID2.String())

	// A newer consumer identifies the offer; the primary lookup is
	// unchanged.
	uuid, err = s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), offerUUID2, relUUID2)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(uuid, tc.Equals, synthApplicationUUID2.String())
}

func (s *modelRemoteApplicationSuite) TestGetSyntheticApplicationUUIDByRemoteTokenNotFound(c *tc.C) {
	// Test with non-existing offer UUID - should return application not found
	// (no linked application)
	nonExistentOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	nonExistentRelationUUID := tc.Must(c, internaluuid.NewUUID).String()
	_, err := s.state.GetSyntheticApplicationUUIDByRemoteToken(c.Context(), nonExistentOfferUUID, nonExistentRelationUUID)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationConsumersSingle(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetRemoteApplicationConsumers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0].ApplicationName, tc.Equals, "foo")
	c.Check(results[0].OfferUUID, tc.Equals, offerUUID)
	c.Check(results[0].Life, tc.Equals, life.Alive)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationConsumersMultiple(c *tc.C) {
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	charmUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	relationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	synthApplicationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm1 := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	charm2 := charm.Charm{
		ReferenceName: "baz",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "bar",
			Description: "remote consumer application 2",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID0,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID0,
		CharmUUID:                   charmUUID0,
		Charm:                       charm1,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Should succeed since different applications can consume same offer
	err = s.state.AddConsumedRelation(c.Context(), "bar", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID1,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID1,
		CharmUUID:                   charmUUID1,
		Charm:                       charm2,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetRemoteApplicationConsumers(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// Consumers are returned ordered by application name, regardless of
	// insertion order.
	c.Check(results, tc.DeepEquals, []crossmodelrelation.RemoteApplicationConsumer{
		{ApplicationName: "bar", Life: life.Alive, OfferUUID: offerUUID},
		{ApplicationName: "foo", Life: life.Alive, OfferUUID: offerUUID},
	})
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationConsumersEmpty(c *tc.C) {
	results, err := s.state.GetRemoteApplicationConsumers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetRemoteApplicationConsumersFiltersDead(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Mark consumer record as Dead (life_id = 2) so it should be filtered out.
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
UPDATE application_remote_consumer
SET life_id = 2
WHERE consumer_application_uuid = ?`, consumerApplicationUUID)
		return e
	})
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetRemoteApplicationConsumers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersSingleConsumer(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Get the application_remote_consumer UUID
	var consumerUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT offer_connection_uuid FROM application_remote_consumer WHERE consumer_application_uuid = ?`, consumerApplicationUUID).Scan(&consumerUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	// Get the offerer relation UUID (synthetic relation created for the consumer)
	var offererRelationUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT r.uuid
FROM   application_remote_consumer AS arc
JOIN   offer_connection AS oc ON oc.uuid = arc.offer_connection_uuid
JOIN   relation AS r ON r.uuid = oc.remote_relation_uuid
WHERE  arc.offer_connection_uuid = ?`, consumerUUID).Scan(&offererRelationUUID)
	})
	c.Assert(err, tc.ErrorIsNil)

	// Test the method
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context(), consumerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0], tc.Equals, offererRelationUUID)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersMultipleConsumers(c *tc.C) {
	offerUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()

	consumerApplicationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	charmUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	charmUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	relationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	synthApplicationUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID0 := tc.Must(c, coreapplication.NewUUID)
	offerApplicationUUID1 := tc.Must(c, coreapplication.NewUUID)

	offerCharmUUID0 := tc.Must(c, internaluuid.NewUUID).String()
	offerCharmUUID1 := tc.Must(c, internaluuid.NewUUID).String()

	// Create an offer in the database.
	s.createOffer(c, offerUUID0)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID0)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID0, offerCharmUUID0, offerUUID0)

	s.createOffer(c, offerUUID1)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID1)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID1, offerCharmUUID1, offerUUID1)

	charm1 := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	charm2 := charm.Charm{
		ReferenceName: "baz",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "bar",
			Description: "remote consumer application 2",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}

	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID0,
		RelationUUID:                relationUUID0,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID0,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID0,
		CharmUUID:                   charmUUID0,
		Charm:                       charm1,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Should succeed since different applications can consume same offer
	err = s.state.AddConsumedRelation(c.Context(), "bar", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID1,
		RelationUUID:                relationUUID1,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID1,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID1,
		CharmUUID:                   charmUUID1,
		Charm:                       charm2,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	// Get consumer UUIDs and expected relation UUIDs
	var consumerUUID1, consumerUUID2, offererRelationUUID1, offererRelationUUID2 string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT offer_connection_uuid FROM application_remote_consumer WHERE consumer_application_uuid = ?`, consumerApplicationUUID0).Scan(&consumerUUID1); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
SELECT offer_connection_uuid FROM application_remote_consumer WHERE consumer_application_uuid = ?`, consumerApplicationUUID1).Scan(&consumerUUID2); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
SELECT r.uuid
FROM   application_remote_consumer AS arc
JOIN   offer_connection AS oc ON oc.uuid = arc.offer_connection_uuid
JOIN   relation AS r ON r.uuid = oc.remote_relation_uuid
WHERE  arc.offer_connection_uuid = ?`, consumerUUID1).Scan(&offererRelationUUID1); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
SELECT r.uuid
FROM   application_remote_consumer AS arc
JOIN   offer_connection AS oc ON oc.uuid = arc.offer_connection_uuid
JOIN   relation AS r ON r.uuid = oc.remote_relation_uuid
WHERE  arc.offer_connection_uuid = ?`, consumerUUID2).Scan(&offererRelationUUID2)
	})
	c.Assert(err, tc.ErrorIsNil)

	// Test with multiple consumer UUIDs
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context(), consumerUUID1, consumerUUID2)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 2)

	res := set.NewStrings(results...).Intersection(set.NewStrings(offererRelationUUID1, offererRelationUUID2))
	c.Check(res.Size(), tc.Equals, 2)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersEmpty(c *tc.C) {
	// Test with no consumer UUIDs provided
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersNonExistentUUID(c *tc.C) {
	// Test with a UUID that doesn't exist in the database
	nonExistentUUID := tc.Must(c, internaluuid.NewUUID).String()
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context(), nonExistentUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersMixedValidAndInvalid(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	var consumerUUID, offererRelationUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT offer_connection_uuid FROM application_remote_consumer WHERE consumer_application_uuid = ?
`, consumerApplicationUUID).Scan(&consumerUUID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `

SELECT r.uuid
FROM   application_remote_consumer AS arc
JOIN   offer_connection AS oc ON oc.uuid = arc.offer_connection_uuid
JOIN   relation AS r ON r.uuid = oc.remote_relation_uuid
WHERE  arc.offer_connection_uuid = ?`, consumerUUID).Scan(&offererRelationUUID)

	})
	c.Assert(err, tc.ErrorIsNil)

	// Test with mix of valid and invalid UUIDs
	invalidUUID := tc.Must(c, internaluuid.NewUUID).String()
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context(), consumerUUID, invalidUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0], tc.Equals, offererRelationUUID)
}

func (s *modelRemoteApplicationSuite) TestGetOffererRelationUUIDsForConsumersDuplicateInput(c *tc.C) {
	// Test that duplicate consumer UUIDs in input result in DISTINCT relation UUIDs (no duplicates in output)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Offer resources needed:
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	// Create an offer in the database.
	s.createOffer(c, offerUUID)
	// Create a charm in the database.
	s.createCharm(c, offerCharmUUID)
	// Create an application in the database.
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides:    map[string]charm.Relation{},
			Requires: map[string]charm.Relation{
				"cache": {
					Name:      "cache",
					Role:      charm.RoleRequirer,
					Interface: "cacher",
					Scope:     charm.ScopeGlobal,
				},
			},
			Peers: map[string]charm.Relation{},
		},
	}
	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		RelationUUID:                relationUUID,
		ConsumerModelUUID:           consumerModelUUID,
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "cache",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	var consumerUUID, offererRelationUUID string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT offer_connection_uuid FROM application_remote_consumer WHERE consumer_application_uuid = ?`, consumerApplicationUUID).Scan(&consumerUUID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `

SELECT r.uuid
FROM   application_remote_consumer AS arc
JOIN   offer_connection AS oc ON oc.uuid = arc.offer_connection_uuid
JOIN   relation AS r ON r.uuid = oc.remote_relation_uuid
WHERE  arc.offer_connection_uuid = ?`, consumerUUID).Scan(&offererRelationUUID)

	})
	c.Assert(err, tc.ErrorIsNil)

	// Test with duplicate consumer UUIDs - should still only return one relation UUID due to DISTINCT
	results, err := s.state.GetOffererRelationUUIDsForConsumers(c.Context(), consumerUUID, consumerUUID, consumerUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0], tc.Equals, offererRelationUUID)
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExist(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	s.assertUnitNames(c, applicationUUID, []string{"app/0", "app/1", "app/2"})
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExistIdempotent(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	s.assertUnitNames(c, applicationUUID, []string{"app/0", "app/1", "app/2"})
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExistIdempotentPartial(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	s.assertUnitNames(c, applicationUUID, []string{"app/0", "app/1", "app/2"})
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExistMissing(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/1", "app/4"})
	c.Assert(err, tc.ErrorIsNil)

	s.assertUnitNames(c, applicationUUID, []string{"app/0", "app/1", "app/2", "app/4"})
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExistDying(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
UPDATE application
SET life_id = 1
WHERE uuid = ?`, applicationUUID)
		return e
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelRemoteApplicationSuite) TestEnsureUnitsExistDead(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
UPDATE application
SET life_id = 2
WHERE uuid = ?`, applicationUUID)
		return e
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.EnsureUnitsExist(c.Context(), applicationUUID.String(), []string{"app/0", "app/1", "app/2"})
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetOfferingApplicationToken(c *tc.C) {
	// Arrange
	cmrCharmUUID := s.addCMRCharm(c)
	cmrRelation := internalcharm.Relation{
		Name:      "db",
		Role:      internalcharm.RoleRequirer,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	cmrRelationUUID := s.addCharmRelation(c, cmrCharmUUID, cmrRelation)
	cmrAppUUID := s.addApplication(c, cmrCharmUUID, "cmr-app")
	cmrEndpointUUID := s.addApplicationEndpoint(c, cmrAppUUID, cmrRelationUUID)

	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := internalcharm.Relation{
		Name:      "db",
		Role:      internalcharm.RoleProvider,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	charmRelationUUID := s.addCharmRelation(c, charmUUID, relation)
	appUUID := s.addApplication(c, charmUUID, "local")
	endpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)

	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID.String(), endpointUUID)
	s.addRelationEndpoint(c, relationUUID.String(), cmrEndpointUUID)

	// Act
	appToken, err := s.state.GetOfferingApplicationToken(c.Context(), relationUUID.String())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(appToken, tc.Equals, appUUID.String())
}

func (s *modelRemoteApplicationSuite) TestGetOfferingApplicationTokenNotRemote(c *tc.C) {
	// Arrange
	otherCharmUUID := s.addCharm(c)
	otherRelation := internalcharm.Relation{
		Name:      "db",
		Role:      internalcharm.RoleRequirer,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	otherRelationUUID := s.addCharmRelation(c, otherCharmUUID, otherRelation)
	otherAppUUID := s.addApplication(c, otherCharmUUID, "app")
	otherEndpointUUID := s.addApplicationEndpoint(c, otherAppUUID, otherRelationUUID)

	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := internalcharm.Relation{
		Name:      "db",
		Role:      internalcharm.RoleProvider,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	charmRelationUUID := s.addCharmRelation(c, charmUUID, relation)
	appUUID := s.addApplication(c, charmUUID, "local")
	endpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)

	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID.String(), endpointUUID)
	s.addRelationEndpoint(c, relationUUID.String(), otherEndpointUUID)

	// Act
	_, err := s.state.GetOfferingApplicationToken(c.Context(), relationUUID.String())

	// Assert
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RelationNotRemote)
}

func (s *modelRemoteApplicationSuite) TestGetOfferingApplicationTokenNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetOfferingApplicationToken(c.Context(), "bad-uuid")

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetConsumerRelationUUIDsFiltering(c *tc.C) {
	ctx := c.Context()

	// Create a remote offerer application with at least one endpoint (juju-info
	// is added automatically).
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID)
	remoteCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteCharm := charm.Charm{
		ReferenceName: "remote-ref",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app",
			Description: "remote offerer",
			// No relations specified; juju-info will be auto-added.
			Provides: map[string]charm.Relation{},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(ctx, "remote-app", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       remoteAppUUID.String(),
		CharmUUID:             remoteCharmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             remoteOfferUUID,
		Charm:                 remoteCharm,
		EncodedMacaroon:       []byte("m"),
	})
	c.Assert(err, tc.ErrorIsNil)

	remoteEndpointUUID := s.getAppEndpointUUID(c, remoteAppUUID, "juju-info")

	// Create a non-offerer local application and one endpoint named "endpoint0".
	localOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, localOfferUUID)
	localCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createCharm(c, localCharmUUID)
	localAppUUID := tc.Must(c, coreapplication.NewUUID)
	s.createApplication(c, localAppUUID, localCharmUUID, localOfferUUID)
	localEndpointUUID := s.getAppEndpointUUID(c, localAppUUID, "endpoint0")

	// Create two relations: one linked to the remote offerer app endpoint, one
	// to the local app endpoint.
	remoteRelUUID := s.addRelation(c).String()
	localRelUUID := s.addRelation(c).String()

	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), remoteRelUUID, remoteEndpointUUID)
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), localRelUUID, localEndpointUUID)

	// Filter both relation UUIDs; expect only the remote relation returned.
	got, err := s.state.GetConsumerRelationUUIDs(ctx, remoteRelUUID, localRelUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0], tc.Equals, remoteRelUUID)
}

func (s *modelRemoteApplicationSuite) TestGetConsumerRelationUUIDsEmptyArgsReturnsAll(c *tc.C) {
	ctx := c.Context()

	// Create a remote offerer application with two endpoints: juju-info and db.
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID)
	remoteCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteCharm := charm.Charm{
		ReferenceName: "remote-ref-2",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app-2",
			Description: "remote offerer",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(ctx, "remote-app-2", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       remoteAppUUID.String(),
		CharmUUID:             remoteCharmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             remoteOfferUUID,
		Charm:                 remoteCharm,
		EncodedMacaroon:       []byte("m"),
	})
	c.Assert(err, tc.ErrorIsNil)

	epJujuInfo := s.getAppEndpointUUID(c, remoteAppUUID, "juju-info")
	epDB := s.getAppEndpointUUID(c, remoteAppUUID, "db")

	// Create two relations both associated with the remote offerer app.
	rel1 := s.addRelation(c).String()
	rel2 := s.addRelation(c).String()

	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), rel1, epJujuInfo)
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), rel2, epDB)

	// Call with no args; expect both relation UUIDs returned (order not
	// guaranteed).
	got, err := s.state.GetConsumerRelationUUIDs(ctx)
	c.Assert(err, tc.ErrorIsNil)

	gotSet := map[string]struct{}{}
	for _, r := range got {
		gotSet[r] = struct{}{}
	}
	c.Check(gotSet, tc.DeepEquals, map[string]struct{}{rel1: {}, rel2: {}})
}

func (s *modelRemoteApplicationSuite) TestGetConsumerRelationUUIDsNoMatches(c *tc.C) {
	ctx := c.Context()

	// Create a local (non-offerer) application and a relation for it.
	localOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, localOfferUUID)
	localCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createCharm(c, localCharmUUID)
	localAppUUID := tc.Must(c, coreapplication.NewUUID)
	s.createApplication(c, localAppUUID, localCharmUUID, localOfferUUID)
	localEndpointUUID := s.getAppEndpointUUID(c, localAppUUID, "endpoint0")

	relLocal := s.addRelation(c).String()
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), relLocal, localEndpointUUID)

	// Pass only non-offerer relation UUIDs; expect empty result.
	got, err := s.state.GetConsumerRelationUUIDs(ctx, relLocal)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.HasLen, 0)
}

func (s *modelRemoteApplicationSuite) TestGetConsumerRelationUUIDsDeduplicates(c *tc.C) {
	ctx := c.Context()

	// Create a remote offerer application with two endpoints (juju-info and
	// db).
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID)
	remoteCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteOfferUUID := tc.Must(c, internaluuid.NewUUID).String()
	remoteCharm := charm.Charm{
		ReferenceName: "remote-ref-3",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app-3",
			Description: "remote offerer",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}
	err := s.state.AddRemoteApplicationOfferer(ctx, "remote-app-3", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       remoteAppUUID.String(),
		CharmUUID:             remoteCharmUUID,
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             remoteOfferUUID,
		Charm:                 remoteCharm,
		EncodedMacaroon:       []byte("m"),
	})
	c.Assert(err, tc.ErrorIsNil)

	epJujuInfo := s.getAppEndpointUUID(c, remoteAppUUID, "juju-info")
	epDB := s.getAppEndpointUUID(c, remoteAppUUID, "db")

	// Create a single relation that is linked to two endpoints of the same
	// remote application.
	rel := s.addRelation(c).String()
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), rel, epJujuInfo)
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), rel, epDB)

	// Provide duplicate relation UUIDs in input; expect a single entry in
	// output.
	got, err := s.state.GetConsumerRelationUUIDs(ctx, rel, rel)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(got, tc.HasLen, 1)
	c.Check(got[0], tc.Equals, rel)
}

// getAppEndpointUUID returns the application_endpoint.uuid for the given
// application and charm relation (endpoint) name.
func (s *modelRemoteApplicationSuite) getAppEndpointUUID(c *tc.C, applicationUUID coreapplication.UUID, endpointName string) string {
	var epUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT ae.uuid
FROM application_endpoint AS ae
JOIN charm_relation AS cr ON cr.uuid = ae.charm_relation_uuid
WHERE ae.application_uuid = ? AND cr.name = ?`, applicationUUID, endpointName).Scan(&epUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	return epUUID
}

func (s *modelRemoteApplicationSuite) setupRelationSuspended(c *tc.C, appName, appName2 string, suspended bool) corerelation.UUID {
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := internalcharm.Relation{
		Name:      "db",
		Role:      internalcharm.RoleProvider,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	charmRelUUID := s.addCharmRelation(c, charmUUID, relation)

	charmUUID2 := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID2, false)
	relation2 := internalcharm.Relation{
		Name:      "database",
		Role:      internalcharm.RoleRequirer,
		Interface: "db",
		Scope:     internalcharm.ScopeGlobal,
	}
	charmRelUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appUUID := s.addApplication(c, charmUUID, appName)
	appUUID2 := s.addApplication(c, charmUUID2, appName2)
	localEndpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelUUID)
	localEndpointUUID2 := s.addApplicationEndpoint(c, appUUID2, charmRelUUID2)

	relUUID := s.addRelation(c)

	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), relUUID, localEndpointUUID2)
	s.query(c, `
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)`, internaluuid.MustNewUUID().String(), relUUID, localEndpointUUID)

	s.query(c, `
UPDATE relation SET suspended = ? WHERE uuid = ?`, suspended, relUUID)
	return relUUID
}

// TestIsRelationWithEndpointIdentifiersSuspendedTrue checks that a relation
// with its suspended flag set is reported as suspended.
func (s *modelRemoteApplicationSuite) TestIsRelationWithEndpointIdentifiersSuspendedTrue(c *tc.C) {
	s.setupRelationSuspended(c, "test", "remote-test", true)
	isSuspended, err := s.state.IsRelationWithEndpointIdentifiersSuspended(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "test",
			EndpointName:    "db",
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "remote-test",
			EndpointName:    "database",
		},
	)

	c.Assert(err, tc.ErrorIsNil)
	c.Assert(isSuspended, tc.IsTrue)
}

// TestIsRelationWithEndpointIdentifiersSuspendedFalse checks that a relation
// without its suspended flag set is not reported as suspended.
func (s *modelRemoteApplicationSuite) TestIsRelationWithEndpointIdentifiersSuspendedFalse(c *tc.C) {
	s.setupRelationSuspended(c, "test", "remote-test", false)
	isSuspended, err := s.state.IsRelationWithEndpointIdentifiersSuspended(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "test",
			EndpointName:    "db",
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "remote-test",
			EndpointName:    "database",
		},
	)

	c.Assert(err, tc.ErrorIsNil)
	c.Assert(isSuspended, tc.IsFalse)
}

// TestIsRelationWithEndpointIdentifiersSuspendedStatusSuspending checks that
// the suspended state is determined from the relation's suspended flag, not
// its status. The status lags behind the flag: suspend-relation sets the
// flag and the suspending status synchronously, while the suspended status
// is only set later, once the offer-side unit has run relation-broken.
func (s *modelRemoteApplicationSuite) TestIsRelationWithEndpointIdentifiersSuspendedStatusSuspending(c *tc.C) {
	relUUID := s.setupRelationSuspended(c, "test", "remote-test", true)
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id, updated_at)
VALUES (?, ?, 0)`, relUUID, 3)

	isSuspended, err := s.state.IsRelationWithEndpointIdentifiersSuspended(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "test",
			EndpointName:    "db",
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "remote-test",
			EndpointName:    "database",
		},
	)

	c.Assert(err, tc.ErrorIsNil)
	c.Assert(isSuspended, tc.IsTrue)
}

func (s *modelRemoteApplicationSuite) TestIsRelationWithEndpointIdentifiersSuspendedRelationNotFound(c *tc.C) {
	_, err := s.state.IsRelationWithEndpointIdentifiersSuspended(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "test",
			EndpointName:    "db",
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "remote-test",
			EndpointName:    "database",
		},
	)

	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetOffererModelUUID(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID).String()
	charmUUID := tc.Must(c, corecharm.NewID).String()
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()
	offererModelUUID := tc.Must(c, coremodel.NewUUID)

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	err := s.state.AddRemoteApplicationOfferer(c.Context(), "remote-app", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: remoteAppUUID,
		OfferUUID:             offerUUID,
		Charm:                 charm,
		OffererModelUUID:      offererModelUUID.String(),
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	gotModelUUID, err := s.state.GetOffererModelUUID(c.Context(), "remote-app")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotModelUUID, tc.Equals, offererModelUUID)
}

func (s *modelRemoteApplicationSuite) TestGetOffererModelUUIDNotFound(c *tc.C) {
	_, err := s.state.GetOffererModelUUID(c.Context(), "non-existent-app")
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RemoteApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetOffererModelUUIDNotRemoteOfferer(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, corecharm.NewID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	_, err := s.state.GetOffererModelUUID(c.Context(), "existing-app")
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RemoteApplicationNotFound)
}

func (s *modelRemoteApplicationSuite) TestCheckIsApplicationSyntheticNot(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, corecharm.NewID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)
	s.createApplication(c, applicationUUID, charmUUID, offerUUID)

	isSynthetic, err := s.state.IsApplicationSynthetic(c.Context(), applicationUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isSynthetic, tc.IsFalse)
}

func (s *modelRemoteApplicationSuite) TestCheckIsApplicationConsumerNotFound(c *tc.C) {
	isSynthetic, err := s.state.IsApplicationSynthetic(c.Context(), "non-existent-app")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isSynthetic, tc.IsFalse)
}

func (s *modelRemoteApplicationSuite) TestCheckIsApplicationSynthetic(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID).String()
	charmUUID := tc.Must(c, corecharm.NewID).String()
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()

	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	err := s.state.AddRemoteApplicationOfferer(c.Context(), "remote-app", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: remoteAppUUID,
		OfferUUID:             offerUUID,
		Charm:                 charm,
		OffererModelUUID:      tc.Must(c, internaluuid.NewUUID).String(),
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	isSynthetic, err := s.state.IsApplicationSynthetic(c.Context(), "remote-app")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isSynthetic, tc.IsTrue)
}

func (s *modelRemoteApplicationSuite) TestGetRelationRemoteModelUUIDConsumerSide(c *tc.C) {
	applicationUUID := tc.Must(c, coreapplication.NewUUID).String()
	charmUUID := tc.Must(c, corecharm.NewID).String()
	remoteAppUUID := tc.Must(c, coreapplication.NewUUID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()
	offererModelUUID := tc.Must(c, coremodel.NewUUID)

	// Create a local application
	localAppUUID := tc.Must(c, coreapplication.NewUUID)
	localCharmUUID := tc.Must(c, corecharm.NewID).String()
	s.createOffer(c, offerUUID)
	s.createCharm(c, localCharmUUID)
	localCharmRelationUUID := s.createCharmRelation(c, localCharmUUID, "server")
	s.createApplication(c, localAppUUID, localCharmUUID, offerUUID)
	localEndpointUUID := s.addApplicationEndpoint(c, localAppUUID, localCharmRelationUUID)

	// Create the remote offerer application (synthetic app in consumer model).
	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "remote-app",
			Description: "remote offerer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	err := s.state.AddRemoteApplicationOfferer(c.Context(), "remote-app", crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       applicationUUID,
		CharmUUID:             charmUUID,
		RemoteApplicationUUID: remoteAppUUID,
		OfferUUID:             offerUUID,
		Charm:                 charm,
		OffererModelUUID:      offererModelUUID.String(),
		EncodedMacaroon:       []byte("encoded macaroon"),
	})
	c.Assert(err, tc.ErrorIsNil)

	// Create a relation between the local app and the remote offerer.
	relationUUID := tc.Must(c, corerelation.NewUUID)
	remoteCharmRelationUUID := s.createCharmRelation(c, charmUUID, "client")
	remoteEndpointUUID := s.addApplicationEndpoint(c, coreapplication.UUID(applicationUUID), remoteCharmRelationUUID)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.Exec(`
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?, 0, 1, 0)
`, relationUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.Exec(`
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?), (?, ?, ?)
`, tc.Must(c, internaluuid.NewUUID).String(), relationUUID.String(), localEndpointUUID,
			tc.Must(c, internaluuid.NewUUID).String(), relationUUID.String(), remoteEndpointUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	gotModelUUID, err := s.state.GetRelationRemoteModelUUID(c.Context(), relationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotModelUUID, tc.Equals, offererModelUUID)
}

func (s *modelRemoteApplicationSuite) TestGetRelationRemoteModelUUIDOffererSide(c *tc.C) {
	charmUUID := tc.Must(c, internaluuid.NewUUID).String()
	offerUUID := tc.Must(c, internaluuid.NewUUID).String()
	relationUUID := tc.Must(c, corerelation.NewUUID)
	consumerModelUUID := tc.Must(c, coremodel.NewUUID)
	consumerApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()
	synthApplicationUUID := tc.Must(c, internaluuid.NewUUID).String()

	// Create the local offerer application and offer
	offerApplicationUUID := tc.Must(c, coreapplication.NewUUID)
	offerCharmUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.createOffer(c, offerUUID)
	s.createCharm(c, offerCharmUUID)
	charmRelationUUID := s.createCharmRelation(c, offerCharmUUID, "offer-endpoint")
	s.createApplication(c, offerApplicationUUID, offerCharmUUID, offerUUID)
	s.addApplicationEndpoint(c, offerApplicationUUID, charmRelationUUID)

	// Create the remote consumer application (synthetic app in offerer model).
	charm := charm.Charm{
		ReferenceName: "bar",
		Source:        charm.CMRSource,
		Metadata: charm.Metadata{
			Name:        "foo",
			Description: "remote consumer application",
			Provides: map[string]charm.Relation{
				"db": {
					Name:      "db",
					Role:      charm.RoleProvider,
					Interface: "db",
					Limit:     1,
					Scope:     charm.ScopeGlobal,
				},
			},
			Requires: map[string]charm.Relation{},
			Peers:    map[string]charm.Relation{},
		},
	}

	err := s.state.AddConsumedRelation(c.Context(), "foo", crossmodelrelation.AddRemoteApplicationConsumerArgs{
		OfferUUID:                   offerUUID,
		OfferEndpointName:           "offer-endpoint",
		RelationUUID:                relationUUID.String(),
		ConsumerModelUUID:           consumerModelUUID.String(),
		ConsumerApplicationUUID:     consumerApplicationUUID,
		ConsumerApplicationEndpoint: "db",
		SynthApplicationUUID:        synthApplicationUUID,
		CharmUUID:                   charmUUID,
		Charm:                       charm,
		Username:                    "consumer-user",
	})
	c.Assert(err, tc.ErrorIsNil)

	gotModelUUID, err := s.state.GetRelationRemoteModelUUID(c.Context(), relationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotModelUUID, tc.Equals, consumerModelUUID)
}

func (s *modelRemoteApplicationSuite) TestGetRelationRemoteModelUUIDNotFound(c *tc.C) {
	// Test with a non-existent relation UUID
	nonExistentUUID := tc.Must(c, corerelation.NewUUID)
	_, err := s.state.GetRelationRemoteModelUUID(c.Context(), nonExistentUUID)
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *modelRemoteApplicationSuite) TestGetRelationRemoteModelUUIDNotCrossModel(c *tc.C) {
	// Create a local application with a peer relation.
	appUUID := tc.Must(c, coreapplication.NewUUID)
	charmUUID := tc.Must(c, corecharm.NewID).String()
	offerUUID := tc.Must(c, coreoffer.NewUUID).String()

	s.createOffer(c, offerUUID)
	s.createCharm(c, charmUUID)

	charmRelationUUID := s.createCharmRelation(c, charmUUID, "peer-relation")

	s.createApplication(c, appUUID, charmUUID, offerUUID)

	endpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)

	relationUUID := tc.Must(c, corerelation.NewUUID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// Insert relation
		_, err := tx.Exec(`
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?, 0, 1, 0)
`, relationUUID.String())
		if err != nil {
			return err
		}

		_, err = tx.Exec(`
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?)
`, tc.Must(c, internaluuid.NewUUID).String(), relationUUID.String(), endpointUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.state.GetRelationRemoteModelUUID(c.Context(), relationUUID)
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.RelationNotCrossModel)
}

// addOffererForModel creates a minimal remote application offerer whose
// offering model is offererModelUUID, and returns nothing; the row is looked
// up later by its offerer_model_uuid.
func (s *modelRemoteApplicationSuite) addOffererForModel(c *tc.C, appName, offererModelUUID string) {
	err := s.state.AddRemoteApplicationOfferer(c.Context(), appName, crossmodelrelation.AddRemoteApplicationOffererArgs{
		ApplicationUUID:       tc.Must(c, internaluuid.NewUUID).String(),
		CharmUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		RemoteApplicationUUID: tc.Must(c, internaluuid.NewUUID).String(),
		OfferUUID:             tc.Must(c, internaluuid.NewUUID).String(),
		OffererModelUUID:      offererModelUUID,
		Charm: charm.Charm{
			ReferenceName: appName,
			Source:        charm.CMRSource,
			Metadata: charm.Metadata{
				Name:        appName,
				Description: "remote offerer application",
				Provides:    map[string]charm.Relation{},
				Requires:    map[string]charm.Relation{},
				Peers:       map[string]charm.Relation{},
			},
		},
		EncodedMacaroon: []byte("m"),
	})
	c.Assert(err, tc.ErrorIsNil)
}

// offererControllerUUID reads back the offerer_controller_uuid recorded for the
// remote offerer of the given offering model UUID.
func (s *modelRemoteApplicationSuite) offererControllerUUID(c *tc.C, offererModelUUID string) sql.NullString {
	var got sql.NullString
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			"SELECT offerer_controller_uuid FROM application_remote_offerer WHERE offerer_model_uuid = ?",
			offererModelUUID).Scan(&got)
	})
	c.Assert(err, tc.ErrorIsNil)
	return got
}

// TestSetOffererControllerForOffererModel verifies the controller reference is
// set on the matching offerer row and is idempotent.
func (s *modelRemoteApplicationSuite) TestSetOffererControllerForOffererModel(c *tc.C) {
	offererModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	controllerUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.addOffererForModel(c, "remote-app", offererModelUUID)

	err := s.state.SetOffererControllerForOffererModel(c.Context(), offererModelUUID, controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	got := s.offererControllerUUID(c, offererModelUUID)
	c.Check(got.Valid, tc.IsTrue)
	c.Check(got.String, tc.Equals, controllerUUID)

	// Idempotent: re-setting the same value is a no-op.
	err = s.state.SetOffererControllerForOffererModel(c.Context(), offererModelUUID, controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
	got = s.offererControllerUUID(c, offererModelUUID)
	c.Check(got.String, tc.Equals, controllerUUID)
}

// TestSetOffererControllerForOffererModelNoMatch verifies that updating a model
// UUID with no matching offerer rows is a no-op, not an error.
func (s *modelRemoteApplicationSuite) TestSetOffererControllerForOffererModelNoMatch(c *tc.C) {
	err := s.state.SetOffererControllerForOffererModel(
		c.Context(), tc.Must(c, internaluuid.NewUUID).String(), tc.Must(c, internaluuid.NewUUID).String())
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetOffererControllerForOffererModelEmptyController verifies a blank
// controller UUID is rejected before it can be written.
func (s *modelRemoteApplicationSuite) TestSetOffererControllerForOffererModelEmptyController(c *tc.C) {
	offererModelUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.addOffererForModel(c, "remote-app", offererModelUUID)

	err := s.state.SetOffererControllerForOffererModel(c.Context(), offererModelUUID, "")
	c.Assert(err, tc.ErrorMatches, "offerer controller UUID cannot be empty")

	got := s.offererControllerUUID(c, offererModelUUID)
	c.Check(got.Valid, tc.IsFalse)
}

// TestSetOffererControllerForOffererModels verifies a batch update sets the
// same controller across several offerer models in one statement.
func (s *modelRemoteApplicationSuite) TestSetOffererControllerForOffererModels(c *tc.C) {
	modelA := tc.Must(c, internaluuid.NewUUID).String()
	modelB := tc.Must(c, internaluuid.NewUUID).String()
	controllerUUID := tc.Must(c, internaluuid.NewUUID).String()
	s.addOffererForModel(c, "remote-a", modelA)
	s.addOffererForModel(c, "remote-b", modelB)

	err := s.state.SetOffererControllerForOffererModels(
		c.Context(), []string{modelA, modelB}, controllerUUID)
	c.Assert(err, tc.ErrorIsNil)

	for _, m := range []string{modelA, modelB} {
		got := s.offererControllerUUID(c, m)
		c.Check(got.Valid, tc.IsTrue)
		c.Check(got.String, tc.Equals, controllerUUID)
	}

	// Empty list is a no-op.
	err = s.state.SetOffererControllerForOffererModels(c.Context(), nil, controllerUUID)
	c.Assert(err, tc.ErrorIsNil)
}

// TestSetOffererControllerForOffererModelsEmptyController verifies a blank
// controller UUID is rejected for real batch updates without scanning or
// trimming the model UUID entries.
func (s *modelRemoteApplicationSuite) TestSetOffererControllerForOffererModelsEmptyController(c *tc.C) {
	modelA := tc.Must(c, internaluuid.NewUUID).String()
	s.addOffererForModel(c, "remote-a", modelA)

	err := s.state.SetOffererControllerForOffererModels(c.Context(), []string{modelA}, "")
	c.Assert(err, tc.ErrorMatches, "offerer controller UUID cannot be empty")

	got := s.offererControllerUUID(c, modelA)
	c.Check(got.Valid, tc.IsFalse)
}

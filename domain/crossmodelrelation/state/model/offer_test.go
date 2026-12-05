// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/offer"
	corerelation "github.com/juju/juju/core/relation"
	"github.com/juju/juju/domain/application/architecture"
	domaincharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/crossmodelrelation"
	crossmodelrelationerrors "github.com/juju/juju/domain/crossmodelrelation/errors"
	"github.com/juju/juju/domain/deployment/charm"
	domainstatus "github.com/juju/juju/domain/status"
	internaluuid "github.com/juju/juju/internal/uuid"
)

type modelOfferSuite struct {
	baseSuite
}

func TestModelOfferSuite(t *testing.T) {
	tc.Run(t, &modelOfferSuite{})
}

func (s *modelOfferSuite) TestCreateOffer(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleProvider,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	endpointUUID := s.addApplicationEndpoint(c, appUUID, relationUUID)
	endpointUUID2 := s.addApplicationEndpoint(c, appUUID, relationUUID2)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		Endpoints:       []string{relation.Name, relation2.Name},
		OfferName:       "test-offer",
	}

	// Act
	err := s.state.CreateOffer(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	obtainedOffers := s.readOffers(c)
	c.Check(obtainedOffers, tc.DeepEquals, []nameAndUUID{
		{
			UUID: args.UUID.String(),
			Name: args.OfferName,
		},
	})
	obtainedEndpoints := s.readOfferEndpoints(c)
	c.Check(obtainedEndpoints, tc.SameContents, []offerEndpoint{
		{
			OfferUUID:    args.UUID.String(),
			EndpointUUID: endpointUUID,
		}, {
			OfferUUID:    args.UUID.String(),
			EndpointUUID: endpointUUID2,
		},
	})
}

func (s *modelOfferSuite) TestCreateOfferWithDescription(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadataWithDescription(c, charmUUID, "charm metadata description")
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:                   tc.Must(c, offer.NewUUID),
		ApplicationUUID:        appUUID.String(),
		Endpoints:              []string{relation.Name},
		OfferName:              "test-offer",
		ApplicationDescription: "offer description",
	}

	// Act
	err := s.state.CreateOffer(c.Context(), args)

	// Assert - the offer description takes precedence over the charm
	// metadata description.
	c.Assert(err, tc.ErrorIsNil)
	obtained, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].ApplicationDescription, tc.Equals, "offer description")
}

func (s *modelOfferSuite) TestCreateOfferNoDescriptionFallsBackToCharmMetadata(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadataWithDescription(c, charmUUID, "charm metadata description")
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		Endpoints:       []string{relation.Name},
		OfferName:       "test-offer",
	}

	// Act
	err := s.state.CreateOffer(c.Context(), args)

	// Assert - the description is stored as NULL, so reading the offer
	// falls back to the charm metadata description.
	c.Assert(err, tc.ErrorIsNil)
	var description sql.NullString
	err = s.DB().QueryRowContext(c.Context(),
		`SELECT description FROM offer WHERE uuid = $1`, args.UUID.String()).Scan(&description)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(description.Valid, tc.IsFalse)

	obtained, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtained, tc.HasLen, 1)
	c.Check(obtained[0].ApplicationDescription, tc.Equals, "charm metadata description")
}

func (s *modelOfferSuite) TestCreateOfferDyingAplication(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleProvider,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = 1 WHERE uuid = $1", appUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		Endpoints:       []string{relation.Name, relation2.Name},
		OfferName:       "test-offer",
	}

	// Act
	err = s.state.CreateOffer(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelOfferSuite) TestCreateOfferDeadAplication(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleProvider,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = 2 WHERE uuid = $1", appUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		Endpoints:       []string{relation.Name, relation2.Name},
		OfferName:       "test-offer",
	}

	// Act
	err = s.state.CreateOffer(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationIsDead)
}

// TestCreateOfferEndpointFail tests that all endpoints are found.
func (s *modelOfferSuite) TestCreateOfferEndpointFail(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		Endpoints:       []string{"fail-me"},
		OfferName:       "test-offer",
	}

	// Act
	err := s.state.CreateOffer(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorMatches, `offer "test-offer": "fail-me": endpoint not found`)
	c.Check(s.readOffers(c), tc.HasLen, 0)
	c.Check(s.readOfferEndpoints(c), tc.HasLen, 0)
}

func (s *modelOfferSuite) TestDeleteFailedOffer(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUD := s.addApplicationEndpoint(c, appUUID, relationUUID)

	offerName := "test-offer"
	offerUUID := s.addOffer(c, offerName, []string{appEndpointUUD})

	// Act
	err := s.state.DeleteFailedOffer(c.Context(), offerUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.readOffers(c), tc.HasLen, 0)
	c.Check(s.readOfferEndpoints(c), tc.HasLen, 0)
}

func (s *modelOfferSuite) TestCreateOfferEndpointsInsertedInNameOrder(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relationAlpha := charm.Relation{
		Name:      "alpha",
		Role:      charm.RoleProvider,
		Interface: "alpha",
		Scope:     charm.ScopeGlobal,
	}
	relationAlphaUUID := s.addCharmRelation(c, charmUUID, relationAlpha)
	relationZed := charm.Relation{
		Name:      "zed",
		Role:      charm.RoleRequirer,
		Interface: "zed",
		Scope:     charm.ScopeGlobal,
	}
	relationZedUUID := s.addCharmRelation(c, charmUUID, relationZed)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointAlphaUUID := s.addApplicationEndpoint(c, appUUID, relationAlphaUUID)
	appEndpointZedUUID := s.addApplicationEndpoint(c, appUUID, relationZedUUID)

	args := crossmodelrelation.CreateOfferArgs{
		UUID:            tc.Must(c, offer.NewUUID),
		ApplicationUUID: appUUID.String(),
		// Request the endpoints in reverse name order.
		Endpoints: []string{relationZed.Name, relationAlpha.Name},
		OfferName: "test-offer",
	}

	// Act
	err := s.state.CreateOffer(c.Context(), args)

	// Assert — the offer_endpoint rows are inserted in canonical endpoint
	// name order, regardless of the requested order.
	c.Assert(err, tc.ErrorIsNil)
	rows, err := s.DB().QueryContext(c.Context(), `SELECT endpoint_uuid FROM offer_endpoint ORDER BY rowid`)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()
	var obtained []string
	for rows.Next() {
		var endpointUUID string
		c.Assert(rows.Scan(&endpointUUID), tc.ErrorIsNil)
		obtained = append(obtained, endpointUUID)
	}
	c.Check(obtained, tc.DeepEquals, []string{appEndpointAlphaUUID, appEndpointZedUUID})
}

// TestGetOfferDetailsDeterministicOrder verifies that offers and their
// endpoints are returned in canonical name order, regardless of insertion
// order.
func (s *modelOfferSuite) TestGetOfferDetailsDeterministicOrder(c *tc.C) {
	// Arrange — create two offers on the same application, with names and
	// endpoint associations in reverse canonical order.
	charmUUID := s.addCharmWithReferenceName(c, "test-charm")
	s.addCharmMetadataWithDescription(c, charmUUID, "testing application")
	relationZed := charm.Relation{
		Name:      "zed",
		Role:      charm.RoleProvider,
		Interface: "zed",
		Scope:     charm.ScopeGlobal,
	}
	relationZedUUID := s.addCharmRelation(c, charmUUID, relationZed)
	relationAlpha := charm.Relation{
		Name:      "alpha",
		Role:      charm.RoleProvider,
		Interface: "alpha",
		Scope:     charm.ScopeGlobal,
	}
	relationAlphaUUID := s.addCharmRelation(c, charmUUID, relationAlpha)

	appUUID := s.addApplication(c, charmUUID, "test-application")
	appEndpointZedUUID := s.addApplicationEndpoint(c, appUUID, relationZedUUID)
	appEndpointAlphaUUID := s.addApplicationEndpoint(c, appUUID, relationAlphaUUID)

	s.addOffer(c, "beta-offer", []string{appEndpointZedUUID, appEndpointAlphaUUID})
	s.addOffer(c, "alpha-offer", []string{appEndpointZedUUID})

	// Act
	obtained, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{})

	// Assert — offers are ordered by offer name, endpoints by endpoint name.
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtained, tc.HasLen, 2)
	c.Check(obtained[0].OfferName, tc.Equals, "alpha-offer")
	c.Check(obtained[1].OfferName, tc.Equals, "beta-offer")
	endpointNames := func(endpoints []crossmodelrelation.OfferEndpoint) []string {
		names := make([]string, len(endpoints))
		for i, endpoint := range endpoints {
			names[i] = endpoint.Name
		}
		return names
	}
	c.Check(endpointNames(obtained[0].Endpoints), tc.DeepEquals, []string{"zed"})
	c.Check(endpointNames(obtained[1].Endpoints), tc.DeepEquals, []string{"alpha", "zed"})
}

// TestGetOfferDetailsFilterTwoOffersSameApplication creates two offers for the
// same application and verifies that filtering by offer name and application
// name returns only the targeted offer.
func (s *modelOfferSuite) TestGetOfferDetailsFilterTwoOffersSameApplication(c *tc.C) {
	// Arrange - create one application with two offers, each exposing a
	// different endpoint.
	charmReferenceName := "test-charm"
	charmUUID := s.addCharmWithReferenceName(c, charmReferenceName)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)

	relation1 := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
		Limit:     4,
	}
	relationUUID1 := s.addCharmRelation(c, charmUUID, relation1)

	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleRequirer,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	endpointUUID1 := s.addApplicationEndpoint(c, appUUID, relationUUID1)
	endpointUUID2 := s.addApplicationEndpoint(c, appUUID, relationUUID2)

	offer1UUID := s.addOffer(c, "test-offer1", []string{endpointUUID1})
	s.addOffer(c, "test-offer2", []string{endpointUUID2})

	// Act - filter by both offer name and application name; the filter
	// fields are ANDed so only test-offer1 should be returned.
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferName:       "test-offer1",
		ApplicationName: appName,
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0].OfferUUID, tc.Equals, offer1UUID.String())
	c.Check(results[0].OfferName, tc.Equals, "test-offer1")
	c.Check(results[0].ApplicationName, tc.Equals, appName)
	c.Check(results[0].ApplicationDescription, tc.Equals, description)
	c.Check(results[0].CharmLocator, tc.DeepEquals, domaincharm.CharmLocator{
		Name:         charmReferenceName,
		Revision:     42,
		Source:       domaincharm.CharmHubSource,
		Architecture: architecture.AMD64,
	})
	c.Check(results[0].Endpoints, tc.DeepEquals, []crossmodelrelation.OfferEndpoint{{
		Name:      relation1.Name,
		Role:      domaincharm.RoleProvider,
		Interface: relation1.Interface,
		Limit:     relation1.Limit,
	}})
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterMultipleNoResult(c *tc.C) {
	// Arrange
	s.setupForGetOfferDetails(c)

	// Act - filters are ANDed, so a valid offer name combined with
	// a non-matching description should return no results.
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferName:              "test-offer",
		ApplicationDescription: "failme",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 0)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterMultiplePartialResult(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act - filters are ANDed; both offer name and description substring
	// match the same offer so it is returned.
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferName:              expected[0].OfferName,
		ApplicationDescription: "app",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

// TestGetOfferDetailsNoFilter tests that if no filters are provided, all
// offers are returned.
func (s *modelOfferSuite) TestGetOfferDetailsNoFilter(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterNoResult(c *tc.C) {
	// Arrange
	// Create an offer with one endpoint
	charmUUID := s.addCharm(c)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Add a second relation
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleProvider,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 0)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterOfferName(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferName: expected[0].OfferName,
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterPartialOfferName(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act - partial offer name should match with contains matching.
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferName: "test",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterOfferUUID(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		OfferUUIDs: []string{expected[0].OfferUUID},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterExactApplicationName(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		ApplicationName: "test-application",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterPartialApplicationNameNoResult(c *tc.C) {
	// Arrange
	s.setupForGetOfferDetails(c)

	// Act - partial application name should not match with exact matching.
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		ApplicationName: "test",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 0)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterPartialApplicationDescription(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		ApplicationDescription: "app",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterEndpointName(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		Endpoints: []crossmodelrelation.EndpointFilterTerm{
			{Name: "db-admin"},
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterEndpointRole(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		Endpoints: []crossmodelrelation.EndpointFilterTerm{
			{Role: domaincharm.RoleProvider},
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterEndpointInterface(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)
	s.setupOfferWithInterface(c, "testing")

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		Endpoints: []crossmodelrelation.EndpointFilterTerm{
			{Interface: "db"},
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Logf("%+v", results)
	c.Assert(results, tc.DeepEquals, expected)
}

func (s *modelOfferSuite) TestGetOfferDetailsFilterMultiEndpoint(c *tc.C) {
	// Arrange
	expected := s.setupForGetOfferDetails(c)
	expected = append(expected, s.setupOfferWithInterface(c, "db")...)
	c.Check(expected, tc.HasLen, 2)

	// Act
	results, err := s.state.GetOfferDetails(c.Context(), crossmodelrelation.OfferFilter{
		Endpoints: []crossmodelrelation.EndpointFilterTerm{
			{Interface: "db"},
		},
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.SameContents, expected)
}

func (s *modelOfferSuite) TestGetOfferUUID(c *tc.C) {
	// Arrange
	// Create an offer with one endpoint
	charmUUID := s.addCharm(c)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUID := s.addApplicationEndpoint(c, appUUID, relationUUID)
	offerName := "test-offer"
	offerUUID := s.addOffer(c, offerName, []string{appEndpointUUID})

	// Act
	obtainedOfferUUID, err := s.state.GetOfferUUID(c.Context(), offerName)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedOfferUUID, tc.Equals, offerUUID.String())
}

func (s *modelOfferSuite) TestGetOfferUUIDNotFound(c *tc.C) {
	// Act
	offerUUID, err := s.state.GetOfferUUID(c.Context(), "failure")

	// Assert
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.OfferNotFound)
	c.Assert(offerUUID, tc.Equals, "")
}

func (s *modelOfferSuite) TestGetConsumeDetails(c *tc.C) {
	// Arrange
	// Create an offer with two endpoints
	charmUUID := s.addCharm(c)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
		Limit:     4,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	relationTwo := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "other",
		Scope:     charm.ScopeGlobal,
	}
	relationTwoUUID := s.addCharmRelation(c, charmUUID, relationTwo)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUID := s.addApplicationEndpoint(c, appUUID, relationUUID)
	appEndpointTwoUUID := s.addApplicationEndpoint(c, appUUID, relationTwoUUID)
	offerName := "test-offer"
	offerUUID := s.addOffer(c, offerName, []string{appEndpointUUID, appEndpointTwoUUID})

	// Act
	obtained, err := s.state.GetConsumeDetails(c.Context(), offerName)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained.OfferUUID, tc.Equals, offerUUID.String())
	c.Check(obtained.ApplicationName, tc.Equals, appName)
	// Endpoints are returned ordered by endpoint name.
	c.Check(obtained.Endpoints, tc.DeepEquals, []crossmodelrelation.OfferEndpoint{
		{
			Name:      relationTwo.Name,
			Role:      domaincharm.RoleProvider,
			Interface: relationTwo.Interface,
		}, {
			Name:      relation.Name,
			Role:      domaincharm.RoleProvider,
			Interface: relation.Interface,
			Limit:     4,
		},
	})
}

func (s *modelOfferSuite) TestGetConsumeDetailsNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetConsumeDetails(c.Context(), "failure")

	// Assert
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.OfferNotFound)
}

func (s *modelOfferSuite) TestGetOfferUUIDByRelationUUID(c *tc.C) {
	relationUUID, offerUUID := s.setupOfferConnection(c)
	obtainedOfferUUID, err := s.state.GetOfferUUIDByRelationUUID(c.Context(), relationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedOfferUUID, tc.Equals, offerUUID)
}

func (s *modelOfferSuite) TestGetOfferUUIDByRelationUUIDNotFound(c *tc.C) {
	_, err := s.state.GetOfferUUIDByRelationUUID(c.Context(), tc.Must(c, corerelation.NewUUID).String())
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.OfferNotFound)
}

func (s *modelOfferSuite) TestGetApplicationEndpointDetails(c *tc.C) {
	// Arrange — insert the endpoints in reverse name order to verify the
	// results are ordered by endpoint name.
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relationZed := charm.Relation{
		Name:      "zed",
		Role:      charm.RoleRequirer,
		Interface: "zed",
		Scope:     charm.ScopeGlobal,
	}
	relationZedUUID := s.addCharmRelation(c, charmUUID, relationZed)
	relationAlpha := charm.Relation{
		Name:      "alpha",
		Role:      charm.RoleProvider,
		Interface: "alpha",
		Scope:     charm.ScopeGlobal,
	}
	relationAlphaUUID := s.addCharmRelation(c, charmUUID, relationAlpha)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationZedUUID)
	s.addApplicationEndpoint(c, appUUID, relationAlphaUUID)

	// Act
	obtained, err := s.state.GetApplicationEndpointDetails(
		c.Context(), appName, []string{"zed", "alpha"},
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained, tc.DeepEquals, []crossmodelrelation.OfferEndpoint{
		{
			Name:      relationAlpha.Name,
			Role:      domaincharm.RoleProvider,
			Interface: relationAlpha.Interface,
		}, {
			Name:      relationZed.Name,
			Role:      domaincharm.RoleRequirer,
			Interface: relationZed.Interface,
		},
	})
}

func (s *modelOfferSuite) TestGetApplicationEndpointDetailsApplicationNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetApplicationEndpointDetails(
		c.Context(), "no-such-app", []string{"db"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelOfferSuite) TestGetApplicationEndpointDetailsEndpointNotFound(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	appName := "test-application"
	s.addApplication(c, charmUUID, appName)

	// Act
	_, err := s.state.GetApplicationEndpointDetails(
		c.Context(), appName, []string{"no-such-endpoint"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.EndpointNotFound)
}

func (s *modelOfferSuite) TestGetApplicationEndpointDetailsMissingEndpoints(c *tc.C) {
	// Arrange — request two endpoints but only one exists.
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Act
	_, err := s.state.GetApplicationEndpointDetails(
		c.Context(), appName, []string{"db", "missing-one"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.MissingEndpoints)
}

// setupForGetOfferDetails
func (s *modelOfferSuite) setupForGetOfferDetails(c *tc.C) []*crossmodelrelation.OfferDetail {
	// Create an offer with one endpoint.
	// Use a distinct reference_name vs charm_metadata.name to ensure
	// the view returns reference_name (the correct charm name).
	charmReferenceName := "test-charm"
	charmUUID := s.addCharmWithReferenceName(c, charmReferenceName)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
		Limit:     4,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUD1 := s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Add a second relation
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleRequirer,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	offerName := "test-offer"
	offerUUID := s.addOffer(c, offerName, []string{appEndpointUUD1})

	s.addOfferConnection(c, offerUUID, domainstatus.RelationStatusTypeJoined)
	s.addOfferConnection(c, offerUUID, domainstatus.RelationStatusTypeJoining)

	return []*crossmodelrelation.OfferDetail{
		{
			OfferUUID:              offerUUID.String(),
			OfferName:              offerName,
			ApplicationName:        appName,
			ApplicationDescription: description,
			CharmLocator: domaincharm.CharmLocator{
				Name:         charmReferenceName,
				Revision:     42,
				Source:       domaincharm.CharmHubSource,
				Architecture: architecture.AMD64,
			},
			Endpoints: []crossmodelrelation.OfferEndpoint{
				{
					Name:      relation.Name,
					Role:      domaincharm.RoleProvider,
					Interface: relation.Interface,
					Limit:     relation.Limit,
				},
			},
			TotalConnections:       2,
			TotalActiveConnections: 1,
		},
	}
}

func (s *modelOfferSuite) setupOfferWithInterface(c *tc.C, interfaceName string) []*crossmodelrelation.OfferDetail {
	// Create an offer with one endpoint.
	// Use a distinct reference_name vs charm_metadata.name to ensure
	// the view returns reference_name (the correct charm name).
	charmReferenceName := "second-charm"
	charmUUID := s.addCharmWithReferenceName(c, charmReferenceName)
	description := "second testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "second-admin",
		Role:      charm.RoleProvider,
		Interface: interfaceName,
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "second-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUD := s.addApplicationEndpoint(c, appUUID, relationUUID)

	offerUUID := s.addOffer(c, appName, []string{appEndpointUUD})

	return []*crossmodelrelation.OfferDetail{
		{
			OfferUUID:              offerUUID.String(),
			OfferName:              appName,
			ApplicationName:        appName,
			ApplicationDescription: description,
			CharmLocator: domaincharm.CharmLocator{
				Name:         charmReferenceName,
				Revision:     42,
				Source:       domaincharm.CharmHubSource,
				Architecture: architecture.AMD64,
			},
			Endpoints: []crossmodelrelation.OfferEndpoint{
				{
					Name:      relation.Name,
					Role:      domaincharm.RoleProvider,
					Interface: relation.Interface,
				},
			},
		},
	}
}

func (s *modelOfferSuite) setupOfferConnection(c *tc.C) (string, string) {
	// Create an offer with one endpoint
	charmUUID := s.addCharm(c)
	description := "testing application"
	s.addCharmMetadataWithDescription(c, charmUUID, description)
	relation := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUD1 := s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Add a second relation
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleRequirer,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	offerName := "test-offer"
	offerUUID := s.addOffer(c, offerName, []string{appEndpointUUD1})

	crossModelRelUUID := s.addOfferConnection(c, offerUUID, domainstatus.RelationStatusTypeJoined)
	s.addOfferConnection(c, offerUUID, domainstatus.RelationStatusTypeJoining)

	return crossModelRelUUID, offerUUID.String()
}

// addOfferConnectionWithConsumer sets up a complete offer connection scenario
// including the synthetic remote consumer application. It returns the offer
// UUID, consumer model UUID, relation UUID, offerer application UUID and
// offerer endpoint UUID.
func (s *modelOfferSuite) addOfferConnectionWithConsumer(c *tc.C) (string, string, string, string, string) {
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	charmRelationUUID := s.addCharmRelation(c, charmUUID, relation)
	appName := "test-app"
	appUUID := s.addApplication(c, charmUUID, appName)
	appEndpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)

	offerUUID := s.addOffer(c, "test-offer", []string{appEndpointUUID})

	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID.String(), appEndpointUUID)

	connUUID := internaluuid.MustNewUUID().String()
	s.query(c, `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
VALUES ($1, $2, $3, 'consumer-user')`, connUUID, offerUUID, relUUID)

	synthCharmUUID := s.addCMRCharm(c)
	s.addCharmMetadata(c, synthCharmUUID, false)
	s.query(c, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ($1, 'remote-consumer', 0, $2, $3)`, connUUID, synthCharmUUID, network.AlphaSpaceId)

	consumerModelUUID := internaluuid.MustNewUUID().String()
	s.query(c, `
INSERT INTO application_remote_consumer
(offer_connection_uuid, offerer_application_uuid, consumer_application_uuid, consumer_model_uuid, life_id)
VALUES ($1, $2, $3, $4, 0)`, connUUID, appUUID, internaluuid.MustNewUUID().String(), consumerModelUUID)

	return offerUUID.String(), consumerModelUUID, relUUID.String(), appUUID.String(), appEndpointUUID
}

func (s *modelOfferSuite) TestGetOfferConnections(c *tc.C) {
	offerUUID, consumerModelUUID, relUUID, _, _ := s.addOfferConnectionWithConsumer(c)

	// Set relation status with message and timestamp.
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id, message, updated_at)
VALUES ($1, '1', 'test message', '2025-06-15T10:30:00Z')`, relUUID)

	// Add ingress subnets.
	s.query(c, `
INSERT INTO relation_network_ingress (relation_uuid, cidr) VALUES ($1, '10.0.0.0/24')`, relUUID)
	s.query(c, `
INSERT INTO relation_network_ingress (relation_uuid, cidr) VALUES ($1, '192.168.1.0/24')`, relUUID)

	// Act
	connections, err := s.state.GetOfferConnections(c.Context(), []string{offerUUID})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(connections, tc.HasLen, 1)
	c.Check(connections[0].OfferUUID, tc.Equals, offerUUID)
	c.Check(connections[0].SourceModelUUID, tc.Equals, consumerModelUUID)
	c.Check(connections[0].RelationID, tc.Equals, 0)
	c.Check(connections[0].Username, tc.Equals, "consumer-user")
	c.Check(connections[0].Endpoint, tc.Equals, "db")
	c.Check(connections[0].Status, tc.Equals, "joined")
	c.Check(connections[0].Message, tc.Equals, "test message")
	c.Assert(connections[0].StatusSince, tc.Not(tc.IsNil))
	c.Check(connections[0].StatusSince.UTC().Format("2006-01-02T15:04:05Z"), tc.Equals, "2025-06-15T10:30:00Z")
	c.Check(connections[0].IngressSubnets, tc.SameContents, []string{"10.0.0.0/24", "192.168.1.0/24"})
}

func (s *modelOfferSuite) TestGetOfferConnectionsNullMessageAndTimestamp(c *tc.C) {
	offerUUID, consumerModelUUID, relUUID, _, _ := s.addOfferConnectionWithConsumer(c)

	// Set relation status with NULL message and NULL updated_at.
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id)
VALUES ($1, '0')`, relUUID)

	// Act
	connections, err := s.state.GetOfferConnections(c.Context(), []string{offerUUID})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(connections, tc.HasLen, 1)
	c.Check(connections[0].OfferUUID, tc.Equals, offerUUID)
	c.Check(connections[0].SourceModelUUID, tc.Equals, consumerModelUUID)
	c.Check(connections[0].Username, tc.Equals, "consumer-user")
	c.Check(connections[0].Endpoint, tc.Equals, "db")
	c.Check(connections[0].Status, tc.Equals, "joining")
	c.Check(connections[0].Message, tc.Equals, "")
	c.Check(connections[0].StatusSince, tc.IsNil)
	c.Check(connections[0].IngressSubnets, tc.IsNil)
}

func (s *modelOfferSuite) TestGetOfferConnectionsDeterministicOrder(c *tc.C) {
	// Arrange — two connections on the same offer; relation IDs are
	// assigned in insertion order.
	offerUUID, _, relUUID1, appUUID, appEndpointUUID := s.addOfferConnectionWithConsumer(c)
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id)
VALUES ($1, '0')`, relUUID1)

	relUUID2 := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID2.String(), appEndpointUUID)
	connUUID2 := internaluuid.MustNewUUID().String()
	s.query(c, `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
VALUES ($1, $2, $3, 'consumer-user')`, connUUID2, offerUUID, relUUID2)
	synthCharmUUID := s.addCMRCharm(c)
	s.addCharmMetadata(c, synthCharmUUID, false)
	s.query(c, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ($1, 'remote-consumer-2', 0, $2, $3)`, connUUID2, synthCharmUUID, network.AlphaSpaceId)
	s.query(c, `
INSERT INTO application_remote_consumer
(offer_connection_uuid, offerer_application_uuid, consumer_application_uuid, consumer_model_uuid, life_id)
VALUES ($1, $2, $3, $4, 0)`, connUUID2, appUUID, internaluuid.MustNewUUID().String(), internaluuid.MustNewUUID().String())
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id)
VALUES ($1, '0')`, relUUID2.String())

	// Act
	connections, err := s.state.GetOfferConnections(c.Context(), []string{offerUUID})

	// Assert — connections are returned ordered by offer UUID and relation ID.
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(connections, tc.HasLen, 2)
	c.Check(connections[0].OfferUUID, tc.Equals, offerUUID)
	c.Check(connections[0].RelationID, tc.Equals, 0)
	c.Check(connections[1].OfferUUID, tc.Equals, offerUUID)
	c.Check(connections[1].RelationID, tc.Equals, 1)
}

func (s *modelOfferSuite) TestGetOfferConnectionsNoConnections(c *tc.C) {
	connections, err := s.state.GetOfferConnections(c.Context(), []string{internaluuid.MustNewUUID().String()})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(connections, tc.HasLen, 0)
}

func (s *modelOfferSuite) TestGetOfferConnectionsEmptyUUIDs(c *tc.C) {
	connections, err := s.state.GetOfferConnections(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(connections, tc.IsNil)
}
func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOffer(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)
	relation2 := charm.Relation{
		Name:      "log",
		Role:      charm.RoleProvider,
		Interface: "log",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID2 := s.addCharmRelation(c, charmUUID, relation2)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)
	s.addApplicationEndpoint(c, appUUID, relationUUID2)

	// Act
	obtainedUUID, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name, relation2.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, string(appUUID))
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferSingleEndpoint(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Act
	obtainedUUID, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, string(appUUID))
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferApplicationNotFound(c *tc.C) {
	// Act
	_, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), "no-such-app", []string{"db"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferDeadApplication(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = 2 WHERE uuid = $1", appUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	_, err = s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationIsDead)
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferDyingApplication(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = 1 WHERE uuid = $1", appUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act — dying is not dead, should succeed.
	obtainedUUID, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, string(appUUID))
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferEndpointNotFound(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Act
	_, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{"no-such-endpoint"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.EndpointNotFound)
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferMissingEndpoints(c *tc.C) {
	// Arrange — request two endpoints but only one exists.
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Act
	_, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name, "missing-one"},
	)

	// Assert
	c.Assert(err, tc.ErrorIs, crossmodelrelationerrors.MissingEndpoints)
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferContainerScope(c *tc.C) {
	// Arrange — endpoint with container scope should be rejected.
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	relation := charm.Relation{
		Name:      "juju-info",
		Role:      charm.RoleProvider,
		Interface: "juju-info",
		Scope:     charm.ScopeContainer,
	}
	relationUUID := s.addCharmRelation(c, charmUUID, relation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, relationUUID)

	// Act
	_, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{relation.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorMatches, `can only offer endpoints with global scope, provided scope "container"`)
}

func (s *modelOfferSuite) TestValidateApplicationAndEndpointsForOfferMixedScope(c *tc.C) {
	// Arrange — one global endpoint and one container endpoint.
	// The container endpoint should cause failure.
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	globalRelation := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "db",
		Scope:     charm.ScopeGlobal,
	}
	globalRelUUID := s.addCharmRelation(c, charmUUID, globalRelation)
	containerRelation := charm.Relation{
		Name:      "juju-info",
		Role:      charm.RoleProvider,
		Interface: "juju-info",
		Scope:     charm.ScopeContainer,
	}
	containerRelUUID := s.addCharmRelation(c, charmUUID, containerRelation)

	appName := "test-application"
	appUUID := s.addApplication(c, charmUUID, appName)
	s.addApplicationEndpoint(c, appUUID, globalRelUUID)
	s.addApplicationEndpoint(c, appUUID, containerRelUUID)

	// Act
	_, err := s.state.ValidateApplicationAndEndpointsForOffer(
		c.Context(), appName, []string{globalRelation.Name, containerRelation.Name},
	)

	// Assert
	c.Assert(err, tc.ErrorMatches, `can only offer endpoints with global scope, provided scope "container"`)
}

// addSuspensionConnection adds an offer connection for the given username
// against the given offer, backed by a new relation. The relation starts
// out not suspended. It returns the relation UUID.
func (s *modelOfferSuite) addSuspensionConnection(
	c *tc.C, offerUUID string, username string,
) corerelation.UUID {
	relUUID := s.addRelation(c)
	s.query(c, `
INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username)
VALUES ($1, $2, $3, $4)`, internaluuid.MustNewUUID().String(), offerUUID, relUUID.String(), username)
	return relUUID
}

// readRelationSuspension returns the suspended flag and suspension reason
// of the given relation.
func (s *modelOfferSuite) readRelationSuspension(c *tc.C, relUUID string) (bool, string) {
	c.Helper()
	var (
		suspended bool
		reason    sql.NullString
	)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT suspended, suspended_reason
FROM   relation
WHERE  uuid = $1
`, relUUID).Scan(&suspended, &reason)
	})
	c.Assert(err, tc.ErrorIsNil)
	if reason.Valid {
		return suspended, reason.String
	}
	return suspended, ""
}

// assertRelationSuspendStatus asserts the relation has a status of
// suspending with the given message.
func (s *modelOfferSuite) assertRelationSuspendStatus(c *tc.C, relUUID, message string) {
	c.Helper()
	var (
		statusID int
		gotMsg   sql.NullString
		updated  sql.NullTime
	)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT relation_status_type_id, message, updated_at
FROM   relation_status
WHERE  relation_uuid = $1
`, relUUID).Scan(&statusID, &gotMsg, &updated)
	})
	c.Assert(err, tc.ErrorIsNil)

	expectedStatusID := tc.Must1(c, domainstatus.EncodeRelationStatus,
		domainstatus.RelationStatusTypeSuspending)
	c.Check(statusID, tc.Equals, expectedStatusID)
	c.Check(gotMsg.String, tc.Equals, message)
	c.Check(updated.Valid, tc.IsTrue)
}

// assertNoRelationStatus asserts the relation has no status row.
func (s *modelOfferSuite) assertNoRelationStatus(c *tc.C, relUUID string) {
	c.Helper()
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   relation_status
WHERE  relation_uuid = $1
`, relUUID).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *modelOfferSuite) TestSuspendOfferConnectionsForUser(c *tc.C) {
	// Arrange
	offerUUID := s.addOffer(c, "test-offer", nil).String()

	// simon's live relation against the offer, with an existing
	// status row that must be overwritten.
	relLive := s.addSuspensionConnection(c, offerUUID, "simon")
	s.query(c, `
INSERT INTO relation_status (relation_uuid, relation_status_type_id, message, updated_at)
VALUES ($1, '1', 'joined', '2025-06-15T10:30:00Z')`, relLive.String())

	// simon's relation that is already suspended, it must be skipped.
	relAlready := s.addSuspensionConnection(c, offerUUID, "simon")
	s.query(c, `
UPDATE relation SET suspended = TRUE, suspended_reason = 'previous' WHERE uuid = $1`,
		relAlready.String())

	// another user's relation against the same offer, it must be left
	// untouched.
	relOtherUser := s.addSuspensionConnection(c, offerUUID, "other")

	// simon's relation against another offer, it must be left
	// untouched.
	otherOfferUUID := s.addOffer(c, "other-offer", nil).String()
	relOtherOffer := s.addSuspensionConnection(c, otherOfferUUID, "simon")

	// Act
	err := s.state.SuspendOfferConnectionsForUser(
		c.Context(), offerUUID, "simon", "offer access revoked",
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)

	suspended, reason := s.readRelationSuspension(c, relLive.String())
	c.Check(suspended, tc.IsTrue)
	c.Check(reason, tc.Equals, "offer access revoked")
	s.assertRelationSuspendStatus(c, relLive.String(), "offer access revoked")

	suspended, reason = s.readRelationSuspension(c, relAlready.String())
	c.Check(suspended, tc.IsTrue)
	c.Check(reason, tc.Equals, "previous")
	s.assertNoRelationStatus(c, relAlready.String())

	suspended, reason = s.readRelationSuspension(c, relOtherUser.String())
	c.Check(suspended, tc.IsFalse)
	c.Check(reason, tc.Equals, "")
	s.assertNoRelationStatus(c, relOtherUser.String())

	suspended, reason = s.readRelationSuspension(c, relOtherOffer.String())
	c.Check(suspended, tc.IsFalse)
	c.Check(reason, tc.Equals, "")
	s.assertNoRelationStatus(c, relOtherOffer.String())
}

func (s *modelOfferSuite) TestSuspendOfferConnectionsForUserNoConnections(c *tc.C) {
	// Arrange: an offer with no connections.
	offerUUID := s.addOffer(c, "test-offer", nil).String()
	relUUID := s.addRelation(c)

	// Act
	err := s.state.SuspendOfferConnectionsForUser(
		c.Context(), offerUUID, "simon", "offer access revoked",
	)

	// Assert: no error and the relation is left untouched.
	c.Assert(err, tc.ErrorIsNil)
	suspended, reason := s.readRelationSuspension(c, relUUID.String())
	c.Check(suspended, tc.IsFalse)
	c.Check(reason, tc.Equals, "")
}

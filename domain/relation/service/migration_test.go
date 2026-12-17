// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corerelation "github.com/juju/juju/core/relation"
	corerelationtesting "github.com/juju/juju/core/relation/testing"
	coreunit "github.com/juju/juju/core/unit"
	coreunittesting "github.com/juju/juju/core/unit/testing"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/relation"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	"github.com/juju/juju/domain/relation/internal"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/testhelpers"
)

type migrationServiceSuite struct {
	testhelpers.IsolationSuite

	state   *MockMigrationState
	service *MigrationService
}

func TestMigrationServiceSuite(t *testing.T) {
	tc.Run(t, &migrationServiceSuite{})
}

func (s *migrationServiceSuite) TestImportRelations(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key1 := corerelationtesting.GenNewKey(c, "ubuntu:peer")
	ep1 := key1.EndpointIdentifiers()
	key2 := corerelationtesting.GenNewKey(c, "ubuntu:juju-info ntp:juju-info")
	ep2 := key2.EndpointIdentifiers()

	args := relation.ImportRelationsArgs{
		{
			UUID:  tc.Must(c, corerelation.NewUUID),
			ID:    7,
			Key:   key1,
			Scope: charm.ScopeContainer,
			Endpoints: []relation.ImportEndpoint{
				{
					ApplicationName:     ep1[0].ApplicationName,
					EndpointName:        ep1[0].EndpointName,
					ApplicationSettings: map[string]any{"five": "six"},
					UnitSettings: map[string]map[string]any{
						"ubuntu/0": {"one": "two"},
					},
				},
			},
		}, {
			UUID:  tc.Must(c, corerelation.NewUUID),
			ID:    8,
			Key:   key2,
			Scope: charm.ScopeGlobal,
			Endpoints: []relation.ImportEndpoint{
				{
					ApplicationName:     ep2[0].ApplicationName,
					EndpointName:        ep2[0].EndpointName,
					ApplicationSettings: map[string]any{"foo": "six"},
					UnitSettings: map[string]map[string]any{
						"ubuntu/0": {"test": "two"},
					},
				}, {
					ApplicationName:     ep2[1].ApplicationName,
					EndpointName:        ep2[1].EndpointName,
					ApplicationSettings: map[string]any{"three": "four"},
					UnitSettings: map[string]map[string]any{
						"ntp/0": {"seven": "six"},
					},
				},
			},
		},
	}

	peerRelUUID := args[0].UUID
	relUUID := args[1].UUID

	s.expectImportPeerRelation(peerRelUUID, ep1[0], uint64(7), charm.ScopeContainer)
	s.expectImportRelation(relUUID, ep2[0], ep2[1], uint64(8), charm.ScopeGlobal)
	app1ID := s.expectGetApplicationUUIDByName(c, args[0].Endpoints[0].ApplicationName)
	app2ID := s.expectGetApplicationUUIDByName(c, args[1].Endpoints[0].ApplicationName)
	app3ID := s.expectGetApplicationUUIDByName(c, args[1].Endpoints[1].ApplicationName)
	s.expectSetRelationApplicationSettings(peerRelUUID, app1ID, args[0].Endpoints[0].ApplicationSettings)
	s.expectSetRelationApplicationSettings(relUUID, app2ID, args[1].Endpoints[0].ApplicationSettings)
	s.expectSetRelationApplicationSettings(relUUID, app3ID, args[1].Endpoints[1].ApplicationSettings)
	settings := args[0].Endpoints[0].UnitSettings["ubuntu/0"]
	s.expectEnterScope(peerRelUUID, coreunittesting.GenNewName(c, "ubuntu/0"), settings)
	settings = args[1].Endpoints[0].UnitSettings["ubuntu/0"]
	s.expectEnterScope(relUUID, coreunittesting.GenNewName(c, "ubuntu/0"), settings)
	settings = args[1].Endpoints[1].UnitSettings["ntp/0"]
	s.expectEnterScope(relUUID, coreunittesting.GenNewName(c, "ntp/0"), settings)

	// Act
	err := s.service.ImportRelations(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnits(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	args := relation.ImportRelationSettingsAndUnitsArgs{
		{
			UUID: relUUID,
			Key:  key,
			Endpoints: []relation.ImportEndpoint{
				{
					ApplicationName:     ep[0].ApplicationName,
					EndpointName:        ep[0].EndpointName,
					ApplicationSettings: map[string]any{"password": "keep-me"},
				}, {
					ApplicationName:     ep[1].ApplicationName,
					EndpointName:        ep[1].EndpointName,
					ConsumerProxy:       true,
					ApplicationSettings: map[string]any{"database": "keep-me-too"},
					UnitSettings: map[string]map[string]any{
						"remote-13ea/0": {"request": "keep-unit-data"},
					},
				},
			},
		},
	}

	s.expectGetRelationEndpoints(relUUID, ep)
	app1ID := s.expectGetApplicationUUIDByName(c, args[0].Endpoints[0].ApplicationName)
	app2ID := s.expectGetApplicationUUIDByName(c, args[0].Endpoints[1].ApplicationName)
	s.expectSetRelationApplicationSettings(relUUID, app1ID, args[0].Endpoints[0].ApplicationSettings)
	s.expectSetRelationApplicationSettings(relUUID, app2ID, args[0].Endpoints[1].ApplicationSettings)
	s.expectEnterScope(relUUID, coreunittesting.GenNewName(c, "remote-13ea/0"), args[0].Endpoints[1].UnitSettings["remote-13ea/0"])

	// The relation is not created by ImportConsumerProxyRelationSettingsAndUnits,
	// it already exists.
	s.state.EXPECT().ImportRelation(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
	s.state.EXPECT().ImportPeerRelation(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsInvalidUUID(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: "not-a-uuid",
		Key:  key,
	}})

	// Assert
	c.Assert(err, tc.ErrorMatches, "validating relation UUID:.*")
}

// The key is validated before the relation is located, so an invalid key
// fails the import even when the relation exists.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsInvalidKey(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: tc.Must(c, corerelation.NewUUID),
		Key:  corerelation.Key{},
	}})

	// Assert
	c.Assert(err, tc.ErrorMatches, "validating relation key:.*")
}

// The relations of remote application consumers are created by the cross
// model relation import, so a relation that does not exist is an ordering
// error rather than a missing relation to create.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsRelationNotFound(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	relUUID := tc.Must(c, corerelation.NewUUID)

	s.state.EXPECT().GetRelationEndpoints(gomock.Any(), relUUID.String()).
		Return(nil, relationerrors.RelationNotFound)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
	}})

	// Assert
	c.Assert(err, tc.ErrorMatches, ".*relation.*not found.*created by the cross model relation import.*")
}

// The key of the located relation is checked against the key of the
// argument, so a token pointing at another relation fails the import
// instead of attaching the data to it.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsKeyMismatch(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	otherKey := corerelationtesting.GenNewKey(c, "mysql:db mediawiki:db")
	relUUID := tc.Must(c, corerelation.NewUUID)

	s.expectGetRelationEndpoints(relUUID, otherKey.EndpointIdentifiers())

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
	}})

	// Assert
	c.Assert(err, tc.ErrorMatches, `relation ".*" has key "mysql:db mediawiki:db", not "wordpress:db remote-13ea:db"`)
}

// An additional offer connection of a legacy consumer proxy is represented
// in the model by a freshly named synthetic application. The consumer proxy
// endpoint is matched with the endpoint of the relation by endpoint name, so
// its application settings are written against the synthetic application,
// and the settings of its units are re-keyed onto the synthetic units of
// that application.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsRenamedProxy(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	renamedEp := corerelationtesting.GenNewKey(c, "wordpress:db remote-f00d:db").EndpointIdentifiers()

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName:     ep[0].ApplicationName,
			EndpointName:        ep[0].EndpointName,
			ApplicationSettings: map[string]any{"password": "keep-me"},
		}, {
			ApplicationName:     ep[1].ApplicationName,
			EndpointName:        ep[1].EndpointName,
			ConsumerProxy:       true,
			ApplicationSettings: map[string]any{"database": "keep-me-too"},
			UnitSettings: map[string]map[string]any{
				"remote-13ea/0": {"request": "keep-unit-data"},
			},
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, renamedEp)
	app1ID := s.expectGetApplicationUUIDByName(c, "wordpress")
	app2ID := s.expectGetApplicationUUIDByName(c, "remote-f00d")
	s.expectSetRelationApplicationSettings(relUUID, app1ID, args[0].Endpoints[0].ApplicationSettings)
	s.expectSetRelationApplicationSettings(relUUID, app2ID, args[0].Endpoints[1].ApplicationSettings)
	s.expectEnterScope(relUUID, coreunittesting.GenNewName(c, "remote-f00d/0"),
		args[0].Endpoints[1].UnitSettings["remote-13ea/0"])

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsFewerEndpoints(c *tc.C) {
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	relUUID := tc.Must(c, corerelation.NewUUID)
	s.expectGetRelationEndpoints(relUUID, key.EndpointIdentifiers())

	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: "wordpress",
			EndpointName:    "db",
		}},
	}})
	c.Assert(err, tc.ErrorMatches,
		`relation ".*" has key "wordpress:db remote-13ea:db", not "wordpress:db remote-13ea:db"`)
}

func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsMoreEndpoints(c *tc.C) {
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	relUUID := tc.Must(c, corerelation.NewUUID)
	s.expectGetRelationEndpoints(relUUID, key.EndpointIdentifiers())

	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: "wordpress",
			EndpointName:    "db",
		}, {
			ApplicationName: "remote-13ea",
			EndpointName:    "db",
			ConsumerProxy:   true,
		}, {
			ApplicationName: "remote-cafe",
			EndpointName:    "db",
			ConsumerProxy:   true,
		}},
	}})
	c.Assert(err, tc.ErrorMatches,
		`relation ".*" has key "wordpress:db remote-13ea:db", not "wordpress:db remote-13ea:db"`)
}

func (s *migrationServiceSuite) TestMatchConsumerProxyEndpointsPrefersExactMatch(c *tc.C) {
	// Exercise the matcher with multiple proxy candidates and an exact
	// anchor. The renamed candidate is scanned before the exact one.
	endpoints := []relation.Endpoint{{
		ApplicationName: "remote-f00d", Name: "db",
	}, {
		ApplicationName: "remote-13ea", Name: "db",
	}, {
		ApplicationName: "wordpress", Name: "db",
	}}
	arg := relation.ImportRelationSettingsAndUnitsArg{
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: "remote-13ea", EndpointName: "db", ConsumerProxy: true,
		}, {
			ApplicationName: "remote-f00d", EndpointName: "db", ConsumerProxy: true,
		}, {
			ApplicationName: "wordpress", EndpointName: "db",
		}},
	}

	resolved, err := matchConsumerProxyEndpoints(arg, endpoints)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resolved, tc.DeepEquals, []relation.Endpoint{endpoints[1], endpoints[0], endpoints[2]})
}

func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsInvalidProxyUnitName(c *tc.C) {
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	renamedKey := corerelationtesting.GenNewKey(c, "wordpress:db remote-f00d:db")
	relUUID := tc.Must(c, corerelation.NewUUID)
	s.expectGetRelationEndpoints(relUUID, renamedKey.EndpointIdentifiers())
	s.expectGetApplicationUUIDByName(c, "remote-f00d")

	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: "remote-13ea",
			EndpointName:    "db",
			ConsumerProxy:   true,
			UnitSettings: map[string]map[string]any{
				"remote-13ea": {"request": "keep-unit-data"},
			},
		}, {
			ApplicationName: "wordpress",
			EndpointName:    "db",
		}},
	}})
	c.Assert(err, tc.ErrorMatches,
		`importing "remote-13ea" endpoint data for relation ".*": rewriting unit settings of "remote-13ea" onto "remote-f00d": parsing unit name "remote-13ea": invalid unit name: "remote-13ea"`)
}

// A consumer proxy endpoint whose name matches no endpoint of the relation
// fails the import: the relation found by UUID is not the relation the data
// was exported for.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsProxyEndpointNotFound(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	otherEp := corerelationtesting.GenNewKey(c, "wordpress:db remote-f00d:db2").EndpointIdentifiers()

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: ep[0].ApplicationName,
			EndpointName:    ep[0].EndpointName,
		}, {
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
			ConsumerProxy:   true,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, otherEp)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorMatches,
		`relation ".*" has key "wordpress:db remote-f00d:db2", not "wordpress:db remote-13ea:db"`)
}

// An endpoint that is not a consumer proxy must match an endpoint of the
// relation exactly: the relation keeps the identity of the source model for
// every application but the renamed synthetic one, so a different
// application means the relation found by UUID is not the relation the data
// was exported for.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsOffererMismatch(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	otherEp := corerelationtesting.GenNewKey(c, "postgresql:db remote-13ea:db").EndpointIdentifiers()

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: ep[0].ApplicationName,
			EndpointName:    ep[0].EndpointName,
		}, {
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
			ConsumerProxy:   true,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, otherEp)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorMatches,
		`relation ".*" has key "postgresql:db remote-13ea:db", not "wordpress:db remote-13ea:db"`)
}

// With no endpoint matching exactly, the relation is not anchored by any
// application both the argument and the relation agree on, and the import
// fails rather than attaching the data to a relation it was not exported
// for.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsNoExactMatch(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "remote-13ea:db remote-cafe:db2")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	otherEp := corerelationtesting.GenNewKey(c, "remote-f00d:db remote-beef:db2").EndpointIdentifiers()

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: ep[0].ApplicationName,
			EndpointName:    ep[0].EndpointName,
			ConsumerProxy:   true,
		}, {
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
			ConsumerProxy:   true,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, otherEp)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorMatches,
		`relation ".*" has key "remote-f00d:db remote-beef:db2", not "remote-13ea:db remote-cafe:db2"`)
}

// Any error other than RelationNotFound from the relation lookup surfaces
// unchanged.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsRelationLookupError(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	relUUID := tc.Must(c, corerelation.NewUUID)
	boom := errors.New("boom")

	s.state.EXPECT().GetRelationEndpoints(gomock.Any(), relUUID.String()).
		Return(nil, boom)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
	}})

	// Assert
	c.Assert(err, tc.ErrorIs, boom)
}

// An import that failed part way through is retried, so a unit that is already
// in the relation scope is not an error: it is in scope, with the settings it
// was given when it first entered, which EnterScope records alongside the
// scope membership.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsUnitAlreadyInScope(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	unitSettings := map[string]any{"request": "keep-unit-data"}
	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
			UnitSettings: map[string]map[string]any{
				"remote-13ea/0": unitSettings,
			},
		}, {
			ApplicationName: ep[0].ApplicationName,
			EndpointName:    ep[0].EndpointName,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, ep)
	s.expectGetApplicationUUIDByName(c, ep[1].ApplicationName)
	converted, _ := settingsMap(func(string) {}, unitSettings)
	s.state.EXPECT().EnterScope(gomock.Any(), relUUID,
		coreunittesting.GenNewName(c, "remote-13ea/0"), converted,
		internal.SubordinateUnitStorageArgs{}).
		Return(internal.SubordinateUnitStatusHistoryData{},
			relationerrors.RelationUnitAlreadyExists)

	s.expectGetApplicationUUIDByName(c, ep[0].ApplicationName)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

// Only RelationUnitAlreadyExists is tolerated: any other error from the
// state layer surfaces, so unit data is never dropped silently.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsStateError(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	unitSettings := map[string]any{"request": "keep-unit-data"}
	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
			ApplicationSettings: map[string]any{
				"database": "keep-me-too",
			},
			UnitSettings: map[string]map[string]any{
				"remote-13ea/0": unitSettings,
			},
		}, {
			ApplicationName: ep[0].ApplicationName,
			EndpointName:    ep[0].EndpointName,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, ep)
	appID := s.expectGetApplicationUUIDByName(c, ep[1].ApplicationName)
	s.expectSetRelationApplicationSettings(relUUID, appID, args[0].Endpoints[0].ApplicationSettings)
	converted, _ := settingsMap(func(string) {}, unitSettings)
	s.state.EXPECT().EnterScope(gomock.Any(), relUUID,
		coreunittesting.GenNewName(c, "remote-13ea/0"), converted,
		internal.SubordinateUnitStorageArgs{}).
		Return(internal.SubordinateUnitStatusHistoryData{},
			relationerrors.RelationNotFound)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

// A failure to write the application settings surfaces, so the endpoint
// data is never dropped silently.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsSetSettingsError(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)
	boom := errors.New("boom")

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName:     ep[0].ApplicationName,
			EndpointName:        ep[0].EndpointName,
			ApplicationSettings: map[string]any{"password": "keep-me"},
		}, {
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, ep)
	appID := s.expectGetApplicationUUIDByName(c, ep[0].ApplicationName)
	appSettings, err := settingsMap(func(string) {}, args[0].Endpoints[0].ApplicationSettings)
	c.Assert(err, tc.ErrorIsNil)
	s.state.EXPECT().SetRelationApplicationSettings(gomock.Any(), relUUID, appID, appSettings).
		Return(boom)

	// Act
	err = s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, boom)
}

// An application that does not exist is reported rather than silently
// dropping the endpoint data.
func (s *migrationServiceSuite) TestImportConsumerProxyRelationSettingsAndUnitsApplicationNotFound(c *tc.C) {
	// Arrange
	defer s.setupMocks(c).Finish()
	key := corerelationtesting.GenNewKey(c, "wordpress:db remote-13ea:db")
	ep := key.EndpointIdentifiers()
	relUUID := tc.Must(c, corerelation.NewUUID)

	args := relation.ImportRelationSettingsAndUnitsArgs{{
		UUID: relUUID,
		Key:  key,
		Endpoints: []relation.ImportEndpoint{{
			ApplicationName:     ep[0].ApplicationName,
			EndpointName:        ep[0].EndpointName,
			ApplicationSettings: map[string]any{"password": "keep-me"},
		}, {
			ApplicationName: ep[1].ApplicationName,
			EndpointName:    ep[1].EndpointName,
		}},
	}}

	s.expectGetRelationEndpoints(relUUID, ep)
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), ep[0].ApplicationName).
		Return("", applicationerrors.ApplicationNotFound)

	// Act
	err := s.service.ImportConsumerProxyRelationSettingsAndUnits(c.Context(), args)

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *migrationServiceSuite) TestImportEndpointDataWithoutApplicationSettings(c *tc.C) {
	defer s.setupMocks(c).Finish()
	relUUID := corerelationtesting.GenRelationUUID(c)
	appID := tc.Must(c, coreapplication.NewUUID)
	unitSettings := map[string]map[string]any{
		"ubuntu/0": {"key": "value"},
		"ubuntu/1": {},
	}

	s.state.EXPECT().SetRelationApplicationSettings(
		gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).Times(0)
	for _, appSettings := range []map[string]any{
		nil,
		{},
		{"deleted": ""},
	} {
		for unitName, settings := range unitSettings {
			s.expectEnterScope(relUUID, coreunit.Name(unitName), settings)
		}
		err := s.service.importEndpointData(
			c.Context(), relUUID, appID, "ubuntu", appSettings, unitSettings,
		)
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *migrationServiceSuite) TestExportRelations(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Arrange:
	s.state.EXPECT().ExportRelations(gomock.Any()).Return([]relation.ExportRelation{{
		Endpoints: []relation.ExportEndpoint{{
			ApplicationName: "app1",
			Name:            "ep1",
			Role:            charm.RoleRequirer,
		}, {
			ApplicationName: "app2",
			Name:            "ep2",
			Role:            charm.RoleProvider,
		}},
	}}, nil)

	// Act:
	relations, err := s.service.ExportRelations(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(relations, tc.DeepEquals, []relation.ExportRelation{{
		Endpoints: []relation.ExportEndpoint{{
			ApplicationName: "app1",
			Name:            "ep1",
			Role:            charm.RoleRequirer,
		}, {
			ApplicationName: "app2",
			Name:            "ep2",
			Role:            charm.RoleProvider,
		}},
		Key: corerelationtesting.GenNewKey(c, "app1:ep1 app2:ep2"),
	}})
}

func (s *migrationServiceSuite) TestExportRelationsStateError(c *tc.C) {
	defer s.setupMocks(c).Finish()
	// Arrange:
	boom := errors.New("boom")
	s.state.EXPECT().ExportRelations(gomock.Any()).Return(nil, boom)

	// Act:
	_, err := s.service.ExportRelations(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIs, boom)
}

func (s *migrationServiceSuite) TestImportNoEmptySettingsValues(c *tc.C) {
	// Arrange
	in := map[string]any{
		"one":   "two",
		"three": "",
	}
	expected := map[string]string{
		"one": "two",
	}

	// Act
	obtained, err := settingsMap(func(string) {}, in)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtained, tc.DeepEquals, expected)
}

func (s *migrationServiceSuite) TestImportSettingsValuesMustBeStrings(c *tc.C) {
	// Arrange
	in := map[string]any{
		"one":   "two",
		"three": map[string]string{"foo": "bar"},
	}

	// Act
	_, err := settingsMap(func(string) {}, in)

	// Assert
	c.Assert(err, tc.ErrorMatches, ".* not a string")
}

func (s *migrationServiceSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)

	s.state = NewMockMigrationState(ctrl)

	s.service = NewMigrationService(s.state, loggertesting.WrapCheckLog(c))

	return ctrl
}

func (s *migrationServiceSuite) expectImportPeerRelation(
	relUUID corerelation.UUID,
	endpoint corerelation.EndpointIdentifier,
	id uint64,
	scope charm.RelationScope,
) {
	s.state.EXPECT().ImportPeerRelation(gomock.Any(), relUUID.String(), endpoint, id, scope).Return(nil)
}

func (s *migrationServiceSuite) expectImportRelation(
	relUUID corerelation.UUID,
	ep2, ep3 corerelation.EndpointIdentifier,
	id uint64,
	scope charm.RelationScope,
) {
	s.state.EXPECT().ImportRelation(gomock.Any(), relUUID.String(), ep2, ep3, id, scope).Return(nil)
}

func (s *migrationServiceSuite) expectGetApplicationUUIDByName(c *tc.C, name string) coreapplication.UUID {
	appID := tc.Must(c, coreapplication.NewUUID)
	s.state.EXPECT().GetApplicationUUIDByName(gomock.Any(), name).Return(appID, nil)
	return appID
}

func (s *migrationServiceSuite) expectSetRelationApplicationSettings(
	uuid corerelation.UUID,
	id coreapplication.UUID,
	settings map[string]any,
) {
	appSettings, _ := settingsMap(func(string) {}, settings)
	s.state.EXPECT().SetRelationApplicationSettings(gomock.Any(), uuid, id, appSettings).Return(nil)
}

func (s *migrationServiceSuite) expectGetRelationEndpoints(
	relUUID corerelation.UUID,
	eps []corerelation.EndpointIdentifier,
) {
	endpoints := make([]relation.Endpoint, len(eps))
	for i, ep := range eps {
		endpoints[i] = relation.Endpoint{
			ApplicationName: ep.ApplicationName,
			Relation: charm.Relation{
				Name: ep.EndpointName,
				Role: ep.Role,
			},
		}
	}
	s.state.EXPECT().GetRelationEndpoints(gomock.Any(), relUUID.String()).Return(endpoints, nil)
}

func (s *migrationServiceSuite) expectEnterScope(
	uuid corerelation.UUID,
	name coreunit.Name,
	settings map[string]any,
) {
	unitSettings, _ := settingsMap(func(string) {}, settings)
	data := internal.SubordinateUnitStatusHistoryData{}
	s.state.EXPECT().EnterScope(gomock.Any(), uuid, name, unitSettings, internal.SubordinateUnitStorageArgs{}).Return(data, nil)
}

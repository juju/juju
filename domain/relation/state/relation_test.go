// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/collections/transform"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	corecharmtesting "github.com/juju/juju/core/charm/testing"
	coreerrors "github.com/juju/juju/core/errors"
	corelife "github.com/juju/juju/core/life"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/quota"
	corerelation "github.com/juju/juju/core/relation"
	corerelationtesting "github.com/juju/juju/core/relation/testing"
	corestatus "github.com/juju/juju/core/status"
	coreunit "github.com/juju/juju/core/unit"
	coreunittesting "github.com/juju/juju/core/unit/testing"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/domain/life"
	domainrelation "github.com/juju/juju/domain/relation"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	"github.com/juju/juju/domain/relation/internal"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/uuid"
)

// addRelationSuite is a test suite dedicated to check functionalities
// related to adding relation.
// It extends baseRelationSuite to leverage common setup and utility methods
// for relation-related testing and provides more builder dedicated for this
// specific context.
type addRelationSuite struct {
	baseRelationSuite

	// charmByApp maps application UUIDs to their associated charm IDs for quick
	// lookup during tests.
	charmByApp map[coreapplication.UUID]corecharm.ID
}

func TestAddRelationSuite(t *testing.T) {
	tc.Run(t, &addRelationSuite{})
}

func (s *addRelationSuite) SetUpTest(c *tc.C) {
	s.baseRelationSuite.SetUpTest(c)
	s.charmByApp = make(map[coreapplication.UUID]corecharm.ID)
}

func (s *addRelationSuite) TestAddRelation(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	epUUID1 := s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	epUUID2 := s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)
	epUUID3 := s.addApplicationEndpointFromRelation(c, appUUID2, relProvider)
	epUUID4 := s.addApplicationEndpointFromRelation(c, appUUID1, relRequirer)

	// Act
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error while inserting the first relation: %s",
		errors.ErrorStack(err)))
	ep3, ep4, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "req",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "prov",
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error while inserting the second relation: %s",
		errors.ErrorStack(err)))

	// Assert
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-1",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-2",
		Relation:        relRequirer,
	})
	c.Check(ep3, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-1",
		Relation:        relRequirer,
	})
	c.Check(ep4, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-2",
		Relation:        relProvider,
	})
	epUUIDsByRelID := s.fetchAllEndpointUUIDsByRelationIDs(c)
	c.Check(epUUIDsByRelID, tc.HasLen, 2)
	c.Check(epUUIDsByRelID[0], tc.SameContents, []corerelation.EndpointUUID{epUUID1, epUUID2},
		tc.Commentf("full map: %v", epUUIDsByRelID))
	c.Check(epUUIDsByRelID[1], tc.SameContents, []corerelation.EndpointUUID{epUUID3, epUUID4},
		tc.Commentf("full map: %v", epUUIDsByRelID))

	// check all relation have a status
	statuses := s.fetchAllRelationStatusesOrderByRelationIDs(c)
	c.Check(statuses, tc.DeepEquals, []corestatus.Status{corestatus.Joining, corestatus.Joining},
		tc.Commentf("all relations should have the same starting status: %q", corestatus.Joining))

}

func (s *addRelationSuite) TestAddRelationSubordinate(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeContainer,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeContainer,
	}
	channel := corebase.Channel{
		Track: "20.04",
		Risk:  "stable",
	}
	appUUID1 := s.addSubordinateApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationPlatform(c, appUUID1, channel)
	s.addApplicationPlatform(c, appUUID2, channel)
	epUUID1 := s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	epUUID2 := s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)

	// Act
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-1",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-2",
		Relation:        relRequirer,
	})
	epUUIDsByRelID := s.fetchAllEndpointUUIDsByRelationIDs(c)
	c.Check(epUUIDsByRelID, tc.HasLen, 1)
	c.Check(epUUIDsByRelID[0], tc.SameContents, []corerelation.EndpointUUID{epUUID1, epUUID2},
		tc.Commentf("full map: %v", epUUIDsByRelID))

	// check all relation have a status
	statuses := s.fetchAllRelationStatusesOrderByRelationIDs(c)
	c.Check(statuses, tc.DeepEquals, []corestatus.Status{corestatus.Joining},
		tc.Commentf("all relations should have the same starting status: %q", corestatus.Joining))
}

func (s *addRelationSuite) TestAddRelationSubordinateNotCompatible(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeContainer,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	channel1 := corebase.Channel{
		Track: "20.04",
		Risk:  "stable",
	}
	channel2 := corebase.Channel{
		Track: "22.04",
		Risk:  "stable",
	}
	appUUID1 := s.addSubordinateApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationPlatform(c, appUUID1, channel1)
	s.addApplicationPlatform(c, appUUID2, channel2)
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.CompatibleEndpointsNotFound)
}

func (s *addRelationSuite) TestAddRelationErrorInfersEndpoint(c *tc.C) {
	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationEndpointNotFound)
}

func (s *addRelationSuite) TestAddRelationErrorAlreadyExists(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error while inserting the first relation: %s",
		errors.ErrorStack(err)))
	_, _, err = s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationAlreadyExists)
}

func (s *addRelationSuite) TestAddRelationErrorCandidateIsPeer(c *tc.C) {
	// Arrange
	relPeer := charm.Relation{
		Name:  "peer",
		Role:  charm.RolePeer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application")
	s.addApplicationEndpointFromRelation(c, appUUID1, relPeer)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application",
		EndpointName:    "peer",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application",
		EndpointName:    "peer",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.CompatibleEndpointsNotFound)
}

func (s *addRelationSuite) TestAddRelationErrorNotAliveFirstApp(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)
	s.setLife(c, "application", appUUID1.String(), life.Dying)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive, tc.Commentf("(Assert) %s",
		errors.ErrorStack(err)))
}

func (s *addRelationSuite) TestAddRelationErrorNotAliveSecond(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)
	s.setLife(c, "application", appUUID2.String(), life.Dying)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive, tc.Commentf("(Assert) %s",
		errors.ErrorStack(err)))
}

func (s *addRelationSuite) TestAddRelationErrorDyingRemoteApplicationOfferer(c *tc.C) {
	remoteRelation := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	localRelation := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	remoteAppUUID := s.addRemoteApplication(c, "remote-app")
	localAppUUID := s.addApplication(c, "local-app")
	s.addApplicationEndpointFromRelation(c, remoteAppUUID, remoteRelation)
	s.addApplicationEndpointFromRelation(c, localAppUUID, localRelation)
	s.addRemoteApplicationOfferer(c, remoteAppUUID, life.Dying)

	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "local-app",
		EndpointName:    "req",
	})

	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive)
	var count int
	err = s.DB().QueryRow("SELECT COUNT(*) FROM relation").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *addRelationSuite) TestAddRelationErrorDyingSecondRemoteApplicationOfferer(c *tc.C) {
	localRelation := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	remoteRelation := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	localAppUUID := s.addApplication(c, "local-app")
	remoteAppUUID := s.addRemoteApplication(c, "remote-app")
	s.addApplicationEndpointFromRelation(c, localAppUUID, localRelation)
	s.addApplicationEndpointFromRelation(c, remoteAppUUID, remoteRelation)
	s.addRemoteApplicationOfferer(c, remoteAppUUID, life.Dying)

	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "local-app",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app",
		EndpointName:    "req",
	})

	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotAlive)
	var count int
	err = s.DB().QueryRow("SELECT COUNT(*) FROM relation").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *addRelationSuite) TestAddRelationErrorProviderCapacityExceeded(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
		Limit: 1,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	appUUID3 := s.addApplication(c, "application-3")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)
	s.addApplicationEndpointFromRelation(c, appUUID3, relRequirer)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error while inserting the first relation: %s",
		errors.ErrorStack(err)))
	_, _, err = s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-3",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.EndpointQuotaLimitExceeded)
}

func (s *addRelationSuite) TestAddRelationErrorRequirerCapacityExceeded(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
		Limit: 1,
	}
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	appUUID3 := s.addApplication(c, "application-3")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID3, relRequirer)

	// Act
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-3",
		EndpointName:    "req",
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error while inserting the first relation: %s",
		errors.ErrorStack(err)))
	_, _, err = s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-3",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.EndpointQuotaLimitExceeded)
}

func (s *addRelationSuite) TestAddRelationWithCIDRs(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add a remote application (CMR)
	remoteAppUUID := s.addRemoteApplication(c, "remote-app")
	// Add a local application
	localAppUUID := s.addApplication(c, "local-app")

	s.addApplicationEndpointFromRelation(c, remoteAppUUID, relProvider)
	s.addApplicationEndpointFromRelation(c, localAppUUID, relRequirer)

	// Act
	cidrs := []string{"10.0.0.0/8", "192.168.1.0/24"}
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "local-app",
		EndpointName:    "req",
	}, cidrs...)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("unexpected error while adding relation with CIDRs: %s",
		errors.ErrorStack(err)))

	// Assert
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "remote-app",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "local-app",
		Relation:        relRequirer,
	})

	// Verify CIDRs were stored
	storedCIDRs := s.fetchRelationNetworkEgress(c)
	c.Check(storedCIDRs, tc.HasLen, 1, tc.Commentf("expected one relation with egress"))
	c.Check(storedCIDRs[0], tc.SameContents, cidrs, tc.Commentf("CIDRs should match"))
}

func (s *addRelationSuite) TestAddRelationWithCIDRsNonCMRFails(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add two local applications (not CMR)
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)

	// Act - try to add CIDRs to a non-CMR relation
	cidrs := []string{"10.0.0.0/8"}
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	}, cidrs...)

	// Assert
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported, tc.Commentf("should fail when adding CIDRs to non-CMR relation"))
}

func (s *addRelationSuite) TestAddRelationBothEndpointsRemoteFails(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add two remote applications (both CMR)
	remoteAppUUID1 := s.addRemoteApplication(c, "remote-app-1")
	remoteAppUUID2 := s.addRemoteApplication(c, "remote-app-2")

	s.addApplicationEndpointFromRelation(c, remoteAppUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, remoteAppUUID2, relRequirer)

	// Act - try to add relation between two remote applications
	_, _, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.BothEndpointsRemote,
		tc.Commentf("should fail when both endpoints are remote applications"))
}

func (s *addRelationSuite) TestAddRelationFirstEndpointRemoteSucceeds(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add a remote application and a local application
	remoteAppUUID := s.addRemoteApplication(c, "remote-app")
	localAppUUID := s.addApplication(c, "local-app")
	s.addRemoteApplicationOfferer(c, remoteAppUUID, life.Alive)

	s.addApplicationEndpointFromRelation(c, remoteAppUUID, relProvider)
	s.addApplicationEndpointFromRelation(c, localAppUUID, relRequirer)

	// Act - add relation with first endpoint remote
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "local-app",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil,
		tc.Commentf("should succeed when first endpoint is remote and second is local"))
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "remote-app",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "local-app",
		Relation:        relRequirer,
	})
}

func (s *addRelationSuite) TestAddRelationSecondEndpointRemoteSucceeds(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add a local application and a remote application
	localAppUUID := s.addApplication(c, "local-app")
	remoteAppUUID := s.addRemoteApplication(c, "remote-app")

	s.addApplicationEndpointFromRelation(c, localAppUUID, relProvider)
	s.addApplicationEndpointFromRelation(c, remoteAppUUID, relRequirer)

	// Act - add relation with second endpoint remote
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "local-app",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "remote-app",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil,
		tc.Commentf("should succeed when first endpoint is local and second is remote"))
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "local-app",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "remote-app",
		Relation:        relRequirer,
	})
}

func (s *addRelationSuite) TestAddRelationBothEndpointsLocalSucceeds(c *tc.C) {
	// Arrange
	relProvider := charm.Relation{
		Name:  "prov",
		Role:  charm.RoleProvider,
		Scope: charm.ScopeGlobal,
	}
	relRequirer := charm.Relation{
		Name:  "req",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	}
	// Add two local applications (not CMR)
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")

	s.addApplicationEndpointFromRelation(c, appUUID1, relProvider)
	s.addApplicationEndpointFromRelation(c, appUUID2, relRequirer)

	// Act - add relation between two local applications
	ep1, ep2, err := s.state.AddRelation(c.Context(), domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-1",
		EndpointName:    "prov",
	}, domainrelation.CandidateEndpointIdentifier{
		ApplicationName: "application-2",
		EndpointName:    "req",
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil,
		tc.Commentf("should succeed when both endpoints are local applications"))
	c.Check(ep1, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-1",
		Relation:        relProvider,
	})
	c.Check(ep2, tc.Equals, domainrelation.Endpoint{
		ApplicationName: "application-2",
		Relation:        relRequirer,
	})
}

func (s *addRelationSuite) TestInferEndpoints(c *tc.C) {
	// Arrange:
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) cannot get the DB: %s", errors.ErrorStack(err)))

	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	appUUID3 := s.addApplication(c, "application-3")
	appSubUUID := s.addSubordinateApplication(c, "application-sub")

	// Create endpoints on applications:
	uuids := map[string]corerelation.EndpointUUID{
		// - Application 1: (all are providers)
		//   - interface: unique / name: whatever
		//   - interface: duplicated / name: pickme
		//   - interface: duplicated / name: filler
		"application-1:whatever": s.addApplicationEndpoint(c, appUUID1, "whatever", charm.RoleProvider, "unique"),
		"application-1:pickme": s.addApplicationEndpoint(c, appUUID1, "pickme", charm.RoleProvider,
			"duplicated"),
		"application-1:filler": s.addApplicationEndpoint(c, appUUID1, "filler", charm.RoleProvider,
			"duplicated"),
		// - Application 2: (all are requirers)
		//   - interface: unique / name: whatever
		//   - interface: duplicated / name: pickme
		//   - interface: duplicated / name: filler
		"application-2:whatever": s.addApplicationEndpoint(c, appUUID2, "whatever", charm.RoleRequirer, "unique"),
		"application-2:pickme": s.addApplicationEndpoint(c, appUUID2, "pickme", charm.RoleRequirer,
			"duplicated"),
		"application-2:filler": s.addApplicationEndpoint(c, appUUID2, "filler", charm.RoleRequirer,
			"duplicated"),
		// - Application 3: (all are requirers)
		//   - interface: unique / name: whatever
		"application-3:whatever": s.addApplicationEndpoint(c, appUUID3, "whatever", charm.RoleRequirer, "unique"),
		// - Application Sub: provider on Container scope
		"application-sub:whatever": s.addApplicationEndpointFromRelation(c, appSubUUID, charm.Relation{
			Name:      "whatever",
			Role:      charm.RoleProvider,
			Interface: "unique",
			Scope:     charm.ScopeContainer,
		}),
	}

	cases := []struct {
		description          string
		input1, input2       string
		expected1, expected2 string
	}{
		{
			description: "fully qualified",
			input1:      "application-1:pickme",
			input2:      "application-2:pickme",
			expected1:   "application-1:pickme",
			expected2:   "application-2:pickme",
		}, {
			description: "first identifier not fully qualified",
			input1:      "application-1",
			input2:      "application-2:whatever",
			expected1:   "application-1:whatever",
			expected2:   "application-2:whatever",
		}, {
			description: "second identifier not fully qualified",
			input1:      "application-1:whatever",
			input2:      "application-2",
			expected1:   "application-1:whatever",
			expected2:   "application-2:whatever",
		}, {
			description: "both identifier not fully qualified",
			input1:      "application-1",
			input2:      "application-3",
			expected1:   "application-1:whatever",
			expected2:   "application-3:whatever",
		}, {
			description: "both identifier not fully qualified, but one is subordinate",
			input1:      "application-sub",
			input2:      "application-3",
			expected1:   "application-sub:whatever",
			expected2:   "application-3:whatever",
		},
	}

	for i, testCase := range cases {
		identifier1 := s.newEndpointIdentifier(c, testCase.input1)
		identifier2 := s.newEndpointIdentifier(c, testCase.input2)

		// Act
		var uuid1, uuid2 corerelation.EndpointUUID
		err := db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
			ep1, ep2, err := s.state.inferEndpoints(ctx, tx, identifier1, identifier2)
			uuid1 = ep1.ApplicationEndpointUUID
			uuid2 = ep2.ApplicationEndpointUUID
			return err
		})

		// Assert
		c.Logf("test %d of %d: %s", i+1, len(cases), testCase.description)
		if c.Check(err, tc.ErrorIsNil, tc.Commentf("(Assert) %s: unexpected error: %s", testCase.description,
			errors.ErrorStack(err))) {
			c.Check(uuid1, tc.Equals, uuids[testCase.expected1], tc.Commentf("(Assert) %s", testCase.description))
			c.Check(uuid2, tc.Equals, uuids[testCase.expected2], tc.Commentf("(Assert) %s", testCase.description))
		}
	}
}

func (s *addRelationSuite) TestInferEndpointsError(c *tc.C) {
	// Arrange:
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) cannot get the DB: %s", errors.ErrorStack(err)))

	// Create endpoints on applications:
	appUUID1 := s.addApplication(c, "application-1")
	appUUID2 := s.addApplication(c, "application-2")
	appUUID3 := s.addApplication(c, "application-3")

	// - Application 1: name == role
	//   - interface: test / name: provider
	//   - interface: test / name: requirer
	//   - interface: test / name: provider-container / scope container
	s.addApplicationEndpoint(c, appUUID1, "provider", charm.RoleProvider, "test")
	s.addApplicationEndpoint(c, appUUID1, "requirer", charm.RoleRequirer, "test")
	s.addApplicationEndpointFromRelation(c, appUUID1, charm.Relation{
		Name:      "provider-container",
		Role:      charm.RoleProvider,
		Interface: "test",
		Scope:     charm.ScopeContainer,
	})

	// - Application 2:  name == role
	//   - interface: test / name: provider
	//   - interface: test / name: requirer
	//   - interface: test / name: peer
	//   - interface: other / name: provider
	s.addApplicationEndpoint(c, appUUID2, "provider", charm.RoleProvider, "test")
	s.addApplicationEndpoint(c, appUUID2, "requirer", charm.RoleRequirer, "test")
	s.addApplicationEndpoint(c, appUUID2, "peer", charm.RolePeer, "test")
	s.addApplicationEndpoint(c, appUUID2, "other-provider", charm.RoleProvider, "other")

	// - Application 3: different interface than other app
	//   - interface: other / name: first-requirer
	//   - interface: other / name: second-requirer
	s.addApplicationEndpoint(c, appUUID3, "first-requirer", charm.RoleRequirer, "other")
	s.addApplicationEndpoint(c, appUUID3, "second-requirer", charm.RoleRequirer, "other")

	cases := []struct {
		description    string
		input1, input2 string
		expectedError  error
	}{
		{
			description:   "provider with provider",
			input1:        "application-1:provider",
			input2:        "application-2:provider",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
		{
			description:   "provider with peer",
			input1:        "application-1:provider",
			input2:        "application-2:peer",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
		{
			description:   "requirer with requirer",
			input1:        "application-1:requirer",
			input2:        "application-2:requirer",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
		{
			description:   "requirer with peer",
			input1:        "application-1:requirer",
			input2:        "application-2:peer",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
		{
			description:   "unknown endpoints application-1",
			input1:        "application-1:oupsy",
			input2:        "application-2:peer",
			expectedError: relationerrors.RelationEndpointNotFound,
		},
		{
			description:   "unknown endpoints application-2",
			input1:        "application-1:provider",
			input2:        "application-2:oupsy",
			expectedError: relationerrors.RelationEndpointNotFound,
		},
		{
			description:   "no matches (no common interface)",
			input1:        "application-1",
			input2:        "application-3",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
		{
			description:   "ambiguous on interface 'other'",
			input1:        "application-2",
			input2:        "application-3",
			expectedError: relationerrors.AmbiguousRelation,
		},
		{
			description:   "possible match, but with one endpoint on container scope",
			input1:        "application-1:provider-container",
			input2:        "application-2:requirer",
			expectedError: relationerrors.CompatibleEndpointsNotFound,
		},
	}

	for i, testCase := range cases {
		identifier1 := s.newEndpointIdentifier(c, testCase.input1)
		identifier2 := s.newEndpointIdentifier(c, testCase.input2)

		// Act
		err := db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
			_, _, err = s.state.inferEndpoints(ctx, tx, identifier1, identifier2)
			return err
		})

		// Assert
		c.Logf("test %d of %d: %s", i+1, len(cases), testCase.description)
		c.Check(err, tc.ErrorIs, testCase.expectedError, tc.Commentf("(Assert) %s", testCase.description))
	}
}

// TestInferEndpointsImplicit checks that an endpoint declared by the charm is
// preferred over the implicit juju-info endpoint when no endpoint name is
// given, and that the implicit endpoint can still be used.
func (s *addRelationSuite) TestInferEndpointsImplicit(c *tc.C) {
	// Arrange:
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	principalUUID := s.addApplication(c, "principal")
	plainUUID := s.addApplication(c, "plain")
	subUUID := s.addSubordinateApplication(c, "sub")

	jujuInfoRequirer := charm.Relation{
		Name:      corerelation.JujuInfo,
		Role:      charm.RoleRequirer,
		Interface: corerelation.JujuInfo,
		Scope:     charm.ScopeContainer,
	}
	uuids := map[string]corerelation.EndpointUUID{
		// - principal: provides cos-agent and the implicit juju-info.
		"principal:cos-agent": s.addApplicationEndpoint(c, principalUUID, "cos-agent", charm.RoleProvider,
			"cos_agent"),
		"principal:juju-info": s.addApplicationEndpoint(c, principalUUID, corerelation.JujuInfo,
			charm.RoleProvider, corerelation.JujuInfo),
		// - plain: provides only the implicit juju-info.
		"plain:juju-info": s.addApplicationEndpoint(c, plainUUID, corerelation.JujuInfo,
			charm.RoleProvider, corerelation.JujuInfo),
		// - sub: requires cos-agent and juju-info, both on container scope.
		"sub:cos-agent": s.addApplicationEndpointFromRelation(c, subUUID, charm.Relation{
			Name:      "cos-agent",
			Role:      charm.RoleRequirer,
			Interface: "cos_agent",
			Scope:     charm.ScopeContainer,
		}),
		"sub:juju-info": s.addApplicationEndpointFromRelation(c, subUUID, jujuInfoRequirer),
	}

	cases := []struct {
		description          string
		input1, input2       string
		expected1, expected2 string
	}{
		{
			description: "explicit endpoint preferred over implicit",
			input1:      "principal",
			input2:      "sub",
			expected1:   "principal:cos-agent",
			expected2:   "sub:cos-agent",
		}, {
			description: "explicit endpoint preferred over implicit, reversed",
			input1:      "sub",
			input2:      "principal",
			expected1:   "sub:cos-agent",
			expected2:   "principal:cos-agent",
		}, {
			description: "implicit endpoint named by the provider",
			input1:      "principal:juju-info",
			input2:      "sub",
			expected1:   "principal:juju-info",
			expected2:   "sub:juju-info",
		}, {
			description: "implicit endpoint named by the requirer",
			input1:      "principal",
			input2:      "sub:juju-info",
			expected1:   "principal:juju-info",
			expected2:   "sub:juju-info",
		}, {
			description: "implicit endpoint is the only match",
			input1:      "plain",
			input2:      "sub",
			expected1:   "plain:juju-info",
			expected2:   "sub:juju-info",
		},
	}

	for i, testCase := range cases {
		identifier1 := s.newEndpointIdentifier(c, testCase.input1)
		identifier2 := s.newEndpointIdentifier(c, testCase.input2)

		// Act
		var uuid1, uuid2 corerelation.EndpointUUID
		err := db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
			ep1, ep2, err := s.state.inferEndpoints(ctx, tx, identifier1, identifier2)
			uuid1 = ep1.ApplicationEndpointUUID
			uuid2 = ep2.ApplicationEndpointUUID
			return err
		})

		// Assert
		c.Logf("test %d of %d: %s", i+1, len(cases), testCase.description)
		if c.Check(err, tc.ErrorIsNil, tc.Commentf("(Assert) %s", testCase.description)) {
			c.Check(uuid1, tc.Equals, uuids[testCase.expected1], tc.Commentf("(Assert) %s", testCase.description))
			c.Check(uuid2, tc.Equals, uuids[testCase.expected2], tc.Commentf("(Assert) %s", testCase.description))
		}
	}
}

// TestInferEndpointsImplicitStillAmbiguous checks that the relation stays
// ambiguous, and that the error lists every match, when discarding the
// implicit endpoint leaves more than one match.
func (s *addRelationSuite) TestInferEndpointsImplicitStillAmbiguous(c *tc.C) {
	// Arrange:
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	principalUUID := s.addApplication(c, "principal")
	subUUID := s.addSubordinateApplication(c, "sub")

	s.addApplicationEndpoint(c, principalUUID, "cos-agent", charm.RoleProvider, "cos_agent")
	s.addApplicationEndpoint(c, principalUUID, corerelation.JujuInfo, charm.RoleProvider, corerelation.JujuInfo)
	s.addApplicationEndpoint(c, subUUID, "cos-agent", charm.RoleRequirer, "cos_agent")
	s.addApplicationEndpoint(c, subUUID, "other-cos-agent", charm.RoleRequirer, "cos_agent")
	s.addApplicationEndpointFromRelation(c, subUUID, charm.Relation{
		Name:      corerelation.JujuInfo,
		Role:      charm.RoleRequirer,
		Interface: corerelation.JujuInfo,
		Scope:     charm.ScopeContainer,
	})

	identifier1 := s.newEndpointIdentifier(c, "principal")
	identifier2 := s.newEndpointIdentifier(c, "sub")

	// Act
	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		_, _, err := s.state.inferEndpoints(ctx, tx, identifier1, identifier2)
		return err
	})

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.AmbiguousRelation)
	c.Check(err, tc.ErrorMatches, `.*"principal:cos-agent sub:cos-agent".*`)
	c.Check(err, tc.ErrorMatches, `.*"principal:cos-agent sub:other-cos-agent".*`)
	c.Check(err, tc.ErrorMatches, `.*"principal:juju-info sub:juju-info".*`)
}

// addApplication creates and adds a new application with the specified name and
// returns its unique identifier.
// It creates a specific charm for this application.
func (s *addRelationSuite) addApplication(
	c *tc.C,
	applicationName string,
) coreapplication.UUID {
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, false)
	appUUID := s.baseRelationSuite.addApplication(c, charmUUID, applicationName)
	s.charmByApp[appUUID] = charmUUID
	return appUUID
}

// addRemoteApplication inserts a new remote application (CMR) into the database.
// This creates an application with a charm that has source_id = 2 ('cmr').
func (s *addRelationSuite) addRemoteApplication(
	c *tc.C,
	applicationName string,
) coreapplication.UUID {
	charmUUID := corecharmtesting.GenCharmID(c)
	// Add charm with CMR source (source_id = 2)
	// Note: architecture_id must be NULL for CMR charms per chk_charm_architecture constraint
	s.query(c, `
INSERT INTO charm (uuid, reference_name, architecture_id, source_id) 
VALUES ($1, $2, NULL, 2)
`, charmUUID, charmUUID)
	s.addCharmMetadata(c, charmUUID, false)
	appUUID := s.baseRelationSuite.addApplication(c, charmUUID, applicationName)
	s.charmByApp[appUUID] = charmUUID
	return appUUID
}

func (s *addRelationSuite) addRemoteApplicationOfferer(
	c *tc.C,
	appUUID coreapplication.UUID,
	appLife life.Life,
) {
	s.query(c, `
INSERT INTO application_remote_offerer (
    uuid, life_id, application_uuid, offer_uuid, offer_url,
    offerer_model_uuid, macaroon
) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		uuid.MustNewUUID().String(), appLife, appUUID.String(),
		uuid.MustNewUUID().String(), "controller:admin/model.offer",
		uuid.MustNewUUID().String(), "macaroon")
}

// addApplicationPlatform inserts a new application platform into the database
// using the provided application UUID and channel.
// Os is defaulted to ubuntu and architecture to AMD64 (db zero-values)
func (s *addRelationSuite) addApplicationPlatform(
	c *tc.C,
	appUUID coreapplication.UUID,
	channel corebase.Channel,
) {
	s.query(c, `
INSERT INTO application_platform (application_uuid, os_id, channel, architecture_id)
VALUES ($1, 0, $2, 0)`, appUUID, channel.String())
}

// addSubordinateApplication creates and adds a new subordinate application
// with the specified name and returns its unique identifier.
// It creates a specific charm for this application.
func (s *addRelationSuite) addSubordinateApplication(
	c *tc.C,
	applicationName string,
) coreapplication.UUID {
	charmUUID := s.addCharm(c)
	s.addCharmMetadata(c, charmUUID, true)
	appUUID := s.baseRelationSuite.addApplication(c, charmUUID, applicationName)
	s.charmByApp[appUUID] = charmUUID
	return appUUID
}

// addApplicationEndpoint adds a new application endpoint with the specified
// attributes and returns its unique identifier.
func (s *addRelationSuite) addApplicationEndpoint(
	c *tc.C,
	appUUID coreapplication.UUID,
	name string,
	role charm.RelationRole,
	relInterface string) corerelation.EndpointUUID {

	return s.addApplicationEndpointFromRelation(c, appUUID, charm.Relation{
		Name:      name,
		Role:      role,
		Interface: relInterface,
		Scope:     charm.ScopeGlobal,
	})
}

// addApplicationEndpointFromRelation creates and associates a new application
// endpoint based on the provided relation.
func (s *addRelationSuite) addApplicationEndpointFromRelation(c *tc.C,
	appUUID coreapplication.UUID,
	relation charm.Relation) corerelation.EndpointUUID {

	// Generate and get required UUIDs
	charmUUID := s.charmByApp[appUUID]
	// todo(gfouillet) introduce proper generation for this uuid
	charmRelationUUID := uuid.MustNewUUID()
	relationEndpointUUID := corerelationtesting.GenEndpointUUID(c)

	// Add relation to charm
	s.query(c, `
INSERT INTO charm_relation (uuid, charm_uuid, name, interface, capacity, role_id,  scope_id)
SELECT $1, $2, $3, $4, $5, crr.id, crs.id
FROM charm_relation_scope crs
JOIN charm_relation_role crr ON crr.name = $6
WHERE crs.name = $7
`, charmRelationUUID.String(), charmUUID.String(), relation.Name,
		relation.Interface, relation.Limit, relation.Role, relation.Scope)

	// application endpoint
	s.query(c, `
INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid,space_uuid)
VALUES ($1,$2,$3,$4)
`, relationEndpointUUID.String(), appUUID.String(), charmRelationUUID.String(), network.AlphaSpaceId)

	return relationEndpointUUID
}

type relationSuite struct {
	baseRelationSuite

	fakeCharmUUID1                corecharm.ID
	fakeCharmUUID2                corecharm.ID
	fakeApplicationUUID1          coreapplication.UUID
	fakeApplicationUUID2          coreapplication.UUID
	fakeApplicationName1          string
	fakeApplicationName2          string
	fakeCharmRelationProvidesUUID string
}

func TestRelationSuite(t *testing.T) {
	tc.Run(t, &relationSuite{})
}

func (s *relationSuite) SetUpTest(c *tc.C) {
	s.baseRelationSuite.SetUpTest(c)

	s.fakeApplicationName1 = "fake-application-1"
	s.fakeApplicationName2 = "fake-application-2"

	// Populate DB with one application and charm.
	s.fakeCharmUUID1 = s.addCharm(c)
	s.fakeCharmUUID2 = s.addCharm(c)
	s.fakeCharmRelationProvidesUUID = s.addCharmRelationWithDefaults(c, s.fakeCharmUUID1)
	s.fakeApplicationUUID1 = s.addApplication(c, s.fakeCharmUUID1, s.fakeApplicationName1)
	s.fakeApplicationUUID2 = s.addApplication(c, s.fakeCharmUUID2, s.fakeApplicationName2)
}

func (s *relationSuite) TestGetRelationUUIDByID(c *tc.C) {
	// Arrange.
	relationID := 1
	relationUUID := s.addRelationWithID(c, relationID)

	// Act.
	uuid, err := s.state.GetRelationUUIDByID(c.Context(), relationID)

	// Assert.
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(uuid, tc.Equals, relationUUID)
}

func (s *relationSuite) TestGetRelationUUIDByIDNotFound(c *tc.C) {
	// Act.
	_, err := s.state.GetRelationUUIDByID(c.Context(), 1)

	// Assert.
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

// TestGetRelationEndpointUUID validates that the correct relation endpoint UUID
// is retrieved for given application and relation ids.
func (s *relationSuite) TestGetRelationEndpointUUID(c *tc.C) {
	// Arrange: create relation endpoint.
	relationUUID := s.addRelation(c)
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1,
		s.fakeCharmRelationProvidesUUID)
	relationEndpointUUID := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)

	// Act: get the relation endpoint UUID.
	uuid, err := s.state.GetRelationEndpointUUID(c.Context(), domainrelation.GetRelationEndpointUUIDArgs{
		ApplicationUUID: s.fakeApplicationUUID1,
		RelationUUID:    relationUUID,
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Act) unexpected error: %v", errors.ErrorStack(err)))

	// Assert: check the right relation has been fetched.
	c.Check(uuid, tc.Equals, corerelation.EndpointUUID(relationEndpointUUID),
		tc.Commentf("(Assert) wrong relation endpoint uuid"))
}

// TestGetRelationEndpointUUIDRelationNotFound verifies that attempting to retrieve
// a relation endpoint UUID for a nonexistent relation returns RelationNotFound.
func (s *relationSuite) TestGetRelationEndpointUUIDRelationNotFound(c *tc.C) {
	// Arrange: nothing to do, no relations.

	// Act: get a relation.
	_, err := s.state.GetRelationEndpointUUID(c.Context(), domainrelation.GetRelationEndpointUUIDArgs{
		ApplicationUUID: s.fakeApplicationUUID1,
		RelationUUID:    "not-found-relation-uuid",
	})

	// Assert: check that RelationNotFound is returned.
	c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound, tc.Commentf("(Assert) wrong error: %v", errors.ErrorStack(err)))
}

// TestGetRelationEndpointUUIDApplicationNotFound verifies that attempting to
// fetch a relation endpoint UUID with a non-existent application UUID returns
// the ApplicationNotFound error.
func (s *relationSuite) TestGetRelationEndpointUUIDApplicationNotFound(c *tc.C) {
	// Arrange: nothing to do, will fail on application fetch anyway.

	// Act: get a relation.
	_, err := s.state.GetRelationEndpointUUID(c.Context(), domainrelation.GetRelationEndpointUUIDArgs{
		ApplicationUUID: "not-found-application-uuid ",
		RelationUUID:    "not-used-uuid",
	})

	// Assert: check that ApplicationNotFound is returned.
	c.Check(err, tc.ErrorIs, applicationerrors.ApplicationNotFound, tc.Commentf("(Assert) wrong error: %v", errors.ErrorStack(err)))
}

// TestGetRelationEndpointUUIDRelationEndPointNotFound verifies that attempting
// to fetch a relation endpoint UUID for an existing relation without a
// corresponding endpoint returns the RelationEndpointNotFound error.
func (s *relationSuite) TestGetRelationEndpointUUIDRelationEndPointNotFound(c *tc.C) {
	// Arrange: add a relation, but no relation endpoint between apps and relation.
	relationUUID := s.addRelation(c)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)

	// Act: get a relation.
	_, err := s.state.GetRelationEndpointUUID(c.Context(), domainrelation.GetRelationEndpointUUIDArgs{
		ApplicationUUID: s.fakeApplicationUUID1,
		RelationUUID:    relationUUID,
	})

	// Assert: check that ApplicationNotFound is returned.
	c.Check(err, tc.ErrorIs, relationerrors.RelationEndpointNotFound, tc.Commentf("(Assert) wrong error: %v", errors.ErrorStack(err)))
}

func (s *relationSuite) TestGetRegularRelationUUIDByEndpointIdentifiers(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{

		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	expectedRelationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID2)

	// Act: Get relation UUID from endpoints.
	uuid, err := s.state.GetRegularRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: endpoint1.ApplicationName,
			EndpointName:    endpoint1.Name,
		},
		corerelation.EndpointIdentifier{
			ApplicationName: endpoint2.ApplicationName,
			EndpointName:    endpoint2.Name,
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) unexpected error: %s", errors.ErrorStack(err)))
	c.Assert(uuid, tc.Equals, expectedRelationUUID)
}

// TestGetRegularRelationUUIDByEndpointIdentifiersRelationNotFoundPeerRelation
// checks that the function returns not found if only one of the endpoints
// exists (i.e. it is a peer relation).
func (s *relationSuite) TestGetRegularRelationUUIDByEndpointIdentifiersRelationNotFoundPeerRelation(c *tc.C) {
	// Arrange: Add an endpoint and a peer relation on it.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	expectedRelationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID1)

	// Act: Try and get relation UUID from endpoints.
	_, err := s.state.GetRegularRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: endpoint1.ApplicationName,
			EndpointName:    endpoint1.Name,
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "fake-application-2",
			EndpointName:    "fake-endpoint-name-2",
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRegularRelationUUIDByEndpointIdentifiersRelationNotFound(c *tc.C) {
	// Act: Try and get relation UUID from endpoints.
	_, err := s.state.GetRegularRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "fake-application-1",
			EndpointName:    "fake-endpoint-name-1",
		},
		corerelation.EndpointIdentifier{
			ApplicationName: "fake-application-2",
			EndpointName:    "fake-endpoint-name-2",
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetPeerRelationUUIDByEndpointIdentifiers(c *tc.C) {
	// Arrange: Add an endpoint and a peer relation on it.

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	expectedRelationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID1)

	// Act: Get relation UUID from endpoint.
	_, err := s.state.GetPeerRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: endpoint1.ApplicationName,
			EndpointName:    endpoint1.Name,
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

// TestGetPeerRelationUUIDByEndpointIdentifiersRelationNotFoundRegularRelation
// checks that the function returns not found if the endpoint is part of a
// regular relation, not a peer relation.
func (s *relationSuite) TestGetPeerRelationUUIDByEndpointIdentifiersRelationNotFoundRegularRelation(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	expectedRelationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, expectedRelationUUID, applicationEndpointUUID2)

	// Act: Try and get relation UUID from endpoint.
	_, err := s.state.GetPeerRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: endpoint1.ApplicationName,
			EndpointName:    endpoint1.Name,
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetPeerRelationUUIDByEndpointIdentifiersNotFound(c *tc.C) {
	// Act: Try and get relation UUID from endpoint.
	_, err := s.state.GetPeerRelationUUIDByEndpointIdentifiers(
		c.Context(),
		corerelation.EndpointIdentifier{
			ApplicationName: "fake-application-1",
			EndpointName:    "fake-endpoint-name-1",
		},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRelationsStatusForUnit(c *tc.C) {
	// Arrange: Add a relation with two endpoints.

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:  "fake-endpoint-name-1",
			Role:  charm.RoleProvider,
			Scope: charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:  "fake-endpoint-name-2",
			Role:  charm.RoleRequirer,
			Scope: charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Arrange: Add a unit.
	unitUUID := s.addUnit(c, "unit-name", s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Arrange: Add unit to relation and set relation status.
	s.addRelationUnit(c, unitUUID, relationEndpointUUID1)
	s.setRelationSuspended(c, relationUUID)

	// Endpoints are expected in canonical key order: requirer first, provider
	// second. endpoint2 (requirer) must come before endpoint1 (provider).
	expectedResults := []domainrelation.RelationUnitStatusResult{{
		Endpoints: []domainrelation.Endpoint{endpoint2, endpoint1},
		InScope:   true,
		Suspended: true,
	}}

	// Act: Get relation status for unit.
	results, err := s.state.GetRelationsStatusForUnit(c.Context(), unitUUID)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert): %v",
		errors.ErrorStack(err)))
	c.Assert(results, tc.HasLen, 1)
	c.Check(results[0].InScope, tc.Equals, expectedResults[0].InScope)
	c.Check(results[0].Suspended, tc.Equals, expectedResults[0].Suspended)
	c.Check(results[0].Endpoints, tc.DeepEquals, expectedResults[0].Endpoints)
}

// TestGetRelationsStatusForUnit checks that GetRelationStatusesForUnit works
// well with peer relations.
func (s *relationSuite) TestGetRelationsStatusForUnitPeer(c *tc.C) {
	// Arrange: Add two peer relations with one endpoint each.

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:  "fake-endpoint-name-1",
			Role:  charm.RolePeer,
			Scope: charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID1 := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID1)

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:  "fake-endpoint-name-2",
			Role:  charm.RolePeer,
			Scope: charm.ScopeGlobal,
		},
	}
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint2.Relation)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID2)
	relationUUID2 := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID2, applicationEndpointUUID2)

	// Arrange: Add a unit.
	unitUUID := s.addUnit(c, "unit-name", s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Arrange: Add unit to both the relation and set their status.
	s.addRelationUnit(c, unitUUID, relationEndpointUUID1)
	s.setRelationSuspended(c, relationUUID2)

	expectedResults := []domainrelation.RelationUnitStatusResult{{
		Endpoints: []domainrelation.Endpoint{endpoint1},
		InScope:   true,
		Suspended: false,
	}, {
		Endpoints: []domainrelation.Endpoint{endpoint2},
		InScope:   false,
		Suspended: true,
	}}

	// Act: Get relation status for unit.
	results, err := s.state.GetRelationsStatusForUnit(c.Context(), unitUUID)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert): %v",
		errors.ErrorStack(err)))
	c.Assert(results, tc.SameContents, expectedResults)
}

// TestGetRelationsStatusForUnitSubordinate tests the behavior with subordinate
// application. In this case, we can have several units of a same application
// (the subordinate) that are not meant to be in scope of all application they
// relate to.
// Ex: app-one, app-two, subordinate, related by juju-info
// - app-one is in relation with subordinate/0 on juju-info
// - app-two is in relation with subordinate/1 on juju-info
// Once everything is up, the right status for subordinate/0 would be:
// - relation (app-one:juju-info subordinate:juju-info) : in scope = true,
// - relation (app-two:juju-info subordinate:juju-info) : in scope = false,
func (s *relationSuite) TestGetRelationsStatusForUnitSubordinate(c *tc.C) {
	// Arrange: Add a relation with two endpoints.
	appCharm := s.addCharm(c)
	subCharm := s.addCharm(c)
	app1 := s.addApplication(c, appCharm, "app-one")
	app2 := s.addApplication(c, appCharm, "app-two")
	sub := s.addApplication(c, subCharm, "sub")

	appEpDef := domainrelation.Endpoint{
		Relation: charm.Relation{
			Name:  "juju-info",
			Role:  charm.RoleProvider,
			Scope: charm.ScopeGlobal,
		},
	}
	app1EpDef := appEpDef
	app1EpDef.ApplicationName = "app-one"
	app2EpDef := appEpDef
	app2EpDef.ApplicationName = "app-two"

	subEpDef := domainrelation.Endpoint{
		ApplicationName: "sub",
		Relation: charm.Relation{
			Name:  "juju-info",
			Role:  charm.RoleRequirer,
			Scope: charm.ScopeGlobal,
		},
	}
	charmRelApp := s.addCharmRelation(c, appCharm, appEpDef.Relation)
	charmSubApp := s.addCharmRelation(c, subCharm, subEpDef.Relation)
	app1Ep := s.addApplicationEndpoint(c, app1, charmRelApp)
	app2Ep := s.addApplicationEndpoint(c, app2, charmRelApp)
	subEp := s.addApplicationEndpoint(c, sub, charmSubApp)
	relSub1 := s.addRelation(c)
	relSub2 := s.addRelation(c)
	s.addRelationEndpoint(c, relSub1, app1Ep)
	s.addRelationEndpoint(c, relSub2, app2Ep)
	sub1RelEp := s.addRelationEndpoint(c, relSub1, subEp)
	sub2RelEp := s.addRelationEndpoint(c, relSub2, subEp)

	// Arrange: Add units for both subordinates
	unit1UUID := s.addUnit(c, "sub/1", sub, subCharm)
	unit2UUID := s.addUnit(c, "sub/2", sub, subCharm)

	// Arrange: Add unit to relation and set relation status.
	s.addRelationUnit(c, unit1UUID, sub1RelEp)
	s.addRelationUnit(c, unit2UUID, sub2RelEp)

	// Act: Get relation status for units.
	result1 := tc.Must2(c, s.state.GetRelationsStatusForUnit, c.Context(), unit1UUID)
	result2 := tc.Must2(c, s.state.GetRelationsStatusForUnit, c.Context(), unit2UUID)

	// Assert:
	getInScope := func(status domainrelation.RelationUnitStatusResult) (string, bool) {
		var otherApp string
		for _, ep := range status.Endpoints {
			if ep.ApplicationName != "sub" {
				otherApp = ep.ApplicationName
				break
			}
		}
		return otherApp, status.InScope
	}
	c.Assert(transform.SliceToMap(result1, getInScope), tc.DeepEquals, map[string]bool{
		"app-one": true,
		"app-two": false,
	})
	c.Assert(transform.SliceToMap(result2, getInScope), tc.DeepEquals, map[string]bool{
		"app-one": false,
		"app-two": true,
	})
}

// TestGetRelationStatusesForUnitEmptyResult checks that an empty slice is
// returned when a unit is in no relations.
func (s *relationSuite) TestGetRelationsStatusForUnitEmptyResult(c *tc.C) {
	// Act: Get relation endpoints.
	results, err := s.state.GetRelationsStatusForUnit(c.Context(), "fake-unit-uuid")

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("%v", errors.ErrorStack(err)))
	c.Check(results, tc.HasLen, 0)
}

func (s *relationSuite) TestGetRelationEndpoints(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Endpoints are expected in canonical key order: requirer first, provider
	// second. endpoint2 (requirer) must come before endpoint1 (provider).
	expectedEndpoints := []domainrelation.Endpoint{endpoint2, endpoint1}

	// Act: Get relation endpoints.
	obtainedEndpoints, err := s.state.GetRelationEndpoints(c.Context(), relationUUID.String())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedEndpoints, tc.DeepEquals, expectedEndpoints)
}

// TestGetRelationEndpointsCanonicalOrder verifies that GetRelationEndpoints
// returns endpoints in canonical key order (requirer first, provider second,
// peer last) regardless of insertion order. The SQL ORDER BY CASE role block
// in getRelationEndpoints is responsible for this guarantee; callers build a
// relation Key directly from the returned slice without any further sorting.
//
// Every permutation of the three roles (requirer, provider, peer) is exercised.
func (s *relationSuite) TestGetRelationEndpointsCanonicalOrder(c *tc.C) {
	tests := []struct {
		description string
		// insertionRoles lists endpoint roles in the order they are written to
		// relation_endpoint.
		insertionRoles []charm.RelationRole
		// wantRoles is the canonical order the SQL ORDER BY must produce.
		wantRoles []charm.RelationRole
	}{
		{
			description:    "provider inserted first, requirer second → canonical: requirer first",
			insertionRoles: []charm.RelationRole{charm.RoleProvider, charm.RoleRequirer},
			wantRoles:      []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
		},
		{
			description:    "requirer inserted first, provider second → canonical: requirer first",
			insertionRoles: []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
			wantRoles:      []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
		},
		{
			description:    "peer relation (single endpoint) → canonical: peer",
			insertionRoles: []charm.RelationRole{charm.RolePeer},
			wantRoles:      []charm.RelationRole{charm.RolePeer},
		},
	}

	for i, tt := range tests {
		c.Log(tt.description)

		// Each iteration needs its own charms and applications to avoid
		// UNIQUE constraint violations on (charm_uuid, name) in charm_relation.
		charmUUIDs := make([]corecharm.ID, len(tt.insertionRoles))
		appUUIDs := make([]coreapplication.UUID, len(tt.insertionRoles))
		for j := range tt.insertionRoles {
			charmUUIDs[j] = s.addCharm(c)
			appUUIDs[j] = s.addApplication(c, charmUUIDs[j],
				fmt.Sprintf("app-%d-%d", i, j))
		}

		relationUUID := s.addRelation(c)
		for j, role := range tt.insertionRoles {
			rel := charm.Relation{
				Name:      fmt.Sprintf("ep-%d-%d", i, j),
				Role:      role,
				Interface: "database",
				Scope:     charm.ScopeGlobal,
			}
			charmRelUUID := s.addCharmRelation(c, charmUUIDs[j], rel)
			appEpUUID := s.addApplicationEndpoint(c, appUUIDs[j], charmRelUUID)
			s.addRelationEndpoint(c, relationUUID, appEpUUID)
		}

		obtained, err := s.state.GetRelationEndpoints(c.Context(), relationUUID.String())
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", tt.description))
		c.Assert(obtained, tc.HasLen, len(tt.wantRoles), tc.Commentf("%s", tt.description))
		for j, wantRole := range tt.wantRoles {
			c.Check(obtained[j].Relation.Role, tc.Equals, wantRole,
				tc.Commentf("%s: endpoint[%d]", tt.description, j))
		}
	}
}

func (s *relationSuite) TestGetRelationLifeSuspendedStatus(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Endpoints are expected in canonical key order: requirer first, provider
	// second. endpoint2 (requirer) must come before endpoint1 (provider).
	expectedEndpoints := []domainrelation.Endpoint{endpoint2, endpoint1}

	// Act: Get relation endpoints.
	obtained, err := s.state.GetRelationLifeSuspendedStatus(c.Context(), relationUUID.String())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained.Endpoints, tc.DeepEquals, expectedEndpoints)
	c.Check(obtained.Life, tc.Equals, corelife.Dying)
	c.Check(obtained.Suspended, tc.IsFalse)
}

func (s *relationSuite) TestGetRelationDetails(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	expectedDetails := domainrelation.RelationDetailsResult{
		Life: corelife.Dying,
		UUID: relationUUID,
		ID:   relationID,
		// Endpoints are expected in canonical key order: requirer first,
		// provider second. endpoint2 (requirer) must come before endpoint1
		// (provider).
		Endpoints: []domainrelation.Endpoint{endpoint2, endpoint1},
	}

	// Act: Get relation details.
	details, err := s.state.GetRelationDetails(c.Context(), relationUUID)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(details.Life, tc.Equals, expectedDetails.Life)
	c.Check(details.UUID, tc.Equals, expectedDetails.UUID)
	c.Check(details.ID, tc.Equals, expectedDetails.ID)
	c.Check(details.Endpoints, tc.DeepEquals, expectedDetails.Endpoints)
	c.Check(details.Suspended, tc.IsFalse)
	c.Check(details.InScopeUnits, tc.Equals, 0)
}

func (s *relationSuite) TestGetRelationDetailsInScopeUnits(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	relationEndpointUUID2 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	unitUUID1 := s.addUnit(c, "unit-name1", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	s.addRelationUnit(c, unitUUID1, relationEndpointUUID1)

	unitUUID2 := s.addUnit(c, "unit-name2", s.fakeApplicationUUID2, s.fakeCharmUUID2)
	s.addRelationUnit(c, unitUUID2, relationEndpointUUID2)

	expectedDetails := domainrelation.RelationDetailsResult{
		Life: corelife.Dying,
		UUID: relationUUID,
		ID:   relationID,
		// Endpoints are expected in canonical key order: requirer first,
		// provider second. endpoint2 (requirer) must come before endpoint1
		// (provider).
		Endpoints: []domainrelation.Endpoint{endpoint2, endpoint1},
	}

	// Act: Get relation details.
	details, err := s.state.GetRelationDetails(c.Context(), relationUUID)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(details.Life, tc.Equals, expectedDetails.Life)
	c.Check(details.UUID, tc.Equals, expectedDetails.UUID)
	c.Check(details.ID, tc.Equals, expectedDetails.ID)
	c.Check(details.Endpoints, tc.DeepEquals, expectedDetails.Endpoints)
	c.Check(details.Suspended, tc.IsFalse)
	c.Check(details.InScopeUnits, tc.Equals, 2)
}

func (s *relationSuite) TestGetRelationDetailsSuspended(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	s.setRelationSuspended(c, relationUUID)

	expectedDetails := domainrelation.RelationDetailsResult{
		Life: corelife.Dying,
		UUID: relationUUID,
		ID:   relationID,
		// Endpoints are expected in canonical key order: requirer first,
		// provider second. endpoint2 (requirer) must come before endpoint1
		// (provider).
		Endpoints: []domainrelation.Endpoint{endpoint2, endpoint1},
	}

	// Act: Get relation details.
	details, err := s.state.GetRelationDetails(c.Context(), relationUUID)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(details.Life, tc.Equals, expectedDetails.Life)
	c.Check(details.UUID, tc.Equals, expectedDetails.UUID)
	c.Check(details.ID, tc.Equals, expectedDetails.ID)
	c.Check(details.Endpoints, tc.DeepEquals, expectedDetails.Endpoints)
	c.Check(details.Suspended, tc.IsTrue)
}

func (s *relationSuite) TestGetRelationDetailsNotFound(c *tc.C) {
	// Act: Get relation details.
	_, err := s.state.GetRelationDetails(c.Context(), "unknown-relation-uuid")

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRelationUnitUUID(c *tc.C) {
	// Arrange: one relation unit
	charmUUID := s.addCharm(c)
	appUUID := s.addApplication(c, charmUUID, "my-app")
	unitUUID := s.addUnit(c, "my-app/0", appUUID, charmUUID)
	relUUID := s.addRelation(c)
	charmRelationUUID := s.addCharmRelation(c, charmUUID, charm.Relation{})
	applicationEndpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)
	relEndpointUUID := s.addRelationEndpoint(c, relUUID, applicationEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, unitUUID, relEndpointUUID)

	// Act
	uuid, err := s.state.GetRelationUnitUUID(c.Context(), relUUID, "my-app/0")

	// Assert
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))
	c.Check(uuid, tc.Equals, relUnitUUID)
}

func (s *relationSuite) TestGetRelationUnitUUIDNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetRelationUnitUUID(c.Context(), "unknown-relation-uuid", "some-unit-name")

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationUnitNotFound)
}

func (s *relationSuite) TestGetAllRelationDetails(c *tc.C) {
	// Arrange: Add three endpoints and two relations on them.
	relationID1 := 7
	relationID2 := 8

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint3 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-3",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}

	// This is a lot of code to build two relation:
	// - application-1:endpoint-1 application-2:endpoint-2
	// - application-1:endpoint-1 application-2:endpoint-3
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	charmRelationUUID3 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint3.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	applicationEndpointUUID3 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID3)
	relationUUID1 := s.addRelationWithLifeAndID(c, corelife.Dying, relationID1)
	relationUUID2 := s.addRelationWithLifeAndID(c, corelife.Alive, relationID2)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID2)
	s.addRelationEndpoint(c, relationUUID2, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID2, applicationEndpointUUID3)
	s.setRelationSuspended(c, relationUUID2)

	expectedDetails := map[int]domainrelation.RelationDetailsResult{
		relationID1: {
			Life: corelife.Dying,
			UUID: relationUUID1,
			ID:   relationID1,
			// Endpoints are expected in canonical key order: requirer first,
			// provider second. endpoint2 (requirer) must come before endpoint1
			// (provider).
			Endpoints: []domainrelation.Endpoint{endpoint2, endpoint1},
		},
		relationID2: {
			Life: corelife.Alive,
			UUID: relationUUID2,
			ID:   relationID2,
			// endpoint3 is also a requirer, so it comes before endpoint1
			// (provider).
			Endpoints: []domainrelation.Endpoint{endpoint3, endpoint1},
		},
	}

	// Act: Get relation details.
	details, err := s.state.GetAllRelationDetails(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(details, tc.HasLen, 2)
	detailsByRelationID := make(map[int]domainrelation.RelationDetailsResult)
	for _, detail := range details {
		detailsByRelationID[detail.ID] = detail
	}
	// First relation
	c.Check(detailsByRelationID[relationID1].Life, tc.Equals, expectedDetails[relationID1].Life)
	c.Check(detailsByRelationID[relationID1].UUID, tc.Equals, expectedDetails[relationID1].UUID)
	c.Check(detailsByRelationID[relationID1].ID, tc.Equals, expectedDetails[relationID1].ID)
	c.Check(detailsByRelationID[relationID1].Endpoints, tc.DeepEquals, expectedDetails[relationID1].Endpoints)
	c.Check(detailsByRelationID[relationID1].Suspended, tc.IsFalse)
	// Second relation
	c.Check(detailsByRelationID[relationID2].Life, tc.Equals, expectedDetails[relationID2].Life)
	c.Check(detailsByRelationID[relationID2].UUID, tc.Equals, expectedDetails[relationID2].UUID)
	c.Check(detailsByRelationID[relationID2].ID, tc.Equals, expectedDetails[relationID2].ID)
	c.Check(detailsByRelationID[relationID2].Endpoints, tc.DeepEquals, expectedDetails[relationID2].Endpoints)
	c.Check(detailsByRelationID[relationID2].Suspended, tc.IsTrue)
}

// TestGetAllRelationDetailsCanonicalOrder verifies that GetAllRelationDetails
// returns endpoints in canonical key order (requirer first, provider second,
// peer last) regardless of insertion order. All permutations of the SQL
// ORDER BY CASE role block in getRelationEndpointsByRelationUUIDs are
// exercised.
func (s *relationSuite) TestGetAllRelationDetailsCanonicalOrder(c *tc.C) {
	tests := []struct {
		description    string
		insertionRoles []charm.RelationRole
		wantRoles      []charm.RelationRole
	}{
		{
			description:    "provider inserted first, requirer second → canonical: requirer first",
			insertionRoles: []charm.RelationRole{charm.RoleProvider, charm.RoleRequirer},
			wantRoles:      []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
		},
		{
			description:    "requirer inserted first, provider second → canonical: requirer first",
			insertionRoles: []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
			wantRoles:      []charm.RelationRole{charm.RoleRequirer, charm.RoleProvider},
		},
		{
			description:    "peer relation (single endpoint) → canonical: peer",
			insertionRoles: []charm.RelationRole{charm.RolePeer},
			wantRoles:      []charm.RelationRole{charm.RolePeer},
		},
	}

	// wantRolesByUUID maps relation UUID → expected canonical role order.
	wantRolesByUUID := make(map[corerelation.UUID][]charm.RelationRole)

	for i, tt := range tests {
		c.Log(tt.description)

		// Create fresh charms and apps per iteration to avoid UNIQUE
		// constraint violations on (charm_uuid, name) in charm_relation.
		charmUUIDs := make([]corecharm.ID, len(tt.insertionRoles))
		appUUIDs := make([]coreapplication.UUID, len(tt.insertionRoles))
		for j := range tt.insertionRoles {
			charmUUIDs[j] = s.addCharm(c)
			appUUIDs[j] = s.addApplication(c, charmUUIDs[j],
				fmt.Sprintf("app-%d-%d", i, j))
		}

		relationUUID := s.addRelation(c)
		for j, role := range tt.insertionRoles {
			rel := charm.Relation{
				Name:      fmt.Sprintf("ep-%d-%d", i, j),
				Role:      role,
				Interface: "database",
				Scope:     charm.ScopeGlobal,
			}
			charmRelUUID := s.addCharmRelation(c, charmUUIDs[j], rel)
			appEpUUID := s.addApplicationEndpoint(c, appUUIDs[j], charmRelUUID)
			s.addRelationEndpoint(c, relationUUID, appEpUUID)
		}
		wantRolesByUUID[relationUUID] = tt.wantRoles
	}

	details, err := s.state.GetAllRelationDetails(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(details, tc.HasLen, len(tests))

	for _, detail := range details {
		wantRoles, ok := wantRolesByUUID[detail.UUID]
		c.Assert(ok, tc.IsTrue, tc.Commentf("unexpected relation UUID %s", detail.UUID))
		c.Assert(detail.Endpoints, tc.HasLen, len(wantRoles),
			tc.Commentf("relation %s", detail.UUID))
		for j, wantRole := range wantRoles {
			c.Check(detail.Endpoints[j].Relation.Role, tc.Equals, wantRole,
				tc.Commentf("relation %s endpoint[%d]", detail.UUID, j))
		}
	}
}

func (s *relationSuite) TestGetAllRelationDetailsNone(c *tc.C) {
	// Act: Get relation details.
	result, err := s.state.GetAllRelationDetails(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 0)
}

func (s *relationSuite) TestGetAllRelationDetailsFiltersSyntheticRelations(c *tc.C) {
	// Arrange: Add a regular relation
	relationID1 := 7
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID1 := s.addRelationWithLifeAndID(c, corelife.Alive, relationID1)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID2)

	// Arrange: Add a synthetic relation (one that appears in offer_connection)
	relationID2 := 8
	endpoint3 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-3",
			Role:      charm.RoleProvider,
			Interface: "http",
			Optional:  false,
			Limit:     5,
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint4 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-4",
			Role:      charm.RoleRequirer,
			Interface: "http",
			Optional:  false,
			Limit:     5,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID3 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint3.Relation)
	charmRelationUUID4 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint4.Relation)
	applicationEndpointUUID3 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID3)
	applicationEndpointUUID4 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID4)
	syntheticRelationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, relationID2)
	s.addRelationEndpoint(c, syntheticRelationUUID, applicationEndpointUUID3)
	s.addRelationEndpoint(c, syntheticRelationUUID, applicationEndpointUUID4)

	// Create an offer and offer_connection to mark the second relation as
	// synthetic
	offerUUID := tc.Must(c, uuid.NewUUID).String()
	s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO offer (uuid, name) VALUES ($1, $2)`, offerUUID, "test-offer")
		return err
	})
	connUUID := tc.Must(c, uuid.NewUUID).String()
	s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO offer_connection (uuid, offer_uuid, remote_relation_uuid, username) VALUES ($1, $2, $3, $4)`,
			connUUID, offerUUID, syntheticRelationUUID.String(), "test-user")
		return err
	})

	// Act: Get all relation details
	details, err := s.state.GetAllRelationDetails(c.Context())

	// Assert: Only the regular relation should be returned, not the synthetic one
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(details, tc.HasLen, 1)
	c.Check(details[0].ID, tc.Equals, relationID1)
	c.Check(details[0].UUID, tc.Equals, relationUUID1)
	c.Check(details[0].Endpoints, tc.DeepEquals, []domainrelation.Endpoint{endpoint2, endpoint1})
}

func (s *relationSuite) TestGetAllRelationDetailsWithMissingEndpoints(c *tc.C) {
	// This test verifies that the defensive checks in GetAllRelationDetails
	// work correctly when relations are missing endpoints (data inconsistency).
	// The method should return an error rather than crash or return partial
	// data.

	// Arrange: Create a relation without endpoints (simulates data
	// inconsistency), this will trigger the "missing endpoints" defensive
	// check
	relationID1 := 7
	_ = s.addRelationWithLifeAndID(c, corelife.Alive, relationID1)
	// Intentionally NOT adding relation_endpoint entries

	// Act: Get all relation details
	_, err := s.state.GetAllRelationDetails(c.Context())

	// Assert: Should return an error about missing endpoints
	c.Assert(err, tc.ErrorMatches, `.*missing endpoints for relation.*`)
}

func (s *relationSuite) TestGetAllRelationDetailsWithMissingInScopeCount(c *tc.C) {
	// Arrange: Create a relation with endpoints but no units
	relationID1 := 7
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  false,
			Limit:     5,
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     5,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID1 := s.addRelationWithLifeAndID(c, corelife.Alive, relationID1)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID1, applicationEndpointUUID2)
	// Intentionally NOT adding any relation_unit entries

	// Act: Get all relation details
	details, err := s.state.GetAllRelationDetails(c.Context())

	// Assert: Should succeed with in-scope count of 0
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(details, tc.HasLen, 1)
	c.Check(details[0].ID, tc.Equals, relationID1)
	c.Check(details[0].UUID, tc.Equals, relationUUID1)
	c.Check(details[0].InScopeUnits, tc.Equals, 0, tc.Commentf("Relations with no units should have in-scope count of 0"))
	c.Check(details[0].Endpoints, tc.DeepEquals, []domainrelation.Endpoint{endpoint2, endpoint1})
}

func (s *relationSuite) TestEnterScope(c *tc.C) {
	// Arrange: Populate charm metadata with subordinate data.
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Arrange: Add two endpoints
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Arrange: Add unit to application in the relation.
	unitName := coreunittesting.GenNewName(c, "app1/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	settings := map[string]string{"ingress-address": "x.x.x.x"}

	// Act: Enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, settings, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	relationUnitUUID := s.getRelationUnitInScope(c, relationUUID, unitUUID)
	c.Check(relationUUID.Validate(), tc.ErrorIsNil)

	obtainedSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Check(obtainedSettings, tc.DeepEquals, settings)

	obtainedHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)
	c.Assert(obtainedHash, tc.Not(tc.Equals), "")
}

// TestEnterScopeIdempotent checks that no error is returned if the unit is
// already in scope.
func (s *relationSuite) TestEnterScopeIdempotent(c *tc.C) {
	// Populate charm metadata with subordinate data.
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Add two endpoints and a relation on them.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Add unit to application in the relation.
	unitName := coreunittesting.GenNewName(c, "app1/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	settings := map[string]string{"ingress-address": "x.x.x.x"}

	// Enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, settings, internal.SubordinateUnitStorageArgs{})
	c.Assert(err, tc.ErrorIsNil)

	relationUnitUUID := s.getRelationUnitInScope(c, relationUUID, unitUUID)
	c.Check(relationUUID.Validate(), tc.ErrorIsNil)

	obtainedSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Check(obtainedSettings, tc.DeepEquals, settings)

	obtainedHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)
	c.Assert(obtainedHash, tc.Not(tc.Equals), "")

	// Change the settings.
	newSettings := map[string]string{"ingress-address": "y.y.y.y"}

	// EnterScope a second time.
	_, err = s.state.EnterScope(c.Context(), relationUUID, unitName, newSettings, internal.SubordinateUnitStorageArgs{})
	c.Assert(err, tc.ErrorIs, relationerrors.RelationUnitAlreadyExists)

	// Check the same relation unit uuid is found and the settings stayed the
	// same.
	obtainedRelationUnitUUID := s.getRelationUnitInScope(c, relationUUID, unitUUID)
	if c.Check(obtainedRelationUnitUUID.Validate(), tc.ErrorIsNil) {
		c.Check(obtainedRelationUnitUUID.String(), tc.Equals, relationUnitUUID.String())
	}

	newObtainedSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Check(newObtainedSettings, tc.DeepEquals, settings)

	newObtainedHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)
	c.Assert(newObtainedHash, tc.Equals, obtainedHash)
}

// TestEnterScopeSubordinate checks that a subordinate unit can enter scope to
// with its principal application.
func (s *relationSuite) TestEnterScopeSubordinate(c *tc.C) {
	// Arrange: Populate charm metadata with subordinate data.
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Arrange: Add container scoped endpoints on charm 1 and charm 2.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleRequirer,
			Interface: "ntp",
			Scope:     charm.ScopeContainer,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "ntp",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)

	// Arrange: Add a unit to application 1 and application 2, and make the unit
	// of application 1 a subordinate to the unit of application 2.
	unitName1 := coreunittesting.GenNewName(c, "app1/0")
	unitUUID1 := s.addUnit(c, unitName1, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	unitName2 := coreunittesting.GenNewName(c, "app2/0")
	unitUUID2 := s.addUnit(c, unitName2, s.fakeApplicationUUID2, s.fakeCharmUUID2)
	s.setUnitSubordinate(c, unitUUID1, unitUUID2)

	// Add a relation between application 1 and application 2.
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Act: Try and enter scope with the unit 1, which is a subordinate to an
	// application not in the relation.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName1, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIsNil)

	// Assert: relation unit is in scope:
	relationUnitUUID := s.getRelationUnitInScope(c, relationUUID, unitUUID1)
	c.Check(relationUnitUUID.Validate(), tc.ErrorIsNil)
}

// TestEnterScopePotentialRelationUnitNotValidSubordinate checks the right error
// is returned if the unit is a subordinate of an application that is not in the
// relation.
func (s *relationSuite) TestEnterScopePotentialRelationUnitNotValidSubordinate(c *tc.C) {
	// Arrange: Populate charm metadata with subordinate data.
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Arrange: Add container scoped endpoints on charm 1 and charm 2.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleRequirer,
			Interface: "ntp",
			Scope:     charm.ScopeContainer,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "ntp",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)

	// Arrange: Add a unit to application 1 and application 2,
	unitName1 := coreunittesting.GenNewName(c, "app1/0")
	unitUUID1 := s.addUnit(c, unitName1, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	unitName2 := coreunittesting.GenNewName(c, "app2/0")
	unitUUID2 := s.addUnit(c, unitName2, s.fakeApplicationUUID2, s.fakeCharmUUID2)

	// Arrange: Make the unit of application 1 a subordinate to the unit of
	// application 2.
	s.setUnitSubordinate(c, unitUUID1, unitUUID2)

	// Arrange: Add application 3 which is an instance of charm 2, so also
	// a principal,
	applicationName3 := "application-name-3"
	applicationUUID3 := s.addApplication(c, s.fakeCharmUUID2, applicationName3)

	// Arrange: Enter application 3 into a relation with the subordinate
	// application (application 1).
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, applicationUUID3, charmRelationUUID2)
	relationUUID := s.addRelationWithScope(c, charm.ScopeContainer)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Act: Try and enter scope with the unit 1 of application 1, which is a
	// subordinate to an application not in the relation (application 2).
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName1, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.PotentialRelationUnitNotValid)
}

// TestEnterScopePotentialRelationUnitNotValid checks that the correct error
// is returned when the unit specified is not a unit of the application in the
// relation.
func (s *relationSuite) TestEnterScopePotentialRelationUnitNotValid(c *tc.C) {
	// Arrange: Add a peer relation on application 1.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RolePeer,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add unit to application not in the relation.
	unitName := coreunittesting.GenNewName(c, "app2/0")
	s.addUnit(c, unitName, s.fakeApplicationUUID2, s.fakeCharmUUID2)

	// Act: Enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.UnitNotInRelation)
}

func (s *relationSuite) TestEnterScopeRelationNotAlive(c *tc.C) {
	// Arrange: Add two endpoints and a relation
	endpoint1 := domainrelation.Endpoint{
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, 17)

	// Arrange: Add unit to application in the relation.
	unitName := coreunittesting.GenNewName(c, "app1/0")
	s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Act: Enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.CannotEnterScopeNotAlive)
}

func (s *relationSuite) TestEnterScopeUnitNotAlive(c *tc.C) {
	// Arrange: Add two endpoints and a relation on them.
	endpoint1 := domainrelation.Endpoint{
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)

	// Arrange: Add unit to application in the relation.
	unitName := coreunittesting.GenNewName(c, "app1/0")
	s.addUnitWithLife(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1, corelife.Dead)

	// Act: Enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.CannotEnterScopeNotAlive)
}

func (s *relationSuite) TestEnterScopeRelationNotFound(c *tc.C) {
	// Arrange: Add unit to application in the relation.
	relationUUID := corerelationtesting.GenRelationUUID(c)
	unitName := coreunittesting.GenNewName(c, "app1/0")
	s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Act: Try and enter scope.
	_, err := s.state.EnterScope(c.Context(), relationUUID, unitName, map[string]string{}, internal.SubordinateUnitStorageArgs{})

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestEnterScopeUnitNotFound(c *tc.C) {
	relationUUID := corerelationtesting.GenRelationUUID(c)
	// Act: Try and enter scope.
	_, err := s.state.EnterScope(
		c.Context(),
		relationUUID,
		coreunittesting.GenNewName(c, "app1/0"),
		map[string]string{},
		internal.SubordinateUnitStorageArgs{},
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *relationSuite) TestGetRelationUnitSettingsArchiveSuccess(c *tc.C) {
	relationUUID := s.addRelation(c)
	unitName := "some-app/0"

	s.query(c, `
INSERT INTO relation_unit_setting_archive (relation_uuid, unit_name, "key", value)
VALUES ($1, $2, 'a-key', 'a-value')`, relationUUID.String(), unitName)

	settings, err := s.state.GetRelationUnitSettingsArchive(c.Context(), relationUUID.String(), unitName)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(settings, tc.DeepEquals, map[string]string{
		"a-key": "a-value",
	})

	settings, err = s.state.GetRelationUnitSettingsArchive(c.Context(), "nope", "me-neither")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(settings, tc.HasLen, 0)
}

func (s *relationSuite) TestGetMapperDataForWatchLifeSuspendedStatus(c *tc.C) {
	// Arrange: add a relation with a single endpoint which is suspended
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}
	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)
	s.setRelationSuspended(c, relationUUID)

	// Act:
	result, err := s.state.GetMapperDataForWatchLifeSuspendedStatus(
		c.Context(),
		relationUUID,
		s.fakeApplicationUUID1,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result.Life, tc.DeepEquals, corelife.Alive)
	c.Check(result.Suspended, tc.IsTrue)
	// EndpointIdentifiers are expected in canonical key order: requirer first,
	// provider second. endpoint2 (requirer) must come before endpoint1
	// (provider).
	c.Check(result.EndpointIdentifiers, tc.DeepEquals, []corerelation.EndpointIdentifier{
		endpoint2.EndpointIdentifier(),
		endpoint1.EndpointIdentifier(),
	})
}

func (s *relationSuite) TestGetMapperDataForWatchLifeSuspendedStatusWrongApp(c *tc.C) {
	// Arrange: add a relation with a single endpoint. Make the
	// call to GetMapperDataForWatchLifeSuspendedStatus with a different
	// application.
	relationUUID := s.addRelation(c)
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1,
		s.fakeCharmRelationProvidesUUID)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)

	// Act:
	_, err := s.state.GetMapperDataForWatchLifeSuspendedStatus(
		c.Context(),
		relationUUID,
		tc.Must(c, coreapplication.NewUUID),
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.ApplicationNotFoundForRelation)
}

func (s *relationSuite) TestGetOtherRelatedEndpointApplicationData(c *tc.C) {
	// Arrange:
	endpoint1 := domainrelation.Endpoint{
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	// Act:
	result, err := s.state.GetOtherRelatedEndpointApplicationData(
		c.Context(),
		relationUUID,
		s.fakeApplicationUUID1,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, domainrelation.OtherApplicationForWatcher{
		ApplicationID: s.fakeApplicationUUID2,
		Subordinate:   false,
	})
}

func (s *relationSuite) TestGetOtherRelatedEndpointApplicationDataSameCharm(c *tc.C) {
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	principalB := s.addApplication(c, s.fakeCharmUUID2, "principal-b")
	unrelatedPrincipal := s.addApplication(c, s.fakeCharmUUID2, "unrelated-principal")
	principalCharmRelation := s.addCharmRelation(c, s.fakeCharmUUID2, charm.Relation{
		Name: "requires", Role: charm.RoleRequirer, Scope: charm.ScopeContainer,
	})
	subordinateEndpoint := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	principalAEndpoint := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, principalCharmRelation)
	principalBEndpoint := s.addApplicationEndpoint(c, principalB, principalCharmRelation)
	s.addApplicationEndpoint(c, unrelatedPrincipal, principalCharmRelation)

	for _, test := range []struct {
		app      coreapplication.UUID
		endpoint string
	}{
		{s.fakeApplicationUUID2, principalAEndpoint},
		{principalB, principalBEndpoint},
	} {
		relationUUID := s.addRelation(c)
		s.addRelationEndpoint(c, relationUUID, subordinateEndpoint)
		s.addRelationEndpoint(c, relationUUID, test.endpoint)

		result, err := s.state.GetOtherRelatedEndpointApplicationData(c.Context(), relationUUID, s.fakeApplicationUUID1)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(result, tc.DeepEquals, domainrelation.OtherApplicationForWatcher{
			ApplicationID: test.app,
			Subordinate:   false,
		})

		result, err = s.state.GetOtherRelatedEndpointApplicationData(c.Context(), relationUUID, test.app)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(result, tc.DeepEquals, domainrelation.OtherApplicationForWatcher{
			ApplicationID: s.fakeApplicationUUID1,
			Subordinate:   true,
		})

		// Sharing a charm and endpoint does not make an application a member.
		var lookupErr error
		err = s.Txn(c, func(ctx context.Context, tx *sqlair.TX) error {
			_, lookupErr = s.state.getOtherApplicationInRelations(ctx, tx, relationUUID.String(), unrelatedPrincipal.String())
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(lookupErr, tc.ErrorIs, sqlair.ErrNoRows)
	}
}

func (s *relationSuite) TestGetOtherApplicationInRelationsMissingEndpoints(c *tc.C) {
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	endpoint := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID, endpoint)

	for _, test := range []struct {
		relationUUID corerelation.UUID
		appUUID      coreapplication.UUID
	}{
		// A surviving local endpoint cannot fabricate a remote application.
		{relUUID, s.fakeApplicationUUID1},
		// An application with no local endpoint is not part of the relation.
		{relUUID, s.fakeApplicationUUID2},
		{corerelationtesting.GenRelationUUID(c), s.fakeApplicationUUID1},
	} {
		var app string
		var lookupErr error
		err := s.Txn(c, func(ctx context.Context, tx *sqlair.TX) error {
			// Capture the lookup error before the domain boundary masks it.
			app, lookupErr = s.state.getOtherApplicationInRelations(ctx, tx, test.relationUUID.String(), test.appUUID.String())
			return nil
		})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(lookupErr, tc.ErrorIs, sqlair.ErrNoRows)
		c.Check(app, tc.Equals, "")
	}
}

func (s *relationSuite) TestInitialWatchLifeSuspendedStatusForSubordinate(c *tc.C) {
	s.addCharmMetadata(c, s.fakeCharmUUID1, true)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	principalB := s.addApplication(c, s.fakeCharmUUID2, "principal-b")
	otherSubordinate := s.addApplication(c, s.fakeCharmUUID1, "other-subordinate")
	principalCharmRelation := s.addCharmRelation(c, s.fakeCharmUUID2, charm.Relation{
		Name: "requires", Role: charm.RoleRequirer, Scope: charm.ScopeContainer,
	})
	subordinateCharmRelation := s.addCharmRelation(c, s.fakeCharmUUID1, charm.Relation{
		Name: "requires", Role: charm.RoleRequirer, Scope: charm.ScopeContainer,
	})
	// The subordinate charm endpoint is global, but either endpoint declaring
	// container scope makes the relation container scoped. Juju 3.6 normalises
	// both endpoint scopes at relation creation; the view uses relation scope.
	subordinateEndpoint := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	principalAEndpoint := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, principalCharmRelation)
	principalBEndpoint := s.addApplicationEndpoint(c, principalB, principalCharmRelation)
	otherSubordinateEndpoint := s.addApplicationEndpoint(c, otherSubordinate, subordinateCharmRelation)

	// Remote or partially created applications need not have charm metadata.
	noMetadataCharm := s.addCharm(c)
	noMetadataApp := s.addApplication(c, noMetadataCharm, "no-metadata")
	noMetadataCharmRelation := s.addCharmRelation(c, noMetadataCharm, charm.Relation{
		Name: "requires", Role: charm.RoleRequirer, Scope: charm.ScopeGlobal,
	})
	noMetadataEndpoint := s.addApplicationEndpoint(c, noMetadataApp, noMetadataCharmRelation)
	var peerEndpoints [2]string
	for i, scope := range []charm.RelationScope{charm.ScopeGlobal, charm.ScopeContainer} {
		charmRelation := s.addCharmRelation(c, s.fakeCharmUUID1, charm.Relation{
			Name: fmt.Sprintf("peer-%d", i), Role: charm.RolePeer, Scope: scope,
		})
		peerEndpoints[i] = s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelation)
	}
	var shared, principalA, principalBRelations []string
	for _, test := range []struct {
		name      string
		scope     charm.RelationScope
		endpoint  string
		other     string
		principal coreapplication.UUID
		included  bool
	}{
		{"own principal", charm.ScopeContainer, subordinateEndpoint, principalAEndpoint, s.fakeApplicationUUID2, true},
		{"sibling principal sharing a charm", charm.ScopeContainer, subordinateEndpoint, principalBEndpoint, principalB, true},
		{"other subordinate sharing a charm", charm.ScopeContainer, subordinateEndpoint, otherSubordinateEndpoint, "", true},
		{"global without other charm metadata", charm.ScopeGlobal, subordinateEndpoint, noMetadataEndpoint, "", true},
		{"container without other charm metadata", charm.ScopeContainer, subordinateEndpoint, noMetadataEndpoint, "", false},
		{"global peer", charm.ScopeGlobal, peerEndpoints[0], "", "", true},
		{"migrated container peer", charm.ScopeContainer, peerEndpoints[1], "", "", true},
		{"global without other endpoint", charm.ScopeGlobal, subordinateEndpoint, "", "", true},
		{"container without other endpoint", charm.ScopeContainer, subordinateEndpoint, "", "", false},
		{"unrelated relation", charm.ScopeContainer, principalAEndpoint, principalBEndpoint, "", false},
	} {
		c.Logf("adding %s", test.name)
		relUUID := s.addRelationWithScope(c, test.scope)
		s.addRelationEndpoint(c, relUUID, test.endpoint)
		if test.other != "" {
			s.addRelationEndpoint(c, relUUID, test.other)
		}
		if !test.included {
			continue
		}
		switch test.principal {
		case s.fakeApplicationUUID2:
			principalA = append(principalA, relUUID.String())
		case principalB:
			principalBRelations = append(principalBRelations, relUUID.String())
		default:
			shared = append(shared, relUUID.String())
		}
	}
	for _, lifeID := range []int{0, 1, 2} {
		// Eligibility is independent of life; consumers need teardown events.
		s.query(c, "UPDATE relation SET life_id = $1", lifeID)
		for _, test := range []struct {
			principal coreapplication.UUID
			own       []string
		}{
			{s.fakeApplicationUUID2, principalA},
			{principalB, principalBRelations},
		} {
			namespace, query := s.state.InitialWatchLifeSuspendedStatusForSubordinate(s.fakeApplicationUUID1.String(), test.principal.String())
			c.Check(namespace, tc.Equals, "relation")
			initial, err := query(c.Context(), s.TxnRunner())
			c.Assert(err, tc.ErrorIsNil)
			want := append(append([]string(nil), shared...), test.own...)
			c.Check(initial, tc.SameContents, want)
		}
	}
	_, query := s.state.InitialWatchLifeSuspendedStatusForSubordinate(tc.Must(c, coreapplication.NewUUID).String(), s.fakeApplicationUUID2.String())
	initial, err := query(c.Context(), s.TxnRunner())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initial, tc.HasLen, 0)
}

func (s *relationSuite) TestGetRelationEndpointScope(c *tc.C) {
	// Arrange:
	endpoint1 := domainrelation.Endpoint{
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeContainer,
		},
	}

	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelationWithScope(c, charm.ScopeContainer)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Act:
	obtainedScope, err := s.state.GetRelationEndpointScope(c.Context(),
		relationUUID, s.fakeApplicationUUID1)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedScope, tc.Equals, charm.ScopeContainer)
}

func (s *relationSuite) TestGetRelationEndpointScopeRelationNotFound(c *tc.C) {
	// Arrange:
	applicationUUID := tc.Must(c, coreapplication.NewUUID)
	relationUUID := corerelationtesting.GenRelationUUID(c)

	// Act:
	_, err := s.state.GetRelationEndpointScope(c.Context(),
		relationUUID, applicationUUID)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRelationApplicationSettings(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add application settings.
	expectedSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
	}
	for k, v := range expectedSettings {
		s.addRelationApplicationSetting(c, relationEndpointUUID1, k, v)
	}

	// Act:
	settings, err := s.state.GetRelationApplicationSettings(
		c.Context(),
		relationUUID,
		s.fakeApplicationUUID1,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(settings, tc.DeepEquals, expectedSettings)
}

func (s *relationSuite) TestGetRelationApplicationSettingsEmptyList(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Act:
	settings, err := s.state.GetRelationApplicationSettings(
		c.Context(),
		relationUUID,
		s.fakeApplicationUUID1,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(settings, tc.HasLen, 0)
	c.Assert(settings, tc.NotNil)
}

func (s *relationSuite) TestGetRelationApplicationSettingsRelationNotFound(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	relationUUID := corerelationtesting.GenRelationUUID(c)

	// Act:
	_, err := s.state.GetRelationApplicationSettings(c.Context(),
		relationUUID, s.fakeApplicationUUID1)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRelationApplicationSettingsApplicationNotFoundForRelation(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	relationUUID := s.addRelation(c)

	// Act:
	_, err := s.state.GetRelationApplicationSettings(c.Context(),
		relationUUID, s.fakeApplicationUUID1)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.ApplicationNotFoundForRelation)
}

func (s *relationSuite) TestGetRelationUnitsChanges(c *tc.C) {
	// Arrange
	// - 1 application with settings hash => will return a positive revision
	// - 1 unit with no settings hash => will return a version of 0
	// - 1 unit with settings hash => will return a positive revision
	// - 1 unit requested but not found => will be added to departed
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	withSettingAppUUID := s.addApplication(c, charmUUID, "withsetting")
	withSettingAppEndpointUUID := s.addApplicationEndpoint(c, withSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	s.addUnit(c, "withsetting/1", withSettingAppUUID, charmUUID)
	noSettingUnitUUID := s.addUnit(c, "withsetting/0", withSettingAppUUID, charmUUID)
	withSettingUnitUUID := s.addUnit(c, "withsetting/3", withSettingAppUUID, charmUUID)
	withSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, withSettingAppEndpointUUID)
	s.addRelationUnit(c, noSettingUnitUUID, withSettingRelationEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, withSettingUnitUUID, withSettingRelationEndpointUUID)
	s.addRelationUnitSetting(c, relUnitUUID, "foo", "bar")
	s.addRelationApplicationSetting(c, withSettingRelationEndpointUUID, "baz", "simple")
	expected := domainrelation.RelationUnitChange{
		RelationUUID: relationUUID,
		Life:         corelife.Alive,
		UnitsSettings: []domainrelation.UnitSettings{
			{
				UnitID:   0,
				Settings: map[string]string{},
			},
			{
				UnitID:   3,
				Settings: map[string]string{"foo": "bar"},
			},
		},
		ApplicationSettings: map[string]string{"baz": "simple"},
	}

	// Act
	obtained, err := s.state.GetRelationUnitsChanges(c.Context(),
		relationUUID, withSettingAppUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	mc := tc.NewMultiChecker()
	mc.AddExpr("_.AllUnits", tc.SameContents, []int{1, 0, 3})
	mc.AddExpr("_.InScopeUnits", tc.SameContents, []int{0, 3})
	mc.AddExpr("_.UnitsSettings", tc.SameContents, expected.UnitsSettings)
	c.Assert(obtained, mc, expected)
}

func (s *relationSuite) TestGetRelationUnitsChangesRelationNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetRelationUnitsChanges(c.Context(), corerelationtesting.GenRelationUUID(c),
		tc.Must(c, coreapplication.NewUUID))

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetRelationUnitsChangesInScopeWithoutSettings(c *tc.C) {
	// When a unit enters scope but has no relation unit settings
	// rows (e.g. network addresses not yet available), it must still be
	// returned in UnitsSettings with an empty settings map. This ensures
	// consumers of the change always see in-scope units regardless of
	// whether settings have been written.
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	appUUID := s.addApplication(c, charmUUID, "myapp")
	appEndpointUUID := s.addApplicationEndpoint(c, appUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	unitUUID := s.addUnit(c, "myapp/0", appUUID, charmUUID)
	relationEndpointUUID := s.addRelationEndpoint(c, relationUUID, appEndpointUUID)
	// Enter scope but do NOT add any relation_unit_setting rows.
	s.addRelationUnit(c, unitUUID, relationEndpointUUID)

	// Act
	obtained, err := s.state.GetRelationUnitsChanges(c.Context(),
		relationUUID, appUUID)

	// Assert: the unit must still be present in UnitsSettings with empty
	// settings.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained.InScopeUnits, tc.SameContents, []int{0})
	c.Assert(obtained.UnitsSettings, tc.HasLen, 1)
	c.Check(obtained.UnitsSettings[0].UnitID, tc.Equals, 0)
	c.Check(obtained.UnitsSettings[0].Settings, tc.HasLen, 0)
}

func (s *relationSuite) TestGetFullRelationUnitsChange(c *tc.C) {
	// Arrange
	// - 1 application with settings hash => will return a non nil hash
	// - 1 unit with no settings hash => will return a version of 0
	// - 1 unit with settings hash => will return a non nil hash
	// - 1 unit requested but not found => will be added to departed
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	withSettingAppUUID := s.addApplication(c, charmUUID, "withsetting")
	withSettingAppEndpointUUID := s.addApplicationEndpoint(c, withSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	s.addUnit(c, "withsetting/1", withSettingAppUUID, charmUUID)
	noSettingUnitUUID := s.addUnit(c, "withsetting/0", withSettingAppUUID, charmUUID)
	withSettingUnitUUID := s.addUnit(c, "withsetting/3", withSettingAppUUID, charmUUID)
	withSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, withSettingAppEndpointUUID)
	s.addRelationUnit(c, noSettingUnitUUID, withSettingRelationEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, withSettingUnitUUID, withSettingRelationEndpointUUID)
	s.addRelationUnitSetting(c, relUnitUUID, "foo", "bar")
	s.addRelationApplicationSetting(c, withSettingRelationEndpointUUID, "baz", "simple")
	s.setRelationSuspended(c, relationUUID)
	expected := domainrelation.FullRelationUnitChange{
		RelationUnitChange: domainrelation.RelationUnitChange{
			RelationUUID: relationUUID,
			Life:         corelife.Alive,
			UnitsSettings: []domainrelation.UnitSettings{
				{
					UnitID:   0,
					Settings: map[string]string{},
				},
				{
					UnitID:   3,
					Settings: map[string]string{"foo": "bar"},
				},
			},
			ApplicationSettings: map[string]string{"baz": "simple"},
		},
		Suspended: true,
		//SuspendedReason: "it's a test",
	}

	// Act
	obtained, err := s.state.GetFullRelationUnitsChange(c.Context(),
		relationUUID, withSettingAppUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	mc := tc.NewMultiChecker()
	mc.AddExpr("_.RelationUnitChange.AllUnits", tc.SameContents, []int{1, 0, 3})
	mc.AddExpr("_.RelationUnitChange.InScopeUnits", tc.SameContents, []int{0, 3})
	mc.AddExpr("_.RelationUnitChange.UnitsSettings", tc.SameContents, expected.RelationUnitChange.UnitsSettings)
	mc.AddExpr("_.Macaroons", tc.Ignore)
	c.Check(obtained, mc, expected)
}

func (s *relationSuite) TestGetFullRelationUnitsChangeRelationNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetFullRelationUnitsChange(c.Context(), corerelationtesting.GenRelationUUID(c),
		tc.Must(c, coreapplication.NewUUID))

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetInScopeUnits(c *tc.C) {
	// Arrange
	charm1RelationUUID := s.fakeCharmRelationProvidesUUID
	charm2RelationUUID := s.addCharmRelationWithDefaults(c, s.fakeCharmUUID2)

	app1epUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charm1RelationUUID)
	app2epUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charm2RelationUUID)

	app1unit0 := s.addUnit(c, "app1/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	app1unit1 := s.addUnit(c, "app1/1", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	s.addUnit(c, "app1/2", s.fakeApplicationUUID1, s.fakeCharmUUID1)

	app2unit0 := s.addUnit(c, "app2/0", s.fakeApplicationUUID2, s.fakeCharmUUID2)
	app2unit1 := s.addUnit(c, "app2/1", s.fakeApplicationUUID2, s.fakeCharmUUID2)

	relUUID := s.addRelation(c)
	app1RelEpUUID := s.addRelationEndpoint(c, relUUID, app1epUUID)
	app2RelEpUUID := s.addRelationEndpoint(c, relUUID, app2epUUID)

	// Arrange: for app 1, units 0 and 1 are in scope
	s.addRelationUnit(c, app1unit0, app1RelEpUUID)
	s.addRelationUnit(c, app1unit1, app1RelEpUUID)
	s.addRelationUnit(c, app2unit0, app2RelEpUUID)
	s.addRelationUnit(c, app2unit1, app2RelEpUUID)

	// Act
	units, err := s.state.GetInScopeUnits(c.Context(), s.fakeApplicationUUID1.String(), relUUID.String())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(units, tc.SameContents, []string{"app1/0", "app1/1"})
}

func (s *relationSuite) TestGetInScopeUnitsApplicationNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetInScopeUnits(c.Context(), "not-found", "not-found")
	// Assert
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *relationSuite) TestGetInScopeUnitsRelationNotFound(c *tc.C) {
	// Act
	_, err := s.state.GetInScopeUnits(c.Context(), s.fakeApplicationUUID1.String(), "not-found")
	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestGetUnitSetingsForUnits(c *tc.C) {
	// Arrange
	app1epUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)

	unit0 := s.addUnit(c, "app1/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	unit1 := s.addUnit(c, "app1/1", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	s.addUnit(c, "app1/2", s.fakeApplicationUUID1, s.fakeCharmUUID1)

	relUUID := s.addRelation(c)
	relEp := s.addRelationEndpoint(c, relUUID, app1epUUID)

	unit0RelUnit := s.addRelationUnit(c, unit0, relEp)
	unit1RelUnit := s.addRelationUnit(c, unit1, relEp)
	s.addRelationUnitSetting(c, unit0RelUnit, "foo", "bar")
	s.addRelationUnitSetting(c, unit1RelUnit, "bar", "foo")

	// Act
	unitSettings, err := s.state.GetUnitSettingsForUnits(c.Context(), relUUID.String(), []string{"app1/0", "app1/1", "app1/2"})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitSettings, tc.SameContents, []domainrelation.UnitSettings{{
		UnitID:   0,
		Settings: map[string]string{"foo": "bar"},
	}, {
		UnitID:   1,
		Settings: map[string]string{"bar": "foo"},
	}})
}

func (s *relationSuite) TestGetUnitSettingForUnitsMultipleRelations(c *tc.C) {
	app1epUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)

	unit := s.addUnit(c, "app1/0", s.fakeApplicationUUID1, s.fakeCharmUUID1)

	rel0UUID := s.addRelation(c)
	rel0Ep := s.addRelationEndpoint(c, rel0UUID, app1epUUID)
	rel1UUID := s.addRelation(c)
	rel1Ep := s.addRelationEndpoint(c, rel1UUID, app1epUUID)

	rel0RelUnit := s.addRelationUnit(c, unit, rel0Ep)
	rel1RelUnit := s.addRelationUnit(c, unit, rel1Ep)
	s.addRelationUnitSetting(c, rel0RelUnit, "foo", "bar")
	s.addRelationUnitSetting(c, rel1RelUnit, "bar", "foo")

	// Act
	unitSettings, err := s.state.GetUnitSettingsForUnits(c.Context(), rel0UUID.String(), []string{"app1/0"})

	// Assert - only rel 0 settings are returned
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitSettings, tc.SameContents, []domainrelation.UnitSettings{{
		UnitID:   0,
		Settings: map[string]string{"foo": "bar"},
	}})
}

func (s *relationSuite) TestGetUnitSettingsForUnitsNoUnits(c *tc.C) {
	// Arrange
	relUUID := s.addRelation(c)

	// Act
	unitSettings, err := s.state.GetUnitSettingsForUnits(c.Context(), relUUID.String(), []string{})

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitSettings, tc.HasLen, 0)
}

func (s *relationSuite) TestGetRelationUnitChanges(c *tc.C) {
	// Arrange
	// - 1 application with no settings hash => will return a version of 0
	// - 1 application with settings hash => will return a non nil hash
	// - 1 unit with no settings hash => will return a version of 0
	// - 1 unit with settings hash => will return a non nil hash
	// - 1 unit requested but not found => will be added to departed
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	noSettingAppUUID := s.addApplication(c, charmUUID, "noSetting")
	withSettingAppUUID := s.addApplication(c, charmUUID, "withSetting")
	noSettingAppEndpointUUID := s.addApplicationEndpoint(c, noSettingAppUUID, charmRelationUUID)
	withSettingAppEndpointUUID := s.addApplicationEndpoint(c, withSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	departedUnitUUID := s.addUnit(c, "noSetting/1", noSettingAppUUID, charmUUID)
	noSettingUnitUUID := s.addUnit(c, "noSetting/0", noSettingAppUUID, charmUUID)
	withSettingUnitUUID := s.addUnit(c, "withSetting/0", withSettingAppUUID, charmUUID)
	noSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, noSettingAppEndpointUUID)
	withSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, withSettingAppEndpointUUID)
	s.addRelationUnit(c, noSettingUnitUUID, noSettingRelationEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, withSettingUnitUUID, withSettingRelationEndpointUUID)
	s.addRelationUnitSettingsHash(c, relUnitUUID, "42", 1)
	s.addRelationApplicationSettingsHash(c, withSettingRelationEndpointUUID, "84", 2)

	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) cannot get the DB: %s", errors.ErrorStack(err)))

	// Act
	var changes domainrelation.RelationUnitsChange
	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		changes, err = s.state.GetRelationUnitChanges(ctx,
			relationUUID.String(),
			[]coreunit.UUID{noSettingUnitUUID, withSettingUnitUUID, departedUnitUUID},
			[]coreapplication.UUID{noSettingAppUUID, withSettingAppUUID},
		)
		return err
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) unexpected error: %s", errors.ErrorStack(err)))
	c.Check(changes.Changed, tc.DeepEquals, map[coreunit.Name]int64{
		"noSetting/0":   0,
		"withSetting/0": 1,
	})
	c.Check(changes.AppChanged, tc.DeepEquals, map[string]int64{
		"noSetting":   0,
		"withSetting": 2,
	})
	c.Assert(changes.Departed, tc.SameContents, []coreunit.Name{"noSetting/1"})
}

func (s *relationSuite) TestGetRelationUnitChangesUsesDepartureTombstone(c *tc.C) {
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	applicationUUID := s.addApplication(c, charmUUID, "application")
	applicationEndpointUUID := s.addApplicationEndpoint(c, applicationUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	relationEndpointUUID := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID)
	unitUUID := s.addUnit(c, "application/0", applicationUUID, charmUUID)
	s.addRelationUnit(c, unitUUID, relationEndpointUUID)

	_, err := s.DB().ExecContext(c.Context(), "DELETE FROM relation_unit WHERE unit_uuid = $1", unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), "DELETE FROM unit WHERE uuid = $1", unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	changes, err := s.state.GetRelationUnitChanges(
		c.Context(), relationUUID.String(), []coreunit.UUID{unitUUID}, nil,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.Departed, tc.DeepEquals, []coreunit.Name{"application/0"})
}

func (s *relationSuite) TestGetRelationUnitChangesForDifferentRelationUUID(c *tc.C) {
	// Arrange
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	noSettingAppUUID := s.addApplication(c, charmUUID, "noSetting")
	withSettingAppUUID := s.addApplication(c, charmUUID, "withSetting")
	noSettingAppEndpointUUID := s.addApplicationEndpoint(c, noSettingAppUUID, charmRelationUUID)
	withSettingAppEndpointUUID := s.addApplicationEndpoint(c, withSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	departedUnitUUID := s.addUnit(c, "noSetting/1", noSettingAppUUID, charmUUID)
	noSettingUnitUUID := s.addUnit(c, "noSetting/0", noSettingAppUUID, charmUUID)
	withSettingUnitUUID := s.addUnit(c, "withSetting/0", withSettingAppUUID, charmUUID)
	noSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, noSettingAppEndpointUUID)
	withSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, withSettingAppEndpointUUID)
	s.addRelationUnit(c, noSettingUnitUUID, noSettingRelationEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, withSettingUnitUUID, withSettingRelationEndpointUUID)
	s.addRelationUnitSettingsHash(c, relUnitUUID, "42", 1)
	s.addRelationApplicationSettingsHash(c, withSettingRelationEndpointUUID, "84", 2)

	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) cannot get the DB: %s", errors.ErrorStack(err)))

	relationUUID2 := s.addRelation(c)

	// Act
	var changes domainrelation.RelationUnitsChange
	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		changes, err = s.state.GetRelationUnitChanges(ctx,
			relationUUID2.String(),
			[]coreunit.UUID{noSettingUnitUUID, withSettingUnitUUID, departedUnitUUID},
			[]coreapplication.UUID{noSettingAppUUID, withSettingAppUUID},
		)
		return err
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) unexpected error: %s", errors.ErrorStack(err)))
	c.Assert(changes.Changed, tc.HasLen, 0)
	c.Assert(changes.AppChanged, tc.HasLen, 0)
}

func (s *relationSuite) TestGetRelationUnitChangesEmptyArgs(c *tc.C) {

	// Arrange
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) cannot get the DB: %s", errors.ErrorStack(err)))

	// Act
	var changes domainrelation.RelationUnitsChange
	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		changes, err = s.state.GetRelationUnitChanges(ctx, "", nil, nil)
		return err
	})

	// Assert
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) unexpected error: %s", errors.ErrorStack(err)))
	c.Check(changes, tc.DeepEquals, domainrelation.RelationUnitsChange{
		Changed:    map[coreunit.Name]int64{},
		AppChanged: map[string]int64{},
		Departed:   []coreunit.Name{},
	})
}

func (s *relationSuite) TestGetPrincipalSubordinateApplicationUUIDs(c *tc.C) {
	// Arrange: Populate charm metadata with subordinate data.
	subordinateCharm := s.fakeCharmUUID1
	subordinateAppUUID := s.fakeApplicationUUID1
	principalCharm := s.fakeCharmUUID2
	principalAppUUID := s.fakeApplicationUUID2
	s.addCharmMetadata(c, subordinateCharm, true)
	s.addCharmMetadata(c, principalCharm, false)

	// Arrange: create principal and subordinate units, then link
	subordinateUnitName := coreunittesting.GenNewName(c, "app1/0")
	subordinateUnitUUID := s.addUnit(c, subordinateUnitName, subordinateAppUUID, subordinateCharm)
	principalUnitName := coreunittesting.GenNewName(c, "app2/0")
	principalUnitUUID := s.addUnit(c, principalUnitName, principalAppUUID, principalCharm)
	s.setUnitSubordinate(c, subordinateUnitUUID, principalUnitUUID)

	// Act
	obtainedPrincipal, obtainedSubordinate, err := s.state.GetPrincipalSubordinateApplicationUUIDs(
		c.Context(), subordinateUnitUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedPrincipal, tc.Equals, principalAppUUID)
	c.Check(obtainedSubordinate, tc.Equals, subordinateAppUUID)
}

func (s *relationSuite) TestGetPrincipalSubordinateApplicationUUIDsPrincipalOnly(c *tc.C) {
	// Arrange: Populate charm metadata with subordinate data.
	principalCharm := s.fakeCharmUUID1
	principalAppUUID := s.fakeApplicationUUID2
	s.addCharmMetadata(c, principalCharm, false)

	// Arrange: create principal unit
	principalUnitName := coreunittesting.GenNewName(c, "app2/0")
	principalUnitUUID := s.addUnit(c, principalUnitName, principalAppUUID, principalCharm)

	// Act
	obtainedPrincipal, obtainedSubordinate, err := s.state.GetPrincipalSubordinateApplicationUUIDs(
		c.Context(), principalUnitUUID)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedPrincipal, tc.Equals, principalAppUUID)
	c.Check(obtainedSubordinate.String(), tc.Equals, "")
}

func (s *relationSuite) TestGetRelationUnitSettings(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Add application settings.
	expectedSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
	}
	for k, v := range expectedSettings {
		s.addRelationUnitSetting(c, relationUnitUUID, k, v)
	}

	// Act:
	settings, err := s.state.GetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(settings, tc.DeepEquals, expectedSettings)
}

func (s *relationSuite) TestGetRelationUnitSettingsEmptyList(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Act:
	settings, err := s.state.GetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(settings, tc.HasLen, 0)
	c.Assert(settings, tc.NotNil)
}

func (s *relationSuite) TestGetRelationUnitSettingsRelationUnitNotFound(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	relationUnitUUID := corerelationtesting.GenRelationUnitUUID(c)

	// Act:
	_, err := s.state.GetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationUnitNotFound)
}

func (s *relationSuite) TestSetRelationUnitSettings(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Declare settings and add initial settings.
	initialSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
		"key3": "value3",
	}
	settingsUpdate := map[string]string{
		"key2": "value22",
	}
	expectedSettings := map[string]string{
		"key1": "value1",
		"key2": "value22",
	}
	for k, v := range initialSettings {
		s.addRelationUnitSetting(c, relationUnitUUID, k, v)
	}

	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		settingsUpdate,
		[]string{"key3"},
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	foundSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Assert(foundSettings, tc.DeepEquals, expectedSettings)
}

func (s *relationSuite) TestSetRelationUnitSettingsExceedMaxSize(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		map[string]string{
			"key": strings.Repeat("a", quota.MaxRelationSettingsSize+1),
		},
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, coreerrors.QuotaLimitExceeded)

	foundSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Assert(foundSettings, tc.HasLen, 0)
}

func (s *relationSuite) TestSetRelationUnitSettingsNothingToSet(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Declare settings and add initial settings.
	initialSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
		"key3": "value3",
	}
	expectedSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
	}
	for k, v := range initialSettings {
		s.addRelationUnitSetting(c, relationUnitUUID, k, v)
	}

	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		nil,
		[]string{"key3"},
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	foundSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Assert(foundSettings, tc.DeepEquals, expectedSettings)
}

func (s *relationSuite) TestSetRelationUnitSettingsNothingToUnset(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Declare settings and add initial settings.
	initialSettings := map[string]string{
		"key1": "value1",
		"key2": "value2",
		"key3": "value3",
	}
	settingsUpdate := map[string]string{
		"key2": "value22",
		"key3": "value3bis",
	}
	expectedSettings := map[string]string{
		"key1": "value1",
		"key2": "value22",
		"key3": "value3bis",
	}
	for k, v := range initialSettings {
		s.addRelationUnitSetting(c, relationUnitUUID, k, v)
	}

	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		settingsUpdate,
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	foundSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Assert(foundSettings, tc.DeepEquals, expectedSettings)
}

func (s *relationSuite) TestSetRelationUnitSettingsNilMap(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		nil,
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	foundSettings := s.getRelationUnitSettings(c, relationUnitUUID)
	c.Assert(foundSettings, tc.HasLen, 0)
}

// TestSetRelationUnitSettingsCheckHash checks that the settings hash is
// updated when the settings are updated.
func (s *relationSuite) TestSetRelationUnitSettingsHashUpdated(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Add some initial settings, this will also set the hash.
	initialSettings := map[string]string{
		"key1": "value1",
	}
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		initialSettings,
		nil,
	)

	c.Assert(err, tc.ErrorIsNil)

	initialHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)

	// Act:
	err = s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		map[string]string{
			"key1": "value2",
		},
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	// Assert: Check the hash has changed.
	foundHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)
	c.Assert(initialHash, tc.Not(tc.Equals), foundHash)
}

// TestSetRelationUnitSettingsHashConstant checks that the settings hash
// is stays the same if the update does not actually change the settings.
func (s *relationSuite) TestSetRelationUnitSettingsHashConstant(c *tc.C) {
	// Arrange: Add relation with one endpoint.
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the relation.
	unitName := coreunittesting.GenNewName(c, "app/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID, relationEndpointUUID1)

	// Arrange: Add some initial settings, this will also set the hash.
	settings := map[string]string{
		"key1": "value1",
	}
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		settings,
		nil,
	)
	c.Assert(err, tc.ErrorIsNil)

	initialHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)

	// Act:
	err = s.state.SetRelationUnitSettings(
		c.Context(),
		relationUnitUUID,
		settings,
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIsNil, tc.Commentf(errors.ErrorStack(err)))

	// Assert: Check the hash has changed.
	foundHash := s.getRelationUnitSettingsHash(c, relationUnitUUID)
	c.Assert(initialHash, tc.Equals, foundHash)
}

func (s *relationSuite) TestSetRelationUnitSettingsRelationUnitNotFound(c *tc.C) {
	// Act:
	err := s.state.SetRelationUnitSettings(
		c.Context(),
		"bad-uuid",
		map[string]string{"key": "value"},
		nil,
	)

	// Assert:
	c.Assert(err, tc.ErrorIs, relationerrors.RelationUnitNotFound)
}

// TestApplicationRelationsInfo tests getting ApplicationRelationsInfo for
// an application related to 2 other applications.
func (s *relationSuite) TestApplicationRelationsInfo(c *tc.C) {
	// Arrange: add application endpoints for the 2 default applications.
	appEndpoint1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	charm2RelationUUID := s.addCharmRelationWithDefaults(c, s.fakeCharmUUID2)
	appEndpoint2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charm2RelationUUID)

	// Add a third application with 2 units, this is the one tested.
	charm3 := s.addCharm(c)
	app3 := s.addApplication(c, charm3, "three")
	charm3RelationUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:  "relation",
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	})
	appEndpoint3 := s.addApplicationEndpoint(c, app3, charm3RelationUUID)
	unit1 := s.addUnit(c, "three/0", app3, charm3)
	unit2 := s.addUnit(c, "three/1", app3, charm3)

	// Relate applications 1 and 3. Both of the remote (application 1) units
	// are in scope and have settings.
	relID1 := 3
	relUUID1 := s.addRelationWithID(c, relID1)
	relEndpoint1 := s.addRelationEndpoint(c, relUUID1, appEndpoint1)
	relEndpoint13 := s.addRelationEndpoint(c, relUUID1, appEndpoint3)
	app1Unit0 := s.addUnit(c, coreunit.Name(s.fakeApplicationName1+"/0"), s.fakeApplicationUUID1, s.fakeCharmUUID1)
	app1Unit1 := s.addUnit(c, coreunit.Name(s.fakeApplicationName1+"/1"), s.fakeApplicationUUID1, s.fakeCharmUUID1)
	rel1unit1 := s.addRelationUnit(c, app1Unit0, relEndpoint1)
	rel1unit2 := s.addRelationUnit(c, app1Unit1, relEndpoint1)
	s.addRelationUnitSetting(c, rel1unit1, "foo", "bar")
	s.addRelationUnitSetting(c, rel1unit2, "foo", "baz")
	// Add application 3's local units to the relation as well (for symmetry
	// with a real deployment) but note that for non-peer relations only the
	// remote application's units are returned.
	s.addRelationUnit(c, unit1, relEndpoint13)
	s.addRelationUnit(c, unit2, relEndpoint13)
	rel13Data := domainrelation.EndpointRelationData{
		RelationID:      3,
		Endpoint:        "relation",
		RelatedEndpoint: "fake-provides",
		ApplicationData: map[string]string{},
		UnitRelationData: map[string]domainrelation.RelationData{
			s.fakeApplicationName1 + "/0": {
				InScope:  true,
				UnitData: map[string]string{"foo": "bar"},
			},
			s.fakeApplicationName1 + "/1": {
				InScope:  true,
				UnitData: map[string]string{"foo": "baz"},
			},
		},
	}

	// Relate applications 2 and 3. Application 3 has application settings.
	relID2 := 4
	relUUID2 := s.addRelationWithID(c, relID2)
	_ = s.addRelationEndpoint(c, relUUID2, appEndpoint2)
	relEndpoint23 := s.addRelationEndpoint(c, relUUID2, appEndpoint3)
	s.addRelationApplicationSetting(c, relEndpoint23, "one", "two")
	_ = s.addUnit(c, coreunit.Name(s.fakeApplicationName2+"/0"), s.fakeApplicationUUID2, s.fakeCharmUUID2)
	_ = s.addUnit(c, coreunit.Name(s.fakeApplicationName2+"/1"), s.fakeApplicationUUID2, s.fakeCharmUUID2)
	rel23Data := domainrelation.EndpointRelationData{
		RelationID:      4,
		Endpoint:        "relation",
		RelatedEndpoint: "fake-provides",
		ApplicationData: map[string]string{"one": "two"},
		UnitRelationData: map[string]domainrelation.RelationData{
			s.fakeApplicationName2 + "/0": {InScope: false},
			s.fakeApplicationName2 + "/1": {InScope: false},
		},
	}

	expectedData := []domainrelation.EndpointRelationData{
		rel13Data,
		rel23Data,
	}

	// Act:
	results, err := s.state.ApplicationRelationsInfo(c.Context(), app3)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 2)
	c.Assert(results, tc.DeepEquals, expectedData)
}

// TestApplicationRelationsInfo tests getting ApplicationRelationsInfo for
// an application with a peer relation.
func (s *relationSuite) TestApplicationRelationsInfoPeerRelation(c *tc.C) {
	// Arrange: add a third application with 2 units, this is the one tested.
	charm3 := s.addCharm(c)
	app3 := s.addApplication(c, charm3, "three")
	charm3RelationUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:  "peer-relation",
		Role:  charm.RolePeer,
		Scope: charm.ScopeGlobal,
	})
	appEndpoint3 := s.addApplicationEndpoint(c, app3, charm3RelationUUID)
	unit1 := s.addUnit(c, "three/0", app3, charm3)
	unit2 := s.addUnit(c, "three/1", app3, charm3)

	// Relate applications 1 and 3. Both of application 3's units
	// are in scope and have settings.
	relID3 := 3
	relUUID3 := s.addRelationWithID(c, relID3)
	relEndpoint3 := s.addRelationEndpoint(c, relUUID3, appEndpoint3)
	_ = s.addRelationUnit(c, unit1, relEndpoint3)
	rel1unit2 := s.addRelationUnit(c, unit2, relEndpoint3)
	s.addRelationUnitSetting(c, rel1unit2, "foo", "baz")
	rel3Data := domainrelation.EndpointRelationData{
		RelationID:      3,
		Endpoint:        "peer-relation",
		RelatedEndpoint: "peer-relation",
		ApplicationData: map[string]string{},
		UnitRelationData: map[string]domainrelation.RelationData{
			"three/0": {
				InScope:  true,
				UnitData: map[string]string{},
			},
			"three/1": {
				InScope:  true,
				UnitData: map[string]string{"foo": "baz"},
			},
		},
	}

	expectedData := []domainrelation.EndpointRelationData{
		rel3Data,
	}

	// Act:
	results, err := s.state.ApplicationRelationsInfo(c.Context(), app3)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expectedData)
}

// TestApplicationRelationsInfoPeerRelationLast verifies that a peer relation
// is ordered after a regular relation for the same application.
func (s *relationSuite) TestApplicationRelationsInfoPeerRelationLast(c *tc.C) {
	// Arrange: add application endpoints for the 2 default applications.
	appEndpoint1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)

	// Add a third application with 2 units, this is the one tested.
	charm3 := s.addCharm(c)
	app3 := s.addApplication(c, charm3, "three")
	charm3RegularUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:      "relation",
		Role:      charm.RoleRequirer,
		Interface: "fake-provides",
		Scope:     charm.ScopeGlobal,
	})
	appEndpoint3 := s.addApplicationEndpoint(c, app3, charm3RegularUUID)
	charm3PeerUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:  "peer-relation",
		Role:  charm.RolePeer,
		Scope: charm.ScopeGlobal,
	})
	appEndpointPeer := s.addApplicationEndpoint(c, app3, charm3PeerUUID)
	unit1 := s.addUnit(c, "three/0", app3, charm3)
	unit2 := s.addUnit(c, "three/1", app3, charm3)

	// Add a peer relation first, then a regular relation. The result should
	// still be ordered with the regular relation first and the peer last.
	relIDPeer := 3
	relUUIDPeer := s.addRelationWithID(c, relIDPeer)
	relEndpointPeer := s.addRelationEndpoint(c, relUUIDPeer, appEndpointPeer)
	_ = s.addRelationUnit(c, unit1, relEndpointPeer)
	relPeerUnit2 := s.addRelationUnit(c, unit2, relEndpointPeer)
	s.addRelationUnitSetting(c, relPeerUnit2, "foo", "baz")
	relPeerData := domainrelation.EndpointRelationData{
		RelationID:      3,
		Endpoint:        "peer-relation",
		RelatedEndpoint: "peer-relation",
		ApplicationData: map[string]string{},
		UnitRelationData: map[string]domainrelation.RelationData{
			"three/0": {
				InScope:  true,
				UnitData: map[string]string{},
			},
			"three/1": {
				InScope:  true,
				UnitData: map[string]string{"foo": "baz"},
			},
		},
	}

	relIDRegular := 4
	relUUIDRegular := s.addRelationWithID(c, relIDRegular)
	relEndpoint1 := s.addRelationEndpoint(c, relUUIDRegular, appEndpoint1)
	relEndpointRegular := s.addRelationEndpoint(c, relUUIDRegular, appEndpoint3)
	app1Unit0 := s.addUnit(c, coreunit.Name(s.fakeApplicationName1+"/0"), s.fakeApplicationUUID1, s.fakeCharmUUID1)
	app1Unit1 := s.addUnit(c, coreunit.Name(s.fakeApplicationName1+"/1"), s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relRegularUnit1 := s.addRelationUnit(c, app1Unit0, relEndpoint1)
	relRegularUnit2 := s.addRelationUnit(c, app1Unit1, relEndpoint1)
	// Add application 3's local units to the relation as well (for symmetry
	// with a real deployment) but note that for non-peer relations only the
	// remote application's units are returned.
	s.addRelationUnit(c, unit1, relEndpointRegular)
	s.addRelationUnit(c, unit2, relEndpointRegular)
	s.addRelationUnitSetting(c, relRegularUnit1, "foo", "bar")
	s.addRelationUnitSetting(c, relRegularUnit2, "foo", "baz")
	relRegularData := domainrelation.EndpointRelationData{
		RelationID:      4,
		Endpoint:        "relation",
		RelatedEndpoint: "fake-provides",
		ApplicationData: map[string]string{},
		UnitRelationData: map[string]domainrelation.RelationData{
			s.fakeApplicationName1 + "/0": {
				InScope:  true,
				UnitData: map[string]string{"foo": "bar"},
			},
			s.fakeApplicationName1 + "/1": {
				InScope:  true,
				UnitData: map[string]string{"foo": "baz"},
			},
		},
	}

	expectedData := []domainrelation.EndpointRelationData{
		relRegularData,
		relPeerData,
	}

	// Act:
	results, err := s.state.ApplicationRelationsInfo(c.Context(), app3)

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.DeepEquals, expectedData)
}

func (s *relationSuite) TestApplicationRelationsInfoNoApp(c *tc.C) {
	// Arrange:
	appID := tc.Must(c, coreapplication.NewUUID)

	// Act:
	_, err := s.state.ApplicationRelationsInfo(c.Context(), appID)

	// Assert: fail if the application does not exist.
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *relationSuite) TestApplicationRelationsInfoNoRelations(c *tc.C) {
	// Act:
	_, err := s.state.ApplicationRelationsInfo(c.Context(), s.fakeApplicationUUID1)

	// Assert: do not fail if an application has no relations.
	c.Assert(err, tc.ErrorIsNil)
}

func (s *relationSuite) TestGetGoalStateRelationDataForApplication(c *tc.C) {
	// Arrange: add application endpoints for the 2 default applications.
	appEndpoint1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	charm2RelationUUID := s.addCharmRelationWithDefaults(c, s.fakeCharmUUID2)
	appEndpoint2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charm2RelationUUID)

	// Add a third application with 2 units, this is the one tested.
	charm3 := s.addCharm(c)
	appName3 := "three"
	app3 := s.addApplication(c, charm3, appName3)
	relationName3 := "relation"
	charm3RelationUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:  relationName3,
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	})
	appEndpoint3 := s.addApplicationEndpoint(c, app3, charm3RelationUUID)

	testTime := time.Now().UTC()

	// Relate applications 1 and 3.
	relID1 := 3
	relUUID1 := s.addRelationWithID(c, relID1)
	s.setRelationStatus(c, relUUID1, corestatus.Joining, testTime)
	_ = s.addRelationEndpoint(c, relUUID1, appEndpoint1)
	_ = s.addRelationEndpoint(c, relUUID1, appEndpoint3)

	// Relate applications 2 and 3.
	relID2 := 4
	relUUID2 := s.addRelationWithID(c, relID2)
	s.setRelationStatus(c, relUUID2, corestatus.Joined, testTime)
	_ = s.addRelationEndpoint(c, relUUID2, appEndpoint2)
	_ = s.addRelationEndpoint(c, relUUID2, appEndpoint3)

	expected := []domainrelation.GoalStateRelationData{
		{
			EndpointIdentifiers: []corerelation.EndpointIdentifier{
				{
					ApplicationName: appName3,
					EndpointName:    relationName3,
					Role:            charm.RoleRequirer,
				}, {
					ApplicationName: s.fakeApplicationName1,
					EndpointName:    "fake-provides",
					Role:            charm.RoleProvider,
				},
			},
			Since:  &testTime,
			Status: corestatus.Joining,
		}, {
			EndpointIdentifiers: []corerelation.EndpointIdentifier{
				{
					ApplicationName: appName3,
					EndpointName:    relationName3,
					Role:            charm.RoleRequirer,
				}, {
					ApplicationName: s.fakeApplicationName2,
					EndpointName:    "fake-provides",
					Role:            charm.RoleProvider,
				},
			},
			Since:  &testTime,
			Status: corestatus.Joined,
		},
	}

	// Act
	obtained, err := s.state.GetGoalStateRelationDataForApplication(c.Context(), app3)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtained, tc.HasLen, 2)
	c.Assert(obtained, tc.SameContents, expected)
}

func (s *relationSuite) TestGetGoalStateRelationDataForApplicationNoRows(c *tc.C) {
	// Act
	_, err := s.state.GetGoalStateRelationDataForApplication(c.Context(), s.fakeApplicationUUID1)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *relationSuite) TestIsPeerRelation(c *tc.C) {
	// Arrange: add peer relation.
	peerEndpoint := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-3",
			Role:      charm.RolePeer,
			Interface: "peer",
			Scope:     charm.ScopeContainer,
		},
	}
	charmRelationUUID3 := s.addCharmRelation(c, s.fakeCharmUUID1, peerEndpoint.Relation)
	applicationEndpointUUID3 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID3)
	peerRelationUUID := s.addRelation(c)
	_ = s.addRelationEndpoint(c, peerRelationUUID, applicationEndpointUUID3)

	// Act
	obtained, err := s.state.IsPeerRelation(c.Context(), peerRelationUUID.String())

	// Assert
	c.Check(err, tc.ErrorIsNil)
	c.Check(obtained, tc.IsTrue)
}

func (s *relationSuite) TestIsPeerRelationNotPeer(c *tc.C) {
	// Arrange: add application endpoints for the 2 default applications.
	appEndpoint1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, s.fakeCharmRelationProvidesUUID)
	charm2RelationUUID := s.addCharmRelationWithDefaults(c, s.fakeCharmUUID2)
	appEndpoint2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charm2RelationUUID)

	// Add a third application with 2 units, this is the one tested.
	charm3 := s.addCharm(c)
	appName3 := "three"
	app3 := s.addApplication(c, charm3, appName3)
	relationName3 := "relation"
	charm3RelationUUID := s.addCharmRelation(c, charm3, charm.Relation{
		Name:  relationName3,
		Role:  charm.RoleRequirer,
		Scope: charm.ScopeGlobal,
	})
	appEndpoint3 := s.addApplicationEndpoint(c, app3, charm3RelationUUID)

	// Relate applications 1 and 3.
	relUUID1 := s.addRelation(c)
	_ = s.addRelationEndpoint(c, relUUID1, appEndpoint1)
	_ = s.addRelationEndpoint(c, relUUID1, appEndpoint3)

	// Relate applications 2 and 3.
	relUUID2 := s.addRelation(c)
	_ = s.addRelationEndpoint(c, relUUID2, appEndpoint2)
	_ = s.addRelationEndpoint(c, relUUID2, appEndpoint3)

	// Act
	obtained, err := s.state.IsPeerRelation(c.Context(), relUUID1.String())

	// Assert
	c.Check(err, tc.ErrorIsNil)
	c.Check(obtained, tc.IsFalse)
}

func (s *relationSuite) TestIsPeerRelationNotFound(c *tc.C) {
	obtained, err := s.state.IsPeerRelation(c.Context(), "non-existent-relation-uuid")
	c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound)
	c.Check(obtained, tc.IsFalse)
}

// TestInferRelationUUIDByEndpoints tests InferRelationUUIDByEndpoints
// method to find an relation UUID. The methods called are also well
// tested in other methods.
func (s *relationSuite) TestInferRelationUUIDByEndpoints(c *tc.C) {
	// Arrange
	relation1 := charm.Relation{
		Name:      "fake-endpoint-name-1",
		Role:      charm.RoleProvider,
		Interface: "database",
		Optional:  true,
		Limit:     20,
		Scope:     charm.ScopeGlobal,
	}

	relation2 := charm.Relation{
		Name:      "fake-endpoint-name-2",
		Role:      charm.RoleRequirer,
		Interface: "database",
		Optional:  false,
		Limit:     10,
		Scope:     charm.ScopeGlobal,
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, relation1)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, relation2)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relUUID, applicationEndpointUUID2)
	candidate1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	candidate2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}

	// Act
	obtainedUUID, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert
	c.Check(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, relUUID)
}

// TestInferRelationUUIDByEndpointsEndpointName tests that a given endpoint
// name must match the existing relation, on either side.
func (s *relationSuite) TestInferRelationUUIDByEndpointsEndpointName(c *tc.C) {
	// Arrange
	relation1 := charm.Relation{
		Name:      "fake-endpoint-name-1",
		Role:      charm.RoleProvider,
		Interface: "database",
		Scope:     charm.ScopeGlobal,
	}
	relation2 := charm.Relation{
		Name:      "fake-endpoint-name-2",
		Role:      charm.RoleRequirer,
		Interface: "database",
		Scope:     charm.ScopeGlobal,
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, relation1)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, relation2)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID, applicationEndpointUUID1)
	s.addRelationEndpoint(c, relUUID, applicationEndpointUUID2)

	app1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	app2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}
	named1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
		EndpointName:    "fake-endpoint-name-1",
	}
	named2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
		EndpointName:    "fake-endpoint-name-2",
	}
	wrong1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
		EndpointName:    "other",
	}
	wrong2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
		EndpointName:    "other",
	}

	// Act & Assert: matching names, in either order.
	for _, ids := range [][2]domainrelation.CandidateEndpointIdentifier{
		{named1, app2}, {app1, named2}, {named1, named2}, {named2, named1},
	} {
		obtainedUUID, err := s.state.InferRelationUUIDByEndpoints(c.Context(), ids[0], ids[1])
		c.Check(err, tc.ErrorIsNil, tc.Commentf("%s %s", ids[0], ids[1]))
		c.Check(obtainedUUID, tc.Equals, relUUID, tc.Commentf("%s %s", ids[0], ids[1]))
	}

	// Act & Assert: a name that does not match, on either side.
	for _, ids := range [][2]domainrelation.CandidateEndpointIdentifier{
		{wrong1, app2}, {app1, wrong2}, {named1, wrong2},
	} {
		_, err := s.state.InferRelationUUIDByEndpoints(c.Context(), ids[0], ids[1])
		c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound, tc.Commentf("%s %s", ids[0], ids[1]))
	}
}

// TestInferRelationUUIDByEndpointsPeer tests that a peer relation is not
// found by giving its application twice.
func (s *relationSuite) TestInferRelationUUIDByEndpointsPeer(c *tc.C) {
	// Arrange
	peer := charm.Relation{
		Name:      "peers",
		Role:      charm.RolePeer,
		Interface: "cluster",
		Scope:     charm.ScopeGlobal,
	}
	charmRelationUUID := s.addCharmRelation(c, s.fakeCharmUUID1, peer)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	applicationEndpointUUID := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID)
	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID, applicationEndpointUUID)
	candidate := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}

	// Act
	_, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate, candidate)

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

func (s *relationSuite) TestInferRelationUUIDByEndpointsFailGetUUID(c *tc.C) {
	// Arrange application endpoints where the relation does not
	// exist
	relation1 := charm.Relation{
		Name:      "fake-endpoint-name-1",
		Role:      charm.RoleProvider,
		Interface: "database",
		Optional:  true,
		Limit:     20,
		Scope:     charm.ScopeGlobal,
	}

	relation2 := charm.Relation{
		Name:      "fake-endpoint-name-2",
		Role:      charm.RoleRequirer,
		Interface: "database",
		Optional:  false,
		Limit:     10,
		Scope:     charm.ScopeGlobal,
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, relation1)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, relation2)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)
	_ = s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	_ = s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	//relUUID := s.addRelation(c)
	//s.addRelationEndpoint(c, relUUID, applicationEndpointUUID1)
	//s.addRelationEndpoint(c, relUUID, applicationEndpointUUID2)
	candidate1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	candidate2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}

	// Act
	_, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert
	c.Assert(err, tc.ErrorIs, relationerrors.RelationNotFound)
}

// TestInferRelationUUIDByEndpointsAmbiguousCharmSingleRelation tests that
// when charm metadata has multiple compatible endpoint pairs, but only ONE
// relation actually exists between the two applications,
// InferRelationUUIDByEndpoints finds the existing relation.
func (s *relationSuite) TestInferRelationUUIDByEndpointsAmbiguousCharmSingleRelation(c *tc.C) {
	// Arrange: Create two endpoints on app1 that can both relate to app2's
	// endpoint (same interface, provider/requirer pair), so the charm
	// metadata alone is ambiguous.
	relation1a := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}
	relation1b := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}
	relation2a := charm.Relation{
		Name:      "database",
		Role:      charm.RoleRequirer,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}

	charmRelUUID1a := s.addCharmRelation(c, s.fakeCharmUUID1, relation1a)
	charmRelUUID1b := s.addCharmRelation(c, s.fakeCharmUUID1, relation1b)
	_ = charmRelUUID1b // used only to create ambiguity in charm metadata
	charmRelUUID2a := s.addCharmRelation(c, s.fakeCharmUUID2, relation2a)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Create application endpoints and a single actual relation between
	// app1:db and app2:database.
	appEndpointUUID1a := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1a)
	s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1b)
	appEndpointUUID2a := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelUUID2a)

	relUUID := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID, appEndpointUUID1a)
	s.addRelationEndpoint(c, relUUID, appEndpointUUID2a)

	candidate1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	candidate2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}

	// Act
	obtainedUUID, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert: despite ambiguity in charm metadata, finds the single
	// existing relation.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, relUUID)
}

// TestInferRelationUUIDByEndpointsAmbiguousMultipleExisting tests that when
// charm metadata is ambiguous AND multiple relations actually exist between
// the two applications, AmbiguousRelation is returned.
func (s *relationSuite) TestInferRelationUUIDByEndpointsAmbiguousMultipleExisting(c *tc.C) {
	// Arrange: Create two endpoints on app1 that can relate to two
	// endpoints on app2.
	relation1a := charm.Relation{
		Name:      "db",
		Role:      charm.RoleProvider,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}
	relation1b := charm.Relation{
		Name:      "db-admin",
		Role:      charm.RoleProvider,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}
	relation2a := charm.Relation{
		Name:      "database",
		Role:      charm.RoleRequirer,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}
	relation2b := charm.Relation{
		Name:      "first-database",
		Role:      charm.RoleRequirer,
		Interface: "postgresql_client",
		Scope:     charm.ScopeGlobal,
	}

	charmRelUUID1a := s.addCharmRelation(c, s.fakeCharmUUID1, relation1a)
	charmRelUUID1b := s.addCharmRelation(c, s.fakeCharmUUID1, relation1b)
	charmRelUUID2a := s.addCharmRelation(c, s.fakeCharmUUID2, relation2a)
	charmRelUUID2b := s.addCharmRelation(c, s.fakeCharmUUID2, relation2b)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	// Create application endpoints for both pairs.
	appEndpointUUID1a := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1a)
	appEndpointUUID1b := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1b)
	appEndpointUUID2a := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelUUID2a)
	appEndpointUUID2b := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelUUID2b)

	// Create TWO actual relations.
	relUUID1 := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID1, appEndpointUUID1a)
	s.addRelationEndpoint(c, relUUID1, appEndpointUUID2a)

	relUUID2 := s.addRelation(c)
	s.addRelationEndpoint(c, relUUID2, appEndpointUUID1b)
	s.addRelationEndpoint(c, relUUID2, appEndpointUUID2b)

	candidate1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	candidate2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}

	// Act
	_, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert: multiple existing relations → ambiguous.
	c.Assert(err, tc.ErrorIs, relationerrors.AmbiguousRelation)
}

// TestInferRelationUUIDByEndpointsImplicit tests that, when the charms can be
// related on both a declared endpoint and the implicit juju-info endpoint, the
// application names alone identify a single existing relation, but not one
// of several: the declared endpoint is not preferred when removing.
func (s *relationSuite) TestInferRelationUUIDByEndpointsImplicit(c *tc.C) {
	// Arrange
	explicitProvider := charm.Relation{
		Name:      "cos-agent",
		Role:      charm.RoleProvider,
		Interface: "cos_agent",
		Scope:     charm.ScopeGlobal,
	}
	implicitProvider := charm.Relation{
		Name:      corerelation.JujuInfo,
		Role:      charm.RoleProvider,
		Interface: corerelation.JujuInfo,
		Scope:     charm.ScopeGlobal,
	}
	explicitRequirer := charm.Relation{
		Name:      "cos-agent",
		Role:      charm.RoleRequirer,
		Interface: "cos_agent",
		Scope:     charm.ScopeGlobal,
	}
	implicitRequirer := charm.Relation{
		Name:      "info",
		Role:      charm.RoleRequirer,
		Interface: corerelation.JujuInfo,
		Scope:     charm.ScopeGlobal,
	}

	charmRelUUID1Explicit := s.addCharmRelation(c, s.fakeCharmUUID1, explicitProvider)
	charmRelUUID1Implicit := s.addCharmRelation(c, s.fakeCharmUUID1, implicitProvider)
	charmRelUUID2Explicit := s.addCharmRelation(c, s.fakeCharmUUID2, explicitRequirer)
	charmRelUUID2Implicit := s.addCharmRelation(c, s.fakeCharmUUID2, implicitRequirer)
	s.addCharmMetadata(c, s.fakeCharmUUID1, false)
	s.addCharmMetadata(c, s.fakeCharmUUID2, false)

	appEndpointUUID1Explicit := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1Explicit)
	appEndpointUUID1Implicit := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelUUID1Implicit)
	appEndpointUUID2Explicit := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelUUID2Explicit)
	appEndpointUUID2Implicit := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelUUID2Implicit)

	candidate1 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName1,
	}
	candidate2 := domainrelation.CandidateEndpointIdentifier{
		ApplicationName: s.fakeApplicationName2,
	}

	// Only the relation on the implicit endpoint exists.
	implicitRelUUID := s.addRelation(c)
	s.addRelationEndpoint(c, implicitRelUUID, appEndpointUUID1Implicit)
	s.addRelationEndpoint(c, implicitRelUUID, appEndpointUUID2Implicit)

	// Act
	obtainedUUID, err := s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert: finds the single existing relation.
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedUUID, tc.Equals, implicitRelUUID)

	// Act: naming the other endpoint must not match that relation.
	_, err = s.state.InferRelationUUIDByEndpoints(c.Context(),
		domainrelation.CandidateEndpointIdentifier{
			ApplicationName: s.fakeApplicationName1,
			EndpointName:    "cos-agent",
		}, candidate2)

	// Assert
	c.Check(err, tc.ErrorIs, relationerrors.RelationNotFound)

	// Arrange: the relation on the declared endpoint exists too.
	explicitRelUUID := s.addRelation(c)
	s.addRelationEndpoint(c, explicitRelUUID, appEndpointUUID1Explicit)
	s.addRelationEndpoint(c, explicitRelUUID, appEndpointUUID2Explicit)

	// Act
	_, err = s.state.InferRelationUUIDByEndpoints(c.Context(), candidate1, candidate2)

	// Assert
	c.Check(err, tc.ErrorIs, relationerrors.AmbiguousRelation)
}

func (s *relationSuite) TestInsertRelationUnitHappyPath(c *tc.C) {
	// Arrange: Add a relation with endpoints
	relationUUID := s.addRelation(c)
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Add a unit to the application
	unitName := coreunittesting.GenNewName(c, "app1/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Act: Insert relation unit
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var relationUnitUUID string
	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		var insertErr error
		relationUnitUUID, insertErr = s.state.insertRelationUnit(ctx, tx, relationUUID.String(), unitUUID.String())
		return insertErr
	})

	// Assert: No error and valid UUID
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(relationUnitUUID, tc.Not(tc.Equals), "")

	// Assert: Relation unit exists in the database
	c.Assert(s.doesRelationUnitExist(c, relationUnitUUID), tc.IsTrue)
}

func (s *relationSuite) TestInsertRelationUnitRelationUUIDDoesNotExist(c *tc.C) {
	// Arrange: Create a non-existent relation UUID
	relationUUID := corerelationtesting.GenRelationUUID(c)

	// Arrange: Add a unit to an application
	unitName := coreunittesting.GenNewName(c, "app1/0")
	unitUUID := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Act: Insert relation unit with non-existent relation UUID
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		var insertErr error
		_, insertErr = s.state.insertRelationUnit(ctx, tx, relationUUID.String(), unitUUID.String())
		return insertErr
	})

	// Assert: Error is returned
	c.Assert(err, tc.Not(tc.ErrorIsNil))
}

func (s *relationSuite) TestInsertRelationUnitUnitUUIDDoesNotExist(c *tc.C) {
	// Arrange: Add a relation with endpoints
	relationUUID := s.addRelation(c)
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)

	// Arrange: Create a non-existent unit UUID
	unitUUID := coreunittesting.GenUnitUUID(c)

	// Act: Insert relation unit with non-existent unit UUID
	db, err := s.state.DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		var insertErr error
		_, insertErr = s.state.insertRelationUnit(ctx, tx, relationUUID.String(), unitUUID.String())
		return insertErr
	})

	// Assert: Error is returned
	c.Assert(err, tc.Not(tc.ErrorIsNil))
}

func (s *relationSuite) TestApplicationExists(c *tc.C) {
	err := s.state.ApplicationExists(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)

	app := s.addApplication(c, s.fakeCharmUUID1, "app1")
	err = s.state.ApplicationExists(c.Context(), app)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *relationSuite) TestGetRelationUnitUUIDsByEndpointUUID(c *tc.C) {
	// Arrange
	relationID := 7

	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID2, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID2, charmRelationUUID2)
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Dying, relationID)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	relationEndpointUUID2 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID2)

	unitUUID1 := s.addUnit(c, "unit-name1", s.fakeApplicationUUID1, s.fakeCharmUUID1)
	relationUnitUUID := s.addRelationUnit(c, unitUUID1, relationEndpointUUID1)

	unitUUID2 := s.addUnit(c, "unit-name2", s.fakeApplicationUUID2, s.fakeCharmUUID2)
	s.addRelationUnit(c, unitUUID2, relationEndpointUUID2)

	// Act
	relationUnitUUIDs, err := s.state.GetRelationUnitUUIDsByEndpointUUID(c.Context(), relationEndpointUUID1)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationUnitUUIDs, tc.SameContents, []string{relationUnitUUID.String()})
}

func (s *relationSuite) TestGetConsumerRelationUnitsChangeSettings(c *tc.C) {
	// Arrange
	// - 1 application with settings hash => will return a non nil hash
	// - 1 unit with settings hash => will return a non nil hash
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	withSettingAppUUID := s.addApplication(c, charmUUID, "withSetting")
	withSettingAppEndpointUUID := s.addApplicationEndpoint(c, withSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	withSettingUnitUUID := s.addUnit(c, "withSetting/0", withSettingAppUUID, charmUUID)
	withSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, withSettingAppEndpointUUID)
	relUnitUUID := s.addRelationUnit(c, withSettingUnitUUID, withSettingRelationEndpointUUID)
	s.addRelationUnitSettingsHash(c, relUnitUUID, "42", 1)
	s.addRelationApplicationSettingsHash(c, withSettingRelationEndpointUUID, "84", 2)

	// Act
	changes, err := s.state.GetConsumerRelationUnitsChange(c.Context(),
		relationUUID.String(),
		withSettingAppUUID.String(),
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.UnitsSettingsVersions, tc.DeepEquals, map[string]int64{
		"withSetting/0": 1,
	})
	c.Check(changes.AppSettingsVersion, tc.DeepEquals, map[string]int64{
		"withSetting": 2,
	})
	c.Check(changes.DepartedUnits, tc.SameContents, []string{})
}

func (s *relationSuite) TestGetConsumerRelationUnitsChangeNoSettings(c *tc.C) {
	// Arrange
	// - 1 application with no settings hash
	// - 1 unit with no settings hash
	// - 1 unit requested but not found => will be added to departed
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	noSettingAppUUID := s.addApplication(c, charmUUID, "noSetting")
	noSettingAppEndpointUUID := s.addApplicationEndpoint(c, noSettingAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	s.addUnit(c, "noSetting/1", noSettingAppUUID, charmUUID)
	noSettingUnitUUID := s.addUnit(c, "noSetting/0", noSettingAppUUID, charmUUID)
	noSettingRelationEndpointUUID := s.addRelationEndpoint(c, relationUUID, noSettingAppEndpointUUID)
	s.addRelationUnit(c, noSettingUnitUUID, noSettingRelationEndpointUUID)

	// Act
	changes, err := s.state.GetConsumerRelationUnitsChange(c.Context(),
		relationUUID.String(),
		noSettingAppUUID.String(),
	)

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.UnitsSettingsVersions, tc.IsNil)
	c.Check(changes.AppSettingsVersion, tc.IsNil)
	c.Check(changes.DepartedUnits, tc.SameContents, []string{"noSetting/1"})
}

func (s *relationSuite) TestGetConsumerRelationUnitsChangeDepartureScope(c *tc.C) {
	charmUUID := s.addCharm(c)
	charmRelationUUID := s.addCharmRelationWithDefaults(c, charmUUID)
	consumerAppUUID := s.addApplication(c, charmUUID, "consumer")
	appEndpointUUID := s.addApplicationEndpoint(c, consumerAppUUID, charmRelationUUID)
	relationUUID := s.addRelation(c)
	relationEndpointUUID := s.addRelationEndpoint(c, relationUUID, appEndpointUUID)

	changes, err := s.state.GetConsumerRelationUnitsChange(c.Context(), relationUUID.String(), consumerAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.DepartedUnits, tc.SameContents, []string{})

	consumerUnit0UUID := s.addUnit(c, "consumer/0", consumerAppUUID, charmUUID)
	consumerUnit1UUID := s.addUnit(c, "consumer/1", consumerAppUUID, charmUUID)
	otherAppUUID := s.addApplication(c, charmUUID, "other")
	s.addUnit(c, "other/0", otherAppUUID, charmUUID)
	otherRelationUUID := s.addRelation(c)
	otherEndpointUUID := s.addRelationEndpoint(c, otherRelationUUID, appEndpointUUID)
	s.addRelationUnit(c, consumerUnit0UUID, otherEndpointUUID)

	// Membership in another relation must not hide a departure here.
	changes, err = s.state.GetConsumerRelationUnitsChange(c.Context(), relationUUID.String(), consumerAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.DepartedUnits, tc.SameContents, []string{"consumer/0", "consumer/1"})

	s.addRelationUnit(c, consumerUnit0UUID, relationEndpointUUID)
	changes, err = s.state.GetConsumerRelationUnitsChange(c.Context(), relationUUID.String(), consumerAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.DepartedUnits, tc.SameContents, []string{"consumer/1"})

	s.addRelationUnit(c, consumerUnit1UUID, relationEndpointUUID)
	changes, err = s.state.GetConsumerRelationUnitsChange(c.Context(), relationUUID.String(), consumerAppUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changes.DepartedUnits, tc.SameContents, []string{})
}

func (s *relationSuite) TestGetRelationUUIDsByUnitUUID(c *tc.C) {
	// Arrange
	endpoint1 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName1,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-1",
			Role:      charm.RoleProvider,
			Interface: "database",
			Optional:  true,
			Limit:     20,
			Scope:     charm.ScopeGlobal,
		},
	}

	endpoint2 := domainrelation.Endpoint{
		ApplicationName: s.fakeApplicationName2,
		Relation: charm.Relation{
			Name:      "fake-endpoint-name-2",
			Role:      charm.RoleRequirer,
			Interface: "database",
			Optional:  false,
			Limit:     10,
			Scope:     charm.ScopeGlobal,
		},
	}
	charmRelationUUID1 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint1.Relation)
	charmRelationUUID2 := s.addCharmRelation(c, s.fakeCharmUUID1, endpoint2.Relation)
	applicationEndpointUUID1 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID1)
	applicationEndpointUUID2 := s.addApplicationEndpoint(c, s.fakeApplicationUUID1, charmRelationUUID2)

	relationUUID := s.addRelation(c)
	relationEndpointUUID1 := s.addRelationEndpoint(c, relationUUID, applicationEndpointUUID1)
	relation2UUID := s.addRelation(c)
	relationEndpointUUID2 := s.addRelationEndpoint(c, relation2UUID, applicationEndpointUUID2)

	unitName := coreunit.Name("unit-name1")
	unitUUID1 := s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)
	s.addRelationUnit(c, unitUUID1, relationEndpointUUID1)
	s.addRelationUnit(c, unitUUID1, relationEndpointUUID2)

	// Act
	obtained, err := s.state.GetRelationUUIDsByUnitName(c.Context(), unitName.String())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained, tc.SameContents, []string{relationUUID.String(), relation2UUID.String()})
}

func (s *relationSuite) TestGetRelationUUIDsByUnitUUIDEmpty(c *tc.C) {
	// Arrange: unit
	unitName := coreunittesting.GenNewName(c, "unit/3")
	s.addUnit(c, unitName, s.fakeApplicationUUID1, s.fakeCharmUUID1)

	// Act
	obtained, err := s.state.GetRelationUUIDsByUnitName(c.Context(), unitName.String())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtained, tc.HasLen, 0)
}

// addRelationUnitSettingsHash inserts a relation unit settings hash into the
// database using the provided relationUnitUUID.
func (s *relationSuite) addRelationUnitSettingsHash(c *tc.C, relationUnitUUID corerelation.UnitUUID, hash string, revision int64) {
	s.query(c, `
INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256, revision)
VALUES ($1,$2,$3)
`, relationUnitUUID, hash, revision)
}

// addRelationApplicationSettingsHash inserts a relation application settings hash into the
// database using the provided relationEndpointUUID.
func (s *relationSuite) addRelationApplicationSettingsHash(c *tc.C, relationEndpointUUID string, hash string, revision int64) {
	s.query(c, `
INSERT INTO relation_application_settings_hash (relation_endpoint_uuid, sha256, revision)
VALUES ($1,$2,$3)
`, relationEndpointUUID, hash, revision)
}

// fetchAllRelationStatusesOrderByRelationIDs retrieves all relation statuses
// ordered by their relation IDs.
// It executes a database query within a transaction and returns a slice of
// corestatus.Status objects.
func (s *addRelationSuite) fetchAllRelationStatusesOrderByRelationIDs(c *tc.C) []corestatus.Status {
	var statuses []corestatus.Status
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		statuses = nil

		query := `
SELECT rst.name
FROM relation r 
JOIN relation_status rs ON r.uuid = rs.relation_uuid
JOIN relation_status_type rst ON rs.relation_status_type_id = rst.id
ORDER BY r.relation_id
`
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return errors.Capture(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var status corestatus.Status
			if err := rows.Scan(&status); err != nil {
				return errors.Capture(err)
			}
			statuses = append(statuses, status)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) fetching inserted relation statuses: %s",
		errors.ErrorStack(err)))
	return statuses
}

// fetchAllEndpointUUIDsByRelationIDs retrieves a mapping of relation IDs to their
// associated endpoint UUIDs from the database.
// It executes a query within a transaction to fetch data from the
// `relation_endpoint` and `relation` tables.  The result is returned as a map
// where the key is the relation ID and the value is a slice of EndpointUUIDs.
func (s *addRelationSuite) fetchAllEndpointUUIDsByRelationIDs(c *tc.C) map[int][]corerelation.EndpointUUID {
	epUUIDsByRelID := make(map[int][]corerelation.EndpointUUID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		epUUIDsByRelID = map[int][]corerelation.EndpointUUID{}

		query := `
SELECT re.endpoint_uuid, r.relation_id
FROM relation_endpoint re 
JOIN relation r  ON re.relation_uuid = r.uuid
`
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return errors.Capture(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var epUUID string
			var relID int
			if err := rows.Scan(&epUUID, &relID); err != nil {
				return errors.Capture(err)
			}
			epUUIDsByRelID[relID] = append(epUUIDsByRelID[relID], corerelation.EndpointUUID(epUUID))
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) fetching inserted relation endpoint: %s", errors.ErrorStack(err)))
	return epUUIDsByRelID
}

// fetchRelationNetworkEgress retrieves all relation network egress CIDRs
// grouped by relation. Returns a slice where each element is the list of
// CIDRs for a relation, ordered by relation_id.
func (s *addRelationSuite) fetchRelationNetworkEgress(c *tc.C) [][]string {
	var result [][]string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		result = nil

		query := `
SELECT r.relation_id, rne.cidr
FROM relation_network_egress rne
JOIN relation r ON rne.relation_uuid = r.uuid
ORDER BY r.relation_id, rne.cidr
`
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return errors.Capture(err)
		}
		defer func() { _ = rows.Close() }()

		currentRelID := -1
		var currentCIDRs []string

		for rows.Next() {
			var relID int
			var cidr string
			if err := rows.Scan(&relID, &cidr); err != nil {
				return errors.Capture(err)
			}

			if relID != currentRelID {
				if currentRelID != -1 {
					result = append(result, currentCIDRs)
				}
				currentRelID = relID
				currentCIDRs = []string{cidr}
			} else {
				currentCIDRs = append(currentCIDRs, cidr)
			}
		}

		// Add the last group
		if currentRelID != -1 {
			result = append(result, currentCIDRs)
		}

		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Assert) fetching relation network egress: %s", errors.ErrorStack(err)))
	return result
}

func (s *relationSuite) doesRelationUnitExist(c *tc.C, relationUnitUUID string) bool {
	return s.doesUUIDExist(c, "relation_unit", relationUnitUUID)
}

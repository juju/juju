// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state_test

import (
	"sync/atomic"
	"testing"

	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	corerelation "github.com/juju/juju/core/relation"
	coreunit "github.com/juju/juju/core/unit"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	domainlife "github.com/juju/juju/domain/life"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/domain/unitless"
	unitlessinternal "github.com/juju/juju/domain/unitless/internal"
	unitlessstate "github.com/juju/juju/domain/unitless/state"
)

// relationID allocates unique relation_id values across the suite.
var relationID atomic.Int64

type stateSuite struct {
	schematesting.ModelSuite
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

func (s *stateSuite) TestGetScriptletApplication(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), true)

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	scriptlet, err := st.GetScriptletApplication(c.Context(), applicationID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(scriptlet, tc.DeepEquals, unitlessinternal.ScriptletApplication{
		UUID:      applicationID.String(),
		Name:      applicationID.String(),
		Life:      0,
		CharmUUID: charmID.String(),
		Sources: []unitlessinternal.ScriptSource{{
			LoadPath: "hook.star",
			Source:   "load hook",
		}, {
			LoadPath: "status.star",
			Source:   "set status",
		}},
	})
}

func (s *stateSuite) TestGetScriptletApplicationNotFound(c *tc.C) {
	st := unitlessstate.NewState(s.TxnRunnerFactory())
	scriptlet, err := st.GetScriptletApplication(c.Context(), tc.Must(c, coreapplication.NewUUID).String())
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
	c.Check(scriptlet, tc.DeepEquals, unitlessinternal.ScriptletApplication{})
}

func (s *stateSuite) TestGetScriptletApplicationWithoutScriptlets(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), false)

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	scriptlet, err := st.GetScriptletApplication(c.Context(), applicationID.String())
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
	c.Check(scriptlet, tc.DeepEquals, unitlessinternal.ScriptletApplication{})
}

func (s *stateSuite) TestFilterScriptletApplications(c *tc.C) {
	scriptletCharmID := tc.Must(c, corecharm.NewID)
	scriptletApplicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, scriptletCharmID.String(), scriptletApplicationID.String(), true)

	regularCharmID := tc.Must(c, corecharm.NewID)
	regularApplicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, regularCharmID.String(), regularApplicationID.String(), false)

	st := unitlessstate.NewState(s.TxnRunnerFactory())
	result, err := st.FilterScriptletApplications(c.Context(), []string{
		regularApplicationID.String(), scriptletApplicationID.String(),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, []string{scriptletApplicationID.String()})
}

func (s *stateSuite) TestGetScriptletEvent(c *tc.C) {
	event, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetScriptletEvent(
		c.Context(), "application-uuid", "config_changed",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(event, tc.DeepEquals, unitless.Event{Name: "config_changed"})
}

func (s *stateSuite) TestGetApplicationConfigHash(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), false)
	s.insertApplicationConfigHash(c, applicationID.String(), "hash-1")

	hash, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetApplicationConfigHash(
		c.Context(), applicationID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hash, tc.Equals, "hash-1")
}

func (s *stateSuite) TestGetApplicationConfigHashNoHash(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), false)

	hash, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetApplicationConfigHash(
		c.Context(), applicationID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hash, tc.Equals, "")
}

func (s *stateSuite) TestInitialWatchStatementApplicationConfigHash(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), false)
	s.insertApplicationConfigHash(c, applicationID.String(), "hash-1")

	otherCharmID := tc.Must(c, corecharm.NewID)
	otherID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, otherCharmID.String(), otherID.String(), false)
	s.insertApplicationConfigHash(c, otherID.String(), "other-hash")

	runner := s.TxnRunner()
	_, query := unitlessstate.NewState(s.TxnRunnerFactory()).
		InitialWatchStatementApplicationConfigHash(applicationID.String())

	hashes, err := query(c.Context(), runner)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hashes, tc.DeepEquals, []string{"hash-1"})
}

func (s *stateSuite) TestInitialWatchStatementApplicationConfigHashNoHash(c *tc.C) {
	charmID := tc.Must(c, corecharm.NewID)
	applicationID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, charmID.String(), applicationID.String(), false)

	runner := s.TxnRunner()
	_, query := unitlessstate.NewState(s.TxnRunnerFactory()).
		InitialWatchStatementApplicationConfigHash(applicationID.String())

	hashes, err := query(c.Context(), runner)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hashes, tc.HasLen, 0)
}

func (s *stateSuite) TestGetApplicationRelationUUIDs(c *tc.C) {
	watchedCharmID := tc.Must(c, corecharm.NewID)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedCharmID.String(), watchedID.String(), false)
	remoteCharmID := tc.Must(c, corecharm.NewID)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteCharmID.String(), remoteID.String(), false)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID.String(), watchedCharmID.String())
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	relationUUID, _ := s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)

	// A relation between other applications is not reported.
	otherEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	thirdEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	s.insertRelation(c, 0, otherEndpoint, thirdEndpoint)

	relationUUIDs, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetApplicationRelationUUIDs(
		c.Context(), watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationUUIDs, tc.DeepEquals, []string{relationUUID})
}

func (s *stateSuite) TestGetApplicationRelatedUnitUUIDs(c *tc.C) {
	watchedCharmID := tc.Must(c, corecharm.NewID)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedCharmID.String(), watchedID.String(), false)
	remoteCharmID := tc.Must(c, corecharm.NewID)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteCharmID.String(), remoteID.String(), false)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID.String(), watchedCharmID.String())
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, relationEndpoints := s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)
	remoteUnitUUID := s.insertUnit(c, remoteID.String(), remoteCharmID.String())
	s.insertRelationUnit(c, relationEndpoints[1], remoteUnitUUID)

	// A unit in a relation between other applications is not reported.
	otherEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	thirdEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, otherRelationEndpoints := s.insertRelation(c, 0, otherEndpoint, thirdEndpoint)
	s.insertRelationUnit(
		c, otherRelationEndpoints[1], s.insertUnit(c, remoteID.String(), remoteCharmID.String()),
	)

	unitUUIDs, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetApplicationRelatedUnitUUIDs(
		c.Context(), watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitUUIDs, tc.DeepEquals, []string{remoteUnitUUID})
}

func (s *stateSuite) TestGetRelationLifeForApplication(c *tc.C) {
	watchedCharmID := tc.Must(c, corecharm.NewID)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedCharmID.String(), watchedID.String(), false)
	remoteCharmID := tc.Must(c, corecharm.NewID)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteCharmID.String(), remoteID.String(), false)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID.String(), watchedCharmID.String())
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	relationUUID, _ := s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)

	otherEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	thirdEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	otherRelationUUID, _ := s.insertRelation(c, 1, otherEndpoint, thirdEndpoint)

	life, inRelation, err := unitlessstate.NewState(s.TxnRunnerFactory()).GetRelationLifeForApplication(
		c.Context(), relationUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsTrue)
	c.Check(life, tc.Equals, domainlife.Alive)

	// A relation without an endpoint on the application is not in
	// a relation, whatever its life.
	_, inRelation, err = unitlessstate.NewState(s.TxnRunnerFactory()).GetRelationLifeForApplication(
		c.Context(), otherRelationUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsFalse)
}

func (s *stateSuite) TestHasRelationUnit(c *tc.C) {
	watchedCharmID := tc.Must(c, corecharm.NewID)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedCharmID.String(), watchedID.String(), false)
	remoteCharmID := tc.Must(c, corecharm.NewID)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteCharmID.String(), remoteID.String(), false)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID.String(), watchedCharmID.String())
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, relationEndpoints := s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)
	remoteUnitUUID := s.insertUnit(c, remoteID.String(), remoteCharmID.String())
	s.insertRelationUnit(c, relationEndpoints[1], remoteUnitUUID)

	otherEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	thirdEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, otherRelationEndpoints := s.insertRelation(c, 0, otherEndpoint, thirdEndpoint)
	otherUnitUUID := s.insertUnit(c, remoteID.String(), remoteCharmID.String())
	s.insertRelationUnit(c, otherRelationEndpoints[1], otherUnitUUID)

	// The unit is reported by its unit UUID, as the change log records it.
	inRelation, err := unitlessstate.NewState(s.TxnRunnerFactory()).HasRelationUnit(
		c.Context(), remoteUnitUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsTrue)

	inRelation, err = unitlessstate.NewState(s.TxnRunnerFactory()).HasRelationUnit(
		c.Context(), otherUnitUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsFalse)

}

func (s *stateSuite) TestHasRelationUnitSettings(c *tc.C) {
	watchedCharmID := tc.Must(c, corecharm.NewID)
	watchedID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, watchedCharmID.String(), watchedID.String(), false)
	remoteCharmID := tc.Must(c, corecharm.NewID)
	remoteID := tc.Must(c, coreapplication.NewUUID)
	s.insertApplication(c, remoteCharmID.String(), remoteID.String(), false)

	watchedEndpoint := s.insertApplicationEndpoint(c, watchedID.String(), watchedCharmID.String())
	remoteEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, relationEndpoints := s.insertRelation(c, 0, watchedEndpoint, remoteEndpoint)
	remoteUnitUUID := s.insertUnit(c, remoteID.String(), remoteCharmID.String())
	relationUnitUUID := s.insertRelationUnit(c, relationEndpoints[1], remoteUnitUUID)

	otherEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	thirdEndpoint := s.insertApplicationEndpoint(c, remoteID.String(), remoteCharmID.String())
	_, otherRelationEndpoints := s.insertRelation(c, 0, otherEndpoint, thirdEndpoint)
	otherUnitUUID := s.insertUnit(c, remoteID.String(), remoteCharmID.String())
	otherRelationUnitUUID := s.insertRelationUnit(c, otherRelationEndpoints[1], otherUnitUUID)

	// The settings hash change records the relation unit UUID. The hash
	// exists before the change is seen, as an insert or update of it.
	s.insertRelationUnitSettingsHash(c, relationUnitUUID, "hash-1")
	s.insertRelationUnitSettingsHash(c, otherRelationUnitUUID, "other-hash-1")
	inRelation, err := unitlessstate.NewState(s.TxnRunnerFactory()).HasRelationUnitSettings(
		c.Context(), relationUnitUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsTrue)

	inRelation, err = unitlessstate.NewState(s.TxnRunnerFactory()).HasRelationUnitSettings(
		c.Context(), otherRelationUnitUUID, watchedID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inRelation, tc.IsFalse)
}

// insertRelationUnitSettingsHash inserts a settings hash for the relation
// unit, as a relation-set would.
func (s *stateSuite) insertRelationUnitSettingsHash(c *tc.C, relationUnitUUID, hash string) {
	_, err := s.DB().Exec(`
INSERT INTO relation_unit_settings_hash (relation_unit_uuid, sha256, revision)
VALUES (?, ?, 0);
`, relationUnitUUID, hash)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) insertApplication(c *tc.C, charmID, applicationID string, scriptlet bool) {
	_, err := s.DB().Exec(`
INSERT INTO charm (uuid, reference_name, architecture_id)
VALUES (?, ?, 0);
`, charmID, charmID)
	c.Assert(err, tc.ErrorIsNil)

	if scriptlet {
		_, err = s.DB().Exec(`
INSERT INTO charm_scriptlet (charm_uuid, path, content)
VALUES (?, 'status.star', 'set status'), (?, 'hook.star', 'load hook');
`, charmID, charmID)
		c.Assert(err, tc.ErrorIsNil)
	}

	_, err = s.DB().Exec(`
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES (?, ?, 0, ?, '656b4a82-e28c-53d6-a014-f0dd53417eb6');
`, applicationID, applicationID, charmID)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) insertApplicationConfigHash(c *tc.C, applicationID, hash string) {
	_, err := s.DB().Exec(`
INSERT INTO application_config_hash (application_uuid, sha256)
VALUES (?, ?);
`, applicationID, hash)
	c.Assert(err, tc.ErrorIsNil)
}

// insertApplicationEndpoint inserts an endpoint bound to a new charm
// relation of the application's charm, and returns its UUID.
func (s *stateSuite) insertApplicationEndpoint(c *tc.C, applicationID, charmID string) string {
	charmRelationUUID := tc.Must(c, corecharm.NewID).String()
	_, err := s.DB().Exec(`
INSERT INTO charm_relation (uuid, charm_uuid, name, role_id, scope_id)
VALUES (?, ?, ?, 0, 0);
`, charmRelationUUID, charmID, charmRelationUUID)
	c.Assert(err, tc.ErrorIsNil)

	endpointUUID := tc.Must(c, coreapplication.NewUUID).String()
	_, err = s.DB().Exec(`
INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid)
VALUES (?, ?, ?);
`, endpointUUID, applicationID, charmRelationUUID)
	c.Assert(err, tc.ErrorIsNil)
	return endpointUUID
}

// insertRelation inserts a relation over the given application endpoints.
// It returns the relation UUID and its relation endpoint UUIDs.
func (s *stateSuite) insertRelation(
	c *tc.C, lifeID int, endpoints ...string,
) (string, []string) {
	relationUUID := tc.Must(c, corerelation.NewUUID).String()
	_, err := s.DB().Exec(`
INSERT INTO relation (uuid, life_id, relation_id, scope_id)
VALUES (?, ?, ?, 0);
`, relationUUID, lifeID, relationID.Add(1))
	c.Assert(err, tc.ErrorIsNil)

	relationEndpointUUIDs := make([]string, len(endpoints))
	for i, endpointUUID := range endpoints {
		relationEndpointUUIDs[i] = tc.Must(c, coreapplication.NewUUID).String()
		_, err = s.DB().Exec(`
INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid)
VALUES (?, ?, ?);
`, relationEndpointUUIDs[i], relationUUID, endpointUUID)
		c.Assert(err, tc.ErrorIsNil)
	}
	return relationUUID, relationEndpointUUIDs
}

// insertUnit inserts a unit of the application. It returns the unit UUID.
func (s *stateSuite) insertUnit(c *tc.C, applicationID, charmID string) string {
	netNodeUUID := tc.Must(c, coreunit.NewUUID).String()
	_, err := s.DB().Exec(`
INSERT INTO net_node (uuid)
VALUES (?);
`, netNodeUUID)
	c.Assert(err, tc.ErrorIsNil)

	unitUUID := tc.Must(c, coreunit.NewUUID).String()
	_, err = s.DB().Exec(`
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES (?, ?, 0, ?, ?, ?);
`, unitUUID, unitUUID, applicationID, netNodeUUID, charmID)
	c.Assert(err, tc.ErrorIsNil)
	return unitUUID
}

// insertRelationUnit inserts a relation unit joining the unit to the
// relation endpoint. It returns the relation unit UUID.
func (s *stateSuite) insertRelationUnit(c *tc.C, endpointUUID, unitUUID string) string {
	relationUnitUUID := tc.Must(c, coreunit.NewUUID).String()
	_, err := s.DB().Exec(`
INSERT INTO relation_unit (uuid, relation_endpoint_uuid, unit_uuid)
VALUES (?, ?, ?);
`, relationUnitUUID, endpointUUID, unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	return relationUnitUUID
}

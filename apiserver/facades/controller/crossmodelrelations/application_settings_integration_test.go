// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package crossmodelrelations

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/core/application"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/relation"
	relationservice "github.com/juju/juju/domain/relation/service"
	relationstate "github.com/juju/juju/domain/relation/state"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/rpc/params"
)

type applicationSettingsIntegrationSuite struct {
	schematesting.ModelSuite

	applicationUUID application.UUID
	relationUUID    relation.UUID
	state           *relationstate.State
	service         *relationservice.WatchableService
	api             *CrossModelRelationsAPIv3
}

func TestApplicationSettingsIntegrationSuite(t *testing.T) {
	tc.Run(t, &applicationSettingsIntegrationSuite{})
}

func (s *applicationSettingsIntegrationSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)
	s.applicationUUID = tc.Must(c, application.NewUUID)
	s.relationUUID = tc.Must(c, relation.NewUUID)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		for _, statement := range []struct {
			query string
			args  []any
		}{
			{query: `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES ('charm', 'app', 0)`},
			{query: `INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES ($1, 'app', 0, 'charm', $2)`, args: []any{s.applicationUUID, network.AlphaSpaceId}},
			{query: `INSERT INTO charm_relation (uuid, charm_uuid, scope_id, role_id, name) VALUES ('charm-relation', 'charm', 0, 0, 'endpoint')`},
			{query: `INSERT INTO application_endpoint (uuid, application_uuid, charm_relation_uuid, space_uuid) VALUES ('app-endpoint', $1, 'charm-relation', $2)`, args: []any{s.applicationUUID, network.AlphaSpaceId}},
			{query: `INSERT INTO relation (uuid, life_id, relation_id, scope_id) VALUES ($1, 0, 1, 0)`, args: []any{s.relationUUID}},
			{query: `INSERT INTO relation_endpoint (uuid, relation_uuid, endpoint_uuid) VALUES ('endpoint', $1, 'app-endpoint')`, args: []any{s.relationUUID}},
		} {
			if _, err := tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
				return err
			}
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	logger := loggertesting.WrapCheckLog(c)
	s.state = relationstate.NewState(s.TxnRunnerFactory(), clock.WallClock, logger, nil)
	s.service = relationservice.NewWatchableService(s.state, nil, nil, nil, nil, logger)
	s.api = &CrossModelRelationsAPIv3{relationService: s.service}
}

func (s *applicationSettingsIntegrationSuite) TestApplicationSettingsRoundTrip(c *tc.C) {
	initial := map[string]string{"keep": "old", "remove": "old"}
	err := s.service.SetRelationRemoteApplicationAndUnitSettings(c.Context(), s.applicationUUID, s.relationUUID, initial, nil)
	c.Assert(err, tc.ErrorIsNil)
	for _, test := range []struct {
		settings map[string]any
		expected map[string]string
		revision int64
	}{
		{settings: nil, expected: initial, revision: 1},
		{settings: map[string]any{"keep": "new"}, expected: map[string]string{"keep": "new"}, revision: 2},
		{settings: map[string]any{}, expected: map[string]string{}, revision: 3},
		{settings: map[string]any{}, expected: map[string]string{}, revision: 3},
		{settings: nil, expected: map[string]string{}, revision: 3},
	} {
		change := s.roundTrip(c, params.RemoteRelationChangeEvent{ApplicationSettings: test.settings})
		err := s.api.handlePublishSettings(c.Context(), s.relationUUID, s.applicationUUID, "app", change)
		c.Assert(err, tc.ErrorIsNil)
		settings, err := s.service.GetRelationApplicationSettings(c.Context(), s.relationUUID, s.applicationUUID)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(settings, tc.DeepEquals, test.expected)
		changes, err := s.state.GetRelationUnitChanges(c.Context(), s.relationUUID.String(), nil, []application.UUID{s.applicationUUID})
		c.Assert(err, tc.ErrorIsNil)
		c.Check(changes.AppChanged["app"], tc.Equals, test.revision)
	}
}

func (s *applicationSettingsIntegrationSuite) TestEmptySnapshotClearsStaleSettings(c *tc.C) {
	// A snapshot of an empty source must reconcile stale receiving settings,
	// including when there are no units to carry the change.
	change, err := s.api.getRemoteRelationChangeEvent(c.Context(), s.relationUUID, s.applicationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(change.ApplicationSettings, tc.DeepEquals, map[string]any{})
	localChange, err := s.service.GetRelationUnits(c.Context(), s.relationUUID, s.applicationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(localChange.ApplicationSettings, tc.DeepEquals, map[string]string{})
	c.Check(localChange.Empty(), tc.IsFalse)

	err = s.service.SetRelationRemoteApplicationAndUnitSettings(c.Context(), s.applicationUUID, s.relationUUID, map[string]string{"stale": "value"}, nil)
	c.Assert(err, tc.ErrorIsNil)
	err = s.api.handlePublishSettings(c.Context(), s.relationUUID, s.applicationUUID, "app", s.roundTrip(c, change))
	c.Assert(err, tc.ErrorIsNil)
	settings, err := s.service.GetRelationApplicationSettings(c.Context(), s.relationUUID, s.applicationUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(settings, tc.DeepEquals, map[string]string{})
}

func (s *applicationSettingsIntegrationSuite) roundTrip(c *tc.C, change params.RemoteRelationChangeEvent) params.RemoteRelationChangeEvent {
	data, err := json.Marshal(change)
	c.Assert(err, tc.ErrorIsNil)
	var decoded params.RemoteRelationChangeEvent
	err = json.Unmarshal(data, &decoded)
	c.Assert(err, tc.ErrorIsNil)
	return decoded
}

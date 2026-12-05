// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/life"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type exposedStateSuite struct {
	baseSuite

	state *State
}

func TestExposedStateSuite(t *testing.T) {
	tc.Run(t, &exposedStateSuite{})
}

func (s *exposedStateSuite) SetUpTest(c *tc.C) {
	s.baseSuite.SetUpTest(c)

	s.state = NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
}

func (s *exposedStateSuite) TestApplicationNotExposed(c *tc.C) {
	appUUID := coreapplication.UUID(uuid.MustNewUUID().String())

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)
}

func (s *exposedStateSuite) TestApplicationExposedToSpace(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)
}

func (s *exposedStateSuite) TestApplicationExposedCIDR(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)
}

func (s *exposedStateSuite) TestExposedEndpointsEmpty(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints, tc.IsNil)
}

func (s *exposedStateSuite) TestExposedEndpointsOnlySpace(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})
}

func (s *exposedStateSuite) TestExposedEndpointsOnlyCIDR(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24"})
}

func (s *exposedStateSuite) TestExposedEndpointsFull(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")
	s.createExposedEndpointCIDR(c, appID, "10.0.1.0/24")

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24", "10.0.1.0/24"})
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})
}

func (s *exposedStateSuite) TestGetAllExposedEndpoints(c *tc.C) {
	appFooID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpointWithSuffix(c, appFooID, "0")
	s.createExposedEndpointSpaceWithSuffix(c, appFooID, "0")

	appBarID := s.createIAASApplication(c, "bar", life.Alive)
	s.setUpEndpointWithSuffix(c, appBarID, "1")
	s.createExposedEndpointCIDRWithSuffix(c, appBarID, "1", "10.0.1.0/24")

	exposedEndpoints, err := s.state.GetAllExposedEndpoints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints, tc.DeepEquals, map[string]map[string]application.ExposedEndpoint{
		"foo": {
			"endpoint0": {
				ExposeToSpaceIDs: set.NewStrings("space0-uuid"),
			},
		},
		"bar": {
			"endpoint1": {
				ExposeToCIDRs: set.NewStrings("10.0.1.0/24"),
			},
		},
	})
}

func (s *exposedStateSuite) TestExposedEndpointsWithWildcard(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)

	err := s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToSpaceIDs: set.NewStrings("space0-uuid"),
			ExposeToCIDRs:    set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})
}

func (s *exposedStateSuite) TestExposedEndpointsWithWildcardMultipleTimes(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)

	err := s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToSpaceIDs: set.NewStrings("space0-uuid"),
			ExposeToCIDRs:    set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToCIDRs: set.NewStrings("10.0.0.0/24", "10.0.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err = s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24", "10.0.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.IsEmpty(), tc.IsTrue)
}

func (s *exposedStateSuite) TestEndpointsOneNotExists(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	err := s.state.EndpointsExist(c.Context(), appID, set.NewStrings("endpoint0", "unknown-endpoint"))
	c.Assert(err, tc.ErrorMatches, "one or more of the provided endpoints .* do not exist")
}

func (s *exposedStateSuite) TestEndpointsAllNotExists(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	err := s.state.EndpointsExist(c.Context(), appID, set.NewStrings("missing-endpoint", "unknown-endpoint"))
	c.Assert(err, tc.ErrorMatches, "one or more of the provided endpoints .* do not exist")
}

func (s *exposedStateSuite) TestEndpointsExist(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	err := s.state.EndpointsExist(c.Context(), appID, set.NewStrings("endpoint0"))
	c.Assert(err, tc.IsNil)
}

func (s *exposedStateSuite) TestSpacesOneNotExists(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	err := s.state.SpacesExist(c.Context(), set.NewStrings("space0-uuid", "unknown-space"))
	c.Assert(err, tc.ErrorMatches, "one or more of the provided spaces .* do not exist")
}

func (s *exposedStateSuite) TestSpacesAllNotExists(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	err := s.state.SpacesExist(c.Context(), set.NewStrings("missing-space", "unknown-space"))
	c.Assert(err, tc.ErrorMatches, "one or more of the provided spaces .* do not exist")
}

func (s *exposedStateSuite) TestSpacesExist(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)

	err := s.state.SpacesExist(c.Context(), set.NewStrings("space0-uuid"))
	c.Assert(err, tc.IsNil)
}

func (s *exposedStateSuite) TestGetSpaceUUIDByNameNotFound(c *tc.C) {
	_, err := s.state.GetSpaceUUIDByName(c.Context(), "missing-space")
	c.Assert(err, tc.ErrorMatches, "space not found.*")
}

func (s *exposedStateSuite) TestGetSpaceUUIDByName(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)

	uuid, err := s.state.GetSpaceUUIDByName(c.Context(), "space0")
	c.Assert(err, tc.IsNil)
	c.Check(uuid, tc.Equals, network.SpaceUUID("space0-uuid"))
}

func (s *exposedStateSuite) TestUnsetExposeSettings(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	err = s.state.UnsetExposeSettings(c.Context(), appID, set.NewStrings("endpoint0"))
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)
}

func (s *exposedStateSuite) TestUnsetExposeSettingsOnlyOneEndpoint(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	err := s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToCIDRs: set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.UnsetExposeSettings(c.Context(), appID, set.NewStrings("endpoint0"))
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 1)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.IsEmpty(), tc.IsTrue)
}

func (s *exposedStateSuite) TestUnsetExposeSettingsAllEndpoints(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	err = s.state.UnsetExposeSettings(c.Context(), appID, set.NewStrings())
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)
}

func (s *exposedStateSuite) TestMergeExposeSettingsNewEntry(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"endpoint0": {
			ExposeToSpaceIDs: set.NewStrings("space0-uuid"),
			ExposeToCIDRs:    set.NewStrings("10.0.0.0/24", "10.0.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24", "10.0.1.0/24"})
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})
}

func (s *exposedStateSuite) TestMergeExposeSettingsExistingOverwriteCIDR(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	s.createExposedEndpointCIDR(c, appID, "10.0.0.0/24")

	err := s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"endpoint0": {
			ExposeToCIDRs: set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.IsEmpty(), tc.IsTrue)
}

func (s *exposedStateSuite) TestMergeExposeSettingsExistingOverwriteSpace(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	s.createExposedEndpointSpace(c, appID)
	// Create a new space
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertSpace := `INSERT INTO space (uuid, name) VALUES ($1, $2)`
		_, err := tx.ExecContext(ctx, insertSpace, "space1-uuid", "space1")
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"endpoint0": {
			ExposeToSpaceIDs: set.NewStrings("space1-uuid"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.IsEmpty(), tc.IsTrue)
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space1-uuid"})
}

func (s *exposedStateSuite) TestMergeExposeSettingsWildcard(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	// Create a new space
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertSpace := `INSERT INTO space (uuid, name) VALUES ($1, $2)`
		_, err := tx.ExecContext(ctx, insertSpace, "space1-uuid", "space1")
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToCIDRs:    set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
			ExposeToSpaceIDs: set.NewStrings("space1-uuid"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space1-uuid"})
}

func (s *exposedStateSuite) TestMergeExposeSettingsWildcardOverwrite(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	// Create a new space
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertSpace := `INSERT INTO space (uuid, name) VALUES ($1, $2)`
		_, err := tx.ExecContext(ctx, insertSpace, "space1-uuid", "space1")
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToCIDRs:    set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
			ExposeToSpaceIDs: set.NewStrings("space0-uuid", "space1-uuid"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid", "space1-uuid"})

	// Overwrite the wildcard endpoint.
	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"": {
			ExposeToCIDRs: set.NewStrings("10.0.0.0/24", "10.0.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err = s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints[""].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24", "10.0.1.0/24"})
	c.Check(exposedEndpoints[""].ExposeToSpaceIDs.IsEmpty(), tc.IsTrue)
}

func (s *exposedStateSuite) TestMergeExposeSettingsDifferentEndpointsNotOverwritten(c *tc.C) {
	appID := s.createIAASApplication(c, "foo", life.Alive)
	s.setUpEndpoint(c, appID)
	// Create a new endpoint
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertCharmRelation := `INSERT INTO charm_relation (uuid, charm_uuid, scope_id, role_id, name) VALUES ($1, $2, $3, $4, $5)`
		_, err := tx.ExecContext(ctx, insertCharmRelation, "charm-relation1-uuid", "charm0-uuid", "0", "0", "endpoint1")
		if err != nil {
			return err
		}
		insertEndpoint := `INSERT INTO application_endpoint (uuid, application_uuid, space_uuid, charm_relation_uuid) VALUES ($1, $2, $3, $4)`
		_, err = tx.ExecContext(ctx, insertEndpoint, "app-endpoint1-uuid", appID, "space0-uuid", "charm-relation1-uuid")
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err := s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsFalse)

	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"endpoint0": {
			ExposeToCIDRs:    set.NewStrings("192.168.0.0/24", "192.168.1.0/24"),
			ExposeToSpaceIDs: set.NewStrings("space0-uuid"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err := s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})

	// Overwrite the wildcard endpoint.
	err = s.state.MergeExposeSettings(c.Context(), appID, map[string]application.ExposedEndpoint{
		"endpoint1": {
			ExposeToCIDRs: set.NewStrings("10.0.0.0/24", "10.0.1.0/24"),
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	isExposed, err = s.state.IsApplicationExposed(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isExposed, tc.IsTrue)

	exposedEndpoints, err = s.state.GetExposedEndpoints(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(exposedEndpoints), tc.Equals, 2)
	c.Check(exposedEndpoints["endpoint0"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"192.168.0.0/24", "192.168.1.0/24"})
	c.Check(exposedEndpoints["endpoint0"].ExposeToSpaceIDs.SortedValues(), tc.DeepEquals, []string{"space0-uuid"})
	c.Check(exposedEndpoints["endpoint1"].ExposeToCIDRs.SortedValues(), tc.DeepEquals, []string{"10.0.0.0/24", "10.0.1.0/24"})
	c.Check(exposedEndpoints["endpoint1"].ExposeToSpaceIDs.IsEmpty(), tc.IsTrue)
}

func (s *exposedStateSuite) setUpEndpoint(c *tc.C, appID coreapplication.UUID) {
	s.setUpEndpointWithSuffix(c, appID, "0")
}

func (s *exposedStateSuite) setUpEndpointWithSuffix(c *tc.C, appID coreapplication.UUID, suffix string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertSpace := `INSERT INTO space (uuid, name) VALUES ($1, $2)`
		_, err := tx.ExecContext(ctx, insertSpace, fmt.Sprintf("space%s-uuid", suffix), fmt.Sprintf("space%s", suffix))
		if err != nil {
			return err
		}
		insertCharm := `INSERT INTO charm (uuid, reference_name) VALUES ($1, $2)`
		_, err = tx.ExecContext(ctx, insertCharm, fmt.Sprintf("charm%s-uuid", suffix), fmt.Sprintf("charm%s", suffix))
		if err != nil {
			return err
		}
		insertCharmRelation := `INSERT INTO charm_relation (uuid, charm_uuid, scope_id, role_id, name) VALUES ($1, $2, $3, $4, $5)`
		_, err = tx.ExecContext(ctx, insertCharmRelation, fmt.Sprintf("charm-relation%s-uuid", suffix), fmt.Sprintf("charm%s-uuid", suffix), "0", "0", fmt.Sprintf("endpoint%s", suffix))
		if err != nil {
			return err
		}
		insertEndpoint := `INSERT INTO application_endpoint (uuid, application_uuid, space_uuid, charm_relation_uuid) VALUES ($1, $2, $3, $4)`
		_, err = tx.ExecContext(ctx, insertEndpoint, fmt.Sprintf("app-endpoint%s-uuid", suffix), appID, fmt.Sprintf("space%s-uuid", suffix), fmt.Sprintf("charm-relation%s-uuid", suffix))
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *exposedStateSuite) createExposedEndpointSpace(c *tc.C, appID coreapplication.UUID) {
	s.createExposedEndpointSpaceWithSuffix(c, appID, "0")
}

func (s *exposedStateSuite) createExposedEndpointSpaceWithSuffix(c *tc.C, appID coreapplication.UUID, suffix string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertExposedSpace := `
INSERT INTO application_exposed_endpoint_space
(application_uuid, application_endpoint_uuid, space_uuid)
VALUES ($1, $2, $3)`
		_, err := tx.ExecContext(ctx, insertExposedSpace, appID, fmt.Sprintf("app-endpoint%s-uuid", suffix), fmt.Sprintf("space%s-uuid", suffix))
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *exposedStateSuite) createExposedEndpointCIDR(c *tc.C, appID coreapplication.UUID, cidr string) {
	s.createExposedEndpointCIDRWithSuffix(c, appID, "0", cidr)
}

func (s *exposedStateSuite) createExposedEndpointCIDRWithSuffix(c *tc.C, appID coreapplication.UUID, suffix, cidr string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertExposedCIDR := `
INSERT INTO application_exposed_endpoint_cidr
(application_uuid, application_endpoint_uuid, cidr)
VALUES ($1, $2, $3)`
		_, err := tx.ExecContext(ctx, insertExposedCIDR, appID, fmt.Sprintf("app-endpoint%s-uuid", suffix), cidr)
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

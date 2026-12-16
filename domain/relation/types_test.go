// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package relation

import (
	"testing"

	"github.com/juju/tc"
)

type typesSuite struct{}

func TestTypesSuite(t *testing.T) {
	tc.Run(t, &typesSuite{})
}

func (s *typesSuite) TestValidate(c *tc.C) {
	// Arrange
	args := GetRelationUUIDForRemovalArgs{
		Endpoints: []string{"foo:require", "bar:provide"},
	}

	// Act
	err := args.Validate()

	// Assert
	c.Assert(err, tc.ErrorIsNil)
}

func (s *typesSuite) TestValidateFailEndpointsOne(c *tc.C) {
	// Arrange
	args := GetRelationUUIDForRemovalArgs{
		Endpoints: []string{"foo:require"},
	}

	// Act
	err := args.Validate()

	// Assert
	c.Assert(err, tc.NotNil)
}

func (s *typesSuite) TestValidateFailEndpointsMoreThanTwo(c *tc.C) {
	// Arrange
	args := GetRelationUUIDForRemovalArgs{
		Endpoints: []string{"foo:require", "bar:provide", "dead:beef"},
	}

	// Act
	err := args.Validate()

	// Assert
	c.Assert(err, tc.NotNil)
}

func (s *typesSuite) TestRelationUnitChangeEmpty(c *tc.C) {
	for _, test := range []struct {
		change RelationUnitChange
		empty  bool
	}{
		{change: RelationUnitChange{}, empty: true},
		{change: RelationUnitChange{ApplicationSettings: map[string]string{}}},
		{change: RelationUnitChange{ApplicationSettings: map[string]string{"key": "value"}}},
		{change: RelationUnitChange{UnitsSettings: []UnitSettings{{UnitID: 0}}}},
		{change: RelationUnitChange{AllUnits: []int{0}}},
		{change: RelationUnitChange{AllUnits: []int{0}, InScopeUnits: []int{0}}},
	} {
		c.Check(test.change.Empty(), tc.Equals, test.empty, tc.Commentf("change: %#v", test.change))
	}
}

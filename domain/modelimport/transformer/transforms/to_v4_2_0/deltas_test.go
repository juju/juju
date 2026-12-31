// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package to_v4_2_0

import (
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/export/types/v4_2_0"
)

type deltasSuite struct{}

func TestDeltasSuite(t *testing.T) {
	tc.Run(t, &deltasSuite{})
}

// TestConstraintListsNumberedPerConstraint verifies that each constraint's
// values are numbered from zero in the order received, even when the rows of
// different constraints are interleaved.
func (s *deltasSuite) TestConstraintListsNumberedPerConstraint(c *tc.C) {
	tags, err := deltas{}.ConstraintTag(c.Context(), []v4_1_0.ConstraintTag{
		{ConstraintUUID: "a", Tag: "zzz"},
		{ConstraintUUID: "b", Tag: "yyy"},
		{ConstraintUUID: "a", Tag: "aaa"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tags, tc.DeepEquals, []v4_2_0.ConstraintTag{
		{ConstraintUUID: "a", ArrayIndex: 0, Tag: "zzz"},
		{ConstraintUUID: "b", ArrayIndex: 0, Tag: "yyy"},
		{ConstraintUUID: "a", ArrayIndex: 1, Tag: "aaa"},
	})

	spaces, err := deltas{}.ConstraintSpace(c.Context(), []v4_1_0.ConstraintSpace{
		{ConstraintUUID: "a", Space: "zzz", Exclude: true},
		{ConstraintUUID: "b", Space: "yyy"},
		{ConstraintUUID: "a", Space: "aaa"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(spaces, tc.DeepEquals, []v4_2_0.ConstraintSpace{
		{ConstraintUUID: "a", ArrayIndex: 0, Space: "zzz", Exclude: true},
		{ConstraintUUID: "b", ArrayIndex: 0, Space: "yyy"},
		{ConstraintUUID: "a", ArrayIndex: 1, Space: "aaa"},
	})

	zones, err := deltas{}.ConstraintZone(c.Context(), []v4_1_0.ConstraintZone{
		{ConstraintUUID: "a", Zone: "zzz"},
		{ConstraintUUID: "b", Zone: "yyy"},
		{ConstraintUUID: "a", Zone: "aaa"},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(zones, tc.DeepEquals, []v4_2_0.ConstraintZone{
		{ConstraintUUID: "a", ArrayIndex: 0, Zone: "zzz"},
		{ConstraintUUID: "b", ArrayIndex: 0, Zone: "yyy"},
		{ConstraintUUID: "a", ArrayIndex: 1, Zone: "aaa"},
	})
}

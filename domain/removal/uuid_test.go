// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package removal

import (
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/internal/testhelpers"
	"github.com/juju/juju/internal/uuid"
)

type typesSuite struct {
	testhelpers.IsolationSuite
}

func TestTypesSuite(t *testing.T) {
	tc.Run(t, &typesSuite{})
}

func (s *typesSuite) TestUndeployedUnitJob(c *tc.C) {
	c.Check(UndeployedUnitJob, tc.Equals, JobType(21))
	c.Check(UndeployedUnitJob.String(), tc.Equals,
		"undeployed unit")
}

func (s *typesSuite) TestUUIDValidate(c *tc.C) {
	tests := []struct {
		uuid string
		err  *string
	}{
		{
			uuid: "",
			err:  new("empty uuid"),
		},
		{
			uuid: "invalid",
			err:  new("invalid uuid.*"),
		},
		{
			uuid: uuid.MustNewUUID().String(),
		},
	}

	for i, test := range tests {
		c.Logf("test %d: %q", i, test.uuid)
		err := UUID(test.uuid).Validate()

		if test.err == nil {
			c.Check(err, tc.IsNil)
			continue
		}

		c.Check(err, tc.ErrorMatches, *test.err)
	}
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package params_test

import (
	"encoding/json"
	"testing"

	"github.com/juju/tc"

	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/rpc/params"
)

type crossModelSettingsSuite struct {
	coretesting.BaseSuite
}

func TestCrossModelSettingsSuite(t *testing.T) {
	tc.Run(t, &crossModelSettingsSuite{})
}

func (s *crossModelSettingsSuite) TestApplicationSettingsRoundTrip(c *tc.C) {
	for _, settings := range []map[string]any{nil, {}, {"key": "value"}} {
		data, err := json.Marshal(params.RemoteRelationChangeEvent{
			ApplicationSettings: settings,
		})
		c.Assert(err, tc.ErrorIsNil)
		var fields map[string]json.RawMessage
		err = json.Unmarshal(data, &fields)
		c.Assert(err, tc.ErrorIsNil)
		_, present := fields["application-settings"]
		c.Check(present, tc.Equals, settings != nil)

		var change params.RemoteRelationChangeEvent
		err = json.Unmarshal(data, &change)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(change.ApplicationSettings, tc.DeepEquals, settings)
	}
}

func (s *crossModelSettingsSuite) TestApplicationSettingsAbsentOrNull(c *tc.C) {
	for _, data := range []string{`{}`, `{"application-settings":null}`} {
		var change params.RemoteRelationChangeEvent
		err := json.Unmarshal([]byte(data), &change)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(change.ApplicationSettings, tc.IsNil)
	}
}

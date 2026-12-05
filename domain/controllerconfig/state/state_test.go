// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"strconv"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/controller"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/domain/controllerconfig/bootstrap"
	schematesting "github.com/juju/juju/domain/schema/testing"
	jujutesting "github.com/juju/juju/internal/testing"
)

type stateSuite struct {
	schematesting.ControllerSuite
}

func TestStateSuite(t *testing.T) {
	tc.Run(t, &stateSuite{})
}

func (s *stateSuite) SetUpTest(c *tc.C) {
	s.ControllerSuite.SetUpTest(c)

	cfg := controller.Config{
		controller.ControllerUUIDKey: jujutesting.ControllerTag.Id(),
		controller.CACertKey:         jujutesting.CACert,
	}
	controllerModelUUID := coremodel.UUID(jujutesting.ModelTag.Id())
	err := bootstrap.InsertInitialControllerConfig(cfg, controllerModelUUID)(c.Context(), s.TxnRunner(), s.NoopTxnRunner())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) TestControllerConfigRead(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	// The API port set at bootstrap is preserved by unrelated updates.
	ctrlConfig[controller.APIPort] = strconv.Itoa(controller.DefaultAPIPort)

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConfig, tc.DeepEquals, ctrlConfig)
}

func (s *stateSuite) TestControllerConfigReadWithoutData(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// This is set at bootstrap time.
	c.Check(controllerConfig, tc.DeepEquals, map[string]string{
		controller.APIPort:           strconv.Itoa(controller.DefaultAPIPort),
		controller.ControllerUUIDKey: jujutesting.ControllerTag.Id(),
		controller.CACertKey:         jujutesting.CACert,
	})
}

func (s *stateSuite) TestGetControllerConfigValuesOmitUnsetKeys(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.ControllerUUIDKey: jujutesting.ControllerTag.Id(),
		controller.CACertKey:         jujutesting.CACert,
		controller.SSHServerPort:     "2223",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	values, err := st.GetControllerConfigValues(c.Context(), []string{
		controller.SSHServerPort,
		controller.PublicDNSAddress,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(values, tc.DeepEquals, map[string]string{
		controller.SSHServerPort: "2223",
	})
}

func (s *stateSuite) TestGetControllerConfigValues(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.APIPort:             "17071",
		controller.JujuManagementSpace: "management",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	values, err := st.GetControllerConfigValues(c.Context(), []string{
		controller.JujuManagementSpace,
		controller.APIPort,
		controller.PublicDNSAddress,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(values, tc.DeepEquals, map[string]string{
		controller.APIPort:             "17071",
		controller.JujuManagementSpace: "management",
	})
}

func (s *stateSuite) TestControllerConfigUpdateTwice(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	// The API port set at bootstrap is preserved by unrelated updates.
	ctrlConfig[controller.APIPort] = strconv.Itoa(controller.DefaultAPIPort)

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConfig, tc.DeepEquals, ctrlConfig)
}

func (s *stateSuite) TestControllerConfigUpdate(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	ctrlConfig[controller.AuditLogMaxBackups] = "11"

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	// The API port set at bootstrap is preserved by unrelated updates.
	ctrlConfig[controller.APIPort] = strconv.Itoa(controller.DefaultAPIPort)

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConfig, tc.DeepEquals, ctrlConfig)
}

func (s *stateSuite) TestControllerConfigUpdateTwiceWithDifferentControllerUUID(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	// This is just ignored, the service layer will not allow this.

	ctrlConfig[controller.ControllerUUIDKey] = "new-controller-uuid"

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *stateSuite) TestUpdateControllerConfigNewData(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.PublicDNSAddress: "controller.test.com:1234",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	err = st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.AuditLogMaxBackups: "10",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	db := s.DB()

	// Check the controller record.
	row := db.QueryRow("SELECT value FROM controller_config WHERE key = $1", controller.AuditLogMaxBackups)
	c.Assert(row.Err(), tc.ErrorIsNil)

	var auditLogMaxBackups string
	err = row.Scan(&auditLogMaxBackups)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(auditLogMaxBackups, tc.Equals, "10")

}

func (s *stateSuite) TestUpdateControllerUpsertAndReplace(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.PublicDNSAddress: "controller.test.com:1234",
	}

	// Initial values.
	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	// Now with different DNS address and API port open delay.
	ctrlConfig[controller.PublicDNSAddress] = "updated-controller.test.com:1234"

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	db := s.DB()

	// Check the DNS address.
	row := db.QueryRow("SELECT value FROM controller_config WHERE key = $1", controller.PublicDNSAddress)
	c.Assert(row.Err(), tc.ErrorIsNil)

	var dnsAddress string
	err = row.Scan(&dnsAddress)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dnsAddress, tc.Equals, "updated-controller.test.com:1234")
}

func (s *stateSuite) TestUpdateControllerUpsertAndReplaceAPIPort(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.APIPort: "1234",
	}

	// Initial values.
	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	cfg, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "1234")

	ctrlConfig[controller.APIPort] = "5678"

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	cfg, err = st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "5678")

	// Ensure that the API port is *not* in the controller config table.
	row := s.DB().QueryRow("SELECT COUNT(*) FROM controller_config WHERE key = $1", controller.APIPort)
	var count int
	err = row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	c.Assert(row.Err(), tc.ErrorIsNil)
}

// TestUpdateControllerConfigUnrelatedKeyLeavesAPIPortAlone is a regression
// test for the bug where updating any controller config key that is not
// api-port would clobber controller.api_port to NULL, because the
// UPDATE controller SET api_port statement ran unconditionally with a
// zero (NULL) value.
func (s *stateSuite) TestUpdateControllerConfigUnrelatedKeyLeavesAPIPortAlone(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	// Set the API port to a non-default value, so that the test also
	// guards against the port being reset to the default rather than
	// preserved.
	err := st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.APIPort: "17071",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	// Now update an unrelated key. The API port must be left alone.
	err = st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.QueryTracingEnabled: "true",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	row := s.DB().QueryRow("SELECT api_port FROM controller")
	var apiPort *string
	err = row.Scan(&apiPort)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(apiPort, tc.NotNil)
	c.Check(*apiPort, tc.Equals, "17071")
}

func (s *stateSuite) TestUpdateControllerRemoveAPIPort(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.APIPort: "1234",
	}

	// Initial values.
	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	cfg, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "1234")

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, []string{controller.APIPort})
	c.Assert(err, tc.ErrorIsNil)

	cfg, err = st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "")

	// Ensure that the API port is *not* in the controller config table.
	row := s.DB().QueryRow("SELECT api_port FROM controller")
	var apiPort *string
	err = row.Scan(&apiPort)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(apiPort, tc.IsNil)
	c.Assert(row.Err(), tc.ErrorIsNil)
}

// TestUpdateControllerRemoveAPIPortOnly verifies that removing api-port
// without any accompanying updates still clears controller.api_port. This
// exercises the remove-branch guard in isolation, which marks api_port for
// update only when api-port appears in removeAttrs.
func (s *stateSuite) TestUpdateControllerRemoveAPIPortOnly(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	// Initial values.
	err := st.UpdateControllerConfig(c.Context(), map[string]string{
		controller.APIPort: "1234",
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	cfg, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "1234")

	// Remove api-port with no accompanying updates.
	err = st.UpdateControllerConfig(c.Context(), nil, []string{controller.APIPort})
	c.Assert(err, tc.ErrorIsNil)

	cfg, err = st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg[controller.APIPort], tc.Equals, "")

	// Ensure that the API port is *not* in the controller table.
	row := s.DB().QueryRow("SELECT api_port FROM controller")
	var apiPort *string
	err = row.Scan(&apiPort)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(apiPort, tc.IsNil)
	c.Assert(row.Err(), tc.ErrorIsNil)
}

func (s *stateSuite) TestControllerConfigRemove(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	ctrlConfig[controller.AuditLogMaxBackups] = "11"

	// Delete the values that are not in the map.

	delete(ctrlConfig, controller.AuditLogCaptureArgs)

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, []string{
		controller.AuditLogCaptureArgs,
	})
	c.Assert(err, tc.ErrorIsNil)

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConfig, tc.DeepEquals, map[string]string{
		controller.APIPort:            strconv.Itoa(controller.DefaultAPIPort),
		controller.ControllerUUIDKey:  jujutesting.ControllerTag.Id(),
		controller.CACertKey:          jujutesting.CACert,
		controller.AuditingEnabled:    "1",
		controller.AuditLogMaxBackups: "11",
		controller.PublicDNSAddress:   "controller.test.com:1234",
	})
}

func (s *stateSuite) TestControllerConfigRemoveWithAdditionalValues(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	ctrlConfig := map[string]string{
		controller.ControllerUUIDKey:   jujutesting.ControllerTag.Id(),
		controller.CACertKey:           jujutesting.CACert,
		controller.AuditingEnabled:     "1",
		controller.AuditLogCaptureArgs: "0",
		controller.AuditLogMaxBackups:  "10",
		controller.PublicDNSAddress:    "controller.test.com:1234",
	}

	err := st.UpdateControllerConfig(c.Context(), ctrlConfig, nil)
	c.Assert(err, tc.ErrorIsNil)

	ctrlConfig[controller.AuditLogMaxBackups] = "11"

	// Notice that we've asked for two values to be removed, but they're still
	// in the map. They should still be removed.

	err = st.UpdateControllerConfig(c.Context(), ctrlConfig, []string{
		controller.AuditLogCaptureArgs,
	})
	c.Assert(err, tc.ErrorIsNil)

	controllerConfig, err := st.ControllerConfig(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerConfig, tc.DeepEquals, map[string]string{
		controller.APIPort:            strconv.Itoa(controller.DefaultAPIPort),
		controller.ControllerUUIDKey:  jujutesting.ControllerTag.Id(),
		controller.CACertKey:          jujutesting.CACert,
		controller.AuditingEnabled:    "1",
		controller.AuditLogMaxBackups: "11",
		controller.PublicDNSAddress:   "controller.test.com:1234",
	})
}

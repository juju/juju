// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/juju/tc"

	controllertypes "github.com/juju/juju/domain/export/types/controller/v4_1_0"
	modeltypes "github.com/juju/juju/domain/export/types/v4_1_0"
)

type decodeSuite struct{}

func TestDecodeSuite(t *testing.T) { tc.Run(t, &decodeSuite{}) }

func (s *decodeSuite) TestPreflightAllocatePublicIPRepresentations(c *tc.C) {
	for _, test := range []struct {
		input string
		want  *bool
	}{
		{"null", nil},
		{"0", new(false)},
		{"1", new(true)},
		{"2", new(true)},
		{"-1", new(true)},
		{"false", new(false)},
		{"true", new(true)},
	} {
		data := fmt.Sprintf(`payload:
  constraint: [{uuid: c, allocate_public_ip: %s}]
  model_constraint: [{constraint_uuid: c}]
`, test.input)
		got, err := DecodeControllerModelProvisioning(strings.NewReader(data))
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("input %s", test.input))
		c.Check(got.ModelConstraints.AllocatePublicIP, tc.DeepEquals, test.want,
			tc.Commentf("input %s", test.input))
	}
	_, err := DecodeControllerModelProvisioning(strings.NewReader(
		"payload: {constraint: [{uuid: c, allocate_public_ip: invalid}]}"))
	c.Check(err, tc.ErrorMatches, `.*invalid allocate_public_ip value "invalid".*`)
}

func (s *decodeSuite) TestTablePresence(c *tc.C) {
	for _, value := range []string{"null", "[]"} {
		controller, err := DecodeControllerDump([]byte("payload:\n  controller_config: " + value))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(controller.Present["controller_config"], tc.IsTrue)
		c.Check(controller.Present["user"], tc.IsFalse)
		c.Check(controller.ControllerConfig, tc.HasLen, 0)
		model, err := DecodeModelDump([]byte("payload:\n  sequence: " + value))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(model.Present["sequence"], tc.IsTrue)
		c.Check(model.Present["space"], tc.IsFalse)
		c.Check(model.Sequence, tc.HasLen, 0)
	}
}

func (s *decodeSuite) TestInvalidDumps(c *tc.C) {
	for _, test := range []struct{ data, message string }{
		{"[", "decoding dump:.*"},
		{"payload: {}", "decoding dump: empty payload"},
		{"payload: {unknown_table: []}", `unknown recovery table "unknown_table"`},
		{"payload: {controller_config: [{key: test, value: test, unknown_column: true}]}", `(?s)table "controller_config":.*field unknown_column not found.*`},
		{"payload: {controller_config: [{key: test, value: [1, 2]}]}", `(?s)table "controller_config":.*cannot unmarshal.*`},
		{"payload: {macaroon_root_key: [{id: key, created_at: 2026-01-01, expires_at: 2027-01-01, root_key: [256]}]}", `table "macaroon_root_key": row 0 column "root_key": byte sequence element 0 is not a byte \(int\)`},
	} {
		_, err := DecodeControllerDump([]byte(test.data))
		c.Check(err, tc.ErrorMatches, test.message)
	}
}

func (s *decodeSuite) TestNullAndBooleanValues(c *tc.C) {
	dump, err := DecodeModelDump([]byte(`payload:
  application_setting:
    - {application_uuid: explicit-null, trust: null}
    - {application_uuid: explicit-false, trust: false}
    - {application_uuid: explicit-true, trust: true}
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(dump.ApplicationSetting, tc.HasLen, 3)
	c.Check(dump.ApplicationSetting[0].Trust, tc.IsNil)
	c.Assert(dump.ApplicationSetting[1].Trust, tc.NotNil)
	c.Check(*dump.ApplicationSetting[1].Trust, tc.IsFalse)
	c.Assert(dump.ApplicationSetting[2].Trust, tc.NotNil)
	c.Check(*dump.ApplicationSetting[2].Trust, tc.IsTrue)
}

func (s *decodeSuite) TestStatusRowScalarConversions(c *tc.C) {
	dump, err := DecodeModelDump([]byte(`payload:
  unit_agent_status:
    - unit_uuid: unit
      status_id: 0x10
      message: null
      data: !!binary AP8=
      updated_at: "2026-01-02T03:04:05Z"
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(dump.UnitAgentStatus, tc.HasLen, 1)
	row := dump.UnitAgentStatus[0]
	c.Check(row.StatusID, tc.Equals, int64(16))
	c.Check(row.Message, tc.IsNil)
	c.Assert(row.Data, tc.NotNil)
	c.Check([]byte(*row.Data), tc.DeepEquals, []byte{0, 255})
	c.Assert(row.UpdatedAt, tc.NotNil)
	c.Check(*row.UpdatedAt, tc.DeepEquals, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
}

func (s *decodeSuite) TestBinaryRepresentations(c *tc.C) {
	for _, test := range []struct {
		value any
		want  []byte
	}{
		{"plain", []byte("plain")},
		{string([]byte{0, 128, 255}), []byte{0, 128, 255}},
		{[]byte{0, 128, 255}, []byte{0, 128, 255}},
		{[]any{0, 128, 255}, []byte{0, 128, 255}},
		{[]any{}, []byte{}},
	} {
		input := []row{{"id": "key", "created_at": time.Time{}, "expires_at": time.Time{}, "root_key": test.value}}
		rows, err := decodeRows[controllertypes.MacaroonRootKey](input, "root_key")
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(rows, tc.HasLen, 1)
		c.Check(rows[0].RootKey, tc.DeepEquals, test.want)
		c.Check(input[0]["root_key"], tc.DeepEquals, test.value)
	}
	for _, value := range []any{true, 12, []any{-1}, []any{1.5}, []any{"1"}} {
		_, err := decodeBinaryValue(value)
		c.Check(err, tc.NotNil)
	}
}

func (s *decodeSuite) TestMissingAndNullColumns(c *tc.C) {
	for _, test := range []struct{ data, message string }{
		{"{key: test}", `table "controller_config": row 0 is missing column "value"`},
		{"{value: test}", `table "controller_config": row 0 is missing column "key"`},
		{"{key: null, value: test}", `table "controller_config": row 0 column "key" cannot be null`},
	} {
		_, err := DecodeControllerDump([]byte("payload: {controller_config: [" + test.data + "]}"))
		c.Check(err, tc.ErrorMatches, test.message)
	}
}

func (s *decodeSuite) TestNullableBinaryText(c *tc.C) {
	for _, value := range []any{nil, "", "plain", []byte{0, 128, 255}} {
		input := []row{{"machine_uuid": "machine", "status_id": 0, "message": nil, "data": value, "updated_at": nil}}
		rows, err := decodeRows[modeltypes.MachineStatus](input, "data")
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(rows, tc.HasLen, 1)
		if value == nil {
			c.Check(rows[0].Data, tc.IsNil)
		} else {
			c.Assert(rows[0].Data, tc.NotNil)
			want, err := decodeBinaryValue(value)
			c.Assert(err, tc.ErrorIsNil)
			c.Check([]byte(*rows[0].Data), tc.DeepEquals, want)
		}
	}
}

func (s *decodeSuite) TestNativeBinary(c *tc.C) {
	for _, value := range []any{nil, "", "plain", []byte{0, 128, 255}, []any{0, 128, 255}} {
		input := []row{{"id": "key", "algorithm_type_id": 0, "ssh_key": "key", "public_key": value}}
		rows, err := decodeRows[controllertypes.ControllerSshHostKey](input, "public_key")
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(rows, tc.HasLen, 1)
		if value == nil {
			c.Check(rows[0].PublicKey, tc.IsNil)
		} else {
			want, err := decodeBinaryValue(value)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(rows[0].PublicKey, tc.DeepEquals, want)
		}
		c.Check(input[0]["public_key"], tc.DeepEquals, value)
	}
}

func (s *decodeSuite) TestExcludedTables(c *tc.C) {
	dump, err := DecodeControllerDump([]byte(`payload:
  schema: [{version: 999}]
  controller_node: [{controller_id: source}]
  controller_node_password: [{controller_id: source}]
  controller_node_nonce: [{controller_id: source}]
  controller_node_agent_version: []
  controller_api_address: []
  controller_agent_address: []
  controller_client_address: []
  controller_peer_address: []
  lease: []
  lease_pin: []
  upgrade_info: []
  upgrade_info_controller_node: []
  change_log: []
  change_log_witness: []
  change_log_namespace: []
  change_log_edit_type: []
  object_store_placement: [{uuid: blob, node_id: source}]
  flag: [{name: bootstrap}]
  autocert_cache: []
  object_store_backend: []
  object_store_backend_s3_config: []
  object_store_drain_info: []
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(dump.Present, tc.HasLen, 0)
	model, err := DecodeModelDump([]byte(`payload:
  schema: []
  change_log: []
  change_log_witness: []
  change_log_namespace: []
  change_log_edit_type: []
  object_store_placement: []
  log_transfer_progress: []
  unit_agent_presence: [{unit_uuid: unit, last_seen: null}]
  machine_agent_presence: []
  k8s_pod_port: []
  k8s_pod_status: []
`))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(model.Present, tc.HasLen, 0)
}

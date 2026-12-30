// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"testing"

	"github.com/juju/tc"

	dbtesting "github.com/juju/juju/internal/database/testing"
)

type operationsSuite struct {
	dbtesting.DqliteSuite
}

func TestOperations(t *testing.T) {
	tc.Run(t, &operationsSuite{})
}

func (s *operationsSuite) SetUpTest(c *tc.C) {
	s.DqliteSuite.SetUpTest(c)
	_, err := s.DB().Exec(`CREATE TABLE agent (
		uuid TEXT NOT NULL PRIMARY KEY, model_name TEXT NOT NULL, status TEXT NOT NULL
	)`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().Exec(`CREATE TABLE agent_events (
		agent_uuid TEXT NOT NULL REFERENCES agent(uuid), event TEXT NOT NULL
	)`)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *operationsSuite) TestMultipleRows(c *tc.C) {
	tx, err := s.DB().BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = tx.Rollback() }()

	model := Model{Name: "model-one"}
	c.Assert(seedModelAgents(3)(model, tx), tc.ErrorIsNil)
	c.Assert(seedModelAgents(2)(Model{Name: "model-two"}, tx), tc.ErrorIsNil)
	c.Assert(updateModelAgentStatus(3, "active")(model, tx), tc.ErrorIsNil)
	c.Assert(generateAgentEvents(3)(model, tx), tc.ErrorIsNil)

	var count int
	err = tx.QueryRow(`SELECT COUNT(*) FROM agent WHERE model_name = $1 AND status = $2`,
		"model-one", "active").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 3)
	err = tx.QueryRow(`SELECT COUNT(*) FROM agent WHERE model_name = $1 AND status = $2`,
		"model-two", "inactive").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 2)
	err = tx.QueryRow(`SELECT COUNT(*) FROM agent_events e
		JOIN agent a ON a.uuid = e.agent_uuid
		WHERE a.model_name = $1 AND e.event = $2`, "model-one", "event").Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 3)
}

func (s *operationsSuite) TestEmptyInputs(c *tc.C) {
	c.Check(SliceToPlaceholder([]string(nil)), tc.Equals, "")
	c.Check(SliceToPlaceholder([]int{1, 2, 3}), tc.Equals, "$1,$2,$3")

	tx, err := s.DB().BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = tx.Rollback() }()

	model := Model{Name: "empty"}
	c.Assert(updateModelAgentStatus(0, "active")(model, tx), tc.ErrorIsNil)
}

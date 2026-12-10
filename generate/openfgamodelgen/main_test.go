// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/juju/tc"
	_ "github.com/mattn/go-sqlite3"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/juju/juju/domain/access/authorisation"
	coretesting "github.com/juju/juju/internal/testing"
)

type generatorSuite struct {
	coretesting.BaseSuite
}

func TestGeneratorSuite(t *testing.T) {
	tc.Run(t, &generatorSuite{})
}

func (s *generatorSuite) TestGenerate(c *tc.C) {
	destination := filepath.Join(c.MkDir(), "model.sql")
	c.Assert(generate(destination), tc.ErrorIsNil)
	patch, err := os.ReadFile(destination)
	c.Assert(err, tc.ErrorIsNil)

	db, err := sql.Open("sqlite3", ":memory:")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	_, err = db.ExecContext(c.Context(), `
CREATE TABLE openfga_store (id TEXT, name TEXT, created_at TEXT, updated_at TEXT);
CREATE TABLE openfga_authorization_model (store_id TEXT, model_id TEXT, model TEXT);`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = db.ExecContext(c.Context(), string(patch))
	c.Assert(err, tc.ErrorIsNil)

	var storeID, modelID, modelJSON string
	err = db.QueryRowContext(c.Context(), `
SELECT s.id, m.model_id, m.model
FROM openfga_store AS s
JOIN openfga_authorization_model AS m ON s.id = m.store_id`).Scan(&storeID, &modelID, &modelJSON)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(storeID, tc.Equals, authorisation.StoreID)
	c.Check(modelID, tc.Equals, authorisation.ModelV1ID)
	compiledJSON, err := authorisation.ModelV1JSON()
	c.Assert(err, tc.ErrorIsNil)
	var model, compiledModel openfgav1.AuthorizationModel
	c.Assert(protojson.Unmarshal([]byte(modelJSON), &model), tc.ErrorIsNil)
	c.Assert(protojson.Unmarshal([]byte(compiledJSON), &compiledModel), tc.ErrorIsNil)
	c.Check(proto.Equal(&model, &compiledModel), tc.IsTrue)
}

func (s *generatorSuite) TestGenerateDoesNotOverwrite(c *tc.C) {
	destination := filepath.Join(c.MkDir(), "model.sql")
	c.Assert(os.WriteFile(destination, []byte("frozen patch"), 0644), tc.ErrorIsNil)
	c.Assert(generate(destination), tc.ErrorIsNil)
	data, err := os.ReadFile(destination)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Equals, "frozen patch")
}

func (s *generatorSuite) TestGenerateRequiresDestination(c *tc.C) {
	c.Check(generate(""), tc.ErrorMatches, "destination is required")
}

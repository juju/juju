// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/juju/tc"
)

type generatorSuite struct{}

func TestGeneratorSuite(t *testing.T) {
	tc.Run(t, &generatorSuite{})
}

// TestConstraintChangeRequiresDelta verifies that regeneration preserves a
// delta for a constraint change even when the exported struct is unchanged.
func (s *generatorSuite) TestConstraintChangeRequiresDelta(c *tc.C) {
	_, filename, _, ok := runtime.Caller(0)
	c.Assert(ok, tc.IsTrue)
	path := filepath.Join(filepath.Dir(filename), "../../domain/export/types/v4_0_12/model.go")
	structs, err := parseModelTypes(path)
	c.Assert(err, tc.ErrorIsNil)
	unchanged := classifyFields(structs, structs)
	c.Check(slices.Contains(unchanged.Unchanged, "CharmManifestBase"), tc.IsTrue)

	changed := classifyFields(structs, structs, "CharmManifestBase")
	c.Check(slices.Contains(changed.Unchanged, "CharmManifestBase"), tc.IsFalse)
	c.Check(changed.Changed, tc.DeepEquals, []changedField{{
		Name: "CharmManifestBase", SrcType: "CharmManifestBase", DstType: "CharmManifestBase",
		ConstraintChanged: true,
	}})
}

func (s *generatorSuite) TestExportGeneratorDoesNotOwnImportTemplates(c *tc.C) {
	_, filename, _, ok := runtime.Caller(0)
	c.Assert(ok, tc.IsTrue)

	dir := filepath.Dir(filename)
	for _, name := range []string{"import.tmpl", "import_test.tmpl"} {
		_, err := os.Stat(filepath.Join(dir, name))
		c.Assert(err, tc.ErrorIs, os.ErrNotExist)
	}
}

func (s *generatorSuite) TestNewExportTableAddsNullMarkers(c *tc.C) {
	table := newExportTable("some_table", "SomeTable", []column{
		{Name: "uuid", Type: "TEXT", NotNull: true},
		{Name: "enabled", Type: "BOOLEAN"},
		{Name: "updated_at", Type: "DATETIME"},
	})

	c.Check(table.NullableColumns, tc.DeepEquals, []nullableColumn{
		{Name: "enabled", FieldName: "Enabled"},
		{Name: "updated_at", FieldName: "UpdatedAt"},
	})
}

func (s *generatorSuite) TestAffectedNullableTypes(c *tc.C) {
	for _, columnType := range []string{"BOOLEAN", "DATETIME", "DATE", "TIMESTAMP"} {
		c.Check(isAffectedNullableType(column{Type: columnType}), tc.IsTrue)
	}
	c.Check(isAffectedNullableType(column{Type: "TEXT"}), tc.IsFalse)
	c.Check(isAffectedNullableType(column{Type: "BOOLEAN", NotNull: true}), tc.IsFalse)
}

func (s *generatorSuite) TestConstraintPublicIPExportType(c *tc.C) {
	col := column{Name: "allocate_public_ip", Type: "INT"}
	definition, _, err := generateStruct("constraint", []column{col})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(strings.Contains(definition, "AllocatePublicIp *bool"), tc.IsTrue)

	definition, _, err = generateStruct("other", []column{col})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(strings.Contains(definition, "AllocatePublicIp *int64"), tc.IsTrue)

	col.NotNull = true
	_, _, err = generateStruct("constraint", []column{col})
	c.Check(err, tc.ErrorMatches, "constraint.allocate_public_ip must be a nullable INT")
}

// TestExcludedModelExportTables checks that operational tables are
// excluded from the generated model export, and model tables are not.
func (s *generatorSuite) TestExcludedModelExportTables(c *tc.C) {
	c.Check(slices.Contains(modelPass().excludedTables, "log_transfer_progress"), tc.IsTrue)
	c.Check(slices.Contains(modelPass().excludedTables, "sqlite_sequence"), tc.IsTrue)
	c.Check(slices.Contains(modelPass().excludedTables, "machine"), tc.IsFalse)

	// The controller backup is a faithful snapshot: only SQLite's own
	// bookkeeping is skipped there.
	c.Check(slices.Contains(controllerPass().excludedTables, "log_transfer_progress"), tc.IsFalse)
	c.Check(slices.Contains(controllerPass().excludedTables, "sqlite_sequence"), tc.IsTrue)
}

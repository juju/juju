// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/juju/collections/set"
	"github.com/juju/tc"

	"github.com/juju/juju/core/database/schema"
	databasetesting "github.com/juju/juju/internal/database/testing"
	"github.com/juju/juju/internal/uuid"
)

//go:generate go run github.com/canonical/gomock/mockgen -package schema -destination fs_mock_test.go github.com/juju/juju/domain/schema ReadFileDirFS
//go:generate go run github.com/canonical/gomock/mockgen -package schema -destination dir_entry_mock_test.go io/fs DirEntry

type schemaBaseSuite struct {
	databasetesting.DqliteSuite

	seq int64
}

// NewCleanDB returns a new sql.DB reference.
func (s *schemaBaseSuite) NewCleanDB(c *tc.C) *sql.DB {
	dir := c.MkDir()

	url := fmt.Sprintf("file:%s/db.sqlite3?_foreign_keys=1", dir)
	c.Logf("Opening sqlite3 db with: %v", url)

	db, err := sql.Open("sqlite3", url)
	c.Assert(err, tc.ErrorIsNil)

	return db
}

func (s *schemaBaseSuite) applyDDL(c *tc.C, ddl *schema.Schema) {
	if s.Verbose {
		ddl.Hook(func(i int, statement string) (string, error) {
			c.Logf("-- Applying schema change %d\n%s\n", i, statement)
			return statement, nil
		})
	}
	changeSet, err := ddl.Ensure(c.Context(), s.TxnRunner())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(changeSet.Current, tc.Equals, 0)
	c.Check(changeSet.Post, tc.Equals, ddl.Len())
}

func (s *schemaBaseSuite) reapplyDDL(c *tc.C, ddl *schema.Schema) {
	if s.Verbose {
		ddl.Hook(func(i int, statement string) (string, error) {
			c.Logf("-- Reapplying schema change %d\n%s\n", i, statement)
			return statement, nil
		})
	}
	_, err := ddl.Ensure(c.Context(), s.TxnRunner())
	c.Assert(err, tc.ErrorIsNil)
}

func (s *schemaBaseSuite) assertExecSQL(c *tc.C, q string, args ...any) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *schemaBaseSuite) assertExecSQLError(c *tc.C, q string, errMsg string, args ...any) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, q, args...)
		return err
	})
	c.Assert(err, tc.ErrorMatches, errMsg)
}

var (
	internalTableNames = set.NewStrings(
		"schema",
		"sqlite_sequence",
	)
)

func (s *schemaBaseSuite) nextSeq() int64 {
	// Currently tests are run sequentially, but just in case.
	return atomic.AddInt64(&s.seq, 1)
}

func (s *schemaBaseSuite) getNamespaceID(
	c *tc.C, namespace string,
) int {
	row := s.DB().QueryRowContext(
		c.Context(),
		"SELECT id FROM change_log_namespace WHERE namespace = ?",
		namespace,
	)
	var nsID int
	err := row.Scan(&nsID)
	c.Assert(err, tc.ErrorIsNil)
	return nsID
}

func (s *schemaBaseSuite) clearChangeEvents(
	c *tc.C, nsID int, changed string,
) {
	_, err := s.DB().Exec(
		"DELETE FROM change_log WHERE namespace_id = ? AND changed = ?",
		nsID, changed,
	)
	c.Assert(err, tc.ErrorIsNil)
}

// assertChangeEvent asserts that a single change event exists for the provided
// namespace and changed value. If successful the matching change event will be
// deleted from the database so subsequent calls can be made to this func within
// a single test.
func (s *schemaBaseSuite) assertChangeEvent(
	c *tc.C, namespace string, changed string,
) {
	nsID := s.getNamespaceID(c, namespace)

	row := s.DB().QueryRow(`
SELECT COUNT(*)
FROM   change_log
WHERE  namespace_id = ?
AND    changed = ?`, nsID, changed)
	var count int
	err := row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(count, tc.Equals, 1)

	s.clearChangeEvents(c, nsID, changed)
}

// assertNoChangeEvent asserts that no change event exists for the provided
// namespace and changed value.
func (s *schemaBaseSuite) assertNoChangeEvent(
	c *tc.C, namespace string, changed string,
) {
	nsID := s.getNamespaceID(c, namespace)

	row := s.DB().QueryRow(`
SELECT COUNT(*)
FROM   change_log
WHERE  namespace_id = ?
AND    changed = ?`, nsID, changed)
	var count int
	err := row.Scan(&count)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

// newNetNode creates a new net node in the model. The net node is not
// associated with any machine or units.
func (s *schemaBaseSuite) newNetNode(c *tc.C) string {
	nodeUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(
		c.Context(),
		"INSERT INTO net_node VALUES (?)",
		nodeUUID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)

	return nodeUUID.String()
}

// newMachine creates a machine in the model on the supplied net node,
// returning the machine UUID.
func (s *schemaBaseSuite) newMachine(
	c *tc.C,
	nodeUUID string,
) string {
	machineUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	name := "mfoo-" + machineUUID.String()

	_, err = s.DB().Exec(`
INSERT INTO machine (uuid, name, net_node_uuid, life_id) VALUES (?, ?, ?, 0)`,
		machineUUID.String(), name, nodeUUID)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID.String()
}

// constraintNameRegexp matches the name of each constraint that starts a line
// in a table definition, so that comments are not matched.
var constraintNameRegexp = regexp.MustCompile(`(?im)^\s*CONSTRAINT\s+(\S+)`)

// assertUniqueConstraintNames asserts that no table declares the same
// constraint name more than once. SQLite accepts duplicates, but they make the
// constraints indistinguishable by name and are not valid in standard SQL.
func (s *schemaBaseSuite) assertUniqueConstraintNames(c *tc.C) {
	rows, err := s.DB().QueryContext(c.Context(),
		`SELECT name, sql FROM sqlite_master WHERE type = 'table' AND sql IS NOT NULL`)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	constraints := 0
	for rows.Next() {
		var table, ddl string
		c.Assert(rows.Scan(&table, &ddl), tc.ErrorIsNil)

		seen := set.NewStrings()
		for _, match := range constraintNameRegexp.FindAllStringSubmatch(ddl, -1) {
			name := strings.ToLower(match[1])
			c.Check(seen.Contains(name), tc.IsFalse,
				tc.Commentf("table %q repeats constraint name %q", table, name))
			seen.Add(name)
			constraints++
		}
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)

	// Guard against the pattern silently matching nothing.
	c.Check(constraints, tc.GreaterThan, 0)
}

func readEntityNames(c *tc.C, db *sql.DB, entity_type string) []string {
	ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
	defer cancel()

	tx, err := db.BeginTx(ctx, nil)
	c.Assert(err, tc.ErrorIsNil)

	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT name FROM sqlite_master WHERE type = ? ORDER BY name ASC;`, entity_type)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	var names []string
	for rows.Next() {
		var name string
		err = rows.Scan(&name)
		c.Assert(err, tc.ErrorIsNil)
		names = append(names, name)
	}

	err = tx.Commit()
	c.Assert(err, tc.ErrorIsNil)

	return names
}

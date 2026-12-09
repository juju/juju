// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package database

import (
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/internal/database/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type migrationSuite struct {
	testing.DqliteSuite
}

func TestMigrationSuite(t *stdtesting.T) {
	tc.Run(t, &migrationSuite{})
}

func (s *migrationSuite) TestMigrationSuccess(c *tc.C) {
	patches := schema.New()
	patches.Add(
		schema.MakePatch("CREATE TABLE band(name TEXT NOT NULL PRIMARY KEY);"),
		schema.MakePatch("INSERT INTO band VALUES ($1);", "Blood Incantation"),
	)

	db := s.DB()
	m := NewDBMigration(&txnRunner{db: db}, loggertesting.WrapCheckLog(c), patches)
	c.Assert(m.Apply(c.Context()), tc.ErrorIsNil)

	rows, err := db.Query("SELECT * from band;")
	c.Assert(err, tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) { _ = rows.Close() })

	var band string
	c.Assert(rows.Next(), tc.IsTrue)
	c.Assert(rows.Scan(&band), tc.ErrorIsNil)
	c.Check(band, tc.Equals, "Blood Incantation")
}

func (s *migrationSuite) TestRawNumberedPlaceholderBinding(c *tc.C) {
	var first, second, repeated string
	err := s.DB().QueryRowContext(c.Context(),
		"SELECT $1, $2, $1", "first", "second",
	).Scan(&first, &second, &repeated)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(first, tc.Equals, "first")
	c.Check(second, tc.Equals, "second")
	c.Check(repeated, tc.Equals, "first")

	// This deliberately uses out-of-order numbers to demonstrate SQLite's
	// first-appearance binding; ordinary queries must number in appearance order.
	// sqlplaceholdercheck:ignore demonstrates SQLite's first-appearance binding
	err = s.DB().QueryRowContext(c.Context(),
		"SELECT $2, $1, $2", "first", "second",
	).Scan(&first, &second, &repeated)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(first, tc.Equals, "first")
	c.Check(second, tc.Equals, "second")
	c.Check(repeated, tc.Equals, "first")
}

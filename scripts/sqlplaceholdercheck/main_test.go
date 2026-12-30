// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/juju/tc"
)

func TestCheckSQL(t *testing.T) {
	tc.Run(t, &checkerSuite{})
}

type checkerSuite struct{}

func (s *checkerSuite) TestPlaceholders(c *tc.C) {
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"SELECT $1, $2, $1, $3", nil},
		{"SELECT ?, $1", []string{"anonymous SQL placeholder; use $N numbered by first appearance"}},
		{"SELECT $2, $1, $2", []string{
			"$2 appears before $1; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance",
			"$1 appears before $2; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance",
		}},
		{"SELECT $1, $3, $3", []string{"$3 appears before $2; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance"}},
		{"SELECT $0, $01", []string{
			"$0 appears before $1; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance",
			"$01 appears before $2; SQLite binds $N parameters by first appearance, so number them $1, $2, ... in order of appearance",
		}},
		{"SELECT '?', 'it''s $4', \"?\", `?`, [?], $1 -- ? $5\n/* ? $9 */", nil},
		{"SELECT a$2, _b$3, $1", nil},
		{"SELECT :name, @other, $1", []string{
			"unsupported SQL parameter :name; use $N numbered by first appearance",
			"unsupported SQL parameter @other; use $N numbered by first appearance",
		}},
		{"SELECT $1a, $1b", []string{
			"unsupported SQL parameter $1a; use $N numbered by first appearance",
			"unsupported SQL parameter $1b; use $N numbered by first appearance",
		}},
		{"SELECT $1::text", []string{"unsupported SQL parameter $1::text; use $N numbered by first appearance"}},
		{"SELECT ':name', a::text, $1", nil},
		{"SELECT $1; SELECT $1", []string{"multiple SQL statements with parameters; use a separate call for each statement"}},
		{"SELECT 1; SELECT $1", []string{"multiple SQL statements with parameters; use a separate call for each statement"}},
		{"SELECT 1; SELECT 2", nil},
		{"SELECT ';', $1 /* ; */; -- done; really\n ; ", nil},
	} {
		c.Check(checkSQL(test.query), tc.DeepEquals, test.want, tc.Commentf("%s", test.query))
	}
}

func (s *checkerSuite) TestSinks(c *tc.C) {
	for _, test := range []struct {
		call string
		want string
	}{
		{`tx.Exec("?", 1)`, "anonymous SQL placeholder"},
		{`tx.Query("?", 1)`, "anonymous SQL placeholder"},
		{`tx.QueryRow("?", 1)`, "anonymous SQL placeholder"},
		{`tx.ExecContext(ctx, "?", 1)`, "anonymous SQL placeholder"},
		{`tx.QueryContext(ctx, "?", 1)`, "anonymous SQL placeholder"},
		{`tx.QueryRowContext(ctx, "?", 1)`, "anonymous SQL placeholder"},
		{`tx.PrepareContext(ctx, "?")`, "anonymous SQL placeholder"},
		{`tx.Prepare("?")`, "anonymous SQL placeholder"},
		{`sch.MakePatch("?", 1)`, "anonymous SQL placeholder"},
		{`schema.MakePatch("?", 1)`, ""},
		{`tx.Exec("INSERT INTO t VALUES ($1); INSERT INTO t VALUES ($1)", 1, 2)`, "multiple SQL statements with parameters"},
		{`tx.Exec("INSERT INTO t VALUES ($1); INSERT INTO t VALUES ($1)", 1)`, "multiple SQL statements with parameters"},
		{`tx.Query("SELECT :name, $1", 1)`, "unsupported SQL parameter :name"},
		{`tx.Query("SELECT :name, $1", 1, 2)`, "unsupported SQL parameter :name"},
		{`tx.Prepare("?", sample)`, ""},
		{`tx.PrepareContext(ctx, "?", sample)`, ""},
		{`tx.PrepareContext("?")`, ""},
		{`sa.Prepare("?")`, ""},
		{`sa.MustPrepare("?")`, ""},
		{`tx.Query(ctx, stmt)`, ""},
		{`fmt.Println("Select a?")`, ""},
		{`tx.Query("$1, $1", 1)`, ""},
		{`tx.Query("$1, $2", 1)`, "2 distinct $N parameters but 1 bind arguments"},
		{`tx.Query("$1, $2", args...)`, ""},
		{`tx.Query("SELECT 1", 1)`, ""},
		{`tx.Prepare("$1, $2")`, ""},
		{`tx.PrepareContext(ctx, "$1, $2")`, ""},
	} {
		source := `package fixture
import sa "github.com/canonical/sqlair"
import sch "github.com/juju/juju/core/database/schema"
import "github.com/juju/schema"
func f() { ` + test.call + " }\n"
		findings, err := checkFile("fixture.go", []byte(source))
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", test.call))
		if test.want == "" {
			c.Check(findings, tc.HasLen, 0, tc.Commentf("%s", test.call))
		} else {
			c.Assert(findings, tc.HasLen, 1, tc.Commentf("%s", test.call))
			c.Check(findings[0], tc.Contains, test.want, tc.Commentf("%s", test.call))
		}
	}
}

func (s *checkerSuite) TestWrappers(c *tc.C) {
	sources := map[string][]byte{
		"pkg/wrappers.go": []byte(`package fixture
func direct(query string, args ...any) { tx.Exec(query, args...) }
func indirect(query string, args ...any) { direct(query, args...) }
func metadata(query string, label string) { tx.Exec(query) }
func changedParam(query string) { query = "safe"; tx.Exec(query) }
func changedArgs(query string, args ...any) { args = append(args, 1); tx.Exec(query, args...) }
func (s *one) query(comment string, query string, args ...any) { tx.Exec(query, args...) }
func (s *two) query(query string, args ...any) { tx.Exec(query, args...) }
`),
		"pkg/calls.go": []byte(`package fixture
func f(a *one, b *two) {
    direct("?", 1)
    indirect("$1, $2", 1)
    a.query("not SQL?", "?", 1)
    b.query("?", 1)
    metadata("$1", "not a bind argument")
    changedParam("?")
    changedArgs("$1, $2", 1)
    exec := func(query string, args ...any) { tx.Exec(query, args...) }
    exec("?", 1)
    var viaVar = func(query string) { tx.Exec(query) }
    viaVar("?")
    changed := func(query string) { tx.Exec(query) }
    changed = other
    changed("?")
}
`),
		"other/calls.go": []byte(`package fixture
func f() { direct("?") }
`),
	}
	findings, err := checkFiles(sources)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(findings, tc.HasLen, 6)
	c.Check(findings[0], tc.Contains, "pkg/calls.go:3")
	c.Check(findings[1], tc.Contains, "2 distinct $N parameters but 1 bind arguments")
	c.Check(findings[2], tc.Contains, "pkg/calls.go:5")
	c.Check(findings[3], tc.Contains, "pkg/calls.go:6")
	c.Check(findings[4], tc.Contains, "pkg/calls.go:11")
	c.Check(findings[5], tc.Contains, "pkg/calls.go:13")
}

func (s *checkerSuite) TestEmbeddedWrappers(c *tc.C) {
	sources := map[string][]byte{
		"pkg/base.go": []byte(`package fixture
type base struct {}
func (s *base) query(c any, query string, args ...any) { tx.Exec(query, args...) }
type other struct {}
func (s *other) query(query string, args ...any) { tx.Exec(query, args...) }
type unrelated struct {}
func (s *unrelated) query(c any, query string) { fmt.Println(query) }
type shadowed struct { base }
func (s *shadowed) query(c any, query string) { fmt.Println(query) }
type left struct {}
func (s *left) check(query string) { tx.Exec(query) }
type right struct {}
func (s *right) check(query string) { tx.Exec(query) }
type ambiguous struct { left; right }
type fieldShadow struct { base; query func(any, string) }
`),
		"pkg/outer.go": []byte(`package fixture
type outer struct { *base }
type nested struct { outer }
type baseAlias = base
type aliased struct { baseAlias }
func (s *outer) helper(query string, args ...any) { s.query(c, query, args...) }
func unrelatedLocal() { type nested struct {}; _ = nested{} }
func f(a *outer, b *nested, alias *aliased, u *unrelated, sh *shadowed, amb *ambiguous, field *fieldShadow) {
    a.query(c, "?", 1)
    b.query(c, "?", 1)
    alias.query(c, "?", 1)
    a.helper("?", 1)
    u.query(c, "?")
    sh.query(c, "?")
    amb.check("?")
    field.query(c, "?")
}
`),
	}
	findings, err := checkFiles(sources)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(findings, tc.HasLen, 4)
	c.Check(findings[0], tc.Contains, "pkg/outer.go:9")
	c.Check(findings[1], tc.Contains, "pkg/outer.go:10")
	c.Check(findings[2], tc.Contains, "pkg/outer.go:11")
	c.Check(findings[3], tc.Contains, "pkg/outer.go:12")
}

func (s *checkerSuite) TestAmbiguousForwarding(c *tc.C) {
	source := []byte(`package fixture
func both(a, b string) { tx.Exec(a); tx.Exec(b) }
func indirect(a, b string) { both(a, b) }
func early(a, b string) { late(a, b) }
func late(a, b string) { tx.Exec(a); forward(b) }
func forward(query string) { tx.Exec(query) }
func varying(query string, args ...any) {
    tx.Exec(query, args...)
    tx.Exec(query, 1)
}
func reversed(query string, args ...any) {
    tx.Exec(query, 1)
    tx.Exec(query, args...)
}
func f() {
    both("?", "?")
    indirect("?", "?")
    early("?", "?")
    varying("$1, $2", 1)
    reversed("$1, $2", 1)
}
`)
	findings, err := checkFile("fixture.go", source)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(findings, tc.HasLen, 0)
}

func (s *checkerSuite) TestUnqualifiedMakePatch(c *tc.C) {
	for _, test := range []struct {
		source string
		want   int
	}{
		{`package schema; func f() { MakePatch("SELECT ?", 1) }`, 1},
		{`package other; func f() { MakePatch("SELECT ?", 1) }`, 0},
		{`package other; import "github.com/juju/juju/core/database/schema"; func f() { schema.MakePatch("SELECT ?", 1) }`, 1},
		{`package schema; func f() { MakePatch := func(string) {}; MakePatch("SELECT ?") }`, 0},
	} {
		findings, err := checkFile("fixture.go", []byte(test.source))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(findings, tc.HasLen, test.want, tc.Commentf("%s", test.source))
	}
}

func (s *checkerSuite) TestDirectivesAndDefinitions(c *tc.C) {
	source := []byte(`package fixture
func f() {
    // sqlplaceholdercheck:ignore deliberate test
    tx.Query("?")
    //sqlplaceholdercheck:ignore another deliberate test
    tx.Query("?")
    // sqlplaceholdercheck:ignore no finding
    tx.Query("$1", 1)
    // sqlplaceholdercheck:ignore
    tx.Query("?")
    query := "?"
    tx.Query(query)
    changed := "?"
    changed = "$1"
    tx.Query(changed)
    other() // sqlplaceholdercheck:ignore misplaced
    tx.Query("?")
}
`)
	findings, err := checkFile("fixture.go", source)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(findings, tc.HasLen, 6)
	c.Check(findings[0], tc.Contains, "fixture.go:10")
	c.Check(findings[1], tc.Contains, "query defined at fixture.go:11")
	c.Check(findings[2], tc.Contains, "fixture.go:17")
	c.Check(findings[3], tc.Contains, "fixture.go:7:5: unused ignore directive")
	c.Check(findings[4], tc.Contains, "fixture.go:9:5: ignore directive requires a reason")
	c.Check(findings[5], tc.Contains, "ignore directive must be on its own line")
}

func (s *checkerSuite) TestSiblingFileConstants(c *tc.C) {
	sources := map[string][]byte{
		"pkg/calls.go": []byte(`package fixture
func f(param string) {
    tx.Query(query, 1)
    tx.Query("SELECT " + columns, 1)
    tx.Query(variable, 1)
    tx.Query(tagged, 1)
}
func shadowed(query string) {
    tx.Query(query, 1)
    columns := "$1"
    tx.Query(columns, 1)
}
`),
		"pkg/queries.go": []byte(`package fixture
const placeholder = "?"
const query = "SELECT " + placeholder
const columns = placeholder
const tagged = "?"
var variable = "?"
`),
		"pkg/queries_other.go": []byte(`package fixture
const tagged = "$1"
`),
		"other/calls.go": []byte(`package fixture
func f() { tx.Query(query, 1) }
`),
	}
	findings, err := checkFiles(sources)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(findings, tc.HasLen, 2)
	c.Check(findings[0], tc.Contains, "pkg/calls.go:3")
	c.Check(findings[0], tc.Contains, "query defined at pkg/queries.go:3")
	c.Check(findings[1], tc.Contains, "pkg/calls.go:4")
}

func (s *checkerSuite) TestInvalidGo(c *tc.C) {
	_, err := checkFile("invalid.go", []byte("package"))
	c.Assert(err, tc.NotNil)
}

func (s *checkerSuite) TestWalkSkipsTestdata(c *tc.C) {
	root := c.MkDir()
	testdata := filepath.Join(root, "testdata")
	c.Assert(os.Mkdir(testdata, 0755), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(root, "valid.go"), []byte("package valid"), 0644), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(testdata, "invalid.go"), []byte("not Go"), 0644), tc.ErrorIsNil)

	files, err := goFiles(root)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(files, tc.DeepEquals, map[string][]string{root: {filepath.Join(root, "valid.go")}})
}

func (s *checkerSuite) TestWalkSkipsTestHarnessDirectories(c *tc.C) {
	root := c.MkDir()
	stale := filepath.Join(root, "tests", "tmp.abc", "scripts")
	kept := filepath.Join(root, "other", "tmp.abc")
	for _, dir := range []string{stale, kept} {
		c.Assert(os.MkdirAll(dir, 0755), tc.ErrorIsNil)
		c.Assert(os.WriteFile(filepath.Join(dir, "query.go"), []byte("package query"), 0644), tc.ErrorIsNil)
	}

	files, err := goFiles(root)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(files, tc.DeepEquals, map[string][]string{kept: {filepath.Join(kept, "query.go")}})
}

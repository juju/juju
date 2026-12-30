// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package authorization

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/juju/tc"
	"github.com/openfga/openfga/assets"

	coretesting "github.com/juju/juju/internal/testing"
)

//go:embed sqlite-migrations.tsv
var migrationManifest string

type migrationsSuite struct {
	coretesting.BaseSuite
}

func TestMigrationsSuite(t *testing.T) {
	tc.Run(t, &migrationsSuite{})
}

func (s *migrationsSuite) TestUpstreamSQLiteMigrationReview(c *tc.C) {
	migrations, err := fs.Sub(assets.EmbedMigrations, assets.SqliteMigrationDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(verifyMigrations(migrations, migrationManifest), tc.ErrorIsNil)
}

func (s *migrationsSuite) TestMigrationReviewDetectsUpstreamChanges(c *tc.C) {
	data := []byte("-- reviewed migration\n")
	manifest := fmt.Sprintf("001.sql\t%x\tported\tJuju schema patch\n", sha256.Sum256(data))
	migrations := fstest.MapFS{"001.sql": {Data: data}}
	c.Check(verifyMigrations(migrations, manifest), tc.ErrorIsNil)

	migrations["002.sql"] = &fstest.MapFile{}
	c.Check(verifyMigrations(migrations, manifest), tc.ErrorMatches, `new upstream SQLite migration 002\.sql needs review`)
	delete(migrations, "002.sql")
	migrations["001.sql"] = &fstest.MapFile{Data: []byte("-- changed")}
	c.Check(verifyMigrations(migrations, manifest), tc.ErrorMatches, `upstream SQLite migration 001\.sql changed .*`)
	delete(migrations, "001.sql")
	c.Check(verifyMigrations(migrations, manifest), tc.ErrorMatches, `upstream SQLite migration 001\.sql was removed.*`)
}

func verifyMigrations(migrations fs.FS, manifest string) error {
	reviewed := make(map[string]string)
	for line := range strings.SplitSeq(manifest, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 4 || path.Base(fields[0]) != fields[0] || !strings.HasSuffix(fields[0], ".sql") {
			return fmt.Errorf("invalid SQLite migration review: %q", line)
		}
		name, digest := fields[0], fields[1]
		if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) != sha256.Size {
			return fmt.Errorf("invalid SHA-256 for SQLite migration %s", name)
		}
		switch fields[2] {
		case "ported", "already covered", "not applicable":
		default:
			return fmt.Errorf("invalid review disposition for SQLite migration %s", name)
		}
		if strings.TrimSpace(fields[3]) == "" || reviewed[name] != "" {
			return fmt.Errorf("missing rationale or duplicate review for SQLite migration %s", name)
		}
		reviewed[name] = digest
	}

	entries, err := fs.ReadDir(migrations, ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		want, ok := reviewed[name]
		if !ok {
			return fmt.Errorf("new upstream SQLite migration %s needs review", name)
		}
		data, err := fs.ReadFile(migrations, name)
		if err != nil {
			return err
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
			return fmt.Errorf("upstream SQLite migration %s changed (SHA-256 %s); review it", name, got)
		}
		delete(reviewed, name)
	}
	for name := range reviewed {
		return fmt.Errorf("upstream SQLite migration %s was removed; review its impact", name)
	}
	return nil
}

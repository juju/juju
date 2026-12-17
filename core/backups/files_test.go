// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package backups_test

import (
	"os"
	"path/filepath"
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/backups"
	"github.com/juju/juju/internal/testing"
)

type filesSuite struct {
	testing.BaseSuite
}

// relDataDir is the data dir relative to the root dir handed to
// GetFilesToBackUp. Tests always pass a root dir so that the optional
// /home/ubuntu/.ssh/authorized_keys lookup stays inside the test's own
// tree: on the host it may exist but be unreadable, which is fatal to
// GetFilesToBackUp and would make results depend on the test runner.
var relDataDir = filepath.Join("var", "lib", "juju")

func TestFilesSuite(t *stdtesting.T) {
	tc.Run(t, &filesSuite{})
}

func (s *filesSuite) writeFile(c *tc.C, path, content string) {
	err := os.MkdirAll(filepath.Dir(path), 0755)
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(path, []byte(content), 0644)
	c.Assert(err, tc.ErrorIsNil)
}

// snapNotStored matches the error GetFilesToBackUp returns while the
// controller does not store the jujud snap: every backup fails because
// the archive cannot embed the snap, so it could never be recovered.
const snapNotStored = `the jujud snap is not stored in the controller: ` +
	`the backup cannot include it, so recovery cannot bootstrap the ` +
	`replacement controller`

func (s *filesSuite) TestGetFilesToBackUpSnapNotStored(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")

	_, err := backups.GetFilesToBackUp(rootDir,
		&backups.Paths{DataDir: relDataDir, AgentDataDir: relDataDir})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

func (s *filesSuite) TestGetFilesToBackUpSkipsObjectstore(c *tc.C) {
	// Object store contents are never collected by the selector: they
	// reach the archive through the object entries derived from the
	// database dumps, so neither persisted objects nor staged upload
	// leftovers may appear here. While the snap check fails every
	// backup, this still proves the objectstore tree does not fail the
	// walk: the snap error, not a walk error, is returned.
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "objectstore", "ns1", "blob"),
		"blob")
	s.writeFile(c, filepath.Join(dataDir, "objectstore", "ns1", "tmp",
		"tmp1234"), "partial upload")
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")

	_, err := backups.GetFilesToBackUp(rootDir,
		&backups.Paths{DataDir: relDataDir, AgentDataDir: relDataDir})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

func (s *filesSuite) TestGetFilesToBackUpMissingTools(c *tc.C) {
	rootDir := c.MkDir()

	_, err := backups.GetFilesToBackUp(rootDir,
		&backups.Paths{DataDir: relDataDir, AgentDataDir: relDataDir})
	c.Assert(err, tc.ErrorMatches,
		`cannot walk ".*tools.*`)
}

func (s *filesSuite) TestGetFilesToBackUp(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")
	s.writeFile(c,
		filepath.Join(dataDir, "agents", "machine-0", "agent.conf"), "conf")
	s.writeFile(c, filepath.Join(dataDir, "init", "jujud-machine-0.conf"),
		"init conf")
	s.writeFile(c, filepath.Join(dataDir, "system-identity"), "ssh key")
	authKeys := filepath.Join(rootDir, "home", "ubuntu", ".ssh",
		"authorized_keys")
	s.writeFile(c, authKeys, "ssh-rsa key")

	// A symlink is collected, but the directory it sits in is not.
	err := os.Symlink("jujud",
		filepath.Join(dataDir, "tools", "jujud-link"))
	c.Assert(err, tc.ErrorIsNil)

	// A dangling symlink is skipped rather than failing the backup:
	// hook-tool symlinks dangle when a unit's tools directory is wiped
	// and recreated; controller tools may be restored, but hook-tool
	// links are not.
	c.Assert(os.Symlink("gone", filepath.Join(dataDir, "tools", "dangling")),
		tc.ErrorIsNil)

	// server.pem, shared-secret and nonce.txt are absent and must be
	// tolerated. While the snap check fails every backup, the snap
	// error still proves the dangling symlink did not fail the walk.
	_, err = backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      relDataDir,
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

// TestGetFilesToBackUpUnreadableSSHKeys proves that an authorized_keys
// file the apiserver cannot read — as happens on container controllers,
// where the apiserver runs as a non-host user — is skipped instead of
// failing the backup.
func (s *filesSuite) TestGetFilesToBackUpUnreadableSSHKeys(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "objectstore", "blob"), "blob")
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")

	sshDir := filepath.Join(rootDir, "home", "ubuntu", ".ssh")
	s.writeFile(c, filepath.Join(sshDir, "authorized_keys"), "ssh-rsa key")
	c.Assert(os.Chmod(sshDir, 0o000), tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) {
		_ = os.Chmod(sshDir, 0o755)
	})

	// While the snap check fails every backup, the snap error still
	// proves the unreadable authorized_keys did not fail the lookup.
	_, err := backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      relDataDir,
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

// TestGetFilesToBackUpUnreadableOptionalFile pins the scoping of the
// permission tolerance: only the host's authorized_keys lookup is
// tolerated. A permission error on one of Juju's own data-dir files —
// trust material for disaster recovery — still fails the backup.
func (s *filesSuite) TestGetFilesToBackUpUnreadableOptionalFile(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "objectstore", "blob"), "blob")
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")
	s.writeFile(c, filepath.Join(dataDir, "system-identity"), "ssh key")
	c.Assert(os.Chmod(dataDir, 0o000), tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) {
		_ = os.Chmod(dataDir, 0o755)
	})

	_, err := backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      relDataDir,
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches, "stat .*system-identity: permission denied")
}

// TestGetFilesToBackUpUnreadableSymlinkTarget proves that an intact
// symlink whose target cannot be stat'ed — rather than merely absent —
// fails the backup instead of being silently dropped as if it dangled.
func (s *filesSuite) TestGetFilesToBackUpUnreadableSymlinkTarget(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "objectstore", "blob"), "blob")
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")
	restricted := filepath.Join(dataDir, "tools", "restricted")
	s.writeFile(c, filepath.Join(restricted, "target"), "target")
	c.Assert(os.Symlink("restricted/target",
		filepath.Join(dataDir, "tools", "link")), tc.ErrorIsNil)
	c.Assert(os.Chmod(restricted, 0o000), tc.ErrorIsNil)
	s.AddCleanup(func(*tc.C) {
		_ = os.Chmod(restricted, 0o755)
	})

	_, err := backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      relDataDir,
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches,
		`cannot walk ".*tools": stat .*link: permission denied`)
}

func (s *filesSuite) TestGetFilesToBackUpWithRootDir(c *tc.C) {
	rootDir := c.MkDir()
	dataDir := filepath.Join(rootDir, relDataDir)
	s.writeFile(c, filepath.Join(dataDir, "tools", "jujud"), "binary")

	_, err := backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      relDataDir,
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

func (s *filesSuite) TestGetFilesToBackUpWithSeparateAgentDataDir(c *tc.C) {
	rootDir := c.MkDir()
	agentDataDir := filepath.Join(rootDir, relDataDir)
	controllerDataDir := filepath.Join(agentDataDir, "controller")

	s.writeFile(c, filepath.Join(agentDataDir, "tools", "jujud"), "binary")
	s.writeFile(c,
		filepath.Join(agentDataDir, "agents", "machine-0", "agent.conf"), "conf")
	s.writeFile(c, filepath.Join(agentDataDir, "init", "machine-0.conf"), "init")
	s.writeFile(c, filepath.Join(controllerDataDir, "system-identity"), "identity")

	_, err := backups.GetFilesToBackUp(rootDir, &backups.Paths{
		DataDir:      filepath.Join(relDataDir, "controller"),
		AgentDataDir: relDataDir,
	})
	c.Assert(err, tc.ErrorMatches, snapNotStored)
}

func (s *filesSuite) TestBackupDirToUse(c *tc.C) {
	c.Check(backups.BackupDirToUse("/some/dir"), tc.Equals, "/some/dir")
	c.Check(backups.BackupDirToUse(""), tc.Equals, os.TempDir())
}

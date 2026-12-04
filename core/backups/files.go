// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package backups

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/juju/juju/internal/errors"
)

const (
	agentsDir      = "agents"
	agentsConfs    = "machine-*"
	toolsDir       = "tools"
	initDir        = "init"
	objectstoreDir = "objectstore"

	sshIdentFile = "system-identity"
	serverPEM    = "server.pem"
	dbSecret     = "shared-secret"
	nonceFile    = "nonce.txt"
	authKeysFile = "authorized_keys"
)

// SSHDir is the host directory holding the ubuntu user's SSH files. It
// is a variable so tests can redirect the lookup into their own tree:
// on hosts where the directory exists but is not readable by the test
// user, the fatal stat failure would make results depend on the test
// runner.
var SSHDir = "/home/ubuntu/.ssh"

// BackupDirToUse returns the desired backup staging dir.
func BackupDirToUse(configuredDir string) string {
	if configuredDir != "" {
		return configuredDir
	}
	return os.TempDir()
}

// errSnapNotStored reports that the controller does not store the jujud
// snap, so a backup archive cannot embed it: recovery could not
// bootstrap the replacement controller from an archive without the
// snap.
//
// TODO(recovery): store the snap as a controller resource, include it
// in the backup archive, and remove this check.
var errSnapNotStored = errors.New(
	"the jujud snap is not stored in the controller: the backup cannot " +
		"include it, so recovery cannot bootstrap the replacement controller",
)

// GetFilesToBackUp returns the paths that should be included in the
// backup archive. It is a variable so tests can replace the filesystem
// walk with a deterministic list, mirroring [SSHDir].
//
// While the controller does not store its own jujud snap, the walk
// completes but every call fails with errSnapNotStored: an archive
// without the snap could never be recovered.
var GetFilesToBackUp = func(rootDir string, paths *Paths) ([]string, error) {
	agentDataDir := paths.AgentDataDir
	if agentDataDir == "" {
		// Controllers that use the original combined layout keep agent files
		// alongside controller-private data.
		agentDataDir = paths.DataDir
	}

	glob := filepath.Join(rootDir, agentDataDir, agentsDir, agentsConfs)
	agentConfs, err := filepath.Glob(glob)
	if err != nil {
		return nil, errors.Errorf("failed to fetch agent config files: %w", err)
	}

	glob = filepath.Join(rootDir, agentDataDir, initDir, "*")
	serviceConfs, err := filepath.Glob(glob)
	if err != nil {
		return nil, errors.Errorf("failed to fetch service config files: %w", err)
	}

	// The tools directory must be there; a failure to walk it is fatal.
	backupFiles := []string{
		filepath.Join(rootDir, agentDataDir, toolsDir),
	}

	backupFiles = append(backupFiles, agentConfs...)
	backupFiles = append(backupFiles, serviceConfs...)

	// The following files might not exist; skip the missing ones. The
	// SSH authorized keys of the host user are provenance only, and may
	// additionally be present but unreadable in container environments
	// where the apiserver runs as a non-host user: that is not a backup
	// failure. Permission errors on the other optional files — Juju's
	// own data-dir files — still fail the backup.
	sshAuthKeysPath := filepath.Join(rootDir, SSHDir, authKeysFile)
	optional := []string{
		filepath.Join(rootDir, paths.DataDir, sshIdentFile),
		filepath.Join(rootDir, paths.DataDir, serverPEM),
		filepath.Join(rootDir, paths.DataDir, dbSecret),
		filepath.Join(rootDir, paths.DataDir, nonceFile),
		sshAuthKeysPath,
	}
	for _, file := range optional {
		if _, err := os.Stat(file); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if errors.Is(err, os.ErrPermission) && file == sshAuthKeysPath {
				continue
			}
			return nil, errors.Capture(err)
		}
		backupFiles = append(backupFiles, file)
	}

	// The object store directory is intentionally not collected here:
	// object contents reach the archive through the object entries
	// derived from the database dumps, which works for both the file
	// and S3 backends, so a backup does not depend on a local cache of
	// S3 objects.
	var finalBackupFiles []string
	for _, file := range backupFiles {
		err := filepath.Walk(file,
			func(path string, info fs.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if info.IsDir() {
					return nil
				}
				if info.Mode().IsRegular() {
					finalBackupFiles = append(finalBackupFiles, path)
				} else if info.Mode()&os.ModeSymlink != 0 {
					// A dangling symlink cannot be archived: tar'ing a
					// symlink opens its target, which fails for a
					// broken link. Hook-tool symlinks dangle when a
					// unit's tools directory is wiped and recreated;
					// a disaster-recovery snapshot must not fail on
					// them: controller tools may be restored, but
					// hook-tool links are not. Only a missing target is
					// skipped: any
					// other stat failure — an unreadable target, a
					// link loop — still fails the backup rather than
					// silently dropping an intact symlink.
					if _, err := os.Stat(path); err != nil {
						if errors.Is(err, os.ErrNotExist) {
							return nil
						}
						return err
					}
					finalBackupFiles = append(finalBackupFiles, path)
				}
				return nil
			})
		if err != nil {
			return nil, errors.Errorf("cannot walk %q: %w", file, err)
		}
	}
	// The backup archive must embed the jujud snap so recovery can
	// install it on the replacement controller. The controller does
	// not store its own snap yet, so fail the backup here rather than
	// produce an archive that could never be recovered.
	return nil, errSnapNotStored
}

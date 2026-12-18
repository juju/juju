// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/juju/errors"
	"github.com/juju/gnuflag"
	"gopkg.in/yaml.v2"

	"github.com/juju/juju/agent"
	jujucmd "github.com/juju/juju/cmd"
	"github.com/juju/juju/cmd/cmd"
	runtimeconf "github.com/juju/juju/internal/controllerruntimeconfig"
	internalrecovery "github.com/juju/juju/internal/recovery"
)

// Staged-input modes for the init command. The mode selects which staged
// file bundle the command accepts; it never changes how runtime.conf is
// resolved, validated, or written.
const (
	// initModeBootstrap is the default cloud-init bootstrap hand-off: a
	// staged runtime.conf plus mandatory bootstrap-params, and optional
	// recovery inputs.
	initModeBootstrap = "bootstrap"

	// initModeControllerJoin is the machine scale-out hand-off used by the
	// machine controller charm: only a staged runtime.conf is accepted.
	// It neither starts a service nor bootstraps state; the charm owns
	// every later join step.
	initModeControllerJoin = "controller-join"
)

// initCommand delivers snap-private files into the controller snap's
// $SNAP_DATA and $SNAP_COMMON directories. When the controller runs under
// strict confinement, cloud-init must not write directly into the snap
// directory tree. Instead, cloud-init stages runtime.conf, bootstrap-params,
// and optional recovery inputs in a temporary directory, then invokes this
// command via "snap run jujud.init <staged-dir>". The command runs inside the
// snap's context, so $SNAP_DATA and $SNAP_COMMON are resolved by snapd to the
// correct revision-specific directories.
//
// For runtime.conf the command parses the staged file, resolves the four
// documented snap-path tokens (@SNAP_DATA@ and @SNAP_COMMON@) using the
// process's SNAP_DATA and SNAP_COMMON environment values, validates the
// result, and atomically writes the final file with 0600 permissions. For
// bootstrap-params the file is copied byte-for-byte with 0600 permissions.
// Recovery allocations additionally copy the archive and populated recovery
// parameters into $SNAP_COMMON for recover-state to consume.
//
// The --mode flag selects the staged-input bundle without changing the
// runtime.conf contract:
//
//   - bootstrap (the default) requires bootstrap-params and retains the
//     full cloud-init bootstrap and recovery hand-off described above;
//   - controller-join accepts only a staged runtime.conf. Staged
//     bootstrap-params or recovery parameters are rejected so a joining
//     controller cannot be used to distribute bootstrap-only state. The
//     machine controller charm owns every later join step.
type initCommand struct {
	cmd.CommandBase
	mode      string
	stagedDir string
}

// NewInitCommand returns a new initCommand.
func NewInitCommand() *initCommand {
	return &initCommand{}
}

func (c *initCommand) Info() *cmd.Info {
	return jujucmd.Info(&cmd.Info{
		Name:    "init",
		Purpose: "initialize snap-private files from staged input",
	})
}

// SetFlags adds the flags for this command to the passed gnuflag.FlagSet.
func (c *initCommand) SetFlags(f *gnuflag.FlagSet) {
	f.StringVar(&c.mode, "mode", initModeBootstrap,
		`staged-input mode: "bootstrap" or "controller-join"`)
}

func (c *initCommand) Init(args []string) error {
	// A directly constructed command has no flag-parsed default; an empty
	// mode means the bootstrap compatibility default.
	if c.mode == "" {
		c.mode = initModeBootstrap
	}
	if c.mode != initModeBootstrap && c.mode != initModeControllerJoin {
		return errors.Errorf("invalid init mode %q: expected %q or %q",
			c.mode, initModeBootstrap, initModeControllerJoin)
	}
	if len(args) != 1 {
		return errors.New("expected exactly one argument: <staged-dir>")
	}
	c.stagedDir = args[0]
	info, err := os.Stat(c.stagedDir)
	if err != nil {
		return errors.Annotatef(err, "cannot access staged directory %q", c.stagedDir)
	}
	if !info.IsDir() {
		return errors.Errorf("%q is not a directory", c.stagedDir)
	}
	return nil
}

var osGetenv = os.Getenv

func (c *initCommand) Run(ctx *cmd.Context) error {
	snapData := osGetenv("SNAP_DATA")
	if snapData == "" {
		return errors.New("SNAP_DATA is not set")
	}

	snapCommon := osGetenv("SNAP_COMMON")
	if snapCommon == "" {
		return errors.New("SNAP_COMMON is not set")
	}

	runtimeSrc := filepath.Join(c.stagedDir, runtimeconf.Filename)
	runtimeData, err := os.ReadFile(runtimeSrc)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.Errorf("staged file %q does not exist", runtimeSrc)
		}
		return errors.Annotatef(err, "reading staged runtime.conf %q", runtimeSrc)
	}
	resolvedCfg, err := func() (runtimeconf.ControllerRuntimeConfig, error) {
		var staged runtimeconf.StagedControllerRuntimeConfig
		if err := yaml.Unmarshal(runtimeData, &staged); err != nil {
			return runtimeconf.ControllerRuntimeConfig{}, errors.Annotate(err, "parsing staged runtime.conf")
		}
		return runtimeconf.ResolveStagedControllerRuntimeConfig(staged, snapData, snapCommon)
	}()
	if err != nil {
		return errors.Annotate(err, "resolving staged runtime.conf")
	}
	runtimeDst := filepath.Join(snapData, runtimeconf.Filename)
	if err := runtimeconf.WriteControllerRuntimeConfig(runtimeDst, resolvedCfg); err != nil {
		return errors.Annotate(err, "writing resolved runtime.conf")
	}
	_, _ = fmt.Fprintf(ctx.Stdout, "Wrote %s\n", runtimeDst)

	// Apply any deferred snap-config logging-override that was set via
	// the configure hook before jujud.init staged the base runtime.conf.
	deferred, err := runtimeconf.ReadDeferredLoggingOverride(snapCommon)
	if err != nil {
		return errors.Annotate(err, "reading deferred logging-override")
	}
	if deferred != "" {
		overlay := runtimeconf.SnapConfigOverlay{LoggingOverride: deferred}
		if err := runtimeconf.ApplySnapConfigOverlay(runtimeDst, overlay); err != nil {
			return errors.Annotate(err, "applying deferred logging-override to runtime.conf")
		}
		_, _ = fmt.Fprintf(ctx.Stdout, "Applied deferred logging-override: %s\n", deferred)
	}

	if c.mode == initModeControllerJoin {
		// The controller-join hand-off carries only the staged runtime
		// config: a joining controller must not be a vehicle for
		// distributing bootstrap or recovery state. Every later join
		// step is owned by the machine controller charm.
		return c.rejectBootstrapCompanions()
	}

	// Copy bootstrap-params from staged dir to $SNAP_COMMON byte-for-byte.
	// bootstrap-params is always present during the initial bootstrap
	// cycle that triggers this init command. It is not re-staged after
	// bootstrap completes, so the init command is not designed for
	// re-execution outside the cloud-init delivery flow.

	bootstrapSrc := filepath.Join(c.stagedDir, runtimeconf.FileNameBootstrapParams)
	bootstrapDst := filepath.Join(snapCommon, runtimeconf.FileNameBootstrapParams)
	if err := copyStagedFile(bootstrapSrc, bootstrapDst, 0o600, 0o755); err != nil {
		return errors.Annotate(err, "copying bootstrap-params")
	}
	_, _ = fmt.Fprintf(ctx.Stdout, "Wrote %s\n", bootstrapDst)

	// Copy the recovery archive when the staged dir carries one. This is the
	// cloud-init-to-snap handoff: it is distinct from recover-state staging
	// database dumps for replay, and it must complete before the recovery
	// parameters make the allocation visible to recover-state.
	archiveSrc := filepath.Join(c.stagedDir, internalrecovery.ArchiveFile)
	archiveDst := filepath.Join(snapCommon, internalrecovery.ArchiveFile)
	_, statErr := os.Stat(archiveSrc)
	if statErr == nil {
		if err := copyStagedFile(archiveSrc, archiveDst, 0o600, 0o755); err != nil {
			return errors.Annotate(err, "copying recovery archive")
		}
		_, _ = fmt.Fprintf(ctx.Stdout, "Wrote %s\n", archiveDst)
	} else if !os.IsNotExist(statErr) {
		return errors.Annotatef(statErr, "accessing staged recovery archive")
	}

	// Stage recovery parameters when the staged dir carries them. Recovery
	// allocations carry populated recovery/params alongside the bootstrap
	// params; fresh bootstraps do not, and its absence is normal. While the
	// marker exists the controller application refuses to start its dependency
	// engine.
	recoverySrc := filepath.Join(c.stagedDir, agent.RecoveryParamsFile)
	recoveryDst := filepath.Join(snapCommon, agent.RecoveryParamsFile)
	_, statErr = os.Stat(recoverySrc)
	if statErr == nil {
		if err := copyStagedFile(recoverySrc, recoveryDst, 0o600, 0o755); err != nil {
			return errors.Annotate(err, "copying recovery params")
		}
		_, _ = fmt.Fprintf(ctx.Stdout, "Wrote %s\n", recoveryDst)
	} else if !os.IsNotExist(statErr) {
		return errors.Annotatef(statErr, "accessing staged recovery params")
	}

	return nil
}

// rejectBootstrapCompanions fails when the staged directory carries the
// bootstrap-params or recovery-params input that only the bootstrap
// hand-off may deliver. The staged files are never read or copied; the
// error names the staged path and mode only.
func (c *initCommand) rejectBootstrapCompanions() error {
	for _, name := range []string{runtimeconf.FileNameBootstrapParams, agent.RecoveryParamsFile} {
		staged := filepath.Join(c.stagedDir, name)
		if _, err := os.Stat(staged); err == nil {
			return errors.Errorf(
				"staged input %q is bootstrap or recovery state and is not accepted in %q mode",
				staged, c.mode)
		} else if !os.IsNotExist(err) {
			return errors.Annotatef(err, "checking staged input %q", staged)
		}
	}
	return nil
}

func copyStagedFile(src, dst string, fileMode, dirMode os.FileMode) error {
	source, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.Errorf("staged file %q does not exist", src)
		}
		return errors.Annotatef(err, "opening staged file %q", src)
	}
	defer source.Close()

	info, err := source.Stat()
	if err != nil {
		return errors.Annotatef(err, "stating staged file %q", src)
	}
	if !info.Mode().IsRegular() {
		return errors.Errorf("staged file %q is not a regular file", src)
	}

	parentDir := filepath.Dir(dst)
	if err := os.MkdirAll(parentDir, dirMode); err != nil {
		return errors.Annotatef(err, "creating directory %q", parentDir)
	}

	tmp, err := os.CreateTemp(parentDir, ".staged-*")
	if err != nil {
		return errors.Annotatef(err, "creating temporary staged file for %q", dst)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(fileMode); err != nil {
		return errors.Annotatef(err, "setting permissions on staged file %q", dst)
	}
	if _, err := io.Copy(tmp, source); err != nil {
		return errors.Annotatef(err, "copying staged file to %q", dst)
	}
	if err := tmp.Sync(); err != nil {
		return errors.Annotatef(err, "syncing staged file %q", dst)
	}
	if err := tmp.Close(); err != nil {
		return errors.Annotatef(err, "closing staged file %q", dst)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return errors.Annotatef(err, "publishing staged file %q", dst)
	}
	cleanup = false

	dir, err := os.Open(parentDir)
	if err != nil {
		return errors.Annotatef(err, "opening directory %q", parentDir)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return errors.Annotatef(err, "syncing directory %q", parentDir)
	}
	return nil
}

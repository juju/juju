// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/juju/gnuflag"
	"github.com/juju/tc"
	"gopkg.in/yaml.v2"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
)

func newTestContext() *cmd.Context {
	return &cmd.Context{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}
}

type InitCommandSuite struct {
	testhelpers.IsolationSuite
}

func TestInitCommandSuite(t *testing.T) {
	tc.Run(t, &InitCommandSuite{})
}

// validStagedRuntimeConf returns a tokenized staged runtime configuration that
// will resolve and validate successfully when processed by the init command.
// snapData and snapCommon are the expected final snap paths.
func validStagedRuntimeConf(c *tc.C) []byte {
	cfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         "0",
		ControllerUUID:       "deadbeef-0bad-400d-8000-4b1d0d06f00d",
		ControllerModelUUID:  "feedface-dead-beef-cafe-c0ffee000000",
		DataDir:              "/placeholder", // will be replaced with token
		LogDir:               "/placeholder", // will be replaced with token
		APIPort:              17070,
		AgentPassword:        "agent-password",
		CACert:               "ca-cert-pem",
		CAPrivateKey:         "ca-private-key-pem",
		ControllerCert:       "controller-cert-pem",
		ControllerPrivateKey: "controller-private-key-pem",
		APIAddresses:         []string{"10.0.0.1:17070"},
	}
	data, err := yaml.Marshal(controllerruntimeconfig.RenderStagedControllerRuntimeConfig(cfg))
	c.Assert(err, tc.ErrorIsNil)
	return data
}

// initTestEnv holds the staged and snap directories for one init command
// run. initTestEnv patches the snap environment so the command resolves
// tokens against the test directories.
type initTestEnv struct {
	stagedDir  string
	snapData   string
	snapCommon string
}

func (s *InitCommandSuite) initTestEnv(c *tc.C) initTestEnv {
	env := initTestEnv{
		stagedDir:  c.MkDir(),
		snapData:   c.MkDir(),
		snapCommon: c.MkDir(),
	}
	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return env.snapData
		case "SNAP_COMMON":
			return env.snapCommon
		}
		return ""
	})
	return env
}

// parseInitFlags returns an init command whose flags have been parsed
// from args, mirroring the command-line contract used by cloud-init and
// the machine controller charm.
func parseInitFlags(c *tc.C, args ...string) *initCommand {
	ic := NewInitCommand()
	f := gnuflag.NewFlagSet("init", gnuflag.ContinueOnError)
	ic.SetFlags(f)
	c.Assert(f.Parse(false, args), tc.ErrorIsNil)
	return ic
}

// stagedRuntimeConfWithTokenInCACert returns staged runtime.conf content
// with a snap-path token deliberately placed in the ca-cert credential
// field, which the bounded token contract must reject.
func stagedRuntimeConfWithTokenInCACert() []byte {
	return []byte(`
controller-id: "0"
controller-uuid: deadbeef-0bad-400d-8000-4b1d0d06f00d
controller-model-uuid: feedface-dead-beef-cafe-c0ffee000000
data-dir: "@SNAP_DATA@"
log-dir: "@SNAP_COMMON@/logs"
socket-dir: "@SNAP_COMMON@/sockets"
shared-agent-dir: "@SNAP_COMMON@"
api-port: 17070
agent-password: agent-password
ca-cert: "ca-cert-pem with @SNAP_DATA@ embedded"
ca-private-key: ca-private-key-pem
controller-cert: controller-cert-pem
controller-private-key: controller-private-key-pem
api-addresses:
  - 10.0.0.1:17070`)
}

func (s *InitCommandSuite) TestInfo(c *tc.C) {
	ic := &initCommand{}
	info := ic.Info()
	c.Check(info.Name, tc.Equals, "init")
	c.Check(info.Purpose, tc.Not(tc.Equals), "")
}

func (s *InitCommandSuite) TestMissingStagedDir(c *tc.C) {
	ic := &initCommand{}
	err := ic.Init(nil)
	c.Check(err, tc.ErrorMatches, "expected exactly one argument.*")
}

func (s *InitCommandSuite) TestStagedDirNotExist(c *tc.C) {
	ic := &initCommand{}
	err := ic.Init([]string{"/nonexistent/path"})
	c.Check(err, tc.ErrorMatches, ".*no such file or directory.*")
}

func (s *InitCommandSuite) TestRunWithoutSNAP_DATA(c *tc.C) {
	s.PatchValue(&osGetenv, func(key string) string { return "" })
	ic := &initCommand{}
	err := ic.Init([]string{c.MkDir()})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Check(err, tc.ErrorMatches, "SNAP_DATA is not set")
}

func (s *InitCommandSuite) TestRunWithoutSNAP_COMMON(c *tc.C) {
	s.PatchValue(&osGetenv, func(key string) string {
		if key == "SNAP_DATA" {
			return "/snap/data"
		}
		return ""
	})
	ic := &initCommand{}
	err := ic.Init([]string{c.MkDir()})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Check(err, tc.ErrorMatches, "SNAP_COMMON is not set")
}

func (s *InitCommandSuite) TestMissingRuntimeConf(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	err := ic.Init([]string{stagedDir})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Check(err, tc.ErrorMatches, `.*runtime.conf.*does not exist.*`)
}

func (s *InitCommandSuite) TestMissingBootstrapParams(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	// Create a valid staged runtime.conf with tokens so it resolves
	// successfully; do not create bootstrap-params.
	stagedContent := validStagedRuntimeConf(c)
	err := os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.Filename), stagedContent, 0o644)
	c.Assert(err, tc.ErrorIsNil)

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	err = ic.Init([]string{stagedDir})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Check(err, tc.ErrorMatches, `.*bootstrap-params.*does not exist.*`)
}

// TestModeFlagParsing verifies the --mode flag contract: an omitted flag
// defaults to bootstrap, and both allowed values parse in either flag
// spelling.
func (s *InitCommandSuite) TestModeFlagParsing(c *tc.C) {
	for _, test := range []struct {
		args []string
		want string
	}{
		{args: nil, want: initModeBootstrap},
		{args: []string{"--mode=bootstrap"}, want: initModeBootstrap},
		{args: []string{"--mode", "bootstrap"}, want: initModeBootstrap},
		{args: []string{"--mode=controller-join"}, want: initModeControllerJoin},
		{args: []string{"--mode", "controller-join"}, want: initModeControllerJoin},
	} {
		c.Logf("testing %q", test.args)
		ic := parseInitFlags(c, test.args...)
		c.Check(ic.mode, tc.Equals, test.want)
	}
}

// TestUnknownModeRejected verifies that an unknown mode fails in Init
// before any staged directory is accepted or inspected.
func (s *InitCommandSuite) TestUnknownModeRejected(c *tc.C) {
	// A directly constructed command rejects an unknown mode before the
	// positional contract is even evaluated.
	ic := &initCommand{mode: "upgrade"}
	err := ic.Init(nil)
	c.Check(err, tc.ErrorMatches,
		`invalid init mode "upgrade": expected "bootstrap" or "controller-join"`)

	// A flag-parsed unknown mode is rejected the same way, before the
	// staged directory is accessed.
	ic = parseInitFlags(c, "--mode=no-such-mode")
	err = ic.Init([]string{c.MkDir()})
	c.Check(err, tc.ErrorMatches,
		`invalid init mode "no-such-mode": expected "bootstrap" or "controller-join"`)
}

// TestModeFlagDefaultRequiresBootstrapParams verifies that a flag-parsed
// command with no --mode value follows bootstrap mode, so the missing
// bootstrap-params still fails the run.
func (s *InitCommandSuite) TestModeFlagDefaultRequiresBootstrapParams(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)

	ic := parseInitFlags(c)
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	err := ic.Run(newTestContext())
	c.Check(err, tc.ErrorMatches, `.*bootstrap-params.*does not exist.*`)
}

// TestExplicitBootstrapModeFlag verifies that an explicit --mode=bootstrap
// run retains the current bootstrap contract.
func (s *InitCommandSuite) TestExplicitBootstrapModeFlag(c *tc.C) {
	env := s.initTestEnv(c)
	bootstrapContent := `{"controller-config":{}}`
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.FileNameBootstrapParams),
		[]byte(bootstrapContent), 0o644,
	), tc.ErrorIsNil)

	ic := parseInitFlags(c, "--mode=bootstrap")
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	c.Assert(ic.Run(newTestContext()), tc.ErrorIsNil)

	// The final runtime config is resolved and the params file is
	// byte-identical, exactly as in the default-mode success path.
	runtimeDst := filepath.Join(env.snapData, controllerruntimeconfig.Filename)
	resolved, err := controllerruntimeconfig.ReadControllerRuntimeConfig(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resolved.DataDir, tc.Equals, env.snapData)

	data, err := os.ReadFile(filepath.Join(env.snapCommon, controllerruntimeconfig.FileNameBootstrapParams))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Equals, bootstrapContent)
}

func (s *InitCommandSuite) TestSuccessfulInit(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	stagedContent := validStagedRuntimeConf(c)
	bootstrapContent := `{"controller-config":{}}`

	err := os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.Filename), stagedContent, 0o644)
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.FileNameBootstrapParams), []byte(bootstrapContent), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	err = ic.Init([]string{stagedDir})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Assert(err, tc.ErrorIsNil)

	// Verify $SNAP_DATA exists with expected permissions. The snap install
	// hook creates this directory; a regression in that hook that drops the
	// directory would cause init to fail at runtime.
	snapDataInfo, err := os.Stat(snapData)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(snapDataInfo.IsDir(), tc.IsTrue)
	c.Check(snapDataInfo.Mode().Perm()&0o755, tc.Equals, os.FileMode(0o755))

	// Verify runtime.conf was written to $SNAP_DATA with resolved snap paths.
	runtimeDst := filepath.Join(snapData, controllerruntimeconfig.Filename)
	data, err := os.ReadFile(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	runtimeStr := string(data)

	// The token values must have been replaced by the actual snap paths.
	c.Check(runtimeStr, tc.Not(tc.Contains), controllerruntimeconfig.TokenSnapData)
	c.Check(runtimeStr, tc.Not(tc.Contains), controllerruntimeconfig.TokenSnapCommon)
	c.Check(runtimeStr, tc.Contains, "data-dir: "+snapData)
	c.Check(runtimeStr, tc.Contains, "log-dir: "+snapCommon+"/logs")

	// Verify runtime.conf file permissions.
	info, err := os.Stat(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))

	// Verify bootstrap-params was written to $SNAP_COMMON byte-for-byte.
	bootstrapDst := filepath.Join(snapCommon, controllerruntimeconfig.FileNameBootstrapParams)
	data, err = os.ReadFile(bootstrapDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Equals, bootstrapContent)

	// Verify bootstrap-params file permissions.
	info, err = os.Stat(bootstrapDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))
}

func (s *InitCommandSuite) TestSuccessfulInitCopiesRecoveryArchive(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	c.Assert(os.WriteFile(
		filepath.Join(stagedDir, controllerruntimeconfig.Filename), validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)
	c.Assert(os.WriteFile(
		filepath.Join(stagedDir, controllerruntimeconfig.FileNameBootstrapParams), []byte(`{}`), 0o644,
	), tc.ErrorIsNil)
	archive := bytes.Repeat([]byte("recovery archive"), 8*1024)
	archiveSrc := filepath.Join(stagedDir, internalrecovery.ArchiveFile)
	c.Assert(os.MkdirAll(filepath.Dir(archiveSrc), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(archiveSrc, archive, 0o600), tc.ErrorIsNil)

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	c.Assert(ic.Init([]string{stagedDir}), tc.ErrorIsNil)
	c.Assert(ic.Run(newTestContext()), tc.ErrorIsNil)

	archiveDst := filepath.Join(snapCommon, internalrecovery.ArchiveFile)
	got, err := os.ReadFile(archiveDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, archive)
	info, err := os.Stat(archiveDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))
}

// TestTokenResolutionFourPaths verifies that the four documented snap-path
// tokens are resolved in the final runtime.conf and that no credential or
// non-path field is modified.
func (s *InitCommandSuite) TestTokenResolutionFourPaths(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	bootstrapContent := `{"controller-config":{}}`
	stagedContent := validStagedRuntimeConf(c)
	err := os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.Filename), stagedContent, 0o644)
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.FileNameBootstrapParams), []byte(bootstrapContent), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	err = ic.Init([]string{stagedDir})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Assert(err, tc.ErrorIsNil)

	runtimeDst := filepath.Join(snapData, controllerruntimeconfig.Filename)
	resolved, err := controllerruntimeconfig.ReadControllerRuntimeConfig(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)

	// Verify the four snap-path fields are resolved.
	c.Check(resolved.DataDir, tc.Equals, snapData)
	c.Check(resolved.LogDir, tc.Equals, snapCommon+"/logs")
	c.Check(resolved.SocketDir, tc.Equals, snapCommon+"/sockets")
	c.Check(resolved.SharedAgentDir, tc.Equals, snapCommon)

	// Verify credential fields are byte-for-byte unchanged.
	c.Check(resolved.CACert, tc.Equals, "ca-cert-pem")
	c.Check(resolved.CAPrivateKey, tc.Equals, "ca-private-key-pem")
	c.Check(resolved.ControllerCert, tc.Equals, "controller-cert-pem")
	c.Check(resolved.ControllerPrivateKey, tc.Equals, "controller-private-key-pem")
	c.Check(resolved.AgentPassword, tc.Equals, "agent-password")
}

// TestTokenInCredentialFieldRejected verifies that the bounded token contract
// rejects any token that appears in a non-path (credential) field.
func (s *InitCommandSuite) TestTokenInCredentialFieldRejected(c *tc.C) {
	stagedDir := c.MkDir()
	snapData := c.MkDir()
	snapCommon := c.MkDir()

	err := os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.Filename), stagedRuntimeConfWithTokenInCACert(), 0o644)
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(filepath.Join(stagedDir, controllerruntimeconfig.FileNameBootstrapParams), []byte(`{}`), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	s.PatchValue(&osGetenv, func(key string) string {
		switch key {
		case "SNAP_DATA":
			return snapData
		case "SNAP_COMMON":
			return snapCommon
		}
		return ""
	})

	ic := &initCommand{}
	err = ic.Init([]string{stagedDir})
	c.Assert(err, tc.ErrorIsNil)
	ctx := newTestContext()
	err = ic.Run(ctx)
	c.Check(err, tc.ErrorMatches, `.*token found in non-path field.*`)
}

// TestCredentialLikeStringPreserved verifies that a credential value that
// happens to contain token-like text only triggers the check if it uses the
// exact token constants; other similar strings are preserved unchanged.
func (s *InitCommandSuite) TestCredentialLikeStringPreserved(c *tc.C) {
	// This test uses ResolveStagedControllerRuntimeConfig directly to
	// ensure the bounded token contract preserves a password that contains
	// the token substring only when the field is a non-path field.
	// (A token in a credential field must fail; a non-token value that
	// looks similar must succeed.)
	cfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         "0",
		ControllerUUID:       "deadbeef-0bad-400d-8000-4b1d0d06f00d",
		ControllerModelUUID:  "feedface-dead-beef-cafe-c0ffee000000",
		DataDir:              controllerruntimeconfig.TokenSnapData,
		LogDir:               controllerruntimeconfig.TokenSnapCommon + "/logs",
		SocketDir:            controllerruntimeconfig.TokenSnapCommon + "/sockets",
		SharedAgentDir:       controllerruntimeconfig.TokenSnapCommon,
		APIPort:              17070,
		AgentPassword:        "passWd!NotAToken",
		CACert:               "ca-cert-pem",
		CAPrivateKey:         "ca-private-key-pem",
		ControllerCert:       "controller-cert-pem",
		ControllerPrivateKey: "controller-private-key-pem",
		APIAddresses:         []string{"10.0.0.1:17070"},
	}
	staged := controllerruntimeconfig.RenderStagedControllerRuntimeConfig(cfg)

	snapData := "/fake/snap/data"
	snapCommon := "/fake/snap/common"
	resolved, err := controllerruntimeconfig.ResolveStagedControllerRuntimeConfig(staged, snapData, snapCommon)
	c.Assert(err, tc.ErrorIsNil)

	// Credential field is preserved byte-for-byte.
	c.Check(resolved.AgentPassword, tc.Equals, "passWd!NotAToken")
	// Path fields are resolved.
	c.Check(resolved.DataDir, tc.Equals, snapData)
	c.Check(strings.Contains(resolved.LogDir, snapCommon), tc.IsTrue)
}

// TestControllerJoinSuccess verifies the full controller-join hand-off: a
// staged runtime.conf alone resolves to a final owner-only config with no
// bootstrap or recovery companion written.
func (s *InitCommandSuite) TestControllerJoinSuccess(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)

	ic := parseInitFlags(c, "--mode=controller-join")
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	ctx := newTestContext()
	c.Assert(ic.Run(ctx), tc.ErrorIsNil)

	runtimeDst := filepath.Join(env.snapData, controllerruntimeconfig.Filename)

	// The four snap-path fields are resolved with no token remaining.
	resolved, err := controllerruntimeconfig.ReadControllerRuntimeConfig(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resolved.DataDir, tc.Equals, env.snapData)
	c.Check(resolved.LogDir, tc.Equals, env.snapCommon+"/logs")
	c.Check(resolved.SocketDir, tc.Equals, env.snapCommon+"/sockets")
	c.Check(resolved.SharedAgentDir, tc.Equals, env.snapCommon)
	data, err := os.ReadFile(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Not(tc.Contains), controllerruntimeconfig.TokenSnapData)
	c.Check(string(data), tc.Not(tc.Contains), controllerruntimeconfig.TokenSnapCommon)

	// The final file is owner-only.
	info, err := os.Stat(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))

	// Neither bootstrap nor recovery companion is created.
	_, err = os.Stat(filepath.Join(env.snapCommon, controllerruntimeconfig.FileNameBootstrapParams))
	c.Check(os.IsNotExist(err), tc.IsTrue)
	_, err = os.Stat(filepath.Join(env.snapCommon, agent.RecoveryParamsFile))
	c.Check(os.IsNotExist(err), tc.IsTrue)

	// Output reports only the runtime.conf path; no bootstrap-params
	// completion message is emitted.
	c.Check(ctx.Stdout.(*bytes.Buffer).String(), tc.Equals, "Wrote "+runtimeDst+"\n")
}

// TestControllerJoinRejectsBootstrapParams verifies that a staged
// bootstrap-params file fails the join hand-off without creating a
// bootstrap destination.
func (s *InitCommandSuite) TestControllerJoinRejectsBootstrapParams(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.FileNameBootstrapParams),
		[]byte(`{"controller-config":{}}`), 0o644,
	), tc.ErrorIsNil)

	ic := &initCommand{mode: initModeControllerJoin}
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	err := ic.Run(newTestContext())
	c.Check(err, tc.ErrorMatches,
		`.*bootstrap-params.*is not accepted in "controller-join" mode`)

	// No bootstrap destination was created.
	_, statErr := os.Stat(filepath.Join(env.snapCommon, controllerruntimeconfig.FileNameBootstrapParams))
	c.Check(os.IsNotExist(statErr), tc.IsTrue)
}

// TestControllerJoinRejectsRecoveryParams verifies that staged recovery
// parameters fail the join hand-off without creating a recovery
// destination.
func (s *InitCommandSuite) TestControllerJoinRejectsRecoveryParams(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)
	recoverySrc := filepath.Join(env.stagedDir, agent.RecoveryParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(recoverySrc), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(recoverySrc, []byte(`{}`), 0o600), tc.ErrorIsNil)

	ic := &initCommand{mode: initModeControllerJoin}
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	err := ic.Run(newTestContext())
	c.Check(err, tc.ErrorMatches,
		`.*recovery/params.*is not accepted in "controller-join" mode`)

	// No recovery destination was created.
	_, statErr := os.Stat(filepath.Join(env.snapCommon, agent.RecoveryParamsFile))
	c.Check(os.IsNotExist(statErr), tc.IsTrue)
}

// TestControllerJoinMalformedStagedConfig verifies that join mode retains
// the bootstrap-mode staged-config validation failure.
func (s *InitCommandSuite) TestControllerJoinMalformedStagedConfig(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		[]byte("controller-id: \"0\n"), 0o644,
	), tc.ErrorIsNil)

	ic := &initCommand{mode: initModeControllerJoin}
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	err := ic.Run(newTestContext())
	c.Check(err, tc.ErrorMatches, `.*parsing staged runtime.conf.*`)

	// No final runtime config was published for the invalid input.
	_, statErr := os.Stat(filepath.Join(env.snapData, controllerruntimeconfig.Filename))
	c.Check(os.IsNotExist(statErr), tc.IsTrue)
}

// TestControllerJoinTokenInCredentialFieldRejected verifies that join
// mode retains the bounded token contract of bootstrap mode.
func (s *InitCommandSuite) TestControllerJoinTokenInCredentialFieldRejected(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		stagedRuntimeConfWithTokenInCACert(), 0o644,
	), tc.ErrorIsNil)

	ic := &initCommand{mode: initModeControllerJoin}
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	err := ic.Run(newTestContext())
	c.Check(err, tc.ErrorMatches, `.*token found in non-path field.*`)

	// No final runtime config was published for the invalid input.
	_, statErr := os.Stat(filepath.Join(env.snapData, controllerruntimeconfig.Filename))
	c.Check(os.IsNotExist(statErr), tc.IsTrue)
}

// TestControllerJoinReplay verifies that an identical join invocation
// atomically replaces the same valid final config without ever requiring
// bootstrap input.
func (s *InitCommandSuite) TestControllerJoinReplay(c *tc.C) {
	env := s.initTestEnv(c)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		validStagedRuntimeConf(c), 0o644,
	), tc.ErrorIsNil)

	runJoin := func() {
		ic := &initCommand{mode: initModeControllerJoin}
		c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
		c.Assert(ic.Run(newTestContext()), tc.ErrorIsNil)
	}

	runJoin()
	runtimeDst := filepath.Join(env.snapData, controllerruntimeconfig.Filename)
	first, err := os.ReadFile(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)

	runJoin()
	second, err := os.ReadFile(runtimeDst)
	c.Assert(err, tc.ErrorIsNil)

	// The replay published identical valid content with no bootstrap
	// input in either invocation.
	c.Check(string(second), tc.Equals, string(first))
	_, err = os.Stat(filepath.Join(env.snapCommon, controllerruntimeconfig.FileNameBootstrapParams))
	c.Check(os.IsNotExist(err), tc.IsTrue)
}

// TestControllerJoinOutputOmitsCredentials verifies that sentinel
// credential and key values never appear in command output.
func (s *InitCommandSuite) TestControllerJoinOutputOmitsCredentials(c *tc.C) {
	env := s.initTestEnv(c)
	cfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         "1",
		ControllerUUID:       "deadbeef-0bad-400d-8000-4b1d0d06f00d",
		ControllerModelUUID:  "feedface-dead-beef-cafe-c0ffee000000",
		DataDir:              controllerruntimeconfig.TokenSnapData,
		LogDir:               controllerruntimeconfig.TokenSnapCommon + "/logs",
		SocketDir:            controllerruntimeconfig.TokenSnapCommon + "/sockets",
		SharedAgentDir:       controllerruntimeconfig.TokenSnapCommon,
		APIPort:              17070,
		AgentPassword:        "sentinel-join-agent-password",
		CACert:               "sentinel-ca-cert",
		CAPrivateKey:         "sentinel-ca-private-key",
		ControllerCert:       "sentinel-controller-cert",
		ControllerPrivateKey: "sentinel-controller-private-key",
	}
	data, err := yaml.Marshal(controllerruntimeconfig.RenderStagedControllerRuntimeConfig(cfg))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.WriteFile(
		filepath.Join(env.stagedDir, controllerruntimeconfig.Filename),
		data, 0o644,
	), tc.ErrorIsNil)

	ic := &initCommand{mode: initModeControllerJoin}
	c.Assert(ic.Init([]string{env.stagedDir}), tc.ErrorIsNil)
	ctx := newTestContext()
	c.Assert(ic.Run(ctx), tc.ErrorIsNil)

	out := ctx.Stdout.(*bytes.Buffer).String()
	errOut := ctx.Stderr.(*bytes.Buffer).String()
	for _, sentinel := range []string{
		"sentinel-join-agent-password",
		"sentinel-ca-cert",
		"sentinel-ca-private-key",
		"sentinel-controller-cert",
		"sentinel-controller-private-key",
	} {
		c.Check(out, tc.Not(tc.Contains), sentinel)
		c.Check(errOut, tc.Not(tc.Contains), sentinel)
	}
}

func (s *InitCommandSuite) TestInitWithExtraArgs(c *tc.C) {
	ic := &initCommand{}
	err := ic.Init([]string{"extra", "more"})
	c.Check(err, tc.ErrorMatches, "expected exactly one argument.*")
}

func (s *InitCommandSuite) TestCopyStagedFileSrcNotExist(c *tc.C) {
	err := copyStagedFile("/nonexistent/src", "/tmp/dst", 0o600, 0o700)
	c.Check(err, tc.ErrorMatches, `staged file.*does not exist`)
}

func (s *InitCommandSuite) TestCopyStagedFileCreatesParentDirs(c *tc.C) {
	srcDir := c.MkDir()
	src := filepath.Join(srcDir, "src.txt")
	err := os.WriteFile(src, []byte("hello"), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	dstDir := c.MkDir()
	dst := filepath.Join(dstDir, "new", "sub", "dst.txt")

	err = copyStagedFile(src, dst, 0o600, 0o750)
	c.Assert(err, tc.ErrorIsNil)

	// Verify file was created.
	data, err := os.ReadFile(dst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Equals, "hello")

	// Verify file mode.
	info, err := os.Stat(dst)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))

	// Verify parent directory mode.
	parentInfo, err := os.Stat(filepath.Join(dstDir, "new", "sub"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(parentInfo.Mode().Perm(), tc.Equals, os.FileMode(0o750))
}

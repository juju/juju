// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/names/v6"
	"github.com/juju/tc"
	"golang.org/x/crypto/nacl/secretbox"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/agent/agentrecovery"
	"github.com/juju/juju/apiserver/authentication"
	apiservererrors "github.com/juju/juju/apiserver/errors"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	"github.com/juju/juju/controller"
	corebackups "github.com/juju/juju/core/backups"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/flags"
	"github.com/juju/juju/core/instance"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/semversion"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	jujuversion "github.com/juju/juju/core/version"
	accesserrors "github.com/juju/juju/domain/access/errors"
	accessservice "github.com/juju/juju/domain/access/service"
	accessstate "github.com/juju/juju/domain/access/state"
	agentpasswordservice "github.com/juju/juju/domain/agentpassword/service"
	agentpasswordstate "github.com/juju/juju/domain/agentpassword/state"
	applicationservice "github.com/juju/juju/domain/application/service"
	applicationstate "github.com/juju/juju/domain/application/state"
	exportservice "github.com/juju/juju/domain/export/service"
	controllerexport "github.com/juju/juju/domain/export/state/controller"
	modelexport "github.com/juju/juju/domain/export/state/model"
	networkservice "github.com/juju/juju/domain/network/service"
	networkstate "github.com/juju/juju/domain/network/state"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/cloudconfig/podcfg"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	internalrecovery "github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
)

const (
	recoveryBlob = "archived object"

	// recoveryArchivedMachine is the logical machine identity the fixture
	// archive records. It is deliberately not the bootstrap machine: the
	// tests read the machine-7 configuration and the machine-7 controller
	// node row, so a hardcoded bootstrap identity cannot pass them.
	recoveryArchivedMachine       = "7"
	recoveryArchivedAgentPassword = "source-controller-agent-password"
	recoveryWorkloadPassword      = "source-workload-agent-password"
	recoveryApplicationUUID       = "c0ffee00-cccc-4222-8333-444455556666"

	// recoveryControllerUUID is the fixture archive's source controller.
	recoveryControllerUUID = "c0ffee00-1111-2222-3333-444455556666"

	// recoveryControllerModelUUID is the fixture archive's controller
	// model.
	recoveryControllerModelUUID = "c0ffee00-aaaa-2222-3333-444455556666"
	recoveryWorkloadModelUUID   = "c0ffee00-bbbb-2222-3333-444455556666"
	recoveryPodFQDN             = "controller-0.controller-service-endpoints.replacement.svc.cluster.local"
)

// recoveryMachineSuite exercises the populated parameters path of
// recover-state for machine replacements.
type recoveryMachineSuite struct {
	testhelpers.IsolationSuite
}

func TestRecoveryMachineSuite(t *testing.T) {
	tc.Run(t, &recoveryMachineSuite{})
}

// TestRecoverMachineInitialisesReplacement checks the success path of a
// machine replacement. It preserves the archived identity and rotates the
// local agent password after initialisation.
func (s *recoveryMachineSuite) TestRecoverMachineInitialisesReplacement(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)

	// The replacement keeps the archived controller identity.
	identity, err := os.ReadFile(fixture.agentConfig.SystemIdentityPath())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(identity), tc.Equals, "provided-system-identity")
	stored, err := agent.ReadConfig(agent.ConfigPath(
		fixture.dataDir, names.NewMachineTag(recoveryArchivedMachine),
	))
	c.Assert(err, tc.ErrorIsNil)
	info, ok := stored.ControllerAgentInfo()
	c.Assert(ok, tc.IsTrue)
	c.Check(info.SystemIdentity, tc.Equals, "provided-system-identity")
	apiInfo, ok := stored.APIInfo()
	c.Assert(ok, tc.IsTrue)
	c.Check(apiInfo.Password, tc.Not(tc.Equals), "agent-before")
	c.Check(apiInfo.Password, tc.Not(tc.Equals), "")

	// Dqlite initialisation runs for the archived machine with the
	// resolved bind address.
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	c.Check(calls.bindAddress, tc.Equals, "192.168.1.10")
	c.Check(calls.controllerID, tc.Equals, recoveryArchivedMachine)

	// Both the start claim and completion marker are recorded on success; a
	// rerun for the same archive is idempotent and does not replay Dqlite.
	marker, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(marker), tc.Equals, fixture.checksum+"\n")
	initialised, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(initialised), tc.Equals, fixture.checksum+"\n")

	c.Assert(command.Run(cmdtesting.Context(c)), tc.ErrorIsNil)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

// TestRecoverMachineWithoutStandaloneBootstrapParams checks that the
// standalone bootstrap-params file is not required: the recovery
// parameters delivered with the replacement are authoritative.
func (s *recoveryMachineSuite) TestRecoverMachineWithoutStandaloneBootstrapParams(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	c.Assert(os.Remove(
		filepath.Join(fixture.dataDir, cloudconfig.FileNameBootstrapParams),
	), tc.ErrorIsNil)

	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	c.Check(calls.controllerID, tc.Equals, recoveryArchivedMachine)
}

// TestRecoverRejectsFreshEmbeddedParams ensures the provenance guard also
// applies to the node configuration embedded in populated recovery params.
func (s *recoveryMachineSuite) TestRecoverRejectsFreshEmbeddedParams(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)
	params.Node.RecoveryMode = false
	data, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(fixture.dataDir, agent.RecoveryParamsFile), data, 0600), tc.ErrorIsNil)

	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery params are not for a recovery allocation")
	c.Check(calls.dqliteRuns, tc.Equals, 0)
}

// TestRecoverMachineDqliteFailureRefusesReplay checks the claim ordering
// and retention: the marker is already on disk when Dqlite work starts,
// a failing run leaves it behind, and a rerun of the same replacement is
// refused without reaching Dqlite again.
func (s *recoveryMachineSuite) TestRecoverMachineDqliteFailureRefusesReplay(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	expected := errors.New("dqlite failed")
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, expected, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorIs, expected)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	marker, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(marker), tc.Equals, fixture.checksum+"\n")
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Check(errors.Is(statErr, os.ErrNotExist), tc.IsTrue)

	// Rerunning the same failed replacement is refused: the retained
	// marker means Dqlite never runs a second time against the partially
	// initialised database.
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

func (s *recoveryMachineSuite) TestInvalidRunnerConfigCanBeCorrectedBeforeClaim(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	resolve := command.DqliteBindAddressResolver
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		return "", nil
	}

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, "missing Dqlite bind address")
	started, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.StartedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(started, tc.IsFalse)
	c.Check(calls.dqliteRuns, tc.Equals, 0)

	command.DqliteBindAddressResolver = resolve
	c.Assert(command.Run(cmdtesting.Context(c)), tc.ErrorIsNil)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

func (s *recoveryMachineSuite) TestCancellationAfterReplayWritesCompletionMarker(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	ctx := cmdtesting.Context(c)
	replayCtx, cancel := context.WithCancel(ctx.Context)
	defer cancel()
	ctx.Context = replayCtx
	afterDqliteRun(command, func() error {
		cancel()
		return nil
	})

	err := command.Run(ctx)
	c.Assert(err, tc.ErrorIsNil)
	initialised, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialised, tc.IsTrue)
}

func (s *recoveryMachineSuite) TestPasswordWriteFailureLeavesImportIncomplete(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	afterDqliteRun(command, func() error {
		// Make the agent config unwritable after it has been read.
		path := agent.ConfigPath(fixture.dataDir, names.NewMachineTag(recoveryArchivedMachine))
		c.Assert(os.Remove(path), tc.ErrorIsNil)
		return os.Mkdir(path, 0o700)
	})
	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "cannot write agent config: .*")
	complete, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(complete, tc.IsFalse)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
}

func (s *recoveryMachineSuite) TestStagingCleanupFailureRefusesReplay(c *tc.C) {
	if os.Getuid() == 0 {
		c.Skip("root ignores directory permissions")
	}
	fixture := s.provisionRecovery(c, nil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	stagingDir := filepath.Join(fixture.dataDir, "recovery", "staging")
	afterDqliteRun(command, func() error {
		// Keep the marker directory writable.
		return os.Chmod(stagingDir, 0o500)
	})

	err := command.Run(cmdtesting.Context(c))
	c.Assert(os.Chmod(stagingDir, 0o700), tc.ErrorIsNil)
	c.Check(err, tc.ErrorMatches, "cleaning up staged recovery dumps:.*permission denied")
	started, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.StartedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(started, tc.IsTrue)
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsFalse)

	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, err = os.Stat(stagingDir)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

// TestRecoverMachineCompletionMarkerFailureRefusesReplay checks the window
// after successful Dqlite work: a completion-marker write failure propagates,
// leaves no completion marker behind, and a rerun is refused without
// invoking Dqlite again.
func (s *recoveryMachineSuite) TestRecoverMachineCompletionMarkerFailureRefusesReplay(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	markerPath := filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile)
	afterDqliteRun(command, func() error {
		// A directory at the marker path prevents the atomic rename.
		return os.Mkdir(markerPath, 0o700)
	})

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIs, os.ErrExist)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, err = os.Stat(filepath.Join(fixture.dataDir, "recovery", "staging"))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	// Clearing the obstruction leaves the start claim in place.
	c.Assert(os.Remove(markerPath), tc.ErrorIsNil)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"recovery initialisation was already started; provision a new replacement")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

// TestRecoverMachineOtherArchiveMarker checks that a marker belonging to
// a different archive is never adopted: recovery must not mix partial
// state from another attempt.
func (s *recoveryMachineSuite) TestRecoverMachineOtherArchiveMarker(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	s.writeStartedMarker(c, fixture.dataDir, "another-attempt-checksum")

	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, `recovery state file "recovery/initialisation-started" records a different archive checksum`)
	c.Check(calls.dqliteRuns, tc.Equals, 0)

	initFixture := s.provisionRecovery(c, nil)
	s.writeMarker(c, initFixture.dataDir, internalrecovery.InitialisedFile, "another-attempt-checksum")
	initCalls := &recoverCalls{}
	initCmd := s.newRecoverCommand(c, initFixture, nil, initCalls)
	err = initCmd.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, `recovery state file "recovery/initialisation-complete" records a different archive checksum`)
	c.Check(initCalls.dqliteRuns, tc.Equals, 0)
}

// TestRecoverMachineChecksumMismatch checks that an archive whose
// checksum disagrees with the operator-validated parameters is rejected
// before the claim is written and before Dqlite runs.
func (s *recoveryMachineSuite) TestRecoverMachineChecksumMismatch(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		// A valid checksum, but not this archive's.
		setup.paramsChecksum = strings.Repeat("0", 64)
	})
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		`archive checksum mismatch: expected sha256 "0+", archive is "sha256-[0-9a-f]+"`)
	c.Check(calls.dqliteRuns, tc.Equals, 0)
	// Validation precedes the claim: no marker is left behind.
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Check(errors.Is(statErr, os.ErrNotExist), tc.IsTrue)
}

func (s *recoveryMachineSuite) TestRecoverMachineRejectsAnotherControllerModelBeforeClaim(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.modelUUID = tc.Must0(c, coremodel.NewUUID).String()
	})
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, `archive controller model .* does not match the bootstrap controller model .*`)
	c.Check(calls.dqliteRuns, tc.Equals, 0)
	_, err = os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

// TestRecoverMachineRefusesCrossVersionArchive checks the exact-version
// gate: an archive from another agent version is never recovered, even
// when its checksum matches.
func (s *recoveryMachineSuite) TestRecoverMachineRefusesCrossVersionArchive(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.metadataVersion = semversion.MustParse("3.43.1")
	})
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"archive was created by agent version 3.43.1 but this binary is .*; "+
			"recovery requires the exact same version")
	c.Check(calls.dqliteRuns, tc.Equals, 0)
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Check(errors.Is(statErr, os.ErrNotExist), tc.IsTrue)
}

func (s *recoveryMachineSuite) TestRecoverMachineReclaimsAbandonedDumpsBeforeStaging(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)
	// Leave the files a process would leave if it exited during preflight.
	root := filepath.Join(fixture.dataDir, "recovery", "staging")
	c.Assert(os.Mkdir(root, 0700), tc.ErrorIsNil)
	abandoned, _, err := internalrecovery.ReadArchiveInto(c.Context(), loggertesting.WrapCheckLog(c),
		params.ArchivePath, params.SHA256, root)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(abandoned.ControllerDumpPath, tc.Equals, filepath.Join(root, "controller.yaml"))
	c.Check(abandoned.ModelDumps[recoveryControllerModelUUID], tc.Equals, filepath.Join(root, "model-0.yaml"))

	// Even if the next attempt cannot open the archive, it should already
	// have freed the disk space needed to stage it again.
	c.Assert(os.Rename(params.ArchivePath, params.ArchivePath+".saved"), tc.ErrorIsNil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	err = command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, "opening archive: .*")
	_, err = os.Stat(root)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	c.Check(calls.dqliteRuns, tc.Equals, 0)

	c.Assert(os.Rename(params.ArchivePath+".saved", params.ArchivePath), tc.ErrorIsNil)
	c.Assert(command.Run(cmdtesting.Context(c)), tc.ErrorIsNil)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

func (s *recoveryMachineSuite) TestRecoverMachineReplaysArchivedDatabases(c *tc.C) {
	alice := usertesting.GenNewName(c, "alice")
	var adminKey, aliceKey []byte
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, func(db coredatabase.TxnRunner) {
			users := recoveryUsers(db)
			var err error
			adminKey, err = users.ResetPassword(c.Context(), user.AdminUserName)
			c.Assert(err, tc.ErrorIsNil)
			aliceKey, err = users.ResetPassword(c.Context(), alice)
			c.Assert(err, tc.ErrorIsNil)
		}, "charm.ash", "charm-alias.ash")
		setup.objects = recoveryObjects()
	})
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)

	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	mgr := useLoopbackDqlite(c, command)
	stagingDir := filepath.Join(fixture.dataDir, "recovery", "staging")
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		entries, err := os.ReadDir(stagingDir)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(entries, tc.HasLen, 4)
		c.Check(entries[0].Name(), tc.Equals, "controller.yaml")
		c.Check(entries[1].Name(), tc.Equals, "model-0.yaml")
		c.Check(entries[2].Name(), tc.Equals, "model-1.yaml")
		c.Check(entries[3].Name(), tc.Equals, "root.tar")
		// A second recover-state must leave the first one's dumps available
		// for replay, even before it claims Dqlite initialisation.
		other := NewRecoverCommand()
		other.AgentConf = agentconf.NewAgentConf(fixture.dataDir)
		err = other.Run(cmdtesting.Context(c))
		c.Check(err, tc.ErrorMatches, "another recovery attempt is using the staging directory")
		// Once validation has finished, replay should need only the staged
		// copy on the target filesystem.
		return "127.0.0.1", os.Remove(params.ArchivePath)
	}
	err = command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)
	_, err = os.Stat(stagingDir)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsTrue)
	c.Check(validateRecoveryEngineStart(fixture.dataDir), tc.ErrorMatches, "recovery finalisation is not available in this build")

	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			ctrl, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			c.Assert(err, tc.ErrorIsNil)
			var controllerUUID, machine string
			var bootstrapFlags int
			err = ctrl.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT controller.uuid, controller_node.controller_id, (SELECT COUNT(*) FROM flag WHERE name = ?)
FROM controller, controller_node`, flags.BootstrapFlag).Scan(&controllerUUID, &machine, &bootstrapFlags)
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(controllerUUID, tc.Equals, recoveryControllerUUID)
			c.Check(machine, tc.Equals, recoveryArchivedMachine)
			c.Check(bootstrapFlags, tc.Equals, 0)

			users := recoveryUsers(ctrl)
			err = registerWithArchivedKey(c, users, user.AdminUserName, adminKey)
			c.Assert(err, tc.ErrorIs, accesserrors.ActivationKeyNotFound)
			err = registerWithArchivedKey(c, users, alice, aliceKey)
			c.Assert(err, tc.ErrorIsNil)
			_, err = users.GetUserByAuth(ctx, alice, auth.NewPassword("registered-password"))
			c.Assert(err, tc.ErrorIsNil)
			_, err = users.GetUserByAuth(ctx, user.AdminUserName, auth.NewPassword(fixture.agentConfig.OldPassword()))
			c.Assert(err, tc.ErrorIsNil)

			for uuid, name := range map[string]string{
				recoveryControllerModelUUID: "controller",
				recoveryWorkloadModelUUID:   "workload",
			} {
				var modelName string
				err := ctrl.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
					return tx.QueryRowContext(ctx, "SELECT name FROM model WHERE uuid = ?", uuid).Scan(&modelName)
				})
				c.Assert(err, tc.ErrorIsNil)
				c.Check(modelName, tc.Equals, name)

				model, err := session.OpenDatabase(ctx, uuid, schema.ModelDDL())
				c.Assert(err, tc.ErrorIsNil)
				var gotUUID, space string
				err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
					return tx.QueryRowContext(ctx, `
SELECT model.uuid, space.name FROM model, space WHERE space.uuid = 'space'`).Scan(&gotUUID, &space)
				})
				c.Assert(err, tc.ErrorIsNil)
				c.Check(gotUUID, tc.Equals, uuid)
				c.Check(space, tc.Equals, name+"-space")
				if uuid == recoveryControllerModelUUID {
					for _, db := range []coredatabase.TxnRunner{ctrl, model} {
						var node string
						err := db.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
							return tx.QueryRowContext(ctx, `SELECT node_id FROM object_store_placement WHERE uuid = 'blob'`).Scan(&node)
						})
						c.Assert(err, tc.ErrorIsNil)
						c.Check(node, tc.Equals, recoveryArchivedMachine)
					}
					var aliases, placements int
					err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM object_store_metadata_path WHERE metadata_uuid = 'blob'), (SELECT COUNT(*) FROM object_store_placement)`).Scan(&aliases, &placements)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(aliases, tc.Equals, 2)
					c.Check(placements, tc.Equals, 1)
					passwords := recoveryAgentPasswords(ctrl, model)
					checkRecoveredAgentLogin(c, passwords, fixture.dataDir, names.NewMachineTag(recoveryArchivedMachine))
					var instanceID, zone string
					err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `
SELECT i.instance_id, az.name FROM machine_cloud_instance AS i
JOIN availability_zone AS az ON az.uuid = i.availability_zone_uuid
JOIN machine AS m ON m.uuid = i.machine_uuid WHERE m.name = ?`, recoveryArchivedMachine).Scan(&instanceID, &zone)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(zone, tc.Equals, "replacement-zone")
					c.Check(instanceID, tc.Equals, string(params.Node.BootstrapMachineInstanceId))
				} else {
					// The workload machine with the same name can still authenticate
					// using its archived password and nonce.
					ok, err := recoveryAgentPasswords(ctrl, model).MatchesMachinePasswordHashWithNonce(
						ctx, recoveryArchivedMachine, recoveryWorkloadPassword, "workload-nonce",
					)
					c.Assert(err, tc.ErrorIsNil)
					c.Check(ok, tc.IsTrue)
					var hostname, key string
					err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `
SELECT m.hostname, k.ssh_key FROM machine AS m
JOIN machine_ssh_host_key AS k ON k.machine_uuid = m.uuid WHERE m.name = ?`, recoveryArchivedMachine).Scan(&hostname, &key)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(hostname, tc.Equals, "workload-host")
					c.Check(key, tc.Equals, "ssh-ed25519 workload")
				}
			}
			return nil
		})
	c.Assert(err, tc.ErrorIsNil)
	for _, object := range recoveryObjects() {
		data, err := os.ReadFile(filepath.Join(fixture.dataDir, "objectstore", object.Namespace, object.SHA384))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(data), tc.Equals, recoveryBlob)
	}
}

func (s *recoveryMachineSuite) TestCorruptObjectLeavesImportIncomplete(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, nil, "charm.ash")
		setup.objects = recoveryObjects()
	})
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	useLoopbackDqlite(c, command)
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		path := filepath.Join(fixture.dataDir, "recovery", "staging", "root.tar")
		data, err := os.ReadFile(path)
		c.Assert(err, tc.ErrorIsNil)
		corrupt := bytes.Replace(data, []byte(recoveryBlob), []byte(strings.ToUpper(recoveryBlob)), 1)
		return "127.0.0.1", os.WriteFile(path, corrupt, 0600)
	}
	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, ".*SHA-384 mismatch")
	started, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.StartedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(started, tc.IsTrue)
	complete, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(complete, tc.IsFalse)

	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
}

func (s *recoveryMachineSuite) TestIncorrectSHA256LeavesImportIncomplete(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		object := recoveryObjects()[0]
		setup.objects = []corebackups.ObjectEntry{object}
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, func(ctrl coredatabase.TxnRunner) {
			execRecoverySQL(c, ctrl, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ('blob', ?, ?, ?)`, strings.Repeat("0", 64), object.SHA384, object.Size)
		})
	})
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	mgr := useLoopbackDqlite(c, command)
	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, ".*SHA-256 mismatch")

	complete, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(complete, tc.IsFalse)

	var placements int
	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			db, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return err
			}
			return db.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM object_store_placement`).Scan(&placements)
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(placements, tc.Equals, 0)
}

func (s *recoveryMachineSuite) TestModelPlacementFailureLeavesImportIncomplete(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, nil, "charm.ash")
		setup.objects = recoveryObjects()
	})
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	mgr := useLoopbackDqlite(c, command)
	newRunner := command.NewDqliteRunner
	command.NewDqliteRunner = func(config database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		runner := newRunner(config)
		return dqliteRunFunc(func(ctx context.Context, replay database.ReplayFunc) error {
			return runner.Run(ctx, func(ctx context.Context, session *database.DqliteSession, controller *txn.SingularRunner) error {
				// Fail the model's placement write after the controller's
				// placement transaction has committed.
				err := session.WithModelDatabase(ctx, recoveryControllerModelUUID, func(model *txn.SingularRunner) error {
					return model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						_, err := tx.ExecContext(ctx, `
CREATE TRIGGER reject_model_placement
BEFORE INSERT ON object_store_placement
BEGIN
    SELECT RAISE(ABORT, 'model placement rejected');
END`)
						return err
					})
				})
				if err != nil {
					return err
				}
				return replay(ctx, session, controller)
			})
		})
	}

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, ".*model placement rejected.*")

	var controllerPlacement string
	var modelPlacementCount int
	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			controller, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return err
			}
			err = controller.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT node_id FROM object_store_placement WHERE uuid = 'blob'`).
					Scan(&controllerPlacement)
			})
			if err != nil {
				return err
			}
			model, err := session.OpenDatabase(ctx, recoveryControllerModelUUID, schema.ModelDDL())
			if err != nil {
				return err
			}
			return model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM object_store_placement`).Scan(&modelPlacementCount)
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerPlacement, tc.Equals, recoveryArchivedMachine)
	c.Check(modelPlacementCount, tc.Equals, 0)

	complete, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(complete, tc.IsFalse)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
}

// TestRecoverMachineReenablesDisabledAdminAndRebindsCredential checks that
// recovery succeeds when the archived admin user was disabled, re-enables
// admin authentication while preserving other users, rebinds the controller
// model's cloud credential in place, and clears stale host keys and runtime
// observations on the controller machine.
func (s *recoveryMachineSuite) TestRecoverMachineReenablesDisabledAdminAndRebindsCredential(c *tc.C) {
	alice := usertesting.GenNewName(c, "alice")
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, func(db coredatabase.TxnRunner) {
			users := recoveryUsers(db)
			c.Assert(users.DisableUserAuthentication(c.Context(), user.AdminUserName), tc.ErrorIsNil)
			c.Assert(users.SetPassword(c.Context(), alice, auth.NewPassword("alice-password")), tc.ErrorIsNil)
		})
	})
	// Set a replacement credential in recovery params so the real credential
	// service rebinds the archived controller model credential in place.
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)
	replacementCred := cloud.NewCredential(cloud.CertificateAuthType, map[string]string{
		"client-cert": "new-cert",
		"client-key":  "new-key",
	})
	params.Node.ControllerCloudCredential = &replacementCred
	paramsData, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(fixture.dataDir, internalrecovery.ParamsFile), paramsData, 0o600), tc.ErrorIsNil)

	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	mgr := useLoopbackDqlite(c, command)

	err = command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)

	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			ctrl, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			c.Assert(err, tc.ErrorIsNil)
			users := recoveryUsers(ctrl)
			admin, err := users.GetUserByName(ctx, user.AdminUserName)
			c.Assert(err, tc.ErrorIsNil)
			c.Check(admin.Disabled, tc.IsFalse)
			_, err = users.GetUserByAuth(ctx, user.AdminUserName, auth.NewPassword(fixture.agentConfig.OldPassword()))
			c.Assert(err, tc.ErrorIsNil)
			_, err = users.GetUserByAuth(ctx, alice, auth.NewPassword("alice-password"))
			c.Assert(err, tc.ErrorIsNil)

			// Confirm the archived credential UUID was retained while its auth
			// type, status flags and attributes were updated in place.
			var credUUID, authType, clientCert string
			var revoked, invalid bool
			err = ctrl.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT cc.uuid, at.type, cc.revoked, cc.invalid, cca.value
FROM cloud_credential AS cc
JOIN auth_type AS at ON at.id = cc.auth_type_id
JOIN cloud_credential_attribute AS cca ON cca.cloud_credential_uuid = cc.uuid
WHERE cc.name = 'archived-cred' AND cca."key" = 'client-cert'`).
					Scan(&credUUID, &authType, &revoked, &invalid, &clientCert)
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(credUUID, tc.Equals, "archived-cred-uuid")
			c.Check(authType, tc.Equals, string(cloud.CertificateAuthType))
			c.Check(revoked, tc.IsFalse)
			c.Check(invalid, tc.IsFalse)
			c.Check(clientCert, tc.Equals, "new-cert")

			// Read back the source observations on the restored controller
			// machine, using the same counts as the manual QA query.
			model, err := session.OpenDatabase(ctx, recoveryControllerModelUUID, schema.ModelDDL())
			c.Assert(err, tc.ErrorIsNil)
			var ips, devices, hostKeys int
			var hostname sql.NullString
			err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT m.hostname,
       (SELECT COUNT(*) FROM ip_address AS ip WHERE ip.net_node_uuid = m.net_node_uuid),
       (SELECT COUNT(*) FROM link_layer_device AS d WHERE d.net_node_uuid = m.net_node_uuid),
       (SELECT COUNT(*) FROM machine_ssh_host_key AS k WHERE k.machine_uuid = m.uuid)
FROM machine AS m WHERE m.name = ?`, recoveryArchivedMachine).Scan(&hostname, &ips, &devices, &hostKeys)
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(hostname.Valid, tc.IsFalse)
			c.Check(ips, tc.Equals, 0)
			c.Check(devices, tc.Equals, 0)
			c.Check(hostKeys, tc.Equals, 0)
			return nil
		})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *recoveryMachineSuite) TestRecoverAdminWithoutControllerLogin(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, func(ctrl coredatabase.TxnRunner) {
			execRecoverySQL(c, ctrl, `DELETE FROM permission WHERE uuid = 'admin-login'`)
		})
	})
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	useLoopbackDqlite(c, command)
	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, ".*archived admin lacks controller login access.*")
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsFalse)
}

func registerWithArchivedKey(c *tc.C, users *accessservice.UserService, name user.Name, key []byte) error {
	c.Helper()
	c.Assert(key, tc.HasLen, 32)
	var nonce [24]byte
	_, err := rand.Read(nonce[:])
	c.Assert(err, tc.ErrorIsNil)
	box := secretbox.Seal(nil, []byte(`{"password":"registered-password"}`), &nonce, (*[32]byte)(key))
	_, err = users.SetPasswordWithActivationKey(c.Context(), name, nonce[:], box)
	return err
}

func (s *recoveryMachineSuite) TestRecoverIdentifiesInvalidWorkloadDump(c *tc.C) {
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.dumps = exportRecoveryDumps(c, coremodel.IAAS, nil)
		for i, dump := range setup.dumps {
			if dump.Name == "models/"+recoveryWorkloadModelUUID+".yaml" {
				setup.dumps[i].Reader = strings.NewReader("version: 4.1.0\npayload: {model: []}\n")
			}
		}
	})
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	useLoopbackDqlite(c, command)

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, `loading dump for model "`+recoveryWorkloadModelUUID+
		`": model dump must contain exactly one model row, found 0`)
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsFalse)
}

// exportRecoveryDumps creates the controller and both model dumps using the
// same export services, YAML encoder and staging code as the backup worker.
func exportRecoveryDumps(c *tc.C, modelType coremodel.ModelType, prepareAccess func(coredatabase.TxnRunner), objectPaths ...string) []corebackups.DumpEntry {
	cloudName, cloudType := "lxd", "lxd"
	if modelType == coremodel.CAAS {
		cloudName, cloudType = "test-k8s", cloud.CloudTypeKubernetes
	}
	var dumps []corebackups.NamedDump
	err := database.WithDqlite(c.Context(), newLoopbackNodeManager(c, c.MkDir()), "127.0.0.1",
		loggertesting.WrapCheckLog(c), func(ctx context.Context, session *database.DqliteSession) error {
			ctrl, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			c.Assert(err, tc.ErrorIsNil)
			execRecoverySQL(c, ctrl, `
INSERT INTO controller (uuid, model_uuid, target_version, ca_cert, ca_private_key, system_identity)
VALUES (?, ?, ?, 'source-ca-cert', 'source-ca-key', 'source-system-identity')`,
				recoveryControllerUUID, recoveryControllerModelUUID, jujuversion.Current.String())
			execRecoverySQL(c, ctrl, `INSERT INTO flag (name, value, description) VALUES (?, true, ?)`,
				flags.BootstrapFlag, flags.BootstrapFlagDescription)
			execRecoverySQL(c, ctrl, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
SELECT 'cloud', ?, id, '', false FROM cloud_type WHERE type = ?`, cloudName, cloudType)
			execRecoverySQL(c, ctrl, `
INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id)
SELECT 'cloud', id FROM auth_type WHERE type IN ('certificate', 'empty')`)
			adminID, aliceID := usertesting.GenUserUUID(c), usertesting.GenUserUUID(c)
			execRecoverySQL(c, ctrl, `
INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
VALUES (?, 'admin', 'Admin', false, false, ?, CURRENT_TIMESTAMP),
       (?, 'alice', 'Alice', false, false, ?, CURRENT_TIMESTAMP)`, adminID, adminID, aliceID, adminID)
			execRecoverySQL(c, ctrl, `
INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid, invalid_reason)
SELECT 'archived-cred-uuid', 'cloud', id, ?, 'archived-cred', true, true, 'expired'
FROM auth_type WHERE type = 'certificate'`, adminID)
			execRecoverySQL(c, ctrl, `
INSERT INTO cloud_credential_attribute (cloud_credential_uuid, "key", value)
VALUES ('archived-cred-uuid', 'client-cert', 'old-cert')`)
			execRecoverySQL(c, ctrl, `
INSERT INTO permission (uuid, access_type_id, object_type_id, grant_on, grant_to)
VALUES ('admin-login', 4, 1, ?, ?), ('alice-superuser', 6, 1, ?, ?)`,
				recoveryControllerUUID, adminID, recoveryControllerUUID, aliceID)
			users := recoveryUsers(ctrl)
			err = users.SetPassword(ctx, user.AdminUserName, auth.NewPassword("archived-password"))
			c.Assert(err, tc.ErrorIsNil)
			if prepareAccess != nil {
				prepareAccess(ctrl)
			}
			for _, m := range []struct{ uuid, name string }{
				{recoveryControllerModelUUID, "controller"},
				{recoveryWorkloadModelUUID, "workload"},
			} {
				credUUID := sql.NullString{}
				if modelType == coremodel.IAAS && m.uuid == recoveryControllerModelUUID {
					credUUID = sql.NullString{String: "archived-cred-uuid", Valid: true}
				}
				execRecoverySQL(c, ctrl, `
INSERT INTO model (uuid, activated, cloud_uuid, cloud_credential_uuid, model_type_id, life_id, name, qualifier)
SELECT ?, true, 'cloud', ?, id, 0, ?, 'admin' FROM model_type WHERE type = ?`, m.uuid, credUUID, m.name, modelType)
				model, err := session.OpenDatabase(ctx, m.uuid, schema.ModelDDL())
				c.Assert(err, tc.ErrorIsNil)
				execRecoverySQL(c, model, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, is_controller_model)
VALUES (?, ?, ?, 'admin', ?, ?, ?, ?)`, m.uuid, recoveryControllerUUID, m.name, modelType,
					cloudName, cloudType, m.uuid == recoveryControllerModelUUID)
				execRecoverySQL(c, model, `INSERT INTO space (uuid, name) VALUES ('space', ?)`, m.name+"-space")
				if m.uuid == recoveryControllerModelUUID {
					execRecoverySQL(c, model, `INSERT INTO net_node (uuid) VALUES ('source-node')`)
					if modelType == coremodel.IAAS {
						execRecoverySQL(c, model, `
INSERT INTO machine (uuid, name, net_node_uuid, life_id, hostname) VALUES ('source-machine', ?, 'source-node', 0, 'old-host')`, recoveryArchivedMachine)
						execRecoverySQL(c, model, `
INSERT INTO machine_ssh_host_key (uuid, machine_uuid, ssh_key) VALUES ('old-host-key', 'source-machine', 'ssh-ed25519 stale')`)
						execRecoverySQL(c, model, `
INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id) VALUES ('source-machine', 0, 'old-instance')`)
						execRecoverySQL(c, model, `
INSERT INTO link_layer_device (uuid, net_node_uuid, name, device_type_id, virtual_port_type_id)
VALUES ('source-eth0', 'source-node', 'eth0', 2, 0)`)
						execRecoverySQL(c, model, `
INSERT INTO ip_address (uuid, net_node_uuid, device_uuid, address_value, type_id, config_type_id, origin_id, scope_id)
VALUES ('source-ip', 'source-node', 'source-eth0', '10.0.0.2/24', 0, 1, 1, 2)`)
						passwords := recoveryAgentPasswords(ctrl, model)
						c.Assert(passwords.SetMachinePassword(ctx, recoveryArchivedMachine, recoveryArchivedAgentPassword), tc.ErrorIsNil)
					} else {
						execRecoverySQL(c, model, `INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'controller')`)
						execRecoverySQL(c, model, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES (?, 'controller', 0, 'charm', 'space')`, recoveryApplicationUUID)
						execRecoverySQL(c, model, `INSERT INTO application_controller (application_uuid) VALUES (?)`, recoveryApplicationUUID)
						execRecoverySQL(c, model, `
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 'controller/0', 0, ?, 'source-node', 'charm')`, recoveryApplicationUUID)
						execRecoverySQL(c, model, `INSERT INTO subnet (uuid, cidr, space_uuid) VALUES ('service-subnet', '0.0.0.0/0', 'space')`)
						log := loggertesting.WrapCheckLog(c)
						apps := applicationservice.NewRecoveryService(applicationstate.NewState(
							func(context.Context) (coredatabase.TxnRunner, error) { return model, nil },
							recoveryControllerModelUUID, clock.WallClock, log,
						))
						sourceAddresses := network.NewMachineAddresses([]string{"10.152.183.41"}, network.WithScope(network.ScopeCloudLocal))
						c.Assert(apps.UpdateK8sService(ctx, "controller", "archived-service", sourceAddresses.AsProviderAddresses()), tc.ErrorIsNil)
						passwords := recoveryAgentPasswords(ctrl, model)
						c.Assert(passwords.SetUnitPassword(ctx, "controller/0", recoveryArchivedAgentPassword), tc.ErrorIsNil)
						c.Assert(passwords.SetApplicationPassword(ctx, recoveryApplicationUUID, recoveryArchivedAgentPassword), tc.ErrorIsNil)
					}
				}
				if modelType == coremodel.IAAS && m.uuid == recoveryWorkloadModelUUID {
					execRecoverySQL(c, model, `INSERT INTO net_node (uuid) VALUES ('workload-node')`)
					execRecoverySQL(c, model, `
INSERT INTO machine (uuid, name, net_node_uuid, life_id, hostname, nonce)
VALUES ('workload-machine', ?, 'workload-node', 0, 'workload-host', 'workload-nonce')`, recoveryArchivedMachine)
					execRecoverySQL(c, model, `INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id)
VALUES ('workload-machine', 0, 'workload-instance')`)
					passwords := recoveryAgentPasswords(ctrl, model)
					c.Assert(passwords.SetMachinePassword(ctx, recoveryArchivedMachine, recoveryWorkloadPassword), tc.ErrorIsNil)
					execRecoverySQL(c, model, `INSERT INTO machine_ssh_host_key (uuid, machine_uuid, ssh_key)
VALUES ('workload-key', 'workload-machine', 'ssh-ed25519 workload')`)
				}
				if modelType == coremodel.CAAS && m.uuid == recoveryWorkloadModelUUID {
					seedRecoveryK8sService(c, model)
				}
				if m.uuid == recoveryControllerModelUUID && len(objectPaths) > 0 {
					object := recoveryObjects()[0]
					for _, db := range []coredatabase.TxnRunner{ctrl, model} {
						execRecoverySQL(c, db, `INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES ('blob', ?, ?, ?)`, object.SHA256, object.SHA384, object.Size)
						execRecoverySQL(c, db, `INSERT INTO object_store_placement (uuid, node_id) VALUES ('blob', 'source-node')`)
					}
					for _, path := range objectPaths {
						execRecoverySQL(c, model, `INSERT INTO object_store_metadata_path (path, metadata_uuid) VALUES (?, 'blob')`, path)
					}
				}
				svc := exportservice.NewService(modelexport.NewState(
					func(context.Context) (coredatabase.TxnRunner, error) { return model, nil }), exportservice.ControllerInfoState{})
				export, err := svc.Export(ctx)
				c.Assert(err, tc.ErrorIsNil)
				dumps = append(dumps, corebackups.NamedDump{
					Name: "models/" + m.uuid + ".yaml", Export: corebackups.YAMLDump(export),
				})
			}
			svc := exportservice.NewControllerService(controllerexport.NewState(
				func(context.Context) (coredatabase.TxnRunner, error) { return ctrl, nil }))
			export, err := svc.Export(ctx)
			c.Assert(err, tc.ErrorIsNil)
			dumps = append(dumps, corebackups.NamedDump{Name: "controller.yaml", Export: corebackups.YAMLDump(export)})
			return nil
		})
	c.Assert(err, tc.ErrorIsNil)
	staged, err := corebackups.StageDumps(c.Context(), c.MkDir(), dumps)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(staged.Close(), tc.ErrorIsNil) })
	return staged.Entries()
}

func recoveryUsers(db coredatabase.TxnRunner) *accessservice.UserService {
	st := accessstate.NewUserState(func(context.Context) (coredatabase.TxnRunner, error) { return db, nil }, clock.WallClock)
	return accessservice.NewUserService(st, clock.WallClock)
}

func recoveryAgentPasswords(ctrl, model coredatabase.TxnRunner) *agentpasswordservice.Service {
	return agentpasswordservice.NewService(
		agentpasswordstate.NewModelState(func(context.Context) (coredatabase.TxnRunner, error) { return model, nil }),
		agentpasswordstate.NewControllerState(func(context.Context) (coredatabase.TxnRunner, error) { return ctrl, nil }),
	)
}

func checkRecoveredAgentLogin(c *tc.C, passwords *agentpasswordservice.Service, dataDir string, tag names.Tag) {
	c.Helper()
	config, err := agent.ReadConfig(agent.ConfigPath(dataDir, tag))
	c.Assert(err, tc.ErrorIsNil)
	info, ok := config.APIInfo()
	c.Assert(ok, tc.IsTrue)
	authenticator := authentication.NewAgentAuthenticatorGetter(passwords, loggertesting.WrapCheckLog(c)).Authenticator()
	got, err := authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag: info.Tag, Credentials: info.Password, Nonce: config.Nonce(),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.Equals, tag)
	_, err = authenticator.Authenticate(c.Context(), authentication.AuthParams{
		AuthTag: info.Tag, Credentials: recoveryArchivedAgentPassword, Nonce: config.Nonce(),
	})
	c.Check(err, tc.ErrorIs, apiservererrors.ErrUnauthorized)
}

func seedRecoveryK8sService(c *tc.C, model coredatabase.TxnRunner) {
	// Give the Service and unit different network nodes. The unit can only
	// resolve this address through the Service branch of the relation view.
	for _, stmt := range []string{
		`INSERT INTO net_node (uuid) VALUES ('service-node'), ('unit-node')`,
		`INSERT INTO charm (uuid, reference_name) VALUES ('charm', 'web')`,
		`INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ('app', 'web', 0, 'charm', 'space')`,
		`INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 'web/0', 0, 'app', 'unit-node', 'charm')`,
		`INSERT INTO k8s_service (uuid, application_uuid, net_node_uuid, provider_id)
VALUES ('service', 'app', 'service-node', 'service-uid')`,
		`INSERT INTO link_layer_device (uuid, net_node_uuid, name, device_type_id, virtual_port_type_id)
VALUES ('device', 'service-node', 'eth0', 1, 0)`,
		`INSERT INTO ip_address (uuid, net_node_uuid, device_uuid, address_value, type_id, config_type_id, origin_id, scope_id)
VALUES ('address', 'service-node', 'device', '10.152.183.42/32', 0, 0, 1, 2)`,
		`INSERT INTO k8s_pod (unit_uuid, provider_id) VALUES ('unit', 'web-0')`,
		`INSERT INTO k8s_pod_status (unit_uuid, status_id) VALUES ('unit', 3)`,
		`INSERT INTO k8s_pod_port (unit_uuid, port) VALUES ('unit', '8080')`,
	} {
		execRecoverySQL(c, model, stmt)
	}
}

func execRecoverySQL(c *tc.C, db coredatabase.TxnRunner, stmt string, args ...any) {
	c.Helper()
	err := db.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, stmt, args...)
		return err
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", stmt))
}

// TestRecoverDqliteAddsNodeRowWithoutSeeding checks the Dqlite runner against
// a real Dqlite node: the controller node row survives the initialisation
// session and is readable from a fresh one, and no fresh bootstrap
// seeding lands in the database.
func (s *recoveryMachineSuite) TestRecoverDqliteAddsNodeRowWithoutSeeding(c *tc.C) {
	dataDir := c.MkDir()
	mgr := newLoopbackNodeManager(c, dataDir)
	logger := loggertesting.WrapCheckLog(c)
	const bindAddress = "127.0.0.1"
	nodeAtReplay := sqlair.M{}
	nodeQuery := sqlair.MustPrepare("SELECT controller_id AS &M.controller_id FROM controller_node", sqlair.M{})
	runner := newDqliteRunner(database.DqliteRecoveryConfig{
		NodeManager: mgr, BindAddress: bindAddress, ControllerID: recoveryArchivedMachine, Logger: logger,
	})
	err := runner.Run(c.Context(),
		func(ctx context.Context, _ *database.DqliteSession, controller *txn.SingularRunner) error {
			return controller.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
				return tx.Query(ctx, nodeQuery).Get(&nodeAtReplay)
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nodeAtReplay["controller_id"], tc.Equals, recoveryArchivedMachine)

	// Read the node row back through a fresh initialisation session on
	// the same data directory: the row must survive the session that
	// wrote it. The transaction only reads; the assertions run after it
	// so a retried transaction cannot carry partial results.
	var (
		nodeID, controllerID, bind, wantNodeID string
		nodeRows                               int
		seededRows                             map[string]int
	)
	seededTables := []string{"controller", "model", "controller_config"}
	err = database.WithDqlite(c.Context(), mgr, bindAddress, logger,
		func(ctx context.Context, session *database.DqliteSession) error {
			controller, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return errors.Capture(err)
			}
			wantNodeID = strconv.FormatUint(session.NodeID(), 10)
			return controller.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				// The transaction closure can be retried: clear what a
				// previous attempt may have populated.
				nodeRows, seededRows = 0, make(map[string]int, len(seededTables))
				rows, err := tx.QueryContext(ctx, `
SELECT controller_id, dqlite_node_id, dqlite_bind_address
FROM controller_node`)
				if err != nil {
					return errors.Capture(err)
				}
				defer rows.Close()
				for rows.Next() {
					nodeRows++
					if err := rows.Scan(&controllerID, &nodeID, &bind); err != nil {
						return errors.Capture(err)
					}
				}
				if err := rows.Err(); err != nil {
					return errors.Capture(err)
				}

				// No fresh bootstrap seeding: recovery initialises the
				// controller database alone and adds only the node row.
				for _, table := range seededTables {
					var count int
					if err := tx.QueryRowContext(ctx,
						"SELECT COUNT(*) FROM "+table,
					).Scan(&count); err != nil {
						return errors.Capture(err)
					}
					seededRows[table] = count
				}
				return nil
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(nodeRows, tc.Equals, 1)
	c.Check(controllerID, tc.Equals, recoveryArchivedMachine)
	c.Check(bind, tc.Equals, bindAddress)
	// The stored node identity is the one this node still has after the
	// restart: rejoining must not renumber the node.
	c.Check(nodeID, tc.Equals, wantNodeID)
	for _, table := range seededTables {
		c.Check(seededRows[table], tc.Equals, 0, tc.Commentf("table %s was seeded", table))
	}
}

// recoverySetup customises the provisioned replacement before it runs.
type recoverySetup struct {
	objects   []corebackups.ObjectEntry
	modelUUID string
	dumps     []corebackups.DumpEntry

	// metadataVersion is the agent version the archive metadata records.
	// It defaults to the running version: recovery is exact-version only.
	metadataVersion semversion.Number

	// paramsChecksum overrides the checksum recorded in the recovery
	// parameters, decoupling it from the archive's actual checksum.
	paramsChecksum string
}

// recoveryFixture is a provisioned machine replacement: a data directory
// carrying populated recovery parameters referencing a valid archive,
// and the archived machine-7 agent configuration.
type recoveryFixture struct {
	dataDir     string
	agentConfig agent.Config
	modelConfig *config.Config
	checksum    string
}

// recoverCalls records what the stubbed Dqlite initialiser observed.
type recoverCalls struct {
	dqliteRuns   int
	bindAddress  string
	controllerID string
}

func (calls *recoverCalls) runnerFactory(c *tc.C, fixture recoveryFixture, result error) func(database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
	return func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		return dqliteRunFunc(func(context.Context, database.ReplayFunc) error {
			calls.dqliteRuns++
			calls.bindAddress = cfg.BindAddress
			calls.controllerID = cfg.ControllerID
			marker, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
			c.Assert(err, tc.ErrorIsNil)
			c.Check(string(marker), tc.Equals, fixture.checksum+"\n")
			return result
		})
	}
}

type dqliteRunFunc func(context.Context, database.ReplayFunc) error

func (f dqliteRunFunc) Run(ctx context.Context, replay database.ReplayFunc) error {
	return f(ctx, replay)
}

// afterDqliteRun injects a failure or cancellation after replay succeeds.
func afterDqliteRun(command *RecoverCommand, after func() error) {
	newRunner := command.NewDqliteRunner
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		runner := newRunner(cfg)
		return dqliteRunFunc(func(ctx context.Context, replay database.ReplayFunc) error {
			if err := runner.Run(ctx, replay); err != nil {
				return err
			}
			return after()
		})
	}
}

// provisionRecovery provisions a machine replacement data directory:
// populated recovery parameters referencing a valid archive, the
// bootstrap parameters delivered with the instance, and the archived
// agent configuration of machine 7.
func (s *recoveryMachineSuite) provisionRecovery(
	c *tc.C, setup func(*recoverySetup),
) recoveryFixture {
	stored := recoverySetup{
		metadataVersion: jujuversion.Current,
		modelUUID:       recoveryControllerModelUUID,
		dumps:           minimalRecoveryDumps("lxd", "lxd", coremodel.IAAS),
	}
	if setup != nil {
		setup(&stored)
	}
	archivePath, checksum := writeRecoveryArchive(c, corebackups.Origin{
		Model: recoveryControllerModelUUID, Machine: recoveryArchivedMachine, Version: stored.metadataVersion,
		Base: "ubuntu@24.04/stable", Hostname: "myhost", Arch: "amd64",
	}, stored.dumps, stored.objects...)

	dataDir := c.MkDir()
	modelUUID := stored.modelUUID
	modelConfig := jujutesting.CustomModelConfig(c, jujutesting.Attrs{
		"name": "controller", "uuid": modelUUID, "type": "dummy",
		"agent-version": jujuversion.Current.String(),
	})
	node := instancecfg.StateInitializationParams{
		RecoveryMode:                            true,
		BootstrapMachineInstanceId:              "replacement-instance",
		BootstrapMachineHardwareCharacteristics: &instance.HardwareCharacteristics{AvailabilityZone: new("replacement-zone")},
		AgentVersion:                            jujuversion.Current,
		ControllerConfig:                        jujutesting.FakeControllerConfig(),
		ControllerModelConfig:                   modelConfig,
		ControllerCloud: cloud.Cloud{
			Name: "test-cloud", Type: "dummy", AuthTypes: cloud.AuthTypes{cloud.EmptyAuthType},
		},
	}
	node.ControllerConfig[controller.ControllerUUIDKey] = recoveryControllerUUID
	bootstrapParamsData, err := node.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(filepath.Join(dataDir, cloudconfig.FileNameBootstrapParams), bootstrapParamsData, 0600)
	c.Assert(err, tc.ErrorIsNil)

	params := internalrecovery.Params{
		ArchivePath:  archivePath,
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: recoveryArchivedMachine,
		Node:         node,
	}
	if stored.paramsChecksum != "" {
		params.SHA256 = stored.paramsChecksum
	}
	paramsData, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	paramsPath := filepath.Join(dataDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsPath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsPath, paramsData, 0o600), tc.ErrorIsNil)

	cfg, err := agent.NewStateMachineConfig(agent.AgentConfigParams{
		Paths:             agent.Paths{DataDir: dataDir},
		Tag:               names.NewMachineTag(recoveryArchivedMachine),
		Nonce:             "replacement-machine-nonce",
		UpgradedToVersion: jujuversion.Current, Password: "bootstrap-secret",
		Controller: names.NewControllerTag(recoveryControllerUUID), Model: names.NewModelTag(modelUUID),
		APIAddresses: []string{"127.0.0.1:17070"}, CACert: jujutesting.CACert,
	}, controller.ControllerAgentInfo{
		Cert: jujutesting.ServerCert, PrivateKey: jujutesting.ServerKey,
		CAPrivateKey: jujutesting.CAKey, APIPort: 17070, SystemIdentity: "provided-system-identity",
	})
	c.Assert(err, tc.ErrorIsNil)
	// Seed the local agent password so rotation is observable.
	cfg.SetPassword("agent-before")
	c.Assert(cfg.Write(), tc.ErrorIsNil)
	return recoveryFixture{
		dataDir:     dataDir,
		agentConfig: cfg,
		modelConfig: modelConfig,
		checksum:    checksum,
	}
}

// newRecoverCommand returns a RecoverCommand with the environment lookup
// and Dqlite initialiser stubbed for a machine replacement: the
// initialiser records the configured Dqlite runner inputs and returns
// dqliteErr. The stub also asserts the initialisation claim is on disk
// by the time Dqlite work starts.
func (s *recoveryMachineSuite) newRecoverCommand(
	c *tc.C, fixture recoveryFixture, dqliteErr error, calls *recoverCalls,
) *RecoverCommand {
	addresses := network.NewMachineAddresses([]string{"10.0.0.1"}).AsProviderAddresses()
	s.PatchValue(&environsNewIAAS, func(
		_ context.Context, args environs.OpenParams, _ environs.CredentialInvalidator,
	) (environs.Environ, error) {
		c.Check(args.Cloud.IsControllerCloud, tc.IsTrue)
		c.Check(args.ControllerUUID, tc.Equals, recoveryControllerUUID)
		return &freshBootstrapEnviron{cfg: fixture.modelConfig, addresses: addresses}, nil
	})
	s.PatchValue(&environsNewK8s, func(
		_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator,
	) (caas.Broker, error) {
		c.Fatalf("machine recovery must not call environsNewK8s")
		return nil, nil
	})
	command := NewRecoverCommand()
	command.AgentConf = agentconf.NewAgentConf(fixture.dataDir)
	const bindAddress = "192.168.1.10"
	command.DqliteBindAddressResolver = func(
		_ context.Context, gotAddresses network.ProviderAddresses,
	) (string, error) {
		c.Check(gotAddresses, tc.DeepEquals, addresses)
		return bindAddress, nil
	}
	command.NewDqliteRunner = calls.runnerFactory(c, fixture, dqliteErr)
	return command
}

// writeStartedMarker writes the initialisation marker as a previous
// attempt with the given checksum would have left it.
func (s *recoveryMachineSuite) writeStartedMarker(c *tc.C, dataDir, checksum string) {
	s.writeMarker(c, dataDir, internalrecovery.StartedFile, checksum)
}

// writeMarker writes a recovery marker file with the given checksum.
func (s *recoveryMachineSuite) writeMarker(c *tc.C, dataDir, name, checksum string) {
	filename := filepath.Join(dataDir, name)
	c.Assert(os.MkdirAll(filepath.Dir(filename), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filename, []byte(checksum+"\n"), 0o600), tc.ErrorIsNil)
}

// writeRecoveryArchive creates a backup with its production manifest.
func writeRecoveryArchive(c *tc.C, origin corebackups.Origin, dumps []corebackups.DumpEntry, objects ...corebackups.ObjectEntry) (string, string) {
	dataFile := filepath.Join(c.MkDir(), "jujud")
	c.Assert(os.WriteFile(dataFile, []byte("agent binary"), 0o600), tc.ErrorIsNil)
	meta := corebackups.NewMetadata(clock.WallClock.Now())
	meta.Origin = origin
	meta.Controller = corebackups.ControllerMetadata{
		UUID: recoveryControllerUUID, MachineID: origin.Machine, HANodes: 1,
	}
	path, err := corebackups.Create(c.Context(), meta, corebackups.CreateArgs{
		DestinationDir: c.MkDir(),
		Clock:          clock.WallClock,
		FilesToBackUp:  []string{dataFile},
		DumpEntries:    dumps,
		DataDir:        filepath.Dir(dataFile),
		ObjectEntries:  objects,
	})
	c.Assert(err, tc.ErrorIsNil)
	return path, strings.TrimPrefix(meta.Checksum(), "sha256-")
}

func recoveryObjects() []corebackups.ObjectEntry {
	sum256 := sha256.Sum256([]byte(recoveryBlob))
	sum384 := sha512.Sum384([]byte(recoveryBlob))
	var objects []corebackups.ObjectEntry
	for _, namespace := range []string{coredatabase.ControllerNS, recoveryControllerModelUUID} {
		objects = append(objects, corebackups.ObjectEntry{
			Namespace: namespace,
			SHA256:    hex.EncodeToString(sum256[:]),
			SHA384:    hex.EncodeToString(sum384[:]),
			Size:      int64(len(recoveryBlob)),
			Source: func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(recoveryBlob)), nil
			},
		})
	}
	return objects
}

// minimalRecoveryDumps provides the preflight data for tests that stub Dqlite.
func minimalRecoveryDumps(cloudName, cloudType string, modelType coremodel.ModelType) []corebackups.DumpEntry {
	ctrl := fmt.Sprintf(`version: 4.1.0
payload:
  controller:
  - uuid: %s
    model_uuid: %s
    ca_cert: source-ca-cert
    ca_private_key: source-ca-key
    system_identity: source-system-identity
  cloud:
  - {uuid: cloud, name: %s, cloud_type_id: 1}
  cloud_type:
  - {id: 1, type: %s}
  model_type:
  - {id: 0, type: %s}
  model:
  - {uuid: %s, name: controller, cloud_uuid: cloud, model_type_id: 0}
`, recoveryControllerUUID, recoveryControllerModelUUID, cloudName, cloudType, modelType, recoveryControllerModelUUID)
	return []corebackups.DumpEntry{
		{Name: "controller.yaml", Reader: strings.NewReader(ctrl)},
		{Name: "models/" + recoveryControllerModelUUID + ".yaml", Reader: strings.NewReader("payload: {}\n")},
	}
}

// useLoopbackDqlite runs the command's replay with an ephemeral loopback port.
// The same node manager can reopen the replacement after the command exits.
func useLoopbackDqlite(c *tc.C, command *RecoverCommand) *database.NodeManager {
	mgr := newLoopbackNodeManager(c, command.DataDir())
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		return "127.0.0.1", nil
	}
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		cfg.NodeManager = mgr
		return newDqliteRunner(cfg)
	}
	return mgr
}

// newLoopbackNodeManager returns a real node manager that binds its
// Dqlite application to an ephemeral loopback port, keeping the node
// identity stable across the initialisation and readback sessions.
func newLoopbackNodeManager(c *tc.C, dataDir string) *database.NodeManager {
	// Dqlite derives its abstract TLS socket name from the initial node ID,
	// which is shared by concurrent test binaries even with distinct ports.
	c.Setenv("SNAP_INSTANCE_NAME", "juju-recovery-test-"+strconv.Itoa(os.Getpid()))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	c.Assert(err, tc.ErrorIsNil)
	port := listener.Addr().(*net.TCPAddr).Port
	c.Assert(listener.Close(), tc.ErrorIsNil)
	return database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              dataDir,
		DqlitePort:           port,
		CACert:               jujutesting.CACert,
		ControllerCert:       jujutesting.ServerCert,
		ControllerPrivateKey: jujutesting.ServerKey,
	}, loggertesting.WrapCheckLog(c), coredatabase.NoopSlowQueryLogger{})
}

// recoveryK8sSuite exercises the populated parameters path of recover-state
// for Kubernetes controller replacements.
type recoveryK8sSuite struct {
	testhelpers.IsolationSuite
}

func TestRecoveryK8sSuite(t *testing.T) {
	tc.Run(t, &recoveryK8sSuite{})
}

// TestRecoverK8sInitialisesReplacement checks that Kubernetes recovery creates
// agent.conf from the seeded template via ensureConfigFilesForK8s, opens the
// provider through environsNewK8s (never environsNewIAAS), runs Dqlite recovery
// with the resolved bind address, writes both start and completion markers, and
// is idempotent on rerun.
func (s *recoveryK8sSuite) TestRecoverK8sInitialisesReplacement(c *tc.C) {
	for _, tcIdentity := range []struct {
		name           string
		systemIdentity string
	}{
		{name: "empty system identity", systemIdentity: ""},
		{name: "archived system identity", systemIdentity: "provided-system-identity"},
	} {
		c.Logf("case: %s", tcIdentity.name)
		fixture := s.provisionK8sRecovery(c, tcIdentity.systemIdentity)
		calls := &recoverCalls{}
		var k8sOpenCalls int
		command := s.newK8sRecoverCommand(c, fixture, nil, calls, &k8sOpenCalls)

		err := command.Run(cmdtesting.Context(c))
		c.Assert(err, tc.ErrorIsNil)

		c.Check(k8sOpenCalls, tc.Equals, 1)
		c.Check(calls.dqliteRuns, tc.Equals, 1)
		c.Check(calls.bindAddress, tc.Equals, "192.168.1.10")
		c.Check(calls.controllerID, tc.Equals, agent.BootstrapControllerId)

		// ensureConfigFilesForK8s created controller-0/agent.conf from the
		// seeded template. Recovery rotates the password and keeps the identity.
		tag := names.NewControllerAgentTag(agent.BootstrapControllerId)
		stored, err := agent.ReadConfig(agent.ConfigPath(fixture.dataDir, tag))
		c.Assert(err, tc.ErrorIsNil)
		info, ok := stored.ControllerAgentInfo()
		c.Assert(ok, tc.IsTrue)
		c.Check(info.SystemIdentity, tc.Equals, tcIdentity.systemIdentity)
		apiInfo, ok := stored.APIInfo()
		c.Assert(ok, tc.IsTrue)
		c.Check(apiInfo.Password, tc.Not(tc.Equals), "agent-before")
		c.Check(apiInfo.Password, tc.Not(tc.Equals), "")

		if tcIdentity.systemIdentity != "" {
			identity, err := os.ReadFile(stored.SystemIdentityPath())
			c.Assert(err, tc.ErrorIsNil)
			c.Check(string(identity), tc.Equals, tcIdentity.systemIdentity)
		} else {
			_, statErr := os.Stat(stored.SystemIdentityPath())
			c.Check(statErr, tc.ErrorIs, os.ErrNotExist)
		}

		started, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(started), tc.Equals, fixture.checksum+"\n")
		initialised, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(initialised), tc.Equals, fixture.checksum+"\n")

		// A rerun after completion returns without reopening the provider or
		// replaying Dqlite.
		c.Assert(command.Run(cmdtesting.Context(c)), tc.ErrorIsNil)
		c.Check(k8sOpenCalls, tc.Equals, 1)
		c.Check(calls.dqliteRuns, tc.Equals, 1)
	}
}

func (s *recoveryK8sSuite) TestRecoverK8sRequiresOnePodDNSNameBeforeImport(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "")
	broker := &freshBootstrapBroker{cfg: fixture.modelConfig}
	s.PatchValue(&environsNewK8s, func(context.Context, environs.OpenParams, environs.CredentialInvalidator) (caas.Broker, error) {
		return broker, nil
	})
	command := NewRecoverCommand()
	command.AgentConf = agentconf.NewAgentConf(fixture.dataDir)
	for _, values := range [][]string{nil, {""}, {"10.0.0.1"}, {recoveryPodFQDN, "other.svc"}} {
		broker.addresses = network.NewMachineAddresses(values).AsProviderAddresses()
		err := command.Run(cmdtesting.Context(c))
		c.Check(err, tc.ErrorMatches, "expected one DNS name for the replacement controller pod")
	}
	_, err := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

func (s *recoveryK8sSuite) TestK8sReplacementPreflight(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "")
	broker := &recoveryK8sBroker{
		freshBootstrapBroker: freshBootstrapBroker{
			cfg: fixture.modelConfig, addresses: network.NewMachineAddresses([]string{recoveryPodFQDN}).AsProviderAddresses(),
		},
		c: c,
	}
	s.PatchValue(&environsNewK8s, func(context.Context, environs.OpenParams, environs.CredentialInvalidator) (caas.Broker, error) {
		return broker, nil
	})
	command := NewRecoverCommand()
	command.AgentConf = agentconf.NewAgentConf(fixture.dataDir)
	checkBeforeClaim := func(pattern string) {
		c.Helper()
		err := command.Run(cmdtesting.Context(c))
		c.Assert(err, tc.ErrorMatches, pattern)
		_, err = os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
		c.Assert(err, tc.ErrorIs, os.ErrNotExist)
	}
	broker.serviceErr = errors.New("unavailable")
	checkBeforeClaim("getting replacement controller API Service: unavailable")
	broker.serviceErr = nil
	checkBeforeClaim("replacement controller API Service has not been provisioned")
	broker.service = &caas.Service{}
	checkBeforeClaim("replacement controller API Service has not been provisioned")
	broker.service.Id = "replacement-service"

	nonceFile := filepath.Join(fixture.dataDir, cloudconfig.NonceFile)
	c.Assert(os.Remove(nonceFile), tc.ErrorIsNil)
	checkBeforeClaim("reading replacement controller introduction nonce: .*")
	c.Assert(os.WriteFile(nonceFile, nil, 0600), tc.ErrorIsNil)
	checkBeforeClaim("missing replacement controller introduction nonce")
	c.Setenv(k8sconstants.EnvJujuK8sApplicationPassword, "")
	checkBeforeClaim("missing or invalid replacement controller unit or application password")
}

func (s *recoveryK8sSuite) TestRecoverK8sReplaysServiceNetwork(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "", exportRecoveryDumps(c, coremodel.CAAS, nil)...)
	var k8sOpenCalls int
	command := s.newK8sRecoverCommand(c, fixture, nil, &recoverCalls{}, &k8sOpenCalls)
	mgr := useLoopbackDqlite(c, command)

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(k8sOpenCalls, tc.Equals, 1)
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsTrue)

	var address, podFQDN string
	var statuses, ports int
	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			ctrl, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			c.Assert(err, tc.ErrorIsNil)
			users := recoveryUsers(ctrl)
			_, err = users.GetUserByAuth(ctx, user.AdminUserName, auth.NewPassword(fixture.agentConfig.OldPassword()))
			c.Assert(err, tc.ErrorIsNil)
			_, err = users.GetUserByAuth(ctx, user.AdminUserName, auth.NewPassword("archived-password"))
			c.Assert(err, tc.ErrorIs, accesserrors.UserUnauthorized)

			controllerModel, err := session.OpenDatabase(ctx, recoveryControllerModelUUID, schema.ModelDDL())
			c.Assert(err, tc.ErrorIsNil)
			passwords := recoveryAgentPasswords(ctrl, controllerModel)
			checkRecoveredAgentLogin(c, passwords, fixture.dataDir, names.NewControllerAgentTag("0"))
			checkRecoveredAgentLogin(c, passwords, fixture.dataDir, names.NewUnitTag("controller/0"))
			authenticator := authentication.NewAgentAuthenticatorGetter(passwords, loggertesting.WrapCheckLog(c)).Authenticator()
			tag := names.NewApplicationTag("controller")
			got, err := authenticator.Authenticate(ctx, authentication.AuthParams{
				AuthTag: tag, Credentials: os.Getenv(k8sconstants.EnvJujuK8sApplicationPassword),
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(got, tc.Equals, tag)
			valid, err := passwords.ValidateControllerNodeNonce(ctx, "0", "replacement-nonce")
			c.Assert(err, tc.ErrorIsNil)
			c.Check(valid, tc.IsTrue)
			valid, err = passwords.ValidateControllerNodeNonce(ctx, "0", "archived-nonce")
			c.Assert(err, tc.ErrorIsNil)
			c.Check(valid, tc.IsFalse)
			st := networkstate.NewState(func(context.Context) (coredatabase.TxnRunner, error) {
				return controllerModel, nil
			}, loggertesting.WrapCheckLog(c))
			networks := networkservice.NewService(st, loggertesting.WrapCheckLog(c))
			selection, err := networks.GetControllerClientAddresses(ctx, []coreunit.Name{"controller/0"})
			c.Assert(err, tc.ErrorIsNil)
			c.Assert(selection.Shared, tc.HasLen, 1)
			c.Check(selection.Shared[0].Value, tc.Equals, "10.152.183.99")
			var podID, serviceID string
			err = controllerModel.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT kp.provider_id, ks.provider_id FROM k8s_pod AS kp
JOIN unit AS u ON u.uuid = kp.unit_uuid
JOIN k8s_service AS ks ON ks.application_uuid = u.application_uuid
WHERE u.name = 'controller/0'`).Scan(&podID, &serviceID)
			})
			c.Assert(err, tc.ErrorIsNil)
			c.Check(podID, tc.Equals, "controller-0")
			c.Check(serviceID, tc.Equals, "replacement-service")
			err = controllerModel.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT fa.address FROM fqdn_address AS fa
JOIN net_node_fqdn_address AS nnfa ON nnfa.address_uuid = fa.uuid
JOIN unit AS u ON u.net_node_uuid = nnfa.net_node_uuid
WHERE u.name = 'controller/0'`).Scan(&podFQDN)
			})
			c.Assert(err, tc.ErrorIsNil)
			model, err := session.OpenDatabase(ctx, recoveryWorkloadModelUUID, schema.ModelDDL())
			c.Assert(err, tc.ErrorIsNil)
			return model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT address_value, (SELECT COUNT(*) FROM k8s_pod_status), (SELECT COUNT(*) FROM k8s_pod_port)
FROM v_unit_relation_network WHERE unit_uuid = 'unit'`).Scan(&address, &statuses, &ports)
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(podFQDN, tc.Equals, recoveryPodFQDN)
	c.Check(address, tc.Equals, "10.152.183.42/32")
	c.Check(statuses, tc.Equals, 0)
	c.Check(ports, tc.Equals, 0)
}

// TestRecoverK8sDqliteFailureRefusesReplay checks that a Kubernetes Dqlite
// failure leaves initialisation-started behind without completion, and a
// restart refuses replay before opening the provider or touching Dqlite again.
func (s *recoveryK8sSuite) TestRecoverK8sDqliteFailureRefusesReplay(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "")
	expected := errors.New("dqlite failed")
	calls := &recoverCalls{}
	var k8sOpenCalls int
	command := s.newK8sRecoverCommand(c, fixture, expected, calls, &k8sOpenCalls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorIs, expected)
	c.Check(k8sOpenCalls, tc.Equals, 1)
	c.Check(calls.dqliteRuns, tc.Equals, 1)

	started, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(started), tc.Equals, fixture.checksum+"\n")
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Check(statErr, tc.ErrorIs, os.ErrNotExist)

	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"recovery initialisation was already started; provision a new replacement")
	c.Check(k8sOpenCalls, tc.Equals, 1)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

// TestRecoverK8sCompletionMarkerFailureRefusesReplay checks the Kubernetes
// variant of the post-Dqlite window: a completion-marker write failure
// propagates, leaves no completion marker behind, and a restart is refused
// without reopening the provider or invoking Dqlite again.
func (s *recoveryK8sSuite) TestRecoverK8sCompletionMarkerFailureRefusesReplay(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "")
	calls := &recoverCalls{}
	var k8sOpenCalls int
	command := s.newK8sRecoverCommand(c, fixture, nil, calls, &k8sOpenCalls)
	markerPath := filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile)
	afterDqliteRun(command, func() error {
		return os.Mkdir(markerPath, 0o700)
	})

	err := command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIs, os.ErrExist)
	c.Check(k8sOpenCalls, tc.Equals, 1)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, err = os.Stat(filepath.Join(fixture.dataDir, "recovery", "staging"))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	c.Assert(os.Remove(markerPath), tc.ErrorIsNil)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches,
		"recovery initialisation was already started; provision a new replacement")
	c.Check(k8sOpenCalls, tc.Equals, 1)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
}

// TestRecoverK8sMissingTemplateFailsBeforeClaim checks that a missing seeded
// template fails before the provider is opened or the start claim is written.
func (s *recoveryK8sSuite) TestRecoverK8sMissingTemplateFailsBeforeClaim(c *tc.C) {
	fixture := s.provisionK8sRecovery(c, "")
	template := filepath.Join(
		agent.Dir(fixture.dataDir, names.NewControllerAgentTag(agent.BootstrapControllerId)),
		k8sconstants.TemplateFileNameAgentConf,
	)
	c.Assert(os.Remove(template), tc.ErrorIsNil)

	calls := &recoverCalls{}
	var k8sOpenCalls int
	command := s.newK8sRecoverCommand(c, fixture, nil, calls, &k8sOpenCalls)

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	c.Check(k8sOpenCalls, tc.Equals, 0)
	c.Check(calls.dqliteRuns, tc.Equals, 0)
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
	c.Check(statErr, tc.ErrorIs, os.ErrNotExist)
	_, statErr = os.Stat(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Check(statErr, tc.ErrorIs, os.ErrNotExist)
}

// provisionK8sRecovery creates a replacement Kubernetes controller data
// directory holding slim recovery parameters alongside bootstrap-params, a
// valid Kubernetes backup archive, and controller-0's seeded
// template-agent.conf (with no agent.conf yet).
func (s *recoveryK8sSuite) provisionK8sRecovery(c *tc.C, systemIdentity string, dumps ...corebackups.DumpEntry) recoveryFixture {
	if len(dumps) == 0 {
		dumps = minimalRecoveryDumps("test-k8s", cloud.CloudTypeKubernetes, coremodel.CAAS)
	}
	archivePath, checksum := writeRecoveryArchive(c, corebackups.Origin{
		Model: recoveryControllerModelUUID, Machine: agent.BootstrapControllerId, Version: jujuversion.Current,
		Hostname: "controller-0", Arch: "amd64",
	}, dumps)

	dataDir := c.MkDir()
	modelConfig := jujutesting.CustomModelConfig(c, jujutesting.Attrs{
		"name": "controller", "uuid": recoveryControllerModelUUID, "type": cloud.CloudTypeKubernetes,
		"agent-version": jujuversion.Current.String(),
	})
	node := instancecfg.StateInitializationParams{
		RecoveryMode:          true,
		AgentVersion:          jujuversion.Current,
		ControllerConfig:      jujutesting.FakeControllerConfig(),
		ControllerModelConfig: modelConfig,
		ControllerCloud: cloud.Cloud{
			Name: "test-k8s", Type: cloud.CloudTypeKubernetes, AuthTypes: cloud.AuthTypes{cloud.EmptyAuthType},
		},
	}
	node.ControllerConfig[controller.ControllerUUIDKey] = recoveryControllerUUID
	bootstrapData, err := node.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(
		os.WriteFile(filepath.Join(dataDir, cloudconfig.FileNameBootstrapParams), bootstrapData, 0o600),
		tc.ErrorIsNil,
	)

	params := internalrecovery.Params{
		ArchivePath:  archivePath,
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		ControllerID: agent.BootstrapControllerId,
	}
	paramsData, err := params.MarshalWithoutNode()
	c.Assert(err, tc.ErrorIsNil)
	paramsPath := filepath.Join(dataDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsPath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsPath, paramsData, 0o600), tc.ErrorIsNil)

	tag := names.NewControllerAgentTag(agent.BootstrapControllerId)
	cfg, err := agent.NewStateMachineConfig(agent.AgentConfigParams{
		Paths:             agent.Paths{DataDir: dataDir},
		Tag:               tag,
		UpgradedToVersion: jujuversion.Current, Password: "bootstrap-secret",
		Controller: names.NewControllerTag(recoveryControllerUUID), Model: names.NewModelTag(recoveryControllerModelUUID),
		APIAddresses: []string{"127.0.0.1:17070"}, CACert: jujutesting.CACert,
	}, controller.ControllerAgentInfo{
		Cert: jujutesting.ServerCert, PrivateKey: jujutesting.ServerKey,
		CAPrivateKey: jujutesting.CAKey, APIPort: 17070, SystemIdentity: systemIdentity,
	})
	c.Assert(err, tc.ErrorIsNil)
	cfg.SetPassword("agent-before")
	templateData, err := cfg.Render()
	c.Assert(err, tc.ErrorIsNil)
	templatePath := filepath.Join(agent.Dir(dataDir, tag), k8sconstants.TemplateFileNameAgentConf)
	c.Assert(os.MkdirAll(filepath.Dir(templatePath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(templatePath, templateData, 0o600), tc.ErrorIsNil)

	apiInfo, ok := cfg.APIInfo()
	c.Assert(ok, tc.IsTrue)
	pod := podcfg.ControllerPodConfig{
		DataDir: dataDir, ControllerId: "0", JujuVersion: jujuversion.Current,
		ControllerTag: cfg.Controller(), APIInfo: apiInfo, Bootstrap: &podcfg.BootstrapConfig{},
	}
	pod.Bootstrap.ControllerAgentInfo.APIPort = 17070
	unitConfig, err := pod.UnitAgentConfig()
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(unitConfig.Write(), tc.ErrorIsNil)
	unitAPI, ok := unitConfig.APIInfo()
	c.Assert(ok, tc.IsTrue)
	c.Setenv(k8sconstants.EnvJujuK8sUnitPassword, unitAPI.Password)
	c.Setenv(k8sconstants.EnvJujuK8sApplicationPassword, "replacement-controller-application-secret")
	c.Assert(os.WriteFile(filepath.Join(dataDir, cloudconfig.NonceFile), []byte("replacement-nonce\n"), 0600), tc.ErrorIsNil)

	return recoveryFixture{
		dataDir:     dataDir,
		agentConfig: cfg,
		modelConfig: modelConfig,
		checksum:    checksum,
	}
}

// newK8sRecoverCommand returns a RecoverCommand configured for Kubernetes
// recovery, asserting that environsNewK8s is called and environsNewIAAS is not.
func (s *recoveryK8sSuite) newK8sRecoverCommand(
	c *tc.C, fixture recoveryFixture, dqliteErr error, calls *recoverCalls, k8sOpenCalls *int,
) *RecoverCommand {
	addresses := network.NewMachineAddresses([]string{recoveryPodFQDN}, network.WithScope(network.ScopeCloudLocal)).AsProviderAddresses()
	s.PatchValue(&environsNewIAAS, func(
		_ context.Context, _ environs.OpenParams, _ environs.CredentialInvalidator,
	) (environs.Environ, error) {
		c.Fatalf("Kubernetes recovery must not call environsNewIAAS")
		return nil, nil
	})
	s.PatchValue(&environsNewK8s, func(
		_ context.Context, args environs.OpenParams, _ environs.CredentialInvalidator,
	) (caas.Broker, error) {
		*k8sOpenCalls++
		c.Check(args.Cloud.IsControllerCloud, tc.IsTrue)
		c.Check(args.ControllerUUID, tc.Equals, recoveryControllerUUID)
		return &recoveryK8sBroker{
			freshBootstrapBroker: freshBootstrapBroker{cfg: fixture.modelConfig, addresses: addresses},
			c:                    c,
			service: &caas.Service{
				Id:        "replacement-service",
				Addresses: network.NewMachineAddresses([]string{"10.152.183.99"}, network.WithScope(network.ScopeCloudLocal)).AsProviderAddresses(),
			},
		}, nil
	})
	command := NewRecoverCommand()
	command.AgentConf = agentconf.NewAgentConf(fixture.dataDir)
	const bindAddress = "192.168.1.10"
	command.DqliteBindAddressResolver = func(
		_ context.Context, gotAddresses network.ProviderAddresses,
	) (string, error) {
		c.Check(gotAddresses, tc.DeepEquals, addresses)
		return bindAddress, nil
	}
	command.NewDqliteRunner = calls.runnerFactory(c, fixture, dqliteErr)
	return command
}

type recoveryK8sBroker struct {
	freshBootstrapBroker
	c          *tc.C
	service    *caas.Service
	serviceErr error
}

func (b *recoveryK8sBroker) GetService(_ context.Context, appName string, includeClusterIP bool) (*caas.Service, error) {
	b.c.Check(appName, tc.Equals, "controller")
	b.c.Check(includeClusterIP, tc.IsTrue)
	return b.service, b.serviceErr
}

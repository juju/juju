// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/caas"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	"github.com/juju/juju/controller"
	corebackups "github.com/juju/juju/core/backups"
	coredatabase "github.com/juju/juju/core/database"
	corelogger "github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	jujuversion "github.com/juju/juju/core/version"
	exportservice "github.com/juju/juju/domain/export/service"
	controllerexport "github.com/juju/juju/domain/export/state/controller"
	modelexport "github.com/juju/juju/domain/export/state/model"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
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
	recoveryBlob        = "archived object"
	recoveryBindAddress = "127.0.0.1"

	// recoveryArchivedMachine is the logical machine identity the fixture
	// archive records. It is deliberately not the bootstrap machine: the
	// tests read the machine-7 configuration and the machine-7 controller
	// node row, so a hardcoded bootstrap identity cannot pass them.
	recoveryArchivedMachine = "7"

	// recoveryControllerUUID is the fixture archive's source controller.
	recoveryControllerUUID = "c0ffee00-1111-2222-3333-444455556666"

	// recoveryControllerModelUUID is the fixture archive's controller
	// model.
	recoveryControllerModelUUID = "c0ffee00-aaaa-2222-3333-444455556666"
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
	c.Check(calls.machineName, tc.Equals, recoveryArchivedMachine)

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
	c.Check(calls.machineName, tc.Equals, recoveryArchivedMachine)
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

func (s *recoveryMachineSuite) TestCancellationAfterReplayWritesCompletionMarker(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	ctx := cmdtesting.Context(c)
	replayCtx, cancel := context.WithCancel(ctx.Context)
	defer cancel()
	ctx.Context = replayCtx
	command.RecoverDqlite = func(
		context.Context, database.BootstrapNodeManager, string, string, corelogger.Logger, database.ReplayFunc,
	) error {
		cancel()
		return nil
	}

	err := command.Run(ctx)
	c.Assert(err, tc.ErrorIsNil)
	initialised, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialised, tc.IsTrue)
}

func (s *recoveryMachineSuite) TestPasswordWriteFailureLeavesImportIncomplete(c *tc.C) {
	fixture := s.provisionRecovery(c, nil)
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	command.RecoverDqlite = func(
		context.Context, database.BootstrapNodeManager, string, string, corelogger.Logger, database.ReplayFunc,
	) error {
		// Make the agent config unwritable after it has been read.
		path := agent.ConfigPath(fixture.dataDir, names.NewMachineTag(recoveryArchivedMachine))
		c.Assert(os.Remove(path), tc.ErrorIsNil)
		return os.Mkdir(path, 0o700)
	}
	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "cannot write agent config: .*")
	complete, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(complete, tc.IsFalse)
	err = command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery initialisation was already started; provision a new replacement")
}

// TestRecoverMachineCompletionMarkerFailureRefusesReplay checks the window
// after successful Dqlite work: a completion-marker write failure propagates,
// leaves no completion marker behind, and a rerun is refused without
// invoking Dqlite again.
func (s *recoveryMachineSuite) TestRecoverMachineCompletionMarkerFailureRefusesReplay(c *tc.C) {
	if os.Getuid() == 0 {
		c.Skip("root ignores directory permissions")
	}
	fixture := s.provisionRecovery(c, nil)
	calls := &recoverCalls{}
	command := s.newRecoverCommand(c, fixture, nil, calls)
	recoveryDir := filepath.Dir(filepath.Join(fixture.dataDir, internalrecovery.ParamsFile))
	inner := command.RecoverDqlite
	command.RecoverDqlite = func(
		ctx context.Context, mgr database.BootstrapNodeManager,
		bindAddress, machineName string, logger corelogger.Logger, replay database.ReplayFunc,
	) error {
		c.Assert(inner(ctx, mgr, bindAddress, machineName, logger, replay), tc.ErrorIsNil)
		// Dqlite succeeded; make the completion-marker write fail by
		// removing the recovery directory's write permission.
		c.Assert(os.Chmod(recoveryDir, 0o500), tc.ErrorIsNil)
		return nil
	}

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "writing recovery marker:.*permission denied")
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Check(errors.Is(statErr, os.ErrNotExist), tc.IsTrue)

	// Restore writability and rerun: the retained start claim means Dqlite
	// is never replayed against the initialised database.
	c.Assert(os.Chmod(recoveryDir, 0o700), tc.ErrorIsNil)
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
	c.Check(err, tc.ErrorMatches, "recovery marker belongs to another archive")
	c.Check(calls.dqliteRuns, tc.Equals, 0)

	initFixture := s.provisionRecovery(c, nil)
	s.writeMarker(c, initFixture.dataDir, internalrecovery.InitialisedFile, "another-attempt-checksum")
	initCalls := &recoverCalls{}
	initCmd := s.newRecoverCommand(c, initFixture, nil, initCalls)
	err = initCmd.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "recovery marker belongs to another archive")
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
		setup.metadataVersion = "3.43.1"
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

// The archive is produced by the same services and YAML encoder as backup.
func (s *recoveryMachineSuite) TestRecoverMachineReplaysArchivedDatabases(c *tc.C) {
	c.Setenv("SNAP_INSTANCE_NAME", "juju-recovery-test-"+strconv.Itoa(os.Getpid()))
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.controllerDump, setup.modelDump = s.exportDatabaseDumps(c)
		setup.filesArchive = recoveryObjectArchive(c, recoveryBlob)
	})
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)

	mgr := newLoopbackNodeManager(c, fixture.dataDir)
	command := s.newDqliteRecoverCommand(c, fixture, mgr, params.ArchivePath)
	err = command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorIsNil)
	completed, err := internalrecovery.HasMarker(fixture.dataDir, internalrecovery.InitialisedFile, fixture.checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsTrue)

	var controllerUUID, modelUUID, nodeMachine, instanceID, adminHash string
	var adminSalt []byte
	var controllerPlacement, modelPlacement string
	err = database.WithDqlite(c.Context(), mgr, recoveryBindAddress, loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			ctrl, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return err
			}
			err = ctrl.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx,
					`SELECT c.uuid, n.controller_id, p.password_hash, p.password_salt, osp.node_id
FROM controller AS c, controller_node AS n, object_store_placement AS osp, user_password AS p
JOIN user AS u ON u.uuid = p.user_uuid WHERE u.name = 'admin'`,
				).Scan(&controllerUUID, &nodeMachine, &adminHash, &adminSalt, &controllerPlacement)
			})
			if err != nil {
				return err
			}
			model, err := session.OpenDatabase(ctx, recoveryControllerModelUUID, schema.ModelDDL())
			if err != nil {
				return err
			}
			return model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT m.uuid, i.instance_id, osp.node_id FROM model AS m, object_store_placement AS osp, machine_cloud_instance AS i
JOIN machine AS machine ON machine.uuid = i.machine_uuid WHERE machine.name = ?`, recoveryArchivedMachine).Scan(&modelUUID, &instanceID, &modelPlacement)
			})
		})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(controllerUUID, tc.Equals, recoveryControllerUUID)
	c.Check(nodeMachine, tc.Equals, recoveryArchivedMachine)
	c.Check(modelUUID, tc.Equals, recoveryControllerModelUUID)
	c.Check(instanceID, tc.Equals, string(params.Node.BootstrapMachineInstanceId))
	expectedHash, err := auth.HashPassword(auth.NewPassword(fixture.agentConfig.OldPassword()), adminSalt)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(adminHash, tc.Equals, expectedHash)
	c.Check(controllerPlacement, tc.Equals, recoveryArchivedMachine)
	c.Check(modelPlacement, tc.Equals, recoveryArchivedMachine)
	sum := sha512.Sum384([]byte(recoveryBlob))
	for _, ns := range []string{coredatabase.ControllerNS, recoveryControllerModelUUID} {
		data, err := os.ReadFile(filepath.Join(fixture.dataDir, "objectstore", ns, hex.EncodeToString(sum[:])))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(data), tc.Equals, recoveryBlob)
	}
}

func (s *recoveryMachineSuite) TestCorruptObjectLeavesImportIncomplete(c *tc.C) {
	c.Setenv("SNAP_INSTANCE_NAME", "juju-recovery-test-"+strconv.Itoa(os.Getpid()))
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.controllerDump, setup.modelDump = s.exportDatabaseDumps(c)
		setup.filesArchive = recoveryObjectArchive(c, strings.ToUpper(recoveryBlob))
	})
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)
	mgr := newLoopbackNodeManager(c, fixture.dataDir)
	command := s.newDqliteRecoverCommand(c, fixture, mgr, params.ArchivePath)
	err = command.Run(cmdtesting.Context(c))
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

func (s *recoveryMachineSuite) TestModelPlacementFailureLeavesImportIncomplete(c *tc.C) {
	c.Setenv("SNAP_INSTANCE_NAME", "juju-recovery-test-"+strconv.Itoa(os.Getpid()))
	fixture := s.provisionRecovery(c, func(setup *recoverySetup) {
		setup.controllerDump, setup.modelDump = s.exportDatabaseDumps(c)
		setup.filesArchive = recoveryObjectArchive(c, recoveryBlob)
	})
	params, err := internalrecovery.ReadParams(fixture.dataDir)
	c.Assert(err, tc.ErrorIsNil)
	mgr := newLoopbackNodeManager(c, fixture.dataDir)
	command := s.newDqliteRecoverCommand(c, fixture, mgr, params.ArchivePath)
	initialise := command.RecoverDqlite
	command.RecoverDqlite = func(ctx context.Context, nodeManager database.BootstrapNodeManager,
		bindAddress, machineName string, log corelogger.Logger, replay database.ReplayFunc,
	) error {
		return initialise(ctx, nodeManager, bindAddress, machineName, log,
			func(ctx context.Context, session *database.DqliteSession, controller *txn.RecoveryRunner) error {
				// Fail the model's placement write after the controller's
				// placement transaction has committed.
				err := session.WithRecoveryModelDatabase(ctx, recoveryControllerModelUUID, func(model *txn.RecoveryRunner) error {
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
	}

	err = command.Run(cmdtesting.Context(c))
	c.Assert(err, tc.ErrorMatches, ".*model placement rejected.*")

	var controllerPlacement string
	var modelPlacementCount int
	err = database.WithDqlite(c.Context(), mgr, recoveryBindAddress, loggertesting.WrapCheckLog(c),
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

func (s *recoveryMachineSuite) newDqliteRecoverCommand(c *tc.C, fixture recoveryFixture, mgr *database.NodeManager, archivePath string) *RecoverCommand {
	command := s.newRecoverCommand(c, fixture, nil, &recoverCalls{})
	stagingPattern := filepath.Join(fixture.dataDir, "juju-recovery-dump-*")
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		dirs, err := filepath.Glob(stagingPattern)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(dirs, tc.HasLen, 1)
		// Once validation has finished, replay should need only the staged
		// copy on the target filesystem.
		return recoveryBindAddress, os.Remove(archivePath)
	}
	c.Cleanup(func() {
		dirs, err := filepath.Glob(stagingPattern)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(dirs, tc.HasLen, 0)
	})
	initialise := NewRecoverCommand().RecoverDqlite
	command.RecoverDqlite = func(ctx context.Context, _ database.BootstrapNodeManager,
		bindAddress, machineName string, log corelogger.Logger, replay database.ReplayFunc,
	) error {
		return initialise(ctx, mgr, bindAddress, machineName, log, replay)
	}
	return command
}

func (s *recoveryMachineSuite) exportDatabaseDumps(c *tc.C) ([]byte, []byte) {
	var ctrlDump, modelDump bytes.Buffer
	err := database.BootstrapDqlite(c.Context(), newLoopbackNodeManager(c, c.MkDir()),
		"127.0.0.1", recoveryControllerModelUUID, loggertesting.WrapCheckLog(c),
		func(ctx context.Context, ctrl, model coredatabase.TxnRunner) error {
			err := ctrl.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `
INSERT INTO controller (uuid, model_uuid, target_version, ca_cert, ca_private_key, system_identity)
VALUES (?, ?, ?, 'source-ca-cert', 'source-ca-key', 'source-system-identity')`,
					recoveryControllerUUID, recoveryControllerModelUUID, jujuversion.Current.String())
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
VALUES ('cloud-lxd', 'lxd', 1, '', false)`)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
VALUES ('admin-uuid', 'admin', 'Admin', false, false, 'admin-uuid', CURRENT_TIMESTAMP)`)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
INSERT INTO model (uuid, activated, cloud_uuid, model_type_id, life_id, name, qualifier)
VALUES (?, true, 'cloud-lxd', 0, 0, 'controller', 'admin')`, recoveryControllerModelUUID)
				return err
			})
			if err != nil {
				return err
			}
			err = model.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, is_controller_model)
VALUES (?, ?, 'controller', 'admin', 'iaas', 'lxd', 'lxd', true)`, recoveryControllerModelUUID, recoveryControllerUUID)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO net_node (uuid) VALUES ('source-node')"); err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
INSERT INTO machine (uuid, name, net_node_uuid, life_id) VALUES ('source-machine', ?, 'source-node', 0)`, recoveryArchivedMachine)
				if err != nil {
					return err
				}
				_, err = tx.ExecContext(ctx, `
INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id) VALUES ('source-machine', 0, 'old-instance')`)
				return err
			})
			if err != nil {
				return err
			}
			sum256 := sha256.Sum256([]byte(recoveryBlob))
			sum384 := sha512.Sum384([]byte(recoveryBlob))
			for _, runner := range []coredatabase.TxnRunner{ctrl, model} {
				err := runner.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES ('blob', ?, ?, ?)`,
						hex.EncodeToString(sum256[:]), hex.EncodeToString(sum384[:]), len(recoveryBlob))
					if err != nil {
						return err
					}
					_, err = tx.ExecContext(ctx, `
INSERT INTO object_store_placement (uuid, node_id) VALUES ('blob', 'source-node')`)
					return err
				})
				if err != nil {
					return err
				}
			}
			controllerService := exportservice.NewControllerService(controllerexport.NewState(
				func(context.Context) (coredatabase.TxnRunner, error) { return ctrl, nil }))
			modelService := exportservice.NewService(modelexport.NewState(
				func(context.Context) (coredatabase.TxnRunner, error) { return model, nil }), exportservice.ControllerInfoState{})
			controllerExport, err := controllerService.Export(ctx)
			if err != nil {
				return err
			}
			modelExport, err := modelService.Export(ctx)
			if err != nil {
				return err
			}
			if err := corebackups.YAMLDump(controllerExport)(ctx, &ctrlDump); err != nil {
				return err
			}
			return corebackups.YAMLDump(modelExport)(ctx, &modelDump)
		})
	c.Assert(err, tc.ErrorIsNil)
	return ctrlDump.Bytes(), modelDump.Bytes()
}

// TestRecoverDqliteAddsNodeRowWithoutSeeding checks recoverDqlite against
// a real Dqlite node: the controller node row survives the initialisation
// session and is readable from a fresh one, and no fresh bootstrap
// seeding lands in the database.
func (s *recoveryMachineSuite) TestRecoverDqliteAddsNodeRowWithoutSeeding(c *tc.C) {
	// go-dqlite derives its abstract TLS socket name from the initial node
	// ID, which is fixed even when the TCP port and data dir are unique.
	// Isolate it from Dqlite sessions in concurrently running test binaries.
	c.Setenv("SNAP_INSTANCE_NAME", "juju-recovery-test-"+strconv.Itoa(os.Getpid()))
	dataDir := c.MkDir()
	mgr := newLoopbackNodeManager(c, dataDir)
	logger := loggertesting.WrapCheckLog(c)
	const bindAddress = "127.0.0.1"
	nodeAtReplay := sqlair.M{}
	nodeQuery := sqlair.MustPrepare("SELECT controller_id AS &M.controller_id FROM controller_node", sqlair.M{})
	err := NewRecoverCommand().RecoverDqlite(c.Context(), mgr, bindAddress, recoveryArchivedMachine, logger,
		func(ctx context.Context, _ *database.DqliteSession, controller *txn.RecoveryRunner) error {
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
	modelUUID                 string
	controllerDump, modelDump []byte
	filesArchive              []byte

	// metadataVersion is the agent version the archive metadata records.
	// It defaults to the running version: recovery is exact-version only.
	metadataVersion string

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
	dqliteRuns  int
	bindAddress string
	machineName string
}

// provisionRecovery provisions a machine replacement data directory:
// populated recovery parameters referencing a valid archive, the
// bootstrap parameters delivered with the instance, and the archived
// agent configuration of machine 7.
func (s *recoveryMachineSuite) provisionRecovery(
	c *tc.C, setup func(*recoverySetup),
) recoveryFixture {
	stored := recoverySetup{
		metadataVersion: jujuversion.Current.String(),
		modelUUID:       recoveryControllerModelUUID,
		controllerDump:  []byte(recoveryControllerDump()),
		modelDump:       []byte("payload: {}\n"),
	}
	if setup != nil {
		setup(&stored)
	}
	archivePath, checksum := s.writeRecoveryArchive(c, stored)

	dataDir := c.MkDir()
	modelUUID := stored.modelUUID
	modelConfig := jujutesting.CustomModelConfig(c, jujutesting.Attrs{
		"name": "controller", "uuid": modelUUID, "type": "dummy",
		"agent-version": jujuversion.Current.String(),
	})
	node := instancecfg.StateInitializationParams{
		RecoveryMode:               true,
		BootstrapMachineInstanceId: "replacement-instance",
		AgentVersion:               jujuversion.Current,
		ControllerConfig:           jujutesting.FakeControllerConfig(),
		ControllerModelConfig:      modelConfig,
		ControllerCloud: cloud.Cloud{
			Name: "test-cloud", Type: "dummy", AuthTypes: cloud.AuthTypes{cloud.EmptyAuthType},
		},
	}
	bootstrapParamsData, err := node.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	err = os.WriteFile(filepath.Join(dataDir, cloudconfig.FileNameBootstrapParams), bootstrapParamsData, 0600)
	c.Assert(err, tc.ErrorIsNil)

	params := internalrecovery.Params{
		ArchivePath:  archivePath,
		SHA256:       checksum,
		AgentVersion: jujuversion.Current,
		MachineName:  recoveryArchivedMachine,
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
		UpgradedToVersion: jujuversion.Current, Password: "bootstrap-secret",
		Controller: jujutesting.ControllerTag, Model: names.NewModelTag(modelUUID),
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
// initialiser records the inputs recoverDqlite would receive and returns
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
		c.Check(args.ControllerUUID, tc.Equals, jujutesting.ControllerTag.Id())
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
	command.RecoverDqlite = func(
		_ context.Context, _ database.BootstrapNodeManager,
		gotBindAddress, gotMachineName string, _ corelogger.Logger,
		_ database.ReplayFunc,
	) error {
		calls.dqliteRuns++
		calls.bindAddress = gotBindAddress
		calls.machineName = gotMachineName
		// The exclusive claim precedes the Dqlite work: the marker is
		// already on disk when initialisation starts.
		marker, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(marker), tc.Equals, fixture.checksum+"\n")
		return dqliteErr
	}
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

// writeRecoveryArchive writes a minimal valid recovery archive whose
// metadata and dumps come from setup, and returns its path and checksum.
func (s *recoveryMachineSuite) writeRecoveryArchive(c *tc.C, setup recoverySetup) (string, string) {
	if setup.filesArchive == nil {
		setup.filesArchive = emptyRecoveryFilesArchive(c)
	}
	files := map[string][]byte{
		"juju-backup/metadata.json":                                        []byte(recoveryMetadataJSON(setup.metadataVersion)),
		"juju-backup/dump/controller.yaml":                                 setup.controllerDump,
		"juju-backup/dump/models/" + recoveryControllerModelUUID + ".yaml": setup.modelDump,
		"juju-backup/root.tar":                                             setup.filesArchive,
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := files[name]
		hdr := &tar.Header{
			Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg,
		}
		c.Assert(tw.WriteHeader(hdr), tc.ErrorIsNil)
		_, err := tw.Write(data)
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(tw.Close(), tc.ErrorIsNil)
	c.Assert(gz.Close(), tc.ErrorIsNil)

	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	path := filepath.Join(c.MkDir(), "archive.tar.gz")
	c.Assert(os.WriteFile(path, archive, 0o600), tc.ErrorIsNil)
	return path, hex.EncodeToString(sum[:])
}

func emptyRecoveryFilesArchive(c *tc.C) []byte {
	var buf bytes.Buffer
	c.Assert(tar.NewWriter(&buf).Close(), tc.ErrorIsNil)
	return buf.Bytes()
}

func recoveryObjectArchive(c *tc.C, modelBlob string) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	sum := sha512.Sum384([]byte(recoveryBlob))
	for _, entry := range []struct{ namespace, data string }{
		{coredatabase.ControllerNS, recoveryBlob}, {recoveryControllerModelUUID, modelBlob},
	} {
		hdr := tar.Header{
			Name: filepath.Join("var/lib/juju/objectstore", entry.namespace, hex.EncodeToString(sum[:])),
			Mode: 0o600, Size: int64(len(entry.data)), Typeflag: tar.TypeReg,
		}
		c.Assert(tw.WriteHeader(&hdr), tc.ErrorIsNil)
		_, err := tw.Write([]byte(entry.data))
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(tw.Close(), tc.ErrorIsNil)
	return buf.Bytes()
}

// recoveryMetadataJSON renders the archive's provenance record for the
// given agent version.
func recoveryMetadataJSON(agentVersion string) string {
	return `{` +
		`"ID":"20260930-120000.aabb-ccdd-eeff",` +
		`"FormatVersion":2,` +
		`"Checksum":"abc",` +
		`"ChecksumFormat":"SHA-256",` +
		`"Size":10,` +
		`"Stored":"0001-01-01T00:00:00Z",` +
		`"Started":"2026-09-30T12:00:00Z",` +
		`"Finished":"2026-09-30T12:00:34Z",` +
		`"Notes":"",` +
		`"ModelUUID":"` + recoveryControllerModelUUID + `",` +
		`"Machine":"` + recoveryArchivedMachine + `",` +
		`"Base":"ubuntu@24.04/stable",` +
		`"Arch":"amd64",` +
		`"Hostname":"myhost",` +
		`"Version":"` + agentVersion + `",` +
		`"ControllerUUID":"` + recoveryControllerUUID + `",` +
		`"HANodes":1,` +
		`"ControllerMachineID":"` + recoveryArchivedMachine + `",` +
		`"ControllerMachineInstanceID":"inst-` + recoveryArchivedMachine + `"` +
		`}` + "\n"
}

// recoveryControllerDump renders a minimal controller database dump: one
// lxd cloud carrying the controller model.
func recoveryControllerDump() string {
	return "version: 4.1.0\n" +
		"payload:\n" +
		"  controller:\n" +
		"  - uuid: " + recoveryControllerUUID + "\n" +
		"    model_uuid: " + recoveryControllerModelUUID + "\n" +
		"    ca_cert: source-ca-cert\n" +
		"    ca_private_key: source-ca-key\n" +
		"    system_identity: source-system-identity\n" +
		"  cloud:\n" +
		"  - uuid: cloud-lxd\n    name: lxd\n    cloud_type_id: 1\n" +
		"  cloud_type:\n" +
		"  - id: 1\n    type: lxd\n" +
		"  model_type:\n" +
		"  - id: 0\n    type: iaas\n" +
		"  model:\n" +
		"  - uuid: " + recoveryControllerModelUUID + "\n" +
		"    name: controller\n" +
		"    cloud_uuid: cloud-lxd\n" +
		"    model_type_id: 0\n"
}

// newLoopbackNodeManager returns a real node manager that binds its
// Dqlite application to an ephemeral loopback port, keeping the node
// identity stable across the initialisation and readback sessions.
func newLoopbackNodeManager(c *tc.C, dataDir string) *database.NodeManager {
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
// provider through environsNewK8s (never environsNewIAAS), runs RecoverDqlite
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
		c.Check(calls.machineName, tc.Equals, agent.BootstrapControllerId)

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
	if os.Getuid() == 0 {
		c.Skip("root ignores directory permissions")
	}
	fixture := s.provisionK8sRecovery(c, "")
	calls := &recoverCalls{}
	var k8sOpenCalls int
	command := s.newK8sRecoverCommand(c, fixture, nil, calls, &k8sOpenCalls)
	recoveryDir := filepath.Dir(filepath.Join(fixture.dataDir, internalrecovery.ParamsFile))
	inner := command.RecoverDqlite
	command.RecoverDqlite = func(
		ctx context.Context, mgr database.BootstrapNodeManager,
		bindAddress, machineName string, logger corelogger.Logger, replay database.ReplayFunc,
	) error {
		c.Assert(inner(ctx, mgr, bindAddress, machineName, logger, replay), tc.ErrorIsNil)
		// Dqlite succeeded; make the completion-marker write fail by
		// removing the recovery directory's write permission.
		c.Assert(os.Chmod(recoveryDir, 0o500), tc.ErrorIsNil)
		return nil
	}

	err := command.Run(cmdtesting.Context(c))
	c.Check(err, tc.ErrorMatches, "writing recovery marker:.*permission denied")
	c.Check(k8sOpenCalls, tc.Equals, 1)
	c.Check(calls.dqliteRuns, tc.Equals, 1)
	_, statErr := os.Stat(filepath.Join(fixture.dataDir, internalrecovery.InitialisedFile))
	c.Check(errors.Is(statErr, os.ErrNotExist), tc.IsTrue)

	// Restore writability and rerun: the retained start claim means the
	// provider is not reopened and Dqlite is never replayed.
	c.Assert(os.Chmod(recoveryDir, 0o700), tc.ErrorIsNil)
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
func (s *recoveryK8sSuite) provisionK8sRecovery(c *tc.C, systemIdentity string) recoveryFixture {
	archivePath, checksum := writeK8sRecoveryArchive(c, jujuversion.Current.String())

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
		MachineName:  agent.BootstrapControllerId,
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
		Controller: jujutesting.ControllerTag, Model: names.NewModelTag(recoveryControllerModelUUID),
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
	addresses := network.NewMachineAddresses([]string{"10.0.0.1"}).AsProviderAddresses()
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
		c.Check(args.ControllerUUID, tc.Equals, jujutesting.ControllerTag.Id())
		return &freshBootstrapBroker{cfg: fixture.modelConfig, addresses: addresses}, nil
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
	command.RecoverDqlite = func(
		_ context.Context, _ database.BootstrapNodeManager,
		gotBindAddress, gotMachineName string, _ corelogger.Logger, _ database.ReplayFunc,
	) error {
		calls.dqliteRuns++
		calls.bindAddress = gotBindAddress
		calls.machineName = gotMachineName
		marker, err := os.ReadFile(filepath.Join(fixture.dataDir, internalrecovery.StartedFile))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(marker), tc.Equals, fixture.checksum+"\n")
		return dqliteErr
	}
	return command
}

// writeK8sRecoveryArchive writes a minimal valid Kubernetes recovery archive
// for agentVersion and returns its path and SHA-256 hex digest.
func writeK8sRecoveryArchive(c *tc.C, agentVersion string) (string, string) {
	metadata := `{` +
		`"ID":"20260930-120000.aabb-ccdd-eeff",` +
		`"FormatVersion":2,` +
		`"Checksum":"abc",` +
		`"ChecksumFormat":"SHA-256",` +
		`"Size":10,` +
		`"Stored":"0001-01-01T00:00:00Z",` +
		`"Started":"2026-09-30T12:00:00Z",` +
		`"Finished":"2026-09-30T12:00:34Z",` +
		`"Notes":"",` +
		`"ModelUUID":"` + recoveryControllerModelUUID + `",` +
		`"Machine":"0",` +
		`"Base":"",` +
		`"Arch":"amd64",` +
		`"Hostname":"controller-0",` +
		`"Version":"` + agentVersion + `",` +
		`"ControllerUUID":"` + recoveryControllerUUID + `",` +
		`"HANodes":1,` +
		`"ControllerMachineID":"0",` +
		`"ControllerMachineInstanceID":"controller-0"` +
		`}` + "\n"
	controllerDump := "version: 4.1.0\n" +
		"payload:\n" +
		"  controller:\n" +
		"  - uuid: " + recoveryControllerUUID + "\n" +
		"    model_uuid: " + recoveryControllerModelUUID + "\n" +
		"    ca_cert: source-ca-cert\n" +
		"    ca_private_key: source-ca-key\n" +
		"    system_identity: source-system-identity\n" +
		"  cloud:\n" +
		"  - uuid: cloud-k8s\n    name: test-k8s\n    cloud_type_id: 1\n" +
		"  cloud_type:\n" +
		"  - id: 1\n    type: kubernetes\n" +
		"  model_type:\n" +
		"  - id: 0\n    type: caas\n" +
		"  model:\n" +
		"  - uuid: " + recoveryControllerModelUUID + "\n" +
		"    name: controller\n" +
		"    cloud_uuid: cloud-k8s\n" +
		"    model_type_id: 0\n"
	files := map[string][]byte{
		"juju-backup/metadata.json":                                        []byte(metadata),
		"juju-backup/dump/controller.yaml":                                 []byte(controllerDump),
		"juju-backup/dump/models/" + recoveryControllerModelUUID + ".yaml": []byte("payload: {}\n"),
		"juju-backup/root.tar":                                             emptyRecoveryFilesArchive(c),
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	entryNames := make([]string, 0, len(files))
	for name := range files {
		entryNames = append(entryNames, name)
	}
	sort.Strings(entryNames)
	for _, name := range entryNames {
		data := files[name]
		hdr := &tar.Header{
			Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg,
		}
		c.Assert(tw.WriteHeader(hdr), tc.ErrorIsNil)
		_, err := tw.Write(data)
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(tw.Close(), tc.ErrorIsNil)
	c.Assert(gz.Close(), tc.ErrorIsNil)

	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	archivePath := filepath.Join(c.MkDir(), "archive.tar.gz")
	c.Assert(os.WriteFile(archivePath, archive, 0o600), tc.ErrorIsNil)
	return archivePath, hex.EncodeToString(sum[:])
}

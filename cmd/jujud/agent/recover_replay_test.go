// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	corebackups "github.com/juju/juju/core/backups"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/flags"
	corelogger "github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	jujuversion "github.com/juju/juju/core/version"
	exportservice "github.com/juju/juju/domain/export/service"
	controllerexport "github.com/juju/juju/domain/export/state/controller"
	modelexport "github.com/juju/juju/domain/export/state/model"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	internalerrors "github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
	jujutesting "github.com/juju/juju/internal/testing"
)

const replayWorkloadModelUUID = "c0ffee00-bbbb-2222-3333-444455556666"

// TestRecoverStateReplaysArchivedDatabases exercises the controller command
// through a real Dqlite recovery session. It proves that snap-private archive
// staging is separate from the temporary dumps used by the replay transaction.
func (s *recoverySuite) TestRecoverStateReplaysArchivedDatabases(c *tc.C) {
	dataDir := s.writeReplayRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	archive, checksum := writeReplayArchive(c, exportReplayDumps(c))
	s.writeRecoveryInputForArchive(c, dataDir, commonDir, archive, checksum, true, "lxd")

	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, &recoverCalls{})
	mgr := newRecoveryLoopbackNodeManager(c, dataDir)
	command.RecoverDqlite = func(
		ctx context.Context,
		_ database.BootstrapNodeManager,
		bindAddress, machineName string,
		log corelogger.Logger,
		replay database.ReplayFunc,
	) error {
		return recoverDqlite(ctx, mgr, bindAddress, machineName, log, replay)
	}

	stagingDir := filepath.Join(dataDir, "recovery", "staging")
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		entries, err := os.ReadDir(stagingDir)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.HasLen, 3)

		// A second command cannot clear or use the active command's staged
		// dumps, even before the first command claims Dqlite initialisation.
		other := NewRecoverCommand()
		other.AgentConf = agentconf.NewAgentConf(dataDir)
		err = other.Run(cmdtesting.Context(c))
		c.Check(err, tc.ErrorMatches, "another recovery attempt is using the staging directory")

		// Once the archive has been validated, replay needs only the staged
		// dumps in SNAP_DATA, not the raw archive in SNAP_COMMON.
		return "127.0.0.1", os.Remove(filepath.Join(commonDir, internalrecovery.ArchiveFile))
	}

	c.Assert(command.Run(cmdtesting.Context(c)), tc.ErrorIsNil)
	_, err := os.Stat(stagingDir)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	completed, err := internalrecovery.HasMarker(commonDir, internalrecovery.InitialisedFile, checksum)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(completed, tc.IsTrue)

	err = database.WithDqlite(c.Context(), mgr, "127.0.0.1", loggertesting.WrapCheckLog(c),
		func(ctx context.Context, session *database.DqliteSession) error {
			controllerDB, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			if err != nil {
				return internalerrors.Capture(err)
			}

			var controllerUUID, machineName string
			var bootstrapFlags int
			err = controllerDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
				return tx.QueryRowContext(ctx, `
SELECT controller.uuid, controller_node.controller_id,
       (SELECT COUNT(*) FROM flag WHERE name = $1)
FROM controller, controller_node`, flags.BootstrapFlag).Scan(
					&controllerUUID, &machineName, &bootstrapFlags,
				)
			})
			if err != nil {
				return internalerrors.Capture(err)
			}
			c.Check(controllerUUID, tc.Equals, testControllerUUID)
			c.Check(machineName, tc.Equals, testRecoveryMachine)
			c.Check(bootstrapFlags, tc.Equals, 0)

			for uuid, name := range map[string]string{
				testControllerModelUUID: "controller",
				replayWorkloadModelUUID: "workload",
			} {
				var modelName string
				err = controllerDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
					return tx.QueryRowContext(ctx, "SELECT name FROM model WHERE uuid = $1", uuid).Scan(&modelName)
				})
				if err != nil {
					return internalerrors.Capture(err)
				}
				c.Check(modelName, tc.Equals, name)

				modelDB, err := session.OpenDatabase(ctx, uuid, schema.ModelDDL())
				if err != nil {
					return internalerrors.Capture(err)
				}
				var gotUUID, space string
				err = modelDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
					return tx.QueryRowContext(ctx, `
SELECT model.uuid, space.name
FROM model, space
WHERE space.uuid = 'space'`).Scan(&gotUUID, &space)
				})
				if err != nil {
					return internalerrors.Capture(err)
				}
				c.Check(gotUUID, tc.Equals, uuid)
				c.Check(space, tc.Equals, name+"-space")
			}
			return nil
		},
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *recoverySuite) writeReplayRuntimeConf(c *tc.C) string {
	dataDir := c.MkDir()
	runtimeCfg := controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         testRecoveryMachine,
		ControllerUUID:       testControllerUUID,
		ControllerModelUUID:  testControllerModelUUID,
		DataDir:              dataDir,
		SocketDir:            filepath.Join(dataDir, "sockets"),
		SharedAgentDir:       filepath.Join(dataDir, "agents"),
		LogDir:               filepath.Join(dataDir, "logs"),
		APIPort:              17070,
		AgentPassword:        "agent-password",
		CACert:               jujutesting.CACert,
		CAPrivateKey:         jujutesting.CAKey,
		ControllerCert:       jujutesting.ServerCert,
		ControllerPrivateKey: jujutesting.ServerKey,
		APIAddresses:         []string{"127.0.0.1:17070"},
	}
	c.Assert(controllerruntimeconfig.WriteControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename), runtimeCfg,
	), tc.ErrorIsNil)
	return dataDir
}

func writeReplayArchive(c *tc.C, dumps []corebackups.DumpEntry) (string, string) {
	dataFile := filepath.Join(c.MkDir(), "jujud")
	c.Assert(os.WriteFile(dataFile, []byte("controller binary"), 0o600), tc.ErrorIsNil)
	meta := corebackups.NewMetadata(clock.WallClock.Now())
	meta.Origin = corebackups.Origin{
		Model: testControllerModelUUID, Machine: testRecoveryMachine,
		Version: jujuversion.Current, Base: "ubuntu@24.04/stable",
		Hostname: "source", Arch: "amd64",
	}
	meta.Controller = corebackups.ControllerMetadata{
		UUID: testControllerUUID, MachineID: testRecoveryMachine, HANodes: 1,
	}
	archive, err := corebackups.Create(c.Context(), meta, corebackups.CreateArgs{
		DestinationDir: c.MkDir(),
		Clock:          clock.WallClock,
		FilesToBackUp:  []string{dataFile},
		DumpEntries:    dumps,
	})
	c.Assert(err, tc.ErrorIsNil)
	return archive, strings.TrimPrefix(meta.Checksum(), "sha256-")
}

// exportReplayDumps creates database dumps through the production exporters.
func exportReplayDumps(c *tc.C) []corebackups.DumpEntry {
	const (
		cloudName = "lxd"
		cloudType = "lxd"
	)
	var dumps []corebackups.NamedDump
	err := database.WithDqlite(c.Context(), newRecoveryLoopbackNodeManager(c, c.MkDir()), "127.0.0.1",
		loggertesting.WrapCheckLog(c), func(ctx context.Context, session *database.DqliteSession) error {
			controllerDB, err := session.OpenDatabase(ctx, coredatabase.ControllerNS, schema.ControllerDDL())
			c.Assert(err, tc.ErrorIsNil)
			execReplaySQL(c, controllerDB, `
INSERT INTO controller (uuid, model_uuid, target_version, ca_cert, ca_private_key, system_identity)
VALUES ($1, $2, $3, 'source-ca-cert', 'source-ca-key', 'source-system-identity')`,
				testControllerUUID, testControllerModelUUID, jujuversion.Current.String(),
			)
			execReplaySQL(c, controllerDB, `INSERT INTO flag (name, value, description) VALUES ($1, true, $2)`,
				flags.BootstrapFlag, flags.BootstrapFlagDescription,
			)
			execReplaySQL(c, controllerDB, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
SELECT 'cloud', $1, id, '', false FROM cloud_type WHERE type = $2`, cloudName, cloudType)

			for _, model := range []struct{ uuid, name string }{
				{testControllerModelUUID, "controller"},
				{replayWorkloadModelUUID, "workload"},
			} {
				execReplaySQL(c, controllerDB, `
INSERT INTO model (uuid, activated, cloud_uuid, model_type_id, life_id, name, qualifier)
SELECT $1, true, 'cloud', id, 0, $2, 'admin' FROM model_type WHERE type = $3`,
					model.uuid, model.name, coremodel.IAAS,
				)
				modelDB, err := session.OpenDatabase(ctx, model.uuid, schema.ModelDDL())
				c.Assert(err, tc.ErrorIsNil)
				execReplaySQL(c, modelDB, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, is_controller_model)
VALUES ($1, $2, $3, 'admin', $4, $5, $6, $7)`,
					model.uuid, testControllerUUID, model.name, coremodel.IAAS,
					cloudName, cloudType, model.uuid == testControllerModelUUID,
				)
				execReplaySQL(c, modelDB, `INSERT INTO space (uuid, name) VALUES ('space', $1)`, model.name+"-space")

				svc := exportservice.NewService(modelexport.NewState(
					func(context.Context) (coredatabase.TxnRunner, error) { return modelDB, nil },
				), exportservice.ControllerInfoState{})
				exported, err := svc.Export(ctx)
				c.Assert(err, tc.ErrorIsNil)
				dumps = append(dumps, corebackups.NamedDump{
					Name: "models/" + model.uuid + ".yaml", Export: corebackups.YAMLDump(exported),
				})
			}

			svc := exportservice.NewControllerService(controllerexport.NewState(
				func(context.Context) (coredatabase.TxnRunner, error) { return controllerDB, nil },
			))
			exported, err := svc.Export(ctx)
			c.Assert(err, tc.ErrorIsNil)
			dumps = append(dumps, corebackups.NamedDump{
				Name: "controller.yaml", Export: corebackups.YAMLDump(exported),
			})
			return nil
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	staged, err := corebackups.StageDumps(c.Context(), c.MkDir(), dumps)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(staged.Close(), tc.ErrorIsNil) })
	return staged.Entries()
}

func execReplaySQL(c *tc.C, db coredatabase.TxnRunner, stmt string, args ...any) {
	c.Helper()
	err := db.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, stmt, args...)
		return err
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", stmt))
}

func newRecoveryLoopbackNodeManager(c *tc.C, dataDir string) *database.NodeManager {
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

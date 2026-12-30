// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/juju/clock"
	"github.com/juju/tc"
	"golang.org/x/crypto/nacl/secretbox"

	"github.com/juju/juju/agent/agentrecovery"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/internal/agent/agentconf"
	corebackups "github.com/juju/juju/core/backups"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/flags"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	jujuversion "github.com/juju/juju/core/version"
	accesserrors "github.com/juju/juju/domain/access/errors"
	accessservice "github.com/juju/juju/domain/access/service"
	accessstate "github.com/juju/juju/domain/access/state"
	agentpasswordservice "github.com/juju/juju/domain/agentpassword/service"
	agentpasswordstate "github.com/juju/juju/domain/agentpassword/state"
	exportservice "github.com/juju/juju/domain/export/service"
	controllerexport "github.com/juju/juju/domain/export/state/controller"
	modelexport "github.com/juju/juju/domain/export/state/model"
	"github.com/juju/juju/domain/schema"
	"github.com/juju/juju/internal/auth"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/database"
	internalerrors "github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
	jujutesting "github.com/juju/juju/internal/testing"
)

const replayWorkloadModelUUID = "c0ffee00-bbbb-2222-3333-444455556666"

const (
	// replayBlob is the object-store blob the fixture archive carries; its
	// digests are recorded in both databases before the export.
	replayBlob = "archived object"

	// testArchivedAgentPassword is the controller machine agent's password
	// in the archived model database; recovery replaces it with the rotated
	// credential persisted to runtime.conf.
	testArchivedAgentPassword = "source-controller-agent-password"

	// testWorkloadPassword is the workload machine agent's password in the
	// archived model database; recovery keeps it alongside its nonce.
	testWorkloadPassword = "source-workload-agent-password"
)

// TestRecoverStateReplaysArchivedDatabases exercises the controller command
// through a real Dqlite recovery session. It proves that snap-private archive
// staging is separate from the temporary dumps used by the replay
// transaction, and that the initialiser replays the databases, restores the
// object store, resets the archived admin to the runtime.conf secret,
// rotates the controller machine agent password to the fresh credential
// persisted to runtime.conf, rebinds the controller machine to the
// replacement instance and leaves the workload machine untouched.
func (s *recoverySuite) TestRecoverStateReplaysArchivedDatabases(c *tc.C) {
	dataDir := s.writeReplayRuntimeConf(c)
	commonDir := s.writeRecoveryMarker(c)
	// The replacement's bootstrap writes its nonce to the data directory.
	c.Assert(os.WriteFile(
		filepath.Join(dataDir, cloudconfig.NonceFile), []byte("replacement-machine-nonce"), 0o600,
	), tc.ErrorIsNil)

	alice := usertesting.GenNewName(c, "alice")
	var adminKey, aliceKey []byte
	dumps := exportReplayDumps(c, func(db coredatabase.TxnRunner) {
		users := recoveryUsers(db)
		var err error
		adminKey, err = users.ResetPassword(c.Context(), user.AdminUserName)
		c.Assert(err, tc.ErrorIsNil)
		aliceKey, err = users.ResetPassword(c.Context(), alice)
		c.Assert(err, tc.ErrorIsNil)
	})
	archive, checksum := writeReplayArchive(c, dumps, replayObjects()...)
	s.writeRecoveryInputForArchive(c, dataDir, commonDir, archive, checksum, true, "lxd")

	command := s.newDqliteStubbedCommand(c, dataDir, "lxd", nil, &recoverCalls{})
	mgr := newRecoveryLoopbackNodeManager(c, dataDir)
	command.NewDqliteRunner = func(cfg database.DqliteRecoveryConfig) agentrecovery.DqliteRunner {
		cfg.NodeManager = mgr
		return newDqliteRunner(cfg)
	}

	stagingDir := filepath.Join(dataDir, "recovery", "staging")
	command.DqliteBindAddressResolver = func(context.Context, network.ProviderAddresses) (string, error) {
		entries, err := os.ReadDir(stagingDir)
		c.Assert(err, tc.ErrorIsNil)
		// The staged dumps and the files archive root.tar, which the
		// object store restoration reads.
		c.Check(entries, tc.HasLen, 4)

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

	// The rotated controller machine credential is persisted to runtime.conf
	// alongside the identity, replacing the bootstrap admin secret.
	runtimeCfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(
		filepath.Join(dataDir, controllerruntimeconfig.Filename))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(runtimeCfg.AgentPassword, tc.Not(tc.Equals), "agent-password")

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
			// The bootstrap flag is not replayed: recovery finalisation owns
			// setting it on the replacement.
			c.Check(bootstrapFlags, tc.Equals, 0)

			// The archived admin password was reset to the runtime.conf
			// bootstrap secret, consuming the archived activation key.
			users := recoveryUsers(controllerDB)
			err = registerWithArchivedKey(c, users, user.AdminUserName, adminKey)
			c.Assert(err, tc.ErrorIs, accesserrors.ActivationKeyNotFound)
			_, err = users.GetUserByAuth(ctx, user.AdminUserName, auth.NewPassword("agent-password"))
			c.Assert(err, tc.ErrorIsNil)
			// The other user's archived activation key still registers.
			err = registerWithArchivedKey(c, users, alice, aliceKey)
			c.Assert(err, tc.ErrorIsNil)
			_, err = users.GetUserByAuth(ctx, alice, auth.NewPassword("registered-password"))
			c.Assert(err, tc.ErrorIsNil)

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

				// TODO(test): these assertions authenticate with the rotated
				// runtime.conf password and a nonce written by this test, so they can
				// pass even when the recovered machine agent cannot log in with the
				// configuration it actually receives. Restore the deferred 4.1
				// recovery contracts with the split-agent recovery work on main: agent
				// login using the password and nonce read from the recovered agent's
				// agent.conf, a password-write failure leaving the import incomplete,
				// and the replacement keeping the archived controller SSH identity.
				// See 4.1 cmd/jujuagentd/agent/recover_test.go at 4628a40da6b
				// (checkRecoveredAgentLogin,
				// TestPasswordWriteFailureLeavesImportIncomplete,
				// TestRecoverMachineInitialisesReplacement).
				passwords := recoveryAgentPasswords(controllerDB, modelDB)
				if uuid == testControllerModelUUID {
					// The controller machine authenticates with the rotated
					// credential from runtime.conf and the replacement's
					// bootstrap nonce; the archived agent password no longer
					// works.
					ok, err := passwords.MatchesMachinePasswordHashWithNonce(
						ctx, testRecoveryMachine, runtimeCfg.AgentPassword, "replacement-machine-nonce",
					)
					c.Assert(err, tc.ErrorIsNil)
					c.Check(ok, tc.IsTrue)
					ok, err = passwords.MatchesMachinePasswordHashWithNonce(
						ctx, testRecoveryMachine, testArchivedAgentPassword, "replacement-machine-nonce",
					)
					c.Assert(err, tc.ErrorIsNil)
					c.Check(ok, tc.IsFalse)

					// The controller machine is rebound to the replacement's
					// instance and zone.
					var instanceID, zone string
					err = modelDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `
SELECT i.instance_id, az.name FROM machine_cloud_instance AS i
JOIN availability_zone AS az ON az.uuid = i.availability_zone_uuid
JOIN machine AS m ON m.uuid = i.machine_uuid WHERE m.name = $1`, testRecoveryMachine).Scan(&instanceID, &zone)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(zone, tc.Equals, "replacement-zone")
					c.Check(instanceID, tc.Equals, "replacement-instance")

					// The object store metadata survives the replay with the
					// blob's placement moved to the replacement machine.
					for _, db := range []coredatabase.TxnRunner{controllerDB, modelDB} {
						var node string
						err := db.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
							return tx.QueryRowContext(ctx, `SELECT node_id FROM object_store_placement WHERE uuid = 'blob'`).Scan(&node)
						})
						c.Assert(err, tc.ErrorIsNil)
						c.Check(node, tc.Equals, testRecoveryMachine)
					}
					var aliases int
					err = modelDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM object_store_metadata_path WHERE metadata_uuid = 'blob'`).Scan(&aliases)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(aliases, tc.Equals, 2)
				} else {
					// The workload machine with the same name can still
					// authenticate using its archived password and nonce.
					ok, err := passwords.MatchesMachinePasswordHashWithNonce(
						ctx, testRecoveryMachine, testWorkloadPassword, "workload-nonce",
					)
					c.Assert(err, tc.ErrorIsNil)
					c.Check(ok, tc.IsTrue)
					var hostname, key string
					err = modelDB.StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
						return tx.QueryRowContext(ctx, `
SELECT m.hostname, k.ssh_key FROM machine AS m
JOIN machine_ssh_host_key AS k ON k.machine_uuid = m.uuid WHERE m.name = $1`, testRecoveryMachine).Scan(&hostname, &key)
					})
					c.Assert(err, tc.ErrorIsNil)
					c.Check(hostname, tc.Equals, "workload-host")
					c.Check(key, tc.Equals, "ssh-ed25519 workload")
				}
			}
			return nil
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	// The archived blobs are installed under the data directory, one per
	// database namespace.
	for _, object := range replayObjects() {
		data, err := os.ReadFile(filepath.Join(dataDir, "objectstore", object.Namespace, object.SHA384))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(data), tc.Equals, replayBlob)
	}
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

func writeReplayArchive(c *tc.C, dumps []corebackups.DumpEntry, objects ...corebackups.ObjectEntry) (string, string) {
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
		DataDir:        filepath.Dir(dataFile),
		DumpEntries:    dumps,
		ObjectEntries:  objects,
	})
	c.Assert(err, tc.ErrorIsNil)
	return archive, strings.TrimPrefix(meta.Checksum(), "sha256-")
}

// replayObjects returns the object-store blobs the fixture archive carries:
// one per database namespace.
func replayObjects() []corebackups.ObjectEntry {
	sum256 := sha256.Sum256([]byte(replayBlob))
	sum384 := sha512.Sum384([]byte(replayBlob))
	var objects []corebackups.ObjectEntry
	for _, namespace := range []string{coredatabase.ControllerNS, testControllerModelUUID} {
		objects = append(objects, corebackups.ObjectEntry{
			Namespace: namespace,
			SHA256:    hex.EncodeToString(sum256[:]),
			SHA384:    hex.EncodeToString(sum384[:]),
			Size:      int64(len(replayBlob)),
			Source: func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader(replayBlob)), nil
			},
		})
	}
	return objects
}

// exportReplayDumps creates database dumps through the production exporters,
// seeding the users, credentials, machines, agent passwords and object-store
// records that recovery must reconcile.
func exportReplayDumps(c *tc.C, prepareAccess func(coredatabase.TxnRunner)) []corebackups.DumpEntry {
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
			execReplaySQL(c, controllerDB, `
INSERT INTO cloud_auth_type (cloud_uuid, auth_type_id)
SELECT 'cloud', id FROM auth_type WHERE type IN ('certificate', 'empty')`)
			adminID, aliceID := usertesting.GenUserUUID(c), usertesting.GenUserUUID(c)
			execReplaySQL(c, controllerDB, `
INSERT INTO user (uuid, name, display_name, external, removed, created_by_uuid, created_at)
VALUES ($1, 'admin', 'Admin', false, false, $2, CURRENT_TIMESTAMP),
       ($3, 'alice', 'Alice', false, false, $4, CURRENT_TIMESTAMP)`, adminID, adminID, aliceID, adminID)
			execReplaySQL(c, controllerDB, `
INSERT INTO cloud_credential (uuid, cloud_uuid, auth_type_id, owner_uuid, name, revoked, invalid, invalid_reason)
SELECT 'archived-cred-uuid', 'cloud', id, $1, 'archived-cred', true, true, 'expired'
FROM auth_type WHERE type = 'certificate'`, adminID)
			execReplaySQL(c, controllerDB, `
INSERT INTO cloud_credential_attribute (cloud_credential_uuid, "key", value)
VALUES ('archived-cred-uuid', 'client-cert', 'old-cert')`)
			execReplaySQL(c, controllerDB, `
INSERT INTO permission (uuid, access_type_id, object_type_id, grant_on, grant_to)
VALUES ('admin-login', 4, 1, $1, $2), ('alice-superuser', 6, 1, $3, $4)`,
				testControllerUUID, adminID, testControllerUUID, aliceID)
			users := recoveryUsers(controllerDB)
			err = users.SetPassword(ctx, user.AdminUserName, auth.NewPassword("archived-password"))
			c.Assert(err, tc.ErrorIsNil)
			if prepareAccess != nil {
				prepareAccess(controllerDB)
			}
			for _, m := range []struct{ uuid, name string }{
				{testControllerModelUUID, "controller"},
				{replayWorkloadModelUUID, "workload"},
			} {
				credUUID := sql.NullString{}
				if m.uuid == testControllerModelUUID {
					credUUID = sql.NullString{String: "archived-cred-uuid", Valid: true}
				}
				execReplaySQL(c, controllerDB, `
INSERT INTO model (uuid, activated, cloud_uuid, cloud_credential_uuid, model_type_id, life_id, name, qualifier)
SELECT $1, true, 'cloud', $2, id, 0, $3, 'admin' FROM model_type WHERE type = $4`,
					m.uuid, credUUID, m.name, coremodel.IAAS)
				modelDB, err := session.OpenDatabase(ctx, m.uuid, schema.ModelDDL())
				c.Assert(err, tc.ErrorIsNil)
				execReplaySQL(c, modelDB, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, is_controller_model)
VALUES ($1, $2, $3, 'admin', $4, $5, $6, $7)`,
					m.uuid, testControllerUUID, m.name, coremodel.IAAS,
					cloudName, cloudType, m.uuid == testControllerModelUUID,
				)
				execReplaySQL(c, modelDB, `INSERT INTO space (uuid, name) VALUES ('space', $1)`, m.name+"-space")

				passwords := recoveryAgentPasswords(controllerDB, modelDB)
				if m.uuid == testControllerModelUUID {
					execReplaySQL(c, modelDB, `INSERT INTO net_node (uuid) VALUES ('source-node')`)
					execReplaySQL(c, modelDB, `
INSERT INTO machine (uuid, name, net_node_uuid, life_id, hostname) VALUES ('source-machine', $1, 'source-node', 0, 'old-host')`, testRecoveryMachine)
					execReplaySQL(c, modelDB, `
INSERT INTO machine_ssh_host_key (uuid, machine_uuid, ssh_key) VALUES ('old-host-key', 'source-machine', 'ssh-ed25519 stale')`)
					execReplaySQL(c, modelDB, `
INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id) VALUES ('source-machine', 0, 'old-instance')`)
					execReplaySQL(c, modelDB, `
INSERT INTO link_layer_device (uuid, net_node_uuid, name, device_type_id, virtual_port_type_id)
VALUES ('source-eth0', 'source-node', 'eth0', 2, 0)`)
					execReplaySQL(c, modelDB, `
INSERT INTO ip_address (uuid, net_node_uuid, device_uuid, address_value, type_id, config_type_id, origin_id, scope_id)
VALUES ('source-ip', 'source-node', 'source-eth0', '10.0.0.2/24', 0, 1, 1, 2)`)
					c.Assert(passwords.SetMachinePassword(ctx, testRecoveryMachine, testArchivedAgentPassword), tc.ErrorIsNil)

					// The object-store blob is recorded in both databases with
					// its archived placement.
					object := replayObjects()[0]
					for _, db := range []coredatabase.TxnRunner{controllerDB, modelDB} {
						execReplaySQL(c, db, `INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES ('blob', $1, $2, $3)`, object.SHA256, object.SHA384, object.Size)
						execReplaySQL(c, db, `INSERT INTO object_store_placement (uuid, node_id) VALUES ('blob', 'source-machine')`)
					}
					for _, path := range []string{"charm.ash", "charm-alias.ash"} {
						execReplaySQL(c, modelDB, `INSERT INTO object_store_metadata_path (path, metadata_uuid) VALUES ($1, 'blob')`, path)
					}
				} else {
					execReplaySQL(c, modelDB, `INSERT INTO net_node (uuid) VALUES ('workload-node')`)
					execReplaySQL(c, modelDB, `
INSERT INTO machine (uuid, name, net_node_uuid, life_id, hostname, nonce)
VALUES ('workload-machine', $1, 'workload-node', 0, 'workload-host', 'workload-nonce')`, testRecoveryMachine)
					execReplaySQL(c, modelDB, `
INSERT INTO machine_cloud_instance (machine_uuid, life_id, instance_id) VALUES ('workload-machine', 0, 'workload-instance')`)
					c.Assert(passwords.SetMachinePassword(ctx, testRecoveryMachine, testWorkloadPassword), tc.ErrorIsNil)
					execReplaySQL(c, modelDB, `INSERT INTO machine_ssh_host_key (uuid, machine_uuid, ssh_key)
VALUES ('workload-key', 'workload-machine', 'ssh-ed25519 workload')`)
				}

				svc := exportservice.NewService(modelexport.NewState(
					func(context.Context) (coredatabase.TxnRunner, error) { return modelDB, nil },
				), exportservice.ControllerInfoState{})
				exported, err := svc.Export(ctx)
				c.Assert(err, tc.ErrorIsNil)
				dumps = append(dumps, corebackups.NamedDump{
					Name: "models/" + m.uuid + ".yaml", Export: corebackups.YAMLDump(exported),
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

// recoveryUsers returns the user service writing to the given database.
func recoveryUsers(db coredatabase.TxnRunner) *accessservice.UserService {
	st := accessstate.NewUserState(func(context.Context) (coredatabase.TxnRunner, error) { return db, nil }, clock.WallClock)
	return accessservice.NewUserService(st, clock.WallClock)
}

// recoveryAgentPasswords returns the agent password service over the
// replacement's controller and model databases.
func recoveryAgentPasswords(ctrl, model coredatabase.TxnRunner) *agentpasswordservice.Service {
	return agentpasswordservice.NewService(
		agentpasswordstate.NewModelState(func(context.Context) (coredatabase.TxnRunner, error) { return model, nil }),
		agentpasswordstate.NewControllerState(func(context.Context) (coredatabase.TxnRunner, error) { return ctrl, nil }),
	)
}

// registerWithArchivedKey consumes an activation key the way a client would,
// proving the archived key is still valid (or consumed).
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

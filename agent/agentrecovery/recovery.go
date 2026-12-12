// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"

	"github.com/juju/juju/agent"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	"github.com/juju/juju/domain/services"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/txn"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/recovery"
)

// DqliteInitialiserFunc opens the replacement controller's Dqlite database,
// records its controller node row and replays the dumps in that session.
// A nil result means all replay transactions committed.
type DqliteInitialiserFunc func(
	ctx context.Context,
	mgr database.BootstrapNodeManager,
	bindAddress string,
	machineName string,
	log logger.Logger,
	replay database.ReplayFunc,
) error

// Initialise opens the replacement controller database, adds the controller
// node row and replays the archived database dumps. No normal workers may own
// the data directory while this function runs.
func Initialise(
	ctx context.Context,
	config agent.Config,
	contents *recovery.ArchiveContents,
	machineName string,
	bindAddress string,
	recoverDqlite DqliteInitialiserFunc,
	log logger.Logger,
) error {
	if recoverDqlite == nil {
		return errors.New("missing Dqlite recovery initialiser")
	}
	certs, ok := config.ControllerAgentInfo()
	if !ok {
		return errors.New("missing controller agent information")
	}
	mgr := database.NewNodeManager(database.NodeManagerConfig{
		DataDir:              config.DataDir(),
		CACert:               config.CACert(),
		ControllerCert:       certs.Cert,
		ControllerPrivateKey: certs.PrivateKey,
	}, log, coredatabase.NoopSlowQueryLogger{})

	return errors.Capture(recoverDqlite(
		ctx, mgr, bindAddress, machineName, log,
		func(
			ctx context.Context,
			session *database.DqliteSession,
			controllerRunner *txn.RecoveryRunner,
		) error {
			svc, err := services.NewRecoveryService(controllerRunner, session.WithRecoveryModelDatabase)
			if err != nil {
				return errors.Capture(err)
			}
			return errors.Capture(recovery.Load(ctx, svc, contents, log))
		},
	))
}

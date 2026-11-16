// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/cloud"
	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/user"
	accessrecovery "github.com/juju/juju/domain/access/recovery"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/domain/services"
	"github.com/juju/juju/internal/auth"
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
// node row, replays the archived databases and reconciles the replacement.
// Recovery owns the data directory until the function returns.
func Initialise(
	ctx context.Context,
	config agent.Config,
	contents *recovery.ArchiveContents,
	params recovery.Params,
	addresses network.ProviderAddresses,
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
		ctx, mgr, bindAddress, params.MachineName, log,
		func(
			ctx context.Context,
			session *database.DqliteSession,
			controllerRunner *txn.RecoveryRunner,
		) error {
			svc, err := services.NewRecoveryService(controllerRunner, session.WithRecoveryModelDatabase)
			if err != nil {
				return errors.Capture(err)
			}
			if err := recovery.Load(ctx, svc, contents, log); err != nil {
				return errors.Capture(err)
			}
			installed, err := contents.RestoreObjectStore(ctx, svc, config.DataDir(), params.MachineName)
			if err != nil {
				return errors.Capture(err)
			}
			log.Infof(ctx, "installed %d object store blobs", installed)
			replacement := reconciliationParams(config, params, addresses)
			if err := recovery.Reconcile(ctx, svc, replacement); err != nil {
				return errors.Capture(err)
			}
			return errors.Capture(accessrecovery.SetUserPassword(
				ctx, controllerRunner, user.AdminUserName, auth.NewPassword(config.OldPassword()),
			))
		},
	))
}

func reconciliationParams(config agent.Config, params recovery.Params, addresses network.ProviderAddresses) recovery.ReconcileParams {
	result := recovery.ReconcileParams{
		ControllerID:        params.MachineName,
		ControllerModelUUID: coremodel.UUID(config.Model().Id()),
		DataDir:             config.DataDir(),
	}
	if credential := params.Node.ControllerCloudCredential; credential != nil {
		result.ControllerCredential = &recovery.CredentialPatch{
			AuthType:   string(credential.AuthType()),
			Attributes: credential.Attributes(),
		}
	}
	if params.Node.ControllerCloud.Type == cloud.CloudTypeKubernetes {
		result.ControllerUnitAddresses = addresses.Values()
		return result
	}
	result.MachinePatch = &domainrecovery.MachinePatch{
		MachineName: params.MachineName,
		InstanceID:  string(params.Node.BootstrapMachineInstanceId),
		DisplayName: params.Node.BootstrapMachineDisplayName,
		Nonce:       config.Nonce(),
	}
	if hw := params.Node.BootstrapMachineHardwareCharacteristics; hw != nil {
		if hw.Arch != nil {
			result.MachinePatch.Arch = *hw.Arch
		}
		if hw.Mem != nil {
			result.MachinePatch.MemMB = *hw.Mem
		}
		if hw.CpuCores != nil {
			result.MachinePatch.Cores = *hw.CpuCores
		}
		if hw.RootDisk != nil {
			result.MachinePatch.RootDiskMB = *hw.RootDisk
		}
	}
	return result
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	coreapplication "github.com/juju/juju/core/application"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/errors"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	"github.com/juju/juju/internal/worker/bootstrap"
)

type k8sControllerServices interface {
	UpdateK8sService(context.Context, string, string, network.ProviderAddresses) error
}

type k8sNonceService interface {
	EnsureControllerNodeNonce(context.Context, string, string) (string, error)
}

// FinaliseK8s confirms the replacement pod's trimmed introduction nonce
// matches state, refreshes the controller Service record and publishes its API
// host ports. Application, unit and node passwords are already reconciled
// during import (agent/agentrecovery).
func FinaliseK8s(ctx context.Context, deps FinaliseDeps) error {
	if deps.ControllerModel.ModelType != coremodel.CAAS {
		return errors.Errorf("expected Kubernetes controller model type for recovery, got %q", deps.ControllerModel.ModelType)
	}
	return finaliseK8sController(ctx, k8sFinalisationDeps{
		controllerConfig: deps.Controller.ControllerConfig(),
		controllerNode:   deps.Controller.ControllerNode(),
		network:          deps.Model.Network(),
		passwords:        deps.Model.AgentPassword(),
		applications:     deps.Model.Application(),
		serviceManager: providertracker.ProviderRunner[bootstrap.ServiceManager](
			deps.ProviderFactory, deps.ControllerModel.UUID.String(),
		),
		controllerID: deps.ControllerID,
		dataDir:      deps.DataDir,
		apiPort:      deps.APIPort,
	})
}

type k8sFinalisationDeps struct {
	controllerConfig bootstrap.ControllerConfigService
	controllerNode   bootstrap.ControllerNodeService
	network          bootstrap.NetworkService
	passwords        k8sNonceService
	applications     k8sControllerServices
	serviceManager   bootstrap.ServiceManagerGetterFunc
	controllerID     string
	dataDir          string
	apiPort          int
}

func finaliseK8sController(ctx context.Context, deps k8sFinalisationDeps) error {
	if err := verifyK8sControllerNonce(ctx, deps.passwords, deps.controllerID,
		filepath.Join(deps.dataDir, cloudconfig.NonceFile),
	); err != nil {
		return errors.Capture(err)
	}

	manager, err := deps.serviceManager(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	service, err := manager.GetService(ctx, k8sconstants.JujuControllerStackName, true)
	if err != nil {
		return errors.Capture(err)
	}
	if service == nil || service.Id == "" {
		return errors.New("replacement controller service has not been provisioned")
	}
	if len(service.Addresses) == 0 {
		return errors.New("replacement controller service has no API addresses")
	}
	if err := deps.applications.UpdateK8sService(ctx,
		coreapplication.ControllerApplicationName, service.Id, service.Addresses); err != nil {
		return errors.Capture(err)
	}
	config, err := deps.controllerConfig.ControllerConfig(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(bootstrap.InitialiseAPIHostPorts(ctx, deps.controllerNode,
		deps.network,
		func(context.Context) (bootstrap.ServiceManager, error) { return manager, nil },
		deps.controllerID, coremodel.CAAS, config, service.Addresses, deps.apiPort))
}

// verifyK8sControllerNonce reads and trims the pod's introduction nonce from
// noncePath and confirms it matches the nonce persisted for controllerID.
func verifyK8sControllerNonce(
	ctx context.Context,
	passwords k8sNonceService,
	controllerID, noncePath string,
) error {
	rawNonce, err := os.ReadFile(noncePath)
	if err != nil {
		return errors.Errorf("reading replacement introduction nonce: %w", err)
	}
	nonce := strings.TrimSpace(string(rawNonce))
	if nonce == "" {
		return errors.New("empty replacement introduction nonce")
	}
	persisted, err := passwords.EnsureControllerNodeNonce(ctx, controllerID, nonce)
	if err != nil {
		return errors.Capture(err)
	}
	if persisted != nonce {
		return errors.New("replacement introduction nonce disagrees with persisted nonce")
	}
	return nil
}

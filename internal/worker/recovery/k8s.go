// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/juju/juju/caas"
	coreapplication "github.com/juju/juju/core/application"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/providertracker"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/errors"
	k8sconstants "github.com/juju/juju/internal/provider/kubernetes/constants"
	"github.com/juju/juju/internal/worker/bootstrap"
)

// k8sControllerServices records the controller's Kubernetes Service.
type k8sControllerServices interface {
	// UpdateK8sService stores the provider ID and addresses for the application.
	UpdateK8sService(context.Context, string, string, network.ProviderAddresses) error
}

// k8sNonceService verifies the replacement pod's introduction nonce.
type k8sNonceService interface {
	// ValidateControllerNodeNonce reports whether import recorded this nonce
	// for the controller node. A missing nonce returns false.
	ValidateControllerNodeNonce(context.Context, string, string) (bool, error)
}

type k8sFinaliser struct {
	controllerConfig bootstrap.ControllerConfigService
	controllerNode   bootstrap.ControllerNodeService
	network          bootstrap.NetworkService
	passwords        k8sNonceService
	applications     k8sControllerServices
	serviceManager   bootstrap.ServiceManagerGetterFunc
	controllerID     string
	noncePath        string
	apiPort          int
}

func newK8sFinaliser(cfg ManifoldConfig, deps *manifoldDependencies) *k8sFinaliser {
	return &k8sFinaliser{
		controllerConfig: deps.controller.ControllerConfig(),
		controllerNode:   deps.controller.ControllerNode(),
		network:          deps.modelServices.Network(),
		passwords:        deps.modelServices.AgentPassword(),
		applications:     deps.modelServices.Application(),
		serviceManager:   providertracker.ProviderRunner[bootstrap.ServiceManager](deps.factory, deps.modelUUID.String()),
		controllerID:     cfg.ControllerID,
		noncePath:        filepath.Join(cfg.DataDir, cloudconfig.NonceFile),
		apiPort:          cfg.APIPort,
	}
}

// Finalise confirms the pod's introduction nonce matches the imported nonce,
// refreshes the controller Service record and publishes its API host ports.
// Import has already reconciled the application, unit and node passwords.
func (f *k8sFinaliser) Finalise(ctx context.Context) error {
	if err := f.verifyNonce(ctx); err != nil {
		return errors.Capture(err)
	}
	manager, service, err := f.controllerService(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	if err := f.applications.UpdateK8sService(ctx,
		coreapplication.ControllerApplicationName, service.Id, service.Addresses); err != nil {
		return errors.Capture(err)
	}
	config, err := f.controllerConfig.ControllerConfig(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	return errors.Capture(bootstrap.InitialiseAPIHostPorts(ctx, f.controllerNode,
		f.network,
		func(context.Context) (bootstrap.ServiceManager, error) { return manager, nil },
		f.controllerID, coremodel.CAAS, config, service.Addresses, f.apiPort))
}

func (f *k8sFinaliser) verifyNonce(ctx context.Context) error {
	rawNonce, err := os.ReadFile(f.noncePath)
	if err != nil {
		return errors.Errorf("reading replacement introduction nonce: %w", err)
	}
	nonce := strings.TrimSpace(string(rawNonce))
	if nonce == "" {
		return errors.New("empty replacement introduction nonce")
	}
	valid, err := f.passwords.ValidateControllerNodeNonce(ctx, f.controllerID, nonce)
	if err != nil {
		return errors.Capture(err)
	}
	if !valid {
		return errors.New("replacement introduction nonce disagrees with persisted nonce")
	}
	return nil
}

// controllerService looks up the replacement Service and requires its provider
// ID and addresses before they can be recorded in the recovered model.
func (f *k8sFinaliser) controllerService(ctx context.Context) (bootstrap.ServiceManager, *caas.Service, error) {
	manager, err := f.serviceManager(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	service, err := manager.GetService(ctx, k8sconstants.JujuControllerStackName, true)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	if service == nil || service.Id == "" {
		return nil, nil, errors.New("replacement controller service has not been provisioned")
	}
	if len(service.Addresses) == 0 {
		return nil, nil, errors.New("replacement controller service has no API addresses")
	}
	return manager, service, nil
}

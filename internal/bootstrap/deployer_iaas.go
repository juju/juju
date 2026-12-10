// Copyright 2023 Canonical Ltd.
// Licensed under the LGPLv3, see LICENCE file for details.

package bootstrap

import (
	"context"

	"github.com/juju/juju/agent"
	corebase "github.com/juju/juju/core/base"
	corecharm "github.com/juju/juju/core/charm"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/status"
	domainapplication "github.com/juju/juju/domain/application"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationservice "github.com/juju/juju/domain/application/service"
	"github.com/juju/juju/domain/deployment/charm"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/internal/errors"
)

// HostBaseFunc is a function type that returns a corebase.Base and an error.
type HostBaseFunc func() (corebase.Base, error)

// IAASDeployerConfig holds the configuration for a IAASDeployer.
type IAASDeployerConfig struct {
	BaseDeployerConfig
	ApplicationService IAASApplicationService
	HostBaseFn         HostBaseFunc
}

// Validate validates the configuration.
func (c IAASDeployerConfig) Validate() error {
	if err := c.BaseDeployerConfig.Validate(); err != nil {
		return errors.Capture(err)
	}
	if c.ApplicationService == nil {
		return errors.Errorf("ApplicationService %w", coreerrors.NotValid)
	}
	if c.HostBaseFn == nil {
		return errors.Errorf("HostBaseFn %w", coreerrors.NotValid)
	}
	return nil
}

// IAASDeployer deploys the controller charm for IAAS workloads.
type IAASDeployer struct {
	baseDeployer
	applicationService IAASApplicationService
	hostBaseFn         HostBaseFunc
}

var _ ControllerCharmDeployer = (*IAASDeployer)(nil)

// NewIAASDeployer returns a new ControllerCharmDeployer for IAAS workloads.
func NewIAASDeployer(config IAASDeployerConfig) (*IAASDeployer, error) {
	if err := config.Validate(); err != nil {
		return nil, errors.Capture(err)
	}
	// Machine controllers resolve their charm from the juju-controller package;
	// a misdirected bootstrap naming the Kubernetes package fails  here rather
	// than in the charm itself.
	if err := validateMachineControllerCharmPath(config.ControllerCharmPath); err != nil {
		return nil, errors.Capture(err)
	}
	return &IAASDeployer{
		baseDeployer:       makeBaseDeployer(config.BaseDeployerConfig, bootstrap.ControllerCharmName),
		applicationService: config.ApplicationService,
		hostBaseFn:         config.HostBaseFn,
	}, nil
}

// validateMachineControllerCharmPath rejects an explicit non-local Charmhub
// reference that names the Kubernetes controller charm package, whose charm
// manages the Kubernetes runtime paths and cannot run here, so a misdirected
// bootstrap fails actionably rather than in the charm itself.
func validateMachineControllerCharmPath(path string) error {
	if path == "" || corecharm.IsLocalCharmPath(path) {
		return nil
	}
	curl, err := charm.ParseURL(path)
	if err != nil {
		return errors.Errorf(
			"controller charm path %q is not a valid charm reference: %w", path, err,
		).Add(coreerrors.NotValid)
	}
	if curl.Name != bootstrap.ControllerCharmNameK8s {
		return nil
	}
	return errors.Errorf(
		"%q is the Kubernetes controller charm package; use %q or omit --controller-charm-path",
		curl.Name, bootstrap.ControllerCharmName,
	).Add(coreerrors.NotValid)
}

// ControllerCharmBase returns the base used for deploying the controller
// charm.
func (d *IAASDeployer) ControllerCharmBase() (corebase.Base, error) {
	base, err := d.hostBaseFn()
	if err != nil {
		return corebase.Base{}, errors.Errorf("getting host base: %w", err)
	}

	return corebase.ParseBase(base.OS, base.Channel.String())
}

// EnsureControllerApplication creates the IAAS controller application if needed
// and ensures it is exposed.
func (d *IAASDeployer) EnsureControllerApplication(ctx context.Context, info DeployCharmInfo) error {
	if err := info.Validate(); err != nil {
		return errors.Capture(err)
	}

	origin := *info.Origin

	cfg, err := d.createCharmSettings(info.Charm)
	if err != nil {
		return errors.Errorf("creating charm settings: %w", err)
	}

	downloadInfo, err := d.controllerDownloadInfo(info.URL.Schema, info.DownloadInfo)
	if err != nil {
		return errors.Errorf("creating download info: %w", err)
	}

	if _, err := d.applicationService.CreateIAASApplication(ctx,
		bootstrap.ControllerApplicationName,
		info.Charm,
		origin,
		applicationservice.AddApplicationArgs{
			// The charm reference name is the Charmhub package name
			// resolved by the deployer, taken from the deployed charm's
			// URL rather than the raw bootstrap override, so decorated
			// references such as "ch:juju-controller-obscura" are
			// recorded by package name. It is also what status reports
			// as the charm name.
			ReferenceName:        info.URL.Name,
			CharmStoragePath:     info.ArchivePath,
			CharmObjectStoreUUID: info.ObjectStoreUUID,
			DownloadInfo:         downloadInfo,
			ApplicationConfig:    cfg,
			ApplicationSettings: domainapplication.ApplicationSettings{
				Trust: true,
			},
			ApplicationStatus: &status.StatusInfo{
				Status: status.Unset,
				Since:  new(d.clock.Now()),
			},
			Constraints: d.constraints,
			CharmKind:   applicationservice.CharmKindController,
		},
		applicationservice.AddIAASUnitArg{
			Nonce: new(agent.BootstrapNonce),
		},
	); err != nil && !errors.Is(err, applicationerrors.ApplicationAlreadyExists) {
		return errors.Errorf("creating IAAS controller application: %w", err)
	}

	return d.ensureControllerApplicationExposed(ctx)
}

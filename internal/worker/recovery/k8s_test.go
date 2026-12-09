// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/caas"
	"github.com/juju/juju/controller"
	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/controllernode"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/bootstrap"
)

type k8sSuite struct{ coretesting.BaseSuite }

func TestK8sSuite(t *stdtesting.T) {
	testhelpers.PrintGoroutineLeaks(t, func(t *stdtesting.T) { tc.Run(t, &k8sSuite{}) })
}

type fakeRecoveryServices struct {
	environs.BootstrapEnviron
	allowMachine                          bool
	machinePassword, nodePassword, nonce  string
	instanceID, appName, providerID, fqdn string
	service                               *caas.Service
	addresses                             network.ProviderAddresses
	apiArgs                               controllernode.SetAPIAddressArgs
}

func (f *fakeRecoveryServices) SetApplicationPassword(context.Context, coreapplication.UUID, string) error {
	return errors.New("unexpected application password mutation")
}
func (f *fakeRecoveryServices) SetUnitPassword(context.Context, unit.Name, string) error {
	return errors.New("unexpected unit password mutation")
}
func (f *fakeRecoveryServices) SetMachinePassword(_ context.Context, _ machine.Name, pw string) error {
	if !f.allowMachine {
		return errors.New("unexpected machine password mutation")
	}
	f.machinePassword = pw
	return nil
}
func (f *fakeRecoveryServices) SetControllerNodePassword(_ context.Context, _, pw string) error {
	if !f.allowMachine {
		return errors.New("unexpected controller node password mutation")
	}
	f.nodePassword = pw
	return nil
}
func (f *fakeRecoveryServices) EnsureControllerNodeNonce(_ context.Context, _, nonce string) (string, error) {
	if f.nonce == "" {
		f.nonce = nonce
	}
	return f.nonce, nil
}
func (f *fakeRecoveryServices) UpdateK8sService(_ context.Context, app, id string, addrs network.ProviderAddresses) error {
	f.appName, f.providerID, f.addresses = app, id, addrs
	return nil
}
func (f *fakeRecoveryServices) GetService(context.Context, string, bool) (*caas.Service, error) {
	return f.service, nil
}
func (f *fakeRecoveryServices) ControllerUnitFQDN(int) string { return f.fqdn }
func (f *fakeRecoveryServices) ControllerConfig(context.Context) (controller.Config, error) {
	return controller.Config{}, nil
}
func (f *fakeRecoveryServices) SetAPIAddresses(_ context.Context, args controllernode.SetAPIAddressArgs) error {
	f.apiArgs = args
	return nil
}
func (f *fakeRecoveryServices) GetAllSpaces(context.Context) (network.SpaceInfos, error) {
	return nil, nil
}
func (f *fakeRecoveryServices) SpaceByName(context.Context, network.SpaceName) (*network.SpaceInfo, error) {
	return nil, nil
}
func (f *fakeRecoveryServices) ReloadSpaces(context.Context) error { return nil }
func (f *fakeRecoveryServices) GetMachineUUID(context.Context, machine.Name) (machine.UUID, error) {
	return "machine-uuid-0", nil
}
func (f *fakeRecoveryServices) SetMachineCloudInstance(context.Context, machine.UUID, instance.Id, string, string, *instance.HardwareCharacteristics) error {
	return errors.New("unexpected SetMachineCloudInstance")
}
func (f *fakeRecoveryServices) GetInstanceIDAndName(context.Context, machine.UUID) (instance.Id, string, error) {
	return instance.Id(f.instanceID), "", nil
}
func (f *fakeRecoveryServices) BootstrapControllerAddresses(context.Context) (network.ProviderAddresses, error) {
	return f.addresses, nil
}

func (s *k8sSuite) TestVerifyNonce(c *tc.C) {
	noncePath := filepath.Join(c.MkDir(), cloudconfig.NonceFile)
	c.Check(verifyK8sControllerNonce(c.Context(), &fakeRecoveryServices{}, "0", noncePath), tc.ErrorIs, os.ErrNotExist)

	c.Assert(os.WriteFile(noncePath, []byte(" \n\t "), 0o600), tc.ErrorIsNil)
	c.Check(verifyK8sControllerNonce(c.Context(), &fakeRecoveryServices{}, "0", noncePath), tc.ErrorMatches, "empty replacement introduction nonce")

	c.Assert(os.WriteFile(noncePath, []byte("target-nonce\n"), 0o600), tc.ErrorIsNil)
	c.Assert(verifyK8sControllerNonce(c.Context(), &fakeRecoveryServices{nonce: "target-nonce"}, "0", noncePath), tc.ErrorIsNil)
	c.Check(verifyK8sControllerNonce(c.Context(), &fakeRecoveryServices{nonce: "previous-nonce"}, "0", noncePath),
		tc.ErrorMatches, "replacement introduction nonce disagrees with persisted nonce")
}

func (s *k8sSuite) TestFinaliseK8sController(c *tc.C) {
	dataDir := c.MkDir()
	c.Assert(os.WriteFile(filepath.Join(dataDir, cloudconfig.NonceFile), []byte("pod-nonce\n"), 0o600), tc.ErrorIsNil)
	addrs := network.NewMachineAddresses([]string{"10.0.0.42"}, network.WithScope(network.ScopeCloudLocal)).AsProviderAddresses()
	f := &fakeRecoveryServices{
		nonce:   "pod-nonce",
		service: &caas.Service{Id: "svc-uid-1", Addresses: addrs},
		fqdn:    "controller-0.controller-service.controller-test.svc.cluster.local",
	}
	deps := k8sFinalisationDeps{
		controllerConfig: f, controllerNode: f, network: f, passwords: f, applications: f,
		serviceManager: func(context.Context) (bootstrap.ServiceManager, error) { return f, nil },
		controllerID:   "0", dataDir: dataDir, apiPort: 17070,
	}
	c.Assert(finaliseK8sController(c.Context(), deps), tc.ErrorIsNil)
	c.Check(f.appName, tc.Equals, coreapplication.ControllerApplicationName)
	c.Check(f.providerID, tc.Equals, "svc-uid-1")
	c.Check(f.apiArgs.APIPort, tc.Equals, 17070)
	c.Check(f.apiArgs.SharedAddresses.Clients, tc.HasLen, 1)
	c.Check(f.apiArgs.Addresses["0"].Peers[0].Value, tc.Equals, f.fqdn)

	f.service = &caas.Service{}
	c.Check(finaliseK8sController(c.Context(), deps), tc.ErrorMatches, "replacement controller service has not been provisioned")
	f.service = &caas.Service{Id: "svc-uid-1"}
	c.Check(finaliseK8sController(c.Context(), deps), tc.ErrorMatches, "replacement controller service has no API addresses")
}

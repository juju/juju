// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	stdtesting "testing"

	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/caas"
	"github.com/juju/juju/controller"
	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/domain/controllernode"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalrecovery "github.com/juju/juju/internal/recovery"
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
	machinePassword, nodePassword         string
	nonces                                map[string]string
	instanceID, appName, providerID, fqdn string
	service                               *caas.Service
	addresses                             network.ProviderAddresses
	apiArgs                               controllernode.SetAPIAddressArgs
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
func (f *fakeRecoveryServices) ValidateControllerNodeNonce(_ context.Context, controllerID, nonce string) (bool, error) {
	stored, found := f.nonces[controllerID]
	return found && stored == nonce, nil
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
func (f *fakeRecoveryServices) GetInstanceIDAndName(context.Context, machine.UUID) (instance.Id, string, error) {
	return instance.Id(f.instanceID), "", nil
}
func (f *fakeRecoveryServices) BootstrapControllerAddresses(context.Context) (network.ProviderAddresses, error) {
	return f.addresses, nil
}

func (s *k8sSuite) TestVerifyNonce(c *tc.C) {
	f := &k8sFinaliser{
		controllerID: "0",
		noncePath:    filepath.Join(c.MkDir(), cloudconfig.NonceFile),
		passwords:    &fakeRecoveryServices{nonces: map[string]string{"0": "target-nonce"}},
	}
	c.Check(f.verifyNonce(c.Context()), tc.ErrorIs, os.ErrNotExist)

	c.Assert(os.WriteFile(f.noncePath, []byte(" \n\t "), 0o600), tc.ErrorIsNil)
	c.Check(f.verifyNonce(c.Context()), tc.ErrorMatches, "empty replacement introduction nonce")

	c.Assert(os.WriteFile(f.noncePath, []byte("target-nonce\n"), 0o600), tc.ErrorIsNil)
	c.Assert(f.verifyNonce(c.Context()), tc.ErrorIsNil)
}

func (s *k8sSuite) TestUnverifiedNonceKeepsGateClosed(c *tc.C) {
	for _, nonces := range []map[string]string{
		{"1": "pod-nonce"},
		{"0": "previous-nonce"},
	} {
		dir, sum := c.MkDir(), strings.Repeat("a", 64)
		c.Assert(internalrecovery.WriteMarker(dir, internalrecovery.InitialisedFile, sum), tc.ErrorIsNil)
		noncePath := filepath.Join(dir, cloudconfig.NonceFile)
		c.Assert(os.WriteFile(noncePath, []byte("pod-nonce\n"), 0o600), tc.ErrorIsNil)
		gate := &completion{}
		services := &fakeRecoveryServices{nonces: nonces}
		w, err := NewWorker(WorkerConfig{
			DataDir:     dir,
			Checksum:    sum,
			FlagService: gate,
			Unlocker:    gate,
			Logger:      loggertesting.WrapCheckLog(c),
			Finaliser:   services.k8sFinaliser(noncePath),
		})
		c.Assert(err, tc.ErrorIsNil)
		defer workertest.DirtyKill(c, w)
		c.Check(workertest.CheckKilled(c, w), tc.ErrorMatches, "replacement introduction nonce disagrees with persisted nonce")
		c.Check(gate.unlocked, tc.IsFalse)
		c.Check(gate.calls, tc.Equals, 0)
		done, err := internalrecovery.HasMarker(dir, internalrecovery.CompletedFile, sum)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(done, tc.IsFalse)
	}
}

func (s *k8sSuite) TestFinaliseK8sController(c *tc.C) {
	noncePath := filepath.Join(c.MkDir(), cloudconfig.NonceFile)
	c.Assert(os.WriteFile(noncePath, []byte("pod-nonce\n"), 0o600), tc.ErrorIsNil)
	addrs := network.NewMachineAddresses([]string{"10.0.0.42"}, network.WithScope(network.ScopeCloudLocal)).AsProviderAddresses()
	f := &fakeRecoveryServices{
		nonces:  map[string]string{"0": "pod-nonce"},
		service: &caas.Service{Id: "svc-uid-1", Addresses: addrs},
		fqdn:    "controller-0.controller-service.controller-test.svc.cluster.local",
	}
	finaliser := f.k8sFinaliser(noncePath)
	c.Assert(finaliser.Finalise(c.Context()), tc.ErrorIsNil)
	c.Check(f.appName, tc.Equals, coreapplication.ControllerApplicationName)
	c.Check(f.providerID, tc.Equals, "svc-uid-1")
	c.Check(f.apiArgs.APIPort, tc.Equals, 17070)
	c.Check(f.apiArgs.SharedAddresses.Clients, tc.HasLen, 1)
	c.Check(f.apiArgs.Addresses["0"].Peers[0].Value, tc.Equals, f.fqdn)

	f.service = &caas.Service{}
	c.Check(finaliser.Finalise(c.Context()), tc.ErrorMatches, "replacement controller service has not been provisioned")
	f.service = &caas.Service{Id: "svc-uid-1"}
	c.Check(finaliser.Finalise(c.Context()), tc.ErrorMatches, "replacement controller service has no API addresses")
}

func (f *fakeRecoveryServices) k8sFinaliser(noncePath string) *k8sFinaliser {
	return &k8sFinaliser{
		controllerConfig: f,
		controllerNode:   f,
		network:          f,
		passwords:        f,
		applications:     f,
		serviceManager:   func(context.Context) (bootstrap.ServiceManager, error) { return f, nil },
		controllerID:     "0",
		noncePath:        noncePath,
		apiPort:          17070,
	}
}

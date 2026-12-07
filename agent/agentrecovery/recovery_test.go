// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agentrecovery

import (
	"context"
	"testing"

	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/logger"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/user"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
	jujutesting "github.com/juju/juju/internal/testing"
)

type recoverySuite struct {
	testhelpers.IsolationSuite
}

func TestRecoverySuite(t *testing.T) {
	tc.Run(t, &recoverySuite{})
}

func (s *recoverySuite) TestInitialisePrechecks(c *tc.C) {
	log := loggertesting.WrapCheckLog(c)
	const modelUUID = "c0ffee00-aaaa-2222-3333-444455556666"
	cfg := newTestAgentConfig(c, c.MkDir(), modelUUID, "secret", true)
	noSecretCfg := newTestAgentConfig(c, c.MkDir(), modelUUID, "secret", true)
	noSecretCfg.SetOldPassword("")
	noCtrlCfg := newTestAgentConfig(c, c.MkDir(), modelUUID, "secret", false)

	failIfCalled := func(
		context.Context, database.BootstrapNodeManager, string, string, logger.Logger, database.ReplayFunc,
	) error {
		c.Fatalf("recoverDqlite must not be called when prechecks fail")
		return nil
	}

	err := Initialise(c.Context(), InitialiseParams{Config: cfg}, nil, log)
	c.Check(err, tc.ErrorMatches, "missing Dqlite recovery initialiser")

	err = Initialise(c.Context(), InitialiseParams{Config: noCtrlCfg}, failIfCalled, log)
	c.Check(err, tc.ErrorMatches, "missing controller agent information")

	err = Initialise(c.Context(), InitialiseParams{Config: noSecretCfg}, failIfCalled, log)
	c.Check(err, tc.ErrorMatches, "missing recovery admin password")
	err = Initialise(c.Context(), InitialiseParams{}, failIfCalled, log)
	c.Check(err, tc.ErrorMatches, "missing replacement agent config")
	err = Initialise(c.Context(), InitialiseParams{Config: cfg}, failIfCalled, log)
	c.Check(err, tc.ErrorMatches, "missing replacement agent password")
	err = Initialise(c.Context(), InitialiseParams{
		Config: cfg, AgentPassword: "password", K8s: &K8sReplacement{},
	}, failIfCalled, log)
	c.Check(err, tc.ErrorMatches, "Kubernetes replacement details must match the controller cloud type")
}

func (s *recoverySuite) TestReconciliationParamsMachine(c *tc.C) {
	const modelUUID = "c0ffee00-aaaa-2222-3333-444455556666"
	dataDir := c.MkDir()
	cfg := newTestAgentConfig(c, dataDir, modelUUID, "secret", true)
	hw := &instance.HardwareCharacteristics{
		Arch:             new("amd64"),
		Mem:              new(uint64(0)),
		CpuCores:         new(uint64(0)),
		CpuPower:         new(uint64(100)),
		RootDisk:         new(uint64(4096)),
		RootDiskSource:   new("pool-a"),
		AvailabilityZone: new("az-1"),
		VirtType:         new("container"),
		Tags:             new([]string{"k=v"}),
	}
	cred := cloud.NewCredential(cloud.AccessKeyAuthType, map[string]string{"access-key": "id"})
	params := recovery.Params{
		MachineName: "7",
		Node: instancecfg.StateInitializationParams{
			BootstrapMachineInstanceId:              "juju-inst-7",
			BootstrapMachineDisplayName:             "disp-7",
			BootstrapMachineHardwareCharacteristics: hw,
			ControllerCloud:                         cloud.Cloud{Name: "lxd", Type: "lxd"},
			ControllerCloudCredential:               &cred,
		},
	}

	got := reconciliationParams(cfg, params, nil)
	c.Check(got.ControllerID, tc.Equals, "7")
	c.Check(got.ControllerModelUUID, tc.Equals, coremodel.UUID(modelUUID))
	c.Check(got.DataDir, tc.Equals, dataDir)
	c.Check(got.ControllerUnitPatch, tc.IsNil)
	c.Assert(got.ControllerCredential, tc.NotNil)
	c.Check(got.ControllerCredential.AuthType(), tc.Equals, cloud.AccessKeyAuthType)
	c.Check(got.ControllerCredential.Attributes(), tc.DeepEquals, map[string]string{"access-key": "id"})
	c.Assert(got.MachinePatch, tc.NotNil)
	c.Check(got.MachinePatch.MachineName, tc.Equals, coremachine.Name("7"))
	c.Check(got.MachinePatch.InstanceID, tc.Equals, instance.Id("juju-inst-7"))
	c.Check(got.MachinePatch.DisplayName, tc.Equals, "disp-7")
	c.Check(got.MachinePatch.Nonce, tc.Equals, "test-nonce")
	c.Check(got.MachinePatch.HardwareCharacteristics, tc.DeepEquals, hw)
}

func (s *recoverySuite) TestReconciliationParamsK8s(c *tc.C) {
	const modelUUID = "c0ffee00-aaaa-2222-3333-444455556666"
	dataDir := c.MkDir()
	cfg := newTestAgentConfig(c, dataDir, modelUUID, "secret", true)
	params := recovery.Params{
		MachineName: "0",
		Node: instancecfg.StateInitializationParams{
			ControllerCloud: cloud.Cloud{Name: "myk8s", Type: cloud.CloudTypeKubernetes},
		},
	}

	got := reconciliationParams(cfg, params, &K8sReplacement{PodFQDN: "controller-0.svc"})
	c.Check(got.ControllerID, tc.Equals, "0")
	c.Check(got.ControllerModelUUID, tc.Equals, coremodel.UUID(modelUUID))
	c.Check(got.DataDir, tc.Equals, dataDir)
	c.Check(got.MachinePatch, tc.IsNil)
	c.Assert(got.ControllerUnitPatch, tc.NotNil)
	c.Check(got.ControllerUnitPatch.UnitName, tc.Equals, coreunit.Name("controller/0"))
	c.Check(got.ControllerUnitPatch.PodProviderID, tc.Equals, "controller-0")
	c.Check(got.ControllerUnitPatch.FQDN, tc.Equals, "controller-0.svc")
}

type stubAdminUsers struct {
	user      user.User
	getErr    error
	enableErr error
	enabled   bool
}

func (u *stubAdminUsers) GetUserByName(_ context.Context, _ user.Name) (user.User, error) {
	return u.user, u.getErr
}

func (u *stubAdminUsers) EnableUserAuthentication(_ context.Context, _ user.Name) error {
	u.enabled = true
	return u.enableErr
}

func (s *recoverySuite) TestEnsureAdminAuthenticationEnabled(c *tc.C) {
	log := loggertesting.WrapCheckLog(c)

	active := &stubAdminUsers{user: user.User{Name: user.AdminUserName, Disabled: false}}
	c.Assert(ensureAdminAuthenticationEnabled(c.Context(), active, log), tc.ErrorIsNil)
	c.Check(active.enabled, tc.IsFalse)

	disabled := &stubAdminUsers{user: user.User{Name: user.AdminUserName, Disabled: true}}
	c.Assert(ensureAdminAuthenticationEnabled(c.Context(), disabled, log), tc.ErrorIsNil)
	c.Check(disabled.enabled, tc.IsTrue)

	getErr := errors.New("lookup failed")
	failingGet := &stubAdminUsers{getErr: getErr}
	c.Check(ensureAdminAuthenticationEnabled(c.Context(), failingGet, log), tc.ErrorIs, getErr)

	enableErr := errors.New("enable failed")
	failingEnable := &stubAdminUsers{user: user.User{Name: user.AdminUserName, Disabled: true}, enableErr: enableErr}
	c.Check(ensureAdminAuthenticationEnabled(c.Context(), failingEnable, log), tc.ErrorIs, enableErr)
}

func newTestAgentConfig(c *tc.C, dataDir, modelUUID, oldPassword string, withController bool) agent.ConfigSetterWriter {
	c.Helper()
	params := agent.AgentConfigParams{
		Paths:             agent.Paths{DataDir: dataDir},
		Tag:               names.NewMachineTag("7"),
		UpgradedToVersion: jujuversion.Current,
		Password:          oldPassword,
		Nonce:             "test-nonce",
		Controller:        jujutesting.ControllerTag,
		Model:             names.NewModelTag(modelUUID),
		APIAddresses:      []string{"127.0.0.1:17070"},
		CACert:            jujutesting.CACert,
	}
	if !withController {
		cfg, err := agent.NewAgentConfig(params)
		c.Assert(err, tc.ErrorIsNil)
		return cfg
	}
	cfg, err := agent.NewStateMachineConfig(params, controller.ControllerAgentInfo{
		Cert:           jujutesting.ServerCert,
		PrivateKey:     jujutesting.ServerKey,
		CAPrivateKey:   jujutesting.CAKey,
		APIPort:        17070,
		SystemIdentity: "sys-id",
	})
	c.Assert(err, tc.ErrorIsNil)
	return cfg
}

// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"context"
	"fmt"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/errors"
	"github.com/juju/tc"

	"github.com/juju/juju/api/base"
	"github.com/juju/juju/api/jujuclient"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/juju/commands/mocks"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs/sync"
	toolstesting "github.com/juju/juju/environs/tools/testing"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
)

func newUpgradeControllerCommandForTest(
	store jujuclient.ClientStore,
	modelConfigAPI ModelConfigAPI,
	modelUpgrader ModelUpgraderAPI,
	options ...modelcmd.WrapControllerOption,
) cmd.Command {
	command := &upgradeControllerCommand{
		modelConfigAPI:   modelConfigAPI,
		modelUpgraderAPI: modelUpgrader,
	}
	command.SetClientStore(store)
	return modelcmd.WrapController(command, options...)
}

type upgradeControllerSuite struct {
	testhelpers.IsolationSuite

	modelConfigAPI *mocks.MockModelConfigAPI
	modelUpgrader  *mocks.MockModelUpgraderAPI
	store          *mocks.MockClientStore
}

func TestUpgradeControllerSuite(t *testing.T) {
	tc.Run(t, &upgradeControllerSuite{})
}

func (s *upgradeControllerSuite) upgradeControllerCommand(c *tc.C, isCAAS bool) (*gomock.Controller, cmd.Command) {
	ctrl := gomock.NewController(c)
	s.modelConfigAPI = mocks.NewMockModelConfigAPI(ctrl)
	s.modelUpgrader = mocks.NewMockModelUpgraderAPI(ctrl)
	s.store = mocks.NewMockClientStore(ctrl)

	s.modelConfigAPI.EXPECT().Close().AnyTimes()
	s.modelUpgrader.EXPECT().Close().AnyTimes()

	s.store.EXPECT().CurrentController().AnyTimes().Return("c-1", nil)
	s.store.EXPECT().ControllerByName("c-1").AnyTimes().Return(&jujuclient.ControllerDetails{
		APIEndpoints: []string{"0.1.2.3:1234"},
	}, nil)
	s.store.EXPECT().CurrentModel("c-1").AnyTimes().Return("m-1", nil)
	s.store.EXPECT().AccountDetails("c-1").AnyTimes().Return(&jujuclient.AccountDetails{User: "foo", LastKnownAccess: "superuser"}, nil)
	cookieJar := mocks.NewMockCookieJar(ctrl)
	cookieJar.EXPECT().Save().AnyTimes().Return(nil)
	s.store.EXPECT().CookieJar("c-1").AnyTimes().Return(cookieJar, nil)

	modelType := model.IAAS
	if isCAAS {
		modelType = model.CAAS
	}

	s.store.EXPECT().BootstrapConfigForController("c-1").AnyTimes().Return(
		nil, errors.NotFoundf("bootstrap config for controller c-1"),
	)
	s.store.EXPECT().ModelByName("c-1", "admin/controller").AnyTimes().Return(&jujuclient.ModelDetails{
		ModelUUID: coretesting.ModelTag.Id(),
		ModelType: modelType,
	}, nil)

	return ctrl, newUpgradeControllerCommandForTest(s.store,
		s.modelConfigAPI, s.modelUpgrader,
	)
}

// TestControllerModelFromStoreByUUID ensures that a qualified controller
// model is found by its UUID when there is no admin qualified controller
// model.
func (s *upgradeControllerSuite) TestControllerModelFromStoreByUUID(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	controllerModelUUID := coretesting.ModelTag.Id()
	store.EXPECT().BootstrapConfigForController("c-1").Return(&jujuclient.BootstrapConfig{
		ControllerModelUUID: controllerModelUUID,
	}, nil)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(
		nil, errors.NotFoundf("model c-1:admin/controller"),
	)
	store.EXPECT().AllModels("c-1").Return(map[string]jujuclient.ModelDetails{
		"admin/default": {
			ModelUUID: "11111111-1111-4111-8111-111111111111",
			ModelType: model.IAAS,
		},
		"prod7@jaas/controller": {
			ModelUUID: controllerModelUUID,
			ModelType: model.IAAS,
		},
	}, nil)

	name, details, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "prod7@jaas/controller")
	c.Check(details, tc.DeepEquals, &jujuclient.ModelDetails{
		ModelUUID: controllerModelUUID,
		ModelType: model.IAAS,
	})
}

// TestControllerModelFromStoreNoBootstrapConfig ensures that the admin
// qualified controller model is used when there is no bootstrap config, e.g.
// for a registered controller.
func (s *upgradeControllerSuite) TestControllerModelFromStoreNoBootstrapConfig(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	expected := &jujuclient.ModelDetails{
		ModelUUID: coretesting.ModelTag.Id(),
		ModelType: model.IAAS,
	}
	store.EXPECT().BootstrapConfigForController("c-1").Return(
		nil, errors.NotFoundf("bootstrap config for controller c-1"),
	)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(expected, nil)

	name, details, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "admin/controller")
	c.Check(details, tc.Equals, expected)
}

// TestControllerModelFromStoreAdminQualified ensures that the common case, an
// admin qualified controller model whose UUID matches the bootstrap config,
// is returned without scanning all models.
func (s *upgradeControllerSuite) TestControllerModelFromStoreAdminQualified(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	expected := &jujuclient.ModelDetails{
		ModelUUID: coretesting.ModelTag.Id(),
		ModelType: model.IAAS,
	}
	store.EXPECT().BootstrapConfigForController("c-1").Return(&jujuclient.BootstrapConfig{
		ControllerModelUUID: coretesting.ModelTag.Id(),
	}, nil)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(expected, nil)

	name, details, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "admin/controller")
	c.Check(details, tc.Equals, expected)
}

// TestControllerModelFromStoreAdminQualifiedUUIDMismatch ensures that a
// workload model named "admin/controller" on a controller with a qualified
// controller model is not mistaken for the controller model.
func (s *upgradeControllerSuite) TestControllerModelFromStoreAdminQualifiedUUIDMismatch(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	controllerModelUUID := coretesting.ModelTag.Id()
	workloadModelUUID := "11111111-1111-4111-8111-111111111111"
	store.EXPECT().BootstrapConfigForController("c-1").Return(&jujuclient.BootstrapConfig{
		ControllerModelUUID: controllerModelUUID,
	}, nil)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(&jujuclient.ModelDetails{
		ModelUUID: workloadModelUUID,
		ModelType: model.IAAS,
	}, nil)
	store.EXPECT().AllModels("c-1").Return(map[string]jujuclient.ModelDetails{
		"admin/controller": {
			ModelUUID: workloadModelUUID,
			ModelType: model.IAAS,
		},
		"prod7@jaas/controller": {
			ModelUUID: controllerModelUUID,
			ModelType: model.IAAS,
		},
	}, nil)

	name, details, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "prod7@jaas/controller")
	c.Check(details, tc.DeepEquals, &jujuclient.ModelDetails{
		ModelUUID: controllerModelUUID,
		ModelType: model.IAAS,
	})
}

// TestControllerModelFromStoreNotFound ensures that a not found error is
// returned when no model in the store has the controller model UUID, rather
// than falling back to an unrelated model.
func (s *upgradeControllerSuite) TestControllerModelFromStoreNotFound(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	store.EXPECT().BootstrapConfigForController("c-1").Return(&jujuclient.BootstrapConfig{
		ControllerModelUUID: coretesting.ModelTag.Id(),
	}, nil)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(
		nil, errors.NotFoundf("model c-1:admin/controller"),
	)
	store.EXPECT().AllModels("c-1").Return(map[string]jujuclient.ModelDetails{
		"admin/default": {
			ModelUUID: "11111111-1111-4111-8111-111111111111",
			ModelType: model.IAAS,
		},
	}, nil)

	_, _, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIs, errors.NotFound)
	c.Check(err, tc.ErrorMatches, `controller model "deadbeef-0bad-400d-8000-4b1d0d06f00d" for controller "c-1" not found`)
}

// TestControllerModelFromStoreNoBootstrapConfigNotFound ensures that the not
// found error for the admin qualified controller model is returned when there
// is no bootstrap config to find the controller model by UUID.
func (s *upgradeControllerSuite) TestControllerModelFromStoreNoBootstrapConfigNotFound(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	store.EXPECT().BootstrapConfigForController("c-1").Return(
		nil, errors.NotFoundf("bootstrap config for controller c-1"),
	)
	store.EXPECT().ModelByName("c-1", "admin/controller").Return(
		nil, errors.NotFoundf("model c-1:admin/controller"),
	)

	_, _, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorIs, errors.NotFound)
	c.Check(err, tc.ErrorMatches, `model c-1:admin/controller not found`)
}

// TestControllerModelFromStoreBootstrapConfigError ensures that unexpected
// errors reading the bootstrap config are returned.
func (s *upgradeControllerSuite) TestControllerModelFromStoreBootstrapConfigError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	store.EXPECT().BootstrapConfigForController("c-1").Return(nil, errors.New("boom"))

	_, _, err := controllerModelFromStore(store, "c-1")
	c.Assert(err, tc.ErrorMatches, "boom")
}

// fakeModelSummariesAPI is a ModelSummariesAPI returning fixed summaries.
type fakeModelSummariesAPI struct {
	summaries []base.UserModelSummary
	err       error

	gotUser string
	gotAll  bool
	closed  bool
}

func (f *fakeModelSummariesAPI) ListModelSummaries(_ context.Context, user string, all bool) ([]base.UserModelSummary, error) {
	f.gotUser, f.gotAll = user, all
	return f.summaries, f.err
}

func (f *fakeModelSummariesAPI) Close() error {
	f.closed = true
	return nil
}

// TestControllerModelFromController ensures that the controller model is
// found from the controller's model summaries, by its controller flag rather
// than its name, and recorded in the client store. This covers clients that
// did not bootstrap a controller with a qualified controller model.
func (s *upgradeControllerSuite) TestControllerModelFromController(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	controllerModelUUID := coretesting.ModelTag.Id()
	api := &fakeModelSummariesAPI{
		summaries: []base.UserModelSummary{{
			UUID:      "11111111-1111-4111-8111-111111111111",
			Name:      "controller",
			Qualifier: "admin",
			Type:      model.IAAS,
		}, {
			UUID:         controllerModelUUID,
			Name:         "controller",
			Qualifier:    "prod7@jaas",
			Type:         model.CAAS,
			IsController: true,
		}},
	}
	expected := jujuclient.ModelDetails{
		ModelUUID: controllerModelUUID,
		ModelType: model.CAAS,
	}
	store.EXPECT().UpdateModel("c-1", "prod7@jaas/controller", expected).Return(nil)

	command := &upgradeControllerCommand{modelSummariesAPI: api}
	name, details, err := command.controllerModelFromController(c.Context(), store, "c-1", "admin")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "prod7@jaas/controller")
	c.Check(details, tc.DeepEquals, &expected)

	// All models are listed, as the controller model is not owned by the
	// user, and the client is closed.
	c.Check(api.gotUser, tc.Equals, "admin")
	c.Check(api.gotAll, tc.IsTrue)
	c.Check(api.closed, tc.IsTrue)
}

// TestControllerModelFromControllerNotFound ensures that a not found error is
// returned when no model summary is flagged as the controller model.
func (s *upgradeControllerSuite) TestControllerModelFromControllerNotFound(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	api := &fakeModelSummariesAPI{
		summaries: []base.UserModelSummary{{
			UUID:      "11111111-1111-4111-8111-111111111111",
			Name:      "default",
			Qualifier: "admin",
			Type:      model.IAAS,
		}},
	}

	command := &upgradeControllerCommand{modelSummariesAPI: api}
	_, _, err := command.controllerModelFromController(c.Context(), store, "c-1", "admin")
	c.Assert(err, tc.ErrorIs, errors.NotFound)
	c.Check(err, tc.ErrorMatches, `controller model for controller "c-1" not found`)
}

// TestControllerModelFromControllerError ensures that errors listing the
// model summaries are returned.
func (s *upgradeControllerSuite) TestControllerModelFromControllerError(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()
	store := mocks.NewMockClientStore(ctrl)

	api := &fakeModelSummariesAPI{err: errors.New("boom")}

	command := &upgradeControllerCommand{modelSummariesAPI: api}
	_, _, err := command.controllerModelFromController(c.Context(), store, "c-1", "admin")
	c.Assert(err, tc.ErrorMatches, "boom")
	c.Check(api.closed, tc.IsTrue)
}

func (s *upgradeControllerSuite) TestUpgradeModelFailedCAASWithBuildAgent(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, true)
	defer ctrl.Finish()

	_, err := cmdtesting.RunCommand(c, cmd, `--build-agent`)
	c.Assert(err, tc.ErrorMatches, `--build-agent for k8s model upgrades not supported`)
}

func (s *upgradeControllerSuite) TestUpgradeModelProvidedAgentVersionUpToDate(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": coretesting.FakeVersionNumber.String(),
	})

	s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil)

	ctx, err := cmdtesting.RunCommand(c, cmd, "--agent-version", coretesting.FakeVersionNumber.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelFailedWithBuildAgentAndAgentVersion(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": coretesting.FakeVersionNumber.String(),
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
	)

	_, err := cmdtesting.RunCommand(c, cmd,
		"--build-agent",
		"--agent-version", semversion.MustParse("3.9.99").String(),
	)
	c.Assert(err, tc.ErrorMatches, `--build-agent cannot be used with --agent-version together`)
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersion(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		// TODO (hml) 19-oct-2022
		// Once upgrade from 2.9 to 3.0 is supported, go back to
		// using coretesting.FakeVersionNumber.String() in this
		// test.
		//"agent-version": coretesting.FakeVersionNumber.String(),
		"agent-version": "3.0.1",
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.MustParse("3.9.99"),
			"", false, false,
		).Return(semversion.MustParse("3.9.99"), nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", semversion.MustParse("3.9.99").String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, `
best version:
    3.9.99
`[1:])
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, `
started upgrade to 3.9.99
`[1:])
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionUploadLocalOfficial(c *tc.C) {
	s.resetOfficial(c, true)

	s.PatchValue(&jujuversion.Current, func() semversion.Number {
		v := jujuversion.Current
		v.Build = 0
		return v
	}())

	s.PatchValue(&CheckCanImplicitUpload,
		func(context.Context, model.ModelType, bool, semversion.Number, string, semversion.Number) bool {
			return true
		},
	)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	c.Assert(agentVersion.Build, tc.Equals, 0)
	builtVersion := coretesting.CurrentVersion()
	targetVersion := builtVersion.Number
	builtVersion.Build++
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion,
			"", false, false,
		).Return(
			semversion.Zero,
			errors.NotFoundf("available agent tool, upload required"),
		),
		s.modelUpgrader.EXPECT().UploadTools(gomock.Any(), gomock.Any(), builtVersion).Return(nil, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), builtVersion.Number,
			"", false, false,
		).Return(builtVersion.Number, nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, fmt.Sprintf(`
best version:
    %s
`, builtVersion.Number)[1:])
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, fmt.Sprintf(`
no prepackaged agent binaries available, using the local snap jujud %s
started upgrade to %s
`, builtVersion.Number, builtVersion.Number)[1:])
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionUploadLocalNonOfficial(c *tc.C) {
	s.reset(c)

	s.PatchValue(&jujuversion.Current, func() semversion.Number {
		v := jujuversion.Current
		v.Build = 0
		return v
	}())

	s.PatchValue(&CheckCanImplicitUpload,
		func(context.Context, model.ModelType, bool, semversion.Number, string, semversion.Number) bool {
			return true
		},
	)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	c.Assert(agentVersion.Build, tc.Equals, 0)
	builtVersion := coretesting.CurrentVersion()
	targetVersion := builtVersion.Number
	builtVersion.Build++
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion,
			"", false, false,
		).Return(
			semversion.Zero,
			errors.NotFoundf("available agent tool, upload required"),
		),
	)

	_, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.String(),
	)
	c.Assert(err, tc.ErrorMatches, "non official build not supported")
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionUploadLocalOfficialNoImplicitUpgrade(c *tc.C) {
	s.resetOfficial(c, true)

	s.PatchValue(&jujuversion.Current, func() semversion.Number {
		v := jujuversion.Current
		v.Build = 0
		return v
	}())

	s.PatchValue(&CheckCanImplicitUpload,
		func(context.Context, model.ModelType, bool, semversion.Number, string, semversion.Number) bool {
			return false
		},
	)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	c.Assert(agentVersion.Build, tc.Equals, 0)
	builtVersion := coretesting.CurrentVersion()
	targetVersion := builtVersion.Number
	builtVersion.Build++
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion,
			"", false, false,
		).Return(
			semversion.Zero,
			errors.NotFoundf("available agent tool, upload required"),
		),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionAlreadyUpToDate(c *tc.C) {
	s.reset(c)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	c.Assert(agentVersion.Build, tc.Equals, 0)
	targetVersion := coretesting.CurrentVersion()
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion.ToPatch(),
			"", false, false,
		).Return(
			semversion.Zero,
			errors.AlreadyExistsf("up to date"),
		),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.ToPatch().String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionFailedExpectUploadButWrongTargetVersion(c *tc.C) {
	s.reset(c)

	s.PatchValue(&CheckCanImplicitUpload,
		func(context.Context, model.ModelType, bool, semversion.Number, string, semversion.Number) bool {
			return true
		},
	)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	current := agentVersion
	current.Minor++ // local snap is newer.
	s.PatchValue(&jujuversion.Current, current)

	targetVersion := current
	targetVersion.Patch++ // wrong target version (It has to be equal to local snap version).
	c.Assert(targetVersion.Compare(current) == 0, tc.IsFalse)

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion,
			"", false, false,
		).Return(
			semversion.Zero,
			errors.NotFoundf("available agent tool, upload required"),
		),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionExpectUploadFailedDueToNotAllowed(c *tc.C) {
	s.reset(c)

	s.PatchValue(&CheckCanImplicitUpload,
		func(context.Context, model.ModelType, bool, semversion.Number, string, semversion.Number) bool {
			return false
		},
	)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	targetVersion := coretesting.CurrentVersion().Number
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), targetVersion,
			"", false, false,
		).Return(
			semversion.Zero,
			errors.NotFoundf("available agent tool, upload required"),
		),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", targetVersion.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionDryRun(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		// TODO (hml) 19-oct-2022
		// Once upgrade from 2.9 to 3.0 is supported, go back to
		// using coretesting.FakeVersionNumber.String() in this
		// test.
		//"agent-version": coretesting.FakeVersionNumber.String(),
		"agent-version": "3.0.1",
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.MustParse("3.9.99"),
			"", false, true,
		).Return(semversion.MustParse("3.9.99"), nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", semversion.MustParse("3.9.99").String(), "--dry-run",
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, `
best version:
    3.9.99
upgrade to this version by running
    juju upgrade-controller
`[1:])
}

func (s *upgradeControllerSuite) TestUpgradeModelWithAgentVersionGotBlockers(c *tc.C) {
	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		// TODO (hml) 19-oct-2022
		// Once upgrade from 2.9 to 3.0 is supported, go back to
		// using coretesting.FakeVersionNumber.String() in this
		// test.
		//"agent-version": coretesting.FakeVersionNumber.String(),
		"agent-version": "3.0.1",
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.MustParse("3.9.99"),
			"", false, false,
		).Return(semversion.Zero, errors.New(`
cannot upgrade to "3.9.99" due to issues with these models:
"admin/default":
- the model hosts deprecated ubuntu machine(s): bionic(3) (not supported)
`[1:])),
	)

	_, err := cmdtesting.RunCommand(c, cmd,
		"--agent-version", semversion.MustParse("3.9.99").String(),
	)
	c.Assert(err.Error(), tc.Equals, `
cannot upgrade to "3.9.99" due to issues with these models:
"admin/default":
- the model hosts deprecated ubuntu machine(s): bionic(3) (not supported)
`[1:])
}

func (s *upgradeControllerSuite) reset(c *tc.C) {
	s.resetOfficial(c, false)
}

func (s *upgradeControllerSuite) resetOfficial(c *tc.C, official bool) {
	s.PatchValue(&sync.BuildAgentTarball, func(
		build bool, stream string,
		getForceVersion func(semversion.Number) semversion.Number,
	) (*sync.BuiltAgent, error) {
		result, err := toolstesting.GetMockBuildTools(c)(build, stream, getForceVersion)
		if err != nil {
			return nil, err
		}
		result.Official = official
		return result, nil
	})
}

func (s *upgradeControllerSuite) TestUpgradeModelWithBuildAgent(c *tc.C) {
	s.reset(c)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})
	c.Assert(agentVersion.Build, tc.Equals, 0)
	builtVersion := coretesting.CurrentVersion()
	builtVersion.Build++
	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UploadTools(gomock.Any(), gomock.Any(), builtVersion).Return(nil, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), builtVersion.Number,
			"", false, false,
		).Return(builtVersion.Number, nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd, "--build-agent")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, fmt.Sprintf(`
best version:
    %s
`, builtVersion.Number)[1:])
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, fmt.Sprintf(`
no prepackaged agent binaries available, using local agent binary %s (built from source)
started upgrade to %s
`, builtVersion.Number, builtVersion.Number)[1:])
}

func (s *upgradeControllerSuite) TestUpgradeModelUpToDate(c *tc.C) {
	s.reset(c)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.Zero,
			"", false, false,
		).Return(semversion.Zero, errors.AlreadyExistsf("up to date")),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "no upgrades available\n")
}

func (s *upgradeControllerSuite) TestUpgradeModelUpgradeToPublishedVersion(c *tc.C) {
	s.reset(c)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.Zero,
			"", false, false,
		).Return(semversion.MustParse("3.9.99"), nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, `
best version:
    3.9.99
`[1:])
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, `
started upgrade to 3.9.99
`[1:])
}

func (s *upgradeControllerSuite) TestUpgradeModelWithStream(c *tc.C) {
	s.reset(c)

	ctrl, cmd := s.upgradeControllerCommand(c, false)
	defer ctrl.Finish()

	agentVersion := coretesting.FakeVersionNumber
	cfg := coretesting.FakeConfig().Merge(coretesting.Attrs{
		"agent-version": agentVersion.String(),
	})

	gomock.InOrder(
		s.modelConfigAPI.EXPECT().ModelGet(gomock.Any()).Return(cfg, nil),
		s.modelUpgrader.EXPECT().UpgradeModel(
			gomock.Any(),
			coretesting.ModelTag.Id(), semversion.Zero,
			"proposed", false, false,
		).Return(semversion.MustParse("3.9.99"), nil),
	)

	ctx, err := cmdtesting.RunCommand(c, cmd, "--agent-stream", "proposed")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, `
best version:
    3.9.99
`[1:])
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, `
started upgrade to 3.9.99
`[1:])
}

func (s *upgradeControllerSuite) TestCheckCanImplicitUploadIAASModel(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// Not IAAS model.
	canImplicitUpload := checkCanImplicitUpload(
		c.Context(),
		model.CAAS, true,
		semversion.MustParse("3.0.0"),
		"",
		semversion.MustParse("3.9.99.1"),
	)
	c.Check(canImplicitUpload, tc.IsFalse)

	// not official client.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, false,
		semversion.MustParse("3.9.99"),
		"",
		semversion.MustParse("3.0.0"),
	)
	c.Check(canImplicitUpload, tc.IsFalse)

	// non newer client.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("2.9.99"),
		"",
		semversion.MustParse("3.0.0"),
	)
	c.Check(canImplicitUpload, tc.IsFalse)

	// client version with build number.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("3.0.0.1"),
		"",
		semversion.MustParse("3.0.0"),
	)
	c.Check(canImplicitUpload, tc.IsTrue)

	// agent version with build number.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("3.0.0"),
		"",
		semversion.MustParse("3.0.0.1"),
	)
	c.Check(canImplicitUpload, tc.IsTrue)

	// both client and agent version with build number == 0.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("3.1.0"),
		"",
		semversion.MustParse("3.0.0"),
	)
	c.Check(canImplicitUpload, tc.IsFalse)

	// both client and agent version with build number == 0
	// but grade is devel.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("3.1.0"),
		"devel",
		semversion.MustParse("3.0.0"),
	)
	c.Check(canImplicitUpload, tc.IsTrue)

	// both client and agent version are the same
	// but grade is devel.
	canImplicitUpload = checkCanImplicitUpload(
		c.Context(),
		model.IAAS, true,
		semversion.MustParse("3.0.0.1"),
		"devel",
		semversion.MustParse("3.0.0.1"),
	)
	c.Check(canImplicitUpload, tc.IsTrue)

}

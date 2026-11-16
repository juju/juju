// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/juju/tc"

	coredatabase "github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	domainexport "github.com/juju/juju/domain/export"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

type serviceSuite struct{}

func TestServiceSuite(t *testing.T) { tc.Run(t, &serviceSuite{}) }

// Embedding the contract makes unexpected persistence calls fail the test.
type recordingState struct {
	State
	objectPaths  []domainrecovery.ObjectMetadataPath
	controller   *domainrecovery.ControllerDump
	model        *domainrecovery.ModelDump
	loadErr      error
	machinePatch *domainrecovery.MachinePatch
	unitMachine  string
	unitPatch    *domainrecovery.ControllerUnitAddressPatch
	credential   map[string]string
	machineName  string
}

func (st *recordingState) LoadControllerDump(_ context.Context, dump *domainrecovery.ControllerDump) error {
	st.controller = dump
	return st.loadErr
}

func (st *recordingState) LoadModelDump(_ context.Context, dump *domainrecovery.ModelDump) error {
	st.model = dump
	return st.loadErr
}

func (st *recordingState) withModelState(_ context.Context, _ string, load func(State) error) error {
	return load(st)
}

const controllerYAML = `version: 4.1.0
payload:
  controller:
  - uuid: source
    model_uuid: model
    target_version: 4.1.0
    api_port: null
    cert: null
    ca_cert: null
    private_key: null
    ca_private_key: null
    system_identity: null
`

func (s *serviceSuite) TestRequiredDependencies(c *tc.C) {
	_, err := NewService(nil, (&recordingState{}).withModelState)
	c.Assert(err, tc.ErrorMatches, "recovery requires controller state and a model state factory")
	_, err = NewService(&recordingState{}, nil)
	c.Assert(err, tc.ErrorMatches, "recovery requires controller state and a model state factory")
}

func (s *serviceSuite) TestControllerPolicies(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	data := controllerYAML + `  controller_node: []
  controller_api_address: []
  object_store_placement: []
  flag:
  - {name: bootstrap, value: true, description: ""}
`
	for range 2 {
		err := svc.LoadControllerDump(c.Context(), strings.NewReader(data))
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(st.controller, tc.NotNil)
		c.Check(st.controller.Present["controller_node"], tc.IsFalse)
		c.Check(st.controller.Present["controller_api_address"], tc.IsFalse)
		c.Check(st.controller.Present["object_store_placement"], tc.IsFalse)
		c.Check(st.controller.Present["flag"], tc.IsFalse)
		c.Check(st.controller.Present["controller"], tc.IsTrue)
	}
}

func (s *serviceSuite) TestControllerLoadRequiresControllerRow(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	err = svc.LoadControllerDump(c.Context(), strings.NewReader(`version: 4.1.0
payload:
  flag:
  - {name: bootstrap, value: true}
`))
	c.Check(err, tc.ErrorMatches, "controller dump has no controller row")
	c.Check(st.controller, tc.IsNil)
}

func (s *serviceSuite) TestControllerLoadRejectsUnsupportedVersion(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	err = svc.LoadControllerDump(c.Context(), strings.NewReader(`version: 3.6.0
payload:
  controller: []
`))
	c.Check(err, tc.ErrorMatches, `controller dump: unsupported dump format version "3.6.0".*`)
	c.Check(st.controller, tc.IsNil)
}

func (s *serviceSuite) TestControllerLoadPropagatesFailure(c *tc.C) {
	loadErr := errors.New("load failed")
	st := &recordingState{loadErr: loadErr}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	err = svc.LoadControllerDump(c.Context(), strings.NewReader(controllerYAML))
	c.Check(err, tc.ErrorIs, loadErr)
}

func (s *serviceSuite) TestLoadRejectsReadErrorsBeforePersistence(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, func(context.Context, string, func(State) error) error {
		c.Fatalf("opened a database for an unreadable model dump")
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	broken := func(data string) io.Reader {
		return io.MultiReader(strings.NewReader(data), iotest.ErrReader(errors.New("disk read failed")))
	}
	err = svc.LoadControllerDump(c.Context(), broken(controllerYAML))
	c.Check(err, tc.ErrorMatches, ".*disk read failed.*")
	c.Check(st.controller, tc.IsNil)
	err = svc.LoadModelDump(c.Context(), modelUUID, broken("version: 4.1.0\npayload:\n  model:\n"+modelRowYAML))
	c.Check(err, tc.ErrorMatches, ".*disk read failed.*")
}

func (s *serviceSuite) TestCancellationDuringDumpRead(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	err = svc.LoadControllerDump(ctx, cancelOnRead{cancel: cancel})
	c.Check(err, tc.ErrorIs, context.Canceled)
	c.Check(st.controller, tc.IsNil)
}

type cancelOnRead struct {
	cancel context.CancelFunc
}

func (r cancelOnRead) Read([]byte) (int, error) {
	r.cancel()
	return 0, context.Canceled
}

func (s *serviceSuite) TestModelLoadRejectsUnsupportedVersion(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	// Migration accepts 4.0.17, but recovery requires the native format.
	for _, version := range []string{"3.6.0", "4.0.17"} {
		data := strings.NewReader("version: " + version + "\npayload:\n  model:\n" + modelRowYAML)
		err := svc.LoadModelDump(c.Context(), modelUUID, data)
		c.Check(err, tc.ErrorMatches, fmt.Sprintf("model dump: unsupported dump format version %q: expected %q",
			version, domainexport.LatestSupportedPayloadVersion()))
		c.Check(st.model, tc.IsNil)
	}
}

func (s *serviceSuite) TestModelLoadValidatesUUID(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	err = svc.LoadModelDump(c.Context(), "", strings.NewReader("version: 4.1.0\npayload:\n  machine: []\n"))
	c.Check(err, tc.ErrorMatches, ".*")
	c.Check(st.model, tc.IsNil)
}

const modelUUID coremodel.UUID = "c0ffee00-aaaa-2222-3333-444455556666"

const modelRowYAML = `  - uuid: ` + string(modelUUID) + `
    controller_uuid: controller
    name: workload
    qualifier: admin
    type: caas
    cloud: microk8s
    cloud_type: k8s
    cloud_region: null
    credential_owner: null
    credential_name: null
    is_controller_model: null
`

func (s *serviceSuite) TestModelLoadPreservesK8sServiceIdentity(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, func(_ context.Context, model string, load func(State) error) error {
		c.Check(model, tc.Equals, modelUUID.String())
		return load(st)
	})
	c.Assert(err, tc.ErrorIsNil)
	// Older backups omit the token column from unit agent presence.
	data := strings.NewReader("version: 4.1.0\npayload:\n  model:\n" + modelRowYAML + `  unit_agent_presence:
  - {unit_uuid: unit, last_seen: null}
  k8s_service:
  - {uuid: service, application_uuid: app, net_node_uuid: service-node, provider_id: provider}
`)
	err = svc.LoadModelDump(c.Context(), modelUUID, data)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(st.model, tc.NotNil)
	c.Check(st.model.Present["unit_agent_presence"], tc.IsFalse)
	c.Check(st.model.Present["k8s_service"], tc.IsTrue)
	c.Assert(st.model.K8sService, tc.HasLen, 1)
	c.Check(st.model.K8sService[0].NetNodeUUID, tc.Equals, "service-node")
}

func (s *serviceSuite) TestModelLoadRejectsWrongIdentityBeforeOpeningDatabase(c *tc.C) {
	svc, err := NewService(&recordingState{}, func(context.Context, string, func(State) error) error {
		c.Fatalf("opened a database for an invalid model dump")
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	for _, test := range []struct {
		rows   string
		target coremodel.UUID
		err    string
	}{
		{"  model: []", modelUUID, "model dump must contain exactly one model row, found 0"},
		{"  model:\n" + modelRowYAML + modelRowYAML, modelUUID, "model dump must contain exactly one model row, found 2"},
		{"  model:\n" + modelRowYAML, "00000000-aaaa-2222-3333-444455556666",
			`dump contains model "c0ffee00-aaaa-2222-3333-444455556666", expected "00000000-aaaa-2222-3333-444455556666"`},
	} {
		err := svc.LoadModelDump(c.Context(), test.target, strings.NewReader("version: 4.1.0\npayload:\n"+test.rows))
		c.Check(err, tc.ErrorMatches, test.err)
	}
}

func (st *recordingState) GetControllerMachineName(context.Context) (string, error) {
	return st.machineName, st.loadErr
}

func (st *recordingState) PatchControllerMachine(_ context.Context, patch domainrecovery.MachinePatch) error {
	st.machinePatch = &patch
	return st.loadErr
}

func (st *recordingState) PatchControllerUnitAddresses(_ context.Context, machineName string, patch domainrecovery.ControllerUnitAddressPatch) error {
	st.unitMachine = machineName
	st.unitPatch = &patch
	return st.loadErr
}

func (st *recordingState) PatchControllerCredential(_ context.Context, _, authType string, attributes map[string]string) error {
	st.credential = attributes
	return st.loadErr
}

func (s *serviceSuite) TestPatchControllerMachineResolvesArchivedName(c *tc.C) {
	st := &recordingState{machineName: "1"}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)
	model := modelUUID

	name, err := svc.PatchControllerMachine(c.Context(), model, domainrecovery.MachinePatch{
		InstanceID: "replacement-instance",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "1")
	c.Assert(st.machinePatch, tc.NotNil)
	c.Check(st.machinePatch.MachineName, tc.Equals, "1")
	c.Check(st.machinePatch.InstanceID, tc.Equals, "replacement-instance")
}

func (s *serviceSuite) TestPatchControllerMachineHonoursPresetName(c *tc.C) {
	st := &recordingState{machineName: "1"}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)

	name, err := svc.PatchControllerMachine(c.Context(), modelUUID, domainrecovery.MachinePatch{
		MachineName: "7",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(name, tc.Equals, "7")
	c.Check(st.machinePatch.MachineName, tc.Equals, "7")
}

func (s *serviceSuite) TestPatchControllerUnitAddressesBuildsPatch(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)

	err = svc.PatchControllerUnitAddresses(c.Context(), modelUUID, "0", []string{
		"10.0.0.5", "controller-0.example",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(st.unitMachine, tc.Equals, "0")
	c.Assert(st.unitPatch, tc.NotNil)
	c.Assert(st.unitPatch.Addresses, tc.HasLen, 2)
	c.Check(st.unitPatch.Addresses[0].Value, tc.Equals, "10.0.0.5")
	c.Check(st.unitPatch.Addresses[1].Value, tc.Equals, "controller-0.example")
	c.Check(st.unitPatch.DeviceUUID, tc.Not(tc.Equals), "")
}

func (s *serviceSuite) TestPatchControllerCredential(c *tc.C) {
	st := &recordingState{}
	svc, err := NewService(st, st.withModelState)
	c.Assert(err, tc.ErrorIsNil)

	err = svc.PatchControllerCredential(c.Context(), modelUUID, "access-key",
		map[string]string{"key": "value"})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(st.credential, tc.DeepEquals, map[string]string{"key": "value"})
}

func (st *recordingState) GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error) {
	return st.objectPaths, st.loadErr
}

func (s *serviceSuite) TestObjectInventoryWithoutModels(c *tc.C) {
	paths := []domainrecovery.ObjectMetadataPath{{Path: "controller-object", SHA384: "hash", Size: 1}}
	svc, err := NewService(&recordingState{objectPaths: paths}, func(context.Context, string, func(State) error) error {
		return errors.New("unexpected model database open")
	})
	c.Assert(err, tc.ErrorIsNil)

	inventories, err := svc.GetObjectInventory(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inventories, tc.DeepEquals, []domainrecovery.ObjectInventory{
		{Namespace: coredatabase.ControllerNS, Paths: paths},
	})
}

func (s *serviceSuite) TestObjectInventoryCoversControllerAndModels(c *tc.C) {
	const otherModelUUID coremodel.UUID = "c0ffee00-bbbb-2222-3333-444455556666"
	controllerPaths := []domainrecovery.ObjectMetadataPath{{Path: "tools", SHA384: "controller-hash", Size: 1}}
	modelPaths := []domainrecovery.ObjectMetadataPath{{Path: "charm.ash", SHA384: "model-hash", Size: 2}}
	otherPaths := []domainrecovery.ObjectMetadataPath{{SHA384: "other-hash", Size: 3}}
	states := map[string]State{
		modelUUID.String():      &recordingState{objectPaths: modelPaths},
		otherModelUUID.String(): &recordingState{objectPaths: otherPaths},
	}
	svc, err := NewService(&recordingState{objectPaths: controllerPaths}, func(_ context.Context, uuid string, visit func(State) error) error {
		st, ok := states[uuid]
		if !ok {
			return errors.Errorf("unexpected model %q", uuid)
		}
		return visit(st)
	})
	c.Assert(err, tc.ErrorIsNil)

	inventories, err := svc.GetObjectInventory(c.Context(), []coremodel.UUID{modelUUID, otherModelUUID})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(inventories, tc.DeepEquals, []domainrecovery.ObjectInventory{
		{Namespace: coredatabase.ControllerNS, Paths: controllerPaths},
		{Namespace: modelUUID.String(), Paths: modelPaths},
		{Namespace: otherModelUUID.String(), Paths: otherPaths},
	})
}

func (s *serviceSuite) TestObjectInventoryErrors(c *tc.C) {
	failure := errors.New("inventory unavailable")
	for _, test := range []struct {
		name          string
		controllerErr error
		modelOpenErr  error
		modelReadErr  error
		wantOpened    bool
	}{
		{name: "controller read", controllerErr: failure},
		{name: "model open", modelOpenErr: failure, wantOpened: true},
		{name: "model read", modelReadErr: failure, wantOpened: true},
	} {
		c.Logf("case %s", test.name)
		controller := &recordingState{
			objectPaths: []domainrecovery.ObjectMetadataPath{{SHA384: "controller-hash"}},
			loadErr:     test.controllerErr,
		}
		var opened bool
		svc, err := NewService(controller, func(_ context.Context, _ string, visit func(State) error) error {
			opened = true
			if test.modelOpenErr != nil {
				return test.modelOpenErr
			}
			return visit(&recordingState{loadErr: test.modelReadErr})
		})
		c.Assert(err, tc.ErrorIsNil)

		inventories, err := svc.GetObjectInventory(c.Context(), []coremodel.UUID{modelUUID})
		c.Check(err, tc.ErrorIs, failure)
		c.Check(inventories, tc.IsNil)
		c.Check(opened, tc.Equals, test.wantOpened)
	}
}

func (s *serviceSuite) TestObjectInventoryRejectsInvalidModelUUID(c *tc.C) {
	var opened bool
	svc, err := NewService(&recordingState{}, func(context.Context, string, func(State) error) error {
		opened = true
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	invalid := coremodel.UUID("invalid")
	inventories, err := svc.GetObjectInventory(c.Context(), []coremodel.UUID{invalid})
	c.Check(err, tc.ErrorMatches, invalid.Validate().Error())
	c.Check(inventories, tc.IsNil)
	c.Check(opened, tc.IsFalse)
}

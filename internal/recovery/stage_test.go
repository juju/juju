// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/cloud"
	corecredential "github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/instance"
	coremachine "github.com/juju/juju/core/machine"
	coremodel "github.com/juju/juju/core/model"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/user"
	credentialerrors "github.com/juju/juju/domain/credential/errors"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
)

type stageSuite struct {
	testhelpers.IsolationSuite
}

func TestStageSuite(t *stdtesting.T) {
	tc.Run(t, &stageSuite{})
}

type recordingRecoveryService struct {
	c              *tc.C
	readers        []io.Reader
	controllerDump []byte
	modelDumps     map[string][]byte
	order          []string
	controllerErr  error
	modelErr       error
}

func (s *recordingRecoveryService) LoadControllerDump(_ context.Context, r io.Reader) error {
	s.order = append(s.order, "controller")
	s.readers = append(s.readers, r)
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.controllerDump = data
	return s.controllerErr
}

func (s *recordingRecoveryService) LoadModelDump(_ context.Context, model coremodel.UUID, r io.Reader) error {
	s.checkReadersClosed()
	s.order = append(s.order, model.String())
	s.readers = append(s.readers, r)
	if s.modelDumps == nil {
		s.modelDumps = make(map[string][]byte)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.modelDumps[model.String()] = data
	return s.modelErr
}

func (s *recordingRecoveryService) checkReadersClosed() {
	for _, r := range s.readers {
		_, err := r.Read(make([]byte, 1))
		s.c.Check(err, tc.ErrorIs, os.ErrClosed)
	}
}

type recordingReconciler struct {
	order []string

	machineModel coremodel.UUID
	machineName  coremachine.Name
	instanceID   instance.Id
	displayName  string
	nonce        string
	hw           *instance.HardwareCharacteristics
	machineErr   error

	unitName      coreunit.Name
	podProviderID string
	unitFQDN      string
	unitErr       error

	credKey       corecredential.Key
	credStatusErr error
	updatedKey    corecredential.Key
	updatedCred   cloud.Credential
	updateCredErr error
	credUpdated   bool
}

func (r *recordingReconciler) Credentials() recovery.CredentialReconciler {
	return r
}

func (r *recordingReconciler) WithModel(
	_ context.Context,
	modelUUID coremodel.UUID,
	fn func(recovery.MachineReconciler, recovery.ApplicationReconciler) error,
) error {
	r.machineModel = modelUUID
	return fn(r, r)
}

func (r *recordingReconciler) RebindMachineCloudInstance(
	_ context.Context,
	machineName coremachine.Name,
	instanceID instance.Id,
	displayName, nonce string,
	hw *instance.HardwareCharacteristics,
) error {
	r.order = append(r.order, "machine")
	r.machineName = machineName
	r.instanceID = instanceID
	r.displayName = displayName
	r.nonce = nonce
	r.hw = hw
	return r.machineErr
}

func (r *recordingReconciler) ReplaceControllerUnitFQDN(
	_ context.Context,
	unitName coreunit.Name,
	podProviderID, fqdn string,
) error {
	r.order = append(r.order, "fqdn")
	r.unitName = unitName
	r.podProviderID = podProviderID
	r.unitFQDN = fqdn
	return r.unitErr
}

func (r *recordingReconciler) GetModelCredentialStatus(
	_ context.Context,
	_ coremodel.UUID,
) (corecredential.Key, bool, error) {
	r.order = append(r.order, "cred-status")
	return r.credKey, true, r.credStatusErr
}

func (r *recordingReconciler) UpdateCloudCredential(
	_ context.Context,
	key corecredential.Key,
	cred cloud.Credential,
) error {
	r.order = append(r.order, "cred-update")
	r.updatedKey = key
	r.updatedCred = cred
	r.credUpdated = true
	return r.updateCredErr
}

func (s *stageSuite) TestLoadReplaysControllerAndSortedModels(c *tc.C) {
	files := validFiles()
	path, sum := writeArchive(c, files)
	svc := &recordingRecoveryService{c: c}

	log := loggertesting.WrapCheckLog(c)
	contents, _, err := recovery.ReadArchiveInto(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)

	err = recovery.Load(c.Context(), svc, contents, log)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(svc.controllerDump, tc.DeepEquals, files["juju-backup/dump/controller.yaml"])
	c.Check(svc.order, tc.DeepEquals, []string{
		"controller", testControllerModelUUID, testModelAUUID, testModelBUUID,
	})
	for id, data := range svc.modelDumps {
		c.Check(data, tc.DeepEquals, files["juju-backup/dump/models/"+id+".yaml"])
	}
	svc.checkReadersClosed()
}

func (s *stageSuite) TestLoadPropagatesControllerFailure(c *tc.C) {
	path, sum := writeArchive(c, validFiles())
	svc := &recordingRecoveryService{c: c, controllerErr: errors.New("controller failed")}

	log := loggertesting.WrapCheckLog(c)
	contents, _, err := recovery.ReadArchiveInto(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)

	err = recovery.Load(c.Context(), svc, contents, log)
	c.Check(err, tc.ErrorMatches, "loading controller dump: controller failed")
	c.Check(svc.order, tc.DeepEquals, []string{"controller"})
	svc.checkReadersClosed()
}

func (s *stageSuite) TestLoadStopsAndClosesFileOnModelFailure(c *tc.C) {
	path, sum := writeArchive(c, validFiles())
	log := loggertesting.WrapCheckLog(c)
	contents, _, err := recovery.ReadArchiveInto(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)
	svc := &recordingRecoveryService{c: c, modelErr: errors.New("model failed")}
	err = recovery.Load(c.Context(), svc, contents, log)
	c.Check(err, tc.ErrorIs, svc.modelErr)
	c.Check(err, tc.ErrorMatches, `loading dump for model "`+testControllerModelUUID+`": model failed`)
	c.Check(svc.order, tc.DeepEquals, []string{"controller", testControllerModelUUID})
	svc.checkReadersClosed()
}

func (s *stageSuite) TestReconcileMachine(c *tc.C) {
	owner, err := user.NewName("admin")
	c.Assert(err, tc.ErrorIsNil)
	rec := &recordingReconciler{
		credKey: corecredential.Key{Cloud: "aws", Owner: owner, Name: "archived-cred"},
	}
	dataDir := c.MkDir()
	hw := &instance.HardwareCharacteristics{
		Arch:     new("amd64"),
		Mem:      new(uint64(0)),
		CpuCores: new(uint64(0)),
		VirtType: new("container"),
	}
	cred := cloud.NewCredential(cloud.AccessKeyAuthType, map[string]string{"key": "value"})

	err = recovery.Reconcile(c.Context(), rec, recovery.ReconcileParams{
		ControllerID:        "7",
		ControllerModelUUID: testControllerModelUUID,
		DataDir:             dataDir,
		MachinePatch: &recovery.MachinePatch{
			MachineName:             "7",
			InstanceID:              "replacement-instance",
			DisplayName:             "replacement",
			Nonce:                   "replacement-nonce",
			HardwareCharacteristics: hw,
		},
		ControllerCredential: &cred,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rec.order, tc.DeepEquals, []string{"machine", "cred-status", "cred-update"})
	c.Check(rec.machineModel, tc.Equals, coremodel.UUID(testControllerModelUUID))
	c.Check(rec.machineName, tc.Equals, coremachine.Name("7"))
	c.Check(rec.instanceID, tc.Equals, instance.Id("replacement-instance"))
	c.Check(rec.displayName, tc.Equals, "replacement")
	c.Check(rec.nonce, tc.Equals, "replacement-nonce")
	c.Check(rec.hw, tc.DeepEquals, hw)
	c.Check(rec.updatedKey, tc.Equals, rec.credKey)
	c.Check(rec.updatedCred.Label, tc.Equals, "archived-cred")
	c.Check(rec.updatedCred.AuthType(), tc.Equals, cloud.AccessKeyAuthType)
	c.Check(rec.updatedCred.Attributes(), tc.DeepEquals, map[string]string{"key": "value"})
	c.Check(rec.updatedCred.Revoked, tc.IsFalse)
	c.Check(rec.updatedCred.Invalid, tc.IsFalse)

	confPath := filepath.Join(dataDir, "agents", "controller-7", "controller.conf")
	info, err := os.Stat(confPath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))
	c.Check(info.Size(), tc.Equals, int64(0))
}

func (s *stageSuite) TestReconcileSkipsMissingCredential(c *tc.C) {
	rec := &recordingReconciler{
		credStatusErr: credentialerrors.ModelCredentialNotSet,
	}
	cred := cloud.NewCredential(cloud.AccessKeyAuthType, map[string]string{"key": "value"})
	err := recovery.Reconcile(c.Context(), rec, recovery.ReconcileParams{
		ControllerID:        "0",
		ControllerModelUUID: testControllerModelUUID,
		DataDir:             c.MkDir(),
		MachinePatch: &recovery.MachinePatch{
			MachineName: "0",
			InstanceID:  "inst-0",
		},
		ControllerCredential: &cred,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rec.order, tc.DeepEquals, []string{"machine", "cred-status"})
	c.Check(rec.credUpdated, tc.IsFalse)
}

func (s *stageSuite) TestReconcileK8s(c *tc.C) {
	rec := &recordingReconciler{}
	err := recovery.Reconcile(c.Context(), rec, recovery.ReconcileParams{
		ControllerID:        "0",
		ControllerModelUUID: testControllerModelUUID,
		DataDir:             c.MkDir(),
		ControllerUnitPatch: &recovery.ControllerUnitPatch{
			UnitName:      recovery.ControllerUnitName("0"),
			PodProviderID: recovery.ControllerPodName("0"),
			FQDN:          "controller-0.replacement.svc.cluster.local",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(rec.order, tc.DeepEquals, []string{"fqdn"})
	c.Check(rec.unitName, tc.Equals, coreunit.Name("controller/0"))
	c.Check(rec.podProviderID, tc.Equals, "controller-0")
	c.Check(rec.unitFQDN, tc.Equals, "controller-0.replacement.svc.cluster.local")
}

func (s *stageSuite) TestReconcileValidation(c *tc.C) {
	baseDir := c.MkDir()
	validMachine := &recovery.MachinePatch{MachineName: "0", InstanceID: "inst-0"}
	validUnit := &recovery.ControllerUnitPatch{
		UnitName:      "controller/0",
		PodProviderID: "controller-0",
		FQDN:          "controller-0.svc",
	}

	c.Check(recovery.Reconcile(c.Context(), nil, recovery.ReconcileParams{
		ControllerID:        "0",
		ControllerModelUUID: testControllerModelUUID,
		DataDir:             baseDir,
		MachinePatch:        validMachine,
	}), tc.ErrorMatches, "reconciliation requires a reconciler")

	for _, test := range []struct {
		summary string
		params  recovery.ReconcileParams
		pattern string
	}{
		{
			summary: "missing controller ID",
			params:  recovery.ReconcileParams{ControllerModelUUID: testControllerModelUUID, DataDir: baseDir, MachinePatch: validMachine},
			pattern: "missing replacement controller ID or data directory",
		},
		{
			summary: "missing data dir",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: testControllerModelUUID, MachinePatch: validMachine},
			pattern: "missing replacement controller ID or data directory",
		},
		{
			summary: "invalid model uuid",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: "bad", DataDir: baseDir, MachinePatch: validMachine},
			pattern: ".*not valid.*",
		},
		{
			summary: "neither machine nor unit patch",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: testControllerModelUUID, DataDir: baseDir},
			pattern: "reconciliation requires exactly one of MachinePatch or ControllerUnitPatch",
		},
		{
			summary: "both machine and unit patch",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: testControllerModelUUID, DataDir: baseDir, MachinePatch: validMachine, ControllerUnitPatch: validUnit},
			pattern: "reconciliation requires exactly one of MachinePatch or ControllerUnitPatch",
		},
		{
			summary: "empty instance ID",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: testControllerModelUUID, DataDir: baseDir, MachinePatch: &recovery.MachinePatch{MachineName: "0"}},
			pattern: "missing replacement machine instance ID",
		},
		{
			summary: "empty pod FQDN",
			params:  recovery.ReconcileParams{ControllerID: "0", ControllerModelUUID: testControllerModelUUID, DataDir: baseDir, ControllerUnitPatch: &recovery.ControllerUnitPatch{UnitName: "controller/0"}},
			pattern: "missing controller pod DNS name",
		},
	} {
		c.Logf("%s", test.summary)
		rec := &recordingReconciler{}
		err := recovery.Reconcile(c.Context(), rec, test.params)
		c.Check(err, tc.ErrorMatches, test.pattern)
		c.Check(rec.order, tc.HasLen, 0)
	}
}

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

	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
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
	machinePatch   *domainrecovery.MachinePatch
	machineName    string
	unitMachine    string
	unitAddresses  []string
	credential     *recovery.CredentialPatch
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

func (s *stageSuite) TestLoadReplaysControllerAndSortedModels(c *tc.C) {
	files := validFiles()
	path, sum := writeArchive(c, files)
	svc := &recordingRecoveryService{c: c}

	log := loggertesting.WrapCheckLog(c)
	contents, _, err := recovery.ReadArchiveIn(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(contents.Close(), tc.ErrorIsNil) })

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
	contents, _, err := recovery.ReadArchiveIn(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(contents.Close(), tc.ErrorIsNil) })

	err = recovery.Load(c.Context(), svc, contents, log)
	c.Check(err, tc.ErrorMatches, "controller failed")
	c.Check(svc.order, tc.DeepEquals, []string{"controller"})
	svc.checkReadersClosed()
}

func (s *stageSuite) TestLoadStopsAndClosesFileOnModelFailure(c *tc.C) {
	path, sum := writeArchive(c, validFiles())
	log := loggertesting.WrapCheckLog(c)
	contents, _, err := recovery.ReadArchiveIn(c.Context(), log, path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(contents.Close(), tc.ErrorIsNil) })
	svc := &recordingRecoveryService{c: c, modelErr: errors.New("model failed")}
	err = recovery.Load(c.Context(), svc, contents, log)
	c.Check(err, tc.ErrorIs, svc.modelErr)
	c.Check(svc.order, tc.DeepEquals, []string{"controller", testControllerModelUUID})
	svc.checkReadersClosed()
}

func (s *recordingRecoveryService) checkReadersClosed() {
	for _, r := range s.readers {
		_, err := r.Read(make([]byte, 1))
		s.c.Check(err, tc.ErrorIs, os.ErrClosed)
	}
}

func (s *recordingRecoveryService) PatchControllerMachine(_ context.Context, _ coremodel.UUID, patch domainrecovery.MachinePatch) (string, error) {
	s.order = append(s.order, "machine")
	s.machinePatch = &patch
	if s.machineName == "" {
		s.machineName = "0"
	}
	return s.machineName, nil
}

func (s *recordingRecoveryService) PatchControllerUnitAddresses(_ context.Context, _ coremodel.UUID, machineName string, values []string) error {
	s.order = append(s.order, "addresses")
	s.unitMachine = machineName
	s.unitAddresses = values
	return nil
}

func (s *recordingRecoveryService) PatchControllerCredential(_ context.Context, _ coremodel.UUID, authType string, attributes map[string]string) error {
	s.order = append(s.order, "credential")
	s.credential = &recovery.CredentialPatch{AuthType: authType, Attributes: attributes}
	return nil
}

func (s *stageSuite) TestReconcileAppliesReplacementFacts(c *tc.C) {
	svc := &recordingRecoveryService{}
	dataDir := c.MkDir()

	err := recovery.Reconcile(c.Context(), svc, recovery.ReconcileParams{
		ControllerID:        "0",
		ControllerModelUUID: testControllerModelUUID,
		DataDir:             dataDir,
		MachinePatch: &domainrecovery.MachinePatch{
			InstanceID:  "replacement-instance",
			DisplayName: "replacement",
			Nonce:       "replacement-nonce",
		},
		ControllerUnitAddresses: []string{"10.0.0.5"},
		ControllerCredential: &recovery.CredentialPatch{
			AuthType:   "access-key",
			Attributes: map[string]string{"key": "value"},
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(svc.order, tc.DeepEquals,
		[]string{"machine", "addresses", "credential"})
	c.Assert(svc.machinePatch, tc.NotNil)
	c.Check(svc.machinePatch.InstanceID, tc.Equals, "replacement-instance")
	c.Check(svc.machinePatch.DisplayName, tc.Equals, "replacement")
	c.Check(svc.machinePatch.Nonce, tc.Equals, "replacement-nonce")
	c.Check(svc.unitMachine, tc.Equals, "0")
	c.Check(svc.unitAddresses, tc.DeepEquals, []string{"10.0.0.5"})
	c.Assert(svc.credential, tc.NotNil)
	c.Check(svc.credential.AuthType, tc.Equals, "access-key")
	c.Check(svc.credential.Attributes, tc.DeepEquals, map[string]string{"key": "value"})

	confPath := filepath.Join(dataDir, "agents", "controller-0", "controller.conf")
	info, err := os.Stat(confPath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0600))
	c.Check(info.Size(), tc.Equals, int64(0))
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery_test

import (
	"context"
	"io"
	"os"
	stdtesting "testing"

	"github.com/juju/tc"

	coremodel "github.com/juju/juju/core/model"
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

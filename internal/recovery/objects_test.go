// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	stdtesting "testing"

	"github.com/juju/tc"

	coredatabase "github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/recovery"
	"github.com/juju/juju/internal/testhelpers"
)

type objectsSuite struct {
	testhelpers.IsolationSuite
}

func TestObjectsSuite(t *stdtesting.T) {
	tc.Run(t, &objectsSuite{})
}

type objectStoreServices struct {
	pathsByNS       map[string][]domainrecovery.ObjectMetadataPath
	getErrByNS      map[string]error
	openErrByModel  map[coremodel.UUID]error
	recordErrByNS   map[string]error
	nilController   bool
	nilModelService bool

	events          []string
	metadataModels  []coremodel.UUID
	placementModels []coremodel.UUID
	placements      map[string]string
	modelOpens      map[coremodel.UUID]int
}

func (s *objectStoreServices) ControllerObjectStore() recovery.ObjectStoreService {
	if s.nilController {
		return nil
	}
	return &scopedObjectStore{parent: s, namespace: coredatabase.ControllerNS}
}

func (s *objectStoreServices) WithModelObjectStore(
	_ context.Context,
	model coremodel.UUID,
	fn func(recovery.ObjectStoreService) error,
) error {
	if s.modelOpens == nil {
		s.modelOpens = make(map[coremodel.UUID]int)
	}
	s.modelOpens[model]++
	if err := s.openErrByModel[model]; err != nil {
		return err
	}
	if s.nilModelService {
		return fn(nil)
	}
	scoped := &scopedObjectStore{parent: s, namespace: model.String()}
	defer func() { scoped.closed = true }()
	return fn(scoped)
}

type scopedObjectStore struct {
	parent    *objectStoreServices
	namespace string
	closed    bool
}

func (s *scopedObjectStore) GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error) {
	if s.closed {
		return nil, errors.Errorf("reused closed object store service for %q", s.namespace)
	}
	s.parent.events = append(s.parent.events, "get:"+s.namespace)
	if s.namespace != coredatabase.ControllerNS {
		s.parent.metadataModels = append(s.parent.metadataModels, coremodel.UUID(s.namespace))
	}
	if err := s.parent.getErrByNS[s.namespace]; err != nil {
		return nil, err
	}
	return s.parent.pathsByNS[s.namespace], nil
}

func (s *scopedObjectStore) RecordObjectPlacements(_ context.Context, node string) error {
	if s.closed {
		return errors.Errorf("reused closed object store service for %q", s.namespace)
	}
	s.parent.events = append(s.parent.events, "record:"+s.namespace+":"+node)
	if s.namespace != coredatabase.ControllerNS {
		s.parent.placementModels = append(s.parent.placementModels, coremodel.UUID(s.namespace))
	}
	if err := s.parent.recordErrByNS[s.namespace]; err != nil {
		return err
	}
	if s.parent.placements == nil {
		s.parent.placements = make(map[string]string)
	}
	s.parent.placements[s.namespace] = node
	return nil
}

func (s *objectsSuite) TestRestoreInstallsVerifiedBlobsBeforeRecordingPlacements(c *tc.C) {
	const blob = "blob contents"
	obj := blobMetadata("", blob)
	svc := &objectStoreServices{pathsByNS: map[string][]domainrecovery.ObjectMetadataPath{
		coredatabase.ControllerNS: {obj},
		testModelBUUID: {
			obj,
			{Path: "a second reference", SHA256: obj.SHA256, SHA384: obj.SHA384, Size: obj.Size},
		},
	}}
	const sourceDir = "var/lib/objectstore/controller/"
	const prefix = sourceDir + "objectstore/"
	inner := objectStoreTar(c, map[string]string{
		prefix + "controller/" + obj.SHA384:        blob,
		prefix + testModelBUUID + "/" + obj.SHA384: blob,
		sourceDir + "server.pem":                   "unrelated",
	})
	dataDir := c.MkDir()
	contents := s.stage(c, inner)
	n, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "7")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 2)
	wantModels := []coremodel.UUID{testControllerModelUUID, testModelAUUID, testModelBUUID}
	c.Check(svc.metadataModels, tc.DeepEquals, wantModels)
	c.Check(svc.placementModels, tc.DeepEquals, wantModels)
	c.Check(svc.events, tc.DeepEquals, []string{
		"get:controller",
		"get:" + testControllerModelUUID,
		"get:" + testModelAUUID,
		"get:" + testModelBUUID,
		"record:controller:7",
		"record:" + testControllerModelUUID + ":7",
		"record:" + testModelAUUID + ":7",
		"record:" + testModelBUUID + ":7",
	})
	for _, model := range wantModels {
		c.Check(svc.modelOpens[model], tc.Equals, 2)
	}
	c.Check(svc.placements, tc.DeepEquals, map[string]string{
		coredatabase.ControllerNS: "7",
		testControllerModelUUID:   "7",
		testModelAUUID:            "7",
		testModelBUUID:            "7",
	})
	for _, namespace := range []string{"controller", testModelBUUID} {
		got, err := os.ReadFile(filepath.Join(dataDir, "objectstore", namespace, obj.SHA384))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(got), tc.Equals, blob)
	}
}

func (s *objectsSuite) TestRestoreControllerOnly(c *tc.C) {
	const blob = "controller-only blob"
	obj := blobMetadata("tools.tar.gz", blob)
	svc := &objectStoreServices{pathsByNS: map[string][]domainrecovery.ObjectMetadataPath{
		coredatabase.ControllerNS: {obj},
	}}
	inner := objectStoreTar(c, map[string]string{
		"objectstore/controller/" + obj.SHA384: blob,
	})
	dataDir := c.MkDir()
	contents := s.stage(c, inner)
	contents.ModelDumps = nil

	n, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "3")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 1)
	c.Check(svc.modelOpens, tc.HasLen, 0)
	c.Check(svc.events, tc.DeepEquals, []string{
		"get:controller",
		"record:controller:3",
	})
	c.Check(svc.placements, tc.DeepEquals, map[string]string{
		coredatabase.ControllerNS: "3",
	})
	got, err := os.ReadFile(filepath.Join(dataDir, "objectstore", "controller", obj.SHA384))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(got), tc.Equals, blob)
}

func (s *objectsSuite) TestRestoreSameHashInDifferentModels(c *tc.C) {
	const blob = "shared content across models"
	ctrlObj := blobMetadata("tools.tar.gz", blob)
	modelAObj := blobMetadata("model-a/charm.ash", blob)
	modelBObj := blobMetadata("model-b/charm.ash", blob)
	paths := map[string][]domainrecovery.ObjectMetadataPath{
		coredatabase.ControllerNS: {ctrlObj},
		testModelAUUID:            {modelAObj},
		testModelBUUID:            {modelBObj},
	}

	inner := objectStoreTar(c, map[string]string{
		"objectstore/controller/" + ctrlObj.SHA384:             blob,
		"objectstore/" + testModelAUUID + "/" + ctrlObj.SHA384: blob,
		"objectstore/" + testModelBUUID + "/" + ctrlObj.SHA384: blob,
	})
	dataDir := c.MkDir()
	contents := s.stage(c, inner)
	svc := &objectStoreServices{pathsByNS: paths}

	n, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "5")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 3)
	for _, namespace := range []string{"controller", testModelAUUID, testModelBUUID} {
		got, err := os.ReadFile(filepath.Join(dataDir, "objectstore", namespace, ctrlObj.SHA384))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(got), tc.Equals, blob)
		c.Check(svc.placements[namespace], tc.Equals, "5")
	}

	// Omitting one model's copy of the same hash must fail and record no
	// placements.
	missingOne := objectStoreTar(c, map[string]string{
		"objectstore/controller/" + ctrlObj.SHA384:             blob,
		"objectstore/" + testModelAUUID + "/" + ctrlObj.SHA384: blob,
	})
	svcMissing := &objectStoreServices{pathsByNS: paths}
	_, err = s.stage(c, missingOne).RestoreObjectStore(c.Context(), svcMissing, c.MkDir(), "5")
	c.Check(err, tc.ErrorMatches, ".*blobs that are not in the archive: "+testModelBUUID+"/model-b/charm.ash")
	c.Check(svcMissing.placements, tc.HasLen, 0)
	c.Check(svcMissing.placementModels, tc.HasLen, 0)
}

func (s *objectsSuite) TestRestoreLastModelMissingBlobRecordsNoPlacements(c *tc.C) {
	ctrlObj := blobMetadata("controller-tools", "controller-blob")
	modelAObj := blobMetadata("model-a.charm", "model-a-blob")
	modelBObj := blobMetadata("model-b.charm", "model-b-blob")
	svc := &objectStoreServices{pathsByNS: map[string][]domainrecovery.ObjectMetadataPath{
		coredatabase.ControllerNS: {ctrlObj},
		testModelAUUID:            {modelAObj},
		testModelBUUID:            {modelBObj},
	}}
	inner := objectStoreTar(c, map[string]string{
		"objectstore/controller/" + ctrlObj.SHA384:               "controller-blob",
		"objectstore/" + testModelAUUID + "/" + modelAObj.SHA384: "model-a-blob",
	})
	contents := s.stage(c, inner)
	_, err := contents.RestoreObjectStore(c.Context(), svc, c.MkDir(), "7")
	c.Check(err, tc.ErrorMatches, ".*blobs that are not in the archive: "+testModelBUUID+"/model-b.charm")
	c.Check(svc.placements, tc.HasLen, 0)
	c.Check(svc.placementModels, tc.HasLen, 0)
	c.Check(svc.events, tc.DeepEquals, []string{
		"get:controller",
		"get:" + testControllerModelUUID,
		"get:" + testModelAUUID,
		"get:" + testModelBUUID,
	})
}

func (s *objectsSuite) TestRestorePlacementFailureStopsLaterCalls(c *tc.C) {
	ctrlObj := blobMetadata("tools", "blob")
	inner := objectStoreTar(c, map[string]string{
		"objectstore/controller/" + ctrlObj.SHA384: "blob",
	})

	ctrlErr := errors.New("controller placement failed")
	ctrlSvc := &objectStoreServices{
		pathsByNS:     map[string][]domainrecovery.ObjectMetadataPath{coredatabase.ControllerNS: {ctrlObj}},
		recordErrByNS: map[string]error{coredatabase.ControllerNS: ctrlErr},
	}
	_, err := s.stage(c, inner).RestoreObjectStore(c.Context(), ctrlSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorIs, ctrlErr)
	c.Check(err, tc.ErrorMatches, `controller object store: .*controller placement failed.*`)
	c.Check(ctrlSvc.placementModels, tc.HasLen, 0)
	c.Check(ctrlSvc.events, tc.DeepEquals, []string{
		"get:controller",
		"get:" + testControllerModelUUID,
		"get:" + testModelAUUID,
		"get:" + testModelBUUID,
		"record:controller:7",
	})

	modelErr := errors.New("model placement failed")
	modelSvc := &objectStoreServices{
		pathsByNS:     map[string][]domainrecovery.ObjectMetadataPath{coredatabase.ControllerNS: {ctrlObj}},
		recordErrByNS: map[string]error{testModelAUUID: modelErr},
	}
	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), modelSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorIs, modelErr)
	c.Check(err, tc.ErrorMatches, fmt.Sprintf(`model %q object store: .*model placement failed.*`, testModelAUUID))
	c.Check(modelSvc.events, tc.DeepEquals, []string{
		"get:controller",
		"get:" + testControllerModelUUID,
		"get:" + testModelAUUID,
		"get:" + testModelBUUID,
		"record:controller:7",
		"record:" + testControllerModelUUID + ":7",
		"record:" + testModelAUUID + ":7",
	})
	c.Check(modelSvc.placements, tc.DeepEquals, map[string]string{
		coredatabase.ControllerNS: "7",
		testControllerModelUUID:   "7",
	})
	c.Check(modelSvc.modelOpens[testModelBUUID], tc.Equals, 1)
}

func (s *objectsSuite) TestRestoreMetadataErrorsAndValidation(c *tc.C) {
	inner := objectStoreTar(c, map[string]string{})

	_, err := s.stage(c, inner).RestoreObjectStore(c.Context(), nil, c.MkDir(), "7")
	c.Check(err, tc.ErrorMatches, "object restoration requires object store services")

	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), &objectStoreServices{nilController: true}, c.MkDir(), "7")
	c.Check(err, tc.ErrorMatches, "object restoration requires a controller object store service")

	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), &objectStoreServices{}, c.MkDir(), "")
	c.Check(err, tc.ErrorMatches, "missing replacement object store node ID")

	ctrlErr := errors.New("controller read failed")
	ctrlSvc := &objectStoreServices{getErrByNS: map[string]error{coredatabase.ControllerNS: ctrlErr}}
	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), ctrlSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorIs, ctrlErr)
	c.Check(err, tc.ErrorMatches, `controller object store: .*controller read failed.*`)
	c.Check(ctrlSvc.modelOpens, tc.HasLen, 0)

	openErr := errors.New("model open failed")
	openSvc := &objectStoreServices{openErrByModel: map[coremodel.UUID]error{testModelAUUID: openErr}}
	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), openSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorIs, openErr)
	c.Check(err, tc.ErrorMatches, fmt.Sprintf(`model %q object store: .*model open failed.*`, testModelAUUID))
	c.Check(openSvc.modelOpens[testModelBUUID], tc.Equals, 0)
	c.Check(openSvc.placements, tc.HasLen, 0)

	readErr := errors.New("model read failed")
	readSvc := &objectStoreServices{getErrByNS: map[string]error{testModelAUUID: readErr}}
	_, err = s.stage(c, inner).RestoreObjectStore(c.Context(), readSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorIs, readErr)
	c.Check(err, tc.ErrorMatches, fmt.Sprintf(`model %q object store: .*model read failed.*`, testModelAUUID))
	c.Check(readSvc.modelOpens[testModelBUUID], tc.Equals, 0)
	c.Check(readSvc.placements, tc.HasLen, 0)

	contents := s.stage(c, inner)
	contents.ModelDumps = map[string]string{"invalid": "unused"}
	invalidSvc := &objectStoreServices{}
	_, err = contents.RestoreObjectStore(c.Context(), invalidSvc, c.MkDir(), "7")
	c.Check(err, tc.ErrorMatches, coremodel.UUID("invalid").Validate().Error())
	c.Check(invalidSvc.modelOpens, tc.HasLen, 0)
}

func (s *objectsSuite) TestRestoreRejectsIncompleteOrMismatchedInventory(c *tc.C) {
	hash := fmt.Sprintf("%x", sha512.Sum384([]byte("blob")))
	extraHash := fmt.Sprintf("%x", sha512.Sum384([]byte("other")))
	name := "var/lib/juju/objectstore/controller/" + hash
	for _, test := range []struct {
		name    string
		entries map[string]string
		hash    string
		want    string
	}{
		{"missing blob", map[string]string{}, hash, ".*blobs that are not in the archive: controller/charm.ash"},
		{"invalid metadata", map[string]string{}, "bad", ".*invalid blob hash.*"},
		{"short blob", map[string]string{name: "x"}, hash, ".*has size 1, expected 4"},
		{"wrong digest", map[string]string{name: "oops"}, hash, ".*SHA-384 mismatch"},
		{"extra blob", map[string]string{name: "blob", "objectstore/controller/" + extraHash: "other"}, hash, ".*unexpected blob.*"},
		{"duplicate blob", map[string]string{name: "blob", "objectstore/controller/" + hash: "blob"}, hash, ".*duplicate path.*"},
		{"unsafe path", map[string]string{"objectstore/../escape": "blob"}, hash, ".*unsafe path.*"},
	} {
		c.Logf("case %s", test.name)
		inner := objectStoreTar(c, test.entries)
		dataDir := c.MkDir()
		contents := s.stage(c, inner)
		svc := &objectStoreServices{pathsByNS: map[string][]domainrecovery.ObjectMetadataPath{
			coredatabase.ControllerNS: {{
				Path:   "charm.ash",
				SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("blob"))),
				SHA384: test.hash,
				Size:   4,
			}},
		}}
		_, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "7")
		c.Check(err, tc.ErrorMatches, test.want)
		c.Check(svc.placements, tc.HasLen, 0)
	}
}

func (s *objectsSuite) TestRestoreRemovesPartiallyWrittenBlob(c *tc.C) {
	const blob = "blob"
	hash := fmt.Sprintf("%x", sha512.Sum384([]byte(blob)))
	var inner bytes.Buffer
	writer := tar.NewWriter(&inner)
	c.Assert(writer.WriteHeader(&tar.Header{
		Name:     "objectstore/controller/" + hash,
		Typeflag: tar.TypeReg,
		Mode:     0600,
		Size:     int64(len(blob)),
	}), tc.ErrorIsNil)
	_, err := writer.Write([]byte(blob[:1]))
	c.Assert(err, tc.ErrorIsNil)
	// Leave the entry incomplete, with a header that matches the inventory.
	dataDir := c.MkDir()
	contents := s.stage(c, inner.Bytes())
	svc := &objectStoreServices{pathsByNS: map[string][]domainrecovery.ObjectMetadataPath{
		coredatabase.ControllerNS: {{SHA384: hash, Size: int64(len(blob))}},
	}}

	_, err = contents.RestoreObjectStore(c.Context(), svc, dataDir, "7")
	c.Check(err, tc.ErrorIs, io.ErrUnexpectedEOF)
	target := filepath.Join(dataDir, "objectstore", "controller", hash)
	_, err = os.Stat(target)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	_, err = os.Stat(target + ".partial")
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
	c.Check(svc.placements, tc.HasLen, 0)
}

func blobMetadata(name, content string) domainrecovery.ObjectMetadataPath {
	return domainrecovery.ObjectMetadataPath{
		Path:   name,
		SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
		SHA384: fmt.Sprintf("%x", sha512.Sum384([]byte(content))),
		Size:   int64(len(content)),
	}
}

func (s *objectsSuite) stage(c *tc.C, inner []byte) *recovery.ArchiveContents {
	files := validFiles()
	files["juju-backup/root.tar"] = inner
	path, sum := writeArchive(c, withManifest(c, files))
	contents, _, err := recovery.ReadArchiveInto(c.Context(), loggertesting.WrapCheckLog(c), path, sum, c.MkDir())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(os.Remove(path), tc.ErrorIsNil)
	return contents
}

// objectStoreTar builds a tar stream with the given name/content entries.
func objectStoreTar(c *tc.C, entries map[string]string) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		contents := entries[name]
		c.Assert(tw.WriteHeader(&tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0o600,
			Size:     int64(len(contents)),
		}), tc.ErrorIsNil)
		_, err := tw.Write([]byte(contents))
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(tw.Close(), tc.ErrorIsNil)
	return buf.Bytes()
}

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	stdtesting "testing"

	"github.com/juju/tc"

	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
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

type objectService struct {
	inventories     []domainrecovery.ObjectInventory
	models          []coremodel.UUID
	placementModels []coremodel.UUID
	node            string
}

func (s *objectService) GetObjectInventory(_ context.Context, models []coremodel.UUID) ([]domainrecovery.ObjectInventory, error) {
	s.models = models
	return s.inventories, nil
}

func (s *objectService) RecordObjectPlacements(_ context.Context, models []coremodel.UUID, node string) error {
	s.placementModels = models
	s.node = node
	return nil
}

func (s *objectsSuite) TestRestoreInstallsVerifiedBlobsBeforeRecordingPlacements(c *tc.C) {
	const blob = "blob contents"
	hash := fmt.Sprintf("%x", sha512.Sum384([]byte(blob)))
	obj := domainrecovery.ObjectMetadataPath{SHA384: hash, Size: int64(len(blob))}
	svc := &objectService{inventories: []domainrecovery.ObjectInventory{
		{Namespace: "controller", Paths: []domainrecovery.ObjectMetadataPath{obj}},
		{Namespace: testModelBUUID, Paths: []domainrecovery.ObjectMetadataPath{
			obj, {Path: "a second reference", SHA384: hash, Size: obj.Size},
		}},
	}}
	const sourceDir = "var/lib/objectstore/controller/"
	const prefix = sourceDir + "objectstore/"
	inner := objectStoreTar(c, map[string]string{
		prefix + "controller/" + hash:        blob,
		prefix + testModelBUUID + "/" + hash: blob,
		sourceDir + "server.pem":             "unrelated",
	})
	dataDir := c.MkDir()
	contents := s.stage(c, dataDir, inner)
	n, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "7")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(n, tc.Equals, 2)
	c.Check(svc.node, tc.Equals, "7")
	c.Check(svc.models, tc.DeepEquals, []coremodel.UUID{testControllerModelUUID, testModelAUUID, testModelBUUID})
	c.Check(svc.placementModels, tc.DeepEquals, svc.models)
	for _, namespace := range []string{"controller", testModelBUUID} {
		got, err := os.ReadFile(filepath.Join(dataDir, "objectstore", namespace, hash))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(got), tc.Equals, blob)
	}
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
		contents := s.stage(c, dataDir, inner)
		svc := &objectService{inventories: []domainrecovery.ObjectInventory{{
			Namespace: "controller",
			Paths:     []domainrecovery.ObjectMetadataPath{{Path: "charm.ash", SHA384: test.hash, Size: 4}},
		}}}
		_, err := contents.RestoreObjectStore(c.Context(), svc, dataDir, "7")
		c.Check(err, tc.ErrorMatches, test.want)
		c.Check(svc.node, tc.Equals, "")
	}
}

func (s *objectsSuite) stage(c *tc.C, dataDir string, inner []byte) *recovery.ArchiveContents {
	files := validFiles()
	files["juju-backup/root.tar"] = inner
	path, sum := writeArchive(c, withManifest(c, files))
	contents, _, err := recovery.ReadArchiveIn(c.Context(), loggertesting.WrapCheckLog(c), path, sum, dataDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(contents.Close(), tc.ErrorIsNil) })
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

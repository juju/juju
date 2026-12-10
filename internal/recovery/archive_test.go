// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/juju/tc"

	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/recovery"
)

func (s *validateSuite) TestReadArchiveStagesDatabaseDumps(c *tc.C) {
	files := validFiles()
	for _, id := range []string{testControllerModelUUID, testModelAUUID, testModelBUUID} {
		files["juju-backup/dump/models/"+id+".yaml"] = []byte("# " + id + "\npayload: {}\n")
	}
	archivePath, sum := writeArchive(c, withManifest(c, files))
	stagingDir := c.MkDir()
	c.Setenv("TMPDIR", stagingDir)

	log := loggertesting.WrapCheckLog(c)
	contents, info, err := recovery.ReadArchive(c.Context(), log, archivePath, sum)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(contents.Close(), tc.ErrorIsNil) })
	c.Check(info.Checksum, tc.Equals, sum)
	c.Check(contents.ModelDumps, tc.HasLen, 3)
	checkStaged := func(filename, archiveName string) {
		c.Check(filepath.Dir(filepath.Dir(filename)), tc.Equals, stagingDir)
		data, err := os.ReadFile(filename)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(data, tc.DeepEquals, files[archiveName])
		stat, err := os.Stat(filename)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(stat.Mode().Perm(), tc.Equals, os.FileMode(0600))
	}
	checkStaged(contents.ControllerDumpPath, "juju-backup/dump/controller.yaml")
	c.Check(filepath.Base(contents.ControllerDumpPath), tc.Equals, "controller.yaml")
	var modelFilenames []string
	for modelUUID, filename := range contents.ModelDumps {
		checkStaged(filename, "juju-backup/dump/models/"+modelUUID+".yaml")
		modelFilenames = append(modelFilenames, filepath.Base(filename))
	}
	c.Check(modelFilenames, tc.SameContents, []string{"model-0.yaml", "model-1.yaml", "model-2.yaml"})

	staged, err := os.ReadDir(filepath.Dir(contents.ControllerDumpPath))
	c.Assert(err, tc.ErrorIsNil)
	var filenames []string
	for _, entry := range staged {
		filenames = append(filenames, entry.Name())
	}
	c.Check(filenames, tc.DeepEquals, []string{"controller.yaml", "model-0.yaml", "model-1.yaml", "model-2.yaml"})

	_, err = contents.RestoreObjectStore(c.Context(), &objectStoreServices{}, c.MkDir(), "0")
	c.Check(err, tc.ErrorMatches, "object restoration requires root.tar to be staged with ReadArchiveInto")

	// Overlapping offline reads of the same archive have separate lifetimes.
	other, _, err := recovery.ReadArchive(c.Context(), log, archivePath, sum)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(other.Close(), tc.ErrorIsNil) })
	c.Check(filepath.Dir(other.ControllerDumpPath), tc.Not(tc.Equals), filepath.Dir(contents.ControllerDumpPath))
	c.Assert(contents.Close(), tc.ErrorIsNil)
	checkStaged(other.ControllerDumpPath, "juju-backup/dump/controller.yaml")
	c.Assert(other.Close(), tc.ErrorIsNil)
	entries, err := os.ReadDir(stagingDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.HasLen, 0)
}

func (s *validateSuite) TestReadArchiveIntoPreservesExistingDump(c *tc.C) {
	archivePath, sum := writeArchive(c, validFiles())
	dir := c.MkDir()
	controller := filepath.Join(dir, "controller.yaml")
	c.Assert(os.WriteFile(controller, []byte("existing"), 0600), tc.ErrorIsNil)

	_, _, err := recovery.ReadArchiveInto(c.Context(), loggertesting.WrapCheckLog(c), archivePath, sum, dir)
	c.Check(err, tc.ErrorIs, os.ErrExist)
	data, err := os.ReadFile(controller)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Equals, "existing")
}

func (s *validateSuite) TestValidateArchiveCleansUpStaging(c *tc.C) {
	invalidMetadata := validFiles()
	invalidMetadata["juju-backup/metadata.json"] = []byte("invalid json")
	missingModel := validFiles()
	delete(missingModel, "juju-backup/dump/models/"+testModelAUUID+".yaml")
	invalidModel := k8sFiles("payload: [invalid yaml")
	invalidManifest := withManifest(c, validFiles())
	invalidManifest["juju-backup/dump/models/"+testModelAUUID+".yaml"] = []byte("tampered")
	for _, test := range []struct {
		name     string
		files    map[string][]byte
		checksum string
		error    string
		cancel   bool
	}{
		{name: "success", files: validFiles()},
		{name: "checksum", files: validFiles(), checksum: "deadbeef", error: "archive checksum mismatch:.*"},
		{name: "metadata", files: invalidMetadata, error: "parsing juju-backup/metadata.json:.*"},
		{name: "model inventory", files: missingModel, error: "archive is missing the database dump.*"},
		{name: "model decode", files: invalidModel, error: `model "workload-a" \(` + testModelAUUID + `\): decoding dump:.*`},
		{name: "manifest", files: invalidManifest, error: "juju-backup/manifest.json records.*"},
		{name: "cancelled", files: validFiles(), cancel: true},
	} {
		c.Logf("%s", test.name)
		archivePath, sum := writeArchive(c, test.files)
		stagingDir := c.MkDir()
		c.Setenv("TMPDIR", stagingDir)
		if test.checksum != "" {
			sum = test.checksum
		}
		ctx, cancel := context.WithCancel(c.Context())
		if test.cancel {
			cancel()
		}
		_, err := recovery.ValidateArchive(ctx, loggertesting.WrapCheckLog(c), archivePath, sum)
		cancel()
		if test.cancel {
			c.Check(err, tc.ErrorIs, context.Canceled)
		} else if test.error == "" {
			c.Assert(err, tc.ErrorIsNil)
		} else {
			c.Check(err, tc.ErrorMatches, test.error)
		}
		entries, err := os.ReadDir(stagingDir)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.HasLen, 0)
	}
}

func (s *validateSuite) TestReadArchiveRejectsOversizedDatabaseDumps(c *tc.C) {
	stagingDir := c.MkDir()
	c.Setenv("TMPDIR", stagingDir)
	for _, name := range []string{"juju-backup/dump/controller.yaml", "juju-backup/dump/models/" + testModelAUUID + ".yaml"} {
		// Header validation must fail before reading or staging the contents.
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		c.Assert(tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0600,
			Size:     recovery.MaxDumpSize + 1,
			Typeflag: tar.TypeReg,
		}), tc.ErrorIsNil)
		c.Assert(gz.Close(), tc.ErrorIsNil)
		archivePath := filepath.Join(c.MkDir(), "oversized.tar.gz")
		c.Assert(os.WriteFile(archivePath, buf.Bytes(), 0600), tc.ErrorIsNil)

		_, _, err := recovery.ReadArchive(c.Context(), loggertesting.WrapCheckLog(c), archivePath, "")
		c.Check(err, tc.ErrorMatches, fmt.Sprintf("reading %q: file exceeds %d bytes", name, recovery.MaxDumpSize))
		entries, err := os.ReadDir(stagingDir)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.HasLen, 0)
	}
}

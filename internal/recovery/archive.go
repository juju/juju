// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	corebackups "github.com/juju/juju/core/backups"
	corelogger "github.com/juju/juju/core/logger"
	"github.com/juju/juju/internal/errors"
)

const (
	// maxMetadataSize bounds the metadata read from an archive: 4 MiB.
	maxMetadataSize = 4 << 20

	// maxDumpSize bounds a single database dump read from an archive:
	// 1 GiB.
	maxDumpSize = 1 << 30
)

// The archive layout is derived from the canonical paths core/backups
// owns, so the recovery reader and the backup writer cannot drift
// apart.
var (
	canonicalPaths = corebackups.NewCanonicalArchivePaths()

	// metadataPath is the archive's metadata file: the provenance
	// record holding the source agent version.
	metadataPath = canonicalPaths.MetadataFile

	// manifestPath is the archive's content manifest: the index of
	// the archive's components with their sizes and SHA-256 hashes.
	manifestPath = canonicalPaths.ManifestFile

	// controllerDumpPath is the controller database dump.
	controllerDumpPath = filepath.Join(canonicalPaths.DBDumpDir, "controller.yaml")

	// modelDumpDir holds one dump per model, named by model UUID.
	modelDumpDir = filepath.Join(canonicalPaths.DBDumpDir, "models")
)

// MaxDumpSize is the largest single database dump the recovery loader
// accepts: the loader rejects any dump exceeding it, so backup stages its
// dumps against the same bound and fails fast instead of producing an
// archive that no recovery can load.
const MaxDumpSize = maxDumpSize

// ArchiveContents holds archive metadata and the paths of staged files.
type ArchiveContents struct {
	// Metadata is the archive's metadata.json provenance record.
	Metadata []byte

	// Manifest is the archive's content manifest, JSON. It is empty
	// for archives written before the manifest was introduced: the
	// manifest is cross-checked when present, never required.
	Manifest []byte

	// ControllerDumpPath is the path of the staged controller YAML dump.
	ControllerDumpPath string

	// ModelDumps holds the path of each staged dump, keyed by model UUID.
	ModelDumps map[string]string

	// tempDir is the directory owned by ReadArchive.
	tempDir string

	// filesArchivePath is populated during target-side recovery.
	filesArchivePath string
}

// readArchive streams archivePath once, computing the archive's SHA-256
// checksum and extracting the metadata and database dumps. The
// data-directory files archive is staged only on the replacement and never
// held in memory.
//
// The reader rejects duplicate entries and non-regular files: an
// archive is operator-supplied but never trusted beyond its checksum.
// Unsafe entry paths are cleaned and logged rather than rejected:
// entries are never extracted under their own name, so a cleaned path
// cannot escape, and rejecting outright would dead-end an archive the
// operator cannot otherwise fix. When the archive carries a content
// manifest, it is cross-checked against the entries actually read.
func readArchive(ctx context.Context, logger corelogger.Logger, archivePath, expectedSHA256, stagingDir string, stageFilesArchive bool) (*ArchiveContents, string, int64, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, "", 0, errors.Errorf("opening archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	hasher := sha256.New()
	gz, err := gzip.NewReader(io.TeeReader(f, hasher))
	if err != nil {
		return nil, "", 0, errors.Errorf("reading archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	contents := &ArchiveContents{
		ModelDumps: make(map[string]string),
	}
	reader := &archiveReader{
		ctx:               ctx,
		logger:            logger,
		contents:          contents,
		stagingDir:        stagingDir,
		stageFilesArchive: stageFilesArchive,
		seen:              make(map[string]struct{}),
		digests:           make(map[string]entryDigest),
	}
	if err := reader.readEntries(tar.NewReader(gz)); err != nil {
		return nil, "", 0, errors.Capture(err)
	}

	// The manifest check runs before the checksum comparison: when
	// both fail, the per-component disagreement says which part of the
	// archive is corrupt, where the whole-archive mismatch only says
	// that something is.
	if err := checkManifest(contents.Manifest, reader.digests); err != nil {
		return nil, "", 0, errors.Capture(err)
	}
	checksum := corebackups.ChecksumSHA256(hex.EncodeToString(hasher.Sum(nil)))
	if expectedSHA256 != "" &&
		!strings.EqualFold(checksum, corebackups.ChecksumSHA256(expectedSHA256)) {
		return nil, "", 0, errors.Errorf(
			"archive checksum mismatch: expected sha256 %q, archive is %q", expectedSHA256, checksum)
	}
	if len(contents.Metadata) == 0 {
		return nil, "", 0, errors.Errorf("archive is missing %s", metadataPath)
	}
	if reader.digests[controllerDumpPath].size == 0 {
		return nil, "", 0, errors.Errorf("archive is missing %s", controllerDumpPath)
	}
	if _, ok := reader.digests[canonicalPaths.FilesArchive]; !ok {
		return nil, "", 0, errors.Errorf("archive is missing %s", canonicalPaths.FilesArchive)
	}

	stat, err := os.Stat(archivePath)
	if err != nil {
		return nil, "", 0, errors.Capture(err)
	}
	return contents, checksum, stat.Size(), nil
}

// archiveReader accumulates the state built while walking an archive:
// the extracted contents, the entry names seen so far so duplicates
// are rejected, and each entry's digest for the manifest cross-check.
type archiveReader struct {
	ctx               context.Context
	logger            corelogger.Logger
	contents          *ArchiveContents
	stagingDir        string
	stageFilesArchive bool
	seen              map[string]struct{}
	digests           map[string]entryDigest
}

// readEntries walks every tar entry, dispatching each to its
// destination: held in memory, staged on disk, or hashed and dropped.
func (r *archiveReader) readEntries(tr *tar.Reader) error {
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.Errorf("reading archive: %w", err)
		}
		if err := r.ctx.Err(); err != nil {
			return errors.Capture(err)
		}
		if err := r.readEntry(hdr, tr); err != nil {
			return errors.Capture(err)
		}
	}
}

// readEntry keeps metadata and the manifest in memory, stages database dumps
// and optionally root.tar on disk, and hashes the remaining entries.
func (r *archiveReader) readEntry(hdr *tar.Header, tr *tar.Reader) error {
	// Entries are never extracted under their own name — dumps
	// are staged under generated names — so an unsafe path cannot
	// escape the staging area. Clean it, warn, and keep reading.
	name := path.Clean(hdr.Name)
	if strings.HasPrefix(hdr.Name, "/") || slices.Contains(strings.Split(hdr.Name, "/"), "..") {
		r.logger.Warningf(r.ctx,
			"archive entry %q carries an unsafe path, reading it as %q", hdr.Name, name)
	}
	if _, dup := r.seen[name]; dup {
		return errors.Errorf("archive contains duplicate path %q", name)
	}
	r.seen[name] = struct{}{}

	switch hdr.Typeflag {
	case tar.TypeDir:
		return nil
	// TypeRegA is the legacy NUL typeflag some old tars still
	// write for regular files; accepting it keeps those archives
	// readable.
	case tar.TypeReg, tar.TypeRegA:
	default:
		return errors.Errorf("archive entry %q is not a regular file", name)
	}

	if limit, store, ok := r.contents.storeTarget(name); ok {
		// The declared size bounds what the tar reader exposes
		// for this entry; check it before reading.
		if hdr.Size > limit {
			return errors.Errorf("reading %q: file exceeds %d bytes", name, limit)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return errors.Errorf("reading %q: %w", name, err)
		}
		sum := sha256.Sum256(data)
		r.digests[name] = entryDigest{size: int64(len(data)), sha256: hex.EncodeToString(sum[:])}
		store(data)
		return nil
	}
	model, inModelDir := strings.CutPrefix(name, modelDumpDir+"/")
	model, isYAML := strings.CutSuffix(model, ".yaml")
	isModelDump := inModelDir && isYAML
	if isModelDump && (model == "" || strings.Contains(model, "/")) {
		return errors.Errorf("unexpected model dump path %q", name)
	}
	if name == controllerDumpPath || isModelDump {
		// Check the declared size before staging. The tar reader
		// exposes at most this entry's declared number of bytes.
		if hdr.Size > maxDumpSize {
			return errors.Errorf("reading %q: file exceeds %d bytes", name, maxDumpSize)
		}
		var filename string
		if isModelDump {
			filename = filepath.Join(r.stagingDir, fmt.Sprintf("model-%d.yaml", len(r.contents.ModelDumps)))
			r.contents.ModelDumps[model] = filename
		} else {
			filename = filepath.Join(r.stagingDir, "controller.yaml")
			r.contents.ControllerDumpPath = filename
		}
		digest, err := stageFile(r.ctx, filename, tr)
		if err != nil {
			return errors.Errorf("reading %q: %w", name, err)
		}
		r.digests[name] = digest
		return nil
	}
	if name == canonicalPaths.FilesArchive && r.stageFilesArchive {
		filename := filepath.Join(r.stagingDir, "root.tar")
		digest, err := stageFile(r.ctx, filename, tr)
		if err != nil {
			return errors.Errorf("reading %q: %w", name, err)
		}
		r.contents.filesArchivePath = filename
		r.digests[name] = digest
		return nil
	}
	// Preflight only needs the digest of the files archive.
	entryHasher := sha256.New()
	size, err := io.Copy(io.MultiWriter(io.Discard, entryHasher), tr)
	if err != nil {
		return errors.Errorf("reading %q: %w", name, err)
	}
	r.digests[name] = entryDigest{size: size, sha256: hex.EncodeToString(entryHasher.Sum(nil))}
	return nil
}

// Close removes the temporary directory allocated by ReadArchive.
// The caller of ReadArchiveInto owns its directory.
func (c *ArchiveContents) Close() error {
	if c.tempDir == "" {
		return nil
	}
	return errors.Capture(os.RemoveAll(c.tempDir))
}

// storeTarget returns the read bound and the destination for the
// metadata and manifest entries. ok is false for every other entry.
func (c *ArchiveContents) storeTarget(name string) (limit int64, store func([]byte), ok bool) {
	switch name {
	case metadataPath:
		return maxMetadataSize, func(b []byte) { c.Metadata = b }, true
	case manifestPath:
		return maxMetadataSize, func(b []byte) { c.Manifest = b }, true
	}
	return 0, nil, false
}

// stageFile streams one archive entry to a private staging file while
// computing the digest used to check the manifest. It closes the file
// before returning, so the number of open files is independent of the
// number of models.
func stageFile(ctx context.Context, filename string, reader io.Reader) (entryDigest, error) {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return entryDigest{}, errors.Capture(err)
	}
	defer func() { _ = file.Close() }()
	hasher := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hasher), contextReader{ctx: ctx, reader: reader})
	if err != nil {
		return entryDigest{}, errors.Capture(err)
	}
	if err := file.Close(); err != nil {
		return entryDigest{}, errors.Capture(err)
	}
	return entryDigest{
		size:   size,
		sha256: hex.EncodeToString(hasher.Sum(nil)),
	}, nil
}

// contextReader checks cancellation between reads from a local file or
// archive entry. It owns neither the reader nor its lifetime.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// entryDigest is one archive entry's uncompressed size and SHA-256
// content hash, hex encoded, computed while streaming the archive.
type entryDigest struct {
	size   int64
	sha256 string
}

// checkManifest cross-checks the archive's content manifest against the
// entries actually read: every manifest entry must exist in the archive
// with the recorded size and hash, and every archive entry but the
// manifest itself must be listed. A manifest that disagrees with the
// archive in either direction fails the archive: it is an index, never
// a source of truth. An absent manifest passes, so archives written
// before the manifest was introduced remain recoverable.
func checkManifest(data []byte, digests map[string]entryDigest) error {
	if len(data) == 0 {
		return nil
	}
	manifest, err := corebackups.NewManifestJSONReader(bytes.NewReader(data))
	if err != nil {
		return errors.Errorf("parsing %s: %w", manifestPath, err)
	}
	listed := make(map[string]struct{}, len(manifest.Files))
	for _, f := range manifest.Files {
		if _, dup := listed[f.Path]; dup {
			return errors.Errorf("%s lists %q twice", manifestPath, f.Path)
		}
		listed[f.Path] = struct{}{}
		switch f.Kind {
		case corebackups.ManifestKindMetadata,
			corebackups.ManifestKindFilesArchive,
			corebackups.ManifestKindControllerDump,
			corebackups.ManifestKindModelDump:
		default:
			// A component kind recovery does not recognise is one it
			// cannot account for; backup creation never writes one.
			return errors.Errorf("%s lists %q with unrecognised kind %q",
				manifestPath, f.Path, f.Kind)
		}
		if f.Kind == corebackups.ManifestKindModelDump &&
			f.Path != filepath.Join(modelDumpDir, f.ModelUUID+".yaml") {
			return errors.Errorf(
				"%s lists model dump %q with mismatched model UUID %q",
				manifestPath, f.Path, f.ModelUUID)
		}
		d, ok := digests[f.Path]
		if !ok {
			return errors.Errorf(
				"%s lists %q, which is not in the archive", manifestPath, f.Path)
		}
		if f.Size != d.size || !strings.EqualFold(f.SHA256, d.sha256) {
			return errors.Errorf(
				"%s records size %d and sha256 %q for %q, but the archive entry has size %d and sha256 %q",
				manifestPath, f.Size, f.SHA256, f.Path, d.size, d.sha256)
		}
	}
	for name := range digests {
		if name == manifestPath {
			continue
		}
		if _, ok := listed[name]; !ok {
			return errors.Errorf(
				"archive entry %q is not listed in %s", name, manifestPath)
		}
	}
	return nil
}

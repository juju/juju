// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	coredatabase "github.com/juju/juju/core/database"
	coremodel "github.com/juju/juju/core/model"
	domainrecovery "github.com/juju/juju/domain/recovery"
	"github.com/juju/juju/internal/errors"
)

const objectStoreDirName = "objectstore"

// ObjectStoreService provides the inventories of the replayed databases and
// records the replacement node as a location after its blobs are installed.
type ObjectStoreService interface {
	GetObjectInventory(context.Context, []coremodel.UUID) ([]domainrecovery.ObjectInventory, error)
	RecordObjectPlacements(context.Context, []coremodel.UUID, string) error
}

// RestoreObjectStore installs the verified archive's blobs for every replayed
// database. ReadArchiveInto must stage the files archive first. Recovery
// exclusively owns the target. An error prevents completion
// even if some files or database transactions have already been committed.
func (c *ArchiveContents) RestoreObjectStore(ctx context.Context, svc ObjectStoreService, dataDir, nodeID string) (int, error) {
	if c.filesArchivePath == "" {
		return 0, errors.New("object restoration requires root.tar to be staged with ReadArchiveInto")
	}
	models := c.modelUUIDs()
	inventories, err := svc.GetObjectInventory(ctx, models)
	if err != nil {
		return 0, errors.Capture(err)
	}
	expected := make(map[string]domainrecovery.ObjectMetadataPath)
	for _, inventory := range inventories {
		for _, obj := range inventory.Paths {
			if !isHexSHA384(obj.SHA384) {
				return 0, errors.Errorf("recovered object metadata references an invalid blob hash %q (namespace %q, path %q)",
					obj.SHA384, inventory.Namespace, obj.Path)
			}
			expected[path.Join(inventory.Namespace, obj.SHA384)] = obj
		}
	}
	f, err := os.Open(c.filesArchivePath)
	if err != nil {
		return 0, errors.Capture(err)
	}
	defer func() { _ = f.Close() }()
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return 0, errors.Capture(err)
	}
	defer func() { _ = root.Close() }()
	err = unpackObjectStoreTar(contextReader{ctx: ctx, reader: f}, root, expected)
	if err != nil {
		return 0, errors.Capture(err)
	}
	if err := syncObjectStoreDirectories(root, expected); err != nil {
		return 0, errors.Capture(err)
	}
	if err := svc.RecordObjectPlacements(ctx, models, nodeID); err != nil {
		return 0, errors.Capture(err)
	}
	return len(expected), nil
}

func unpackObjectStoreTar(r io.Reader, root *os.Root, expected map[string]domainrecovery.ObjectMetadataPath) error {
	tr := tar.NewReader(r)
	seen := make(map[string]bool)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return errors.Errorf("reading object archive: %w", err)
		}
		if strings.HasPrefix(hdr.Name, "/") || slices.Contains(strings.Split(hdr.Name, "/"), "..") {
			return errors.Errorf("object archive contains unsafe path %q", hdr.Name)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		// The backup writer appends objectstore/<namespace>/<sha384> to
		// the source data directory, which can itself contain objectstore.
		name := path.Clean(hdr.Name)
		parent := path.Dir(name)
		if path.Base(path.Dir(parent)) != objectStoreDirName {
			continue
		}
		namespace, hash := path.Base(parent), path.Base(name)
		validNamespace := namespace == coredatabase.ControllerNS || coremodel.UUID(namespace).Validate() == nil
		if !validNamespace || !isHexSHA384(hash) {
			continue
		}
		key := path.Join(namespace, hash)
		obj, ok := expected[key]
		if !ok {
			return errors.Errorf("object archive contains unexpected blob %q", key)
		}
		if seen[key] {
			return errors.Errorf("object archive contains duplicate path %q", name)
		}
		if hdr.Size != obj.Size {
			return errors.Errorf("object %q has size %d, expected %d", key, hdr.Size, obj.Size)
		}
		if err := installBlob(root, key, obj, tr); err != nil {
			return errors.Errorf("installing object %q: %w", key, err)
		}
		seen[key] = true
	}

	var missing []string
	for key, obj := range expected {
		if !seen[key] {
			if obj.Path != "" {
				key = path.Join(path.Dir(key), obj.Path)
			}
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return errors.Errorf("recovered object metadata references blobs that are not in the archive: %s", strings.Join(missing, "; "))
	}
	return nil
}

// syncObjectStoreDirectories makes the renamed blobs and any new parent
// directory entries durable before the database advertises the placements.
func syncObjectStoreDirectories(root *os.Root, expected map[string]domainrecovery.ObjectMetadataPath) error {
	if len(expected) == 0 {
		return nil
	}
	namespaceDirs := make(map[string]struct{})
	for key := range expected {
		dir := filepath.Join(objectStoreDirName, filepath.FromSlash(path.Dir(key)))
		namespaceDirs[dir] = struct{}{}
	}
	dirs := append(slices.Sorted(maps.Keys(namespaceDirs)), objectStoreDirName, ".")
	for _, name := range dirs {
		dir, err := root.Open(name)
		if err != nil {
			return errors.Errorf("opening object store directory %q: %w", name, err)
		}
		if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
			return errors.Errorf("synchronising object store directory %q: %w", name, err)
		}
	}
	return nil
}

// installBlob publishes a regular file after its contents match the archived
// metadata. Temporary files share the destination filesystem.
func installBlob(root *os.Root, key string, obj domainrecovery.ObjectMetadataPath, r io.Reader) (retErr error) {
	target := filepath.Join(objectStoreDirName, filepath.FromSlash(key))
	if err := root.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return errors.Capture(err)
	}
	tmp := target + ".partial"
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Capture(err)
	}
	defer func() {
		if out != nil {
			if closeErr := out.Close(); closeErr != nil {
				retErr = errors.Join(retErr, closeErr)
			}
		}
		_ = root.Remove(tmp)
	}()
	sum256, sum384 := sha256.New(), sha512.New384()
	if _, err := io.Copy(io.MultiWriter(out, sum256, sum384), r); err != nil {
		return errors.Capture(err)
	}
	if !strings.EqualFold(hex.EncodeToString(sum384.Sum(nil)), obj.SHA384) {
		return errors.New("SHA-384 mismatch")
	}
	if !strings.EqualFold(hex.EncodeToString(sum256.Sum(nil)), obj.SHA256) {
		return errors.New("SHA-256 mismatch")
	}
	if err := out.Sync(); err != nil {
		return errors.Capture(err)
	}
	closeErr := out.Close()
	out = nil
	if closeErr != nil {
		return errors.Capture(closeErr)
	}
	return errors.Capture(root.Rename(tmp, target))
}

func isHexSHA384(s string) bool {
	return len(s) == 2*sha512.Size384 && strings.Trim(s, "0123456789abcdefABCDEF") == ""
}

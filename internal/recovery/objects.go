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

// ObjectStoreService queries object metadata and records placements for one
// replayed database.
type ObjectStoreService interface {
	// GetObjectMetadataPaths describes the files required by this database.
	GetObjectMetadataPaths(context.Context) ([]domainrecovery.ObjectMetadataPath, error)

	// RecordObjectPlacements records the replacement node as the location of
	// every restored object in this database.
	RecordObjectPlacements(context.Context, string) error
}

// ObjectStoreServices supplies the controller object store service and opens
// a model-scoped object store service for the duration of a callback. Callers
// must not retain a model-scoped service after fn returns.
type ObjectStoreServices interface {
	// ControllerObjectStore returns the controller database's object store
	// service.
	ControllerObjectStore() ObjectStoreService

	// WithModelObjectStore opens the named model database for the duration of
	// fn and yields its scoped object store service.
	WithModelObjectStore(ctx context.Context, model coremodel.UUID, fn func(ObjectStoreService) error) error
}

// RestoreObjectStore installs the verified archive's blobs for every replayed
// database. ReadArchiveInto must stage the files archive first. Recovery
// exclusively owns the target. An error prevents completion even if some files
// or database transactions have already been committed.
func (c *ArchiveContents) RestoreObjectStore(ctx context.Context, svc ObjectStoreServices, dataDir, nodeID string) (int, error) {
	if c.filesArchivePath == "" {
		return 0, errors.New("object restoration requires root.tar to be staged with ReadArchiveInto")
	}
	if svc == nil {
		return 0, errors.New("object restoration requires object store services")
	}
	controller := svc.ControllerObjectStore()
	if controller == nil {
		return 0, errors.New("object restoration requires a controller object store service")
	}
	if nodeID == "" {
		return 0, errors.New("missing replacement object store node ID")
	}
	models := c.modelUUIDs()
	expected, err := collectExpectedObjects(ctx, svc, controller, models)
	if err != nil {
		return 0, errors.Capture(err)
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
	if err := recordObjectPlacements(ctx, svc, controller, models, nodeID); err != nil {
		return 0, errors.Capture(err)
	}
	return len(expected), nil
}

func collectExpectedObjects(
	ctx context.Context,
	svc ObjectStoreServices,
	controller ObjectStoreService,
	models []coremodel.UUID,
) (map[string]domainrecovery.ObjectMetadataPath, error) {
	expected := make(map[string]domainrecovery.ObjectMetadataPath)
	controllerPaths, err := controller.GetObjectMetadataPaths(ctx)
	if err != nil {
		return nil, errors.Errorf("controller object store: %w", err)
	}
	if err := addExpectedObjects(expected, coredatabase.ControllerNS, controllerPaths); err != nil {
		return nil, errors.Capture(err)
	}
	for _, model := range models {
		if err := collectModelObjects(ctx, svc, model, expected); err != nil {
			return nil, errors.Capture(err)
		}
	}
	return expected, nil
}

func collectModelObjects(
	ctx context.Context,
	svc ObjectStoreServices,
	model coremodel.UUID,
	expected map[string]domainrecovery.ObjectMetadataPath,
) error {
	if err := model.Validate(); err != nil {
		return errors.Capture(err)
	}
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	var paths []domainrecovery.ObjectMetadataPath
	err := svc.WithModelObjectStore(ctx, model, func(modelSvc ObjectStoreService) error {
		if modelSvc == nil {
			return errors.New("missing model object store service")
		}
		var err error
		paths, err = modelSvc.GetObjectMetadataPaths(ctx)
		return err
	})
	if err != nil {
		return errors.Errorf("model %q object store: %w", model, err)
	}
	return errors.Capture(addExpectedObjects(expected, model.String(), paths))
}

func addExpectedObjects(
	expected map[string]domainrecovery.ObjectMetadataPath,
	namespace string,
	paths []domainrecovery.ObjectMetadataPath,
) error {
	for _, obj := range paths {
		if !isHexSHA384(obj.SHA384) {
			return errors.Errorf("recovered object metadata references an invalid blob hash %q (namespace %q, path %q)",
				obj.SHA384, namespace, obj.Path)
		}
		expected[path.Join(namespace, obj.SHA384)] = obj
	}
	return nil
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

func recordObjectPlacements(
	ctx context.Context,
	svc ObjectStoreServices,
	controller ObjectStoreService,
	models []coremodel.UUID,
	nodeID string,
) error {
	if err := controller.RecordObjectPlacements(ctx, nodeID); err != nil {
		return errors.Errorf("controller object store: %w", err)
	}
	for _, model := range models {
		if err := recordModelPlacements(ctx, svc, model, nodeID); err != nil {
			return errors.Capture(err)
		}
	}
	return nil
}

func recordModelPlacements(
	ctx context.Context,
	svc ObjectStoreServices,
	model coremodel.UUID,
	nodeID string,
) error {
	if err := ctx.Err(); err != nil {
		return errors.Capture(err)
	}
	err := svc.WithModelObjectStore(ctx, model, func(modelSvc ObjectStoreService) error {
		if modelSvc == nil {
			return errors.New("missing model object store service")
		}
		return modelSvc.RecordObjectPlacements(ctx, nodeID)
	})
	if err != nil {
		return errors.Errorf("model %q object store: %w", model, err)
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

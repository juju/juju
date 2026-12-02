// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"time"

	corecharm "github.com/juju/juju/core/charm"
	coreresource "github.com/juju/juju/core/resource"
	applicationcharm "github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/domain/resource"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/internal/errors"
)

const (
	// controllerSnapResourceName is the file resource the machine controller
	// charm declares for the controller snap. Step 3 freezes this name.
	controllerSnapResourceName = "jujud-snap"

	// controllerSnapResourceFilename is the filename the machine controller
	// charm declares for the controller snap resource. The resource is an
	// archive of the controller snap and, when it is signed, its assertion.
	controllerSnapResourceFilename = "jujud-snap.tar"
)

// controllerSnapResource returns the file resource metadata the controller
// charm declares for the controller snap, or nil when the charm declares no
// such resource. A declared resource with the wrong kind or filename is a
// contract violation and returns an error.
func controllerSnapResource(ch charm.Charm) (*charmresource.Meta, error) {
	meta := ch.Meta()
	if meta == nil {
		return nil, errors.New("controller charm has no metadata")
	}

	res, ok := meta.Resources[controllerSnapResourceName]
	if !ok {
		return nil, nil
	}
	if res.Type != charmresource.TypeFile {
		return nil, errors.Errorf(
			"controller charm resource %q has type %q, expected %q",
			controllerSnapResourceName, res.Type.String(), charmresource.TypeFile.String())
	}
	if res.Path != controllerSnapResourceFilename {
		return nil, errors.Errorf(
			"controller charm resource %q has filename %q, expected %q",
			controllerSnapResourceName, res.Path, controllerSnapResourceFilename)
	}
	return &res, nil
}

// controllerSnapMaterial is the verified controller snap material, packaged as
// the deterministic jujud-snap.tar bundle in a private temporary file.
type controllerSnapMaterial struct {
	file *os.File
	path string
	// size and fingerprint describe the bundle bytes, and are the values
	// claimed to StoreResource.
	size        int64
	fingerprint charmresource.Fingerprint
	// rawSnapFingerprint is the SHA384 of the raw snap bytes. It is a
	// diagnostic aid: the uploaded fingerprint is the bundle's.
	rawSnapFingerprint charmresource.Fingerprint
	// hasAssertion reports whether the bundle carries the optional
	// jujud.assert member.
	hasAssertion bool
}

// Reader returns a new reader over the whole bundle.
func (s *controllerSnapMaterial) Reader() io.Reader {
	return io.NewSectionReader(s.file, 0, s.size)
}

// Close releases the bundle and removes the temporary file. It must be called
// on every success and error path: the bundle is scratch space, not a replay
// input, and the snap-private staged material is the only retained source.
func (s *controllerSnapMaterial) Close() error {
	err := s.file.Close()
	if rmErr := os.Remove(s.path); rmErr != nil && !os.IsNotExist(rmErr) {
		err = errors.Join(err, rmErr)
	}
	return err
}

// openControllerSnapMaterial opens the snap-private controller snap material
// staged by cloud-init, verifies it, and packages it into the deterministic
// jujud-snap.tar bundle that is uploaded as the jujud-snap resource.
//
// The raw snap must be a regular file larger than the squashfs magic and must
// start with that magic. The optional assertion is included only when it
// exists, and must then be a non-empty regular file. A missing or malformed
// source is an error: bootstrap cannot deliver controller snap material it
// cannot verify.
//
// The bundle is written without loading the snap into memory, and the caller
// owns closing it.
func openControllerSnapMaterial(dataDir string) (*controllerSnapMaterial, error) {
	snapPath := bootstrap.ControllerSnapStagingPath(dataDir)
	assertPath := bootstrap.ControllerSnapAssertStagingPath(dataDir)

	snapFile, err := os.Open(snapPath)
	if err != nil {
		return nil, errors.Errorf(
			"opening staged controller snap %q (bootstrap stages the controller snap archive at this path before deploying the controller charm): %w",
			snapPath, err)
	}
	closeSnap := func(err error) (*controllerSnapMaterial, error) {
		_ = snapFile.Close()
		return nil, err
	}

	info, err := snapFile.Stat()
	if err != nil {
		return closeSnap(errors.Errorf("inspecting staged controller snap %q: %w", snapPath, err))
	}
	if info.IsDir() {
		return closeSnap(errors.Errorf("staged controller snap %q is a directory", snapPath))
	}

	// The staged snap is the archive that snapd installed on this machine
	// during cloud-init, so its content is already established; its size is
	// all the bundle writer needs.

	// The assertion is staged only when the bootstrap selected signed snap
	// material, so its presence is the signal to include it.
	assertFile, assertSize, hasAssertion, err := openControllerSnapAssertion(assertPath)
	if err != nil {
		return closeSnap(err)
	}
	if hasAssertion {
		defer func() { _ = assertFile.Close() }()
	}

	// Hash the raw snap bytes as they stream into the bundle; the raw
	// fingerprint is a diagnostic for the packaged material.
	rawSnapHash := charmresource.NewFingerprintHash()
	var assertionReader io.Reader
	if hasAssertion {
		assertionReader = io.NewSectionReader(assertFile, 0, assertSize)
	}
	material, err := writeControllerSnapBundle(dataDir,
		io.TeeReader(io.NewSectionReader(snapFile, 0, info.Size()), rawSnapHash),
		info.Size(),
		assertionReader,
		assertSize,
		hasAssertion)
	if err != nil {
		return closeSnap(err)
	}

	// The verified raw sources are no longer needed once the bundle exists;
	// the staged material itself stays untouched.
	if err := snapFile.Close(); err != nil {
		_ = material.Close()
		return nil, errors.Errorf("closing staged controller snap %q: %w", snapPath, err)
	}
	if hasAssertion {
		if err := assertFile.Close(); err != nil {
			_ = material.Close()
			return nil, errors.Errorf("closing staged controller assertion %q: %w", assertPath, err)
		}
	}

	material.rawSnapFingerprint = rawSnapHash.Fingerprint()
	material.hasAssertion = hasAssertion
	return material, nil
}

// openControllerSnapAssertion opens the optional staged assertion. An absent
// file is not an error: unsigned material has none. A present assertion must
// be a non-empty regular file.
func openControllerSnapAssertion(path string) (*os.File, int64, bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, 0, false, nil
	} else if err != nil {
		return nil, 0, false, errors.Errorf("inspecting staged controller assertion %q: %w", path, err)
	}
	if info.IsDir() {
		return nil, 0, false, errors.Errorf("staged controller assertion %q is a directory", path)
	}
	if info.Size() == 0 {
		return nil, 0, false, errors.Errorf("staged controller assertion %q is empty", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, false, errors.Errorf("opening staged controller assertion %q: %w", path, err)
	}
	return file, info.Size(), true, nil
}

// writeControllerSnapBundle writes the deterministic uncompressed USTAR
// bundle into a private temporary file under dataDir and returns the bundle.
// The archive contains exactly the jujud.snap member and, when present, the
// jujud.assert member: regular files, mode 0644, uid/gid 0, epoch timestamp,
// so identical staged inputs produce identical resource bytes. The bundle
// bytes are hashed as they are written, so the snap is never loaded into
// memory.
func writeControllerSnapBundle(
	dataDir string,
	snap io.Reader,
	snapSize int64,
	assertion io.Reader,
	assertionSize int64,
	hasAssertion bool,
) (*controllerSnapMaterial, error) {
	tmpFile, err := os.CreateTemp(dataDir, "jujud-snap-*.tar")
	if err != nil {
		return nil, errors.Errorf("creating temporary controller snap bundle: %w", err)
	}
	fail := func(err error) (*controllerSnapMaterial, error) {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, err
	}

	bundleHash := charmresource.NewFingerprintHash()
	writer := tar.NewWriter(io.MultiWriter(tmpFile, bundleHash))

	if err := writeTarMember(writer, bootstrap.ControllerSnapArchive, snapSize, snap); err != nil {
		return fail(errors.Errorf("writing controller snap bundle member %q: %w", bootstrap.ControllerSnapArchive, err))
	}
	if hasAssertion {
		if err := writeTarMember(writer, bootstrap.ControllerSnapAssertArchive, assertionSize, assertion); err != nil {
			return fail(errors.Errorf("writing controller snap bundle member %q: %w", bootstrap.ControllerSnapAssertArchive, err))
		}
	}
	if err := writer.Close(); err != nil {
		return fail(errors.Errorf("closing controller snap bundle: %w", err))
	}
	if err := tmpFile.Sync(); err != nil {
		return fail(errors.Errorf("flushing controller snap bundle: %w", err))
	}

	info, err := tmpFile.Stat()
	if err != nil {
		return fail(errors.Errorf("inspecting controller snap bundle: %w", err))
	}

	return &controllerSnapMaterial{
		file:        tmpFile,
		path:        tmpFile.Name(),
		size:        info.Size(),
		fingerprint: bundleHash.Fingerprint(),
	}, nil
}

// writeTarMember writes one deterministic regular-file member to the bundle.
func writeTarMember(writer *tar.Writer, name string, size int64, src io.Reader) error {
	header := &tar.Header{
		Name:     name,
		Size:     size,
		Typeflag: tar.TypeReg,
		Mode:     0o644,
		Uid:      0,
		Gid:      0,
		ModTime:  time.Unix(0, 0).UTC(),
		Format:   tar.FormatUSTAR,
	}
	if err := writer.WriteHeader(header); err != nil {
		return err
	}
	written, err := io.Copy(writer, src)
	if err != nil {
		return err
	}
	if written != size {
		return errors.Errorf("wrote %d bytes, expected %d", written, size)
	}
	return nil
}

// controllerCharmLocator returns the locator of the controller charm the
// controller application references. AddCharm and CreateIAASApplication must
// both use it, so the application reuses the persisted charm instead of
// inserting a second copy.
func controllerCharmLocator(info DeployCharmInfo) (applicationcharm.CharmLocator, error) {
	source, err := applicationcharm.ParseCharmSchema(charm.Schema(info.URL.Schema))
	if err != nil {
		return applicationcharm.CharmLocator{}, errors.Errorf("charm source for %s: %w", info.URL, err)
	}
	revision := -1
	if info.Origin.Revision != nil {
		revision = *info.Origin.Revision
	}
	return applicationcharm.CharmLocator{
		Name:     info.URL.Name,
		Revision: revision,
		Source:   source,
	}, nil
}

// coreCharmSource converts the application-domain charm source into the core
// charm source that AddCharm expects. It mirrors the domain's own
// decodeCharmSource mapping.
func coreCharmSource(source applicationcharm.CharmSource) (corecharm.Source, error) {
	switch source {
	case applicationcharm.LocalSource:
		return corecharm.Local, nil
	case applicationcharm.CharmHubSource:
		return corecharm.CharmHub, nil
	default:
		return "", errors.Errorf("unknown charm source %q", source)
	}
}

// controllerApplicationExists reports whether the controller application
// already exists.
func (d *IAASDeployer) controllerApplicationExists(ctx context.Context) (bool, error) {
	_, err := d.baseDeployer.applicationService.GetApplicationUUIDByName(ctx, bootstrap.ControllerApplicationName)
	if errors.Is(err, applicationerrors.ApplicationNotFound) {
		return false, nil
	} else if err != nil {
		return false, errors.Errorf("checking for the controller application: %w", err)
	}
	return true, nil
}

// requireControllerResourceServices reports an actionable error when the
// controller charm declares the snap resource but this build cannot deliver
// it.
func (d *IAASDeployer) requireControllerResourceServices() error {
	if d.charmService != nil && d.resourceService != nil {
		return nil
	}
	return errors.Errorf(
		"the controller charm declares resource %q but this bootstrap build has no controller resource delivery service",
		controllerSnapResourceName)
}

// ensureControllerSnapResource persists the controller charm, stages one
// pending jujud-snap resource, and uploads the verified staged controller snap
// material as the deterministic bundle. It returns the single pending resource
// uuid that application creation must attach, or nil when the charm declares
// no snap resource. The caller checks for an existing controller application
// before calling it.
func (d *IAASDeployer) ensureControllerSnapResource(
	ctx context.Context,
	info DeployCharmInfo,
	snapResource *charmresource.Meta,
	downloadInfo *applicationcharm.DownloadInfo,
) ([]coreresource.UUID, error) {
	if snapResource == nil {
		return nil, nil
	}
	if err := d.requireControllerResourceServices(); err != nil {
		return nil, errors.Capture(err)
	}

	locator, err := controllerCharmLocator(info)
	if err != nil {
		return nil, errors.Capture(err)
	}

	source, err := coreCharmSource(locator.Source)
	if err != nil {
		return nil, errors.Capture(err)
	}

	if _, _, err := d.charmService.AddCharm(ctx, applicationcharm.AddCharmArgs{
		Charm:              info.Charm,
		Source:             source,
		ReferenceName:      locator.Name,
		Revision:           locator.Revision,
		Hash:               info.Origin.Hash,
		ArchivePath:        info.ArchivePath,
		ObjectStoreUUID:    info.ObjectStoreUUID,
		Architecture:       info.Origin.Platform.Architecture,
		DownloadInfo:       downloadInfo,
		RequiresSequencing: false,
	}); err != nil && !errors.Is(err, applicationerrors.CharmAlreadyExists) {
		return nil, errors.Errorf("persisting the controller charm: %w", err)
	}

	// Reconcile any candidate a previous attempt left behind before staging a
	// new one; at most one staged candidate may exist per attempt.
	if err := d.removeUnattachedControllerSnapResource(ctx); err != nil {
		return nil, errors.Capture(err)
	}

	material, err := openControllerSnapMaterial(d.dataDir)
	if err != nil {
		return nil, errors.Capture(err)
	}
	defer func() {
		if err := material.Close(); err != nil {
			d.logger.Warningf(ctx, "removing temporary controller snap bundle: %v", err)
		}
	}()

	staged, err := d.resourceService.AddResourcesBeforeApplication(ctx,
		resource.AddResourcesBeforeApplicationArgs{
			ApplicationName: bootstrap.ControllerApplicationName,
			CharmLocator:    locator,
			ResourceDetails: []resource.AddResourceDetails{{
				Name:   controllerSnapResourceName,
				Origin: charmresource.OriginUpload,
			}},
		})
	if err != nil {
		return nil, errors.Errorf("staging resource %q: %w", controllerSnapResourceName, err)
	}
	if len(staged) != 1 {
		return nil, d.compensateControllerSnapResource(ctx, errors.Errorf(
			"staging resource %q returned %d resources, expected 1",
			controllerSnapResourceName, len(staged)))
	}

	if _, err := d.resourceService.StoreResource(ctx, resource.StoreResourceArgs{
		ResourceUUID: staged[0],
		Reader:       material.Reader(),
		Size:         material.size,
		Fingerprint:  material.fingerprint,
	}); err != nil {
		return nil, d.compensateControllerSnapResource(ctx, errors.Errorf(
			"uploading resource %q: %w", controllerSnapResourceName, err))
	}

	return staged, nil
}

// compensateControllerSnapResource removes a staged controller snap resource
// that was not attached, joining a cleanup failure to cause.
func (d *IAASDeployer) compensateControllerSnapResource(ctx context.Context, cause error) error {
	if err := d.removeUnattachedControllerSnapResource(ctx); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// removeUnattachedControllerSnapResource removes staged controller snap
// resources that application creation did not attach. The operation is
// attachment checked and idempotent, and it is safe to call when nothing is
// staged. It runs with a context that survives cancellation of the bootstrap
// operation, because an application create result is unknown precisely when the
// caller's context is done. It requires the resource services, so a
// resource-declaring charm on a build without them fails before writing.
func (d *IAASDeployer) removeUnattachedControllerSnapResource(ctx context.Context) error {
	if err := d.requireControllerResourceServices(); err != nil {
		return errors.Capture(err)
	}
	err := d.resourceService.RemoveUnattachedPendingResources(
		context.WithoutCancel(ctx),
		bootstrap.ControllerApplicationName,
		[]string{controllerSnapResourceName},
	)
	if err != nil {
		return errors.Errorf("removing unattached controller snap resource: %w", err)
	}
	return nil
}

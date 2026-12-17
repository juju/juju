// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package bootstrap

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	stdtesting "testing"

	"github.com/juju/tc"

	applicationcharm "github.com/juju/juju/domain/application/charm"
	"github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/environs/bootstrap"
)

type controllerSnapResourceSuite struct {
	baseSuite
}

func TestControllerSnapResourceSuite(t *stdtesting.T) {
	tc.Run(t, &controllerSnapResourceSuite{})
}

func (s *controllerSnapResourceSuite) TestControllerSnapResourceNotDeclared(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectControllerCharmMeta(resourceFreeCharmMeta())
	res, err := controllerSnapResource(s.charm)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.IsNil)
}

func (s *controllerSnapResourceSuite) TestControllerSnapResourceDeclared(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectControllerCharmMeta(controllerSnapCharmMeta())
	res, err := controllerSnapResource(s.charm)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res, tc.Not(tc.IsNil))
	c.Check(res.Type, tc.Equals, charmresource.TypeFile)
	c.Check(res.Path, tc.Equals, controllerSnapResourceFilename)
}

func (s *controllerSnapResourceSuite) TestControllerSnapResourceWrongType(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectControllerCharmMeta(&charm.Meta{
		Name: "controller",
		Resources: map[string]charmresource.Meta{
			controllerSnapResourceName: {
				Name: controllerSnapResourceName,
				Type: charmresource.TypeContainerImage,
				Path: controllerSnapResourceFilename,
			},
		},
	})
	_, err := controllerSnapResource(s.charm)
	c.Assert(err, tc.ErrorMatches,
		`.*controller charm resource "jujud-snap" has type "oci-image", expected "file"`)
}

func (s *controllerSnapResourceSuite) TestControllerSnapResourceWrongFilename(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectControllerCharmMeta(&charm.Meta{
		Name: "controller",
		Resources: map[string]charmresource.Meta{
			controllerSnapResourceName: {
				Name: controllerSnapResourceName,
				Type: charmresource.TypeFile,
				Path: "jujud.snap",
			},
		},
	})
	_, err := controllerSnapResource(s.charm)
	c.Assert(err, tc.ErrorMatches,
		`.*controller charm resource "jujud-snap" has filename "jujud.snap", expected "jujud-snap.tar"`)
}

func (s *controllerSnapResourceSuite) TestControllerSnapResourceNoMetadata(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.expectControllerCharmMeta(nil)
	_, err := controllerSnapResource(s.charm)
	c.Assert(err, tc.ErrorMatches, "controller charm has no metadata")
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnap(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)

	material, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = material.Close() }()

	// The bundle fingerprint describes the bytes uploaded as the resource.
	reader := material.Reader()
	bundle, err := io.ReadAll(reader)
	c.Assert(err, tc.ErrorIsNil)
	bundleFingerprint, err := charmresource.GenerateFingerprint(bytes.NewReader(bundle))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(material.fingerprint.String(), tc.Equals, bundleFingerprint.String())
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapMissing(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	path := bootstrap.ControllerSnapStagingPath(cfg.DataDir)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches, `opening staged controller snap "`+path+`".*`)
	c.Check(err, tc.ErrorMatches,
		`opening staged controller snap ".*" \(bootstrap stages the controller snap archive at this path before deploying the controller charm\): .*`)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapDirectory(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	path := bootstrap.ControllerSnapStagingPath(cfg.DataDir)
	c.Assert(os.MkdirAll(path, 0o755), tc.ErrorIsNil)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches, `staged controller snap "`+path+`" is a directory`)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapNonRegularFile(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	path := bootstrap.ControllerSnapStagingPath(cfg.DataDir)
	c.Assert(os.MkdirAll(filepath.Dir(path), 0o755), tc.ErrorIsNil)
	c.Assert(os.Symlink(os.DevNull, path), tc.ErrorIsNil)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches, `staged controller snap "`+path+`" is not a regular file`)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapSignedPair(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	fixture := controllerSnapFixture()
	assertion := []byte("assertion-material")
	s.writeStagedControllerSnap(c, cfg.DataDir, fixture)
	s.writeStagedControllerAssertion(c, cfg.DataDir, assertion)

	material, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = material.Close() }()

	s.checkBundlePayload(c, material.Reader(), fixture, assertion)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapEmptyAssertion(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())
	s.writeStagedControllerAssertion(c, cfg.DataDir, nil)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches,
		`staged controller assertion ".*" is empty`)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapAssertionDirectory(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())
	assertPath := bootstrap.ControllerSnapAssertStagingPath(cfg.DataDir)
	c.Assert(os.MkdirAll(assertPath, 0o755), tc.ErrorIsNil)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches,
		`staged controller assertion "`+assertPath+`" is a directory`)
}

func (s *controllerSnapResourceSuite) TestOpenControllerSnapNonRegularAssertion(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())
	assertPath := bootstrap.ControllerSnapAssertStagingPath(cfg.DataDir)
	c.Assert(os.Symlink(os.DevNull, assertPath), tc.ErrorIsNil)

	_, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorMatches,
		`staged controller assertion "`+assertPath+`" is not a regular file`)
}

// TestOpenControllerSnapBundleMembers verifies the deterministic bundle
// contract: exactly the jujud.snap member and, when present, jujud.assert;
// regular files, mode 0644, uid/gid 0, epoch mtime, no directory or PAX
// entries, and byte-exact payloads.
func (s *controllerSnapResourceSuite) TestOpenControllerSnapBundleMembers(c *tc.C) {
	defer s.setupMocks(c).Finish()

	fixture := controllerSnapFixture()
	assertion := []byte("assertion-material")

	for _, test := range []struct {
		description   string
		hasAssertion  bool
		expectedNames []string
	}{
		{description: "unsigned", hasAssertion: false, expectedNames: []string{bootstrap.ControllerSnapArchive}},
		{description: "signed", hasAssertion: true, expectedNames: []string{bootstrap.ControllerSnapArchive, bootstrap.ControllerSnapAssertArchive}},
	} {
		c.Logf("running test case %q", test.description)

		cfg := s.newConfig(c)
		s.writeStagedControllerSnap(c, cfg.DataDir, fixture)
		if test.hasAssertion {
			s.writeStagedControllerAssertion(c, cfg.DataDir, assertion)
		}

		material, err := openControllerSnapMaterial(cfg.DataDir)
		c.Assert(err, tc.ErrorIsNil)

		reader := tar.NewReader(material.Reader())
		for _, expectedName := range test.expectedNames {
			header, err := reader.Next()
			c.Assert(err, tc.ErrorIsNil)
			c.Check(header.Name, tc.Equals, expectedName)
			c.Check(header.Typeflag, tc.Equals, byte(tar.TypeReg))
			c.Check(header.Mode, tc.Equals, int64(0o644))
			c.Check(header.Uid, tc.Equals, 0)
			c.Check(header.Gid, tc.Equals, 0)
			c.Check(header.ModTime.Unix(), tc.Equals, int64(0))
			c.Check(header.Format, tc.Equals, tar.FormatUSTAR)
		}
		_, err = reader.Next()
		c.Assert(err, tc.Equals, io.EOF, tc.Commentf("unexpected extra bundle member"))

		if test.hasAssertion {
			s.checkBundlePayload(c, material.Reader(), fixture, assertion)
		} else {
			s.checkBundlePayload(c, material.Reader(), fixture)
		}
		_ = material.Close()
	}
}

// checkBundlePayload reads the bundle members and checks each payload.
func (s *controllerSnapResourceSuite) checkBundlePayload(c *tc.C, r io.Reader, expected ...[]byte) {
	reader := tar.NewReader(r)
	for _, want := range expected {
		_, err := reader.Next()
		c.Assert(err, tc.ErrorIsNil)
		content, err := io.ReadAll(reader)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(content, tc.DeepEquals, want)
	}
}

// TestOpenControllerSnapBundleDeterministic verifies that identical staged
// inputs produce identical bundle bytes.
func (s *controllerSnapResourceSuite) TestOpenControllerSnapBundleDeterministic(c *tc.C) {
	defer s.setupMocks(c).Finish()

	cfg := s.newConfig(c)
	s.writeStagedControllerSnap(c, cfg.DataDir, controllerSnapFixture())
	s.writeStagedControllerAssertion(c, cfg.DataDir, []byte("assertion-material"))

	first, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = first.Close() }()

	second, err := openControllerSnapMaterial(cfg.DataDir)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = second.Close() }()

	c.Check(first.fingerprint.String(), tc.Equals, second.fingerprint.String())
	c.Check(first.size, tc.Equals, second.size)
}

func (s *controllerSnapResourceSuite) TestControllerCharmLocatorLocal(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerCharmInfo()
	info.Origin.Revision = new(5)

	locator, err := controllerCharmLocator(info)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator.Name, tc.Equals, "juju-controller")
	c.Check(locator.Revision, tc.Equals, 5)
	c.Check(locator.Source, tc.Equals, applicationcharm.LocalSource)
}

func (s *controllerSnapResourceSuite) TestControllerCharmLocatorNoRevision(c *tc.C) {
	defer s.setupMocks(c).Finish()

	info := s.controllerCharmInfo()
	locator, err := controllerCharmLocator(info)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator.Revision, tc.Equals, -1)
	c.Check(locator.Source, tc.Equals, applicationcharm.LocalSource)
	c.Check(locator.Name, tc.Equals, "juju-controller")
}

func (s *controllerSnapResourceSuite) TestControllerCharmLocatorCharmHub(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// The name always comes from the resolved URL, the Step 2 package
	// identity contract, never from the topology default.
	info := s.controllerCharmInfo()
	info.URL = charm.MustParseURL("ch:juju-controller-1")
	info.Origin.Revision = new(1)

	locator, err := controllerCharmLocator(info)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator.Name, tc.Equals, "juju-controller")
	c.Check(locator.Revision, tc.Equals, 1)
	c.Check(locator.Source, tc.Equals, applicationcharm.CharmHubSource)
}

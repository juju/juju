// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package service

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/core/arch"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	charmtesting "github.com/juju/juju/core/charm/testing"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/objectstore"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	"github.com/juju/juju/domain/application/charm/store"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	charmassumes "github.com/juju/juju/domain/deployment/charm/assumes"
	"github.com/juju/juju/domain/deployment/charm/resource"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/testcharms"
)

type charmServiceSuite struct {
	baseSuite
}

type charmWithScriptletSources struct {
	internalcharm.Charm
	sources            []internalcharm.ScriptletSource
	hasHooksOrDispatch bool
}

func (c charmWithScriptletSources) ScriptletSources() []internalcharm.ScriptletSource {
	return c.sources
}

func (c charmWithScriptletSources) HasHooksOrDispatchFile() bool {
	return c.hasHooksOrDispatch
}

func unitlessAssumes() *charmassumes.ExpressionTree {
	return &charmassumes.ExpressionTree{
		Expression: charmassumes.CompositeExpression{
			ExprType: charmassumes.AllOfExpression,
			SubExpressions: []charmassumes.Expression{
				charmassumes.FeatureExpression{
					Name:       "unitless",
					Constraint: charmassumes.VersionGTE,
					Version:    &semversion.Number{Major: 1},
				},
			},
		},
	}
}

func TestCharmServiceSuite(t *testing.T) {
	tc.Run(t, &charmServiceSuite{})
}

func (s *charmServiceSuite) TestGetCharmIDWithoutRevision(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.getCharmID(c.Context(), charm.GetCharmArgs{
		Name:   "foo",
		Source: charm.CharmHubSource,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmIDWithoutSource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.getCharmID(c.Context(), charm.GetCharmArgs{
		Name:     "foo",
		Revision: new(42),
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmSourceNotValid)
}

func (s *charmServiceSuite) TestGetCharmIDInvalidName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.getCharmID(c.Context(), charm.GetCharmArgs{
		Name: "Foo",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

func (s *charmServiceSuite) TestGetCharmIDInvalidSource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.getCharmID(c.Context(), charm.GetCharmArgs{
		Name:     "foo",
		Revision: new(42),
		Source:   "wrong-source",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmSourceNotValid)
}

func (s *charmServiceSuite) TestGetCharmID(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	rev := 42

	s.state.EXPECT().GetCharmID(gomock.Any(), "foo", rev, charm.LocalSource).Return(id, nil)

	result, err := s.service.getCharmID(c.Context(), charm.GetCharmArgs{
		Name:     "foo",
		Revision: &rev,
		Source:   charm.LocalSource,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.Equals, id)
}

func (s *charmServiceSuite) TestIsCharmAvailable(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().IsCharmAvailable(gomock.Any(), id).Return(true, nil)

	result, err := s.service.IsCharmAvailable(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmServiceSuite) TestIsCharmAvailableCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().IsCharmAvailable(gomock.Any(), id).Return(false, applicationerrors.CharmNotFound)

	_, err := s.service.IsCharmAvailable(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestSupportsContainers(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().SupportsContainers(gomock.Any(), id).Return(true, nil)

	result, err := s.service.SupportsContainers(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.IsTrue)
}

func (s *charmServiceSuite) TestSupportsContainersCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().SupportsContainers(gomock.Any(), id).Return(false, applicationerrors.CharmNotFound)

	_, err := s.service.SupportsContainers(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Conversion of the metadata tests is done in the types package.

	id := charmtesting.GenCharmID(c)

	s.state.EXPECT().GetCharmID(gomock.Any(), "foo", 42, charm.LocalSource).Return(id, nil)
	s.state.EXPECT().GetCharm(gomock.Any(), id).Return(charm.Charm{
		Metadata: charm.Metadata{
			Name: "foo",

			// RunAs becomes mandatory when being persisted. Empty string is not
			// allowed.
			RunAs: "default",
		},
		Source:    charm.LocalSource,
		Revision:  42,
		Available: true,
	}, nil, nil)

	metadata, locator, isAvailable, err := s.service.GetCharm(c.Context(), charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.LocalSource,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(metadata.Meta(), tc.DeepEquals, &internalcharm.Meta{
		Name: "foo",

		// Notice that the RunAs field becomes empty string when being returned.
	})
	c.Check(locator, tc.Equals, charm.CharmLocator{
		Source:   charm.LocalSource,
		Revision: 42,
	})
	c.Check(isAvailable, tc.Equals, true)
}

func (s *charmServiceSuite) TestGetCharmCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.state.EXPECT().GetCharmID(gomock.Any(), "foo", 42, charm.LocalSource).Return(id, applicationerrors.CharmNotFound)

	_, _, _, err := s.service.GetCharm(c.Context(), charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.LocalSource,
	})

	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmMetadata(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Conversion of the metadata tests is done in the types package.

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadata(gomock.Any(), id).Return(charm.Metadata{
		Name: "foo",

		// RunAs becomes mandatory when being persisted. Empty string is not
		// allowed.
		RunAs: "default",
	}, nil)

	metadata, err := s.service.GetCharmMetadata(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(metadata, tc.DeepEquals, internalcharm.Meta{
		Name: "foo",

		// Notice that the RunAs field becomes empty string when being returned.
	})
}

func (s *charmServiceSuite) TestGetCharmMetadataCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadata(gomock.Any(), id).Return(charm.Metadata{}, applicationerrors.CharmNotFound)

	_, err := s.service.GetCharmMetadata(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmMetadataDescription(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataDescription(gomock.Any(), id).Return("description for a charm", nil)

	description, err := s.service.GetCharmMetadataDescription(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(description, tc.Equals, "description for a charm")
}

func (s *charmServiceSuite) TestGetCharmMetadataDescriptionCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataDescription(gomock.Any(), id).Return("", applicationerrors.CharmNotFound)

	_, err := s.service.GetCharmMetadataDescription(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmMetadataStorage(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataStorage(gomock.Any(), id).Return(map[string]charm.Storage{
		"foo": {
			Name:        "foo",
			Description: "description",
			Type:        charm.StorageBlock,
			Location:    "/foo",
		},
	}, nil)

	storage, err := s.service.GetCharmMetadataStorage(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(storage, tc.DeepEquals, map[string]internalcharm.Storage{
		"foo": {
			Name:        "foo",
			Description: "description",
			Type:        internalcharm.StorageBlock,
			Location:    "/foo",
		},
	})
}

func (s *charmServiceSuite) TestGetCharmMetadataStorageCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataStorage(gomock.Any(), id).Return(nil, applicationerrors.CharmNotFound)

	_, err := s.service.GetCharmMetadataStorage(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmMetadataResources(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataResources(gomock.Any(), id).Return(map[string]charm.Resource{
		"foo": {
			Name:        "foo",
			Type:        charm.ResourceTypeFile,
			Description: "description",
			Path:        "/foo",
		},
	}, nil)

	resources, err := s.service.GetCharmMetadataResources(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(resources, tc.DeepEquals, map[string]resource.Meta{
		"foo": {
			Name:        "foo",
			Type:        resource.TypeFile,
			Description: "description",
			Path:        "/foo",
		},
	})
}

func (s *charmServiceSuite) TestGetCharmMetadataResourcesCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmMetadataResources(gomock.Any(), id).Return(nil, applicationerrors.CharmNotFound)

	_, err := s.service.GetCharmMetadataResources(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestCharmManifest(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmManifest(gomock.Any(), id).Return(s.minimalManifest(), nil)

	manifest, err := s.service.GetCharmManifest(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(manifest, tc.DeepEquals, internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name:          "ubuntu",
			Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
			Architectures: []string{"amd64"},
		}},
	})
}

func (s *charmServiceSuite) TestCharmManifestInvalid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmManifest(gomock.Any(), id).Return(charm.Manifest{
		Bases: []charm.Base{{}},
	}, nil)

	_, err := s.service.GetCharmManifest(c.Context(), locator)
	c.Assert(err, tc.ErrorMatches, "decode bases.*")
}

func (s *charmServiceSuite) TestGetCharmActions(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmActions(gomock.Any(), id).Return(charm.Actions{
		Actions: map[string]charm.Action{
			"foo": {
				Description: "bar",
			},
		},
	}, nil)

	actions, err := s.service.GetCharmActions(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(actions, tc.DeepEquals, internalcharm.Actions{
		ActionSpecs: map[string]internalcharm.ActionSpec{
			"foo": {
				Description: "bar",
			},
		},
	})
}

func (s *charmServiceSuite) TestGetCharmConfig(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmConfig(gomock.Any(), id).Return(charm.Config{
		Options: map[string]charm.Option{
			"foo": {
				Type: "string",
			},
		},
	}, nil)

	config, err := s.service.GetCharmConfig(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(config, tc.DeepEquals, internalcharm.ConfigSpec{
		Options: map[string]internalcharm.Option{
			"foo": {
				Type: "string",
			},
		},
	})
}

func (s *charmServiceSuite) TestGetCharmArchivePath(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmArchivePath(gomock.Any(), id).Return("archive-path", nil)

	path, err := s.service.GetCharmArchivePath(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(path, tc.Equals, "archive-path")
}

func (s *charmServiceSuite) TestGetCharmArchivePathCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmArchivePath(gomock.Any(), id).Return("archive-path", applicationerrors.CharmNotFound)

	_, err := s.service.GetCharmArchivePath(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestGetCharmArchive(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)
	archive := io.NopCloser(strings.NewReader("archive-content"))

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmArchiveMetadata(gomock.Any(), id).Return("archive-path", "hash", nil)
	s.charmStore.EXPECT().Get(gomock.Any(), "archive-path").Return(archive, nil)

	reader, hash, err := s.service.GetCharmArchive(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(hash, tc.Equals, "hash")

	content, err := io.ReadAll(reader)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(content), tc.Equals, "archive-content")
}

func (s *charmServiceSuite) TestGetCharmArchiveBySHA256Prefix(c *tc.C) {
	defer s.setupMocks(c).Finish()

	archive := io.NopCloser(strings.NewReader("archive-content"))

	hash := "fab5b76e7c234d9c929014d46ef0a5db9c8b6e9fd63bdc3ba9c2b903471bc77e"

	s.charmStore.EXPECT().GetBySHA256Prefix(gomock.Any(), "prefix").Return(archive, objectstore.Digest{
		SHA256: hash,
		Size:   13,
	}, nil)

	reader, digest, err := s.service.GetCharmArchiveBySHA256Prefix(c.Context(), "prefix")
	c.Assert(err, tc.ErrorIsNil)

	content, err := io.ReadAll(reader)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(content), tc.Equals, "archive-content")
	c.Check(digest, tc.DeepEquals, objectstore.Digest{
		SHA256: hash,
		Size:   13,
	})
}

func (s *charmServiceSuite) TestGetCharmArchiveCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmArchiveMetadata(gomock.Any(), id).Return("", "", applicationerrors.CharmNotFound)

	_, _, err := s.service.GetCharmArchive(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestSetCharmAvailable(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().SetCharmAvailable(gomock.Any(), id).Return(nil)

	err := s.service.SetCharmAvailable(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *charmServiceSuite) TestSetCharmAvailableCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().SetCharmAvailable(gomock.Any(), id).Return(applicationerrors.CharmNotFound)

	err := s.service.SetCharmAvailable(c.Context(), locator)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestAddCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)

	var downloadInfo *charm.DownloadInfo

	s.state.EXPECT().AddCharm(gomock.Any(), charm.Charm{
		Metadata: charm.Metadata{
			Name:  "foo",
			RunAs: "default",
		},
		Manifest:      s.minimalManifest(),
		ReferenceName: "baz",
		Source:        charm.LocalSource,
		Revision:      1,
		Architecture:  architecture.AMD64,
	}, downloadInfo, false).Return(id, charm.CharmLocator{
		Name:         "foo",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "baz",
		Revision:      1,
		Architecture:  arch.AMD64,
		DownloadInfo:  downloadInfo,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

// TestAddControllerCharm persists the controller charm before the controller
// application exists, with the reserved relation name checks exempted.
func (s *charmServiceSuite) TestAddControllerCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	// The controller charm declares the reserved juju-dashboard interface.
	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "controller",
		Provides: map[string]internalcharm.Relation{
			"dashboard": {
				Name:      "dashboard",
				Role:      internalcharm.RoleProvider,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju-dashboard",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)

	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), nil, false).
		Return(id, charm.CharmLocator{
			Name:         "controller",
			Revision:     1,
			Source:       charm.LocalSource,
			Architecture: architecture.AMD64,
		}, nil)

	got, warnings, err := s.service.AddControllerCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "controller",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

// TestAddCharmRejectsControllerCharmReservedRelationNames proves the facade
// path keeps the reserved relation name checks in full: only
// AddControllerCharm is exempt. The rejection happens while encoding the
// metadata, so the charm's manifest, actions, and config are never read.
func (s *charmServiceSuite) TestAddCharmRejectsControllerCharmReservedRelationNames(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "controller",
		Provides: map[string]internalcharm.Relation{
			"dashboard": {
				Name:      "dashboard",
				Role:      internalcharm.RoleProvider,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju-dashboard",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "controller",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
	c.Assert(err, tc.ErrorMatches, `.*provides relation "dashboard" has reserved interface name "juju-dashboard".*`)
}

func (s *charmServiceSuite) TestAddCharmWithScriptletsRequiresUnitlessMetadata(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:    "foo",
		Assumes: unitlessAssumes(),
	})
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}})

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm: charmWithScriptletSources{
			Charm: s.charm,
			sources: []internalcharm.ScriptletSource{{
				Path:    "hook.star",
				Content: []byte("def init(): pass"),
			}},
		},
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmMetadataNotValid)
	c.Check(err, tc.ErrorMatches, "charm has scriptlets but does not set unitless: true: charm metadata not valid")
}

func (s *charmServiceSuite) TestScriptletValidationIndependentOfAssumes(c *tc.C) {
	for _, test := range []struct {
		name      string
		unitless  bool
		assumes   *charmassumes.ExpressionTree
		scriptlet bool
		valid     bool
	}{
		{name: "ordinary charm", valid: true},
		{name: "unitless feature check only", assumes: unitlessAssumes(), valid: true},
		{name: "unitless metadata without assume", unitless: true, scriptlet: true, valid: true},
		{name: "unitless metadata with unitless assume", unitless: true, assumes: unitlessAssumes(), scriptlet: true, valid: true},
		{name: "scriptlets without unitless", scriptlet: true},
		{name: "unitless feature check does not enable scriptlets", assumes: unitlessAssumes(), scriptlet: true},
		{name: "unitless without scriptlets", unitless: true},
	} {
		c.Logf("%s", test.name)
		meta := &internalcharm.Meta{Unitless: test.unitless, Assumes: test.assumes}
		ch := charmWithScriptletSources{
			Charm: internalcharm.NewCharmBase(meta, nil, nil, nil),
		}
		if test.scriptlet {
			ch.sources = []internalcharm.ScriptletSource{{Path: "hook.star", Content: []byte("def init(): pass")}}
		}
		sources, err := validateScriptletSources(ch, meta)
		if test.valid {
			c.Assert(err, tc.ErrorIsNil)
			c.Check(sources, tc.DeepEquals, ch.sources)
		} else {
			c.Check(err, tc.ErrorIs, applicationerrors.CharmMetadataNotValid)
		}
	}
}

func (s *charmServiceSuite) TestAddCharmRejectsHooksOrDispatchAndScriptlets(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "foo",
		Unitless: true,
		Assumes:  unitlessAssumes(),
	})
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}})

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm: charmWithScriptletSources{
			Charm:              s.charm,
			hasHooksOrDispatch: true,
			sources: []internalcharm.ScriptletSource{{
				Path:    "hook.star",
				Content: []byte("def init(): pass"),
			}},
		},
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmMetadataNotValid)
	c.Check(err, tc.ErrorMatches, "charm has scriptlets alongside hooks or a dispatch file: charm metadata not valid")
}

func (s *charmServiceSuite) TestAddCharmUnitlessMetadataRequiresScriptlets(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:     "foo",
		Unitless: true,
	})
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}})

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmMetadataNotValid)
	c.Check(err, tc.ErrorMatches, "charm sets unitless: true but has no scriptlets: charm metadata not valid")
}

func (s *charmServiceSuite) TestAddCharmUnitlessWithScriptlets(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)
	meta := &internalcharm.Meta{
		Name:     "foo",
		Unitless: true,
		Assumes:  unitlessAssumes(),
	}
	s.charm.EXPECT().Meta().Return(meta).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)
	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), nil, false).
		DoAndReturn(func(_ context.Context, ch charm.Charm, _ *charm.DownloadInfo, _ bool) (corecharm.ID, charm.CharmLocator, error) {
			c.Check(ch.Metadata.Unitless, tc.IsTrue)
			c.Check(ch.Scriptlet, tc.DeepEquals, []charm.ScriptletSource{{
				Path:    "hook.star",
				Content: []byte("def init(): pass"),
			}})
			return id, charm.CharmLocator{}, nil
		})

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm: charmWithScriptletSources{
			Charm: s.charm,
			sources: []internalcharm.ScriptletSource{{
				Path:    "hook.star",
				Content: []byte("def init(): pass"),
			}},
		},
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.Equals, id)
}

func (s *charmServiceSuite) TestAddCharmCharmhubWithNoDownloadInfo(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
	}).MinTimes(1)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)

	var downloadInfo *charm.DownloadInfo

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.CharmHub,
		ReferenceName: "baz",
		Revision:      1,
		Architecture:  arch.AMD64,
		DownloadInfo:  downloadInfo,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmDownloadInfoNotFound)
}

func (s *charmServiceSuite) TestAddCharmCharmhub(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Stable},
		Architectures: []string{"amd64"},
	}}}).MinTimes(1)

	downloadInfo := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "http://example.com/foo",
		DownloadSize:       42,
	}

	s.state.EXPECT().AddCharm(gomock.Any(), charm.Charm{
		Metadata: charm.Metadata{
			Name:  "foo",
			RunAs: "default",
		},
		Manifest:      s.minimalManifest(),
		ReferenceName: "baz",
		Source:        charm.CharmHubSource,
		Revision:      1,
		Architecture:  architecture.AMD64,
	}, downloadInfo, false).Return(id, charm.CharmLocator{
		Name:         "foo",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.CharmHub,
		ReferenceName: "baz",
		Revision:      1,
		Architecture:  arch.AMD64,
		DownloadInfo:  downloadInfo,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

func (s *charmServiceSuite) TestAddCharmNoName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{})

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:        s.charm,
		Source:       corecharm.Local,
		Revision:     1,
		Architecture: arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

func (s *charmServiceSuite) TestAddCharmInvalidSource(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
	})
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        "charmstore",
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmSourceNotValid)
}

func (s *charmServiceSuite) TestAddCharmRelationNameConflict(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Provides: map[string]internalcharm.Relation{
			"foo": {
				Name:  "foo",
				Role:  internalcharm.RoleProvider,
				Scope: internalcharm.ScopeGlobal,
			},
		},
		Requires: map[string]internalcharm.Relation{
			"foo": {
				Name:  "foo",
				Role:  internalcharm.RoleRequirer,
				Scope: internalcharm.ScopeGlobal,
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationNameConflict)
}

func (s *charmServiceSuite) TestAddCharmRelationUnknownRole(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Provides: map[string]internalcharm.Relation{
			"foo": {
				Name:  "foo",
				Role:  internalcharm.RelationRole("unknown"),
				Scope: internalcharm.ScopeGlobal,
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationRoleNotValid)
}

func (s *charmServiceSuite) TestAddCharmRelationRoleMismatch(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Provides: map[string]internalcharm.Relation{
			"foo": {
				Name:  "foo",
				Role:  internalcharm.RolePeer,
				Scope: internalcharm.ScopeGlobal,
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationRoleNotValid)
}

func (s *charmServiceSuite) TestAddCharmRelationToReservedNameJuju(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Provides: map[string]internalcharm.Relation{
			"foo": {
				Name:      "foo",
				Role:      internalcharm.RoleProvider,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestAddCharmRelationToReservedNameJujuBlah(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Peers: map[string]internalcharm.Relation{
			"foo": {
				Name:      "foo",
				Role:      internalcharm.RolePeer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju-blah",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestAddCharmRelationNameToReservedNameJuju(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Provides: map[string]internalcharm.Relation{
			"juju": {
				Name:      "juju",
				Role:      internalcharm.RoleProvider,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "foo",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestAddCharmRelationNameToReservedNameJujuBlah(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Peers: map[string]internalcharm.Relation{
			"juju-blah": {
				Name:      "juju-blah",
				Role:      internalcharm.RolePeer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "foo",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestAddCharmRequireRelationToReservedNameSucceeds(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Requires: map[string]internalcharm.Relation{
			"blah": {
				Name:      "blah",
				Role:      internalcharm.RoleRequirer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju-blah",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), nil, false).Return(id, charm.CharmLocator{
		Name:         "foo",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

func (s *charmServiceSuite) TestAddCharmRequireRelationNameToReservedName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Requires: map[string]internalcharm.Relation{
			"juju-blah": {
				Name:      "juju-blah",
				Role:      internalcharm.RoleRequirer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "foo",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestAddCharmRelationToReservedNameWithSpecialCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "juju-foo",
		Peers: map[string]internalcharm.Relation{
			"juju-blah": {
				Name:      "juju-blah",
				Role:      internalcharm.RolePeer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "juju-blah",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), nil, false).Return(id, charm.CharmLocator{
		Name:         "foo",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

func (s *charmServiceSuite) TestAddCharmRelationToReservedNameOnRequiresValid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	s.charm.EXPECT().Actions().Return(&internalcharm.Actions{})
	s.charm.EXPECT().Config().Return(&internalcharm.ConfigSpec{})

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name:        "foo",
		Subordinate: true,
		Requires: map[string]internalcharm.Relation{
			"juju-foo": {
				Name:      "juju-foo",
				Role:      internalcharm.RoleRequirer,
				Scope:     internalcharm.ScopeContainer,
				Interface: "juju-blah",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), nil, false).Return(id, charm.CharmLocator{
		Name:         "foo",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	got, warnings, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(warnings, tc.HasLen, 0)
	c.Check(got, tc.DeepEquals, id)
}

func (s *charmServiceSuite) TestAddCharmRelationToReservedNameOnRequiresInvalid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.charm.EXPECT().Meta().Return(&internalcharm.Meta{
		Name: "foo",
		Requires: map[string]internalcharm.Relation{
			"juju-foo": {
				Name:      "juju-foo",
				Role:      internalcharm.RoleRequirer,
				Scope:     internalcharm.ScopeGlobal,
				Interface: "blah",
			},
		},
	}).Times(2)
	s.charm.EXPECT().Manifest().Return(&internalcharm.Manifest{Bases: []internalcharm.Base{{
		Name:          "ubuntu",
		Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
		Architectures: []string{"arm64"},
	}}}).MinTimes(1)

	_, _, err := s.service.AddCharm(c.Context(), charm.AddCharmArgs{
		Charm:         s.charm,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      1,
		Architecture:  arch.AMD64,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmRelationReservedNameMisuse)
}

func (s *charmServiceSuite) TestListCharmLocatorsWithName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	expected := []charm.CharmLocator{{
		Name:         "foo",
		Source:       charm.LocalSource,
		Revision:     1,
		Architecture: architecture.AMD64,
	}}
	s.state.EXPECT().ListCharmLocatorsByNames(gomock.Any(), []string{"foo"}).Return(expected, nil)

	results, err := s.service.ListCharmLocators(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 1)
	c.Check(results, tc.DeepEquals, expected)
}

func (s *charmServiceSuite) TestListCharmLocatorsWithoutName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// If no names are passed in, we call a different state method.
	// This simplifies the API for the caller, but makes the state methods
	// very easy to implement.

	expected := []charm.CharmLocator{{
		Name:         "foo",
		Source:       charm.LocalSource,
		Revision:     1,
		Architecture: architecture.AMD64,
	}}
	s.state.EXPECT().ListCharmLocators(gomock.Any()).Return(expected, nil)

	results, err := s.service.ListCharmLocators(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(results, tc.HasLen, 1)
	c.Check(results, tc.DeepEquals, expected)
}

func (s *charmServiceSuite) TestGetCharmDownloadInfo(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	expected := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "http://example.com/foo",
		DownloadSize:       42,
	}

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetCharmDownloadInfo(gomock.Any(), id).Return(expected, nil)

	result, err := s.service.GetCharmDownloadInfo(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, expected)
}

func (s *charmServiceSuite) TestGetAvailableCharmArchiveSHA256(c *tc.C) {
	defer s.setupMocks(c).Finish()

	id := charmtesting.GenCharmID(c)

	locator := charm.CharmLocator{
		Name:     "foo",
		Revision: 42,
		Source:   charm.CharmHubSource,
	}
	s.state.EXPECT().GetCharmID(gomock.Any(), locator.Name, locator.Revision, locator.Source).Return(id, nil)
	s.state.EXPECT().GetAvailableCharmArchiveSHA256(gomock.Any(), id).Return("hash", nil)

	result, err := s.service.GetAvailableCharmArchiveSHA256(c.Context(), locator)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, "hash")
}

func (s *charmServiceSuite) TestResolveUploadCharmInvalid(c *tc.C) {
	defer s.setupMocks(c).Finish()

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(false, nil)
	_, err := s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source: "",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmSourceNotValid)
}

func (s *charmServiceSuite) TestResolveUploadCharmCharmhubNotDuringNotImport(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// Charmhub charms are not allowed to be uploaded whilst the model is
	// not importing.
	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(false, nil)

	_, err := s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source: corecharm.CharmHub,
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.NonLocalCharmImporting)
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmNotImporting(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// AddCharm is tested in tests elsewhere, so we can just return a valid
	// charm ID here.

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	file, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)
	stat, err := file.Stat()
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	downloadInfo := &charm.DownloadInfo{
		Provenance: charm.ProvenanceUpload,
	}

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(false, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").
		DoAndReturn(func(ctx context.Context, r io.Reader, s string) (store.StoreFromReaderResult, store.Digest, error) {
			_, err := file.Seek(0, io.SeekStart)
			c.Assert(err, tc.ErrorIsNil)

			return store.StoreFromReaderResult{
				Charm:           file,
				ObjectStoreUUID: objectStoreUUID,
				UniqueName:      "unique-name",
			}, store.Digest{
				SHA256: "sha-256",
				SHA384: "sha-384",
				Size:   stat.Size(),
			}, nil
		})
	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), downloadInfo, true).DoAndReturn(func(_ context.Context, ch charm.Charm, _ *charm.DownloadInfo, _ bool) (corecharm.ID, charm.CharmLocator, error) {
		c.Check(ch.Metadata.Name, tc.Equals, "dummy")
		return charmID, charm.CharmLocator{
			Name:         "test",
			Revision:     1,
			Source:       charm.LocalSource,
			Architecture: architecture.AMD64,
		}, nil
	})

	locator, err := s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       file,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     -1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "test",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	})
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmNotImportingFailedRead(c *tc.C) {
	defer s.setupMocks(c).Finish()

	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(false, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").Return(store.StoreFromReaderResult{
		ObjectStoreUUID: objectStoreUUID,
		UniqueName:      "unique-name",
	}, store.Digest{
		SHA256: "sha-256",
		SHA384: "sha-384",
		Size:   42,
	}, errors.Errorf("failed to read %w", coreerrors.NotValid))

	_, err := s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       strings.NewReader("foo"),
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmNotImportingFailedAddCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	file, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)
	stat, err := file.Stat()
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	downloadInfo := &charm.DownloadInfo{
		Provenance: charm.ProvenanceUpload,
	}

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(false, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").
		DoAndReturn(func(ctx context.Context, r io.Reader, s string) (store.StoreFromReaderResult, store.Digest, error) {
			_, err := file.Seek(0, io.SeekStart)
			c.Assert(err, tc.ErrorIsNil)

			return store.StoreFromReaderResult{
				Charm:           file,
				ObjectStoreUUID: objectStoreUUID,
				UniqueName:      "unique-name",
			}, store.Digest{
				SHA256: "sha-256",
				SHA384: "sha-384",
				Size:   stat.Size(),
			}, nil
		})
	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), downloadInfo, true).DoAndReturn(func(_ context.Context, _ charm.Charm, _ *charm.DownloadInfo, _ bool) (corecharm.ID, charm.CharmLocator, error) {
		return charmID, charm.CharmLocator{}, errors.Errorf("failed to set charm %w", coreerrors.NotValid)
	})

	_, err = s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       file,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     -1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmImporting(c *tc.C) {
	defer s.setupMocks(c).Finish()

	// AddCharm is tested in tests elsewhere, so we can just return a valid
	// charm ID here.

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	file, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)
	stat, err := file.Stat()
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	downloadInfo := &charm.DownloadInfo{
		Provenance: charm.ProvenanceLegacyMigration,
	}

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(true, nil)

	s.state.EXPECT().GetCharmID(gomock.Any(), "test", 1, charm.LocalSource).Return(charmID, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").
		DoAndReturn(func(ctx context.Context, r io.Reader, s string) (store.StoreFromReaderResult, store.Digest, error) {
			_, err := file.Seek(0, io.SeekStart)
			c.Assert(err, tc.ErrorIsNil)

			return store.StoreFromReaderResult{
				Charm:           file,
				ObjectStoreUUID: objectStoreUUID,
				UniqueName:      "unique-name",
			}, store.Digest{
				SHA256: "sha-256",
				SHA384: "sha-384",
				Size:   stat.Size(),
			}, nil
		})
	s.state.EXPECT().ResolveMigratingUploadedCharm(gomock.Any(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
		Hash:            "sha-256",
		ArchivePath:     "unique-name",
		DownloadInfo:    downloadInfo,
	}).Return(charm.CharmLocator{
		Name:         "test",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, nil)

	locator, err := s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       file,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(locator, tc.DeepEquals, charm.CharmLocator{
		Name:         "test",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	})
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmImportingCharmNotFound(c *tc.C) {
	defer s.setupMocks(c).Finish()

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	reader, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(true, nil)
	s.state.EXPECT().GetCharmID(gomock.Any(), "test", 1, charm.LocalSource).Return(charmID, applicationerrors.CharmNotFound)

	_, err = s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       reader,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNotFound)
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmImportingFailedStore(c *tc.C) {
	defer s.setupMocks(c).Finish()

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	reader, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)
	stat, err := reader.Stat()
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(true, nil)
	s.state.EXPECT().GetCharmID(gomock.Any(), "test", 1, charm.LocalSource).Return(charmID, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").Return(store.StoreFromReaderResult{
		ObjectStoreUUID: objectStoreUUID,
		UniqueName:      "unique-name",
	}, store.Digest{
		SHA256: "sha-256",
		SHA384: "sha-384",
		Size:   stat.Size(),
	}, errors.Errorf("failed to store %w", coreerrors.NotValid))

	_, err = s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       reader,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *charmServiceSuite) TestResolveUploadCharmLocalCharmImportingFailedResolve(c *tc.C) {
	defer s.setupMocks(c).Finish()

	dst := c.MkDir()
	path := testcharms.Repo.CharmArchivePath(dst, "dummy")
	file, err := os.Open(path)
	c.Assert(err, tc.ErrorIsNil)
	stat, err := file.Stat()
	c.Assert(err, tc.ErrorIsNil)

	charmID := charmtesting.GenCharmID(c)
	objectStoreUUID := objectstoretesting.GenObjectStoreUUID(c)

	downloadInfo := &charm.DownloadInfo{
		Provenance: charm.ProvenanceLegacyMigration,
	}

	s.state.EXPECT().IsImportingModel(gomock.Any()).Return(true, nil)
	s.state.EXPECT().GetCharmID(gomock.Any(), "test", 1, charm.LocalSource).Return(charmID, nil)
	s.charmStore.EXPECT().StoreFromReader(gomock.Any(), gomock.Not(gomock.Nil()), "abc").
		DoAndReturn(func(ctx context.Context, r io.Reader, s string) (store.StoreFromReaderResult, store.Digest, error) {
			_, err := file.Seek(0, io.SeekStart)
			c.Assert(err, tc.ErrorIsNil)

			return store.StoreFromReaderResult{
				Charm:           file,
				ObjectStoreUUID: objectStoreUUID,
				UniqueName:      "unique-name",
			}, store.Digest{
				SHA256: "sha-256",
				SHA384: "sha-384",
				Size:   stat.Size(),
			}, nil
		})
	s.state.EXPECT().ResolveMigratingUploadedCharm(gomock.Any(), charmID, charm.ResolvedMigratingUploadedCharm{
		ObjectStoreUUID: objectStoreUUID,
		Hash:            "sha-256",
		ArchivePath:     "unique-name",
		DownloadInfo:    downloadInfo,
	}).Return(charm.CharmLocator{
		Name:         "test",
		Revision:     1,
		Source:       charm.LocalSource,
		Architecture: architecture.AMD64,
	}, errors.Errorf("failed to resolve %w", coreerrors.NotValid))

	_, err = s.service.ResolveUploadCharm(c.Context(), charm.ResolveUploadCharm{
		Source:       corecharm.Local,
		Reader:       file,
		SHA256Prefix: "abc",
		Architecture: arch.AMD64,
		Revision:     1,
		Name:         "test",
	})
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
}

func (s *charmServiceSuite) TestReserveCharmRevision(c *tc.C) {
	defer s.setupMocks(c).Finish()

	metadata := &internalcharm.Meta{
		Name: "foo",
	}
	manifest := &internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name:          "ubuntu",
			Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
			Architectures: []string{"arm64"},
		}},
	}
	config := &internalcharm.ConfigSpec{}
	actions := &internalcharm.Actions{}

	downloadInfo := &charm.DownloadInfo{
		Provenance:         charm.ProvenanceDownload,
		CharmhubIdentifier: "foo",
		DownloadURL:        "http://example.com/foo",
		DownloadSize:       42,
	}

	charmBase := internalcharm.NewCharmBase(metadata, manifest, config, actions)
	ch, _, err := encodeCharm(charmBase, CharmKindWorkload)
	c.Assert(err, tc.ErrorIsNil)

	ch.Source = charm.CharmHubSource
	ch.ReferenceName = "foo"
	ch.Revision = 1
	ch.Hash = "hash"
	ch.Architecture = architecture.AMD64

	s.state.EXPECT().AddCharm(gomock.Any(), ch, downloadInfo, false).Return(corecharm.ID("id"), charm.CharmLocator{}, nil)

	_, _, err = s.service.ReserveCharmRevision(c.Context(), charm.ReserveCharmRevisionArgs{
		Charm:         charmBase,
		Source:        corecharm.CharmHub,
		ReferenceName: "foo",
		Revision:      1,
		Hash:          "hash",
		Architecture:  arch.AMD64,
		DownloadInfo:  downloadInfo,
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *charmServiceSuite) TestReserveCharmRevisionAlreadyExists(c *tc.C) {
	defer s.setupMocks(c).Finish()
	metadata := &internalcharm.Meta{
		Name: "foo",
	}
	manifest := &internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name:          "ubuntu",
			Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
			Architectures: []string{"arm64"},
		}},
	}
	config := &internalcharm.ConfigSpec{}
	actions := &internalcharm.Actions{}

	charmBase := internalcharm.NewCharmBase(metadata, manifest, config, actions)

	// We don't check the expected, we only care about the result
	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("id", charm.CharmLocator{},
		applicationerrors.CharmAlreadyExists)
	s.state.EXPECT().GetCharmID(gomock.Any(), charmBase.Meta().Name, 42, charm.LocalSource).Return("id", nil)

	id, _, err := s.service.ReserveCharmRevision(c.Context(), charm.ReserveCharmRevisionArgs{
		// We only define required fields to pass code before AddCharm call
		Charm:         charmBase,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      42,
	})
	c.Assert(id, tc.Equals, corecharm.ID("id"))
	c.Assert(err, tc.ErrorIsNil)
}

func (s *charmServiceSuite) TestReserveCharmRevisionAlreadyExistsGetCharmIdError(c *tc.C) {
	defer s.setupMocks(c).Finish()
	metadata := &internalcharm.Meta{
		Name: "foo",
	}
	manifest := &internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name:          "ubuntu",
			Channel:       internalcharm.Channel{Risk: internalcharm.Beta},
			Architectures: []string{"arm64"},
		}},
	}
	config := &internalcharm.ConfigSpec{}
	actions := &internalcharm.Actions{}

	charmBase := internalcharm.NewCharmBase(metadata, manifest, config, actions)
	expectedError := errors.New("boom")

	// We don't check the expected, we only care about the result
	s.state.EXPECT().AddCharm(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return("id", charm.CharmLocator{},
		applicationerrors.CharmAlreadyExists)
	s.state.EXPECT().GetCharmID(gomock.Any(), charmBase.Meta().Name, 42, charm.LocalSource).Return("", expectedError)

	_, _, err := s.service.ReserveCharmRevision(c.Context(), charm.ReserveCharmRevisionArgs{
		// We only define required fields to pass code before AddCharm call
		Charm:         charmBase,
		Source:        corecharm.Local,
		ReferenceName: "foo",
		Revision:      42,
	})
	c.Assert(err, tc.ErrorIs, expectedError)
}

func (s *charmServiceSuite) TestGetLatestPendingCharmhubCharm(c *tc.C) {
	defer s.setupMocks(c).Finish()

	expectedLocator := charm.CharmLocator{
		Name:         "foo",
		Revision:     42,
		Source:       charm.CharmHubSource,
		Architecture: architecture.AMD64,
	}
	s.state.EXPECT().GetLatestPendingCharmhubCharm(gomock.Any(), "foo", architecture.AMD64).Return(expectedLocator, nil)

	result, err := s.service.GetLatestPendingCharmhubCharm(c.Context(), "foo", architecture.AMD64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(result, tc.DeepEquals, expectedLocator)
}

func (s *charmServiceSuite) TestGetLatestPendingCharmhubCharmInvalidName(c *tc.C) {
	defer s.setupMocks(c).Finish()

	_, err := s.service.GetLatestPendingCharmhubCharm(c.Context(), "!!!foo", architecture.AMD64)
	c.Assert(err, tc.ErrorIs, applicationerrors.CharmNameNotValid)
}

type watchableServiceSuite struct {
	baseSuite

	watcherFactory *MockWatcherFactory

	service *WatchableService
}

func TestWatchableServiceSuite(t *testing.T) {
	tc.Run(t, &watchableServiceSuite{})
}

func (s *watchableServiceSuite) TestWatchCharms(c *tc.C) {
	defer s.setupMocks(c).Finish()

	ch := make(chan []string)
	stringsWatcher := watchertest.NewMockStringsWatcher(ch)
	defer workertest.DirtyKill(c, stringsWatcher)

	s.state.EXPECT().NamespaceForWatchCharm().Return("charm")
	s.watcherFactory.EXPECT().NewUUIDsWatcher(c.Context(), "charm", "charms watcher", changestream.All).Return(stringsWatcher, nil)

	watcher, err := s.service.WatchCharms(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(watcher, tc.Equals, stringsWatcher)
}

func (s *watchableServiceSuite) setupMocks(c *tc.C) *gomock.Controller {
	ctrl := s.baseSuite.setupMocks(c)

	s.watcherFactory = NewMockWatcherFactory(ctrl)

	s.service = &WatchableService{
		ProviderService: s.baseSuite.service,
		watcherFactory:  s.watcherFactory,
	}

	return ctrl
}

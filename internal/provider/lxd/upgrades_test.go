// Copyright 2017 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package lxd

import (
	stdcontext "context"
	"fmt"
	"os"
	"sync"

	"github.com/canonical/lxd/shared/api"
	lxdapi "github.com/canonical/lxd/shared/api"
	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/names/v5"
	"github.com/juju/testing"
	jc "github.com/juju/testing/checkers"
	"github.com/juju/utils/v3"
	"go.uber.org/mock/gomock"
	gc "gopkg.in/check.v1"

	"github.com/juju/juju/cloud"
	"github.com/juju/juju/container/lxd"
	"github.com/juju/juju/core/instance"
	environscloudspec "github.com/juju/juju/environs/cloudspec"
	"github.com/juju/juju/environs/context"
	"github.com/juju/juju/environs/context/mocks"
)

type upgradesSuite struct {
	testing.IsolationSuite
	server *MockServer
	ctx    context.ProviderCallContext
}

var _ = gc.Suite(&upgradesSuite{})

func (s *upgradesSuite) TestReadLegacyCloudCredentials(c *gc.C) {
	var paths []string
	readFile := func(path string) ([]byte, error) {
		paths = append(paths, path)
		return []byte("content: " + path), nil
	}
	cred, err := ReadLegacyCloudCredentials(readFile)
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(cred, jc.DeepEquals, cloud.NewCredential(cloud.CertificateAuthType, map[string]string{
		"client-cert": "content: /etc/juju/lxd-client.crt",
		"client-key":  "content: /etc/juju/lxd-client.key",
		"server-cert": "content: /etc/juju/lxd-server.crt",
	}))
	c.Assert(paths, jc.DeepEquals, []string{
		"/etc/juju/lxd-client.crt",
		"/etc/juju/lxd-client.key",
		"/etc/juju/lxd-server.crt",
	})
}

func (s *upgradesSuite) TestReadLegacyCloudCredentialsFileNotExist(c *gc.C) {
	readFile := func(path string) ([]byte, error) {
		return nil, os.ErrNotExist
	}
	_, err := ReadLegacyCloudCredentials(readFile)
	c.Assert(err, jc.Satisfies, errors.IsNotFound)
}

func (s *upgradesSuite) setupMocks(c *gc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)
	s.server = NewMockServer(ctrl)
	s.ctx = mocks.NewMockProviderCallContext(ctrl)
	return ctrl
}

func (s *upgradesSuite) newEnviron(c *gc.C) *environ {
	modelUUID := utils.MustNewUUID().String()
	namespace, err := instance.NewNamespace(modelUUID)
	c.Assert(err, gc.IsNil)

	return &environ{
		name:           "model",
		namespace:      namespace,
		uuid:           modelUUID,
		serverUnlocked: s.server,
	}
}

func (s *upgradesSuite) TestDescription(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	profileStep := createProfilesStep{env: env}

	desc := profileStep.Description()

	c.Assert(desc, gc.Equals, "Create and assign LXD profiles to instances.")
}

func (s *upgradesSuite) TestRunCreateModelAndCharmProfilesPreserveExisting(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	modelShortID := names.NewModelTag(env.uuid).ShortId()
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)
	oldModelProfile := &api.Profile{
		Name:        oldModelProfileName,
		Description: "custom model profile",
		Config: map[string]string{
			"boot.autostart":   "true",
			"security.nesting": "true",
			"user.custom":      "value",
		},
		Devices: map[string]map[string]string{
			"eth1": {"type": "nic", "nictype": "bridged", "parent": "oambr0"},
		},
	}
	oldMyCharmProfileName := fmt.Sprintf("juju-%s-mycharm-1", env.name)
	oldMyCharmProfile := &api.Profile{
		Name:        oldMyCharmProfileName,
		Description: "awesome profile",
		Config:      map[string]string{"name": "juju", "year": "2025"},
		Devices:     map[string]map[string]string{"eth0": {"type": "nic"}},
		UsedBy:      []string{"juju-1"},
	}
	newMyCharmProfileName := fmt.Sprintf("juju-%s-%s-mycharm-1", env.name, modelShortID)
	newModelProfileName := fmt.Sprintf("juju-%s-%s", env.name, modelShortID)

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(oldModelProfile, "", nil),
		s.server.EXPECT().HasProfile(newModelProfileName).Return(false, nil),
		s.server.EXPECT().CreateProfileWithConfig(newModelProfileName, map[string]string{
			"boot.autostart":   "true",
			"security.nesting": "true",
		}).Return(nil),
		s.server.EXPECT().GetProfile(newModelProfileName).Return(&api.Profile{
			Name: newModelProfileName,
			Config: map[string]string{
				"boot.autostart":   "true",
				"security.nesting": "true",
			},
		}, "etag-1", nil),
		// Update the new model profile with the old profile's customizations.
		s.server.EXPECT().UpdateProfile(newModelProfileName, lxdapi.ProfilePut{
			Config:      oldModelProfile.Config,
			Description: oldModelProfile.Description,
			Devices:     oldModelProfile.Devices,
		}, "etag-1").Return(stubOperation{}, nil),
		s.server.EXPECT().AliveContainers(env.namespace.Prefix()).Return([]lxd.Container{
			{
				api.Instance{
					Name: "juju-1",
				}},
			{
				api.Instance{
					Name: "juju-2",
				}},
		}, nil),
		// Get profiles for instance "juju-1"
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{
			"default",
			// model profile -- this one is skipped.
			oldModelProfileName,
			// charm profile -- this one is what we want because
			// we want to re-create the charm profile.
			oldMyCharmProfileName,
		}, nil),
		s.server.EXPECT().GetProfile(oldMyCharmProfileName).Return(oldMyCharmProfile, "", nil),

		// Try to create the new charm profile
		s.server.EXPECT().HasProfile(newMyCharmProfileName).Return(false, nil),
		s.server.EXPECT().CreateProfile(lxdapi.ProfilesPost{
			ProfilePut: lxdapi.ProfilePut{
				Config:      oldMyCharmProfile.Config,
				Description: oldMyCharmProfile.Description,
				Devices:     oldMyCharmProfile.Devices,
			},
			Name: newMyCharmProfileName,
		}).Return(nil),

		// Get profiles for instance "juju-2".
		// This instance doesn't have a charms profile, so we don't create new ones for it.
		s.server.EXPECT().GetContainerProfiles("juju-2").Return([]string{"default", fmt.Sprintf("juju-%s", env.name)}, nil),

		// Attach the new profiles for instance "juju-1"
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{"default", oldModelProfileName, oldMyCharmProfileName}, nil),
		s.server.EXPECT().UpdateContainerProfiles("juju-1", []string{"default", newModelProfileName, newMyCharmProfileName}).Return(nil),

		// Attach the new profiles for instance "juju-2"
		s.server.EXPECT().GetContainerProfiles("juju-2").Return([]string{"default", oldModelProfileName}, nil),
		s.server.EXPECT().UpdateContainerProfiles("juju-2", []string{"default", newModelProfileName}).Return(nil),

		// Delete the old profiles for instance "juju-1"
		s.server.EXPECT().DeleteProfile(oldModelProfileName).Return(nil),
		// Doesn't crash the worker
		s.server.EXPECT().DeleteProfile(oldMyCharmProfileName).Return(fmt.Errorf("used by an instance")),
	)

	profileStep := createProfilesStep{env: env}

	err := profileStep.Run(s.ctx)

	c.Assert(err, gc.IsNil)
}

func (s *upgradesSuite) TestRunCreateCharmProfilesPreserveExisting(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	modelShortID := names.NewModelTag(env.uuid).ShortId()
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)
	oldModelProfile := &api.Profile{
		Name:        oldModelProfileName,
		Description: "custom model profile",
		Config: map[string]string{
			"boot.autostart":   "true",
			"security.nesting": "true",
			"user.custom":      "value",
		},
		Devices: map[string]map[string]string{
			"eth1": {"type": "nic", "nictype": "bridged", "parent": "oambr0"},
		},
	}
	oldMyCharmProfileName := fmt.Sprintf("juju-%s-mycharm-1", env.name)
	oldMyCharmProfile := &api.Profile{
		Name:        oldMyCharmProfileName,
		Description: "awesome profile",
		Config:      map[string]string{"name": "juju", "year": "2025"},
		Devices:     map[string]map[string]string{"eth0": {"type": "nic"}},
		UsedBy:      []string{"juju-1"},
	}
	newMyCharmProfileName := fmt.Sprintf("juju-%s-%s-mycharm-1", env.name, modelShortID)
	newModelProfileName := fmt.Sprintf("juju-%s-%s", env.name, modelShortID)

	gomock.InOrder(
		// New model profile already exists. Update it with the old model profile's settings.
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(oldModelProfile, "", nil),
		s.server.EXPECT().HasProfile(newModelProfileName).Return(true, nil),
		s.server.EXPECT().GetProfile(newModelProfileName).Return(&api.Profile{Name: newModelProfileName}, "etag-1", nil),
		s.server.EXPECT().UpdateProfile(newModelProfileName, lxdapi.ProfilePut{
			Config:      oldModelProfile.Config,
			Description: oldModelProfile.Description,
			Devices:     oldModelProfile.Devices,
		}, "etag-1").Return(stubOperation{}, nil),

		s.server.EXPECT().AliveContainers(env.namespace.Prefix()).Return([]lxd.Container{
			{
				api.Instance{
					Name: "juju-1",
				}},
			{
				api.Instance{
					Name: "juju-2",
				}},
		}, nil),

		// Get profiles for instance "juju-1"
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{
			"default",
			// model profile -- this one is skipped.
			oldModelProfileName,
			// charm profile -- this one is what we want because
			// we want to re-create the charm profile.
			oldMyCharmProfileName,
			// new model profile -- must've been created and attached on a previous worker run.
			newModelProfileName,
		}, nil),
		s.server.EXPECT().GetProfile(oldMyCharmProfileName).Return(oldMyCharmProfile, "", nil),

		// Try to create the new charm profile
		s.server.EXPECT().HasProfile(newMyCharmProfileName).Return(false, nil),
		s.server.EXPECT().CreateProfile(lxdapi.ProfilesPost{
			ProfilePut: lxdapi.ProfilePut{
				Config:      oldMyCharmProfile.Config,
				Description: oldMyCharmProfile.Description,
				Devices:     oldMyCharmProfile.Devices,
			},
			Name: newMyCharmProfileName,
		}).Return(nil),

		// Get profiles for instance "juju-2".
		// This instance doesn't have a charms profile, so we don't create new ones for it.
		s.server.EXPECT().GetContainerProfiles("juju-2").Return([]string{"default", fmt.Sprintf("juju-%s", env.name)}, nil),

		// Attach the new profiles for instance "juju-1"
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{"default", oldModelProfileName, oldMyCharmProfileName}, nil),
		// Despite the new model profile already attached, we re-attach it here. The LXD API treats this as a safe operation.
		s.server.EXPECT().UpdateContainerProfiles("juju-1", []string{"default", newModelProfileName, newMyCharmProfileName}).Return(nil),

		// Attach the new profiles for instance "juju-2"
		s.server.EXPECT().GetContainerProfiles("juju-2").Return([]string{"default", oldModelProfileName}, nil),
		s.server.EXPECT().UpdateContainerProfiles("juju-2", []string{"default", newModelProfileName}).Return(nil),

		// Delete the old profiles for instance "juju-1"
		s.server.EXPECT().DeleteProfile(oldModelProfileName).Return(nil),
		// Doesn't crash the worker
		s.server.EXPECT().DeleteProfile(oldMyCharmProfileName).Return(fmt.Errorf("used by an instance")),
	)

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)
	c.Assert(err, gc.IsNil)
}

func (s *upgradesSuite) TestRunOldModelProfileNotFound(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(nil, "", errors.New(profileNotFound)),
		s.server.EXPECT().HasProfile(env.profileName()).Return(false, nil),
		s.server.EXPECT().CreateProfileWithConfig(env.profileName(), map[string]string{
			"boot.autostart":   "true",
			"security.nesting": "true",
		}).Return(nil),
		s.server.EXPECT().AliveContainers(env.namespace.Prefix()).Return(nil, nil),
	)

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)
	c.Assert(err, gc.IsNil)
}

func (s *upgradesSuite) TestRunErrorHasProfile(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(nil, "", errors.New(profileNotFound)),
		s.server.EXPECT().HasProfile(env.profileName()).Return(false, fmt.Errorf("connection issue")),
	)

	profileStep := createProfilesStep{env: env}

	err := profileStep.Run(s.ctx)

	c.Assert(err, gc.NotNil)
	c.Assert(err, gc.ErrorMatches, fmt.Sprintf("initializing profile %q: connection issue", env.profileName()))
}

func (s *upgradesSuite) TestRunKeepsForeignProfileWithModelNamePrefix(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)
	foreignProfileName := fmt.Sprintf("juju-%sbar", env.name)
	newModelProfileName := env.profileName()
	expectedAttached := set.NewStrings("default", newModelProfileName, foreignProfileName).SortedValues()

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(nil, "", errors.New(profileNotFound)),
		s.server.EXPECT().HasProfile(newModelProfileName).Return(false, nil),
		s.server.EXPECT().CreateProfileWithConfig(newModelProfileName, map[string]string{
			"boot.autostart":   "true",
			"security.nesting": "true",
		}).Return(nil),
		s.server.EXPECT().AliveContainers(env.namespace.Prefix()).Return([]lxd.Container{
			{Instance: api.Instance{Name: "juju-1"}},
		}, nil),
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{
			"default",
			oldModelProfileName,
			foreignProfileName,
		}, nil),
		s.server.EXPECT().GetContainerProfiles("juju-1").Return([]string{
			"default",
			oldModelProfileName,
			foreignProfileName,
		}, nil),
		s.server.EXPECT().UpdateContainerProfiles("juju-1", expectedAttached).Return(nil),
		s.server.EXPECT().DeleteProfile(oldModelProfileName).Return(nil),
	)

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *upgradesSuite) TestRunMergeExistingModelProfileDefaults(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)
	newModelProfileName := env.profileName()

	oldModelProfile := &api.Profile{
		Name:        oldModelProfileName,
		Description: "",
		Config: map[string]string{
			"boot.autostart":   "false",
			"security.nesting": "true",
			"user.custom":      "value",
		},
		Devices: map[string]map[string]string{
			"eth1": {"type": "nic", "nictype": "bridged", "parent": "oambr0"},
		},
	}
	existingNewProfile := &api.Profile{
		Name:        newModelProfileName,
		Description: "juju default description",
		Config: map[string]string{
			"boot.autostart":      "true",
			"security.nesting":    "true",
			"security.newdefault": "true",
		},
		Devices: map[string]map[string]string{
			"root": {"type": "disk", "path": "/"},
		},
	}
	expectedPut := lxdapi.ProfilePut{
		Description: "juju default description",
		Config: map[string]string{
			"boot.autostart":      "false",
			"security.nesting":    "true",
			"security.newdefault": "true",
			"user.custom":         "value",
		},
		Devices: map[string]map[string]string{
			"root": {"type": "disk", "path": "/"},
			"eth1": {"type": "nic", "nictype": "bridged", "parent": "oambr0"},
		},
	}

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(oldModelProfile, "", nil),
		s.server.EXPECT().HasProfile(newModelProfileName).Return(true, nil),
		s.server.EXPECT().GetProfile(newModelProfileName).Return(existingNewProfile, "etag-1", nil),
		s.server.EXPECT().UpdateProfile(newModelProfileName, expectedPut, "etag-1").Return(stubOperation{}, nil),
		s.server.EXPECT().AliveContainers(env.namespace.Prefix()).Return(nil, nil),
		s.server.EXPECT().DeleteProfile(oldModelProfileName).Return(nil),
	)

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)
	c.Assert(err, jc.ErrorIsNil)
}

func (s *upgradesSuite) TestRunErrorGetOldProfile(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)

	s.server.EXPECT().GetProfile(oldModelProfileName).Return(nil, "", fmt.Errorf("connection issue"))

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)

	c.Assert(err, gc.NotNil)
	c.Assert(err, gc.ErrorMatches, fmt.Sprintf("getting profile %q: connection issue", oldModelProfileName))
}

func (s *upgradesSuite) TestRunErrorUpdateProfile(c *gc.C) {
	defer s.setupMocks(c).Finish()
	env := s.newEnviron(c)
	oldModelProfileName := fmt.Sprintf("juju-%s", env.name)
	newModelProfileName := env.profileName()
	oldModelProfile := &api.Profile{Name: oldModelProfileName}
	newModelProfile := &api.Profile{Name: newModelProfileName}

	gomock.InOrder(
		s.server.EXPECT().GetProfile(oldModelProfileName).Return(oldModelProfile, "", nil),
		s.server.EXPECT().HasProfile(newModelProfileName).Return(true, nil),
		s.server.EXPECT().GetProfile(newModelProfileName).Return(newModelProfile, "etag-1", nil),
		s.server.EXPECT().UpdateProfile(newModelProfileName, lxdapi.ProfilePut{}, "etag-1").Return(nil, fmt.Errorf("update failed")),
	)

	profileStep := createProfilesStep{env: env}
	err := profileStep.Run(s.ctx)

	c.Assert(err, gc.NotNil)
	c.Assert(err, gc.ErrorMatches, fmt.Sprintf("updating profile %q: update failed", newModelProfileName))
}

type raceStubServerFactory struct {
	ServerFactory
	nextID int
}

func (f *raceStubServerFactory) RemoteServer(CloudSpec) (Server, error) {
	f.nextID++
	return &raceStubServer{id: f.nextID}, nil
}

type raceStubServer struct {
	Server
	id int
}

func (*raceStubServer) GetProfile(string) (*api.Profile, string, error) {
	return nil, "", errors.New(profileNotFound)
}

func (*raceStubServer) HasProfile(string) (bool, error) {
	return true, nil
}

func (*raceStubServer) AliveContainers(string) ([]lxd.Container, error) {
	return nil, nil
}

func (s *upgradesSuite) TestRunConcurrentSetCloudSpecNoRace(c *gc.C) {
	env := s.newEnviron(c)
	env.ecfgUnlocked = &environConfig{}
	env.serverUnlocked = &raceStubServer{}
	env.provider = &environProvider{
		serverFactory: &raceStubServerFactory{},
	}

	const iterations = 500
	var (
		wg               sync.WaitGroup
		specErr, stepErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range iterations {
			if err := env.SetCloudSpec(stdcontext.Background(), environscloudspec.CloudSpec{}); err != nil {
				specErr = err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		step := createProfilesStep{env: env}
		for range iterations {
			if err := step.Run(nil); err != nil {
				stepErr = err
				return
			}
		}
	}()
	wg.Wait()
	c.Assert(specErr, jc.ErrorIsNil)
	c.Assert(stepErr, jc.ErrorIsNil)
}

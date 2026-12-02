// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/juju/clock/testclock"
	"github.com/juju/errors"
	"github.com/juju/loggo/v3"
	"github.com/juju/tc"
	"github.com/juju/utils/v4"
	jujusshtools "github.com/juju/utils/v4/ssh"
	k8scmd "k8s.io/client-go/tools/clientcmd"

	"github.com/juju/juju/api/jujuclient"
	"github.com/juju/juju/api/jujuclient/jujuclienttesting"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/cmd/cmd"
	"github.com/juju/juju/cmd/cmd/cmdtesting"
	"github.com/juju/juju/cmd/modelcmd"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/model"
	coreos "github.com/juju/juju/core/os"
	"github.com/juju/juju/core/os/ostype"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/filestorage"
	"github.com/juju/juju/environs/imagemetadata"
	"github.com/juju/juju/environs/simplestreams"
	sstesting "github.com/juju/juju/environs/simplestreams/testing"
	envtesting "github.com/juju/juju/environs/testing"
	envtools "github.com/juju/juju/environs/tools"
	toolstesting "github.com/juju/juju/environs/tools/testing"
	"github.com/juju/juju/internal/provider/dummy"
	"github.com/juju/juju/internal/provider/openstack"
	"github.com/juju/juju/internal/storage"
	"github.com/juju/juju/internal/testhelpers"
	coretesting "github.com/juju/juju/internal/testing"
	coretools "github.com/juju/juju/internal/tools"
	"github.com/juju/juju/juju/keys"
	"github.com/juju/juju/juju/osenv"
	"github.com/juju/juju/testcharms"
)

func runCommandWithDummyProvider(ctx *cmd.Context, com cmd.Command, args ...string) (opc chan dummy.Operation, errc chan error) {
	if ctx == nil {
		panic("ctx == nil")
	}
	errc = make(chan error, 1)
	opc = make(chan dummy.Operation, 200)
	dummy.Listen(opc)
	go func() {
		defer func() {
			// signal that we're done with this ops channel.
			dummy.Listen(nil)
			// now that dummy is no longer going to send ops on
			// this channel, close it to signal to test cases
			// that we are done.
			close(opc)
		}()

		if err := cmdtesting.InitCommand(com, args); err != nil {
			errc <- err
			return
		}

		errc <- com.Run(ctx)
	}()
	return
}

type BootstrapSuite struct {
	coretesting.FakeJujuXDGDataHomeSuite
	envtesting.ToolsFixture
	store *jujuclient.MemStore
	tw    loggo.TestWriter

	bootstrapCmd bootstrapCommand
	clock        *testclock.Clock

	// controllerSnapPath is a path to a fake snap file created in SetUpTest. It
	// is supplied to IAAS bootstrap commands via --controller-snap-path.
	controllerSnapPath string
}

func TestBootstrapSuite(t *testing.T) {
	tc.Run(t, &BootstrapSuite{})
}

func init() {
	dummyProvider, err := environs.Provider("dummy")
	if err != nil {
		panic(err)
	}
	environs.RegisterProvider("no-cloud-region-detection", noCloudRegionDetectionProvider{})
	environs.RegisterProvider("no-cloud-regions", noCloudRegionsProvider{
		dummyProvider.(environs.CloudEnvironProvider)})
	environs.RegisterProvider("no-credentials", noCredentialsProvider{})
	environs.RegisterProvider("many-credentials", manyCredentialsProvider{
		dummyProvider.(environs.CloudEnvironProvider)})
}

func (s *BootstrapSuite) SetUpSuite(c *tc.C) {
	s.FakeJujuXDGDataHomeSuite.SetUpSuite(c)
	s.PatchValue(&keys.JujuPublicKey, sstesting.SignedMetadataPublicKey)
}

func (s *BootstrapSuite) SetUpTest(c *tc.C) {
	s.FakeJujuXDGDataHomeSuite.SetUpTest(c)
	s.ToolsFixture.SetUpTest(c)
	c.Assert(jujusshtools.LoadClientKeys(osenv.JujuXDGDataHomePath("ssh")), tc.ErrorIsNil)

	// Set jujuversion.Current to a known value, for which we
	// will make tools available. Individual tests may
	// override this.
	s.PatchValue(&jujuversion.Current, v100u64.Number)
	s.PatchValue(&arch.HostArch, func() string { return v100u64.Arch })
	s.PatchValue(&coreos.HostOS, func() ostype.OSType { return ostype.Ubuntu })

	// Ensure KUBECONFIG doesn't interfere with tests.
	s.PatchEnvironment(k8scmd.RecommendedConfigPathEnvVar, filepath.Join(c.MkDir(), "config"))

	s.PatchEnvironment("JUJU_BOOTSTRAP_MODEL", "")

	// Set up a local source with tools.
	sourceDir := createToolsSource(c, vAll)
	s.PatchValue(&envtools.DefaultBaseURL, sourceDir)

	// NOTE(axw) we cannot patch BundleTools here, as the "tc.C" argument
	// is invalidated once this method returns.
	s.PatchValue(&envtools.BundleTools, func(bool, io.Writer, func(semversion.Number) semversion.Number) (semversion.Binary, semversion.Number, bool, string, error) {
		panic("tests must call setupAutoUploadTest or otherwise patch envtools.BundleTools")
	})

	s.PatchValue(
		&waitForAgentInitialisation,
		func(environs.BootstrapContext,
			*modelcmd.ModelCommandBase,
			bool,
			string,
			func(context.Context, *modelcmd.ModelCommandBase) error,
		) error {
			return nil
		},
	)

	// TODO(wallyworld) - add test data when tests are improved
	s.store = jujuclienttesting.MinimalStore()

	// Write bootstrap command logs to an in-memory buffer,
	// so we can inspect the output in tests.
	s.tw.Clear()
	c.Assert(loggo.RegisterWriter("bootstrap-test", &s.tw), tc.ErrorIsNil)
	c.Cleanup(func() {
		_, _ = loggo.RemoveWriter("bootstrap-test")
	})

	s.clock = testclock.NewClock(time.Now())
	s.bootstrapCmd = bootstrapCommand{clock: s.clock}

	// Create a fake controller snap file for IAAS bootstrap tests.
	// All IAAS bootstraps now require --controller-snap-path.
	s.controllerSnapPath = filepath.Join(c.MkDir(), "jujud.snap")
	c.Assert(os.WriteFile(s.controllerSnapPath, []byte("fake snap"), 0644), tc.ErrorIsNil)
}

func (s *BootstrapSuite) TearDownTest(c *tc.C) {
	s.ToolsFixture.TearDownTest(c)
	s.FakeJujuXDGDataHomeSuite.TearDownTest(c)
}

func (s *BootstrapSuite) newBootstrapCommand() cmd.Command {
	c := s.bootstrapCmd
	c.SetClientStore(s.store)
	return modelcmd.Wrap(&c,
		modelcmd.WrapSkipModelFlags,
		modelcmd.WrapSkipDefaultModel,
	)
}

// runIAASBootstrap runs the bootstrap command for an IAAS provider,
// automatically prepending --controller-snap-path and --build-agent so the
// mandatory snap-path and build-agent checks in Run() are satisfied. Use this
// for all IAAS bootstrap test calls that do not intentionally test the
// snap-path or build-agent validation.
func (s *BootstrapSuite) runIAASBootstrap(c tc.LikeC, args ...string) (*cmd.Context, error) {
	s.patchSnapInfo(c)
	allArgs := append([]string{"--controller-snap-path", s.controllerSnapPath, "--build-agent"}, args...)
	return cmdtesting.RunCommand(c, s.newBootstrapCommand(), allArgs...)
}

// patchSnapInfo patches the snapd-free version reader to return a version
// matching jujuversion.Current (ignoring Build) so that version coupling checks
// pass for the local-snap path.
func (s *BootstrapSuite) patchSnapInfo(c tc.LikeC) {
	c.Cleanup(testhelpers.PatchValue(bootstrap.RunUnsquashfsCommand, func(_ context.Context, _, _ string) ([]byte, error) {
		return fmt.Appendf(nil, "version: %s\n", jujuversion.Current.ToPatch().String()), nil
	}))
	c.Cleanup(testhelpers.PatchValue(bootstrap.FindUnsquashfs, func() (string, error) {
		return "/usr/bin/unsquashfs", nil
	}))
}

func (s *BootstrapSuite) TestRunTests(c *tc.C) {
	for i, test := range bootstrapTests {
		c.Logf("\ntest %d: %s", i, test.info)
		c.Run(fmt.Sprintf("Test%d", i), func(t *testing.T) {
			c := &tc.TBC{TB: t}
			s.run(c, test)
		})
	}
}

type bootstrapTest struct {
	info string
	// binary version string used to set jujuversion.Current
	version   string
	args      []string
	err       string
	silentErr bool
	logs      []loggo.Entry
	// binary version string for expected tools; if set, no default tools
	// will be uploaded before running the test.
	upload               string
	constraints          constraints.Value
	bootstrapConstraints constraints.Value
	placement            string
	hostArch             string
	keepBroken           bool
}

func (s *BootstrapSuite) patchVersion(c *tc.C) {
	resetJujuXDGDataHome(c)

	// Force a dev version by having a non zero build number.
	// This is because we have not uploaded any tools and auto
	// upload is only enabled for dev versions.
	num := jujuversion.Current
	num.Build = 1234
	s.PatchValue(&jujuversion.Current, num)
}

func (s *BootstrapSuite) run(c tc.LikeC, test bootstrapTest) {
	// Create home with dummy provider and remove all
	// of its envtools.
	s.setupAutoUploadTest(c, "1.0.0", "jammy")
	s.tw.Clear()

	c.Cleanup(func() {
		s.store = jujuclienttesting.MinimalStore()
	})
	bootstrapVersion := v100u64
	if test.version != "" {
		bootstrapVersion = semversion.MustParseBinary(test.version)
		c.Cleanup(testhelpers.PatchValue(&jujuversion.Current, bootstrapVersion.Number))
		c.Cleanup(testhelpers.PatchValue(&arch.HostArch, func() string { return bootstrapVersion.Arch }))
		if test.upload != "" {
			uploadVers := semversion.MustParseBinary(test.upload)
			bootstrapVersion.Number = uploadVers.Number
		}
		c.Cleanup(testhelpers.PatchValue(&envtools.BundleTools, toolstesting.GetMockBundleTools(bootstrapVersion.Number)))
	}

	if test.hostArch != "" {
		c.Cleanup(testhelpers.PatchEnvironment("GOARCH", test.hostArch))
	}

	controllerName := "peckham-controller"
	cloudName := "dummy"

	// Run command and check for uploads.
	args := append([]string{
		cloudName, controllerName,
		"--config", "default-base=ubuntu@22.04",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
	}, test.args...)

	// Patch the snapd-free reader to return the current jujuversion as the snap
	// version so that version coupling passes for all table tests.
	s.patchSnapInfo(c)

	opc, errc := runCommandWithDummyProvider(cmdtesting.Context(c), s.newBootstrapCommand(), args...)
	var err error
	select {
	case err = <-errc:
	case <-time.After(3 * testhelpers.LongWait):
		c.Fatal("timed out")
	}

	mc := tc.NewMultiChecker()
	mc.AddExpr(`_.Level`, tc.Equals, tc.ExpectedValue)
	mc.AddExpr(`_.Message`, tc.Matches, tc.ExpectedValue)
	mc.AddExpr(`_._`, tc.Ignore)
	c.Check(s.tw.Log(), tc.OrderedRight[[]loggo.Entry](mc), test.logs)
	// Check for remaining operations/errors.
	if test.silentErr {
		c.Assert(err, tc.Equals, cmd.ErrSilent)
		return
	} else if test.err != "" {
		c.Assert(err, tc.NotNil)
		stripped := strings.ReplaceAll(err.Error(), "\n", "")
		c.Check(stripped, tc.Matches, test.err)
		return
	}
	if !c.Check(err, tc.IsNil) {
		return
	}

	op, ok := <-opc
	c.Assert(ok, tc.Equals, true)
	opBootstrap := op.(dummy.OpBootstrap)
	c.Check(opBootstrap.Env, tc.Equals, bootstrap.ControllerModelName)
	c.Check(opBootstrap.Args.ModelConstraints, tc.DeepEquals, test.constraints)
	if test.bootstrapConstraints == (constraints.Value{}) {
		test.bootstrapConstraints = test.constraints
	}
	if test.bootstrapConstraints.Mem == nil {
		mem := uint64(3584)
		test.bootstrapConstraints.Mem = &mem
	}
	c.Check(opBootstrap.Args.BootstrapConstraints, tc.DeepEquals, test.bootstrapConstraints)
	c.Check(opBootstrap.Args.Placement, tc.Equals, test.placement)

	opFinalizeBootstrap := (<-opc).(dummy.OpFinalizeBootstrap)
	c.Check(opFinalizeBootstrap.Env, tc.Equals, bootstrap.ControllerModelName)
	c.Check(opFinalizeBootstrap.InstanceConfig.ToolsList(), tc.Not(tc.HasLen), 0)
	if test.upload != "" {
		c.Check(opFinalizeBootstrap.InstanceConfig.AgentVersion().String(), tc.Equals, test.upload)
	}

	// Check controllers.yaml controller details.
	addrConnectedTo := []string{"localhost:17070"}

	controller, err := s.store.ControllerByName(controllerName)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(controller.CACert, tc.Not(tc.Equals), "")
	c.Assert(controller.APIEndpoints, tc.DeepEquals, addrConnectedTo)
	c.Assert(utils.IsValidUUIDString(controller.ControllerUUID), tc.IsTrue)
	// We don't care about build numbers here.
	bootstrapVers := bootstrapVersion.Number.ToPatch()
	controllerVers := semversion.MustParse(controller.AgentVersion).ToPatch()
	c.Assert(controllerVers.String(), tc.Equals, bootstrapVers.String())

	controllerModel, err := s.store.ModelByName(controllerName, "admin/controller")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(utils.IsValidUUIDString(controllerModel.ModelUUID), tc.IsTrue)

	// Bootstrap config should have been saved, and should only contain
	// the type, name, and any user-supplied configuration.
	bootstrapConfig, err := s.store.BootstrapConfigForController(controllerName)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(bootstrapConfig.Cloud, tc.Equals, "dummy")
	c.Assert(bootstrapConfig.Credential, tc.Equals, "")
	expected := map[string]any{
		"name":         bootstrap.ControllerModelName,
		"type":         "dummy",
		"default-base": "ubuntu@22.04",
		// Dummy provider defaults
		"broken":   "",
		"secret":   "pork",
		"somebool": false,
	}
	for k, v := range config.ConfigDefaults() {
		if _, ok := expected[k]; !ok {
			expected[k] = v
		}
	}
	c.Assert(bootstrapConfig.Config, tc.DeepEquals, expected)

	return
}

var bootstrapTests = []bootstrapTest{{
	info: "no args, no error, no upload, no constraints",
}, {
	info: "bad --constraints",
	args: []string{"--constraints", "bad=wrong"},
	err:  `unknown constraint "bad"`,
}, {
	info:      "conflicting --constraints",
	args:      []string{"--constraints", "instance-type=foo mem=4G"},
	silentErr: true,
	logs:      []loggo.Entry{{Level: loggo.ERROR, Message: `ambiguous constraints: "instance-type" overlaps with "mem"`}},
}, {
	info:      "bad model",
	version:   "1.2.3-ubuntu-amd64",
	args:      []string{"--config", "broken=Bootstrap Destroy", "--auto-upgrade"},
	silentErr: true,
	logs:      []loggo.Entry{{Level: loggo.ERROR, Message: `failed to bootstrap model: dummy.Bootstrap is broken`}},
}, {
	info:        "constraints",
	args:        []string{"--constraints", "mem=4G cores=4"},
	constraints: constraints.MustParse("mem=4G cores=4"),
}, {
	info:        "multiple constraints",
	args:        []string{"--constraints", "mem=4G", "--constraints", "cores=4"},
	constraints: constraints.MustParse("mem=4G cores=4"),
}, {
	info:                 "multiple bootstrap constraints",
	args:                 []string{"--bootstrap-constraints", "mem=4G", "--bootstrap-constraints", "cores=4"},
	bootstrapConstraints: constraints.MustParse("mem=4G cores=4"),
}, {
	info:                 "bootstrap and environ constraints",
	args:                 []string{"--constraints", "mem=4G cores=4", "--bootstrap-constraints", "mem=8G"},
	constraints:          constraints.MustParse("mem=4G cores=4"),
	bootstrapConstraints: constraints.MustParse("mem=8G cores=4"),
}, {
	info:        "unsupported constraint passed through but no error",
	args:        []string{"--constraints", "mem=4G cores=4 cpu-power=10"},
	constraints: constraints.MustParse("mem=4G cores=4 cpu-power=10"),
}, {
	info:        "--build-agent uses arch from constraint if it matches current version",
	version:     "1.3.3-ubuntu-ppc64el",
	hostArch:    "ppc64el",
	args:        []string{"--build-agent", "--constraints", "arch=ppc64el"},
	upload:      "1.3.3-ubuntu-ppc64el",
	constraints: constraints.MustParse("arch=ppc64el"),
}, {
	info:      "--build-agent rejects mismatched arch",
	version:   "1.3.3-ubuntu-amd64",
	hostArch:  "amd64",
	args:      []string{"--build-agent", "--constraints", "arch=ppc64el"},
	silentErr: true,
	logs: []loggo.Entry{{
		Level: loggo.ERROR, Message: `failed to bootstrap model: cannot use agent built for "ppc64el" using a machine running on "amd64"`,
	}},
}, {
	info:      "--build-agent rejects non-supported arch",
	version:   "1.3.3-ubuntu-mips64",
	hostArch:  "mips64",
	args:      []string{"--build-agent"},
	silentErr: true,
	logs: []loggo.Entry{{
		Level: loggo.ERROR, Message: fmt.Sprintf(`failed to bootstrap model: model %q of type dummy does not support instances running on "mips64"`, bootstrap.ControllerModelName),
	}},
}, {
	info:     "--build-agent uses snap-derived version as force version",
	version:  "1.2.3.4-ubuntu-amd64",
	hostArch: "amd64",
	args:     []string{"--build-agent"},
	upload:   "1.2.3-ubuntu-amd64",
}, {
	info:      "placement",
	args:      []string{"--to", "something"},
	placement: "something",
}, {
	info:       "keep broken",
	args:       []string{"--keep-broken"},
	keepBroken: true,
}, {
	info: "additional args",
	args: []string{"anything", "else"},
	err:  `unrecognized args: \["anything" "else"\]`,
}, {
	info: "--agent-version with --build-agent",
	args: []string{"--agent-version", "1.1.0", "--build-agent"},
	err:  `--agent-version and --build-agent can't be used together`,
}, {
	// With mandatory --build-agent for IAAS, --agent-version is rejected in Init.
	info: "invalid --agent-version value rejected with --build-agent",
	args: []string{"--agent-version", "foo"},
	err:  `--agent-version and --build-agent can't be used together`,
}, {
	// With mandatory --build-agent for IAAS, --agent-version is rejected in Init.
	info:    "agent-version rejected with mandatory --build-agent (major mismatch)",
	version: "1.3.3-ubuntu-ppc64el",
	args:    []string{"--agent-version", "2.3.0"},
	err:     `--agent-version and --build-agent can't be used together`,
}, {
	// With mandatory --build-agent for IAAS, --agent-version is rejected in Init.
	info:    "agent-version rejected with mandatory --build-agent",
	version: "1.3.3-ubuntu-ppc64el",
	args:    []string{"--agent-version", "1.4.0"},
	err:     `--agent-version and --build-agent can't be used together`,
}, {
	info: "--clouds with --regions",
	args: []string{"--clouds", "--regions", "aws"},
	err:  `--clouds and --regions can't be used together`,
}, {
	info: "specifying bootstrap attribute as model-default",
	args: []string{"--model-default", "bootstrap-timeout=10"},
	err:  `"bootstrap-timeout" is a bootstrap only attribute, and cannot be set as a model-default`,
}, {
	info: "specifying controller attribute as model-default",
	args: []string{"--model-default", "api-port=12345"},
	err:  `"api-port" is a controller attribute, and cannot be set as a model-default`,
}, {
	info: "k8s config on iaas controller",
	args: []string{"--config", "controller-service-type=loadbalancer"},
	err:  `"controller-service-type", "controller-external-name" and "controller-external-ips"are only allowed for kubernetes controllers`,
}, {
	info: "controller name cannot be set via config",
	args: []string{"--config", "controller-name=test"},
	err:  `controller name cannot be set via config, please use cmd args`,
}, {
	info: "missing storage pool name",
	args: []string{"--storage-pool", "type=ebs"},
	err:  `storage pool requires a "name" key to be set not valid`,
}, {
	info: "missing storage pool type",
	args: []string{"--storage-pool", "name=test"},
	err:  `storage pool requires a "type" key to be set not valid`,
}, {
	info: "--agent-version with --build-snap",
	args: []string{"--agent-version", "1.1.0", "--build-snap"},
	err:  `--agent-version and --build-snap can't be used together`,
}}

// TestValidateControllerServiceArgs pins the Kubernetes-only guard for the
// controller service configuration: Kubernetes controllers accept the
// service type, external name and external IPs, non-Kubernetes controllers
// reject them, and an empty configuration is valid everywhere.
func (s *BootstrapSuite) TestValidateControllerServiceArgs(c *tc.C) {
	cfg, err := bootstrap.NewConfig(map[string]any{
		"controller-service-type":  "loadbalancer",
		"controller-external-name": "controller.example.com",
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(validateControllerServiceArgs(true, cfg), tc.ErrorIsNil)

	err = validateControllerServiceArgs(false, cfg)
	c.Check(err, tc.ErrorMatches,
		`"controller-service-type", "controller-external-name" and "controller-external-ips"\nare only allowed for kubernetes controllers`)

	empty, err := bootstrap.NewConfig(nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(validateControllerServiceArgs(true, empty), tc.ErrorIsNil)
	c.Check(validateControllerServiceArgs(false, empty), tc.ErrorIsNil)
}

func (s *BootstrapSuite) TestRunCloudNameUnknown(c *tc.C) {
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "unknown", "my-controller")
	c.Check(err, tc.ErrorMatches, `unknown cloud "unknown", please try "juju update-public-clouds"`)
}

func (s *BootstrapSuite) TestRunBadCloudName(c *tc.C) {
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "bad^cloud", "my-controller")
	c.Check(err, tc.ErrorMatches, `cloud name "bad\^cloud" not valid`)
}

func (s *BootstrapSuite) TestCheckProviderProvisional(c *tc.C) {
	err := checkProviderType("devcontroller")
	c.Assert(err, tc.ErrorIsNil)

	for name, flag := range provisionalProviders {
		// vsphere is disabled for gccgo. See lp:1440940.
		if name == "vsphere" && runtime.Compiler == "gccgo" {
			continue
		}
		c.Logf(" - trying %q -", name)
		err := checkProviderType(name)
		c.Check(err, tc.ErrorMatches, ".* provider is provisional .* set JUJU_DEV_FEATURE_FLAGS=.*")

		err = os.Setenv(osenv.JujuFeatureFlagEnvKey, flag)
		c.Assert(err, tc.ErrorIsNil)
		err = checkProviderType(name)
		c.Check(err, tc.ErrorIsNil)
	}
}

func (s *BootstrapSuite) TestBootstrapTwice(c *tc.C) {
	const controllerName = "dev"
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "dummy", controllerName, "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.runIAASBootstrap(c, "dummy", controllerName, "--auto-upgrade")
	c.Assert(err, tc.ErrorMatches, `controller "dev" already exists`)
}

func (s *BootstrapSuite) TestBootstrapDefaultControllerName(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "dummy-cloud/region-1", "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "dummy-cloud-region-1")
	details, err := s.store.ControllerByName(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(*details.MachineCount, tc.Equals, 1)
	c.Assert(details.AgentVersion, tc.Equals, jujuversion.Current.String())
}

func (s *BootstrapSuite) TestBootstrapDefaultControllerNameWithCaps(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "dummy-cloud/Region-1", "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "dummy-cloud-region-1")
	details, err := s.store.ControllerByName(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(*details.MachineCount, tc.Equals, 1)
	c.Assert(details.AgentVersion, tc.Equals, jujuversion.Current.String())
}

func (s *BootstrapSuite) TestBootstrapDefaultControllerNameNoRegions(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "no-cloud-regions", "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "no-cloud-regions")
}

func (s *BootstrapSuite) TestBootstrapNoCurrentModel(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	// If no workload model specified, current model is not set.
	_, err := s.runIAASBootstrap(c, "dummy", "devcontroller", "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "devcontroller")
	_, err = s.store.CurrentModel(currentController)
	c.Assert(err, tc.ErrorIs, errors.NotFound)
}

func (s *BootstrapSuite) TestNoSwitch(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "dummy", "devcontroller", "--no-switch")
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(s.store.CurrentControllerName, tc.Equals, "arthur")
}

func (s *BootstrapSuite) TestBootstrapSetsControllerDetails(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	_, err := s.runIAASBootstrap(c, "dummy", "devcontroller", "--auto-upgrade")
	c.Assert(err, tc.ErrorIsNil)
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "devcontroller")
	details, err := s.store.ControllerByName(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(*details.MachineCount, tc.Equals, 1)
	c.Assert(details.AgentVersion, tc.Equals, jujuversion.Current.String())
}

func (s *BootstrapSuite) TestBootstrapNoWorkloadModel(c *tc.C) {
	s.patchVersion(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller",
		"--auto-upgrade",
		"--config", "foo=bar",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(utils.IsValidUUIDString(bootstrapFuncs.args.ControllerConfig.ControllerUUID()), tc.IsTrue)
}

func (s *BootstrapSuite) TestBootstrapTimeout(c *tc.C) {
	s.patchVersion(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller", "--auto-upgrade",
		"--config", "bootstrap-timeout=99",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.DialOpts.Timeout, tc.Equals, 99*time.Second)
}

func (s *BootstrapSuite) TestBootstrapAllSpacesAsConstraintsMerged(c *tc.C) {
	s.patchVersion(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller", "--auto-upgrade",
		"--config", "juju-mgmt-space=management-space",
		"--constraints", "spaces=ha-space,random-space",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)

	c.Log(bootstrapFuncs.args.BootstrapConstraints.String())
	got := *(bootstrapFuncs.args.BootstrapConstraints.Spaces)
	c.Check(got, tc.DeepEquals, []string{"ha-space", "management-space", "random-space"})
}

func (s *BootstrapSuite) TestBootstrapAllConstraintsMerged(c *tc.C) {
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller", "--auto-upgrade",
		"--config", "juju-mgmt-space=management-space",
		"--constraints", "spaces=ha-space,random-space", "--constraints", "mem=4G",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)

	bootstrapCons := constraints.MustParse("mem=4G spaces=ha-space,management-space,random-space")
	c.Assert(bootstrapFuncs.args.BootstrapConstraints, tc.DeepEquals, bootstrapCons)
}

// checkConfigs runs bootstrapCmd.getBootstrapConfigs and checks the returned configs match
// the expected values passed in the expect parameter.
func checkConfigs(
	c *tc.C,
	bootstrapCmd bootstrapCommand,
	key string,
	ctx *cmd.Context, cloud *cloud.Cloud, provider environs.EnvironProvider,
	expect map[string]map[string]any) {

	configs, err := bootstrapCmd.bootstrapConfigs(ctx, *cloud, provider)

	c.Assert(err, tc.ErrorIsNil)

	checkConfigEntryMatches(c, configs.bootstrapModel, key, "bootstrapModelConfig", expect)
	checkConfigEntryMatches(c, configs.inheritedControllerAttrs, key, "inheritedControllerAttrs", expect)
	checkConfigEntryMatches(c, configs.userConfigAttrs, key, "userConfigAttrs", expect)

	_, ok := configs.controller[key]
	c.Check(ok, tc.IsFalse)
}

// checkConfigEntryMatches tests that a keys existence and indexed value in configMap
// matches those in expect[name].
func checkConfigEntryMatches(c *tc.C, configMap map[string]any, key, name string, expect map[string]map[string]any) {
	v, ok := configMap[key]
	expectedConfig, expectedConfigOk := expect[name]
	c.Assert(expectedConfigOk, tc.IsTrue)
	vExpect, okExpect := expectedConfig[key]

	c.Logf("checkConfigEntryMatches %v %v", name, key)
	c.Check(ok, tc.Equals, okExpect)
	c.Check(v, tc.Equals, vExpect)
}

func (s *BootstrapSuite) TestBootstrapAttributesInheritedOverDefaults(c *tc.C) {
	/* Test that defaults are overwritten by inherited attributes by setting
	   the inherited attribute enable-os-upgrade to true in the cloud
	   config and ensure that it ends up as true in the model config. */
	s.patchVersion(c)

	bootstrapCmd := bootstrapCommand{}
	ctx := cmdtesting.Context(c)

	// The OpenStack provider has a default of "use-default-secgroup": false, so we
	// use that to test against.
	env := &openstack.Environ{}
	provider := env.Provider()

	// First test that use-default-secgroup defaults to false
	testCloud, err := cloud.CloudByName("dummy-cloud")
	c.Assert(err, tc.ErrorIsNil)

	key := "use-default-secgroup"
	checkConfigs(c, bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: false},
		"inheritedControllerAttrs": {},
		"userConfigAttrs":          {},
	})

	// Second test that use-default-secgroup in the cloud config overwrites the
	// provider default of false with true
	testCloud, err = cloud.CloudByName("dummy-cloud-with-config")
	c.Assert(err, tc.ErrorIsNil)

	checkConfigs(c, bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: true},
		"inheritedControllerAttrs": {key: true},
		"userConfigAttrs":          {},
	})
}

func (s *BootstrapSuite) TestBootstrapK8sWorkloadStorageCloudConfigIgnored(c *tc.C) {
	// The 3.x workload-storage cloud attribute is ignored with a warning
	// pointing at the supported mechanism, and no longer synthesises a
	// storage pool or a default filesystem source.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	testCloud := cloud.Cloud{
		Name: "myk8s",
		Type: cloud.CloudTypeKubernetes,
		Config: map[string]any{
			"workload-storage": "ceph-rbd",
		},
	}
	configs, err := s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(configs.storagePools, tc.HasLen, 0)
	_, hasDefault := configs.bootstrapModel["storage-default-filesystem-source"]
	c.Check(hasDefault, tc.IsFalse)
	_, workloadInModel := configs.bootstrapModel["workload-storage"]
	c.Check(workloadInModel, tc.IsFalse)

	s.checkWorkloadStorageWarning(c, 1, `ignoring workload-storage="ceph-rbd" set by cloud "myk8s"`)
}

func (s *BootstrapSuite) TestBootstrapK8sWorkloadStorageUserConfigIgnored(c *tc.C) {
	// A --config workload-storage attribute is ignored with a warning too,
	// and does not leak into the controller model's config.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	err := s.bootstrapCmd.config.Set("workload-storage=override-sc")
	c.Assert(err, tc.ErrorIsNil)

	testCloud := cloud.Cloud{
		Name: "myk8s",
		Type: cloud.CloudTypeKubernetes,
	}
	configs, err := s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(configs.storagePools, tc.HasLen, 0)
	_, hasDefault := configs.bootstrapModel["storage-default-filesystem-source"]
	c.Check(hasDefault, tc.IsFalse)
	_, workloadInModel := configs.bootstrapModel["workload-storage"]
	c.Check(workloadInModel, tc.IsFalse)

	s.checkWorkloadStorageWarning(c, 1, `ignoring workload-storage="override-sc" set by the --config workload-storage attribute`)
}

func (s *BootstrapSuite) TestBootstrapK8sWorkloadStorageRegionConfigIgnored(c *tc.C) {
	// A workload-storage attribute recorded for the bootstrapped region is
	// ignored with a warning.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	s.bootstrapCmd.Region = "my-region"

	testCloud := cloud.Cloud{
		Name: "myk8s",
		Type: cloud.CloudTypeKubernetes,
		RegionConfig: cloud.RegionConfig{
			"my-region": {"workload-storage": "ceph-rbd"},
		},
	}
	configs, err := s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(configs.storagePools, tc.HasLen, 0)

	s.checkWorkloadStorageWarning(c, 1,
		`ignoring workload-storage="ceph-rbd" set by region "my-region" of cloud "myk8s"`)
}

func (s *BootstrapSuite) TestBootstrapK8sWorkloadStorageWarnsOnce(c *tc.C) {
	// When the key is set in several places, the most specific origin is
	// warned about once.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	err := s.bootstrapCmd.config.Set("workload-storage=override-sc")
	c.Assert(err, tc.ErrorIsNil)

	testCloud := cloud.Cloud{
		Name: "myk8s",
		Type: cloud.CloudTypeKubernetes,
		Config: map[string]any{
			"workload-storage": "ceph-rbd",
		},
	}
	_, err = s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	s.checkWorkloadStorageWarning(c, 1,
		`ignoring workload-storage="override-sc" set by the --config workload-storage attribute`)
}

func (s *BootstrapSuite) TestBootstrapNonK8sWorkloadStorageConfig(c *tc.C) {
	// The workload-storage attribute on a non-Kubernetes cloud does
	// nothing: no warning is emitted and the key is not routed to the
	// controller model's config.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	testCloud := cloud.Cloud{
		Name: "dummy-cloud",
		Type: "openstack",
		Config: map[string]any{
			"workload-storage": "ceph-rbd",
		},
	}
	configs, err := s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(configs.storagePools, tc.HasLen, 0)
	_, workloadInModel := configs.bootstrapModel["workload-storage"]
	c.Check(workloadInModel, tc.IsFalse)

	for _, e := range s.tw.Log() {
		c.Check(strings.Contains(e.Message, "workload-storage"), tc.IsFalse,
			tc.Commentf("unexpected log: %v", e))
	}
}

func (s *BootstrapSuite) TestBootstrapK8sOperatorStorageCloudConfigIgnored(c *tc.C) {
	// The 3.x operator-storage cloud attribute is ignored with a warning
	// explaining that operator storage was removed with podspec charms,
	// and it does not leak into the controller model's config.
	s.patchVersion(c)
	s.tw.Clear()

	ctx := cmdtesting.Context(c)
	env := &openstack.Environ{}
	provider := env.Provider()

	testCloud := cloud.Cloud{
		Name: "myk8s",
		Type: cloud.CloudTypeKubernetes,
		Config: map[string]any{
			"operator-storage": "ceph-rbd",
		},
	}
	configs, err := s.bootstrapCmd.bootstrapConfigs(ctx, testCloud, provider)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(configs.storagePools, tc.HasLen, 0)
	_, operatorInModel := configs.bootstrapModel["operator-storage"]
	c.Check(operatorInModel, tc.IsFalse)

	var found []loggo.Entry
	for _, e := range s.tw.Log() {
		if e.Level == loggo.WARNING && strings.HasPrefix(e.Message, "ignoring operator-storage=") {
			found = append(found, e)
		}
	}
	c.Assert(found, tc.HasLen, 1)
	c.Check(found[0].Message, tc.Matches,
		`ignoring operator-storage="ceph-rbd" set by cloud "myk8s": the key was removed in Juju 4.0 with podspec charms`+".*")
}

// checkWorkloadStorageWarning asserts that exactly count warnings about an
// ignored workload-storage key were logged, the first of which contains
// the supplied prefix.
func (s *BootstrapSuite) checkWorkloadStorageWarning(c *tc.C, count int, prefix string) {
	var found []loggo.Entry
	for _, e := range s.tw.Log() {
		if e.Level == loggo.WARNING && strings.HasPrefix(e.Message, "ignoring workload-storage=") {
			found = append(found, e)
		}
	}
	c.Assert(found, tc.HasLen, count)
	if count > 0 {
		c.Check(found[0].Message, tc.Matches, prefix+".*")
	}
}

func (s *BootstrapSuite) TestBootstrapRegionConfigNoRegionSpecified(c *tc.C) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(c, "dummy-cloud-dummy-region-config")
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.ControllerInheritedConfig["secret"], tc.Equals, "region-test")
}

func (s *BootstrapSuite) TestBootstrapRegionConfigAttributesOverCloudConfig(c *tc.C) {
	/* Test that cloud config attributes are overwritten by region config
	   attributes by setting both to something different in the config setup.
	   Only the region config values should be found */
	s.patchVersion(c)

	s.bootstrapCmd.Region = "region-2"
	ctx := cmdtesting.Context(c)

	// The OpenStack provider has a config attribute of network we can use.
	env := &openstack.Environ{}
	provider := env.Provider()

	// First test that the network is set to the cloud config value
	key := "network"
	testCloud, err := cloud.CloudByName("dummy-cloud-with-region-config")
	c.Assert(err, tc.ErrorIsNil)

	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: "cloud-network"},
		"inheritedControllerAttrs": {key: "cloud-network"},
		"userConfigAttrs":          {},
	})

	// Second test that network in the region config overwrites the cloud config network value.
	s.bootstrapCmd.Region = "region-1"
	testCloud, err = cloud.CloudByName("dummy-cloud-with-region-config")
	c.Assert(err, tc.ErrorIsNil)

	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: "region-network"},
		"inheritedControllerAttrs": {key: "region-network"},
		"userConfigAttrs":          {},
	})
}

func (s *BootstrapSuite) TestBootstrapAttributesCLIOverDefaults(c *tc.C) {
	/* Test that defaults are overwritten by CLI passed attributes by setting
	   the inherited attribute enable-os-upgrade to true in the cloud
	   config and ensure that it ends up as true in the model config. */
	s.patchVersion(c)

	ctx := cmdtesting.Context(c)

	// The OpenStack provider has a default of "use-default-secgroup": false, so we
	// use that to test against.
	env := &openstack.Environ{}
	provider := env.Provider()

	// First test that use-default-secgroup defaults to false
	testCloud, err := cloud.CloudByName("dummy-cloud")
	c.Assert(err, tc.ErrorIsNil)

	key := "use-default-secgroup"
	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: false},
		"inheritedControllerAttrs": {},
		"userConfigAttrs":          {},
	})

	// Second test that use-default-secgroup passed on the command line overwrites the
	// provider default of false with true
	err = s.bootstrapCmd.config.Set("use-default-secgroup=true")
	c.Assert(err, tc.ErrorIsNil)
	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: "true"},
		"inheritedControllerAttrs": {},
		"userConfigAttrs":          {key: "true"},
	})
}

func (s *BootstrapSuite) TestBootstrapAttributesCLIOverInherited(c *tc.C) {
	/* Test that defaults are overwritten by CLI passed attributes by setting
	   the inherited attribute enable-os-upgrade to true in the cloud
	   config and ensure that it ends up as true in the model config. */
	s.patchVersion(c)

	ctx := cmdtesting.Context(c)

	// The OpenStack provider has a default of "use-default-secgroup": false, so we
	// use that to test against.
	env := &openstack.Environ{}
	provider := env.Provider()

	// First test that use-default-secgroup defaults to false
	testCloud, err := cloud.CloudByName("dummy-cloud")
	c.Assert(err, tc.ErrorIsNil)

	key := "use-default-secgroup"
	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: false},
		"inheritedControllerAttrs": {},
		"userConfigAttrs":          {},
	})

	// Second test that use-default-secgroup passed on the command line overwrites the
	// inherited attribute
	testCloud, err = cloud.CloudByName("dummy-cloud-with-config")
	c.Assert(err, tc.ErrorIsNil)
	err = s.bootstrapCmd.config.Set("use-default-secgroup=false")
	c.Assert(err, tc.ErrorIsNil)
	checkConfigs(c, s.bootstrapCmd, key, ctx, testCloud, provider, map[string]map[string]any{
		"bootstrapModelConfig":     {key: "false"},
		"inheritedControllerAttrs": {key: true},
		"userConfigAttrs":          {key: "false"},
	})
}

func (s *BootstrapSuite) TestBootstrapWithStoragePool(c *tc.C) {
	s.patchVersion(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller",
		"--storage-pool", "name=test",
		"--storage-pool", "type=modelscoped",
		"--storage-pool", "foo=bar",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)

	c.Assert(bootstrapFuncs.args.StoragePools, tc.DeepEquals, map[string]storage.Attrs{
		"test": {
			"name": "test",
			"type": "modelscoped",
			"foo":  "bar",
		},
	})
}

func (s *BootstrapSuite) TestBootstrapWithInvalidStoragePool(c *tc.C) {
	s.patchVersion(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(
		c,
		"dummy", "devcontroller",
		"--storage-pool", "name=test",
		"--storage-pool", "type=invalid",
		"--storage-pool", "foo=bar",
	)
	c.Assert(err, tc.ErrorMatches, `invalid storage provider config: storage provider "invalid" not found`)
}

// In the case where we cannot examine the client store, we want the
// error to propagate back up to the user.
func (s *BootstrapSuite) TestBootstrapPropagatesStoreErrors(c *tc.C) {
	const controllerName = "devcontroller"
	s.patchVersion(c)

	store := jujuclienttesting.NewStubStore()
	store.CurrentControllerFunc = func() (string, error) {
		return "arthur", nil
	}
	store.PreviousControllerFunc = func() (string, bool, error) {
		return "", false, errors.NotFound
	}
	store.CurrentModelFunc = func(controller string) (string, error) {
		c.Assert(controller, tc.Equals, "arthur")
		return "sword", nil
	}
	store.PreviousModelFunc = func(controller string) (string, error) {
		return "", errors.NotFound
	}
	store.ModelByNameFunc = func(controller, model string) (*jujuclient.ModelDetails, error) {
		c.Assert(controller, tc.Equals, "arthur")
		c.Assert(model, tc.Equals, "sword")
		return &jujuclient.ModelDetails{}, nil
	}
	store.SetErrors(errors.New("oh noes"))
	command := &bootstrapCommand{}
	command.SetClientStore(store)
	wrapped := modelcmd.Wrap(command,
		modelcmd.WrapSkipModelFlags,
		modelcmd.WrapSkipDefaultModel,
	)
	_, err := cmdtesting.RunCommand(c, wrapped, "dummy", controllerName, "--auto-upgrade")
	store.CheckCallNames(c, "CredentialForCloud")
	c.Assert(err, tc.ErrorMatches, `loading credentials: oh noes`)
}

// When attempting to bootstrap, check that when prepare errors out,
// bootstrap will stop immediately. Nothing will be destroyed.
func (s *BootstrapSuite) TestBootstrapFailToPrepareDiesGracefully(c *tc.C) {
	destroyed := false
	s.PatchValue(&environsDestroy, func(name string, _ environs.ControllerDestroyer, _ context.Context, _ jujuclient.ControllerStore) error {
		c.Assert(name, tc.Equals, "decontroller")
		destroyed = true
		return nil
	})

	s.PatchValue(&bootstrapPrepareController, func(
		bool,
		environs.BootstrapContext,
		jujuclient.ClientStore,
		bootstrap.PrepareParams,
	) (environs.BootstrapEnviron, error) {
		return nil, errors.New("mock-prepare")
	})

	_, err := s.runIAASBootstrap(c, "dummy", "devcontroller")
	c.Check(err, tc.ErrorMatches, ".*mock-prepare$")
	c.Check(destroyed, tc.IsFalse)
}

type controllerModelAccountParams struct {
	controller     string
	controllerUUID string
	model          string
	user           string
}

func (s *BootstrapSuite) writeControllerModelAccountInfo(c *tc.C, context *controllerModelAccountParams) {
	controller := context.controller
	bootstrapModel := context.model
	user := context.user
	controllerUUID := "a-uuid"
	if context.controllerUUID != "" {
		controllerUUID = context.controllerUUID
	}
	err := s.store.AddController(controller, jujuclient.ControllerDetails{
		CACert:         "a-cert",
		ControllerUUID: controllerUUID,
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.store.SetCurrentController(controller)
	c.Assert(err, tc.ErrorIsNil)
	err = s.store.UpdateAccount(controller, jujuclient.AccountDetails{
		User:     user,
		Password: "secret",
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.store.UpdateModel(controller, bootstrapModel, jujuclient.ModelDetails{
		ModelUUID: "model-uuid",
		ModelType: model.IAAS,
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.store.SetCurrentModel(controller, bootstrapModel)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *BootstrapSuite) TestBootstrapErrorRestoresOldMetadata(c *tc.C) {
	s.patchVersion(c)
	s.PatchValue(&bootstrapPrepareController, func(
		bool,
		environs.BootstrapContext,
		jujuclient.ClientStore,
		bootstrap.PrepareParams,
	) (environs.BootstrapEnviron, error) {
		ctx := controllerModelAccountParams{
			controller: "foo",
			model:      "foobar/bar",
			user:       "foobar",
		}
		s.writeControllerModelAccountInfo(c, &ctx)
		return nil, errors.New("mock-prepare")
	})

	ctx := controllerModelAccountParams{
		controller:     "olddevcontroller",
		controllerUUID: "another-uuid",
		model:          "fred/fredmodel",
		user:           "fred",
	}
	s.writeControllerModelAccountInfo(c, &ctx)
	_, err := s.runIAASBootstrap(c, "dummy", "devcontroller", "--auto-upgrade")
	c.Assert(err, tc.ErrorMatches, "mock-prepare")

	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "olddevcontroller")
	accountDetails, err := s.store.AccountDetails(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(accountDetails.User, tc.Equals, "fred")
	currentModel, err := s.store.CurrentModel(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(currentModel, tc.Equals, "fred/fredmodel")
}

func (s *BootstrapSuite) TestBootstrapAlreadyExists(c *tc.C) {
	const controllerName = "devcontroller"
	s.patchVersion(c)

	cmaCtx := controllerModelAccountParams{
		controller: "devcontroller",
		model:      "fred/fredmodel",
		user:       "fred",
	}
	s.writeControllerModelAccountInfo(c, &cmaCtx)

	_, err := s.runIAASBootstrap(c, "dummy", controllerName, "--auto-upgrade")
	c.Assert(err, tc.ErrorIs, errors.AlreadyExists)
	c.Assert(err, tc.ErrorMatches, fmt.Sprintf(`controller %q already exists`, controllerName))
	currentController := s.store.CurrentControllerName
	c.Assert(currentController, tc.Equals, "devcontroller")
	accountDetails, err := s.store.AccountDetails(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(accountDetails.User, tc.Equals, "fred")
	currentModel, err := s.store.CurrentModel(currentController)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(currentModel, tc.Equals, "fred/fredmodel")
}

func (s *BootstrapSuite) TestInvalidLocalSource(c *tc.C) {
	s.PatchValue(&jujuversion.Current, semversion.MustParse("1.2.0"))
	s.PatchValue(&envtools.BundleTools,
		func(bool, io.Writer, func(localBinaryVersion semversion.Number) semversion.Number) (semversion.Binary, semversion.Number, bool, string, error) {
			return semversion.Binary{}, semversion.Number{}, false, "", errors.New("no agent binaries for you")
		},
	)
	s.PatchValue(&envtools.DefaultBaseURL, c.MkDir())
	resetJujuXDGDataHome(c)

	// Bootstrap the controller with an invalid source.
	// The command will look for prepackaged agent binaries
	// in the source, and then fall back to building.
	ctx, err := s.runIAASBootstrap(
		c,
		"--metadata-source", c.MkDir(),
		"dummy", "devcontroller",
	)
	c.Check(err, tc.Equals, cmd.ErrSilent)

	stderr := cmdtesting.Stderr(ctx)
	c.Check(stderr, tc.Matches,
		"(?s)Creating Juju controller \"devcontroller\" on dummy/dummy\n"+
			".*"+
			"Building local Juju agent binary version 1.2.0 for amd64 \\(anchored to controller snap\\)\n",
	)

	mc := tc.NewMultiChecker()
	mc.AddExpr(`_.Level`, tc.Equals, tc.ExpectedValue)
	mc.AddExpr(`_.Message`, tc.Matches, tc.ExpectedValue)
	mc.AddExpr(`_._`, tc.Ignore)
	c.Check(s.tw.Log(), tc.OrderedRight[[]loggo.Entry](mc), []loggo.Entry{{
		Level:   loggo.ERROR,
		Message: "failed to bootstrap model: cannot package bootstrap agent binary: no agent binaries for you",
	}})
}

// createImageMetadata creates some image metadata in a local directory.
func createImageMetadata(c *tc.C) (string, []*imagemetadata.ImageMetadata) {
	// Generate some image metadata.
	im := []*imagemetadata.ImageMetadata{
		{
			Id:         "1234",
			Arch:       "amd64",
			Version:    "16.04",
			RegionName: "region",
			Endpoint:   "endpoint",
		},
	}
	cloudSpec := &simplestreams.CloudSpec{
		Region:   "region",
		Endpoint: "endpoint",
	}
	sourceDir := c.MkDir()
	sourceStor, err := filestorage.NewFileStorageWriter(sourceDir)
	c.Assert(err, tc.ErrorIsNil)
	ss := simplestreams.NewSimpleStreams(sstesting.TestDataSourceFactory())
	base := corebase.MustParseBaseFromString("ubuntu@22.04")
	err = imagemetadata.MergeAndWriteMetadata(c.Context(), ss, base, im, cloudSpec, sourceStor)
	c.Assert(err, tc.ErrorIsNil)
	return sourceDir, im
}

func (s *BootstrapSuite) TestBootstrapCalledWithMetadataDir(c *tc.C) {
	sourceDir, _ := createImageMetadata(c)
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(
		c,
		"--metadata-source", sourceDir, "--constraints", "mem=4G",
		"dummy-cloud/region-1", "devcontroller",
		"--config", "default-base=ubuntu@22.04",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.MetadataDir, tc.Equals, sourceDir)
}

func (s *BootstrapSuite) TestBootstrapCalledWitBase(c *tc.C) {
	sourceDir, _ := createImageMetadata(c)
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	_, err := s.runIAASBootstrap(
		c,
		"--metadata-source", sourceDir, "--constraints", "mem=4G",
		"dummy-cloud/region-1", "devcontroller",
		"--config", "default-base=ubuntu@22.04",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.MetadataDir, tc.Equals, sourceDir)
}

func (s *BootstrapSuite) checkBootstrapWithVersion(c *tc.C, vers string) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	num := jujuversion.Current
	num.Major = 2
	num.Minor = 3
	s.PatchValue(&jujuversion.Current, num)
	// With the mandatory --build-agent for all IAAS bootstraps,
	// --agent-version and --build-agent are mutually exclusive in Init.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy-cloud/region-1", "devcontroller",
		"--config", "default-base=ubuntu@22.04",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"--agent-version", vers,
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --build-agent can't be used together`)
}

func (s *BootstrapSuite) TestBootstrapWithVersionNumber(c *tc.C) {
	s.checkBootstrapWithVersion(c, "2.3.4")
}

func (s *BootstrapSuite) TestBootstrapWithBinaryVersionNumber(c *tc.C) {
	s.checkBootstrapWithVersion(c, "2.3.4-jammy-ppc64")
}

func (s *BootstrapSuite) checkBootstrapBaseWithVersion(c *tc.C, vers string) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	num := jujuversion.Current
	num.Major = 2
	num.Minor = 3
	s.PatchValue(&jujuversion.Current, num)
	// With the mandatory --build-agent for all IAAS bootstraps,
	// --agent-version and --build-agent are mutually exclusive in Init.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy-cloud/region-1", "devcontroller",
		"--config", "default-base=ubuntu@22.04",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"--agent-version", vers,
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --build-agent can't be used together`)
}

func (s *BootstrapSuite) TestBootstrapBaseWithVersionNumber(c *tc.C) {
	s.checkBootstrapBaseWithVersion(c, "2.3.4")
}

func (s *BootstrapSuite) TestBootstrapBaseWithBinaryVersionNumber(c *tc.C) {
	s.checkBootstrapBaseWithVersion(c, "2.3.4-jammy-ppc64")
}

func (s *BootstrapSuite) TestBootstrapWithAutoUpgrade(c *tc.C) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(
		c,
		"--auto-upgrade",
		"dummy-cloud/region-1", "devcontroller",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.AgentVersion, tc.IsNil)
}

func (s *BootstrapSuite) TestAutoSyncLocalSource(c *tc.C) {
	sourceDir := createToolsSource(c, vAll)
	s.PatchValue(&jujuversion.Current, semversion.MustParse("1.2.0"))
	// Patch BundleTools since --build-agent triggers the local build path.
	s.PatchValue(&envtools.BundleTools, toolstesting.GetMockBundleTools(semversion.MustParse("1.2.0")))
	resetJujuXDGDataHome(c)

	// Bootstrap the controller with the valid source.
	// The bootstrapping has to show no error, because the tools
	// are automatically synchronized.
	_, err := s.runIAASBootstrap(
		c, "--metadata-source", sourceDir,
		"dummy-cloud/region-1", "devcontroller", "--config", "default-base=ubuntu@20.04",
	)
	c.Assert(err, tc.ErrorIsNil)

	bootstrapConfig, spec, cfg, err := modelcmd.NewGetBootstrapConfigParamsFunc(
		cmdtesting.Context(c), s.store, environs.GlobalProviderRegistry(),
	)("devcontroller")
	c.Assert(err, tc.ErrorIsNil)
	provider, err := environs.Provider(bootstrapConfig.CloudType)
	c.Assert(err, tc.ErrorIsNil)
	err = provider.ValidateCloud(c.Context(), *spec)
	c.Assert(err, tc.ErrorIsNil)

	env, err := environs.New(c.Context(), environs.OpenParams{
		Cloud:  *spec,
		Config: cfg,
	}, environs.NoopCredentialInvalidator())
	c.Assert(err, tc.ErrorIsNil)
	err = env.PrepareForBootstrap(envtesting.BootstrapContext(c.Context(), c), "controller-1")
	c.Assert(err, tc.ErrorIsNil)

	// Now check the available tools which are the 1.2.0 envtools.
	checkTools(c, env, v120All)
}

func (s *BootstrapSuite) TestInteractiveBootstrap(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	s.patchSnapInfo(c)

	command := s.newBootstrapCommand()
	err := cmdtesting.InitCommand(command, []string{"--controller-snap-path", s.controllerSnapPath, "--build-agent"})
	c.Assert(err, tc.ErrorIsNil)
	ctx := cmdtesting.Context(c)
	out := bytes.Buffer{}
	ctx.Stdin = strings.NewReader(`
dummy-cloud
region-1
my-dummy-cloud
`[1:])
	ctx.Stdout = &out
	err = command.Run(ctx)
	if err != nil {
		c.Logf("%s", out.String())
	}
	c.Assert(err, tc.ErrorIsNil)

	name := s.store.CurrentControllerName
	c.Assert(name, tc.Equals, "my-dummy-cloud")
	controller := s.store.Controllers[name]
	c.Assert(controller.Cloud, tc.Equals, "dummy-cloud")
	c.Assert(controller.CloudRegion, tc.Equals, "region-1")
}

func (s *BootstrapSuite) setupAutoUploadTest(c tc.LikeC, vers, _ string) {
	patchedVersion := semversion.MustParse(vers)
	s.PatchValue(&envtools.BundleTools, toolstesting.GetMockBundleTools(patchedVersion))
	sourceDir := createToolsSource(c, vAll)
	s.PatchValue(&envtools.DefaultBaseURL, sourceDir)

	// Change the tools location to be the test location and also
	// the version and ensure their later restoring.
	// Set the current version to be something for which there are no tools
	// so we can test that an upload is forced.
	s.PatchValue(&jujuversion.Current, semversion.MustParse(vers))

	// Create home with dummy provider and remove all
	// of its envtools.
	resetJujuXDGDataHome(c)
}

func (s *BootstrapSuite) TestAutoUploadAfterFailedSync(c *tc.C) {
	s.setupAutoUploadTest(c, "1.7.3", "focal")
	s.patchSnapInfo(c)
	// Run command and check for that upload has been run for tools matching
	// the current juju version.
	opc, errc := runCommandWithDummyProvider(
		cmdtesting.Context(c), s.newBootstrapCommand(),
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"dummy-cloud/region-1", "devcontroller",
		"--config", "default-base=ubuntu@20.04",
		"--auto-upgrade",
	)
	select {
	case err := <-errc:
		c.Assert(err, tc.ErrorIsNil)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}
	c.Check((<-opc).(dummy.OpBootstrap).Env, tc.Equals, bootstrap.ControllerModelName)
	icfg := (<-opc).(dummy.OpFinalizeBootstrap).InstanceConfig
	c.Assert(icfg, tc.NotNil)
	c.Assert(icfg.AgentVersion().String(), tc.Equals, "1.7.3-ubuntu-"+arch.HostArch())
}

func (s *BootstrapSuite) TestMissingToolsError(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")

	// With mandatory --build-agent for IAAS, --agent-version and --build-agent
	// are mutually exclusive in Init.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy-cloud/region-1", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"--config", "default-base=ubuntu@22.04", "--agent-version=1.8.4",
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --build-agent can't be used together`)
}

func (s *BootstrapSuite) TestMissingToolsUploadFailedError(c *tc.C) {
	s.setupAutoUploadTest(c, "1.7.3", "jammy")

	// With mandatory --build-agent for IAAS, --agent-version and --build-agent
	// are mutually exclusive in Init.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy-cloud/region-1", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"--config", "default-base=ubuntu@22.04",
		"--config", "agent-stream=proposed",
		"--auto-upgrade", "--agent-version=1.7.3",
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --build-agent can't be used together`)
}

func (s *BootstrapSuite) TestBootstrapDestroy(c *tc.C) {
	s.setupAutoUploadTest(c, "1.7.3", "jammy")
	s.patchSnapInfo(c)

	opc, errc := runCommandWithDummyProvider(
		cmdtesting.Context(c), s.newBootstrapCommand(),
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"dummy-cloud/region-1", "devcontroller",
		"--config", "broken=Bootstrap Destroy",
		"--auto-upgrade",
	)
	select {
	case err := <-errc:
		c.Assert(err, tc.Equals, cmd.ErrSilent)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}

	var opDestroy *dummy.OpDestroy
	for opDestroy == nil {
		select {
		case op := <-opc:
			switch op := op.(type) {
			case dummy.OpDestroy:
				opDestroy = &op
			}
		default:
			c.Error("expected call to env.Destroy")
			return
		}
	}
	c.Assert(opDestroy.Error, tc.ErrorMatches, "dummy.Destroy is broken")

	mc := tc.NewMultiChecker()
	mc.AddExpr(`_.Level`, tc.Equals, tc.ExpectedValue)
	mc.AddExpr(`_.Message`, tc.Matches, tc.ExpectedValue)
	mc.AddExpr(`_._`, tc.Ignore)
	c.Check(s.tw.Log(), tc.OrderedRight[[]loggo.Entry](mc), []loggo.Entry{
		{Level: loggo.ERROR, Message: "failed to bootstrap model: dummy.Bootstrap is broken"},
		{Level: loggo.DEBUG, Message: "(?m).*error details.*"},
		{Level: loggo.DEBUG, Message: "cleaning up after failed bootstrap"},
		{Level: loggo.ERROR, Message: "error cleaning up: dummy.Destroy is broken"},
	})
}

func (s *BootstrapSuite) TestBootstrapKeepBroken(c *tc.C) {
	s.setupAutoUploadTest(c, "1.7.3", "jammy")
	s.patchSnapInfo(c)

	ctx := cmdtesting.Context(c)
	opc, errc := runCommandWithDummyProvider(ctx, s.newBootstrapCommand(),
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
		"--build-agent",
		"--keep-broken",
		"dummy-cloud/region-1", "devcontroller",
		"--config", "broken=Bootstrap Destroy",
		"--auto-upgrade",
	)
	select {
	case err := <-errc:
		c.Assert(err, tc.ErrorMatches, "failed to bootstrap model: dummy.Bootstrap is broken")
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}
	done := false
	for !done {
		select {
		case op, ok := <-opc:
			if !ok {
				done = true
				break
			}
			switch op.(type) {
			case dummy.OpDestroy:
				c.Error("unexpected call to env.Destroy")
				break
			}
		default:
			break
		}
	}
	stderr := strings.Replace(cmdtesting.Stderr(ctx), "\n", " ", -1)
	c.Assert(stderr, tc.Matches, `.*See .*juju kill\-controller.*`)
}

func (s *BootstrapSuite) TestBootstrapUnknownCloudOrProvider(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "no-such-provider", "ctrl")
	c.Assert(err, tc.ErrorMatches, `unknown cloud "no-such-provider", please try "juju update-public-clouds"`)
}

func (s *BootstrapSuite) TestBootstrapProviderNoRegionDetection(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "no-cloud-region-detection", "ctrl")
	c.Assert(err, tc.ErrorMatches, `unknown cloud "no-cloud-region-detection", please try "juju update-public-clouds"`)
}

func (s *BootstrapSuite) TestBootstrapProviderNoRegions(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "focal")
	ctx, err := s.runIAASBootstrap(
		c, "no-cloud-regions", "ctrl",
		"--config", "default-base=ubuntu@20.04",
	)
	c.Check(cmdtesting.Stderr(ctx), tc.Matches, "Creating Juju controller \"ctrl\" on no-cloud-regions(.|\n)*")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *BootstrapSuite) TestBootstrapCloudNoRegions(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	ctx, err := s.runIAASBootstrap(
		c, "dummy-cloud-without-regions", "ctrl",
		"--config", "default-base=ubuntu@20.04",
	)
	c.Check(cmdtesting.Stderr(ctx), tc.Matches, "Creating Juju controller \"ctrl\" on dummy-cloud-without-regions(.|\n)*")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *BootstrapSuite) TestBootstrapCloudNoRegionsOneSpecified(c *tc.C) {
	resetJujuXDGDataHome(c)
	ctx, err := cmdtesting.RunCommand(
		c, s.newBootstrapCommand(), "dummy-cloud-without-regions/my-region", "ctrl",
		"--config", "default-base=ubuntu@22.04",
	)
	c.Check(cmdtesting.Stderr(ctx), tc.Equals, "")
	c.Assert(err, tc.ErrorMatches, `region "my-region" for cloud "dummy-cloud-without-regions" not valid`)
}

func (s *BootstrapSuite) TestBootstrapProviderNoCredentials(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "no-credentials", "ctrl")
	c.Assert(err, tc.ErrorMatches, "detecting credentials for \"no-credentials\" cloud provider: credentials not found\nSee `juju add-credential no-credentials --help` for instructions")
}

func (s *BootstrapSuite) TestBootstrapProviderManyDetectedCredentials(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "many-credentials", "ctrl")
	c.Assert(err, tc.ErrorMatches, ambiguousDetectedCredentialError.Error())
}

func (s *BootstrapSuite) TestBootstrapWithDeprecatedBase(c *tc.C) {
	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	_, err := s.runIAASBootstrap(
		c, "dummy-cloud-without-regions", "ctrl",
		"--config", "default-base=ubuntu@18.04",
	)
	c.Assert(err, tc.ErrorMatches, `base "ubuntu@18.04" not supported`)
}

func (s *BootstrapSuite) TestBootstrapBaseWithNoBootstrapSeriesUsesFallbackButStillFails(c *tc.C) {
	s.patchVersion(c)
	_, err := s.runIAASBootstrap(
		c, "no-cloud-regions", "ctrl", "--config", "default-base=spock",
	)
	c.Assert(err, tc.ErrorMatches, `invalid default base "spock": expected base string to contain os and channel separated by '@'`)
}

func (s *BootstrapSuite) TestBootstrapBaseWithBootstrapSeriesDoesNotUseFallbackButStillFails(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(
		c, s.newBootstrapCommand(), "no-cloud-regions", "ctrl",
		"--bootstrap-base", "spock",
		"--config", "default-base=kirk",
	)
	c.Assert(err, tc.ErrorMatches, `base "spock" not valid`)
}

func (s *BootstrapSuite) TestBootstrapProviderFileCredential(c *tc.C) {
	dummyProvider, err := environs.Provider("dummy")
	c.Assert(err, tc.ErrorIsNil)

	tmpFile, err := os.CreateTemp("", "juju-bootstrap-test")
	c.Assert(err, tc.ErrorIsNil)
	defer func() {
		_ = tmpFile.Close()
		err := os.Remove(tmpFile.Name())
		c.Assert(err, tc.ErrorIsNil)
	}()

	contents := []byte("{something: special}\n")
	err = os.WriteFile(tmpFile.Name(), contents, 0644)
	c.Assert(err, tc.ErrorIsNil)

	unfinalizedCredential := cloud.NewEmptyCredential()
	finalizedCredential := cloud.NewEmptyCredential()
	fp := fileCredentialProvider{
		dummyProvider.(environs.CloudEnvironProvider),
		tmpFile.Name(),
		&unfinalizedCredential,
		&finalizedCredential}
	environs.RegisterProvider("file-credentials", fp)

	s.setupAutoUploadTest(c, "1.8.3", "focal")
	_, err = s.runIAASBootstrap(
		c, "file-credentials", "ctrl",
		"--config", "default-base=ubuntu@20.04",
	)
	c.Assert(err, tc.ErrorIsNil)

	// When credentials are "finalized" any credential attribute indicated
	// to be a file path is replaced by that file's contents. Here we check to see
	// that the state of the credential under test before finalization is
	// indeed the file path itself and that the state of the credential
	// after finalization is the contents of that file.
	c.Assert(unfinalizedCredential.Attributes()["file"], tc.Equals, tmpFile.Name())
	c.Assert(finalizedCredential.Attributes()["file"], tc.Equals, string(contents))
}

func (s *BootstrapSuite) TestBootstrapProviderDetectRegionsInvalid(c *tc.C) {
	s.patchVersion(c)
	ctx, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "dummy/not-dummy", "ctrl")
	c.Assert(err, tc.ErrorMatches, `region "not-dummy" for cloud "dummy" not valid`)
	stderr := strings.Replace(cmdtesting.Stderr(ctx), "\n", "", -1)
	c.Assert(stderr, tc.Matches, `Available cloud region is dummy`)
}

func (s *BootstrapSuite) TestBootstrapProviderManyCredentialsCloudNoAuthTypes(c *tc.C) {
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	s.store.Credentials = map[string]cloud.CloudCredential{
		"many-credentials-no-auth-types": {
			AuthCredentials: map[string]cloud.Credential{"one": cloud.NewCredential("one", nil)},
		},
	}
	_, err := s.runIAASBootstrap(c,
		"many-credentials-no-auth-types", "ctrl",
		"--credential", "one",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.Cloud.AuthTypes, tc.SameContents, cloud.AuthTypes{"one", "two"})
}

func (s *BootstrapSuite) TestManyAvailableCredentialsNoneSpecified(c *tc.C) {
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	s.store.Credentials = map[string]cloud.CloudCredential{
		"dummy": {
			AuthCredentials: map[string]cloud.Credential{
				"one": cloud.NewCredential("one", nil),
				"two": cloud.NewCredential("two", nil),
			},
		},
	}
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "dummy", "ctrl")
	c.Assert(err, tc.NotNil)
	msg := strings.Replace(err.Error(), "\n", "", -1)
	c.Assert(msg, tc.Matches, "more than one credential is available.*")
}

func (s *BootstrapSuite) TestBootstrapProviderDetectCloud(c *tc.C) {
	resetJujuXDGDataHome(c)

	dummyProvider, err := environs.Provider("dummy")
	c.Assert(err, tc.ErrorIsNil)

	var bootstrapFuncs fakeBootstrapFuncs
	bootstrapFuncs.newCloudDetector = func(p environs.EnvironProvider) (environs.CloudDetector, bool) {
		if p != dummyProvider {
			return nil, false
		}
		return cloudDetectorFunc(func() ([]cloud.Cloud, error) {
			return []cloud.Cloud{{
				Name:      "bruce",
				Type:      "dummy",
				AuthTypes: []cloud.AuthType{cloud.EmptyAuthType},
				Regions:   []cloud.Region{{Name: "gazza", Endpoint: "endpoint"}},
			}}, nil
		}), true
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	_, err = s.runIAASBootstrap(c, "bruce", "ctrl")
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.CloudRegion, tc.Equals, "gazza")
	c.Assert(bootstrapFuncs.args.CloudCredentialName, tc.Equals, "default")
	c.Assert(bootstrapFuncs.args.Cloud, tc.DeepEquals, cloud.Cloud{
		Name:      "bruce",
		Type:      "dummy",
		AuthTypes: []cloud.AuthType{cloud.EmptyAuthType},
		Regions:   []cloud.Region{{Name: "gazza", Endpoint: "endpoint"}},
	})
}

func (s *BootstrapSuite) TestBootstrapProviderDetectRegions(c *tc.C) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	bootstrapFuncs.cloudRegionDetector = cloudRegionDetectorFunc(func() ([]cloud.Region, error) {
		return []cloud.Region{{Name: "bruce", Endpoint: "endpoint"}}, nil
	})
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	_, err := s.runIAASBootstrap(c, "dummy", "ctrl")
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.CloudRegion, tc.Equals, "bruce")
	c.Assert(bootstrapFuncs.args.CloudCredentialName, tc.Equals, "default")
	sort.Sort(bootstrapFuncs.args.Cloud.AuthTypes)
	c.Assert(bootstrapFuncs.args.Cloud, tc.DeepEquals, cloud.Cloud{
		Name:      "dummy",
		Type:      "dummy",
		AuthTypes: []cloud.AuthType{cloud.EmptyAuthType, cloud.UserPassAuthType},
		Regions:   []cloud.Region{{Name: "bruce", Endpoint: "endpoint"}},
	})
}

func (s *BootstrapSuite) TestBootstrapProviderDetectNoRegions(c *tc.C) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	bootstrapFuncs.cloudRegionDetector = cloudRegionDetectorFunc(func() ([]cloud.Region, error) {
		return nil, errors.NotFoundf("regions")
	})
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	_, err := s.runIAASBootstrap(c, "dummy", "ctrl")
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.CloudRegion, tc.Equals, "")
	sort.Sort(bootstrapFuncs.args.Cloud.AuthTypes)
	c.Assert(bootstrapFuncs.args.Cloud, tc.DeepEquals, cloud.Cloud{
		Name:      "dummy",
		Type:      "dummy",
		AuthTypes: []cloud.AuthType{cloud.EmptyAuthType, cloud.UserPassAuthType},
	})
}

func (s *BootstrapSuite) TestBootstrapProviderFinalizeCloud(c *tc.C) {
	resetJujuXDGDataHome(c)

	var bootstrapFuncs fakeBootstrapFuncs
	bootstrapFuncs.cloudFinalizer = cloudFinalizerFunc(func(ctx environs.FinalizeCloudContext, in cloud.Cloud) (cloud.Cloud, error) {
		c.Assert(in, tc.DeepEquals, cloud.Cloud{
			Name:      "dummy",
			Type:      "dummy",
			AuthTypes: []cloud.AuthType{"empty", "userpass"},
		})
		in.Name = "override"
		return in, nil
	})
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})

	s.patchVersion(c)
	_, err := s.runIAASBootstrap(c, "dummy", "ctrl")
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.Cloud, tc.DeepEquals, cloud.Cloud{
		Name:      "override",
		Type:      "dummy",
		AuthTypes: []cloud.AuthType{"empty", "userpass"},
	})
}

func (s *BootstrapSuite) TestBootstrapProviderCaseInsensitiveRegionCheck(c *tc.C) {
	s.patchVersion(c)

	var prepareParams bootstrap.PrepareParams
	s.PatchValue(&bootstrapPrepareController, func(
		_ bool,
		ctx environs.BootstrapContext,
		stor jujuclient.ClientStore,
		params bootstrap.PrepareParams,
	) (environs.BootstrapEnviron, error) {
		prepareParams = params
		return nil, errors.New("mock-prepare")
	})

	_, err := s.runIAASBootstrap(c, "dummy/DUMMY", "ctrl")
	c.Assert(err, tc.ErrorMatches, "mock-prepare")
	c.Assert(prepareParams.Cloud.Region, tc.Equals, "dummy")
}

func (s *BootstrapSuite) TestBootstrapConfigFile(c *tc.C) {
	tmpdir := c.MkDir()
	configFile := filepath.Join(tmpdir, "config.yaml")
	err := os.WriteFile(configFile, []byte("secret: 666\n"), 0644)
	c.Assert(err, tc.ErrorIsNil)

	s.patchVersion(c)
	_, err = cmdtesting.RunCommand(
		c, s.newBootstrapCommand(), "dummy", "ctrl",
		"--config", configFile,
	)
	c.Assert(err, tc.ErrorMatches, `invalid attribute value\(s\) for dummy cloud: secret: expected string, got int.*`)
}

func (s *BootstrapSuite) TestBootstrapMultipleConfigFiles(c *tc.C) {
	tmpdir := c.MkDir()
	configFile1 := filepath.Join(tmpdir, "config-1.yaml")
	err := os.WriteFile(configFile1, []byte(
		"controller: not-a-bool\nbroken: Bootstrap\n",
	), 0644)
	c.Assert(err, tc.ErrorIsNil)
	configFile2 := filepath.Join(tmpdir, "config-2.yaml")
	err = os.WriteFile(configFile2, []byte(
		"controller: false\n",
	), 0644)
	c.Assert(err, tc.ErrorIsNil)

	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	_, err = s.runIAASBootstrap(
		c, "dummy", "ctrl",
		"--auto-upgrade",
		// the second config file should replace attributes
		// with the same name from the first, but leave the
		// others alone.
		"--config", configFile1,
		"--config", configFile2,
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)

	mc := tc.NewMultiChecker()
	mc.AddExpr(`_.Level`, tc.Equals, tc.ExpectedValue)
	mc.AddExpr(`_.Message`, tc.Matches, tc.ExpectedValue)
	mc.AddExpr(`_._`, tc.Ignore)
	c.Check(s.tw.Log(), tc.OrderedRight[[]loggo.Entry](mc), []loggo.Entry{
		{Level: loggo.ERROR, Message: "failed to bootstrap model: dummy.Bootstrap is broken"},
	})
}

func (s *BootstrapSuite) TestBootstrapConfigFileAndAdHoc(c *tc.C) {
	tmpdir := c.MkDir()
	configFile := filepath.Join(tmpdir, "config.yaml")
	err := os.WriteFile(configFile, []byte("controller: not-a-bool\n"), 0644)
	c.Assert(err, tc.ErrorIsNil)

	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	_, err = s.runIAASBootstrap(
		c, "dummy", "ctrl",
		"--auto-upgrade",
		// Configuration specified on the command line overrides
		// anything specified in files, no matter what the order.
		"--config", "controller=false",
		"--config", configFile,
	)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *BootstrapSuite) TestBootstrapAutocertDNSNameDefaultPort(c *tc.C) {
	s.patchVersion(c)
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(
		c, "dummy", "ctrl",
		"--config", "autocert-dns-name=foo.example",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(bootstrapFuncs.args.ControllerConfig.APIPort(), tc.Equals, 443)
}

// TestBootstrapAPIPortNotConfigurable checks that the API port can't be set at
// bootstrap, with or without autocert, as it can't be changed afterwards.
func (s *BootstrapSuite) TestBootstrapAPIPortNotConfigurable(c *tc.C) {
	s.patchVersion(c)
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	for _, args := range [][]string{
		{"--config", "api-port=12345"},
		{"--config", "autocert-dns-name=foo.example", "--config", "api-port=12345"},
	} {
		_, err := cmdtesting.RunCommand(
			c, s.newBootstrapCommand(), append([]string{"dummy", "ctrl"}, args...)...,
		)
		c.Check(err, tc.ErrorMatches, `"api-port" is not a user configurable item.*`, tc.Commentf("args %v", args))
	}
}

func (s *BootstrapSuite) TestBootstrapCloudConfigAndAdHoc(c *tc.C) {
	s.patchVersion(c)
	_, err := cmdtesting.RunCommand(
		c, s.newBootstrapCommand(), "dummy-cloud-with-config", "ctrl",
		"--auto-upgrade",
		// Configuration specified on the command line overrides
		// anything specified in files, no matter what the order.
		"--config", "somebool=not-a-bool",
	)
	c.Assert(err, tc.ErrorMatches, `invalid attribute value\(s\) for dummy cloud: somebool: expected bool, got .*`)
}

func (s *BootstrapSuite) TestBootstrapPrintClouds(c *tc.C) {
	resetJujuXDGDataHome(c)
	s.store.Credentials = map[string]cloud.CloudCredential{
		"aws": {
			DefaultRegion: "us-west-1",
			AuthCredentials: map[string]cloud.Credential{
				"fred": {},
				"mary": {},
			},
		},
		"dummy-cloud": {
			DefaultRegion: "home",
			AuthCredentials: map[string]cloud.Credential{
				"joe": {},
			},
		},
	}
	defer func() {
		s.store = jujuclient.NewMemStore()
	}()

	ctx, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "--clouds")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stdout(ctx), tc.Matches, `
You can bootstrap on these clouds. See '--regions <cloud>' for all regions.
Cloud                            Credentials  Default Region
aws                              fred         us-west-1
                                 mary         
aws-china                                     
aws-gov                                       
azure                                         
azure-china                                   
google                                        
oracle                                        
?(localhost\s+)?(microk8s\s+)?
dummy-cloud                      joe          home
dummy-cloud-dummy-region-config               
dummy-cloud-with-config                       
dummy-cloud-with-region-config                
dummy-cloud-without-regions                   
many-credentials-no-auth-types                

You will need to have a credential if you want to bootstrap on a cloud, see
'juju autoload-credentials' and 'juju add-credential'. The first credential
listed is the default. Add more clouds with 'juju add-cloud'.
`[1:])
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "")
}

func (s *BootstrapSuite) TestBootstrapPrintCloudsInvalidCredential(c *tc.C) {
	resetJujuXDGDataHome(c)
	store := jujuclienttesting.NewStubStore()
	store.CredentialForCloudFunc = func(cloudName string) (*cloud.CloudCredential, error) {
		if cloudName == "dummy-cloud" {
			return nil, errors.Errorf("expected error")
		}
		if cloudName == "aws" {
			return &cloud.CloudCredential{
				DefaultRegion: "us-west-1",
				AuthCredentials: map[string]cloud.Credential{
					"fred": {},
					"mary": {},
				},
			}, nil
		}
		return nil, errors.NotFoundf("credentials for cloud %s", cloudName)
	}

	command := s.bootstrapCmd
	command.SetClientStore(store)

	var logWriter loggo.TestWriter
	writerName := "TestBootstrapPrintCloudsInvalidCredential"
	c.Assert(loggo.RegisterWriter(writerName, &logWriter), tc.ErrorIsNil)
	defer func() {
		_, _ = loggo.RemoveWriter(writerName)
		logWriter.Clear()
	}()

	ctx, err := cmdtesting.RunCommand(c, modelcmd.Wrap(&command), "--clouds")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stdout(ctx), tc.Matches, `
You can bootstrap on these clouds. See '--regions <cloud>' for all regions.
Cloud                            Credentials  Default Region
aws                              fred         us-west-1
                                 mary         
aws-china                                     
aws-gov                                       
azure                                         
azure-china                                   
google                                        
oracle                                        
?(localhost\s+)?(microk8s\s+)?
dummy-cloud-dummy-region-config               
dummy-cloud-with-config                       
dummy-cloud-with-region-config                
dummy-cloud-without-regions                   
many-credentials-no-auth-types                

You will need to have a credential if you want to bootstrap on a cloud, see
'juju autoload-credentials' and 'juju add-credential'. The first credential
listed is the default. Add more clouds with 'juju add-cloud'.
`[1:])

	mc := tc.NewMultiChecker()
	mc.AddExpr(`_.Level`, tc.Equals, tc.ExpectedValue)
	mc.AddExpr(`_.Message`, tc.Matches, tc.ExpectedValue)
	mc.AddExpr(`_._`, tc.Ignore)
	c.Check(logWriter.Log(), tc.OrderedRight[[]loggo.Entry](mc), []loggo.Entry{
		{
			Level:   loggo.WARNING,
			Message: `error loading credential for cloud dummy-cloud: expected error`,
		},
	})
}

func (s *BootstrapSuite) TestBootstrapPrintCloudRegions(c *tc.C) {
	resetJujuXDGDataHome(c)
	ctx, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "--regions", "aws")
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cmdtesting.Stdout(ctx), tc.DeepEquals, `
Showing regions for aws:
us-east-1
us-east-2
us-west-1
us-west-2
ca-central-1
mx-central-1
eu-west-1
eu-west-2
eu-west-3
eu-central-1
eu-central-2
eu-north-1
eu-south-1
eu-south-2
af-south-1
ap-east-1
ap-south-1
ap-south-2
ap-southeast-1
ap-southeast-2
ap-southeast-3
ap-southeast-4
ap-southeast-5
ap-southeast-7
ap-northeast-1
ap-northeast-2
ap-northeast-3
me-south-1
me-central-1
sa-east-1
il-central-1
`[1:])
}

func (s *BootstrapSuite) TestBootstrapInvalidRegion(c *tc.C) {
	resetJujuXDGDataHome(c)
	ctx, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "aws/eu-west")
	c.Assert(err, tc.ErrorMatches, `region "eu-west" for cloud "aws" not valid`)
	c.Assert(cmdtesting.Stderr(ctx), tc.Equals, "Available cloud regions are af-south-1, ap-east-1, ap-northeast-1, ap-northeast-2, ap-northeast-3, ap-south-1, ap-south-2, ap-southeast-1, ap-southeast-2, ap-southeast-3, ap-southeast-4, ap-southeast-5, ap-southeast-7, ca-central-1, eu-central-1, eu-central-2, eu-north-1, eu-south-1, eu-south-2, eu-west-1, eu-west-2, eu-west-3, il-central-1, me-central-1, me-south-1, mx-central-1, sa-east-1, us-east-1, us-east-2, us-west-1, us-west-2\n")
	c.Assert(cmdtesting.Stdout(ctx), tc.Equals, ``)
}

func (s *BootstrapSuite) TestBootstrapPrintCloudRegionsNoSuchCloud(c *tc.C) {
	resetJujuXDGDataHome(c)
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "--regions", "foo")
	c.Assert(err, tc.ErrorMatches, "cloud foo not found")
}

func (s *BootstrapSuite) TestBootstrapTestingOptions(c *tc.C) {
	s.PatchEnvironment("JUJU_AGENT_TESTING_OPTIONS", "foo=bar, hello = world")
	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})
	_, err := s.runIAASBootstrap(c,
		"dummy", "devcontroller",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(gotArgs.ExtraAgentValuesForTesting, tc.DeepEquals, map[string]string{"foo": "bar", "hello": "world"})
}

func (s *BootstrapSuite) TestBootstrapWithLocalControllerCharm(c *tc.C) {
	tmpDir := c.MkDir()
	controllerCharmDir := testcharms.Repo.CharmDir("juju-controller")
	controllerCharmPath := filepath.Join(tmpDir, "juju-controller.charm")
	err := controllerCharmDir.ArchiveToPath(controllerCharmPath)
	c.Assert(err, tc.ErrorIsNil)

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	_, err = s.runIAASBootstrap(c,
		"dummy", "devcontroller", "--controller-charm-path", controllerCharmPath,
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Assert(gotArgs.ControllerCharmPath, tc.DeepEquals, controllerCharmPath)
}

func (s *BootstrapSuite) TestBootstrapWithLocalControllerCharmFailsWithWrongCharm(c *tc.C) {
	tmpDir := c.MkDir()
	controllerCharmDir := testcharms.Repo.CharmDir("mysql")
	controllerCharmPath := filepath.Join(tmpDir, "juju-controller.charm")
	err := controllerCharmDir.ArchiveToPath(controllerCharmPath)
	c.Assert(err, tc.ErrorIsNil)

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller", "--controller-charm-path", controllerCharmPath,
	)
	c.Assert(err, tc.ErrorMatches, `--controller-charm-path ".*" is not a "juju-controller" charm`)
}

func (s *BootstrapSuite) TestBootstrapWithLocalControllerCharmFailsWithInvalidCharm(c *tc.C) {
	tmpDir := c.MkDir()
	controllerCharmPath := filepath.Join(tmpDir, "juju-controller.charm")
	err := os.WriteFile(controllerCharmPath, []byte("invalid"), 0644)
	c.Assert(err, tc.ErrorIsNil)

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller", "--controller-charm-path", controllerCharmPath,
	)
	c.Assert(err, tc.ErrorMatches, `--controller-charm-path .* is not a valid charm: .*`)
}

func (s *BootstrapSuite) TestBootstrapWithLocalControllerCharmFailsWithDir(c *tc.C) {
	controllerDirPath := testcharms.Repo.CharmDir("juju-controller").Path

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller", "--controller-charm-path", controllerDirPath,
	)
	c.Assert(err, tc.ErrorMatches, `.* is a directory`)
}

func (s *BootstrapSuite) TestBootstrapWithLocalControllerCharmFailsWithNonexistant(c *tc.C) {
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller", "--controller-charm-path", "/invalid/path.charm",
	)
	c.Assert(err, tc.ErrorMatches, `problem with --controller-charm-path: .* /invalid/path.charm: .*`)
}

func (s *BootstrapSuite) TestBootstrapInvalidControllerCharmChannel(c *tc.C) {
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), "--controller-charm-channel", "3.0/foo")
	c.Assert(err, tc.ErrorMatches, `controller charm channel "3.0/foo" not valid`)
}

// TestBootstrapControllerSnapFlagValidation verifies the validation behaviour
// of snap-related flags.
//   - An unreadable --controller-snap-path fails in Run() (after cloud type is
//     resolved), not in Init().
//   - An unreadable --controller-snap-assert-path fails in Init() because it
//     does not require cloud type knowledge.
func (s *BootstrapSuite) TestBootstrapControllerSnapFlagValidation(c *tc.C) {
	s.patchVersion(c)

	// Unreadable snap path: fails in Run() after cloud type is resolved.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", "/invalid/snap.path",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-path "/invalid/snap.path" cannot be read: .*`)

	// Unreadable assert path: fails in Init() before cloud type is resolved.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"--controller-snap-assert-path", "/invalid/snap.assert",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-assert-path "/invalid/snap.assert" cannot be read: .*`)
}

// TestBootstrapControllerSnapOptionalFlagsAvailable verifies that the optional
// snap flags (assert-path, channel, revision) are available on the bootstrap
// command without a feature flag. The flags are accepted but not required for
// the current local-snap path.
func (s *BootstrapSuite) TestBootstrapControllerSnapOptionalFlagsAvailable(c *tc.C) {
	// Each flag should be accepted by the parser without
	// "option provided but not defined" errors.
	tests := []struct {
		name string
		args []string
	}{{
		name: "controller-snap-channel",
		// A valid channel; the command will fail later (e.g., for no local snap
		// path set for IAAS), but not with a flag-parse error.
		args: []string{"--controller-snap-channel", "4.0/stable"},
	}, {
		name: "controller-snap-assert-path",
		args: []string{"--controller-snap-assert-path", "/nonexistent.assert"},
	}, {
		name: "controller-snap-revision",
		args: []string{"--controller-snap-revision", "42"},
	}}

	for _, test := range tests {
		c.Run(test.name, func(t *testing.T) {
			c := &tc.TBC{TB: t}
			_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(), test.args...)
			// Must not fail with "option provided but not defined".
			if err != nil {
				c.Check(err.Error(), tc.Not(tc.Contains), "option provided but not defined")
			}
		})
	}
}

// TestBootstrapControllerSnapSourceModeContract verifies the mutually-exclusive
// source-mode and flag contract: a store mode (channel or revision) cannot be
// combined with a local snap path, an assertion path, or --build-snap, and
// channel and revision are mutually exclusive. Store modes force --build-agent
// and reject an explicit --agent-version/--auto-upgrade bypass.
func (s *BootstrapSuite) TestBootstrapControllerSnapSourceModeContract(c *tc.C) {
	s.patchVersion(c)

	snapPath := filepath.Join(c.MkDir(), "jujud.snap")
	c.Assert(os.WriteFile(snapPath, []byte("fake"), 0644), tc.ErrorIsNil)
	assertPath := filepath.Join(c.MkDir(), "jujud.assert")
	c.Assert(os.WriteFile(assertPath, []byte("fake"), 0644), tc.ErrorIsNil)

	// --controller-snap-path with a store channel is rejected.
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", snapPath,
		"--controller-snap-channel", "4.2/edge",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-path cannot be used with --controller-snap-channel or --controller-snap-revision`)

	// --controller-snap-channel with --controller-snap-revision is rejected.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-channel", "4.2/edge",
		"--controller-snap-revision", "42",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-channel and --controller-snap-revision cannot be used together`)

	// --controller-snap-assert-path with a store channel is rejected.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-assert-path", assertPath,
		"--controller-snap-channel", "4.2/edge",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-assert-path cannot be used with --controller-snap-channel or --controller-snap-revision`)

	// --controller-snap-assert-path with a store revision is rejected.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-assert-path", assertPath,
		"--controller-snap-revision", "42",
	)
	c.Assert(err, tc.ErrorMatches, `--controller-snap-assert-path cannot be used with --controller-snap-channel or --controller-snap-revision`)

	// --controller-snap-revision=0 is rejected.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-revision", "0",
	)
	c.Assert(err, tc.ErrorMatches, `controller snap revision "0" is not a positive integer.*`)
}

// TestBootstrapControllerSnapStoreModeRequiresBuildAgent verifies that a store
// source mode (channel or revision) forces --build-agent and rejects an
// explicit --agent-version bypass, so the locally built agent stays anchored to
// the snap's resolved version.
func (s *BootstrapSuite) TestBootstrapControllerSnapStoreModeRequiresBuildAgent(c *tc.C) {
	s.patchVersion(c)

	// A store channel with --agent-version is rejected (would bypass the
	// anchored-tools contract).
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-channel", "4.2/edge",
		"--agent-version", "2.99.0",
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --auto-upgrade cannot be used with a store-based controller snap; .*`)

	// A store channel with --auto-upgrade is rejected.
	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-channel", "4.2/edge",
		"--auto-upgrade",
	)
	c.Assert(err, tc.ErrorMatches, `--agent-version and --auto-upgrade cannot be used with a store-based controller snap; .*`)
}

// TestBootstrapControllerSnapPathAlwaysAvailable verifies that
// --controller-snap-path is always available without a feature flag.
func (s *BootstrapSuite) TestBootstrapControllerSnapPathAlwaysAvailable(c *tc.C) {
	s.patchVersion(c)

	// Running with a valid snap path should not fail due to flag absence.
	// It should proceed to bootstrap (and fail with the fakeBootstrapFuncs mock).
	var bootstrapFuncs fakeBootstrapFuncs
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &bootstrapFuncs
	})
	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
	)
	// err may be cmd.ErrSilent from the mock bootstrap, but must not be
	// "option provided but not defined: --controller-snap-path"
	if err != nil {
		c.Check(err.Error(), tc.Not(tc.Contains), "option provided but not defined")
	}
}

// TestBootstrapDefaultStoreMode verifies that an IAAS bootstrap with no snap
// source flag defaults to store channel mode: the snap is not built locally,
// --build-agent is forced, and the client resolves the snap from the store's
// default channel (ControllerSnapPath left empty).
func (s *BootstrapSuite) TestBootstrapDefaultStoreMode(c *tc.C) {
	s.patchVersion(c)

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	// BuildControllerSnap must not be called in store mode.
	s.PatchValue(&bootstrap.BuildControllerSnap, func(ctx context.Context, stdout, stderr io.Writer) (string, error) {
		c.Fatal("store mode must not build the controller snap locally")
		return "", nil
	})

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Check(gotArgs.ControllerSnapPath, tc.Equals, "")
	c.Check(gotArgs.ControllerSnapStoreMode, tc.Equals, true)
	c.Check(gotArgs.BuildAgent, tc.IsFalse)
}

// TestBootstrapExplicitBuildSnap verifies that an explicit --build-snap builds
// the controller snap locally and sets the resulting path, without relying on a
// store source.
func (s *BootstrapSuite) TestBootstrapExplicitBuildSnap(c *tc.C) {
	s.patchVersion(c)

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	tempSnapPath := filepath.Join(c.MkDir(), "jujud_4.0.0_amd64.snap")
	err := os.WriteFile(tempSnapPath, []byte("fake snap"), 0644)
	c.Assert(err, tc.ErrorIsNil)
	s.PatchValue(&bootstrap.BuildControllerSnap, func(ctx context.Context, stdout, stderr io.Writer) (string, error) {
		return tempSnapPath, nil
	})

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--build-snap",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Check(gotArgs.ControllerSnapPath, tc.Equals, tempSnapPath)
	c.Check(gotArgs.ControllerSnapStoreMode, tc.IsFalse)
	c.Check(gotArgs.BuildAgent, tc.IsFalse)
}

// TestBootstrapExplicitSnapPathBypassesImplicitBuild verifies that when
// --controller-snap-path is explicitly provided, the local path is used as-is
// (no store resolution, no local build).
func (s *BootstrapSuite) TestBootstrapExplicitSnapPathBypassesImplicitBuild(c *tc.C) {
	s.patchVersion(c)
	s.tw.Clear()

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Check(gotArgs.ControllerSnapPath, tc.Equals, s.controllerSnapPath)

	// Verify no implicit build WARNING was logged.
	for _, entry := range s.tw.Log() {
		c.Check(entry.Message, tc.Not(tc.Contains), "building controller snap and agent from local source")
	}
}

// TestBootstrapBuildSnapRejectedWithExplicitPath verifies that when both
// --build-snap and --controller-snap-path are provided, the combination is
// rejected because the artifact source must be unambiguous.
func (s *BootstrapSuite) TestBootstrapBuildSnapRejectedWithExplicitPath(c *tc.C) {
	s.patchVersion(c)

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--build-snap",
		"--controller-snap-path", s.controllerSnapPath,
		"--build-agent",
	)
	c.Assert(err, tc.ErrorMatches, `--build-snap and --controller-snap-path cannot be used together`)
}

// TestBootstrapIAASNoSnapSourceDefaultsToStore verifies that an IAAS bootstrap
// with no snap source flag no longer errors with "path required": it defaults
// to store mode and the store-mode path is used (BuildControllerSnap is never
// called).
func (s *BootstrapSuite) TestBootstrapIAASNoSnapSourceDefaultsToStore(c *tc.C) {
	s.patchVersion(c)

	// The implicit local build must not be triggered for a no-source
	// bootstrap; store mode is the default.
	s.PatchValue(&bootstrap.BuildControllerSnap, func(ctx context.Context, stdout, stderr io.Writer) (string, error) {
		c.Fatal("store mode must not build the controller snap locally")
		return "", nil
	})

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Check(gotArgs.ControllerSnapPath, tc.Equals, "")
	c.Check(gotArgs.ControllerSnapStoreMode, tc.Equals, true)
	c.Check(gotArgs.BuildAgent, tc.IsFalse)
}

// TestBootstrapDefaultStoreModeRejectsAgentVersion verifies that the default
// store mode (no explicit snap flags) rejects --agent-version and
// --auto-upgrade. Init's isStoreMode requires explicit channel/revision flags
// and does not fire for the default case; the rejection must occur in Run
// after the default store mode is determined.
func (s *BootstrapSuite) TestBootstrapDefaultStoreModeRejectsAgentVersion(c *tc.C) {
	s.patchVersion(c)

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--agent-version", "1.0.0",
	)
	c.Assert(err, tc.ErrorMatches,
		`--agent-version and --auto-upgrade cannot be used with a store-based controller snap.*`)

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--auto-upgrade",
	)
	c.Assert(err, tc.ErrorMatches,
		`--agent-version and --auto-upgrade cannot be used with a store-based controller snap.*`)
}

// TestBootstrapBuildSnapWithAssertPathNoSnapPath verifies that
// --controller-snap-assert-path requires --controller-snap-path when used
// with --build-snap without an explicit snap path.
func (s *BootstrapSuite) TestBootstrapBuildSnapWithAssertPathNoSnapPath(c *tc.C) {
	s.patchVersion(c)

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"--build-snap",
		"--controller-snap-assert-path", "/tmp/foo.assert",
	)
	c.Assert(err, tc.ErrorMatches,
		`--controller-snap-assert-path requires --controller-snap-path; it cannot be used with --build-snap`)
}

// TestBootstrapBuildSnapCAASNotSupported verifies that --build-snap is
// rejected before any bootstrap work when the target cloud is a Kubernetes
// (CAAS) cloud.
func (s *BootstrapSuite) TestBootstrapBuildSnapCAASNotSupported(c *tc.C) {
	// Patch getBootstrapFuncs so the real kubernetes provider's CloudFinalizer
	// (which shells out to microk8s/kubeconfig) is skipped. CloudIsCAAS keys
	// off the cloud type, so this does not affect the check under test.
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &fakeBootstrapFuncs{}
	})

	cloudsPath := cloud.JujuPersonalCloudsPath()
	err := os.WriteFile(cloudsPath, []byte(`
clouds:
    testk8s:
        type: kubernetes
`), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"testk8s", "devcontroller",
		"--build-snap",
	)
	c.Assert(err, tc.ErrorMatches, `--build-snap when bootstrapping a k8s controller not supported`)
}

// TestBootstrapControllerSnapCAASNotSupported verifies the broader CAAS
// guard at bootstrap.go:761-767 rejects every controller-snap flag for
// Kubernetes clouds, not just --build-snap. The guard fires after
// credential detection, so a credential must be registered for the
// test cloud.
func (s *BootstrapSuite) TestBootstrapControllerSnapCAASNotSupported(c *tc.C) {
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return &fakeBootstrapFuncs{}
	})

	cloudsPath := cloud.JujuPersonalCloudsPath()
	err := os.WriteFile(cloudsPath, []byte(`
clouds:
    testk8s:
        type: kubernetes
`), 0o644)
	c.Assert(err, tc.ErrorIsNil)

	s.store.Credentials = map[string]cloud.CloudCredential{
		"testk8s": {
			AuthCredentials: map[string]cloud.Credential{
				"one": cloud.NewCredential(cloud.UserPassAuthType, map[string]string{
					"username": "test",
					"password": "test",
				}),
			},
		},
	}

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"testk8s", "devcontroller",
		"--controller-snap-path", "/nonexistent/path",
	)
	c.Assert(err, tc.ErrorMatches, `controller-snap flags when bootstrapping a Kubernetes controller not supported`)

	_, err = cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"testk8s", "devcontroller",
		"--controller-snap-channel", "4.0/stable",
	)
	c.Assert(err, tc.ErrorMatches, `controller-snap flags when bootstrapping a Kubernetes controller not supported`)
}

// TestBootstrapIAASRequiresBuildAgent verifies that an IAAS bootstrap with
// --controller-snap-path but without --build-agent is allowed and passes the
// snap path correctly. The snap version is read from the file and used as the
// tool version anchor; BuildAgentTarball is invoked with build=false for the
// local-copy fallback when no packaged tools match.
func (s *BootstrapSuite) TestBootstrapIAASRequiresBuildAgent(c *tc.C) {
	s.patchVersion(c)

	var gotArgs bootstrap.BootstrapParams
	bootstrapFuncs := &fakeBootstrapFuncs{
		bootstrapF: func(_ environs.BootstrapContext, _ environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
			gotArgs = args
			return errors.New("test error")
		},
	}
	s.PatchValue(&getBootstrapFuncs, func() BootstrapInterface {
		return bootstrapFuncs
	})

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
	)
	c.Assert(err, tc.Equals, cmd.ErrSilent)
	c.Check(gotArgs.ControllerSnapPath, tc.Equals, s.controllerSnapPath)
	c.Check(gotArgs.BuildAgent, tc.IsFalse)
	c.Check(gotArgs.ControllerSnapStoreMode, tc.IsFalse)
}

// TestBootstrapSnapPathRejectsAgentVersion verifies that
// --controller-snap-path rejects an explicit --agent-version, because the
// local snap is the version anchor. The Init-level check catches
// --agent-version with --build-agent; this Run-level check catches
// --agent-version without --build-agent (before the build-agent requirement
// check fires).
func (s *BootstrapSuite) TestBootstrapSnapPathRejectsAgentVersion(c *tc.C) {
	s.patchVersion(c)

	_, err := cmdtesting.RunCommand(c, s.newBootstrapCommand(),
		"dummy", "devcontroller",
		"--controller-snap-path", s.controllerSnapPath,
		"--agent-version", "1.0.0",
	)
	c.Assert(err, tc.ErrorMatches,
		`--agent-version cannot be used with a controller snap.*`)
}

func (s *BootstrapSuite) TestBootstrapSetsControllerOnBase(c *tc.C) {
	// This test ensures that the controller name is correctly set on
	// on the bootstrap commands embedded ModelCommandBase. Without
	// this, the concurrent bootstraps fail.
	// See https://pad.lv/1604223

	s.setupAutoUploadTest(c, "1.8.3", "jammy")
	s.patchSnapInfo(c)

	const controllerName = "dev"

	// Record the controller name seen by ModelCommandBase at the end of bootstrap.
	var seenControllerName string
	s.PatchValue(
		&waitForAgentInitialisation,
		func(_ environs.BootstrapContext,
			_ *modelcmd.ModelCommandBase,
			_ bool,
			controllerName string,
			_ func(context.Context, *modelcmd.ModelCommandBase) error,
		) error {
			seenControllerName = controllerName
			return nil
		},
	)

	// Run the bootstrap command in another goroutine, sending the
	// dummy provider ops to opc.
	errc := make(chan error, 1)
	opc := make(chan dummy.Operation)
	dummy.Listen(opc)
	go func() {
		defer func() {
			dummy.Listen(nil)
			close(opc)
		}()
		com := s.newBootstrapCommand()
		args := []string{"--controller-snap-path", s.controllerSnapPath, "--build-agent", "dummy", controllerName, "--auto-upgrade"}
		if err := cmdtesting.InitCommand(com, args); err != nil {
			errc <- err
			return
		}
		errc <- com.Run(cmdtesting.Context(c))
	}()

	// Wait for bootstrap to start.
	select {
	case op := <-opc:
		_, ok := op.(dummy.OpBootstrap)
		c.Assert(ok, tc.IsTrue)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}

	// Simulate another controller being bootstrapped during the
	// bootstrap. Changing the current controller shouldn't affect the
	// bootstrap process.
	c.Assert(s.store.AddController("another", jujuclient.ControllerDetails{
		ControllerUUID: "uuid",
		CACert:         "cert",
	}), tc.ErrorIsNil)
	c.Assert(s.store.SetCurrentController("another"), tc.ErrorIsNil)

	// Let bootstrap finish.
	select {
	case op := <-opc:
		_, ok := op.(dummy.OpFinalizeBootstrap)
		c.Assert(ok, tc.IsTrue)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}

	// Ensure there were no errors reported.
	select {
	case err := <-errc:
		c.Assert(err, tc.ErrorIsNil)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}

	// Wait for the ops channel to close.
	select {
	case _, ok := <-opc:
		c.Assert(ok, tc.IsFalse)
	case <-time.After(testhelpers.LongWait):
		c.Fatal("timed out")
	}

	// Expect to see that the correct controller was in use at the end
	// of bootstrap.
	c.Assert(seenControllerName, tc.Equals, controllerName)
}

// createToolsSource writes the mock tools and metadata into a temporary
// directory and returns it.
func createToolsSource(c tc.LikeC, versions []semversion.Binary) string {
	versionStrings := make([]string, len(versions))
	for i, vers := range versions {
		versionStrings[i] = vers.String()
	}
	source := c.MkDir()
	toolstesting.MakeTools(c, source, "released", versionStrings)
	return source
}

// resetJujuXDGDataHome restores an new, clean Juju home environment without tools.
func resetJujuXDGDataHome(c tc.LikeC) {
	cloudsPath := cloud.JujuPersonalCloudsPath()
	err := os.WriteFile(cloudsPath, []byte(`
clouds:
    dummy-cloud:
        type: dummy
        regions:
            region-1:
            region-2:
    dummy-cloud-without-regions:
        type: dummy
    dummy-cloud-dummy-region-config:
        type: dummy
        regions:
            region-1:
            region-2:
        region-config:
            region-1:
                secret: region-test
    dummy-cloud-with-region-config:
        type: dummy
        regions:
            region-1:
            region-2:
        config:
            network: cloud-network
        region-config:
            region-1:
                network: region-network
    dummy-cloud-with-config:
        type: dummy
        config:
            broken: Bootstrap
            somebool: not-a-bool
            use-default-secgroup: true
    many-credentials-no-auth-types:
        type: many-credentials
`[1:]), 0644)
	c.Assert(err, tc.ErrorIsNil)
}

// checkTools check if the environment contains the passed envtools.
func checkTools(c *tc.C, env environs.Environ, expected []semversion.Binary) {
	ss := simplestreams.NewSimpleStreams(sstesting.TestDataSourceFactory())
	list, err := envtools.FindTools(c.Context(), ss,
		env, jujuversion.Current.Major, jujuversion.Current.Minor, []string{"released"}, coretools.Filter{})
	c.Check(err, tc.ErrorIsNil)
	c.Logf("found: %s", list.String())
	urls := list.URLs()
	c.Check(urls, tc.HasLen, len(expected))
}

var (
	v100u64 = semversion.MustParseBinary("1.0.0-ubuntu-amd64")
	v120u64 = semversion.MustParseBinary("1.2.0-ubuntu-amd64")
	v200u64 = semversion.MustParseBinary("2.0.0-ubuntu-amd64")
	v100All = []semversion.Binary{
		v100u64,
	}
	v120All = []semversion.Binary{
		v120u64,
	}
	v200All = []semversion.Binary{
		v200u64,
	}
	vAll = joinBinaryVersions(v100All, v120All, v200All)
)

func joinBinaryVersions(versions ...[]semversion.Binary) []semversion.Binary {
	var all []semversion.Binary
	for _, versions := range versions {
		all = append(all, versions...)
	}
	return all
}

// TODO(menn0): This fake BootstrapInterface implementation is
// currently quite minimal but could be easily extended to cover more
// test scenarios. This could help improve some of the tests in this
// file which execute large amounts of external functionality.
type fakeBootstrapFuncs struct {
	args                bootstrap.BootstrapParams
	newCloudDetector    func(environs.EnvironProvider) (environs.CloudDetector, bool)
	cloudRegionDetector environs.CloudRegionDetector
	cloudFinalizer      environs.CloudFinalizer
	bootstrapF          func(environs.BootstrapContext, environs.BootstrapEnviron, bootstrap.BootstrapParams) error
}

func (fake *fakeBootstrapFuncs) Bootstrap(ctx environs.BootstrapContext, env environs.BootstrapEnviron, args bootstrap.BootstrapParams) error {
	if fake.bootstrapF != nil {
		return fake.bootstrapF(ctx, env, args)
	}
	fake.args = args
	return nil
}

func (fake *fakeBootstrapFuncs) CloudDetector(p environs.EnvironProvider) (environs.CloudDetector, bool) {
	if fake.newCloudDetector != nil {
		return fake.newCloudDetector(p)
	}
	return nil, false
}

func (fake *fakeBootstrapFuncs) CloudRegionDetector(environs.EnvironProvider) (environs.CloudRegionDetector, bool) {
	detector := fake.cloudRegionDetector
	if detector == nil {
		detector = cloudRegionDetectorFunc(func() ([]cloud.Region, error) {
			return nil, errors.NotFoundf("regions")
		})
	}
	return detector, true
}

func (fake *fakeBootstrapFuncs) CloudFinalizer(environs.EnvironProvider) (environs.CloudFinalizer, bool) {
	finalizer := fake.cloudFinalizer
	return finalizer, finalizer != nil
}

type noCloudRegionDetectionProvider struct {
	environs.CloudEnvironProvider
}

type noCloudRegionsProvider struct {
	environs.CloudEnvironProvider
}

func (noCloudRegionsProvider) DetectRegions() ([]cloud.Region, error) {
	return nil, errors.NotFoundf("regions")
}

func (noCloudRegionsProvider) CredentialSchemas() map[cloud.AuthType]cloud.CredentialSchema {
	return map[cloud.AuthType]cloud.CredentialSchema{cloud.EmptyAuthType: {}}
}

type noCredentialsProvider struct {
	environs.CloudEnvironProvider
}

func (noCredentialsProvider) DetectRegions() ([]cloud.Region, error) {
	return []cloud.Region{{Name: "region"}}, nil
}

func (noCredentialsProvider) DetectCredentials(_ string) (*cloud.CloudCredential, error) {
	return nil, errors.NotFoundf("credentials")
}

func (noCredentialsProvider) CredentialSchemas() map[cloud.AuthType]cloud.CredentialSchema {
	return nil
}

type manyCredentialsProvider struct {
	environs.CloudEnvironProvider
}

func (manyCredentialsProvider) DetectRegions() ([]cloud.Region, error) {
	return []cloud.Region{{Name: "region"}}, nil
}

func (manyCredentialsProvider) DetectCredentials(_ string) (*cloud.CloudCredential, error) {
	return &cloud.CloudCredential{
		AuthCredentials: map[string]cloud.Credential{
			"one": cloud.NewCredential("one", nil),
			"two": {},
		},
	}, nil
}

func (manyCredentialsProvider) CredentialSchemas() map[cloud.AuthType]cloud.CredentialSchema {
	return map[cloud.AuthType]cloud.CredentialSchema{"one": {}, "two": {}}
}

type cloudDetectorFunc func() ([]cloud.Cloud, error)

type fileCredentialProvider struct {
	environs.CloudEnvironProvider
	testFileName          string
	unFinalizedCredential *cloud.Credential
	finalizedCredential   *cloud.Credential
}

func (f fileCredentialProvider) DetectRegions() ([]cloud.Region, error) {
	return []cloud.Region{{Name: "region"}}, nil
}

func (f fileCredentialProvider) DetectCredentials(_ string) (*cloud.CloudCredential, error) {
	credential := cloud.NewCredential(cloud.JSONFileAuthType,
		map[string]string{"file": f.testFileName})
	cc := &cloud.CloudCredential{AuthCredentials: map[string]cloud.Credential{
		"cred": credential,
	}}
	*f.unFinalizedCredential = credential
	return cc, nil
}

func (fileCredentialProvider) CredentialSchemas() map[cloud.AuthType]cloud.CredentialSchema {
	return map[cloud.AuthType]cloud.CredentialSchema{cloud.JSONFileAuthType: {cloud.NamedCredentialAttr{
		Name: "file",
		CredentialAttr: cloud.CredentialAttr{
			FilePath: true,
		}},
	}}
}

func (f fileCredentialProvider) FinalizeCredential(_ environs.FinalizeCredentialContext, fp environs.FinalizeCredentialParams) (*cloud.Credential, error) {
	*f.finalizedCredential = fp.Credential
	return &fp.Credential, nil
}

func (c cloudDetectorFunc) DetectCloud(name string) (cloud.Cloud, error) {
	clouds, err := c.DetectClouds()
	if err != nil {
		return cloud.Cloud{}, err
	}
	for _, aCloud := range clouds {
		if aCloud.Name == name {
			return aCloud, nil
		}
	}
	return cloud.Cloud{}, errors.NotFoundf("cloud %s", name)
}

func (c cloudDetectorFunc) DetectClouds() ([]cloud.Cloud, error) {
	return c()
}

type cloudRegionDetectorFunc func() ([]cloud.Region, error)

func (c cloudRegionDetectorFunc) DetectRegions() ([]cloud.Region, error) {
	return c()
}

type cloudFinalizerFunc func(environs.FinalizeCloudContext, cloud.Cloud) (cloud.Cloud, error)

func (c cloudFinalizerFunc) FinalizeCloud(ctx environs.FinalizeCloudContext, in cloud.Cloud) (cloud.Cloud, error) {
	return c(ctx, in)
}

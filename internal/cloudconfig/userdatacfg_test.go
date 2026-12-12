// Copyright 2012, 2013, 2015 Canonical Ltd.
// Copyright 2015 Cloudbase Solutions SRL
// Licensed under the AGPLv3, see LICENCE file for details.

package cloudconfig_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	stdtesting "testing"
	"time"

	"github.com/juju/collections/set"
	"github.com/juju/loggo/v3"
	"github.com/juju/names/v6"
	"github.com/juju/proxy"
	"github.com/juju/tc"
	"golang.org/x/crypto/ssh"
	goyaml "gopkg.in/yaml.v2"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/api"
	"github.com/juju/juju/controller"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/paths"
	"github.com/juju/juju/core/semversion"
	charmtesting "github.com/juju/juju/domain/deployment/charm/testing"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/imagemetadata"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/cloudinit"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/tools"
	jujutesting "github.com/juju/juju/juju/testing"
	"github.com/juju/juju/testcharms"
)

type cloudinitSuite struct {
	testing.BaseSuite
}

func TestCloudinitSuite(t *stdtesting.T) {
	tc.Run(t, &cloudinitSuite{})
}

var (
	envConstraints       = constraints.MustParse("mem=2G")
	bootstrapConstraints = constraints.MustParse("mem=4G")

	allMachineJobs = []model.MachineJob{
		model.JobManageModel,
		model.JobHostUnits,
	}
	normalMachineJobs = []model.MachineJob{
		model.JobHostUnits,
	}

	jammy = corebase.MakeDefaultBase("ubuntu", "22.04")
	focal = corebase.MakeDefaultBase("ubuntu", "20.04")
)

func jujuLogDir(osName string) string {
	return path.Join(paths.LogDir(paths.OSType(osName)), "juju")
}

func jujuDataDir(osname string) string {
	return paths.DataDir(paths.OSType(osname))
}

func jujuTransientDataDir(osname string) string {
	return paths.TransientDataDir(paths.OSType(osname))
}

func cloudInitOutputLog(logDir string) string {
	return path.Join(logDir, "cloud-init-output.log")
}

func metricsSpoolDir(osname string) string {
	return paths.MetricsSpoolDir(paths.OSType(osname))
}

var controllerAgentInfo = controller.ControllerAgentInfo{
	Cert:         string(serverCert),
	PrivateKey:   string(serverKey),
	CAPrivateKey: "ca-private-key",
	APIPort:      17070,
}

// testcfg wraps InstanceConfig and provides helpers to modify it as
// needed for specific test cases before using it. Most methods return
// the method receiver (cfg) after (possibly) modifying it to allow
// chaining calls.
type testInstanceConfig instancecfg.InstanceConfig

// makeTestConfig returns a minimal instance config for a non state
// server machine (unless bootstrap is true) for the given series.
func makeTestConfig(base corebase.Base, bootstrap bool, vers semversion.Number, build int) *testInstanceConfig {
	const defaultMachineID = "99"

	cfg := new(testInstanceConfig)
	cfg.ControllerTag = testing.ControllerTag
	cfg.AuthorizedKeys = "sshkey1"
	cfg.AgentEnvironment = map[string]string{
		agent.ProviderType: "dummy",
	}
	cfg.MachineNonce = "FAKE_NONCE"
	cfg.Jobs = normalMachineJobs
	cfg.MetricsSpoolDir = metricsSpoolDir(base.OS)
	// APIInfo (sans Tag) must be initialized before calling setMachineID().
	cfg.APIInfo = &api.Info{
		Addrs:    []string{"state-addr.testing.invalid:54321"},
		Password: "bletch",
		CACert:   "CA CERT\n" + testing.CACert,
		ModelTag: testing.ModelTag,
	}
	cfg.setMachineID(defaultMachineID)
	cfg.setBase(base, vers, build)
	if bootstrap {
		return cfg.setController()
	} else {
		// Non-controller machines fetch their tools from
		// the controller.
		icfg := (*instancecfg.InstanceConfig)(cfg)
		toolsList := icfg.ToolsList()
		for i, tools := range toolsList {
			tools.URL = fmt.Sprintf(
				"https://%s/%s/tools/%s",
				cfg.APIInfo.Addrs[0],
				testing.ModelTag.Id(),
				tools.Version,
			)
			toolsList[i] = tools
		}
		if err := icfg.SetTools(toolsList); err != nil {
			panic(err)
		}
	}

	return cfg
}

// makeBootstrapConfig is a shortcut to call makeTestConfig(series, true).
func makeBootstrapConfig(base corebase.Base, build int) *testInstanceConfig {
	return makeTestConfig(base, true, semversion.MustParse("1.2.3"), build)
}

// makeNormalConfig is a shortcut to call makeTestConfig(series,
// false).
func makeNormalConfig(base corebase.Base, build int) *testInstanceConfig {
	return makeTestConfig(base, false, semversion.MustParse("1.2.3"), build)
}

// setMachineID updates MachineId, MachineAgentServiceName, and APIInfo.Tag to
// match the given machine ID. If APIInfo are nil, they're not changed.
func (cfg *testInstanceConfig) setMachineID(id string) *testInstanceConfig {
	cfg.MachineId = id
	cfg.MachineAgentServiceName = fmt.Sprintf("jujuagentd-%s", names.NewMachineTag(id).String())
	if cfg.APIInfo != nil {
		cfg.APIInfo.Tag = names.NewMachineTag(id)
	}
	return cfg
}

func (cfg *testInstanceConfig) setControllerCharm(path string) *testInstanceConfig {
	cfg.Bootstrap.ControllerCharm = path
	return cfg
}

// maybeSetModelConfig sets the Config field to the given envConfig, if not
// nil, and the instance config is for a bootstrap machine.
func (cfg *testInstanceConfig) maybeSetModelConfig(envConfig *config.Config) *testInstanceConfig {
	if envConfig != nil && cfg.Bootstrap != nil {
		cfg.Bootstrap.ControllerModelConfig = envConfig
	}
	return cfg
}

// setEnableOSUpdateAndUpgrade sets EnableOSRefreshUpdate and EnableOSUpgrade
// fields to the given values.
func (cfg *testInstanceConfig) setEnableOSUpdateAndUpgrade(updateEnabled, upgradeEnabled bool) *testInstanceConfig {
	cfg.EnableOSRefreshUpdate = updateEnabled
	cfg.EnableOSUpgrade = upgradeEnabled
	return cfg
}

// setBase sets the series-specific fields (Tools, Release, DataDir,
// LogDir, and CloudInitOutputLog) to match the given series.
func (cfg *testInstanceConfig) setBase(base corebase.Base, vers semversion.Number, build int) *testInstanceConfig {
	ver := ""
	if build > 0 {
		ver = fmt.Sprintf("%s.%d-%s-amd64", vers.String(), build, base.OS)
	} else {
		ver = fmt.Sprintf("%s-%s-amd64", vers.String(), base.OS)
	}
	err := ((*instancecfg.InstanceConfig)(cfg)).SetTools(tools.List{
		newSimpleTools(ver),
	})
	if err != nil {
		panic(err)
	}
	cfg.Base = base
	cfg.DataDir = jujuDataDir(base.OS)
	cfg.TransientDataDir = jujuTransientDataDir(base.OS)
	cfg.LogDir = jujuLogDir(base.OS)
	cfg.CloudInitOutputLog = cloudInitOutputLog(base.OS)
	return cfg
}

// setController updates the config to be suitable for bootstrapping
// a controller instance.
func (cfg *testInstanceConfig) setController() *testInstanceConfig {
	cfg.setMachineID("0")
	cfg.ControllerConfig = controller.Config{}
	cfg.Bootstrap = &instancecfg.BootstrapConfig{
		StateInitializationParams: instancecfg.StateInitializationParams{
			BootstrapMachineInstanceId:  "i-bootstrap",
			BootstrapMachineConstraints: bootstrapConstraints,
			ModelConstraints:            envConstraints,
		},
		ControllerAgentInfo: controllerAgentInfo,
		Timeout:             time.Minute * 10,
	}
	cfg.Jobs = allMachineJobs
	cfg.APIInfo.Tag = nil
	return cfg.setEnableOSUpdateAndUpgrade(true, false)
}

// mutate calls mutator passing cfg to it, and returns the (possibly)
// modified cfg.
func (cfg *testInstanceConfig) mutate(mutator func(*testInstanceConfig)) *testInstanceConfig {
	if mutator == nil {
		panic("mutator is nil!")
	}
	mutator(cfg)
	return cfg
}

// render returns the config as InstanceConfig.
func (cfg *testInstanceConfig) render() instancecfg.InstanceConfig {
	return instancecfg.InstanceConfig(*cfg)
}

type cloudinitTest struct {
	cfg           *testInstanceConfig
	setEnvConfig  bool
	expectScripts string
	// inexactMatch signifies whether we allow extra lines
	// in the actual scripts found. If it's true, the lines
	// mentioned in expectScripts must appear in that
	// order, but they can be arbitrarily interleaved with other
	// script lines.
	inexactMatch      bool
	upgradedToVersion string
}

func minimalModelConfig(c *tc.C) *config.Config {
	cfg, err := config.New(config.NoDefaults, testing.FakeConfig().Delete("authorized-keys"))
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(cfg, tc.NotNil)
	return cfg
}

// Each test gives a cloudinit config - we check the
// output to see if it looks correct.
var cloudinitTests = []cloudinitTest{
	// Test that cloudinit respects update/upgrade settings.
	{
		cfg:          makeBootstrapConfig(jammy, 0).setEnableOSUpdateAndUpgrade(false, false),
		inexactMatch: true,
		// We're just checking for apt-flags. We don't much care if
		// the script matches.
		expectScripts:     "",
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3",
	},

	// Test that cloudinit respects update/upgrade settings.
	{
		cfg:          makeBootstrapConfig(jammy, 0).setEnableOSUpdateAndUpgrade(true, false),
		inexactMatch: true,
		// We're just checking for apt-flags. We don't much care if
		// the script matches.
		expectScripts:     "",
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3",
	},

	// Test that cloudinit respects update/upgrade settings.
	{
		cfg:          makeBootstrapConfig(jammy, 0).setEnableOSUpdateAndUpgrade(false, true),
		inexactMatch: true,
		// We're just checking for apt-flags. We don't much care if
		// the script matches.
		expectScripts:     "",
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3",
	},

	// Test that cloudinit respects update/upgrade settings.
	{
		cfg:          makeBootstrapConfig(jammy, 0).setEnableOSUpdateAndUpgrade(true, true),
		inexactMatch: true,
		// We're just checking for apt-flags. We don't much care if
		// the script matches.
		expectScripts:     "",
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3",
	},

	// jammy controller
	{
		cfg:               makeBootstrapConfig(jammy, 0),
		inexactMatch:      true,
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
set -xe
install -D -m 644 /dev/null '/var/lib/juju/nonce.txt'
echo 'FAKE_NONCE' > '/var/lib/juju/nonce.txt'
test -n "\$JUJU_PROGRESS_FD" \|\| \(exec \{JUJU_PROGRESS_FD\}>&2\) 2>/dev/null && exec \{JUJU_PROGRESS_FD\}>&2 \|\| JUJU_PROGRESS_FD=2
if \[ ! -e /etc/profile.d/juju-proxy.sh \]; then.* >> /etc/profile.d/juju-proxy.sh\\nfi\\n
mkdir -p /var/lib/juju/locks
\(id ubuntu &> /dev/null\) && chown ubuntu:ubuntu /var/lib/juju/locks
mkdir -p /var/log/juju
chown syslog:adm /var/log/juju
bin='/var/lib/juju/tools/1\.2\.3-ubuntu-amd64'
mkdir -p \$bin
echo 'Fetching Juju agent version.*
.* curl .* --retry 10 -o \$bin/tools\.tar\.gz 'http://foo\.com/tools/released/juju1\.2\.3-ubuntu-amd64\.tgz'.*
sha256sum \$bin/tools\.tar\.gz > \$bin/juju1\.2\.3-ubuntu-amd64\.sha256
grep '1234' \$bin/juju1\.2\.3-ubuntu-amd64.sha256 \|\| \(echo "Tools checksum mismatch"; exit 1\)
tar zxf \$bin/tools.tar.gz -C \$bin
echo -n '{"version":"1\.2\.3-ubuntu-amd64","url":"http://foo\.com/tools/released/juju1\.2\.3-ubuntu-amd64\.tgz","sha256":"1234","size":10}' > \$bin/downloaded-tools\.txt
mkdir -p '/var/lib/juju/agents/machine-0'
cat > '/var/lib/juju/agents/machine-0/agent\.conf' << 'EOF'\\n.*\\nEOF
chmod 0600 '/var/lib/juju/agents/machine-0/agent\.conf'
install -D -m 600 /dev/null '/var/lib/juju/bootstrap-params'
echo '.*' > '/var/lib/juju/bootstrap-params'
echo 'Installing Juju machine agent'.*
/var/lib/juju/tools/1\.2\.3-ubuntu-amd64/jujuagentd bootstrap-state --data-dir '/var/lib/juju' --debug --timeout 10m0s
/sbin/remove-juju-services
`,
	},

	// jammy controller with build in version
	{
		cfg:               makeBootstrapConfig(jammy, 123),
		inexactMatch:      true,
		setEnvConfig:      true,
		upgradedToVersion: "1.2.3.123",
		expectScripts: `
set -xe
install -D -m 644 /dev/null '/var/lib/juju/nonce.txt'
echo 'FAKE_NONCE' > '/var/lib/juju/nonce.txt'
test -n "\$JUJU_PROGRESS_FD" \|\| \(exec \{JUJU_PROGRESS_FD\}>&2\) 2>/dev/null && exec \{JUJU_PROGRESS_FD\}>&2 \|\| JUJU_PROGRESS_FD=2
if \[ ! -e /etc/profile.d/juju-proxy.sh \]; then.* >> /etc/profile.d/juju-proxy.sh\\nfi\\n
mkdir -p /var/lib/juju/locks
\(id ubuntu &> /dev/null\) && chown ubuntu:ubuntu /var/lib/juju/locks
mkdir -p /var/log/juju
chown syslog:adm /var/log/juju
bin='/var/lib/juju/tools/1\.2\.3\.123-ubuntu-amd64'
mkdir -p \$bin
echo 'Fetching Juju agent version.*
curl .* --retry 10 -o \$bin/tools\.tar\.gz 'http://foo\.com/tools/released/juju1\.2\.3\.123-ubuntu-amd64\.tgz'
sha256sum \$bin/tools\.tar\.gz > \$bin/juju1\.2\.3\.123-ubuntu-amd64\.sha256
grep '1234' \$bin/juju1\.2\.3\.123-ubuntu-amd64.sha256 \|\| \(echo "Tools checksum mismatch"; exit 1\)
tar zxf \$bin/tools.tar.gz -C \$bin
echo -n '{"version":"1\.2\.3\.123-ubuntu-amd64","url":"http://foo\.com/tools/released/juju1\.2\.3\.123-ubuntu-amd64\.tgz","sha256":"1234","size":10}' > \$bin/downloaded-tools\.txt
mkdir -p '/var/lib/juju/agents/machine-0'
cat > '/var/lib/juju/agents/machine-0/agent\.conf' << 'EOF'\\n.*\\nEOF
chmod 0600 '/var/lib/juju/agents/machine-0/agent\.conf'
install -D -m 600 /dev/null '/var/lib/juju/bootstrap-params'
echo '.*' > '/var/lib/juju/bootstrap-params'
echo 'Installing Juju machine agent'.*
/var/lib/juju/tools/1\.2\.3\.123-ubuntu-amd64/jujuagentd bootstrap-state --data-dir '/var/lib/juju' --debug --timeout 10m0s
`,
	},

	// focal non controller.
	{
		cfg:               makeNormalConfig(focal, 0),
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
set -xe
install -D -m 644 /dev/null '/var/lib/juju/nonce.txt'
echo 'FAKE_NONCE' > '/var/lib/juju/nonce.txt'
test -n "\$JUJU_PROGRESS_FD" \|\| \(exec \{JUJU_PROGRESS_FD\}>&2\) 2>/dev/null && exec \{JUJU_PROGRESS_FD\}>&2 \|\| JUJU_PROGRESS_FD=2
if \[ ! -e /etc/profile.d/juju-proxy.sh \]; then.* >> /etc/profile.d/juju-proxy.sh\\nfi\\n
mkdir -p /var/lib/juju/locks
\(id ubuntu &> /dev/null\) && chown ubuntu:ubuntu /var/lib/juju/locks
mkdir -p /var/log/juju
chown syslog:adm /var/log/juju
bin='/var/lib/juju/tools/1\.2\.3-ubuntu-amd64'
mkdir -p \$bin
echo 'Fetching Juju agent version.*
.* curl -sSf --connect-timeout 20 --noproxy "\*" --insecure -o \$bin/tools\.tar\.gz 'https://state-addr\.testing\.invalid:54321/deadbeef-0bad-400d-8000-4b1d0d06f00d/tools/1\.2\.3-ubuntu-amd64'.*
sha256sum \$bin/tools\.tar\.gz > \$bin/juju1\.2\.3-ubuntu-amd64\.sha256
grep '1234' \$bin/juju1\.2\.3-ubuntu-amd64.sha256 \|\| \(echo "Tools checksum mismatch"; exit 1\)
tar zxf \$bin/tools.tar.gz -C \$bin
echo -n '{"version":"1\.2\.3-ubuntu-amd64","url":"https://state-addr\.testing\.invalid:54321/deadbeef-0bad-400d-8000-4b1d0d06f00d/tools/1\.2\.3-ubuntu-amd64","sha256":"1234","size":10}' > \$bin/downloaded-tools\.txt
mkdir -p '/var/lib/juju/agents/machine-99'
cat > '/var/lib/juju/agents/machine-99/agent\.conf' << 'EOF'\\n.*\\nEOF
chmod 0600 '/var/lib/juju/agents/machine-99/agent\.conf'
`,
	},

	// check that it works ok with compound machine ids.
	{
		cfg: makeNormalConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.MachineContainerType = "lxd"
		}).setMachineID("2/lxd/1"),
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
mkdir -p '/var/lib/juju/agents/machine-2-lxd-1'
cat > '/var/lib/juju/agents/machine-2-lxd-1/agent\.conf' << 'EOF'\\n.*\\nEOF
chmod 0600 '/var/lib/juju/agents/machine-2-lxd-1/agent\.conf'
ln -s 1\.2\.3-ubuntu-amd64 '/var/lib/juju/tools/machine-2-lxd-1'
`,
	},

	// hostname verification disabled.
	{
		cfg: makeNormalConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.DisableSSLHostnameVerification = true
		}),
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
curl .* --noproxy "\*" --insecure -o \$bin/tools\.tar\.gz 'https://state-addr\.testing\.invalid:54321/deadbeef-0bad-400d-8000-4b1d0d06f00d/tools/1\.2\.3-ubuntu-amd64'
`,
	},

	// empty bootstrap constraints.
	{
		cfg: makeBootstrapConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.Bootstrap.BootstrapMachineConstraints = constraints.Value{}
		}),
		setEnvConfig:      true,
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
echo '.*bootstrap-machine-constraints: {}.*' > '/var/lib/juju/bootstrap-params'
`,
	},

	// empty environ constraints.
	{
		cfg: makeBootstrapConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.Bootstrap.ModelConstraints = constraints.Value{}
		}),
		setEnvConfig:      true,
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
echo '.*model-constraints: {}.*' > '/var/lib/juju/bootstrap-params'
`,
	},

	// custom image metadata (at bootstrap).
	{
		cfg: makeBootstrapConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.Bootstrap.CustomImageMetadata = []*imagemetadata.ImageMetadata{{
				Id:         "image-id",
				Storage:    "ebs",
				VirtType:   "pv",
				Arch:       "amd64",
				Version:    "22.04",
				RegionName: "us-east1",
			}}
		}),
		setEnvConfig:      true,
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
echo '.*custom-image-metadata:.*us-east1.*.*' > '/var/lib/juju/bootstrap-params'
`,
	},

	// custom image metadata signing key.
	{
		cfg: makeBootstrapConfig(jammy, 0).mutate(func(cfg *testInstanceConfig) {
			cfg.PublicImageSigningKey = "publickey"
		}),
		setEnvConfig:      true,
		inexactMatch:      true,
		upgradedToVersion: "1.2.3",
		expectScripts: `
install -D -m 644 /dev/null '.*publicsimplestreamskey'
echo 'publickey' > '.*publicsimplestreamskey'
`,
	},
}

func newSimpleTools(vers string) *tools.Tools {
	return &tools.Tools{
		URL:     "http://foo.com/tools/released/juju" + vers + ".tgz",
		Version: semversion.MustParseBinary(vers),
		Size:    10,
		SHA256:  "1234",
	}
}

func getAgentConfig(c *tc.C, tag string, scripts []string) (cfg string) {
	c.Assert(scripts, tc.Not(tc.HasLen), 0)
	re := regexp.MustCompile(`cat > .*agents/` + regexp.QuoteMeta(tag) + `/agent\.conf' << 'EOF'\n((\n|.)+)\nEOF`)
	found := false
	for _, s := range scripts {
		m := re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		cfg = m[1]
		found = true
	}
	c.Assert(found, tc.IsTrue)
	return cfg
}

// check that any --model-config $base64 is valid and matches t.cfg.Config
func checkEnvConfig(c *tc.C, cfg *config.Config, scripts []string) {
	args := getStateInitializationParams(c, scripts)
	c.Assert(cfg.AllAttrs(), tc.DeepEquals, args.ControllerModelConfig.AllAttrs())
}

func getStateInitializationParams(c *tc.C, scripts []string) instancecfg.StateInitializationParams {
	var args instancecfg.StateInitializationParams
	c.Assert(scripts, tc.Not(tc.HasLen), 0)
	re := regexp.MustCompile(`echo '(?s:(.+))' > '/var/lib/juju/bootstrap-params'`)
	for _, s := range scripts {
		m := re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		str := strings.Replace(m[1], "'\"'\"'", "'", -1)
		err := args.Unmarshal([]byte(str))
		c.Assert(err, tc.ErrorIsNil)
		return args
	}
	c.Fatal("could not find state initialization params")
	panic("unreachable")
}

// TestCloudInit checks that the output from the various tests
// in cloudinitTests is well formed.
func (s *cloudinitSuite) TestCloudInit(c *tc.C) {
	for i, test := range cloudinitTests {

		c.Logf("test %d", i)
		var envConfig *config.Config
		if test.setEnvConfig {
			envConfig = minimalModelConfig(c)
		}
		testConfig := test.cfg.maybeSetModelConfig(envConfig).render()
		ci, err := cloudinit.New(testConfig.Base.OS)
		c.Assert(err, tc.ErrorIsNil)
		udata, err := cloudconfig.NewUserdataConfig(&testConfig, ci)
		c.Assert(err, tc.ErrorIsNil)
		err = udata.Configure()

		c.Assert(err, tc.ErrorIsNil)
		c.Check(ci, tc.NotNil)
		// render the cloudinit config to bytes, and then
		// back to a map so we can introspect it without
		// worrying about internal details of the cloudinit
		// package.
		data, err := ci.RenderYAML()
		c.Assert(err, tc.ErrorIsNil)

		configKeyValues := make(map[any]any)
		err = goyaml.Unmarshal(data, &configKeyValues)
		c.Assert(err, tc.ErrorIsNil)

		if testConfig.EnableOSRefreshUpdate {
			c.Check(configKeyValues["package_update"], tc.IsTrue)
		} else {
			c.Check(configKeyValues["package_update"], tc.IsFalse)
		}

		if testConfig.EnableOSUpgrade {
			c.Check(configKeyValues["package_upgrade"], tc.IsTrue)
		} else {
			c.Check(configKeyValues["package_upgrade"], tc.IsFalse)
		}

		scripts := getScripts(configKeyValues)
		assertScriptMatch(c, scripts, test.expectScripts, !test.inexactMatch)
		if testConfig.Bootstrap != nil {
			checkEnvConfig(c, testConfig.Bootstrap.ControllerModelConfig, scripts)
		}

		// curl should always be installed, since it's required by jujud.
		checkPackage(c, configKeyValues, "curl", true)

		tag := names.NewMachineTag(testConfig.MachineId).String()
		acfg := getAgentConfig(c, tag, scripts)
		c.Assert(acfg, tc.Contains, "AGENT_SERVICE_NAME: jujuagentd-"+tag)
		c.Assert(acfg, tc.Contains, fmt.Sprintf("upgradedToVersion: %s\n", test.upgradedToVersion))
	}
}

func checkCloudInitWithContent(c *tc.C, cfg *testInstanceConfig, expectedScripts string, expectedError string) {
	envConfig := minimalModelConfig(c)
	testConfig := cfg.maybeSetModelConfig(envConfig).render()
	ci, err := cloudinit.New(testConfig.Base.OS)
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(&testConfig, ci)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	if expectedError != "" {
		c.Assert(err, tc.ErrorMatches, expectedError)
		return
	}
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ci, tc.NotNil)
	data, err := ci.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)

	configKeyValues := make(map[any]any)
	err = goyaml.Unmarshal(data, &configKeyValues)
	c.Assert(err, tc.ErrorIsNil)

	scripts := getScripts(configKeyValues)
	assertScriptMatch(c, scripts, expectedScripts, false)
}

func (*cloudinitSuite) TestCloudInitWithLocalControllerCharmDir(c *tc.C) {
	tmpDir := c.MkDir()
	controllerCharmPath := filepath.Join(tmpDir, "controller.charm")

	ch := testcharms.Repo.CharmDir("juju-controller")
	buf := bytes.NewBuffer(nil)
	err := ch.ArchiveTo(buf)
	c.Assert(err, tc.ErrorIsNil)
	content := buf.Bytes()

	err = ch.ArchiveToPath(controllerCharmPath)
	c.Assert(err, tc.ErrorIsNil)

	cfg := makeBootstrapConfig(jammy, 0).setControllerCharm(controllerCharmPath)
	base64Content := base64.StdEncoding.EncodeToString(content)
	expectedScripts := regexp.QuoteMeta(fmt.Sprintf(`if [ ! -e %s ]; then
chmod 0600 '/var/lib/juju/agents/machine-0/agent.conf'
fi
install -D -m 644 /dev/null '/var/lib/juju/charms/controller.charm'
echo -n %s | base64 -d > '/var/lib/juju/charms/controller.charm'
`, "'/var/lib/juju/agents/machine-0/agent.conf'", base64Content))
	checkCloudInitWithContent(c, cfg, expectedScripts, "")
}

func (*cloudinitSuite) TestCloudInitWithLocalControllerCharmArchive(c *tc.C) {
	ch := testcharms.Repo.CharmDir("juju-controller")
	dir, err := charmtesting.ReadCharmDir(ch.Path)
	c.Assert(err, tc.ErrorIsNil)

	controllerCharmPath := filepath.Join(c.MkDir(), "controller.charm")
	f, err := os.Create(controllerCharmPath)
	c.Assert(err, tc.ErrorIsNil)
	err = dir.ArchiveTo(f)
	_ = f.Close()
	c.Assert(err, tc.ErrorIsNil)

	content, err := os.ReadFile(controllerCharmPath)
	c.Assert(err, tc.ErrorIsNil)

	cfg := makeBootstrapConfig(jammy, 0).setControllerCharm(controllerCharmPath)
	base64Content := base64.StdEncoding.EncodeToString(content)
	expectedScripts := regexp.QuoteMeta(fmt.Sprintf(`if [ ! -e %s ]; then
chmod 0600 '/var/lib/juju/agents/machine-0/agent.conf'
fi
install -D -m 644 /dev/null '/var/lib/juju/charms/controller.charm'
echo -n %s | base64 -d > '/var/lib/juju/charms/controller.charm'
`, "'/var/lib/juju/agents/machine-0/agent.conf'", base64Content))
	checkCloudInitWithContent(c, cfg, expectedScripts, "")
}

func (*cloudinitSuite) TestCloudInitConfigure(c *tc.C) {
	for i, test := range cloudinitTests {
		testConfig := test.cfg.maybeSetModelConfig(minimalModelConfig(c)).render()
		c.Logf("test %d (Configure)", i)
		cloudcfg, err := cloudinit.New(testConfig.Base.OS)
		c.Assert(err, tc.ErrorIsNil)
		udata, err := cloudconfig.NewUserdataConfig(&testConfig, cloudcfg)
		c.Assert(err, tc.ErrorIsNil)
		err = udata.Configure()
		c.Assert(err, tc.ErrorIsNil)
	}
}

func (s *cloudinitSuite) TestCloudInitConfigCloudInitUserData(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		config.CloudInitUserDataKey: validCloudInitUserData,
	})
	c.Assert(err, tc.ErrorIsNil)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)

	// Verify the settings against cloudinit-userdata
	cfgPackages := cloudcfg.Packages()
	expectedPackages := []string{
		`tmux`, // last juju specified package
		`python-keystoneclient`,
		`python-glanceclient`,
	}
	c.Assert(len(cfgPackages), tc.GreaterThan, 2)
	c.Assert(cfgPackages[len(cfgPackages)-3:], tc.DeepEquals, expectedPackages)

	cmds := cloudcfg.RunCmds()
	beginning := []string{
		`mkdir /tmp/preruncmd`,
		`mkdir /tmp/preruncmd2`,
		`set -xe`, // first line of juju specified cmds
	}
	ending := []string{
		`mkdir /tmp/postruncmd`,
		`mkdir "/tmp/postruncmd 2"`,
	}
	c.Assert(len(cmds), tc.GreaterThan, 6)
	c.Assert(cmds[:3], tc.DeepEquals, beginning)
	c.Assert(cmds[len(cmds)-2:], tc.DeepEquals, ending)

	c.Assert(cloudcfg.SystemUpgrade(), tc.Equals, false)

	// Render to check for the "unexpected" cloudinit text.
	// cloudconfig doesn't have public access to all attrs.
	data, err := cloudcfg.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)
	ciContent := make(map[any]any)
	err = goyaml.Unmarshal(data, &ciContent)
	c.Assert(err, tc.ErrorIsNil)
	testCmd, ok := ciContent["test-key"].([]any)
	c.Assert(ok, tc.IsTrue)
	c.Check(testCmd, tc.DeepEquals, []any{"test line one"})
}

var validCloudInitUserData = `
packages:
  - 'python-keystoneclient'
  - 'python-glanceclient'
preruncmd:
  - mkdir /tmp/preruncmd
  - ["mkdir", "/tmp/preruncmd2"]
postruncmd:
  - mkdir /tmp/postruncmd
  - ["mkdir", "/tmp/postruncmd 2"]
package_upgrade: false
test-key:
  - test line one
`[1:]

func (*cloudinitSuite) bootstrapConfigScripts(c *tc.C) []string {
	envConfig := minimalModelConfig(c)
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)
	return bootstrapConfigScriptsForConfig(c, instConfig)
}

// bootstrapConfigScriptsForConfig renders the cloud-init scripts for the given
// instance configuration.
func bootstrapConfigScriptsForConfig(c *tc.C, instConfig *testInstanceConfig) []string {
	loggo.GetLogger("").SetLogLevel(loggo.INFO)
	rendered := instConfig.render()
	cloudcfg, err := cloudinit.New(rendered.Base.OS)
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(&rendered, cloudcfg)

	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)
	data, err := cloudcfg.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)
	configKeyValues := make(map[any]any)
	err = goyaml.Unmarshal(data, &configKeyValues)
	c.Assert(err, tc.ErrorIsNil)

	scripts := getScripts(configKeyValues)
	for i, script := range scripts {
		if strings.Contains(script, "bootstrap") {
			c.Logf("scripts[%d]: %q", i, script)
		}
	}
	return scripts
}

func (s *cloudinitSuite) TestCloudInitPreruncmdError(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		config.CloudInitUserDataKey: `
preruncmd:
  - 42
`,
	})
	c.Assert(err, tc.ErrorIsNil)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorMatches, `invalid preruncmd: .* got int`)
}

func (s *cloudinitSuite) TestCloudInitPostruncmdError(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		config.CloudInitUserDataKey: `
postruncmd:
  - ["foo", 3.14]
`,
	})
	c.Assert(err, tc.ErrorIsNil)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorMatches, `invalid postruncmd: .* got list containing float64`)
}

// TestPostruncmdDoesNotMaskSetupFailure runs the machine setup commands
// generated for a controller in a Bash harness with errexit enabled, the
// way the synchronous renderer runs them. State initialisation is
// replaced by a stand-in that records its execution and exits with a
// chosen status, and agent startup records its execution. This verifies
// that a failed recover-state or bootstrap-state keeps failing the setup
// script when postruncmd is configured, and that the post-commands keep
// their permissive shell semantics.
func (s *cloudinitSuite) TestPostruncmdDoesNotMaskSetupFailure(c *tc.C) {
	for i, test := range []struct {
		about       string
		recovery    bool
		stateExit   int
		posts       []string
		wantExit    int
		wantMarkers []string
		absent      []string
	}{
		{
			about:       "recover-state failure is not masked by postruncmd",
			recovery:    true,
			stateExit:   42,
			posts:       []string{`echo post1 >> "$MARKERS"`},
			wantExit:    42,
			wantMarkers: []string{"state"},
			absent:      []string{"started", "post1"},
		}, {
			about:       "bootstrap-state failure is not masked by postruncmd",
			stateExit:   42,
			posts:       []string{`echo post1 >> "$MARKERS"`},
			wantExit:    42,
			wantMarkers: []string{"state"},
			absent:      []string{"started", "post1"},
		}, {
			about:       "state failure is not masked by an empty postruncmd",
			recovery:    true,
			stateExit:   42,
			posts:       []string{},
			wantExit:    42,
			wantMarkers: []string{"state"},
			absent:      []string{"started"},
		}, {
			about:     "failing post-commands do not stop the remaining ones",
			stateExit: 0,
			posts: []string{
				`echo post1 >> "$MARKERS"; (exit 17)`,
				`echo post2 >> "$MARKERS"`,
			},
			wantExit:    0,
			wantMarkers: []string{"state", "started", "post1", "post2"},
		}, {
			about:     "status of the last post-command is returned",
			stateExit: 0,
			posts: []string{
				`echo post1 >> "$MARKERS"`,
				`echo post2 >> "$MARKERS"; (exit 17)`,
			},
			wantExit:    17,
			wantMarkers: []string{"state", "started", "post1", "post2"},
		},
	} {
		c.Logf("test %d: %s", i, test.about)

		envConfig, err := minimalModelConfig(c).Apply(map[string]any{
			config.CloudInitUserDataKey: cloudInitUserDataWithPosts(test.posts),
		})
		c.Assert(err, tc.ErrorIsNil)
		instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)

		stateCmd := "jujuagentd bootstrap-state"
		if test.recovery {
			stateCmd = "jujuagentd recover-state"
			archivePath := filepath.Join(c.MkDir(), "archive.tar.gz")
			c.Assert(os.WriteFile(archivePath, []byte("archive bytes"), 0600), tc.ErrorIsNil)
			instConfig.Bootstrap.RecoveryMode = true
			instConfig.Bootstrap.RecoveryArchivePath = archivePath
			instConfig.Bootstrap.RecoveryArchiveSHA256 = strings.Repeat("a", 64)
		}

		exitCode, markers := runSetupWithStandIns(
			c, instConfig, envConfig, stateCmd, test.stateExit, test.posts)
		c.Check(exitCode, tc.Equals, test.wantExit, tc.Commentf("markers: %v", markers))
		for _, want := range test.wantMarkers {
			c.Check(slices.Contains(markers, want), tc.IsTrue,
				tc.Commentf("markers: %v", markers))
		}
		for _, absent := range test.absent {
			c.Check(slices.Contains(markers, absent), tc.IsFalse,
				tc.Commentf("markers: %v", markers))
		}
	}
}

// cloudInitUserDataWithPosts returns a cloudinit-userdata document holding
// the given postruncmd entries, or an explicit empty list when there are
// none.
func cloudInitUserDataWithPosts(posts []string) string {
	if len(posts) == 0 {
		return "postruncmd: []\n"
	}
	var b strings.Builder
	b.WriteString("postruncmd:\n")
	for _, post := range posts {
		b.WriteString("  - '" + strings.ReplaceAll(post, "'", "''") + "'\n")
	}
	return b.String()
}

// runSetupWithStandIns renders the machine setup commands for instConfig
// and executes them in a Bash harness with errexit enabled. The state
// command is replaced by a stand-in that records to a marker file and
// exits with stateExit, and the agent startup progress command by a
// marker. Any other setup command becomes a no-op; the shell flag
// switches and the given post-commands run unchanged, in their generated
// order. It returns the harness exit status and the recorded markers.
func runSetupWithStandIns(
	c *tc.C,
	instConfig *testInstanceConfig,
	envConfig *config.Config,
	stateCmd string,
	stateExit int,
	posts []string,
) (int, []string) {
	rendered := instConfig.render()
	c.Assert(instancecfg.FinishInstanceConfig(&rendered, envConfig), tc.ErrorIsNil)
	cloudcfg, err := cloudinit.New(rendered.Base.OS)
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(&rendered, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(udata.ConfigureJuju(), tc.ErrorIsNil)

	markersPath := filepath.Join(c.MkDir(), "markers")
	lines := []string{"set -e", fmt.Sprintf("MARKERS=%q", markersPath)}
	keepPost := make(map[string]bool, len(posts))
	for _, post := range posts {
		keepPost[post] = true
	}
	stateCmds := 0
	for _, cmd := range cloudcfg.RunCmds() {
		switch {
		case strings.Contains(cmd, stateCmd):
			stateCmds++
			lines = append(lines,
				fmt.Sprintf(`echo state >> "$MARKERS"; (exit %d)`, stateExit))
		case strings.Contains(cmd, "Starting Juju machine agent"):
			lines = append(lines, `echo started >> "$MARKERS"`)
		case cmd == "set -xe" || cmd == "set +xe" || keepPost[cmd]:
			lines = append(lines, cmd)
		default:
			lines = append(lines, ":")
		}
	}
	// The harness is meaningless without the command it replaces.
	c.Assert(stateCmds >= 1, tc.IsTrue,
		tc.Commentf("%q not found in generated commands", stateCmd))

	output, err := exec.CommandContext(
		c.Context(), "/bin/bash", "-c", strings.Join(lines, "\n"),
	).CombinedOutput()
	exitCode := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		c.Assert(ok, tc.IsTrue,
			tc.Commentf("running setup harness: %s\n%s", err, output))
		exitCode = exitErr.ExitCode()
	}
	data, err := os.ReadFile(markersPath)
	if err != nil {
		c.Check(os.IsNotExist(err), tc.IsTrue)
		return exitCode, nil
	}
	return exitCode, strings.Fields(string(data))
}

func (s *cloudinitSuite) TestCloudInitConfigureRecoveryBootstrapWithArchive(c *tc.C) {
	const checksum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	archivePath := filepath.Join(c.MkDir(), "archive.tar.gz")
	c.Assert(os.WriteFile(archivePath, []byte("archive bytes"), 0600), tc.ErrorIsNil)
	envConfig := minimalModelConfig(c)
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)
	instConfig.Bootstrap.RecoveryMode = true
	instConfig.Bootstrap.RecoveryArchivePath = archivePath
	instConfig.Bootstrap.RecoveryArchiveSHA256 = checksum
	instConfig.setMachineID("7")
	instConfig.APIInfo.Tag = nil

	scripts := bootstrapConfigScriptsForConfig(c, instConfig)
	params := getStateInitializationParams(c, scripts)
	c.Check(params.RecoveryMode, tc.IsTrue)
	assertScriptMatch(c, scripts, `install -D -m 600 /dev/null '/var/lib/juju/recovery/archive.tar.gz.partial'
echo -n YXJjaGl2ZSBieXRlcw== \| base64 -d > '/var/lib/juju/recovery/archive.tar.gz.partial'
recovery_sha256=\$\(sha256sum '/var/lib/juju/recovery/archive.tar.gz.partial'\) \|\| exit 1
.*recovery archive checksum mismatch.*
mv -f '/var/lib/juju/recovery/archive.tar.gz.partial' '/var/lib/juju/recovery/archive.tar.gz'`, false)
	assertScriptMatch(c, scripts, "archive-path: /var/lib/juju/recovery/archive.tar.gz", false)
	assertScriptMatch(c, scripts, "sha256: "+checksum, false)
	assertScriptMatch(c, scripts, `machine-name: "7"`, false)
	assertScriptMatch(c, scripts, `node-config: .*recovery-mode: true`, false)
	assertScriptMatch(c, scripts, `jujuagentd recover-state .* --show-log$`, false)
}

type recoveryFileTransporter struct {
	bytesHint string
	bytes     []byte
	fileHint  string
	filePath  string
	files     map[string][]byte
}

func (t *recoveryFileTransporter) SendBytes(hint string, data []byte) string {
	t.bytesHint = hint
	t.bytes = append([]byte(nil), data...)
	if t.files == nil {
		t.files = make(map[string][]byte)
	}
	t.files[hint] = append([]byte(nil), data...)
	return fmt.Sprintf("/tmp/staged-recovery-%d", len(t.files))
}

func (t *recoveryFileTransporter) SendFile(hint, source string) string {
	t.fileHint = hint
	t.filePath = source
	return "/tmp/staged-recovery"
}

func (s *cloudinitSuite) TestRecoveryArchiveUsesBinaryFileTransport(c *tc.C) {
	archive := filepath.Join(c.MkDir(), "backup.tar.gz")
	c.Assert(os.WriteFile(archive, []byte("private backup"), 0600), tc.ErrorIsNil)
	inst := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(minimalModelConfig(c))
	inst.Bootstrap.RecoveryMode = true
	inst.Bootstrap.RecoveryArchivePath = archive
	inst.Bootstrap.RecoveryArchiveSHA256 = "sha256-" + strings.Repeat("a", 64)
	rendered := inst.render()
	cfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	transporter := &recoveryFileTransporter{}
	cfg.SetFileTransporter(transporter)
	udata, err := cloudconfig.NewUserdataConfig(&rendered, cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(udata.ConfigureJuju(), tc.ErrorIsNil)

	c.Check(transporter.bytesHint, tc.Equals, "/var/lib/juju/recovery/archive.tar.gz.partial")
	c.Check(string(transporter.bytes), tc.Equals, "private backup")
	c.Check(transporter.filePath, tc.Equals, "")
	script, err := cfg.RenderScript()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(strings.Contains(script, "install -D -m 600 /dev/null '/var/lib/juju/recovery/archive.tar.gz.partial'"), tc.IsTrue)
	stagedAt := strings.Index(script, "cat '/tmp/staged-recovery-1'")
	recoverAt := strings.Index(script, "jujuagentd recover-state")
	c.Assert(stagedAt >= 0 && recoverAt >= 0, tc.IsTrue)
	c.Check(stagedAt < recoverAt, tc.IsTrue)
}

func (s *cloudinitSuite) TestRecoveryStagesLocalAgentAndArchiveTogether(c *tc.C) {
	archive := filepath.Join(c.MkDir(), "backup.tar.gz")
	agent := filepath.Join(c.MkDir(), "agent.tar.gz")
	c.Assert(os.WriteFile(archive, []byte("backup bytes"), 0600), tc.ErrorIsNil)
	c.Assert(os.WriteFile(agent, []byte("archived agent bytes"), 0600), tc.ErrorIsNil)
	inst := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(minimalModelConfig(c))
	inst.Bootstrap.RecoveryMode = true
	inst.Bootstrap.RecoveryArchivePath = archive
	inst.Bootstrap.RecoveryArchiveSHA256 = strings.Repeat("a", 64)
	rendered := inst.render()
	version := rendered.AgentVersion()
	c.Assert(rendered.SetTools(tools.List{{
		Version: version, URL: "file://" + agent, SHA256: strings.Repeat("b", 64),
	}}), tc.ErrorIsNil)
	cfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	transporter := &recoveryFileTransporter{}
	cfg.SetFileTransporter(transporter)
	udata, err := cloudconfig.NewUserdataConfig(&rendered, cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(udata.ConfigureJuju(), tc.ErrorIsNil)

	c.Check(transporter.files, tc.DeepEquals, map[string][]byte{
		path.Join(rendered.JujuTools(), "tools.tar.gz"): []byte("archived agent bytes"),
		"/var/lib/juju/recovery/archive.tar.gz.partial": []byte("backup bytes"),
	})
	script, err := cfg.RenderScript()
	c.Assert(err, tc.ErrorIsNil)
	agentAt := strings.Index(script, "cat '/tmp/staged-recovery-1'")
	archiveAt := strings.Index(script, "cat '/tmp/staged-recovery-2'")
	recoverAt := strings.Index(script, "jujuagentd recover-state")
	c.Assert(agentAt >= 0 && archiveAt >= 0 && recoverAt >= 0, tc.IsTrue)
	c.Check(agentAt < archiveAt && archiveAt < recoverAt, tc.IsTrue)
}

func (s *cloudinitSuite) TestLargeRecoveryArchiveUsesFileBackedTransport(c *tc.C) {
	archive := filepath.Join(c.MkDir(), "large-backup.tar.gz")
	file, err := os.Create(archive)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(file.Truncate((32<<20)+1), tc.ErrorIsNil)
	c.Assert(file.Close(), tc.ErrorIsNil)
	inst := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(minimalModelConfig(c))
	inst.Bootstrap.RecoveryMode = true
	inst.Bootstrap.RecoveryArchivePath = archive
	inst.Bootstrap.RecoveryArchiveSHA256 = strings.Repeat("a", 64)
	rendered := inst.render()
	cfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	transporter := &recoveryFileTransporter{}
	cfg.SetFileTransporter(transporter)
	udata, err := cloudconfig.NewUserdataConfig(&rendered, cfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(udata.ConfigureJuju(), tc.ErrorIsNil)

	c.Check(transporter.bytes, tc.HasLen, 0)
	c.Check(transporter.fileHint, tc.Equals, "/var/lib/juju/recovery/archive.tar.gz.partial")
	c.Check(transporter.filePath, tc.Equals, archive)

	// Without a file-backed transporter the same archive fails explicitly
	// rather than being loaded into memory or embedded in user data.
	noTransporter, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err = cloudconfig.NewUserdataConfig(&rendered, noTransporter)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(udata.ConfigureJuju(), tc.ErrorMatches,
		"staging recovery archive: file-backed cloud-init transfer not supported")
}

func (s *cloudinitSuite) TestRecoveryRejectsInvalidArchiveInputs(c *tc.C) {
	for _, test := range []struct {
		path, checksum, match string
	}{
		{"/missing/backup", "bad", "invalid recovery archive checksum"},
		{"/missing/backup", strings.Repeat("z", 64), "invalid recovery archive checksum: .*"},
		{"/missing/backup", strings.Repeat("a", 64), "staging recovery archive: opening local file: .*"},
	} {
		inst := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(minimalModelConfig(c))
		inst.Bootstrap.RecoveryMode = true
		inst.Bootstrap.RecoveryArchivePath = test.path
		inst.Bootstrap.RecoveryArchiveSHA256 = test.checksum
		rendered := inst.render()
		cfg, err := cloudinit.New("ubuntu")
		c.Assert(err, tc.ErrorIsNil)
		udata, err := cloudconfig.NewUserdataConfig(&rendered, cfg)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(udata.ConfigureJuju(), tc.ErrorMatches, test.match)
	}
}

func (s *cloudinitSuite) TestCloudInitConfigureBootstrapLogging(c *tc.C) {
	scripts := s.bootstrapConfigScripts(c)
	expected := "jujuagentd bootstrap-state .* --show-log"
	assertScriptMatch(c, scripts, expected, false)
}

func (s *cloudinitSuite) TestCloudInitConfigureBootstrapFeatureFlags(c *tc.C) {
	s.SetFeatureFlags("special", "foo")
	scripts := s.bootstrapConfigScripts(c)
	expected := "JUJU_DEV_FEATURE_FLAGS=foo,special .*/jujuagentd bootstrap-state .*"
	assertScriptMatch(c, scripts, expected, false)
}

func (s *cloudinitSuite) TestCloudInitConfigureRecoveryBootstrap(c *tc.C) {
	envConfig := minimalModelConfig(c)
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)
	instConfig.Bootstrap.StateInitializationParams.RecoveryMode = true
	instConfig.setMachineID("7")
	// Bootstrap instance configs carry no API entity tag; recovery sets the
	// archived machine identity without changing that.
	instConfig.APIInfo.Tag = nil

	paramsData, err := instConfig.Bootstrap.StateInitializationParams.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	var params instancecfg.StateInitializationParams
	c.Assert(params.Unmarshal(paramsData), tc.ErrorIsNil)
	c.Check(params.RecoveryMode, tc.IsTrue)

	scripts := bootstrapConfigScriptsForConfig(c, instConfig)
	// The marker must exist before recover-state runs, and the machine
	// agent service starts only after it. bootstrap-state must never run:
	// it would initialise fresh state on the replacement.
	assertScriptMatch(c, scripts, `install -D -m 600 /dev/null '/var/lib/juju/recovery/params'
jujuagentd recover-state --data-dir '/var/lib/juju' --show-log$
jujuagentd-machine-7`, false)
	// Recovery does not inherit the fresh bootstrap timeout.
	c.Check(strings.Contains(strings.Join(scripts, "\n"), "--timeout"), tc.IsFalse)
	c.Check(strings.Contains(strings.Join(scripts, "\n"), "bootstrap-state"), tc.IsFalse)
	c.Check(scripts, tc.Not(tc.Contains),
		"echo '' > '/var/lib/juju/recovery/params'")
}

// TestCloudInitConfigureBootstrapControllerService checks that the Kubernetes
// controller Service bootstrap configuration survives StateInitializationParams
// marshalling and unmarshalling.
func (s *cloudinitSuite) TestCloudInitConfigureBootstrapControllerService(c *tc.C) {
	envConfig := minimalModelConfig(c)
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)
	params := &instConfig.Bootstrap.StateInitializationParams
	params.ControllerServiceType = "external"
	params.ControllerExternalName = "controller.example.com"
	params.ControllerExternalIPs = []string{"1.2.3.4", "5.6.7.8"}

	data, err := params.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(data), tc.Contains, "controller-service-type: external")

	var got instancecfg.StateInitializationParams
	c.Assert(got.Unmarshal(data), tc.ErrorIsNil)
	c.Check(got.ControllerServiceType, tc.Equals, "external")
	c.Check(got.ControllerExternalName, tc.Equals, "controller.example.com")
	c.Check(got.ControllerExternalIPs, tc.DeepEquals, []string{"1.2.3.4", "5.6.7.8"})
}

// TestCloudInitConfigureBootstrapControllerServiceDefaults checks that unset
// controller Service fields are omitted from marshalled bootstrap parameters.
func (s *cloudinitSuite) TestCloudInitConfigureBootstrapControllerServiceDefaults(c *tc.C) {
	envConfig := minimalModelConfig(c)
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(envConfig)

	data, err := instConfig.Bootstrap.StateInitializationParams.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	// Unset values mean "provider default" and must not be carried.
	c.Check(string(data), tc.Not(tc.Contains), "controller-service-type")
	c.Check(string(data), tc.Not(tc.Contains), "controller-external-name")
	c.Check(string(data), tc.Not(tc.Contains), "controller-external-ips")
}

func (*cloudinitSuite) TestCloudInitConfigureUsesGivenConfig(c *tc.C) {
	// Create a simple cloudinit config with a 'runcmd' statement.
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	script := "test script"
	cloudcfg.AddRunCmd(script)
	envConfig := minimalModelConfig(c)
	testConfig := cloudinitTests[0].cfg.maybeSetModelConfig(envConfig).render()
	udata, err := cloudconfig.NewUserdataConfig(&testConfig, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)
	data, err := cloudcfg.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)

	ciContent := make(map[any]any)
	err = goyaml.Unmarshal(data, &ciContent)
	c.Assert(err, tc.ErrorIsNil)
	// The 'runcmd' statement is at the beginning of the list
	// of 'runcmd' statements.
	runCmd := ciContent["runcmd"].([]any)
	c.Check(runCmd[0], tc.Equals, script)
}

func getScripts(configKeyValue map[any]any) []string {
	var scripts []string
	if bootcmds, ok := configKeyValue["bootcmd"]; ok {
		for _, s := range bootcmds.([]any) {
			scripts = append(scripts, s.(string))
		}
	}
	for _, s := range configKeyValue["runcmd"].([]any) {
		scripts = append(scripts, s.(string))
	}
	return scripts
}

type line struct {
	index int
	line  string
}

func assertScriptMatch(c *tc.C, got []string, expect string, exact bool) {

	// Convert string slice into line struct slice
	assembleLines := func(lines []string, lineProcessor func(string) string) []line {
		var assembledLines []line
		for lineIdx, currLine := range lines {
			if nil != lineProcessor {
				currLine = lineProcessor(currLine)
			}
			assembledLines = append(assembledLines, line{
				index: lineIdx,
				line:  currLine,
			})
		}
		return assembledLines
	}

	pats := assembleLines(strings.Split(strings.Trim(expect, "\n"), "\n"), nil)
	scripts := assembleLines(got, func(line string) string {
		return strings.Replace(line, "\n", "\\n", -1) // make .* work
	})

	// Pop patterns and scripts off the head as we find pairs
	for {
		switch {
		case len(pats) == 0 && len(scripts) == 0:
			return
		case len(pats) == 0:
			if exact {
				c.Fatalf("too many scripts found (got %q at line %d)", scripts[0].line, scripts[0].index)
			}
			return
		case len(scripts) == 0:
			if exact {
				c.Fatalf("too few scripts found (expected %q at line %d)", pats[0].line, pats[0].index)
			}
			c.Fatalf("could not find match for %q\ngot:\n%s", pats[0].line, strings.Join(got, "\n"))
		default:
			ok, err := regexp.MatchString(pats[0].line, scripts[0].line)
			c.Assert(err, tc.ErrorIsNil, tc.Commentf("invalid regexp: %q", pats[0].line))
			if ok {
				pats = pats[1:]
				scripts = scripts[1:]
			} else if exact {
				c.Assert(scripts[0].line, tc.Matches, pats[0].line, tc.Commentf("line %d;\nexpected %q;\ngot %q;\npaths: %#v", scripts[0].index, pats[0].line, scripts[0].line, pats))
			} else {
				scripts = scripts[1:]
			}
		}
	}
}

// checkPackage checks that the cloudinit will or won't install the given
// package, depending on the value of match.
func checkPackage(c *tc.C, x map[any]any, pkg string, match bool) {
	pkgs0 := x["packages"]
	if pkgs0 == nil {
		if match {
			c.Errorf("cloudinit has no entry for packages")
		}
		return
	}

	pkgs := pkgs0.([]any)

	found := false
	for _, p0 := range pkgs {
		p := p0.(string)
		// p might be a space separate list of packages eg 'foo bar qed' so split them up
		manyPkgs := set.NewStrings(strings.Split(p, " ")...)
		hasPkg := manyPkgs.Contains(pkg)
		if p == pkg || hasPkg {
			found = true
			break
		}
	}
	switch {
	case match && !found:
		c.Errorf("package %q not found in %v", pkg, pkgs)
	case !match && found:
		c.Errorf("%q found but not expected in %v", pkg, pkgs)
	}
}

// When mutate is called on a known-good InstanceConfig,
// there should be an error complaining about the missing
// field named by the adjacent err.
var verifyTests = []struct {
	err    string
	mutate func(*instancecfg.InstanceConfig)
}{
	{"invalid machine id", func(cfg *instancecfg.InstanceConfig) {
		cfg.MachineId = "-1"
	}},
	{"invalid bootstrap configuration: missing model configuration", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.ControllerModelConfig = nil
	}},
	{"missing API info", func(cfg *instancecfg.InstanceConfig) {
		cfg.APIInfo = nil
	}},
	{"missing model tag", func(cfg *instancecfg.InstanceConfig) {
		cfg.APIInfo = &api.Info{
			Addrs:  []string{"foo:35"},
			Tag:    names.NewMachineTag("99"),
			CACert: testing.CACert,
		}
	}},
	{"missing API hosts", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap = nil
		cfg.APIInfo = &api.Info{
			Tag:      names.NewMachineTag("99"),
			CACert:   testing.CACert,
			ModelTag: testing.ModelTag,
		}
	}},
	{"invalid bootstrap configuration: missing controller certificate", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.ControllerAgentInfo.Cert = ""
	}},
	{"invalid bootstrap configuration: missing controller private key", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.ControllerAgentInfo.PrivateKey = ""
	}},
	{"invalid bootstrap configuration: missing ca cert private key", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.ControllerAgentInfo.CAPrivateKey = ""
	}},
	{"invalid bootstrap configuration: missing API port", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.ControllerAgentInfo.APIPort = 0
	}},
	{"missing var directory", func(cfg *instancecfg.InstanceConfig) {
		cfg.DataDir = ""
	}},
	{"missing log directory", func(cfg *instancecfg.InstanceConfig) {
		cfg.LogDir = ""
	}},
	{"missing cloud-init output log path", func(cfg *instancecfg.InstanceConfig) {
		cfg.CloudInitOutputLog = ""
	}},
	{"invalid bootstrap configuration: entity tag must be nil when bootstrapping", func(cfg *instancecfg.InstanceConfig) {
		cfg.APIInfo.Tag = names.NewMachineTag("0")
	}},
	{"missing machine nonce", func(cfg *instancecfg.InstanceConfig) {
		cfg.MachineNonce = ""
	}},
	{"missing machine agent service name", func(cfg *instancecfg.InstanceConfig) {
		cfg.MachineAgentServiceName = ""
	}},
	{"invalid bootstrap configuration: missing bootstrap machine instance ID", func(cfg *instancecfg.InstanceConfig) {
		cfg.Bootstrap.BootstrapMachineInstanceId = ""
	}},
}

// TestCloudInitVerify checks that required fields are appropriately
// checked for by NewCloudInit.
func (*cloudinitSuite) TestCloudInitVerify(c *tc.C) {
	toolsList := tools.List{
		newSimpleTools("9.9.9-ubuntu-arble"),
	}

	makeCfgWithoutTools := func() instancecfg.InstanceConfig {
		return instancecfg.InstanceConfig{
			Bootstrap: &instancecfg.BootstrapConfig{
				StateInitializationParams: instancecfg.StateInitializationParams{
					BootstrapMachineInstanceId: "i-bootstrap",
					ControllerModelConfig:      minimalModelConfig(c),
				},
				ControllerAgentInfo: controllerAgentInfo,
			},
			ControllerConfig: controller.Config{},
			ControllerTag:    testing.ControllerTag,
			MachineId:        "99",
			AuthorizedKeys:   "sshkey1",
			Base:             jammy,
			AgentEnvironment: map[string]string{agent.ProviderType: "dummy"},
			APIInfo: &api.Info{
				Addrs:    []string{"host:9999"},
				CACert:   testing.CACert,
				ModelTag: testing.ModelTag,
				Password: "password",
			},
			DataDir:                 jujuDataDir("ubuntu"),
			LogDir:                  jujuLogDir("ubuntu"),
			MetricsSpoolDir:         metricsSpoolDir("ubuntu"),
			Jobs:                    normalMachineJobs,
			CloudInitOutputLog:      cloudInitOutputLog("jammy"),
			MachineNonce:            "FAKE_NONCE",
			MachineAgentServiceName: "jujuagentd-machine-99",
		}
	}

	// check that the base configuration does not give an error
	ci, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)

	// check that missing tools causes an error.
	cfg := makeCfgWithoutTools()
	udata, err := cloudconfig.NewUserdataConfig(&cfg, ci)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorMatches, "invalid machine configuration: missing agent binaries")

	for i, test := range verifyTests {
		c.Logf("test %d. %s", i, test.err)
		cfg := makeCfgWithoutTools()
		err := cfg.SetTools(toolsList)
		c.Assert(err, tc.ErrorIsNil)

		// check that the base configuration does not give an error
		udata, err := cloudconfig.NewUserdataConfig(&cfg, ci)
		c.Assert(err, tc.ErrorIsNil)
		err = udata.Configure()
		c.Assert(err, tc.ErrorIsNil)

		test.mutate(&cfg)
		udata, err = cloudconfig.NewUserdataConfig(&cfg, ci)
		c.Assert(err, tc.ErrorIsNil)
		err = udata.Configure()
		c.Check(err, tc.ErrorMatches, "invalid machine configuration: "+test.err)
	}
}

func (*cloudinitSuite) createInstanceConfig(c *tc.C, environConfig *config.Config) *instancecfg.InstanceConfig {
	machineId := "42"
	machineNonce := "fake-nonce"
	apiInfo := jujutesting.FakeAPIInfo(machineId)
	instanceConfig, err := instancecfg.NewInstanceConfig(testing.ControllerTag, machineId, machineNonce,
		imagemetadata.ReleasedStream, jammy, apiInfo)
	c.Assert(err, tc.ErrorIsNil)
	instanceConfig.SetTools(tools.List{
		&tools.Tools{
			Version: semversion.MustParseBinary("2.3.4-ubuntu-amd64"),
			URL:     "http://tools.testing.invalid/2.3.4-ubuntu-amd64.tgz",
		},
	})
	err = instancecfg.FinishInstanceConfig(instanceConfig, environConfig)
	c.Assert(err, tc.ErrorIsNil)
	return instanceConfig
}

func (s *cloudinitSuite) TestAptProxyNotWrittenIfNotSet(c *tc.C) {
	environConfig := minimalModelConfig(c)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)

	cmds := cloudcfg.BootCmds()
	c.Assert(cmds, tc.IsNil)
}

func (s *cloudinitSuite) TestAptProxyWritten(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		"apt-http-proxy": "http://user@10.0.0.1",
	})
	c.Assert(err, tc.ErrorIsNil)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)

	cmds := cloudcfg.BootCmds()
	expected := "echo 'Acquire::http::Proxy \"http://user@10.0.0.1\";' > /etc/apt/apt.conf.d/95-juju-proxy-settings"
	c.Assert(cmds, tc.DeepEquals, []string{expected})
}

func (s *cloudinitSuite) TestProxyWritten(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		"http-proxy": "http://user@10.0.0.1",
		"no-proxy":   "localhost,10.0.3.1",
	})
	c.Assert(err, tc.ErrorIsNil)
	instanceCfg := s.createInstanceConfig(c, environConfig)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)

	cmds := cloudcfg.RunCmds()
	first := cloudconfig.JujuProxyProfileScript
	expected := []string{
		`export http_proxy=http://user@10.0.0.1`,
		`export HTTP_PROXY=http://user@10.0.0.1`,
		`export no_proxy=0.1.2.3,10.0.3.1,localhost`,
		`export NO_PROXY=0.1.2.3,10.0.3.1,localhost`,
		``,
		`(echo 'export http_proxy=http://user@10.0.0.1
export HTTP_PROXY=http://user@10.0.0.1
export no_proxy=0.1.2.3,10.0.3.1,localhost
export NO_PROXY=0.1.2.3,10.0.3.1,localhost
' > /etc/juju-proxy.conf && chmod 0644 /etc/juju-proxy.conf)`,
		`echo '# To allow juju to control the global systemd proxy settings,
# create symbolic links to this file from within /etc/systemd/system.conf.d/
# and /etc/systemd/users.conf.d/.
[Manager]
DefaultEnvironment="http_proxy=http://user@10.0.0.1" "HTTP_PROXY=http://user@10.0.0.1" "no_proxy=0.1.2.3,10.0.3.1,localhost" "NO_PROXY=0.1.2.3,10.0.3.1,localhost" 
' > /etc/juju-proxy-systemd.conf`,
	}
	found := false
	for i, cmd := range cmds {
		if cmd == first {
			c.Assert(cmds[i+1:i+8], tc.DeepEquals, expected, tc.Commentf("obtained (%s)", cmds[i+1:i+8]))
			found = true
			break
		}
	}
	c.Logf("\n%s\n", cmds)
	c.Assert(found, tc.IsTrue)
}

// Ensure the bootstrap curl which fetch tools respects the proxy settings
func (s *cloudinitSuite) TestProxyArgsAddedToCurlCommand(c *tc.C) {
	instcfg := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(
		minimalModelConfig(c),
	).render()
	instcfg.JujuProxySettings = proxy.Settings{
		Http: "0.1.2.3",
	}

	// create the cloud configuration
	cldcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)

	// create the user data configuration setup
	udata, err := cloudconfig.NewUserdataConfig(&instcfg, cldcfg)
	c.Assert(err, tc.ErrorIsNil)

	// configure the user data
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)

	// check to see that the first boot curl command to download tools
	// respects the configured proxy settings.
	cmds := cldcfg.RunCmds()
	expectedCurlCommand := "curl -sSf --retry 10 --proxy 0.1.2.3 -o $bin/tools.tar.gz"
	assertCommandsContain(c, cmds, expectedCurlCommand)
}

// search a list of first boot commands to ensure it contains the specified curl
// command.
func assertCommandsContain(c *tc.C, runCmds []string, str string) {
	found := false
	for _, runCmd := range runCmds {
		if strings.Contains(runCmd, str) {
			found = true
		}
	}
	c.Logf("expecting to find %q in %#v", str, runCmds)
	c.Assert(found, tc.IsTrue)
}

func (s *cloudinitSuite) TestAptMirror(c *tc.C) {
	environConfig := minimalModelConfig(c)
	environConfig, err := environConfig.Apply(map[string]any{
		"apt-mirror": "http://my.archive.ubuntu.com/ubuntu",
	})
	c.Assert(err, tc.ErrorIsNil)
	s.testAptMirror(c, environConfig, "http://my.archive.ubuntu.com/ubuntu")
}

func (s *cloudinitSuite) TestAptMirrorNotSet(c *tc.C) {
	environConfig := minimalModelConfig(c)
	s.testAptMirror(c, environConfig, "")
}

func (s *cloudinitSuite) testAptMirror(c *tc.C, cfg *config.Config, expect string) {
	instanceCfg := s.createInstanceConfig(c, cfg)
	cloudcfg, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	udata, err := cloudconfig.NewUserdataConfig(instanceCfg, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)
	//mirror, ok := cloudcfg.AptMirror()
	mirror := cloudcfg.PackageMirror()
	c.Assert(mirror, tc.Equals, expect)
	//c.Assert(ok, tc.Equals, expect != "")
}

var serverCert = []byte(`
SERVER CERT
-----BEGIN CERTIFICATE-----
MIIBdzCCASOgAwIBAgIBADALBgkqhkiG9w0BAQUwHjENMAsGA1UEChMEanVqdTEN
MAsGA1UEAxMEcm9vdDAeFw0xMjExMDgxNjIyMzRaFw0xMzExMDgxNjI3MzRaMBwx
DDAKBgNVBAoTA2htbTEMMAoGA1UEAxMDYW55MFowCwYJKoZIhvcNAQEBA0sAMEgC
QQCACqz6JPwM7nbxAWub+APpnNB7myckWJ6nnsPKi9SipP1hyhfzkp8RGMJ5Uv7y
8CSTtJ8kg/ibka1VV8LvP9tnAgMBAAGjUjBQMA4GA1UdDwEB/wQEAwIAsDAdBgNV
HQ4EFgQU6G1ERaHCgfAv+yoDMFVpDbLOmIQwHwYDVR0jBBgwFoAUP/mfUdwOlHfk
fR+gLQjslxf64w0wCwYJKoZIhvcNAQEFA0EAbn0MaxWVgGYBomeLYfDdb8vCq/5/
G/2iCUQCXsVrBparMLFnor/iKOkJB5n3z3rtu70rFt+DpX6L8uBR3LB3+A==
-----END CERTIFICATE-----
`[1:])

var serverKey = []byte(`
SERVER KEY
-----BEGIN RSA PRIVATE KEY-----
MIIBPAIBAAJBAIAKrPok/AzudvEBa5v4A+mc0HubJyRYnqeew8qL1KKk/WHKF/OS
nxEYwnlS/vLwJJO0nySD+JuRrVVXwu8/22cCAwEAAQJBAJsk1F0wTRuaIhJ5xxqw
FIWPFep/n5jhrDOsIs6cSaRbfIBy3rAl956pf/MHKvf/IXh7KlG9p36IW49hjQHK
7HkCIQD2CqyV1ppNPFSoCI8mSwO8IZppU3i2V4MhpwnqHz3H0wIhAIU5XIlhLJW8
TNOaFMEia/TuYofdwJnYvi9t0v4UKBWdAiEA76AtvjEoTpi3in/ri0v78zp2/KXD
JzPMDvZ0fYS30ukCIA1stlJxpFiCXQuFn0nG+jH4Q52FTv8xxBhrbLOFvHRRAiEA
2Vc9NN09ty+HZgxpwqIA1fHVuYJY9GMPG1LnTnZ9INg=
-----END RSA PRIVATE KEY-----
`[1:])

func (*cloudinitSuite) TestToolsDownloadCommand(c *tc.C) {
	command := cloudconfig.ToolsDownloadCommand("download", []string{"a", "b", "c"})

	expected := `
n=1
while true; do

    echo "Attempt $n to download agent binaries from 'a'...\n"
    download 'a' && echo "Agent binaries downloaded successfully." && break

    echo "Attempt $n to download agent binaries from 'b'...\n"
    download 'b' && echo "Agent binaries downloaded successfully." && break

    echo "Attempt $n to download agent binaries from 'c'...\n"
    download 'c' && echo "Agent binaries downloaded successfully." && break

    echo "Download failed, retrying in 15s"
    sleep 15
    n=$((n+1))
done`
	c.Assert(command, tc.Equals, expected)
}

func expectedUbuntuUser(groups, keys []string) map[string]any {
	user := map[string]any{
		"name":        "ubuntu",
		"lock_passwd": true,
		"shell":       "/bin/bash",
		"sudo":        "ALL=(ALL) NOPASSWD:ALL",
	}
	if groups != nil {
		user["groups"] = groups
	}
	if keys != nil {
		user["ssh_authorized_keys"] = keys
	}
	return map[string]any{
		"users": []map[string]any{user},
	}
}

func (*cloudinitSuite) TestSetUbuntuUserJammy(c *tc.C) {
	ci, err := cloudinit.New("ubuntu")
	c.Assert(err, tc.ErrorIsNil)
	cloudconfig.SetUbuntuUser(ci, "akey")
	data, err := ci.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)
	keys := []string{"akey"}
	expected := expectedUbuntuUser(cloudconfig.UbuntuGroups, keys)
	c.Assert(string(data), tc.YAMLEquals, expected)
}

func (*cloudinitSuite) TestCloudInitBootstrapInitialSSHKeys(c *tc.C) {
	instConfig := makeBootstrapConfig(jammy, 0).maybeSetModelConfig(
		minimalModelConfig(c),
	).render()
	instConfig.Bootstrap.InitialSSHHostKeys = instancecfg.SSHHostKeys{{
		Private:            "private",
		Public:             "public",
		PublicKeyAlgorithm: ssh.KeyAlgoRSA,
	}}
	cloudcfg, err := cloudinit.New(instConfig.Base.OS)
	c.Assert(err, tc.ErrorIsNil)

	udata, err := cloudconfig.NewUserdataConfig(&instConfig, cloudcfg)
	c.Assert(err, tc.ErrorIsNil)
	err = udata.Configure()
	c.Assert(err, tc.ErrorIsNil)
	data, err := cloudcfg.RenderYAML()
	c.Assert(err, tc.ErrorIsNil)

	configKeyValues := make(map[any]any)
	err = goyaml.Unmarshal(data, &configKeyValues)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(configKeyValues["ssh_keys"], tc.DeepEquals, map[any]any{
		"rsa_private": "private",
		"rsa_public":  "public",
	})

	cmds := cloudcfg.BootCmds()
	c.Assert(cmds, tc.DeepEquals, []string{
		`echo 'Regenerating SSH host keys' >&$JUJU_PROGRESS_FD`,
		`rm /etc/ssh/ssh_host_*_key*`,
		`ssh-keygen -t rsa -N "" -f /etc/ssh/ssh_host_rsa_key`,
		`ssh-keygen -t ecdsa -N "" -f /etc/ssh/ssh_host_ecdsa_key`,
		`ssh-keygen -t ed25519 -N "" -f /etc/ssh/ssh_host_ed25519_key || true`,
		`service ssh reload`,
	})
}

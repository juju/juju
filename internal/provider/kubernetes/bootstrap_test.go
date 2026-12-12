// Copyright 2019 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package kubernetes_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	jujuclock "github.com/juju/clock"
	"github.com/juju/clock/testclock"
	"github.com/juju/errors"
	"github.com/juju/proxy"
	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8sstorage "k8s.io/api/storage/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	clientkubernetes "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
	k8sclientexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/pointer"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/api"
	"github.com/juju/juju/cloud"
	"github.com/juju/juju/controller"
	k8sannotations "github.com/juju/juju/core/annotations"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/semversion"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/bootstrap"
	"github.com/juju/juju/environs/config"
	envtesting "github.com/juju/juju/environs/testing"
	"github.com/juju/juju/internal/cloudconfig"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/cloudconfig/podcfg"
	"github.com/juju/juju/internal/docker"
	"github.com/juju/juju/internal/featureflag"
	"github.com/juju/juju/internal/provider/kubernetes"
	k8sexec "github.com/juju/juju/internal/provider/kubernetes/exec"
	"github.com/juju/juju/internal/provider/kubernetes/mocks"
	k8swatcher "github.com/juju/juju/internal/provider/kubernetes/watcher"
	k8swatchertest "github.com/juju/juju/internal/provider/kubernetes/watcher/test"
	internalrecovery "github.com/juju/juju/internal/recovery"
	coretesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/juju/osenv"
)

type bootstrapSuite struct {
	fakeClientSuite
	coretesting.JujuOSEnvSuite

	controllerCfg controller.Config
	pcfg          *podcfg.ControllerPodConfig

	controllerStackerGetter func() kubernetes.ControllerStackerForTest
}

func TestBootstrapSuite(t *testing.T) {
	tc.Run(t, &bootstrapSuite{})
}

func (s *bootstrapSuite) SetUpTest(c *tc.C) {
	s.fakeClientSuite.SetUpTest(c)
	s.JujuOSEnvSuite.SetUpTest(c)
	s.SetFeatureFlags(featureflag.DeveloperMode)
	s.broker = nil

	controllerName := "controller-1"
	s.namespace = controllerName

	cfg, err := config.New(config.UseDefaults, coretesting.FakeConfig().Merge(coretesting.Attrs{
		config.NameKey:   "controller-1",
		"logging-config": "<root>=WARNING;juju.bootstrap=INFO",
	}))
	c.Assert(err, tc.ErrorIsNil)
	s.cfg = cfg

	s.controllerCfg = coretesting.FakeControllerConfig()
	s.controllerCfg[controller.CAASImageRepo] = ""
	pcfg, err := podcfg.NewBootstrapControllerPodConfig(
		s.controllerCfg, controllerName, "ubuntu", constraints.MustParse("root-disk=10000M mem=4000M"))
	c.Assert(err, tc.ErrorIsNil)

	current := jujuversion.Current
	current.Build = 666
	pcfg.JujuVersion = current
	pcfg.APIInfo = &api.Info{
		Password: "password",
		CACert:   coretesting.CACert,
		ModelTag: coretesting.ModelTag,
	}
	pcfg.Bootstrap.ControllerModelConfig = s.cfg
	pcfg.Bootstrap.BootstrapMachineInstanceId = "instance-id"
	pcfg.Bootstrap.ControllerAgentInfo = controller.ControllerAgentInfo{
		Cert:         coretesting.ServerCert,
		PrivateKey:   coretesting.ServerKey,
		CAPrivateKey: coretesting.CAKey,
		APIPort:      456,
	}
	pcfg.Bootstrap.ControllerAgentInfo = controller.ControllerAgentInfo{
		Cert:         coretesting.ServerCert,
		PrivateKey:   coretesting.ServerKey,
		CAPrivateKey: coretesting.CAKey,
		APIPort:      456,
	}
	pcfg.Bootstrap.ControllerConfig = s.controllerCfg
	s.pcfg = pcfg
	if s.pcfg.AgentEnvironment == nil {
		s.pcfg.AgentEnvironment = make(map[string]string)
	}
	s.pcfg.AgentEnvironment[agent.LoggingOverride] = "juju.bootstrap=TRACE"
	s.controllerStackerGetter = func() kubernetes.ControllerStackerForTest {
		controllerStacker, err := kubernetes.NewcontrollerStackForTest(
			envtesting.BootstrapContext(c.Context(), c), "juju-controller-test", "some-storage", s.broker, s.pcfg,
		)
		c.Assert(err, tc.ErrorIsNil)
		return controllerStacker
	}
}

func (s *bootstrapSuite) TearDownTest(c *tc.C) {
	s.pcfg = nil
	s.controllerCfg = nil
	s.controllerStackerGetter = nil
	s.fakeClientSuite.TearDownTest(c)
	s.JujuOSEnvSuite.TearDownTest(c)
}

func (s *bootstrapSuite) TestFindControllerNamespace(c *tc.C) {
	tests := []struct {
		Namespace      core.Namespace
		ModelName      string
		ControllerUUID string
	}{
		{
			Namespace: core.Namespace{
				ObjectMeta: v1.ObjectMeta{
					Name: "controller-tlm",
					Annotations: map[string]string{
						"juju.io/controller": "abcd",
					},
					Labels: map[string]string{
						"juju-model": "controller",
					},
				},
			},
			ModelName:      "controller",
			ControllerUUID: "abcd",
		},
		{
			Namespace: core.Namespace{
				ObjectMeta: v1.ObjectMeta{
					Name: "controller-tlm",
					Annotations: map[string]string{
						"controller.juju.is/id": "abcd",
					},
					Labels: map[string]string{
						"model.juju.is/name": "controller",
					},
				},
			},
			ModelName:      "controller",
			ControllerUUID: "abcd",
		},
	}

	for _, test := range tests {
		client := fake.NewSimpleClientset()
		_, err := client.CoreV1().Namespaces().Create(
			c.Context(),
			&test.Namespace,
			v1.CreateOptions{},
		)
		c.Assert(err, tc.ErrorIsNil)
		ns, err := kubernetes.FindControllerNamespace(
			c.Context(), client, test.ControllerUUID)
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(ns, tc.DeepEquals, &test.Namespace)
	}
}

type svcSpecTC struct {
	cloudType string
	spec      *kubernetes.ControllerServiceSpec
	errStr    string
	cfg       *podcfg.BootstrapConfig
}

func (s *bootstrapSuite) TestGetControllerSvcSpec(c *tc.C) {
	s.namespace = "controller-1"

	getCfg := func(externalName, controllerServiceType string, controllerExternalIPs []string) *podcfg.BootstrapConfig {
		o := new(podcfg.BootstrapConfig)
		*o = *s.pcfg.Bootstrap
		if len(externalName) > 0 {
			o.ControllerExternalName = externalName
		}
		if len(controllerServiceType) > 0 {
			o.ControllerServiceType = controllerServiceType
		}
		if len(controllerExternalIPs) > 0 {
			o.ControllerExternalIPs = controllerExternalIPs
		}
		return o
	}

	for i, t := range []svcSpecTC{
		{
			cloudType: "azure",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
			},
		},
		{
			cloudType: "ec2",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
				Annotations: k8sannotations.New(nil).
					Add("service.beta.kubernetes.io/aws-load-balancer-backend-protocol", "tcp"),
			},
		},
		{
			cloudType: "gce",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
			},
		},
		{
			cloudType: "microk8s",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeClusterIP,
			},
		},
		{
			cloudType: "openstack",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
			},
		},
		{
			cloudType: "maas",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
			},
		},
		{
			cloudType: "lxd",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeClusterIP,
			},
		},
		{
			cloudType: "unknown-cloud",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeClusterIP,
			},
		},
		{
			cloudType: "microk8s",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType: core.ServiceTypeLoadBalancer,
				ExternalIP:  "1.1.1.1",
				ExternalIPs: []string{"1.1.1.1"},
			},
			cfg: getCfg("", "loadbalancer", []string{"1.1.1.1"}),
		},
		{
			cloudType: "microk8s",
			errStr:    `external name "example.com" provided but service type was set to "LoadBalancer"`,
			cfg:       getCfg("example.com", "loadbalancer", []string{"1.1.1.1"}),
		},
		{
			cloudType: "microk8s",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType:  core.ServiceTypeExternalName,
				ExternalName: "example.com",
				ExternalIPs:  []string{"1.1.1.1"},
			},
			cfg: getCfg("example.com", "external", []string{"1.1.1.1"}),
		},
		{
			cloudType: "microk8s",
			spec: &kubernetes.ControllerServiceSpec{
				ServiceType:  core.ServiceTypeExternalName,
				ExternalName: "example.com",
			},
			cfg: getCfg("example.com", "external", nil),
		},
	} {
		c.Logf("testing %d %q", i, t.cloudType)
		spec, err := s.controllerStackerGetter().GetControllerSvcSpec(t.cloudType, t.cfg)
		if len(t.errStr) == 0 {
			c.Check(err, tc.ErrorIsNil)
		} else {
			c.Check(err, tc.ErrorMatches, t.errStr)
		}
		c.Check(spec, tc.DeepEquals, t.spec)
	}
}

func (s *bootstrapSuite) TestControllerSpecWaitsForLocalControllerCharm(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.Timeout = 10 * time.Minute
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"

	spec := s.controllerStackerGetter().BuildContainerSpecForController(c)
	var apiServer *core.Container
	for i := range spec.Containers {
		if spec.Containers[i].Name == "api-server" {
			apiServer = &spec.Containers[i]
			break
		}
	}
	c.Assert(apiServer, tc.NotNil)
	c.Assert(apiServer.Args, tc.HasLen, 2)

	startup := apiServer.Args[1]
	c.Check(startup, tc.Contains, "mkdir -p $JUJU_DATA_DIR/charms")
	c.Check(startup, tc.Contains, "until test -e $JUJU_DATA_DIR/charms/controller.charm; do sleep 1; done")
	c.Check(startup, tc.Contains, "$JUJU_TOOLS_DIR/jujuagentd bootstrap-state --data-dir $JUJU_DATA_DIR --debug --timeout 10m0s")
	c.Check(startup, tc.Not(tc.Contains), "test -e $JUJU_DATA_DIR/agents/controller-0/agent.conf ||")
	c.Check(startup, tc.Not(tc.Contains), "recovery/params")
}

func (s *bootstrapSuite) TestControllerSpecRecoveryMode(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.Timeout = 10 * time.Minute
	s.pcfg.Bootstrap.RecoveryMode = true

	spec := s.controllerStackerGetter().BuildContainerSpecForController(c)
	var apiServer *core.Container
	for i := range spec.Containers {
		if spec.Containers[i].Name == "api-server" {
			apiServer = &spec.Containers[i]
			break
		}
	}
	c.Assert(apiServer, tc.NotNil)
	c.Assert(apiServer.Args, tc.HasLen, 2)

	startup := apiServer.Args[1]
	c.Check(startup, tc.Contains, "$JUJU_TOOLS_DIR/jujuagentd recover-state --data-dir $JUJU_DATA_DIR --debug")
	c.Check(startup, tc.Not(tc.Contains), "jujuagentd bootstrap-state")
	c.Check(startup, tc.Not(tc.Contains), "--timeout")
	c.Check(startup, tc.Not(tc.Contains), "install -D")
	testRecoveryContainerRestarts(c, startup)
	var configSeed *core.Container
	for i := range spec.InitContainers {
		if spec.InitContainers[i].Name == "controller-config-seed" {
			configSeed = &spec.InitContainers[i]
			break
		}
	}
	c.Assert(configSeed, tc.NotNil)
	c.Assert(configSeed.Args, tc.HasLen, 1)
	testRecoveryConfigSeed(c, configSeed.Args[0])
	c.Assert(apiServer.StartupProbe, tc.NotNil)
	c.Check(apiServer.StartupProbe.FailureThreshold, tc.Equals, int32(400))

	for _, tcThreshold := range []struct {
		timeout time.Duration
		want    int32
	}{
		{timeout: 10 * time.Second, want: 204},
		{timeout: 0, want: 200},
	} {
		s.pcfg.Bootstrap.Timeout = tcThreshold.timeout
		probeSpec := s.controllerStackerGetter().BuildContainerSpecForController(c)
		var probeAPIServer *core.Container
		for i := range probeSpec.Containers {
			if probeSpec.Containers[i].Name == "api-server" {
				probeAPIServer = &probeSpec.Containers[i]
				break
			}
		}
		c.Assert(probeAPIServer, tc.NotNil)
		c.Assert(probeAPIServer.StartupProbe, tc.NotNil)
		c.Check(probeAPIServer.StartupProbe.FailureThreshold, tc.Equals, tcThreshold.want)
	}
	paramsData, err := s.pcfg.Bootstrap.StateInitializationParams.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	var params instancecfg.StateInitializationParams
	c.Assert(params.Unmarshal(paramsData), tc.ErrorIsNil)
	c.Check(params.RecoveryMode, tc.IsTrue)
}

// TestBootstrapParamsControllerService checks that the Kubernetes controller
// Service bootstrap configuration is carried in the bootstrap-params content
// the agent reads.
func (s *bootstrapSuite) TestBootstrapParamsControllerService(c *tc.C) {
	s.pcfg.Bootstrap.ControllerServiceType = "external"
	s.pcfg.Bootstrap.ControllerExternalName = "controller.example.com"
	s.pcfg.Bootstrap.ControllerExternalIPs = []string{"1.2.3.4", "5.6.7.8"}

	paramsData, err := s.pcfg.Bootstrap.StateInitializationParams.Marshal()
	c.Assert(err, tc.ErrorIsNil)
	var params instancecfg.StateInitializationParams
	c.Assert(params.Unmarshal(paramsData), tc.ErrorIsNil)
	c.Check(params.ControllerServiceType, tc.Equals, "external")
	c.Check(params.ControllerExternalName, tc.Equals, "controller.example.com")
	c.Check(params.ControllerExternalIPs, tc.DeepEquals, []string{"1.2.3.4", "5.6.7.8"})
}

// TestCreateControllerServiceRecoveryMode checks that the controller Service
// created for a replacement controller keeps the exposure recovered from the
// archive: recovery mode does not alter the service spec.
func (s *bootstrapSuite) TestCreateControllerServiceRecoveryMode(c *tc.C) {
	s.pcfg.Bootstrap.RecoveryMode = true
	s.pcfg.Bootstrap.ControllerServiceType = "external"
	s.pcfg.Bootstrap.ControllerExternalName = "controller.example.com"
	s.pcfg.Bootstrap.ControllerExternalIPs = []string{"1.2.3.4", "5.6.7.8"}

	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, nil)

	err := s.controllerStackerGetter().CreateControllerService(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	svc, err := s.mockServices.Get(c.Context(), "juju-controller-test-service", v1.GetOptions{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(svc.Spec.Type, tc.Equals, core.ServiceTypeExternalName)
	c.Check(svc.Spec.ExternalName, tc.Equals, "controller.example.com")
	c.Check(svc.Spec.ExternalIPs, tc.DeepEquals, []string{"1.2.3.4", "5.6.7.8"})
	c.Check(svc.Spec.LoadBalancerIP, tc.Equals, "")
}

// testRecoveryContainerRestarts executes the generated api-server entry point
// with stand-ins for jujuagentd, Pebble and sleep across simulated container
// restarts sharing one data directory.
func testRecoveryContainerRestarts(c *tc.C, startup string) {
	dir := c.MkDir()
	binDir := filepath.Join(dir, "bin")
	c.Assert(os.MkdirAll(binDir, 0700), tc.ErrorIsNil)
	agentPath := filepath.Join(dir, "jujuagentd")
	pebblePath := filepath.Join(dir, "pebble")
	sleepPath := filepath.Join(binDir, "sleep")

	c.Assert(os.WriteFile(agentPath, []byte(`#!/bin/sh
echo "$*"
if [ -n "$WRITE_STARTED" ]; then
    started="$JUJU_DATA_DIR/$WRITE_STARTED"
    mkdir -p "${started%/*}"
    : > "$started"
fi
if [ -n "$WRITE_INITIALISED" ]; then
    initialised="$JUJU_DATA_DIR/$WRITE_INITIALISED"
    mkdir -p "${initialised%/*}"
    : > "$initialised"
fi
exit "$RECOVER_EXIT"
`), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(pebblePath, []byte("#!/bin/sh\necho pebble\n"), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(sleepPath, []byte(`#!/bin/sh
echo "sleep $*"
if [ -z "$CREATE_ON_SLEEP" ] || [ -e "$CREATE_ON_SLEEP" ]; then
    echo "unexpected sleep waiting for $CREATE_ON_SLEEP" >&2
    kill -TERM "$PPID"
    exit 1
fi
mkdir -p "${CREATE_ON_SLEEP%/*}"
: > "$CREATE_ON_SLEEP"
`), 0700), tc.ErrorIsNil)

	type runOpts struct {
		dataDir          string
		host             string
		recoverExit      string
		writeStarted     string
		writeInitialised string
		createOnSleep    string
	}
	run := func(opts runOpts) (string, error) {
		script := strings.NewReplacer(
			"/opt/jujuagentd", agentPath,
			"/opt/pebble", pebblePath,
			"/var/lib/pebble", filepath.Join(dir, "layers"),
			"/var/lib/juju", opts.dataDir,
		).Replace(startup)
		pathEnv := os.Getenv("PATH")
		if pathEnv == "" {
			pathEnv = "/usr/bin:/bin"
		}
		cmd := exec.CommandContext(c.Context(), "/bin/sh", "-c", script)
		cmd.Env = append(cmd.Environ(),
			"PATH="+binDir+string(os.PathListSeparator)+pathEnv,
			"HOSTNAME="+opts.host,
			"RECOVER_EXIT="+opts.recoverExit,
			"WRITE_STARTED="+opts.writeStarted,
			"WRITE_INITIALISED="+opts.writeInitialised,
			"CREATE_ON_SLEEP="+opts.createOnSleep,
		)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	// Initial controller-0 boot waits for the uploaded archive before running
	// recover-state. A failure before initialisation-started is written
	// propagates its exit status without starting Pebble, so the next restart
	// retries recover-state.
	data := filepath.Join(dir, "retry-then-complete")
	params := filepath.Join(data, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(params), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(params, []byte("archive-path: placeholder\n"), 0o600), tc.ErrorIsNil)
	archive := filepath.Join(data, internalrecovery.ArchiveFile)
	recoverLine := "recover-state --data-dir " + data + " --debug\n"
	out, err := run(runOpts{
		dataDir:       data,
		host:          "controller-0",
		recoverExit:   "42",
		createOnSleep: archive,
	})
	c.Assert(err, tc.ErrorMatches, "exit status 42")
	c.Check(out, tc.Equals, "sleep 1\n"+recoverLine)

	// Once the archive is present, a clean retry claims initialisation,
	// finishes recover-state (writing initialisation-complete) and hands off
	// to Pebble without waiting again.
	out, err = run(runOpts{
		dataDir:          data,
		host:             "controller-0",
		recoverExit:      "0",
		writeStarted:     internalrecovery.StartedFile,
		writeInitialised: internalrecovery.InitialisedFile,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, recoverLine+"pebble\n")

	// A container restart in the window after recover-state succeeds and
	// before the running agent writes recovery/agent-waiting must skip
	// archive waiting and recover-state and start Pebble directly.
	out, err = run(runOpts{
		dataDir:     data,
		host:        "controller-0",
		recoverExit: "42",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "pebble\n")

	// Removing the archive after completion (as finalisation does) still
	// starts Pebble directly on restart without waiting on the archive.
	c.Assert(os.Remove(archive), tc.ErrorIsNil)
	out, err = run(runOpts{
		dataDir:     data,
		host:        "controller-0",
		recoverExit: "42",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "pebble\n")

	// Once the running agent acknowledges the import fence, restarts still
	// start Pebble directly.
	waiting := filepath.Join(data, agent.RecoveryAgentWaitingFile)
	c.Assert(os.WriteFile(waiting, nil, 0600), tc.ErrorIsNil)
	out, err = run(runOpts{
		dataDir:     data,
		host:        "controller-0",
		recoverExit: "42",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "pebble\n")

	// Once state import completes and removes the entire recovery directory
	// (leaving controller-0/agent.conf in place), restarts skip recovery setup
	// and start Pebble directly without waiting for the archive.
	agentConf := filepath.Join(data, "agents", "controller-0", "agent.conf")
	c.Assert(os.MkdirAll(filepath.Dir(agentConf), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(agentConf, []byte("agent-config"), 0o600), tc.ErrorIsNil)
	c.Assert(os.RemoveAll(filepath.Join(data, "recovery")), tc.ErrorIsNil)
	out, err = run(runOpts{
		dataDir:     data,
		host:        "controller-0",
		recoverExit: "42",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "pebble\n")

	// A crash or failure after initialisation-started is written (without
	// initialisation-complete) must fail closed on container restart: neither
	// replaying recover-state nor starting Pebble.
	interrupted := filepath.Join(dir, "interrupted")
	interruptedArchive := filepath.Join(interrupted, internalrecovery.ArchiveFile)
	c.Assert(os.MkdirAll(filepath.Dir(interruptedArchive), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(interruptedArchive, nil, 0600), tc.ErrorIsNil)
	out, err = run(runOpts{
		dataDir:      interrupted,
		host:         "controller-0",
		recoverExit:  "23",
		writeStarted: internalrecovery.StartedFile,
	})
	c.Assert(err, tc.ErrorMatches, "exit status 23")
	c.Check(out, tc.Equals, "recover-state --data-dir "+interrupted+" --debug\n")

	// Restarting after that crash fails closed with the archive still present,
	// without replaying recover-state or starting Pebble.
	out, err = run(runOpts{
		dataDir:     interrupted,
		host:        "controller-0",
		recoverExit: "0",
	})
	c.Assert(err, tc.ErrorMatches, "exit status 1")
	c.Check(out, tc.Equals, "recovery initialisation was already started; provision a new replacement\n")

	// Even without the archive, with agent.conf present, or with a non-regular
	// entry at initialisation-complete, restart still fails closed without
	// waiting on the archive or starting Pebble.
	interruptedConf := filepath.Join(interrupted, "agents", "controller-0", "agent.conf")
	c.Assert(os.MkdirAll(filepath.Dir(interruptedConf), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(interruptedConf, []byte("agent-config"), 0o600), tc.ErrorIsNil)
	c.Assert(os.Remove(interruptedArchive), tc.ErrorIsNil)
	c.Assert(os.MkdirAll(filepath.Join(interrupted, internalrecovery.InitialisedFile), 0700), tc.ErrorIsNil)
	out, err = run(runOpts{
		dataDir:     interrupted,
		host:        "controller-0",
		recoverExit: "0",
	})
	c.Assert(err, tc.ErrorMatches, "exit status 1")
	c.Check(out, tc.Equals, "recovery initialisation was already started; provision a new replacement\n")
	// and are unaffected by controller-0's recovery markers.
	replica := filepath.Join(dir, "replica")
	replicaStarted := filepath.Join(replica, internalrecovery.StartedFile)
	c.Assert(os.MkdirAll(filepath.Dir(replicaStarted), 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(replicaStarted, nil, 0600), tc.ErrorIsNil)
	replicaConf := filepath.Join(replica, "agents", "controller-1", "agent.conf")
	out, err = run(runOpts{
		dataDir:       replica,
		host:          "controller-1",
		recoverExit:   "42",
		createOnSleep: replicaConf,
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "sleep 1\npebble\n")

	out, err = run(runOpts{
		dataDir:     replica,
		host:        "controller-1",
		recoverExit: "42",
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(out, tc.Equals, "pebble\n")
}

// testRecoveryConfigSeed runs the generated init script through an interrupted
// copy, a retry, and pod recreation after import.
func testRecoveryConfigSeed(c *tc.C, seedScript string) {
	dir := c.MkDir()
	dataDir := filepath.Join(dir, "data")
	seedDir := filepath.Join(dir, "seed")
	c.Assert(os.MkdirAll(dataDir, 0o700), tc.ErrorIsNil)
	c.Assert(os.MkdirAll(seedDir, 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(seedDir, "controller-unit-agent.conf"), []byte("unit-conf"), 0o600), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(seedDir, "controller-agent.conf"), []byte("agent-conf"), 0o600), tc.ErrorIsNil)

	runSeed := func(prefix string) error {
		script := strings.NewReplacer(
			"/var/lib/juju-controller-bootstrap", seedDir,
			"/var/lib/juju", dataDir,
		).Replace(seedScript)
		cmd := exec.CommandContext(c.Context(), "/bin/sh", "-c", prefix+script)
		cmd.Env = append(cmd.Environ(), "JUJU_K8S_POD_NAME=controller-0")
		out, err := cmd.CombinedOutput()
		c.Logf("seed output: %s", out)
		return err
	}

	// Seed the templates first so the file size limit interrupts only the
	// params copy. Ignore SIGXFSZ so the write fails without a core dump.
	c.Assert(runSeed(""), tc.ErrorIsNil)
	const params = "archive-path: /var/lib/juju/recovery/archive.tar.gz\n"
	c.Assert(os.WriteFile(filepath.Join(seedDir, "recovery-params"), []byte(params), 0o644), tc.ErrorIsNil)
	paramsPath := filepath.Join(dataDir, internalrecovery.ParamsFile)
	c.Assert(runSeed("trap '' XFSZ; ulimit -f 0\n"), tc.NotNil)
	_, err := os.Stat(paramsPath)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)

	c.Assert(runSeed(""), tc.ErrorIsNil)
	got, err := os.ReadFile(paramsPath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(got), tc.Equals, params)
	info, err := os.Stat(paramsPath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0o600))

	// A retry also repairs a partial file left by the former direct copy.
	c.Assert(os.WriteFile(paramsPath, []byte("archive-"), 0o600), tc.ErrorIsNil)
	c.Assert(runSeed(""), tc.ErrorIsNil)
	got, err = os.ReadFile(paramsPath)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(string(got), tc.Equals, params)

	// After recovery creates controller-0/agent.conf and state import removes
	// the recovery directory, pod recreation must not recreate recovery/params.
	agentConf := filepath.Join(dataDir, "agents", "controller-0", "agent.conf")
	c.Assert(os.WriteFile(agentConf, []byte("agent-conf"), 0o600), tc.ErrorIsNil)
	c.Assert(os.RemoveAll(filepath.Join(dataDir, "recovery")), tc.ErrorIsNil)
	c.Assert(runSeed(""), tc.ErrorIsNil)
	_, statErr := os.Stat(paramsPath)
	c.Check(statErr, tc.ErrorIs, os.ErrNotExist)
}

func (s *bootstrapSuite) TestWaitForPodCanCancelWithoutWatcherChanges(c *tc.C) {
	pods, _ := k8swatchertest.NewKubernetesTestWatcher()
	defer pods.Kill()
	events, _ := k8swatchertest.NewKubernetesTestWatcher()
	<-pods.Changes()
	<-events.Changes()
	s.k8sWatcherFn = k8swatchertest.NewKubernetesTestWatcherFunc(events)
	client, rest := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	s.setupBroker(c, client, rest, nil)
	s.pcfg.Bootstrap.Timeout = time.Minute

	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	err := s.controllerStackerGetter().WaitForPod(ctx, pods, s.pcfg.GetPodName())
	c.Check(err, tc.ErrorIs, bootstrap.Cancelled())
}

func (s *bootstrapSuite) TestWaitForRecoveryAgent(c *tc.C) {
	s.pcfg.Bootstrap.Timeout = time.Minute
	client := &localControllerCharmExec{
		execErrAt: 1,
		execErr:   errors.Trace(k8sclientexec.CodeExitError{Err: errors.New("marker absent"), Code: 1}),
	}
	err := kubernetes.WaitForRecoveryAgent(c.Context(), client, s.pcfg)
	c.Assert(err, tc.ErrorIsNil)
	probe := []string{"test", "-f", "/var/lib/juju/recovery/params",
		"&&", "test", "-f", "/var/lib/juju/recovery/agent-waiting"}
	c.Check(client.execCommands, tc.DeepEquals, [][]string{probe, probe})
	c.Check(client.execPod, tc.Equals, "controller-0")
	c.Check(client.execContainer, tc.Equals, "api-server")
}

func (s *bootstrapSuite) TestWaitForRecoveryAgentRetriesContainerNotRunning(c *tc.C) {
	s.pcfg.Bootstrap.Timeout = time.Minute
	client := &localControllerCharmExec{
		execErrAt: 1,
		execErr:   errors.Trace(&k8sexec.ContainerNotRunningError{}),
	}
	err := kubernetes.WaitForRecoveryAgent(c.Context(), client, s.pcfg)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(client.execCommands, tc.HasLen, 2)
}

func (s *bootstrapSuite) TestWaitForRecoveryAgentReportsExecFailure(c *tc.C) {
	s.pcfg.Bootstrap.Timeout = time.Minute
	client := &localControllerCharmExec{execErrAt: 1, execErr: errors.New("forbidden")}
	err := kubernetes.WaitForRecoveryAgent(c.Context(), client, s.pcfg)
	c.Check(err, tc.ErrorIs, client.execErr)
	c.Check(client.execCommands, tc.HasLen, 1)
}

func (s *bootstrapSuite) TestWaitForRecoveryAgentDeadline(c *tc.C) {
	s.pcfg.Bootstrap.Timeout = 0
	client := &localControllerCharmExec{
		execErrAt: 1,
		execErr:   k8sclientexec.CodeExitError{Err: errors.New("marker absent"), Code: 1},
	}
	err := kubernetes.WaitForRecoveryAgent(c.Context(), client, s.pcfg)
	c.Check(err, tc.ErrorIs, context.DeadlineExceeded)
}

func (s *bootstrapSuite) TestWaitForRecoveryAgentCancelled(c *tc.C) {
	s.pcfg.Bootstrap.Timeout = time.Minute
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	client := &localControllerCharmExec{
		execErrAt: 1,
		execErr:   k8sclientexec.CodeExitError{Err: errors.New("marker absent"), Code: 1},
	}
	err := kubernetes.WaitForRecoveryAgent(ctx, client, s.pcfg)
	c.Check(err, tc.ErrorIs, context.Canceled)
}

func (s *bootstrapSuite) TestIsLocalControllerCharmPath(c *tc.C) {
	c.Check(kubernetes.IsLocalControllerCharmPath("/tmp/controller.charm"), tc.IsTrue)
	c.Check(kubernetes.IsLocalControllerCharmPath("./controller.charm"), tc.IsTrue)
	c.Check(kubernetes.IsLocalControllerCharmPath("../controller.charm"), tc.IsTrue)
	c.Check(kubernetes.IsLocalControllerCharmPath(""), tc.IsFalse)
	c.Check(kubernetes.IsLocalControllerCharmPath("ch:juju-controller"), tc.IsFalse)
}

func (s *bootstrapSuite) TestControllerExecClientWithEmptyRestConfig(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)
	s.broker.SetRestConfigForTest(nil)

	_, err := s.controllerStackerGetter().ControllerExecClient()
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmSkipsNonLocalCharmPath(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "ch:juju-controller"
	stack := s.controllerStackerGetter()

	called := false
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		called = true
		return &localControllerCharmExec{}, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(called, tc.IsFalse)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharm(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{}
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(execClient.execCommands, tc.DeepEquals, [][]string{
		{"mkdir", "-p", "/var/lib/juju/charms"},
		{"chmod", "0644", "/var/lib/juju/charms/controller.charm.uploading"},
		{"mv", "-f", "/var/lib/juju/charms/controller.charm.uploading", "/var/lib/juju/charms/controller.charm"},
	})
	c.Assert(execClient.copyParams, tc.HasLen, 1)
	c.Check(execClient.copyParams[0].Src.Path, tc.Equals, "/tmp/controller.charm")
	c.Check(execClient.copyParams[0].Dest.Path, tc.Equals, "/var/lib/juju/charms/controller.charm.uploading")
	c.Check(execClient.copyParams[0].Dest.PodName, tc.Equals, s.pcfg.GetPodName())
	c.Check(execClient.copyParams[0].Dest.ContainerName, tc.Equals, "api-server")
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmExecClientError(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return nil, errors.NotValidf("empty kubernetes rest config")
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIs, errors.NotValid)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmMkdirError(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{
		execErrAt: 1,
		execErr:   errors.Errorf("mkdir failed"),
		stderr:    "permission denied\n",
	}
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorMatches, "creating local controller charm directory: permission denied: mkdir failed")
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmCopyError(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{copyErr: errors.Errorf("copy failed")}
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorMatches, "copying local controller charm: copy failed")
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmChmodError(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{
		execErrAt: 2,
		execErr:   errors.Errorf("chmod failed"),
		stderr:    "read-only filesystem\n",
	}
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorMatches, "setting local controller charm permissions: read-only filesystem: chmod failed")
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmMvError(c *tc.C) {
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{
		execErrAt: 3,
		execErr:   errors.Errorf("mv failed"),
		stderr:    "no space left on device\n",
	}
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	err := stack.UploadLocalControllerCharm(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorMatches, "installing local controller charm: no space left on device: mv failed")
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmWithRetry(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	attempts := 0
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		attempts++
		if attempts < 3 {
			return &localControllerCharmExec{copyErr: errors.Errorf("copy failed")}, nil
		}
		return &localControllerCharmExec{}, nil
	})

	errChan := make(chan error, 1)
	go func() {
		errChan <- stack.UploadLocalControllerCharmWithRetry(c.Context(), s.pcfg.GetPodName())
	}()

	err := s.clock.WaitAdvance(time.Second, coretesting.ShortWait, 1)
	c.Assert(err, tc.ErrorIsNil)
	err = s.clock.WaitAdvance(time.Second, coretesting.ShortWait, 1)
	c.Assert(err, tc.ErrorIsNil)

	select {
	case err := <-errChan:
		c.Assert(err, tc.ErrorIsNil)
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for upload retry")
	}
	c.Check(attempts, tc.Equals, 3)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmWithRetryExhaustsAttempts(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	attempts := 0
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		attempts++
		return &localControllerCharmExec{copyErr: errors.Errorf("copy failed")}, nil
	})

	errChan := make(chan error, 1)
	go func() {
		errChan <- stack.UploadLocalControllerCharmWithRetry(c.Context(), s.pcfg.GetPodName())
	}()

	for range 11 {
		err := s.clock.WaitAdvance(time.Second, coretesting.ShortWait, 1)
		c.Assert(err, tc.ErrorIsNil)
	}

	select {
	case err := <-errChan:
		c.Assert(err, tc.ErrorMatches, ".*copying local controller charm: copy failed")
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for upload retry")
	}
	c.Check(attempts, tc.Equals, 12)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmWithRetrySkipsNonLocalCharmPath(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.ControllerCharmPath = "ch:juju-controller"
	stack := s.controllerStackerGetter()

	called := false
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		called = true
		return &localControllerCharmExec{}, nil
	})

	err := stack.UploadLocalControllerCharmWithRetry(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(called, tc.IsFalse)
}

func (s *bootstrapSuite) TestUploadLocalControllerCharmWithRetryDoesNotRetryNotValid(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	stack := s.controllerStackerGetter()
	attempts := 0
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		attempts++
		return nil, errors.NotValidf("empty kubernetes rest config")
	})

	err := stack.UploadLocalControllerCharmWithRetry(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIs, errors.NotValid)
	c.Check(attempts, tc.Equals, 1)
}

func (s *bootstrapSuite) TestUploadRecoveryArchiveVerifiesPrefixedDigestAndRetriesMismatch(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	payload := []byte("complete archive")
	s.setRecoveryArchive(c, payload)
	s.pcfg.DataDir = c.MkDir()
	source := s.pcfg.Bootstrap.RecoveryArchivePath
	c.Assert(os.WriteFile(source, []byte("short archive"), 0600), tc.ErrorIsNil)

	stack := s.controllerStackerGetter()
	attempts := 0
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		attempts++
		return &hostExec{}, nil
	})

	err := stack.UploadRecoveryArchive(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorMatches, "recovery archive checksum does not match the archive assertion: exit status 42")
	c.Check(err, tc.Not(tc.ErrorIs), environs.ErrRecoveryAgentMayBeRunning)
	attempts = 0
	done := make(chan error, 1)
	go func() {
		done <- stack.UploadRecoveryArchiveWithRetry(c.Context(), s.pcfg.GetPodName())
	}()
	// The first attempt has rejected the bytes and is waiting to retry.
	c.Assert(s.clock.WaitAdvance(0, coretesting.LongWait, 1), tc.ErrorIsNil)
	installed := filepath.Join(s.pcfg.DataDir, internalrecovery.ArchiveFile)
	entries, err := os.ReadDir(filepath.Dir(installed))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(entries, tc.HasLen, 0)
	c.Assert(os.WriteFile(source, payload, 0600), tc.ErrorIsNil)
	s.clock.Advance(time.Second)

	c.Assert(<-done, tc.ErrorIsNil)
	c.Check(attempts, tc.Equals, 2)
	got, err := os.ReadFile(installed)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, payload)
}

func (s *bootstrapSuite) TestUploadRecoveryArchiveLostAcknowledgement(c *tc.C) {
	newClient, newRestClient := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var watchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newClient, newRestClient, &watchers)
	payload := []byte("complete archive")
	s.setRecoveryArchive(c, payload)
	for _, handoffErr := range []error{
		io.ErrUnexpectedEOF,
		k8sclientexec.CodeExitError{Code: 137, Err: errors.New("remote command killed")},
	} {
		s.pcfg.DataDir = c.MkDir()
		stack := s.controllerStackerGetter()
		attempts := 0
		stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
			attempts++
			if attempts == 1 {
				return &hostExec{replyErr: handoffErr}, nil
			}
			return nil, errors.NotValidf("unavailable exec client")
		})
		done := make(chan error, 1)
		go func() {
			done <- stack.UploadRecoveryArchiveWithRetry(c.Context(), s.pcfg.GetPodName())
		}()
		c.Assert(s.clock.WaitAdvance(time.Second, coretesting.LongWait, 1), tc.ErrorIsNil)
		err := <-done
		c.Check(err, tc.ErrorIs, environs.ErrRecoveryAgentMayBeRunning)
		c.Check(err, tc.ErrorIs, handoffErr)
		c.Check(err, tc.ErrorIs, errors.NotValid)
		got, err := os.ReadFile(filepath.Join(s.pcfg.DataDir, internalrecovery.ArchiveFile))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, payload)
	}
}

func (s *bootstrapSuite) TestUploadRecoveryArchiveSkipsEmptyPath(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	stack := s.controllerStackerGetter()
	called := false
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		called = true
		return &localControllerCharmExec{}, nil
	})

	c.Assert(stack.UploadRecoveryArchive(c.Context(), s.pcfg.GetPodName()), tc.ErrorIsNil)
	c.Assert(stack.UploadRecoveryArchiveWithRetry(c.Context(), s.pcfg.GetPodName()), tc.ErrorIsNil)
	c.Check(called, tc.IsFalse)
}

func (s *bootstrapSuite) TestUploadRecoveryArchiveFailurePaths(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.setRecoveryArchive(c, []byte("candidate archive"))
	s.pcfg.DataDir = c.MkDir()
	stack := s.controllerStackerGetter()

	attempts := 0
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		attempts++
		return nil, errors.NotValidf("empty kubernetes rest config")
	})
	err := stack.UploadRecoveryArchiveWithRetry(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIs, errors.NotValid)
	c.Check(attempts, tc.Equals, 1)

	installed := filepath.Join(s.pcfg.DataDir, internalrecovery.ArchiveFile)
	dir := filepath.Dir(installed)
	c.Assert(os.MkdirAll(dir, 0700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(installed, []byte("previous archive"), 0600), tc.ErrorIsNil)
	for _, command := range []string{"mkdir", "mktemp", "cat", "sha256sum", "mv"} {
		binDir := c.MkDir()
		// When cat fails, some of the stream has already reached the file.
		// Even if mv returns the reserved status, it ran after handoff began.
		script := "#!/bin/sh\nprintf partial\necho '" + command + " failed' >&2\nexit 42\n"
		c.Assert(os.WriteFile(filepath.Join(binDir, command), []byte(script), 0700), tc.ErrorIsNil)
		stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
			return &hostExec{binDir: binDir}, nil
		})
		err := stack.UploadRecoveryArchive(c.Context(), s.pcfg.GetPodName())
		if command == "mv" {
			c.Check(err, tc.ErrorMatches, "mv failed: exit status 1")
			c.Check(err, tc.ErrorIs, environs.ErrRecoveryAgentMayBeRunning)
		} else {
			c.Check(err, tc.ErrorMatches, command+" failed: exit status 42")
			c.Check(err, tc.Not(tc.ErrorIs), environs.ErrRecoveryAgentMayBeRunning)
		}
		entries, err := os.ReadDir(dir)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.HasLen, 1, tc.Commentf("after %s failed", command))
		got, err := os.ReadFile(installed)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(string(got), tc.Equals, "previous archive")
	}

	c.Assert(os.Remove(s.pcfg.Bootstrap.RecoveryArchivePath), tc.ErrorIsNil)
	err = stack.UploadRecoveryArchiveWithRetry(c.Context(), s.pcfg.GetPodName())
	c.Assert(err, tc.ErrorIs, errors.NotValid)
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}

// TestUploadRecoveryArchiveInstallsPayload exercises the upload sequence
// against a temporary data directory standing in for the pod filesystem:
// real archive bytes are copied in, checksummed against the digest derived
// from them, and installed with the partial upload cleaned up.
func (s *bootstrapSuite) TestUploadRecoveryArchiveInstallsPayload(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.DataDir = filepath.Join(c.MkDir(), "pod's data")
	archive := make([]byte, 8192)
	for i := range archive {
		archive[i] = byte(i)
	}
	s.setRecoveryArchive(c, archive)
	// A bare, uppercase digest is also accepted by recovery preflight.
	s.pcfg.Bootstrap.RecoveryArchiveSHA256 = strings.ToUpper(strings.TrimPrefix(s.pcfg.Bootstrap.RecoveryArchiveSHA256, "sha256-"))
	plain := s.pcfg.Bootstrap.RecoveryArchivePath
	dir := filepath.Dir(plain)
	link := filepath.Join(dir, "latest.tar.gz")
	c.Assert(os.Symlink(filepath.Base(plain), link), tc.ErrorIsNil)
	brackets := filepath.Join(dir, "backup[1].tar.gz")
	c.Assert(os.WriteFile(brackets, archive, 0644), tc.ErrorIsNil)
	c.Assert(os.WriteFile(filepath.Join(dir, "backup1.tar.gz"), []byte("other archive"), 0644), tc.ErrorIsNil)

	stack := s.controllerStackerGetter()
	stack.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return &hostExec{}, nil
	})

	installed := filepath.Join(s.pcfg.DataDir, internalrecovery.ArchiveFile)
	for _, source := range []string{plain, link, brackets} {
		c.Logf("uploading %s", source)
		s.pcfg.Bootstrap.RecoveryArchivePath = source
		c.Assert(stack.UploadRecoveryArchive(c.Context(), s.pcfg.GetPodName()), tc.ErrorIsNil)
		got, err := os.ReadFile(installed)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, archive)
		info, err := os.Stat(installed)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(info.Mode().Perm(), tc.Equals, os.FileMode(0600))
		c.Assert(os.Remove(installed), tc.ErrorIsNil)
		entries, err := os.ReadDir(filepath.Dir(installed))
		c.Assert(err, tc.ErrorIsNil)
		c.Check(entries, tc.HasLen, 0)
	}
}

func (s *bootstrapSuite) setRecoveryArchive(c *tc.C, payload []byte) {
	source := filepath.Join(c.MkDir(), "backup.tar.gz")
	c.Assert(os.WriteFile(source, payload, 0644), tc.ErrorIsNil)
	sum := sha256.Sum256(payload)
	s.pcfg.Bootstrap.RecoveryArchivePath = source
	s.pcfg.Bootstrap.RecoveryArchiveSHA256 = "sha256-" + hex.EncodeToString(sum[:])
}

func (s *bootstrapSuite) TestEnsureControllerConfigmapAgentConfRecoveryParams(c *tc.C) {
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	// Fresh bootstrap omits the recovery-params key.
	stack := s.controllerStackerGetter()
	c.Assert(stack.EnsureControllerConfigmapAgentConf(c.Context()), tc.ErrorIsNil)
	cm, err := s.mockConfigMaps.Get(c.Context(), "juju-controller-test-configmap", v1.GetOptions{})
	c.Assert(err, tc.ErrorIsNil)
	_, hasRecovery := cm.Data["recovery-params"]
	c.Check(hasRecovery, tc.IsFalse)

	// Recovery mode marshals slim recovery-params without embedding
	// StateInitializationParams (which carries live credentials and SSH host
	// keys), leaving Node to bootstrap-params on api-server's read-only mount.
	const digest = "a93ed2e75c922864dddbce6857353e4394ec60fd50c6a0cb1f2f131f0a10f449"
	cred := cloud.NewCredential(cloud.OAuth2AuthType, map[string]string{
		"Token": "live-cloud-secret-token",
	})
	s.pcfg.Bootstrap.RecoveryMode = true
	s.pcfg.Bootstrap.RecoveryArchivePath = "/tmp/backup.tar.gz"
	s.pcfg.Bootstrap.RecoveryArchiveSHA256 = "sha256-" + digest
	s.pcfg.Bootstrap.StateInitializationParams.AgentVersion = s.pcfg.JujuVersion
	s.pcfg.Bootstrap.StateInitializationParams.ControllerCloudCredential = &cred
	s.pcfg.Bootstrap.StateInitializationParams.SSHServerHostKey = "live-ssh-host-key"
	recoveryStack := s.controllerStackerGetter()
	s.pcfg.Bootstrap.StateInitializationParams.ControllerCloudRegion = "finalised-region"

	c.Assert(recoveryStack.EnsureControllerConfigmapBootstrapParams(c.Context()), tc.ErrorIsNil)
	c.Assert(recoveryStack.EnsureControllerConfigmapAgentConf(c.Context()), tc.ErrorIsNil)
	cm, err = s.mockConfigMaps.Get(c.Context(), "juju-controller-test-configmap", v1.GetOptions{})
	c.Assert(err, tc.ErrorIsNil)
	rawParams, hasRecovery := cm.Data["recovery-params"]
	c.Assert(hasRecovery, tc.IsTrue)
	c.Check(rawParams, tc.Not(tc.Contains), "node-config")
	c.Check(rawParams, tc.Not(tc.Contains), "live-cloud-secret-token")
	c.Check(rawParams, tc.Not(tc.Contains), "live-ssh-host-key")

	rawBootstrapParams, hasBootstrap := cm.Data[cloudconfig.FileNameBootstrapParams]
	c.Assert(hasBootstrap, tc.IsTrue)

	paramsDir := c.MkDir()
	paramsPath := filepath.Join(paramsDir, internalrecovery.ParamsFile)
	c.Assert(os.MkdirAll(filepath.Dir(paramsPath), 0o700), tc.ErrorIsNil)
	c.Assert(os.WriteFile(paramsPath, []byte(rawParams), 0o600), tc.ErrorIsNil)
	c.Assert(
		os.WriteFile(filepath.Join(paramsDir, cloudconfig.FileNameBootstrapParams), []byte(rawBootstrapParams), 0o600),
		tc.ErrorIsNil,
	)
	readBack, err := internalrecovery.ReadParams(paramsDir)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(readBack.ArchivePath, tc.Equals, "/var/lib/juju/recovery/archive.tar.gz")
	c.Check(readBack.SHA256, tc.Equals, "sha256-"+digest)
	c.Check(readBack.AgentVersion, tc.Equals, s.pcfg.JujuVersion)
	c.Check(readBack.ControllerID, tc.Equals, "0")
	c.Check(readBack.Node.RecoveryMode, tc.IsTrue)
	c.Check(readBack.Node.ControllerCloudRegion, tc.Equals, "finalised-region")
	c.Assert(readBack.Node.ControllerCloudCredential, tc.NotNil)
	c.Check(readBack.Node.ControllerCloudCredential.Attributes()["Token"], tc.Equals, "live-cloud-secret-token")
	// Incomplete recovery inputs fail validation rather than writing invalid
	// recovery parameters to the ConfigMap.
	for _, tcInvalid := range []struct {
		name   string
		mutate func(*podcfg.ControllerPodConfig)
		match  string
	}{{
		name:   "missing archive path",
		mutate: func(p *podcfg.ControllerPodConfig) { p.Bootstrap.RecoveryArchivePath = "" },
		match:  "recovery mode without recovery archive path not valid",
	}, {
		name:   "missing archive checksum",
		mutate: func(p *podcfg.ControllerPodConfig) { p.Bootstrap.RecoveryArchiveSHA256 = "" },
		match:  "recovery mode without recovery archive checksum not valid",
	}, {
		name:   "missing agent version",
		mutate: func(p *podcfg.ControllerPodConfig) { p.Bootstrap.AgentVersion = semversion.Zero },
		match:  "recovery mode without agent version not valid",
	}} {
		c.Logf("case: %s", tcInvalid.name)
		savedPath := s.pcfg.Bootstrap.RecoveryArchivePath
		savedSHA := s.pcfg.Bootstrap.RecoveryArchiveSHA256
		savedVer := s.pcfg.Bootstrap.AgentVersion
		tcInvalid.mutate(s.pcfg)
		err := recoveryStack.EnsureControllerConfigmapAgentConf(c.Context())
		c.Check(err, tc.ErrorIs, errors.NotValid)
		c.Check(err, tc.ErrorMatches, tcInvalid.match)
		s.pcfg.Bootstrap.RecoveryArchivePath = savedPath
		s.pcfg.Bootstrap.RecoveryArchiveSHA256 = savedSHA
		s.pcfg.Bootstrap.AgentVersion = savedVer
	}
}

func (s *bootstrapSuite) TestCreateControllerStatefulsetRecoveryUpload(c *tc.C) {
	execClient := &localControllerCharmExec{}
	err := s.runCreateControllerStatefulsetRecovery(c, func() (k8sexec.Executor, error) {
		return execClient, nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(execClient.execCommands, tc.HasLen, 1)
	c.Check(execClient.execPod, tc.Equals, s.pcfg.GetPodName())
	c.Check(execClient.execContainer, tc.Equals, "api-server")
}

func (s *bootstrapSuite) TestCreateControllerStatefulsetRecoveryUploadError(c *tc.C) {
	err := s.runCreateControllerStatefulsetRecovery(c, func() (k8sexec.Executor, error) {
		return nil, errors.NotValidf("empty kubernetes rest config")
	})
	c.Assert(err, tc.ErrorIs, errors.NotValid)
	c.Check(err, tc.ErrorMatches, "uploading recovery archive: empty kubernetes rest config not valid")
	c.Check(err, tc.Not(tc.ErrorIs), environs.ErrRecoveryAgentMayBeRunning)
}

func (s *bootstrapSuite) runCreateControllerStatefulsetRecovery(
	c *tc.C,
	execFactory func() (k8sexec.Executor, error),
) error {
	podWatcher, podFirer := k8swatchertest.NewKubernetesTestWatcher()
	eventWatcher, _ := k8swatchertest.NewKubernetesTestWatcher()
	<-podWatcher.Changes()
	<-eventWatcher.Changes()
	watchers := []k8swatcher.KubernetesNotifyWatcher{podWatcher, eventWatcher}
	watchCallCount := 0
	s.k8sWatcherFn = func(_ cache.SharedIndexInformer, _ string, _ jujuclock.Clock) (k8swatcher.KubernetesNotifyWatcher, error) {
		if watchCallCount >= len(watchers) {
			return nil, errors.NotFoundf("no watcher available for index %d", watchCallCount)
		}
		w := watchers[watchCallCount]
		watchCallCount++
		return w, nil
	}

	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	s.pcfg.Bootstrap.Timeout = 10 * time.Minute
	s.pcfg.Bootstrap.RecoveryMode = true
	s.setRecoveryArchive(c, []byte("recovery archive"))
	s.pcfg.Bootstrap.StateInitializationParams.AgentVersion = s.pcfg.JujuVersion

	_, err := s.mockStorageClass.Create(c.Context(), &k8sstorage.StorageClass{
		ObjectMeta: v1.ObjectMeta{Name: "some-storage"},
	}, v1.CreateOptions{})
	c.Assert(err, tc.ErrorIsNil)

	statefulsetWatcher, err := s.mockStatefulSets.Watch(c.Context(), v1.ListOptions{
		LabelSelector: "app.kubernetes.io/name=juju-controller-test",
	})
	c.Assert(err, tc.ErrorIsNil)
	defer statefulsetWatcher.Stop()

	stack := s.controllerStackerGetter()
	stack.SetControllerExecClientFactory(execFactory)

	done := make(chan struct{})
	podCreated := make(chan error, 1)
	go func() {
		defer close(podCreated)
		select {
		case <-done:
			return
		case <-c.Context().Done():
			return
		case <-statefulsetWatcher.ResultChan():
			podName := s.pcfg.GetPodName()
			_, err := s.mockPods.Create(c.Context(), &core.Pod{
				ObjectMeta: v1.ObjectMeta{Name: podName},
				Status:     core.PodStatus{Phase: core.PodRunning},
			}, v1.CreateOptions{})
			podCreated <- err
			if err == nil {
				podFirer()
			}
		}
	}()

	err = stack.CreateControllerStatefulset(c.Context())
	close(done)
	if createErr, ok := <-podCreated; ok {
		c.Assert(createErr, tc.ErrorIsNil)
	}
	return err
}

func (s *bootstrapSuite) TestBootstrap(c *tc.C) {
	s.testBootstrap(c, true)
}

func (s *bootstrapSuite) TestBootstrapServiceLinksDisabled(c *tc.C) {
	s.testBootstrap(c, false)
}

func (s *bootstrapSuite) testBootstrap(c *tc.C, enableServiceLinks bool) {
	cfg, err := s.cfg.Apply(coretesting.Attrs{
		kubernetes.EnableServiceLinksKey: enableServiceLinks,
	})
	c.Assert(err, tc.ErrorIsNil)
	s.cfg = cfg
	s.pcfg.Bootstrap.ControllerModelConfig = cfg

	podWatcher, podFirer := k8swatchertest.NewKubernetesTestWatcher()
	eventWatcher, _ := k8swatchertest.NewKubernetesTestWatcher()
	<-podWatcher.Changes()
	<-eventWatcher.Changes()
	watchers := []k8swatcher.KubernetesNotifyWatcher{podWatcher, eventWatcher}
	watchCallCount := 0

	s.k8sWatcherFn = func(_ cache.SharedIndexInformer, n string, _ jujuclock.Clock) (k8swatcher.KubernetesNotifyWatcher, error) {
		if watchCallCount >= len(watchers) {
			return nil, errors.NotFoundf("no watcher available for index %d", watchCallCount)
		}
		w := watchers[watchCallCount]
		watchCallCount++
		return w, nil
	}

	// Eventually the namespace wil be set to controllerName.
	// So we have to specify the final namespace(controllerName) for later use.
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	_, err = s.mockNamespaces.Get(c.Context(), s.namespace, v1.GetOptions{})
	c.Assert(err, tc.Satisfies, k8serrors.IsNotFound)

	var bootstrapWatchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &bootstrapWatchers)

	// Broker's namespace is "controller" now - controllerModelConfig.Name()
	c.Assert(s.broker.Namespace(), tc.DeepEquals, s.namespace)
	c.Assert(
		s.broker.GetAnnotations().ToMap(), tc.DeepEquals,
		map[string]string{
			"model.juju.is/id":      s.cfg.UUID(),
			"controller.juju.is/id": coretesting.ControllerTag.Id(),
		},
	)

	// Done in broker.Bootstrap method actually.
	s.broker.GetAnnotations().Add("controller.juju.is/is-controller", "true")

	s.pcfg.Bootstrap.Timeout = 10 * time.Minute
	s.pcfg.Bootstrap.ControllerExternalIPs = []string{"10.0.0.1"}
	s.pcfg.Bootstrap.ControllerCharmPath = "/tmp/controller.charm"
	s.pcfg.Bootstrap.IgnoreProxy = true
	s.pcfg.ProxySettings = proxy.Settings{
		Http:    "http://proxy:3128",
		Https:   "https://proxy:3128",
		NoProxy: "localhost,10.0.0.0/8",
	}

	controllerStacker := s.controllerStackerGetter()
	execClient := &localControllerCharmExec{}
	controllerStacker.SetControllerExecClientFactory(func() (k8sexec.Executor, error) {
		return execClient, nil
	})

	scName := "some-storage"
	sc := k8sstorage.StorageClass{
		ObjectMeta: v1.ObjectMeta{
			Name: scName,
		},
	}

	apiPort := s.controllerCfg.APIPort()
	sshServerPort := s.controllerCfg.SSHServerPort()
	ns := &core.Namespace{
		ObjectMeta: v1.ObjectMeta{
			Name:   s.namespace,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "juju", "model.juju.is/name": "controller-1"},
		},
	}
	ns.Name = s.namespace
	s.ensureJujuNamespaceAnnotations(true, ns)
	svcNotFullyProvisioned := &core.Service{
		ObjectMeta: v1.ObjectMeta{
			Name:        "juju-controller-test-service",
			Namespace:   s.namespace,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Spec: core.ServiceSpec{
			Selector: map[string]string{"app.kubernetes.io/name": "juju-controller-test"},
			Type:     core.ServiceType("ClusterIP"),
			Ports: []core.ServicePort{
				{
					Name:       "api-server",
					TargetPort: intstr.FromInt(apiPort),
					Port:       int32(apiPort),
				},
				{
					Name:       "ssh-server",
					TargetPort: intstr.FromInt(sshServerPort),
					Port:       int32(sshServerPort),
				},
			},
			ExternalIPs: []string{"10.0.0.1"},
		},
	}

	svcPublicIP := "1.1.1.1"
	svcProvisioned := &core.Service{
		ObjectMeta: v1.ObjectMeta{
			Name:        "juju-controller-test-service",
			Namespace:   s.namespace,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Spec: core.ServiceSpec{
			Selector: map[string]string{"app.kubernetes.io/name": "juju-controller-test"},
			Type:     core.ServiceType("ClusterIP"),
			Ports: []core.ServicePort{
				{
					Name:       "api-server",
					TargetPort: intstr.FromInt(apiPort),
					Port:       int32(apiPort),
				},
				{
					Name:       "ssh-server",
					TargetPort: intstr.FromInt(sshServerPort),
					Port:       int32(sshServerPort),
				},
			},
			ClusterIP:   svcPublicIP,
			ExternalIPs: []string{"10.0.0.1"},
		},
	}

	headlessSvc := &core.Service{
		ObjectMeta: v1.ObjectMeta{
			Name:      "juju-controller-test-service-endpoints",
			Namespace: s.namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "juju",
				"app.kubernetes.io/name":       "juju-controller-test",
				"service.juju.is/type":         "endpoints",
			},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Spec: core.ServiceSpec{
			Selector:                 map[string]string{"app.kubernetes.io/name": "juju-controller-test"},
			Type:                     core.ServiceType("ClusterIP"),
			ClusterIP:                "None",
			PublishNotReadyAddresses: true,
		},
	}

	secretControllerAppConfig := &core.Secret{
		ObjectMeta: v1.ObjectMeta{
			Name:        "juju-controller-test-application-config",
			Namespace:   s.namespace,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Type: core.SecretTypeOpaque,
		Data: map[string][]byte{
			"JUJU_K8S_UNIT_PASSWORD":        []byte(controllerStacker.GetControllerUnitAgentPassword()),
			"JUJU_K8S_APPLICATION":          []byte("controller"),
			"JUJU_K8S_MODEL":                []byte(coretesting.ModelTag.Id()),
			"JUJU_K8S_APPLICATION_PASSWORD": []byte(controllerStacker.GetControllerApplicationPassword()),
			"JUJU_K8S_CONTROLLER_ADDRESSES": []byte("juju-controller-test-service:17777"),
			"JUJU_K8S_CONTROLLER_CA_CERT":   []byte(coretesting.CACert),
		},
	}

	repoDetails, err := docker.NewImageRepoDetails(s.controllerCfg.CAASImageRepo())
	c.Assert(err, tc.ErrorIsNil)
	secretCAASImageRepoData, err := repoDetails.SecretData()
	c.Assert(err, tc.ErrorIsNil)

	secretCAASImageRepo := &core.Secret{
		ObjectMeta: v1.ObjectMeta{
			Name:        "juju-image-pull-secret",
			Namespace:   s.namespace,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Type: core.SecretTypeDockerConfigJson,
		Data: map[string][]byte{
			core.DockerConfigJsonKey: secretCAASImageRepoData,
		},
	}

	bootstrapParamsContent, err := s.pcfg.Bootstrap.StateInitializationParams.Marshal()
	c.Assert(err, tc.ErrorIsNil)

	configMapWithAgentConfAdded := &core.ConfigMap{
		ObjectMeta: v1.ObjectMeta{
			Name:        "juju-controller-test-configmap",
			Namespace:   s.namespace,
			Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Data: map[string]string{
			"bootstrap-params":           string(bootstrapParamsContent),
			"controller-agent.conf":      controllerStacker.GetControllerAgentConfigContent(c),
			"controller-unit-agent.conf": controllerStacker.GetControllerUnitAgentConfigContent(c),
			"controller-nonce-0":         controllerStacker.GetControllerNonce(),
		},
	}

	numberOfPods := int32(1)
	statefulSetSpec := &apps.StatefulSet{
		ObjectMeta: v1.ObjectMeta{
			Name:      "juju-controller-test",
			Namespace: s.namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by":  "juju",
				"app.kubernetes.io/name":        "juju-controller-test",
				"model.juju.is/disable-webhook": "true",
			},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Spec: apps.StatefulSetSpec{
			ServiceName:         "juju-controller-test-service-endpoints",
			Replicas:            &numberOfPods,
			PodManagementPolicy: apps.ParallelPodManagement,
			Selector: &v1.LabelSelector{
				MatchLabels: map[string]string{"app.kubernetes.io/name": "juju-controller-test"},
			},
			VolumeClaimTemplates: []core.PersistentVolumeClaim{
				{
					ObjectMeta: v1.ObjectMeta{
						Name:        "storage",
						Labels:      map[string]string{"app.kubernetes.io/managed-by": "juju", "app.kubernetes.io/name": "juju-controller-test"},
						Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
					},
					Spec: core.PersistentVolumeClaimSpec{
						StorageClassName: &scName,
						AccessModes:      []core.PersistentVolumeAccessMode{core.ReadWriteOnce},
						Resources: core.VolumeResourceRequirements{
							Requests: core.ResourceList{
								core.ResourceStorage: resource.MustParse("10000Mi"),
							},
						},
					},
				},
			},
			Template: core.PodTemplateSpec{
				ObjectMeta: v1.ObjectMeta{
					Name:      "controller-0",
					Namespace: s.namespace,
					Labels: map[string]string{
						"app.kubernetes.io/name":        "juju-controller-test",
						"model.juju.is/disable-webhook": "true",
					},
					Annotations: map[string]string{
						"controller.juju.is/id": coretesting.ControllerTag.Id(),
						"juju.is/version":       s.pcfg.JujuVersion.String(),
						"model.juju.is/id":      s.cfg.UUID(),
					},
				},
				Spec: core.PodSpec{
					ServiceAccountName:            "controller",
					NodeSelector:                  map[string]string{"kubernetes.io/arch": "amd64"},
					AutomountServiceAccountToken:  pointer.Bool(true),
					TerminationGracePeriodSeconds: new(int64(30)),
					EnableServiceLinks:            pointer.Bool(enableServiceLinks),
					SecurityContext: &core.PodSecurityContext{
						SupplementalGroups: []int64{170},
						FSGroup:            pointer.Int64(170),
					},
					Volumes: []core.Volume{
						{
							Name: "charm-data",
							VolumeSource: core.VolumeSource{
								EmptyDir: &core.EmptyDirVolumeSource{},
							},
						},
						{
							Name: "apiserver-scratch",
							VolumeSource: core.VolumeSource{
								EmptyDir: &core.EmptyDirVolumeSource{},
							},
						},
					},
				},
			},
		},
	}
	volAgentConf := core.Volume{
		Name: "juju-controller-test-agent-conf",
		VolumeSource: core.VolumeSource{
			ConfigMap: &core.ConfigMapVolumeSource{},
		},
	}
	volAgentConf.VolumeSource.ConfigMap.Name = "juju-controller-test-configmap"
	volBootstrapParams := core.Volume{
		Name: "juju-controller-test-bootstrap-params",
		VolumeSource: core.VolumeSource{
			ConfigMap: &core.ConfigMapVolumeSource{
				Items: []core.KeyToPath{
					{
						Key:  "bootstrap-params",
						Path: "bootstrap-params",
					},
				},
			},
		},
	}
	volBootstrapParams.VolumeSource.ConfigMap.Name = "juju-controller-test-configmap"
	statefulSetSpec.Spec.Template.Spec.Volumes = append(statefulSetSpec.Spec.Template.Spec.Volumes,
		[]core.Volume{
			volAgentConf, volBootstrapParams,
		}...,
	)

	expectedVersion := jujuversion.Current
	expectedVersion.Build = 666
	statefulSetSpec.Spec.Template.Spec.Containers = []core.Container{
		{
			Name:            "charm",
			ImagePullPolicy: core.PullIfNotPresent,
			Image:           "ghcr.io/juju/charm-base:ubuntu-24.04",
			WorkingDir:      "/var/lib/juju",
			Command:         []string{"/charm/bin/pebble"},
			Args:            []string{"run", "--http", ":38812", "--verbose"},
			Resources: core.ResourceRequirements{
				Requests: core.ResourceList{
					core.ResourceMemory: resource.MustParse("64Mi"),
				},
				Limits: core.ResourceList{
					core.ResourceMemory: resource.MustParse("4000Mi"),
				},
			},
			Env: []core.EnvVar{
				{
					Name:  "JUJU_CONTAINER_NAMES",
					Value: "api-server",
				},
				{
					Name:  osenv.JujuFeatureFlagEnvKey,
					Value: "developer-mode",
				},
			},
			SecurityContext: &core.SecurityContext{
				RunAsUser:  new(int64(170)),
				RunAsGroup: new(int64(170)),
			},
			VolumeMounts: []core.VolumeMount{
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/charm/bin",
					SubPath:   "charm/bin",
				},
				{
					Name:      "charm-data",
					MountPath: "/charm/containers",
					SubPath:   "charm/containers",
				},
				{
					Name:      "charm-data",
					MountPath: "/var/lib/pebble/default",
					SubPath:   "containeragent/pebble",
				},
				{
					Name:      "charm-data",
					MountPath: "/var/log/juju",
					SubPath:   "containeragent/var/log/juju",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/usr/bin/juju-introspect",
					SubPath:   "charm/bin/containeragent",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/etc/profile.d/juju-introspection.sh",
					SubPath:   "containeragent/etc/profile.d/juju-introspection.sh",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/usr/bin/juju-exec",
					SubPath:   "charm/bin/containeragent",
				},
				{
					Name:      "storage",
					MountPath: "/var/lib/juju",
				},
			},
		},
		{
			Name:            "api-server",
			ImagePullPolicy: core.PullIfNotPresent,
			Image:           "ghcr.io/juju/jujud-operator:" + expectedVersion.String(),
			Env: []core.EnvVar{
				{Name: "JUJU_CONTAINER_NAME", Value: "api-server"},
				{Name: "PEBBLE_SOCKET", Value: "/charm/container/pebble.socket"},
				{Name: "http_proxy", Value: "http://proxy:3128"},
				{Name: "HTTP_PROXY", Value: "http://proxy:3128"},
				{Name: "https_proxy", Value: "https://proxy:3128"},
				{Name: "HTTPS_PROXY", Value: "https://proxy:3128"},
				{Name: "no_proxy", Value: "10.0.0.0/8,localhost"},
				{Name: "NO_PROXY", Value: "10.0.0.0/8,localhost"},
				{Name: osenv.JujuFeatureFlagEnvKey, Value: "developer-mode"},
			},
			Command: []string{
				"/bin/sh",
			},
			Args: []string{
				"-c",
				`
export JUJU_DATA_DIR=/var/lib/juju
export JUJU_TOOLS_DIR=$JUJU_DATA_DIR/tools

mkdir -p $JUJU_TOOLS_DIR
cp /opt/jujuagentd $JUJU_TOOLS_DIR/jujuagentd

controller_id="${HOSTNAME##*-}"; if [ "${controller_id}" = "0" ]; then if ! test -e $JUJU_DATA_DIR/agents/controller-0/agent.conf; then mkdir -p $JUJU_DATA_DIR/charms; until test -e $JUJU_DATA_DIR/charms/controller.charm; do sleep 1; done; JUJU_DEV_FEATURE_FLAGS=developer-mode $JUJU_TOOLS_DIR/jujuagentd bootstrap-state --data-dir $JUJU_DATA_DIR --debug --timeout 10m0s; fi; else until test -e "$JUJU_DATA_DIR/agents/controller-${controller_id}/agent.conf"; do sleep 1; done; fi

mkdir -p /var/lib/pebble/default/layers
cat > /var/lib/pebble/default/layers/001-jujuagentd.yaml <<EOF
summary: jujuagentd service
services:
    jujuagentd:
        summary: Juju controller agent
        startup: enabled
        override: replace
        command: /bin/sh -c 'controller_id="${HOSTNAME##*-}"; exec $JUJU_TOOLS_DIR/jujuagentd machine --data-dir "$JUJU_DATA_DIR" --controller-id "${controller_id}" --log-to-stderr --debug'
        environment:
            JUJU_DEV_FEATURE_FLAGS: developer-mode

EOF

exec /opt/pebble run --http :38811 --verbose
`[1:],
			},
			WorkingDir: "/var/lib/juju",
			EnvFrom: []core.EnvFromSource{{
				SecretRef: &core.SecretEnvSource{
					LocalObjectReference: core.LocalObjectReference{
						Name: "juju-controller-test-application-config",
					},
				},
			}},
			VolumeMounts: []core.VolumeMount{
				{
					Name:      "apiserver-scratch",
					MountPath: "/tmp",
					SubPath:   "tmp",
				},
				{
					Name:      "apiserver-scratch",
					MountPath: "/var/lib/pebble",
					SubPath:   "var/lib/pebble",
				},
				{
					Name:      "apiserver-scratch",
					MountPath: "/var/log/juju",
					SubPath:   "var/log/juju",
				},
				{
					Name:      "storage",
					MountPath: "/var/lib/juju",
				},
				{
					Name:      "juju-controller-test-bootstrap-params",
					ReadOnly:  true,
					MountPath: "/var/lib/juju/bootstrap-params",
					SubPath:   "bootstrap-params",
				},
				{
					Name:      "charm-data",
					MountPath: "/charm/container",
					SubPath:   "charm/containers/api-server",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/etc/profile.d/juju-introspection.sh",
					SubPath:   "containeragent/etc/profile.d/juju-introspection.sh",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/usr/bin/juju-introspect",
					SubPath:   "charm/bin/containeragent",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/usr/bin/juju-exec",
					SubPath:   "charm/bin/containeragent",
				},
				{
					Name:      "charm-data",
					ReadOnly:  true,
					MountPath: "/usr/bin/juju-dumplogs",
					SubPath:   "charm/bin/containeragent",
				},
			},
			StartupProbe: &core.Probe{
				ProbeHandler: core.ProbeHandler{
					HTTPGet: &core.HTTPGetAction{
						Path: "/v1/health?level=alive",
						Port: intstr.Parse("38811"),
					},
				},
				InitialDelaySeconds: 3,
				TimeoutSeconds:      3,
				PeriodSeconds:       3,
				SuccessThreshold:    1,
				FailureThreshold:    200,
			},
			LivenessProbe: &core.Probe{
				ProbeHandler: core.ProbeHandler{
					HTTPGet: &core.HTTPGetAction{
						Path: "/v1/health?level=alive",
						Port: intstr.Parse("38811"),
					},
				},
				InitialDelaySeconds: 1,
				TimeoutSeconds:      3,
				PeriodSeconds:       5,
				SuccessThreshold:    1,
				FailureThreshold:    2,
			},
			ReadinessProbe: &core.Probe{
				ProbeHandler: core.ProbeHandler{
					HTTPGet: &core.HTTPGetAction{
						Path:   "/health",
						Port:   intstr.FromInt(17777),
						Scheme: core.URISchemeHTTPS,
					},
				},
				InitialDelaySeconds: 1,
				TimeoutSeconds:      3,
				PeriodSeconds:       5,
				SuccessThreshold:    1,
				FailureThreshold:    2,
			},
			SecurityContext: &core.SecurityContext{
				RunAsUser:              pointer.Int64(170),
				RunAsGroup:             pointer.Int64(170),
				ReadOnlyRootFilesystem: pointer.Bool(true),
			},
		},
	}
	statefulSetSpec.Spec.Template.Spec.InitContainers = []core.Container{{
		Name:            "controller-config-seed",
		ImagePullPolicy: core.PullIfNotPresent,
		Image:           "ghcr.io/juju/jujud-operator:" + expectedVersion.String(),
		Command:         []string{"/bin/sh", "-c"},
		Args: []string{`
set -eu
controller_id="${JUJU_K8S_POD_NAME##*-}"
if [ "${controller_id}" = "0" ]; then
    if [ ! -e "/var/lib/juju/template-agent.conf" ]; then
        cp "/var/lib/juju-controller-bootstrap/controller-unit-agent.conf" "/var/lib/juju/template-agent.conf"
    fi
    controller_dir="/var/lib/juju/agents/controller-0"
    controller_template="${controller_dir}/template-agent.conf"
    if [ ! -e "${controller_template}" ]; then
        mkdir -p "${controller_dir}"
        cp "/var/lib/juju-controller-bootstrap/controller-agent.conf" "${controller_template}"
        chmod 600 "${controller_template}"
    fi
    recovery_params="/var/lib/juju/recovery/params"
    if [ -e "/var/lib/juju-controller-bootstrap/recovery-params" ] && [ ! -e "${controller_dir}/agent.conf" ]; then
        mkdir -p "/var/lib/juju/recovery"
        install -m 600 "/var/lib/juju-controller-bootstrap/recovery-params" "${recovery_params}.tmp"
        mv -f "${recovery_params}.tmp" "${recovery_params}"
    fi
fi
seed_nonce="/var/lib/juju-controller-bootstrap/controller-nonce-${controller_id}"
if [ -e "${seed_nonce}" ]; then
    cp "${seed_nonce}" "/var/lib/juju/nonce.txt"
fi
`},
		Env: []core.EnvVar{
			{
				Name: "JUJU_K8S_POD_NAME",
				ValueFrom: &core.EnvVarSource{
					FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.name"},
				},
			},
		},
		VolumeMounts: []core.VolumeMount{
			{
				Name:      "storage",
				MountPath: "/var/lib/juju",
			},
			{
				Name:      "juju-controller-test-agent-conf",
				MountPath: "/var/lib/juju-controller-bootstrap",
				ReadOnly:  true,
			},
		},
		SecurityContext: &core.SecurityContext{
			RunAsUser:  pointer.Int64(170),
			RunAsGroup: pointer.Int64(170),
		},
	}, {
		Name:            "charm-init",
		ImagePullPolicy: core.PullIfNotPresent,
		Image:           "ghcr.io/juju/jujud-operator:" + expectedVersion.String(),
		WorkingDir:      "/var/lib/juju",
		Command:         []string{"/opt/containeragent"},
		Args: []string{
			"init",
			"--containeragent-pebble-dir", "/containeragent/pebble",
			"--charm-modified-version", "0",
			"--data-dir", "/var/lib/juju",
			"--bin-dir", "/charm/bin",
			"--profile-dir", "/containeragent/etc/profile.d",
			"--pebble-identities-file", "/charm/etc/pebble/identities.yaml",
			"--pebble-charm-identity", "170",
			"--controller",
		},
		Env: []core.EnvVar{
			{
				Name:  "JUJU_CONTAINER_NAMES",
				Value: "api-server",
			},
			{
				Name: "JUJU_K8S_POD_NAME",
				ValueFrom: &core.EnvVarSource{
					FieldRef: &core.ObjectFieldSelector{
						FieldPath: "metadata.name",
					},
				},
			},
			{
				Name: "JUJU_K8S_POD_UUID",
				ValueFrom: &core.EnvVarSource{
					FieldRef: &core.ObjectFieldSelector{
						FieldPath: "metadata.uid",
					},
				},
			},
		},
		EnvFrom: []core.EnvFromSource{
			{
				SecretRef: &core.SecretEnvSource{
					LocalObjectReference: core.LocalObjectReference{
						Name: "controller-application-config",
					},
				},
			},
		},
		VolumeMounts: []core.VolumeMount{
			{
				Name:      "charm-data",
				MountPath: "/charm/bin",
				SubPath:   "charm/bin",
			}, {
				Name:      "charm-data",
				MountPath: "/charm/containers",
				SubPath:   "charm/containers",
			}, {
				Name:      "charm-data",
				MountPath: "/containeragent/pebble",
				SubPath:   "containeragent/pebble",
			}, {
				Name:      "charm-data",
				MountPath: "/containeragent/etc/profile.d",
				SubPath:   "containeragent/etc/profile.d",
			}, {
				Name:      "charm-data",
				MountPath: "/charm/etc/pebble/",
				SubPath:   "charm/etc/pebble/",
			}, {
				Name:      "storage",
				MountPath: "/var/lib/juju",
			},
		},
		SecurityContext: &core.SecurityContext{
			RunAsUser:  new(int64(170)),
			RunAsGroup: new(int64(170)),
			//TODO: this should be set
			//ReadOnlyRootFilesystem: pointer.Bool(true),
		},
	}}

	controllerServiceAccount := &core.ServiceAccount{
		ObjectMeta: v1.ObjectMeta{
			Name:      "controller",
			Namespace: "controller-1",
			Labels: map[string]string{
				"app.kubernetes.io/managed-by":  "juju",
				"app.kubernetes.io/name":        "juju-controller-test",
				"model.juju.is/disable-webhook": "true",
			},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		AutomountServiceAccountToken: pointer.BoolPtr(true),
	}

	controllerServiceAccountPatchedWithSecretCAASImageRepo := &core.ServiceAccount{}
	*controllerServiceAccountPatchedWithSecretCAASImageRepo = *controllerServiceAccount
	controllerServiceAccountPatchedWithSecretCAASImageRepo.ImagePullSecrets = append(
		controllerServiceAccountPatchedWithSecretCAASImageRepo.ImagePullSecrets,
		core.LocalObjectReference{Name: secretCAASImageRepo.Name},
	)

	controllerServiceCRB := &rbacv1.ClusterRoleBinding{
		ObjectMeta: v1.ObjectMeta{
			Name: "controller-1",
			Labels: map[string]string{
				"model.juju.is/name":    "controller",
				"controller.juju.is/id": "deadbeef-1bad-500d-9000-4b1d0d06f00d",
			},
			Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
		},
		Subjects: []rbacv1.Subject{
			{
				Kind:      "ServiceAccount",
				Name:      "controller",
				Namespace: "controller-1",
			},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "cluster-admin",
		},
	}

	errChan := make(chan error)
	done := make(chan struct{})
	s.AddCleanup(func(c *tc.C) {
		close(done)
	})

	// Ensure storage class is inplace.
	_, err = s.mockStorageClass.Create(c.Context(), &sc, v1.CreateOptions{})
	c.Assert(err, tc.ErrorIsNil)

	serviceWatcher, err := s.mockServices.Watch(c.Context(), v1.ListOptions{LabelSelector: "app.kubernetes.io/name=juju-controller-test"})
	c.Assert(err, tc.ErrorIsNil)
	defer serviceWatcher.Stop()
	serviceChanges := serviceWatcher.ResultChan()

	statefulsetWatcher, err := s.mockStatefulSets.Watch(c.Context(), v1.ListOptions{LabelSelector: "app.kubernetes.io/name=juju-controller-test"})
	c.Assert(err, tc.ErrorIsNil)
	defer statefulsetWatcher.Stop()
	statefulsetChanges := statefulsetWatcher.ResultChan()

	go func() {
		errChan <- controllerStacker.Deploy(c.Context())
	}()
	go func(clk *testclock.Clock) {
		for {
			select {
			case <-done:
				return
			case <-serviceChanges:
				// Ensure service address is available.
				svc, err := s.mockServices.Get(c.Context(), "juju-controller-test-service", v1.GetOptions{})
				c.Assert(err, tc.ErrorIsNil)
				c.Assert(svc, tc.DeepEquals, svcNotFullyProvisioned)

				svc.Spec.ClusterIP = svcPublicIP
				svc, err = s.mockServices.Update(c.Context(), svc, v1.UpdateOptions{})
				c.Assert(err, tc.ErrorIsNil)
				c.Assert(svc, tc.DeepEquals, svcProvisioned)
				err = clk.WaitAdvance(3*time.Second, coretesting.ShortWait, 1)
				c.Assert(err, tc.ErrorIsNil)
				serviceChanges = nil
			case <-statefulsetChanges:
				// Ensure pod created - the fake client does not automatically create pods for the statefulset.
				podName := s.pcfg.GetPodName()
				ss, err := s.mockStatefulSets.Get(c.Context(), `juju-controller-test`, v1.GetOptions{})
				c.Assert(err, tc.ErrorIsNil)

				mc := tc.NewMultiChecker()
				mc.AddExpr(`_.Spec.Template.Spec.Containers[_].VolumeMounts`,
					tc.UnorderedMatch[[]core.VolumeMount](tc.DeepEquals), tc.ExpectedValue)
				mc.AddExpr(`_.Spec.Template.Spec.InitContainers[_].VolumeMounts`,
					tc.UnorderedMatch[[]core.VolumeMount](tc.DeepEquals), tc.ExpectedValue)
				c.Assert(ss, mc, statefulSetSpec)
				p := &core.Pod{
					ObjectMeta: v1.ObjectMeta{
						Name: podName,
						Labels: map[string]string{
							"app.kubernetes.io/name":        "juju-controller-test",
							"model.juju.is/disable-webhook": "true",
						},
						Annotations: map[string]string{"controller.juju.is/id": coretesting.ControllerTag.Id()},
					},
				}
				p.Spec = ss.Spec.Template.Spec

				pp, err := s.mockPods.Create(c.Context(), p, v1.CreateOptions{})
				c.Assert(err, tc.ErrorIsNil)

				_, err = s.broker.GetPod(c.Context(), podName)
				c.Assert(err, tc.ErrorIsNil)
				podFirer()
				pp.Status.Phase = core.PodRunning
				_, err = s.mockPods.Update(c.Context(), pp, v1.UpdateOptions{})
				c.Assert(err, tc.ErrorIsNil)
				podFirer()
				statefulsetChanges = nil
			}
		}
	}(s.clock)

	select {
	case err := <-errChan:
		c.Assert(err, tc.ErrorIsNil)

		ss, err := s.mockStatefulSets.Get(c.Context(), `juju-controller-test`, v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		mc := tc.NewMultiChecker()
		mc.AddExpr(`_.Spec.Template.Spec.Containers[_].VolumeMounts`,
			tc.UnorderedMatch[[]core.VolumeMount](tc.DeepEquals), tc.ExpectedValue)
		mc.AddExpr(`_.Spec.Template.Spec.InitContainers[_].VolumeMounts`,
			tc.UnorderedMatch[[]core.VolumeMount](tc.DeepEquals), tc.ExpectedValue)
		c.Assert(ss, mc, statefulSetSpec)

		svc, err := s.mockServices.Get(c.Context(), `juju-controller-test-service`, v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(svc, tc.DeepEquals, svcProvisioned)

		headless, err := s.mockServices.Get(c.Context(), `juju-controller-test-service-endpoints`, v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(headless, tc.DeepEquals, headlessSvc)

		secret, err := s.mockSecrets.Get(c.Context(), "juju-controller-test-application-config", v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(secret, tc.DeepEquals, secretControllerAppConfig)

		configmap, err := s.mockConfigMaps.Get(c.Context(), "juju-controller-test-configmap", v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(configmap, tc.DeepEquals, configMapWithAgentConfAdded)

		crb, err := s.mockClusterRoleBindings.Get(c.Context(), `controller-1`, v1.GetOptions{})
		c.Assert(err, tc.ErrorIsNil)
		c.Assert(crb, tc.DeepEquals, controllerServiceCRB)

		c.Assert(bootstrapWatchers, tc.HasLen, 2)
		c.Assert(workertest.CheckKilled(c, bootstrapWatchers[0]), tc.ErrorIsNil)
		c.Assert(workertest.CheckKilled(c, bootstrapWatchers[1]), tc.ErrorIsNil)
		c.Assert(execClient.copyParams, tc.HasLen, 1)
		c.Check(execClient.copyParams[0].Src.Path, tc.Equals, "/tmp/controller.charm")
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for deploy return")
	}
}

func (s *bootstrapSuite) TestBootstrapFailedTimeout(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	// Eventually the namespace wil be set to controllerName.
	// So we have to specify the final namespace(controllerName) for later use.
	newK8sClientFunc, newK8sRestClientFunc := s.setupK8sRestClient(c, s.pcfg.ControllerName)
	_, err := s.mockNamespaces.Get(c.Context(), s.namespace, v1.GetOptions{})
	c.Assert(err, tc.Satisfies, k8serrors.IsNotFound)

	var watchers []k8swatcher.KubernetesNotifyWatcher
	s.setupBroker(c, newK8sClientFunc, newK8sRestClientFunc, &watchers)

	// Broker's namespace is "controller" now - controllerModelConfig.Name()
	c.Assert(s.broker.Namespace(), tc.DeepEquals, s.namespace)
	c.Assert(
		s.broker.GetAnnotations().ToMap(), tc.DeepEquals,
		map[string]string{
			"model.juju.is/id":      s.cfg.UUID(),
			"controller.juju.is/id": coretesting.ControllerTag.Id(),
		},
	)

	// Done in broker.Bootstrap method actually.
	s.broker.GetAnnotations().Add("controller.juju.is/is-controller", "true")

	s.pcfg.Bootstrap.Timeout = 10 * time.Minute
	s.pcfg.Bootstrap.ControllerExternalIPs = []string{"10.0.0.1"}
	s.pcfg.Bootstrap.IgnoreProxy = true

	controllerStacker := s.controllerStackerGetter()
	mockStdCtx := mocks.NewMockContext(ctrl)

	ns := &core.Namespace{
		ObjectMeta: v1.ObjectMeta{
			Name:   s.namespace,
			Labels: map[string]string{"app.kubernetes.io/managed-by": "juju", "model.juju.is/name": "controller-1"},
		},
	}
	ns.Name = s.namespace
	s.ensureJujuNamespaceAnnotations(true, ns)

	ctxDoneChan := make(chan struct{}, 1)

	// Logging during bootstrap/cleanup extracts the trace ID from the
	// context, so allow Value lookups from the mock context.
	mockStdCtx.EXPECT().Value(gomock.Any()).Return(nil).AnyTimes()

	gomock.InOrder(
		mockStdCtx.EXPECT().Err().Return(nil),
		mockStdCtx.EXPECT().Done().DoAndReturn(func() <-chan struct{} {
			ctxDoneChan <- struct{}{}
			return ctxDoneChan
		}),
		mockStdCtx.EXPECT().Err().Return(context.DeadlineExceeded).MinTimes(1),
	)

	errChan := make(chan error)
	go func() {
		errChan <- controllerStacker.Deploy(mockStdCtx)
	}()

	select {
	case err := <-errChan:
		c.Assert(err, tc.ErrorMatches, `creating service for controller: waiting for controller service address fully provisioned timeout`)
		c.Assert(watchers, tc.HasLen, 0)
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for deploy return")
	}
}

// hostExec runs the same shell commands as the pod exec client, with the
// test's temporary data directory standing in for the pod's filesystem.
type hostExec struct {
	k8sexec.Executor
	binDir   string
	replyErr error
}

func (e *hostExec) Exec(ctx context.Context, params k8sexec.ExecParams, _ <-chan struct{}) error {
	searchPath := "/usr/bin:/bin"
	if e.binDir != "" {
		searchPath = e.binDir + ":" + searchPath
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", strings.Join(params.Commands, " "))
	cmd.Env = append(cmd.Environ(), "PATH="+searchPath)
	cmd.Env = append(cmd.Env, params.Env...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = params.Stdin, params.Stdout, params.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return k8sclientexec.CodeExitError{Code: exitErr.ExitCode(), Err: err}
		}
		return err
	}
	return e.replyErr
}

type localControllerCharmExec struct {
	execErrAt int
	execErr   error
	stderr    string
	copyErr   error

	execCommands  [][]string
	execPod       string
	execContainer string
	copyParams    []k8sexec.CopyParams
}

func (e *localControllerCharmExec) Status(context.Context, k8sexec.StatusParams) (*k8sexec.Status, error) {
	return nil, nil
}

func (e *localControllerCharmExec) Exec(_ context.Context, params k8sexec.ExecParams, _ <-chan struct{}) error {
	e.execPod, e.execContainer = params.PodName, params.ContainerName
	e.execCommands = append(e.execCommands, params.Commands)
	if e.execErrAt != len(e.execCommands) {
		return nil
	}
	if e.stderr != "" && params.Stderr != nil {
		_, _ = io.WriteString(params.Stderr, e.stderr)
	}
	return e.execErr
}

func (e *localControllerCharmExec) Copy(_ context.Context, params k8sexec.CopyParams, _ <-chan struct{}) error {
	e.copyParams = append(e.copyParams, params)
	return e.copyErr
}

func (e *localControllerCharmExec) RawClient() clientkubernetes.Interface {
	return nil
}

func (e *localControllerCharmExec) NameSpace() string {
	return "controller-1"
}

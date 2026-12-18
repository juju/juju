// Copyright 2018 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package provisionertask_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/juju/clock"
	"github.com/juju/collections/set"
	"github.com/juju/collections/transform"
	"github.com/juju/errors"
	"github.com/juju/names/v6"
	"github.com/juju/retry"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"
	"github.com/kr/pretty"

	"github.com/juju/juju/api"
	apiprovisioner "github.com/juju/juju/api/agent/provisioner"
	"github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/core/status"
	coretesting "github.com/juju/juju/core/testing"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/imagemetadata"
	"github.com/juju/juju/environs/instances"
	environmocks "github.com/juju/juju/environs/testing"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	providermocks "github.com/juju/juju/internal/provider/common/mocks"
	"github.com/juju/juju/internal/provisionertask"
	"github.com/juju/juju/internal/storage"
	"github.com/juju/juju/internal/testhelpers"
	internaltesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/tools"
	jujunames "github.com/juju/juju/juju/names"
	"github.com/juju/juju/rpc/params"
)

const (
	numProvisionWorkersForTesting = 4
)

func machineInstanceInfoSetter(machineProvisionerAPI apiprovisioner.MachineProvisioner) func(
	ctx context.Context,
	id instance.Id,
	displayName string,
	nonce string,
	characteristics *instance.HardwareCharacteristics,
	networkConfig []params.NetworkConfig,
	volumes []params.Volume,
	volumeAttachments map[string]params.VolumeAttachmentInfo,
) error {
	return machineProvisionerAPI.SetInstanceInfo
}

type ProvisionerTaskSuite struct {
	testhelpers.IsolationSuite

	setupDone            chan bool
	modelMachinesChanges chan []string
	modelMachinesWatcher watcher.StringsWatcher

	machineErrorRetryChanges chan struct{}
	machineErrorRetryWatcher watcher.NotifyWatcher

	controllerAPI    *MockControllerAPI
	machinesAPI      *MockMachinesAPI
	modelConfig      *config.Config
	modelConfigErr   error
	modelConfigCalls int

	instances      []instances.Instance
	instanceBroker *testInstanceBroker
}

func TestProvisionerTaskSuite(t *testing.T) {
	tc.Run(t, &ProvisionerTaskSuite{})
}

func (s *ProvisionerTaskSuite) SetUpTest(c *tc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.setupDone = make(chan bool)
	s.modelMachinesChanges = make(chan []string)
	s.modelMachinesWatcher = watchertest.NewMockStringsWatcher(s.modelMachinesChanges)

	s.machineErrorRetryChanges = make(chan struct{})
	s.machineErrorRetryWatcher = watchertest.NewMockNotifyWatcher(s.machineErrorRetryChanges)
	s.modelConfigErr = nil
	s.modelConfigCalls = 0

	s.instances = []instances.Instance{}
	s.instanceBroker = &testInstanceBroker{
		Stub:      &testhelpers.Stub{},
		callsChan: make(chan string, 2),
		allInstancesFunc: func(ctx context.Context) ([]instances.Instance, error) {
			return s.instances, s.instanceBroker.NextErr()
		},
	}
}

func (s *ProvisionerTaskSuite) TestStartStop(c *tc.C) {
	// We expect no calls to the task API.
	defer s.setUpMocks(c).Finish()

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	workertest.CheckAlive(c, task)
	workertest.CleanKill(c, task)

	err := workertest.CheckKilled(c, task)
	c.Assert(err, tc.ErrorIsNil)
	err = workertest.CheckKilled(c, s.modelMachinesWatcher)
	c.Assert(err, tc.ErrorIsNil)
	err = workertest.CheckKilled(c, s.machineErrorRetryWatcher)
	c.Assert(err, tc.ErrorIsNil)
	s.instanceBroker.CheckNoCalls(c)
}

func (s *ProvisionerTaskSuite) TestStopInstancesIgnoresMachinesWithKeep(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	i0 := &testInstance{id: "zero"}
	i1 := &testInstance{id: "one"}
	s.instances = []instances.Instance{
		i0,
		i1,
	}

	m0 := &testMachine{
		c:        c,
		id:       "0",
		life:     life.Dead,
		instance: i0,
	}
	m1 := &testMachine{
		c:            c,
		id:           "1",
		life:         life.Dead,
		instance:     i1,
		keepInstance: true,
	}

	s.expectMachines(m0, m1)

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	c.Assert(m0.markForRemoval, tc.IsFalse)
	c.Assert(m1.markForRemoval, tc.IsFalse)

	s.sendModelMachinesChange(c, "0", "1")

	s.waitForTask(c, []string{"AllRunningInstances", "StopInstances"})

	workertest.CleanKill(c, task)
	close(s.instanceBroker.callsChan)
	s.instanceBroker.CheckCalls(c, []testhelpers.StubCall{
		{FuncName: "AllRunningInstances"},
		{FuncName: "StopInstances", Args: []any{[]instance.Id{"zero"}}},
	})
	c.Assert(m0.markForRemoval, tc.IsTrue)
	c.Assert(m1.markForRemoval, tc.IsTrue)
}

func (s *ProvisionerTaskSuite) TestProvisionerRetries(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	m0 := &testMachine{c: c, id: "0"}
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(
		[]apiprovisioner.MachineStatusResult{{Machine: m0, Status: params.StatusResult{}}}, nil)
	s.expectProvisioningInfo(m0)

	s.instanceBroker.SetErrors(
		errors.New("errors 1"),
		errors.New("errors 2"),
	)

	task := s.newProvisionerTaskWithRetry(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		provisionertask.RetryStrategy{
			RetryDelay: 0 * time.Second,
			RetryCount: 1,
		},
		numProvisionWorkersForTesting,
	)

	s.sendMachineErrorRetryChange(c)

	s.waitForTask(c, []string{"StartInstance", "StartInstance"})

	workertest.CleanKill(c, task)
	close(s.instanceBroker.callsChan)
	c.Assert(m0.password, tc.Not(tc.Equals), "")
	s.instanceBroker.CheckCallNames(c, "StartInstance", "StartInstance")
}

func (s *ProvisionerTaskSuite) waitForProvisioned(c *tc.C, m *testMachine) {
	c.Log("waiting for machine to be provisioned")
	for {
		_, err := m.InstanceId(c.Context())
		if err == nil {
			if m.GetPassword() == "" {
				c.Fatalf("provisioned machine %q does not have a password", m.id)
			}
			return
		}
		time.Sleep(coretesting.ShortWait)
	}
}

func (s *ProvisionerTaskSuite) waitForEnsureDeadCalls(c *tc.C, m *testMachine, calls int) {
	c.Logf("waiting for %d ensure dead call(s)", calls)
	for m.EnsureDeadCalls() < calls {
		select {
		case <-c.Context().Done():
			c.Fatalf("timed out waiting for EnsureDead on machine %q", m.id)
		case <-time.After(coretesting.ShortWait):
		}
	}
}

// expectNoTransientErrors expects the machines with transient errors to be
// looked up, as they are whenever a machine error retry is signalled.
func (s *ProvisionerTaskSuite) expectNoTransientErrors() {
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(nil, nil).AnyTimes()
}

func (s *ProvisionerTaskSuite) waitForRemovalMark(c *tc.C, m *testMachine) {
	c.Log("waiting for removal mark")
	for {
		if m.GetMarkForRemoval() {
			return
		}
		time.Sleep(coretesting.ShortWait)
	}
}

func (s *ProvisionerTaskSuite) waitForInstanceStatus(c *tc.C, m *testMachine, status status.Status) string {
	c.Logf("waiting for instance status %v", status)
	for {
		instStatus, info, err := m.InstanceStatus(c.Context())
		c.Assert(err, tc.ErrorIsNil)
		if instStatus == status {
			return info
		}
		time.Sleep(coretesting.ShortWait)
	}
}

var (
	validCloudInitUserData = map[string]any{
		"packages":        []any{"python-keystoneclient", "python-glanceclient"},
		"preruncmd":       []any{"mkdir /tmp/preruncmd", "mkdir /tmp/preruncmd2"},
		"postruncmd":      []any{"mkdir /tmp/postruncmd", "mkdir /tmp/postruncmd2"},
		"package_upgrade": false,
	}
	possibleImageMetadata = []*imagemetadata.ImageMetadata{{
		Id:          "image-12334",
		Arch:        "amd64",
		RegionName:  "west",
		RegionAlias: "west",
		Stream:      "proposed",
		Version:     "6.6.6",
	}}
)

func (s *ProvisionerTaskSuite) TestSetUpToStartMachine(c *tc.C) {
	defer s.setUpMocks(c).Finish()
	s.modelConfig = s.newModelConfig(c, true, true)

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	m0 := &testMachine{c: c, id: "0"}
	vers := semversion.MustParse("2.99.0")
	res := params.ProvisioningInfoResult{
		Result: &params.ProvisioningInfo{
			Constraints: constraints.MustParse("mem=666G"),
			Base:        params.Base{Name: "ubuntu", Channel: "22.04"},
			Placement:   "foo=bar",
			Tags:        map[string]string{"hello": "world"},
			ImageMetadata: []params.CloudImageMetadata{{
				ImageId: "image-12334",
				Arch:    "amd64",
				Region:  "west",
				Stream:  "proposed",
				Version: "6.6.6",
			}},
			EndpointBindings:            map[string]string{"endpoint": "space"},
			ControllerConfig:            internaltesting.FakeControllerConfig(),
			CloudInitUserData:           validCloudInitUserData,
			ProvisioningNetworkTopology: params.ProvisioningNetworkTopology{},
		},
	}
	startInstanceParams, err := provisionertask.SetupToStartMachine(c, task, m0, &vers, res)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(startInstanceParams.InstanceConfig, tc.NotNil)
	c.Assert(startInstanceParams.InstanceConfig.APIInfo, tc.NotNil)
	c.Assert(startInstanceParams.InstanceConfig.APIInfo.Password, tc.Not(tc.Equals), "")
	startInstanceParams.InstanceConfig.APIInfo.Password = ""
	c.Assert(startInstanceParams.InstanceConfig.MachineNonce, tc.Not(tc.Equals), "")
	startInstanceParams.InstanceConfig.MachineNonce = ""
	c.Assert(startInstanceParams.StatusCallback, tc.NotNil)
	startInstanceParams.StatusCallback = nil
	c.Assert(startInstanceParams.Abort, tc.NotNil)
	startInstanceParams.Abort = nil

	want := machineStartInstanceArg("0")
	want.Constraints = constraints.MustParse("mem=666G")
	want.Placement = "foo=bar"
	want.InstanceConfig.Tags = map[string]string{"hello": "world"}
	want.InstanceConfig.CloudInitUserData = validCloudInitUserData
	want.InstanceConfig.EnableOSRefreshUpdate = true
	want.InstanceConfig.EnableOSUpgrade = true
	want.ImageMetadata = possibleImageMetadata
	want.EndpointBindings = map[string]network.Id{"endpoint": "space"}
	c.Assert(startInstanceParams, tc.DeepEquals, *want)
	c.Check(s.modelConfigCalls, tc.Equals, 1)
}

// TestSetUpToStartMachineDisablesOSUpdates verifies that a new machine has
// the model's disabled OS update settings before it reaches the provider.
func (s *ProvisionerTaskSuite) TestSetUpToStartMachineDisablesOSUpdates(c *tc.C) {
	defer s.setUpMocks(c).Finish()
	s.modelConfig = s.newModelConfig(c, false, false)

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	result := params.ProvisioningInfoResult{
		Result: &params.ProvisioningInfo{
			Base:             params.Base{Name: "ubuntu", Channel: "22.04"},
			ControllerConfig: internaltesting.FakeControllerConfig(),
		},
	}
	version := semversion.MustParse("2.99.0")
	startInstanceParams, err := provisionertask.SetupToStartMachine(
		c, task, &testMachine{c: c, id: "0"}, &version, result,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(startInstanceParams.InstanceConfig.EnableOSRefreshUpdate, tc.IsFalse)
	c.Check(startInstanceParams.InstanceConfig.EnableOSUpgrade, tc.IsFalse)
	c.Check(s.modelConfigCalls, tc.Equals, 1)
}

// TestSetUpToStartMachineTracingConfig verifies that the tracing config
// fields from params.ProvisioningInfo are copied onto the
// instancecfg.InstanceConfig so the machine agent starts exporting
// telemetry on first boot.
func (s *ProvisionerTaskSuite) TestSetUpToStartMachineTracingConfig(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	m0 := &testMachine{c: c, id: "0"}
	vers := semversion.MustParse("2.99.0")

	insecure := true
	stackTraces := true
	sampleRatio := 0.5
	tailSamplingThreshold := "5s"
	res := params.ProvisioningInfoResult{
		Result: &params.ProvisioningInfo{
			Constraints:                 constraints.MustParse("mem=666G"),
			Base:                        params.Base{Name: "ubuntu", Channel: "22.04"},
			ControllerConfig:            internaltesting.FakeControllerConfig(),
			ProvisioningNetworkTopology: params.ProvisioningNetworkTopology{},

			TracingHTTPEndpoint:          "http://otel.example.com:4318",
			TracingGRPCEndpoint:          "grpc://otel.example.com:4317",
			TracingCACertificate:         "ca-cert",
			TracingInsecureSkipVerify:    &insecure,
			TracingStackTraces:           &stackTraces,
			TracingSampleRatio:           &sampleRatio,
			TracingTailSamplingThreshold: &tailSamplingThreshold,
		},
	}
	startInstanceParams, err := provisionertask.SetupToStartMachine(c, task, m0, &vers, res)
	c.Assert(err, tc.ErrorIsNil)

	icfg := startInstanceParams.InstanceConfig
	c.Assert(icfg, tc.NotNil)
	c.Check(icfg.TracingHTTPEndpoint, tc.Equals, "http://otel.example.com:4318")
	c.Check(icfg.TracingGRPCEndpoint, tc.Equals, "grpc://otel.example.com:4317")
	c.Check(icfg.TracingCACertificate, tc.Equals, "ca-cert")
	c.Assert(icfg.TracingInsecureSkipVerify, tc.NotNil)
	c.Check(*icfg.TracingInsecureSkipVerify, tc.IsTrue)
	c.Assert(icfg.TracingStackTraces, tc.NotNil)
	c.Check(*icfg.TracingStackTraces, tc.IsTrue)
	c.Assert(icfg.TracingSampleRatio, tc.NotNil)
	c.Check(*icfg.TracingSampleRatio, tc.Equals, 0.5)
	c.Assert(icfg.TracingTailSamplingThreshold, tc.NotNil)
	c.Check(*icfg.TracingTailSamplingThreshold, tc.Equals, "5s")
}

// TestSetUpToStartMachineLokiConfig verifies that the Loki config fields
// from params.ProvisioningInfo are copied onto the instancecfg.InstanceConfig.
func (s *ProvisionerTaskSuite) TestSetUpToStartMachineLokiConfig(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	m0 := &testMachine{c: c, id: "0"}
	vers := semversion.MustParse("2.99.0")
	insecure := true
	res := params.ProvisioningInfoResult{
		Result: &params.ProvisioningInfo{
			Constraints:                 constraints.MustParse("mem=666G"),
			Base:                        params.Base{Name: "ubuntu", Channel: "22.04"},
			ControllerConfig:            internaltesting.FakeControllerConfig(),
			ProvisioningNetworkTopology: params.ProvisioningNetworkTopology{},

			LokiEndpoint:           "https://loki.example.com/loki/api/v1/push",
			LokiCACert:             "loki-ca-cert",
			LokiInsecureSkipVerify: &insecure,
			LokiOrgID:              "org-123",
		},
	}
	startInstanceParams, err := provisionertask.SetupToStartMachine(c, task, m0, &vers, res)
	c.Assert(err, tc.ErrorIsNil)

	icfg := startInstanceParams.InstanceConfig
	c.Assert(icfg, tc.NotNil)
	c.Check(icfg.LokiEndpoint, tc.Equals, "https://loki.example.com/loki/api/v1/push")
	c.Check(icfg.LokiCACert, tc.Equals, "loki-ca-cert")
	c.Assert(icfg.LokiInsecureSkipVerify, tc.NotNil)
	c.Check(*icfg.LokiInsecureSkipVerify, tc.IsTrue)
	c.Check(icfg.LokiOrgID, tc.Equals, "org-123")
}

// TestSetUpToStartMachineTracingConfigEmpty verifies that when no tracing
// config is supplied, the InstanceConfig tracing fields remain at their
// zero values so the agent falls back to defaults.
func (s *ProvisionerTaskSuite) TestSetUpToStartMachineTracingConfigEmpty(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	m0 := &testMachine{c: c, id: "0"}
	vers := semversion.MustParse("2.99.0")
	res := params.ProvisioningInfoResult{
		Result: &params.ProvisioningInfo{
			Constraints:                 constraints.MustParse("mem=666G"),
			Base:                        params.Base{Name: "ubuntu", Channel: "22.04"},
			ControllerConfig:            internaltesting.FakeControllerConfig(),
			ProvisioningNetworkTopology: params.ProvisioningNetworkTopology{},
		},
	}
	startInstanceParams, err := provisionertask.SetupToStartMachine(c, task, m0, &vers, res)
	c.Assert(err, tc.ErrorIsNil)

	icfg := startInstanceParams.InstanceConfig
	c.Assert(icfg, tc.NotNil)
	c.Check(icfg.TracingHTTPEndpoint, tc.Equals, "")
	c.Check(icfg.TracingGRPCEndpoint, tc.Equals, "")
	c.Check(icfg.TracingCACertificate, tc.Equals, "")
	c.Check(icfg.TracingInsecureSkipVerify, tc.IsNil)
	c.Check(icfg.TracingStackTraces, tc.IsNil)
	c.Check(icfg.TracingSampleRatio, tc.IsNil)
	c.Check(icfg.TracingTailSamplingThreshold, tc.IsNil)
}

func (s *ProvisionerTaskSuite) TestProvisionerSetsErrorStatusWhenNoToolsAreAvailable(c *tc.C) {
	defer s.setUpMocks(c).Finish()
	s.modelConfig = s.newModelConfigWithAgentVersion(c, false, false, semversion.MustParse("6.6.6"))

	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	m0 := &testMachine{
		c:  c,
		id: "0",
	}

	s.expectMachines(m0)
	s.expectProvisioningInfo(m0)
	s.sendModelMachinesChange(c, "0")

	// Ensure machine error status was set, and the error matches
	msg := s.waitForInstanceStatus(c, m0, status.ProvisioningError)
	c.Check(msg, tc.Equals, "no matching agent binaries available")
}

func (s *ProvisionerTaskSuite) TestQueueStartMachinesFailsWithoutModelAgentVersion(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	modelConfig, err := config.New(config.NoDefaults, internaltesting.FakeConfig())
	c.Assert(err, tc.ErrorIsNil)
	s.modelConfig = modelConfig

	task := s.newProvisionerTask(
		c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	machine := &testMachine{c: c, id: "0"}
	s.expectProvisioningInfo(machine)

	err = provisionertask.QueueStartMachines(c, task, machine)
	c.Check(err, tc.ErrorMatches, "failed to get model's agent version\\.")
	c.Check(machine.password, tc.Equals, "")
	s.instanceBroker.CheckNoCalls(c)
}

func (s *ProvisionerTaskSuite) TestQueueStartMachinesPropagatesModelConfigError(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	s.modelConfigErr = errors.New("cannot load model config")
	task := s.newProvisionerTask(
		c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	defer workertest.CleanKill(c, task)

	machine := &testMachine{c: c, id: "0"}
	s.expectProvisioningInfo(machine)

	err := provisionertask.QueueStartMachines(c, task, machine)
	c.Check(err, tc.ErrorIs, s.modelConfigErr)
	c.Check(machine.password, tc.Equals, "")
	s.instanceBroker.CheckNoCalls(c)
}

func (s *ProvisionerTaskSuite) TestEvenZonePlacement(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// There are 3 available usedZones, so test with 4 machines
	// to ensure even spread across usedZones.
	machines := []*testMachine{{
		c:  c,
		id: "0",
	}, {
		c:  c,
		id: "1",
	}, {
		c:  c,
		id: "2",
	}, {
		c:  c,
		id: "3",
	}}
	broker := s.setUpZonedEnviron(ctrl, machines...)
	azConstraints := newAZConstraintStartInstanceParamsMatcher()
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).Times(len(machines))

	// We need to coordinate access to usedZones by the worker, executing the
	// expectations below on a separate Goroutine, and the test logic.
	zoneLock := sync.Mutex{}
	var usedZones []string

	for _, m := range machines {
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).
			DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
				zoneLock.Lock()
				usedZones = append(usedZones, params.AvailabilityZone)
				zoneLock.Unlock()
				return &environs.StartInstanceResult{
					Instance: &testInstance{id: "instance-" + m.id},
				}, nil
			})
	}

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	s.sendModelMachinesChange(c, "0", "1", "2", "3")

	retryCallArgs := retry.CallArgs{
		Clock:       clock.WallClock,
		MaxDuration: coretesting.LongWait,
		Delay:       10 * time.Millisecond,
		Func: func() error {
			zoneLock.Lock()
			if len(usedZones) == 4 {
				return nil
			}
			zoneLock.Unlock()
			return errors.Errorf("Not ready yet")
		},
	}
	err := retry.Call(retryCallArgs)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.modelConfigCalls, tc.Equals, 1)

	zoneCounts := make(map[string]int)
	for _, z := range usedZones {
		count := zoneCounts[z] + 1
		zoneCounts[z] = count
	}
	for z, count := range zoneCounts {
		if count == 0 || count > 2 {
			c.Fatalf("expected either 1 or 2 machines for %v, got %d", z, count)
		}
	}
	c.Assert(set.NewStrings(usedZones...).SortedValues(), tc.DeepEquals, []string{"az1", "az2", "az3"})

	for _, m := range machines {
		c.Assert(m.password, tc.Not(tc.Equals), "")
	}
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestMultipleSpaceConstraints(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "spaces=alpha,beta",
		topology: params.ProvisioningNetworkTopology{
			SubnetAZs: map[string][]string{
				"subnet-1": {"az-1"},
				"subnet-2": {"az-2"},
			},
			SpaceSubnets: map[string][]string{
				"alpha": {"subnet-1"},
				"beta":  {"subnet-2"},
			},
		},
	}
	broker := s.setUpZonedEnviron(ctrl, m0)
	spaceConstraints := newSpaceConstraintStartInstanceParamsMatcher("alpha", "beta")

	spaceConstraints.addMatch("subnets-to-zones", func(p environs.StartInstanceParams) bool {
		if len(p.SubnetsToZones) != 2 {
			return false
		}

		// Order independence.
		for _, subZones := range p.SubnetsToZones {
			for sub, zones := range subZones {
				var zone string

				switch sub {
				case "subnet-1":
					zone = "az-1"
				case "subnet-2":
					zone = "az-2"
				default:
					return false
				}

				if len(zones) != 1 || zones[0] != zone {
					return false
				}
			}
		}

		return true
	})

	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), spaceConstraints).Return([]string{}, nil)

	// Use satisfaction of this call as the synchronisation point.
	broker.EXPECT().StartInstance(gomock.Any(), spaceConstraints).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil)
	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)

	s.sendModelMachinesChange(c, "0")
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneConstraintsNoZoneAvailable(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az9",
	}
	broker := s.setUpZonedEnviron(ctrl, m0)

	// Constraint for availability zone az9 can not be satisfied;
	// this broker only knows of az1, az2, az3.
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az9")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	s.sendModelMachinesChange(c, "0")
	s.waitForWorkerSetup(c)

	// Wait for instance status to be set.
	msg := s.waitForInstanceStatus(c, m0, status.ProvisioningError)
	c.Check(msg, tc.Equals, "suitable availability zone for machine 0 not found")

	c.Assert(m0.password, tc.Not(tc.Equals), "")
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneConstraintsNoDistributionGroup(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az1",
	}
	broker := s.setUpZonedEnviron(ctrl, m0)
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil)

	// For the call to start instance, we expect the same zone constraint to
	// be present, but we also expect that the zone in start instance params
	// matches the constraint, based on being available in this broker.
	azConstraintsAndDerivedZone := newAZConstraintStartInstanceParamsMatcher("az1")
	azConstraintsAndDerivedZone.addMatch("availability zone: az1", func(p environs.StartInstanceParams) bool {
		return p.AvailabilityZone == "az1"
	})

	// Use satisfaction of this call as the synchronisation point.
	broker.EXPECT().StartInstance(gomock.Any(), azConstraints).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil)
	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)

	s.sendModelMachinesChange(c, "0")
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneConstraintsNoDistributionGroupRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az1",
	}
	s.expectProvisioningInfo(m0)
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(
		[]apiprovisioner.MachineStatusResult{{Machine: m0, Status: params.StatusResult{}}}, nil).MinTimes(1)

	broker := s.setUpZonedEnviron(ctrl)
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1")

	// Use satisfaction of this call as the synchronisation point.
	failedErr := errors.Errorf("oh no")
	failedStartInstanceCh := make(chan struct{})
	gomock.InOrder(
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
			// We signal that we can send the next simulated start machine
			// event, and avoid it being picked as a concurrent event thus
			// ignored.
			close(failedStartInstanceCh)
			return nil, failedErr
		}),
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).Return(&environs.StartInstanceResult{
			Instance: &testInstance{id: "instance-1"},
		}, nil),
	)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)

	s.sendMachineErrorRetryChange(c)
	select {
	case <-failedStartInstanceCh:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for StartInstance to be called")
	}
	s.waitForInstanceStatus(c, m0, status.ProvisioningError)
	s.sendMachineErrorRetryChange(c)
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneConstraintsWithDistributionGroup(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az1,az2",
	}

	broker := s.setUpZonedEnviron(ctrl, m0)
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1", "az2")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil)

	// For the call to start instance, we expect the same zone constraints to
	// be present, but we also expect that the zone in start instance params
	// was selected from the constraints, based on a machine from the same
	// distribution group already being in one of the zones.
	azConstraintsAndDerivedZone := newAZConstraintStartInstanceParamsMatcher("az1", "az2")
	azConstraintsAndDerivedZone.addMatch("availability zone: az2", func(p environs.StartInstanceParams) bool {
		return p.AvailabilityZone == "az2"
	})

	// Use satisfaction of this call as the synchronisation point.
	broker.EXPECT().StartInstance(gomock.Any(), azConstraints).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil)

	// Another machine from the same distribution group is already in az1,
	// so we expect the machine to be created in az2.
	task := s.newProvisionerTaskWithBroker(c, broker, map[names.MachineTag][]string{
		names.NewMachineTag("0"): {"az1"},
	}, numProvisionWorkersForTesting)

	s.sendModelMachinesChange(c, "0")
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneConstraintsWithDistributionGroupRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az1,az2",
	}
	s.expectProvisioningInfo(m0)
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(
		[]apiprovisioner.MachineStatusResult{{Machine: m0, Status: params.StatusResult{}}}, nil).MinTimes(1)

	broker := s.setUpZonedEnviron(ctrl)
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1", "az2")

	// Use satisfaction of this call as the synchronisation point.
	failedErr := errors.Errorf("oh no")
	failedStartInstanceCh := make(chan struct{})
	gomock.InOrder(
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
			// We signal that we can send the next simulated start machine
			// event, and avoid it being picked as a concurrent event thus
			// ignored.
			close(failedStartInstanceCh)
			return nil, failedErr
		}),
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).Return(&environs.StartInstanceResult{
			Instance: &testInstance{id: "instance-1"},
		}, nil),
	)

	// Another machine from the same distribution group is already in az1,
	// so we expect the machine to be created in az2.
	task := s.newProvisionerTaskWithBroker(c, broker, map[names.MachineTag][]string{
		names.NewMachineTag("0"): {"az1"},
	}, numProvisionWorkersForTesting)

	s.sendMachineErrorRetryChange(c)
	select {
	case <-failedStartInstanceCh:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for StartInstance to be called")
	}
	s.waitForInstanceStatus(c, m0, status.ProvisioningError)
	s.sendMachineErrorRetryChange(c)
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestZoneRestrictiveConstraintsWithDistributionGroupRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:           c,
		id:          "0",
		constraints: "zones=az2",
	}
	s.expectProvisioningInfo(m0)
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(
		[]apiprovisioner.MachineStatusResult{{Machine: m0, Status: params.StatusResult{}}}, nil).MinTimes(1)

	broker := s.setUpZonedEnviron(ctrl)
	azConstraints := newAZConstraintStartInstanceParamsMatcher("az2")

	// Use satisfaction of this call as the synchronisation point.
	failedErr := errors.Errorf("oh no")
	failedStartInstanceCh := make(chan struct{})
	gomock.InOrder(
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
			// We signal that we can send the next simulated start machine
			// event, and avoid it being picked as a concurrent event thus
			// ignored.
			close(failedStartInstanceCh)
			return nil, failedErr
		}),
		broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes(), // may be called multiple times due to the changes in the provisioner task main logic.
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).Return(&environs.StartInstanceResult{
			Instance: &testInstance{id: "instance-2"},
		}, nil),
	)

	// Another machine from the same distribution group is already in az1,
	// so we expect the machine to be created in az2.
	task := s.newProvisionerTaskWithBroker(c, broker, map[names.MachineTag][]string{
		names.NewMachineTag("0"): {"az2"},
		names.NewMachineTag("1"): {"az3"},
	}, numProvisionWorkersForTesting)

	s.sendMachineErrorRetryChange(c)
	select {
	case <-failedStartInstanceCh:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for StartInstance to be called")
	}
	s.waitForInstanceStatus(c, m0, status.ProvisioningError)
	s.sendMachineErrorRetryChange(c)
	s.waitForProvisioned(c, m0)
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestPopulateAZMachinesErrorWorkerStopped(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	broker := providermocks.NewMockZonedEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).DoAndReturn(func(ctx context.Context) ([]instances.Instance, error) {
		go func() { close(s.setupDone) }()
		return nil, errors.New("boom")
	})

	task := s.newProvisionerTaskWithBroker(c, broker, map[names.MachineTag][]string{
		names.NewMachineTag("0"): {"az1"},
	}, numProvisionWorkersForTesting)
	s.sendModelMachinesChange(c, "0")
	s.waitForWorkerSetup(c)

	err := workertest.CheckKill(c, task)
	c.Assert(err, tc.ErrorMatches, "processing updated machines: getting all instances from broker: boom")
}

func (s *ProvisionerTaskSuite) TestDedupStopRequests(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// m0 is a machine that should be terminated.
	i0 := &testInstance{id: "0"}
	s.instances = []instances.Instance{i0}
	m0 := &testMachine{
		c:        c,
		id:       "0",
		life:     life.Dead,
		instance: i0,
	}
	broker := s.setUpZonedEnviron(ctrl, m0)

	// This is a complex scenario. Here is how everything is set up:
	//
	// We will register an event processed callback as a synchronization
	// point.
	//
	// The first machine change event will trigger a StopInstance call
	// against the broker. While in that call (i.e. the machine is still
	// being stopped from the provisioner's perspective), we will trigger
	// another machine change event for the same machine and wait until it
	// has been processed and the event processed callback invoked.
	//
	// Then, doneCh which instructs the test to perform a CleanKill for
	// the worker and make sure that no errors got reported.
	//
	// This verifies that machines being stopped are ignored when processing
	// machine changes concurrently.

	doneCh := make(chan struct{})
	barrier := make(chan struct{}, 1)
	var barrierCb = func(evt string) {
		if evt == "processed-machines" {
			barrier <- struct{}{}
		}
	}

	// StopInstances should only be called once for m0.
	broker.EXPECT().StopInstances(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, ids ...instance.Id) error {
		c.Assert(len(ids), tc.Equals, 1)
		c.Assert(ids[0], tc.DeepEquals, instance.Id("0"))

		// While one of the pool workers is executing this code, we
		// will wait until the machine change event gets processed
		// and the main loop is ready to process the next event.
		select {
		case <-barrier:
		case <-time.After(coretesting.LongWait):
			c.Errorf("timed out waiting for first processed-machines event")
		}

		// Trigger another change while machine 0 is still being stopped
		// and wait until the event has been processed by the provisioner
		// main loop before returning
		s.sendModelMachinesChange(c, "0")
		select {
		case <-barrier:
		case <-time.After(coretesting.LongWait):
			c.Errorf("timed out waiting for second processed-machines event")
		}
		close(doneCh)

		return nil
	})

	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, barrierCb)

	s.sendModelMachinesChange(c, "0")

	// This ensures that the worker pool within the provisioner gets cleanly
	// shutdown and that any pending requests are processed.
	select {
	case <-doneCh:
	case <-time.After(3 * coretesting.LongWait):
		c.Errorf("timed out waiting for work to complete")
	}
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestDeferStopRequestsForMachinesStillProvisioning(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	s.instances = []instances.Instance{&testInstance{id: "instance-0"}}

	// m0 is a machine that should be started.
	m0 := &testMachine{
		c:           c,
		id:          "0",
		life:        life.Alive,
		constraints: "zones=az1",
	}

	broker := s.setUpZonedEnviron(ctrl, m0)

	// This is a complex scenario to ensure the provisioner works as expected
	// when the equivalent of "juju add-machine; juju remove-machine 0" is
	// executed. Here is how everything is set up:
	//
	// We will register an event processed callback as a synchronization
	// point.
	//
	// Machine 0 is alive but not yes started. Processing the first machine
	// change will trigger a StartInstance call against the broker.  While
	// in that call (i.e. the machine is still being started from the
	// provisioner's perspective), we will set the machine as dead, queue a
	// change event for the same machine and wait until it has been
	// processed and the event processed callback invoked.
	//
	// The change event for the dead machine should not immediately trigger
	// a StopInstance call but rather the provisioner will detect that the
	// machine is still being started and defer the stopping of the machine
	// until the machine gets started (immediately when StartInstance
	// returns).
	//
	// Finally, doneCh which instructs the test to perform a CleanKill for
	// the worker and make sure that no errors got reported.

	doneCh := make(chan struct{})
	barrier := make(chan struct{}, 1)
	var barrierCb = func(evt string) {
		if evt == "processed-machines" {
			barrier <- struct{}{}
		}
	}

	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes()
	gomock.InOrder(
		broker.EXPECT().StartInstance(gomock.Any(), azConstraints).DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
			// While one of the pool workers is executing this code, we
			// will wait until the machine change event gets processed
			// and the main loop is ready to process the next event.
			select {
			case <-barrier:
			case <-time.After(coretesting.LongWait):
				c.Errorf("timed out waiting for first processed-machines event")
			}

			// While the machine is still starting, flag it as dead,
			// trigger another change and wait for it to be processed.
			// We expect that the defer stop flag is going to be set for
			// the machine and a StopInstance call to be issued once we
			// return.
			m0.SetLife(life.Dead)
			s.sendModelMachinesChange(c, "0")
			select {
			case <-barrier:
			case <-time.After(coretesting.LongWait):
				c.Errorf("timed out waiting for second processed-machines event")
			}
			return &environs.StartInstanceResult{
				Instance: &testInstance{id: "instance-0"},
			}, nil
		}),
		broker.EXPECT().StopInstances(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, ids ...instance.Id) error {
			c.Assert(len(ids), tc.Equals, 1)
			c.Assert(ids[0], tc.DeepEquals, instance.Id("instance-0"))

			// Signal the test to shut down the worker.
			close(doneCh)
			return nil
		}),
	)

	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, barrierCb)

	// Send change for machine 0
	s.sendModelMachinesChange(c, "0")

	// This ensures that the worker pool within the provisioner gets cleanly
	// shutdown and that any pending requests are processed.
	select {
	case <-doneCh:
	case <-time.After(3 * coretesting.LongWait):
		c.Errorf("timed out waiting for work to complete")
	}
	c.Assert(m0.password, tc.Not(tc.Equals), "")
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestDedupStartInstance(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	s.instances = []instances.Instance{&testInstance{id: "instance-0"}}

	m0 := &testMachine{
		c:           c,
		id:          "0",
		life:        life.Alive,
		constraints: "zones=az1",
	}

	broker := s.setUpZonedEnviron(ctrl, m0)

	// Synchronization primitives to control the race.
	startedCh := make(chan struct{})
	continueCh := make(chan struct{})
	doneCh := make(chan struct{})

	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).Return([]string{}, nil).AnyTimes()
	broker.EXPECT().StartInstance(gomock.Any(), azConstraints).DoAndReturn(func(ctx context.Context, params environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
		// Signal that StartInstance has begun.
		close(startedCh)
		// Wait until the test triggers continuation.
		<-continueCh
		return &environs.StartInstanceResult{
			Instance: &testInstance{id: "instance-0"},
		}, nil
	}).Times(1) // Should only be called once

	broker.EXPECT().StopInstances(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, ids ...instance.Id) error {
		c.Assert(len(ids), tc.Equals, 1)
		c.Assert(ids[0], tc.DeepEquals, instance.Id("instance-0"))
		close(doneCh)
		return nil
	}).Times(1)

	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, nil)

	// Send 3 initial changes to trigger start.
	// This simulates the watcher triggering multiple times for the same
	// machine.
	for range []int{0, 1, 2} {
		s.sendModelMachinesChange(c, "0")
	}

	// Wait until StartInstance is in progress.
	select {
	case <-startedCh:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for StartInstance to begin")
	}

	// Simulate concurrent removal: mark as dead and send change.
	m0.SetLife(life.Dead)
	s.sendModelMachinesChange(c, "0")

	// Send more rapid triggers after marking as dead.
	for range []int{0, 1, 2} {
		s.sendModelMachinesChange(c, "0")
	}

	// Allow StartInstance to complete, which will trigger deferred stop.
	close(continueCh)

	// Wait for StopInstances to be called.
	select {
	case <-doneCh:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for StopInstances to complete")
	}

	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestStalePendingDoesNotStartRegisteredMachineAgain(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	machine := &testMachine{
		c:           c,
		id:          "0",
		life:        life.Alive,
		constraints: "zones=az1",
		infoSet:     make(chan struct{}, 1),
	}
	broker := s.setUpZonedEnviron(ctrl, machine)
	firstStarted := make(chan environs.StartInstanceParams, 1)
	finishFirst := make(chan struct{})
	processed := make(chan struct{}, 2)
	finder := &idleWaitingDistributionGroupFinder{}

	azConstraints := newAZConstraintStartInstanceParamsMatcher("az1")
	broker.EXPECT().DeriveAvailabilityZones(gomock.Any(), azConstraints).
		Return([]string{}, nil).AnyTimes()
	var startCalls atomic.Int32
	broker.EXPECT().StartInstance(gomock.Any(), azConstraints).
		DoAndReturn(func(ctx context.Context, args environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
			if startCalls.Add(1) > 1 {
				return nil, errors.New("instance already exists")
			}
			firstStarted <- args
			select {
			case <-finishFirst:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &environs.StartInstanceResult{Instance: &testInstance{id: "instance-0"}}, nil
		}).AnyTimes()

	task, err := provisionertask.NewProvisionerTask(provisionertask.TaskConfig{
		ControllerUUID:               internaltesting.ControllerTag.Id(),
		ModelUUID:                    internaltesting.ModelTag.Id(),
		Logger:                       loggertesting.WrapCheckLog(c),
		ControllerAPI:                s.controllerAPI,
		MachinesAPI:                  s.machinesAPI,
		DistributionGroupFinder:      finder,
		ToolsFinder:                  mockToolsFinder{},
		MachineWatcher:               s.modelMachinesWatcher,
		RetryWatcher:                 s.machineErrorRetryWatcher,
		Broker:                       broker,
		ImageStream:                  imagemetadata.ReleasedStream,
		NumProvisionWorkers:          numProvisionWorkersForTesting,
		GetMachineInstanceInfoSetter: machineInstanceInfoSetter,
		EventProcessedCb: func(evt string) {
			if evt == "processed-machines" {
				processed <- struct{}{}
			}
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, task)
	finder.waitIdle = func() {
		provisionertask.WaitForProvisionerPoolIdle(c, task)
	}

	s.sendModelMachinesChange(c, "0")
	<-processed
	first := <-firstStarted
	c.Check(first.InstanceConfig.APIInfo.Password != "", tc.IsTrue)
	c.Check(machine.GetPassword() == first.InstanceConfig.APIInfo.Password, tc.IsTrue)

	// The next machine event reads the instance ID while the first start
	// is in flight. Before that read returns, let the first start register
	// its instance, so the event sees a stale "not provisioned" result.
	// Any later distribution group lookup waits for the first start to
	// finish and clear its starting flag.
	machine.setAfterInstanceIdOnce(func() {
		close(finishFirst)
		<-machine.infoSet
	})
	s.sendModelMachinesChange(c, "0")
	<-processed
	c.Assert(provisionertask.WaitForProvisionerPoolIdle(c, task), tc.IsTrue)

	c.Check(startCalls.Load(), tc.Equals, int32(1))
	instanceID, err := machine.InstanceId(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(instanceID, tc.Equals, instance.Id("instance-0"))
	c.Check(machine.GetPassword() == first.InstanceConfig.APIInfo.Password, tc.IsTrue)
}

// idleWaitingDistributionGroupFinder waits for the provisioner worker pool
// to become idle before answering any lookup after the first.
type idleWaitingDistributionGroupFinder struct {
	mockDistributionGroupFinder
	calls    atomic.Int32
	waitIdle func()
}

func (f *idleWaitingDistributionGroupFinder) DistributionGroupByMachineId(
	ctx context.Context, tags ...names.MachineTag,
) ([]apiprovisioner.DistributionGroupResult, error) {
	if f.calls.Add(1) > 1 {
		f.waitIdle()
	}
	return f.mockDistributionGroupFinder.DistributionGroupByMachineId(ctx, tags...)
}

func (s *ProvisionerTaskSuite) TestResizeWorkerPool(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	barrier := make(chan struct{}, 1)
	var barrierCb = func(evt string) {
		if evt == "resized-worker-pool" {
			close(barrier)
		}
	}

	broker := s.setUpZonedEnviron(ctrl)
	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, barrierCb)

	// Resize the pool
	task.SetNumProvisionWorkers(numProvisionWorkersForTesting + 1)

	<-barrier
	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestUpdatedZonesReflectedInAZMachineSlice(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	step := make(chan struct{})

	s.instances = []instances.Instance{&testInstance{id: "0"}}
	m0 := &testMachine{c: c, id: "0", life: life.Alive, infoSet: step}
	s.expectMachines(m0)
	s.expectProvisioningInfo(m0)

	broker := providermocks.NewMockZonedEnviron(ctrl)
	exp := broker.EXPECT()

	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	exp.InstanceAvailabilityZoneNames(gomock.Any(), []instance.Id{s.instances[0].Id()}).
		DoAndReturn(func(context.Context, []instance.Id) (map[instance.Id]string, error) {
			close(s.setupDone)
			return map[instance.Id]string{}, nil
		})

	az1 := providermocks.NewMockAvailabilityZone(ctrl)
	az1.EXPECT().Name().Return("az1").MinTimes(1)
	az1.EXPECT().Available().Return(true).MinTimes(1)

	az2 := providermocks.NewMockAvailabilityZone(ctrl)
	az2.EXPECT().Name().Return("az2").MinTimes(1)
	az2.EXPECT().Available().Return(true).MinTimes(1)

	az3 := providermocks.NewMockAvailabilityZone(ctrl)
	az3.EXPECT().Name().Return("az3").MinTimes(1)
	az3.EXPECT().Available().Return(true).MinTimes(1)

	// Return 1 availability zone on the first call, then 3, then 1 again.
	// See steps below punctuated by sending machine changes.
	gomock.InOrder(
		exp.AvailabilityZones(gomock.Any()).Return(network.AvailabilityZones{az1}, nil),
		exp.AvailabilityZones(gomock.Any()).Return(network.AvailabilityZones{az1, az2, az3}, nil),
		exp.AvailabilityZones(gomock.Any()).Return(network.AvailabilityZones{az1}, nil),
	)

	// We really don't care about these calls.
	// StartInstance is just a synchronisation point.
	exp.DeriveAvailabilityZones(gomock.Any(), gomock.Any()).Return([]string{}, nil).AnyTimes()
	exp.StartInstance(gomock.Any(), gomock.Any()).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil).MinTimes(3)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)

	syncStep := func() {
		select {
		case <-step:
		case <-c.Context().Done():
			c.Fatalf("timed out reading from step channel")
		}
	}

	s.sendModelMachinesChange(c, "0")

	// After the first change, there is only one AZ in the tracker.
	syncStep()
	azm := provisionertask.GetCopyAvailabilityZoneMachines(task)
	c.Assert(azm, tc.HasLen, 1)
	c.Assert(azm[0].ZoneName, tc.Equals, "az1")

	m0.SetUnprovisioned()
	s.sendModelMachinesChange(c, "0")

	// After the second change, we see all 3 AZs.
	syncStep()
	azm = provisionertask.GetCopyAvailabilityZoneMachines(task)
	c.Assert(azm, tc.HasLen, 3)
	c.Assert([]string{azm[0].ZoneName, azm[1].ZoneName, azm[2].ZoneName}, tc.SameContents, []string{"az1", "az2", "az3"})

	m0.SetUnprovisioned()
	s.sendModelMachinesChange(c, "0")

	// At this point, we will have had a deployment to one of the zones added
	// in the prior step. This means one will be removed from tracking,
	// but the one we deployed to will not be deleted.
	syncStep()
	azm = provisionertask.GetCopyAvailabilityZoneMachines(task)
	c.Assert(azm, tc.HasLen, 2)

	workertest.CleanKill(c, task)
}

func (s *ProvisionerTaskSuite) TestHarvestDestroyedReapsOnlyDestroyed(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	inst0 := &testInstance{id: "0"}
	m0 := &testMachine{c: c, id: "0", life: life.Alive, instance: inst0}
	instUnknown := &testInstance{id: "unknown"}
	s.instances = []instances.Instance{inst0, instUnknown}

	s.expectMachines(m0)

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	// Only stop the dead instance.
	exp.StopInstances(gomock.Any(), []instance.Id{"0"}).Return(nil).AnyTimes()

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	// This results in no action.
	s.sendModelMachinesChange(c, "0")

	m0.SetLife(life.Dead)
	s.sendModelMachinesChange(c, "0")
	s.waitForRemovalMark(c, m0)
}

func (s *ProvisionerTaskSuite) TestProvisionerStopRetryingIfDying(c *tc.C) {
	defer s.setUpMocks(c).Finish()

	m0 := &testMachine{c: c, id: "0"}
	s.machinesAPI.EXPECT().MachinesWithTransientErrors(gomock.Any()).Return(
		[]apiprovisioner.MachineStatusResult{{Machine: m0, Status: params.StatusResult{}}}, nil)
	s.expectProvisioningInfo(m0)

	s.instanceBroker.SetErrors(
		errors.New("errors 1"),
		errors.New("errors 2"),
	)

	task := s.newProvisionerTaskWithRetry(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		provisionertask.RetryStrategy{
			RetryDelay: 10 * time.Second,
			RetryCount: 1,
		},
		numProvisionWorkersForTesting,
	)

	s.sendMachineErrorRetryChange(c)

	s.waitForTask(c, []string{"StartInstance"})

	workertest.CleanKill(c, task)
	close(s.instanceBroker.callsChan)
	c.Assert(m0.password, tc.Not(tc.Equals), "")
	s.instanceBroker.CheckCallNames(c, "StartInstance")

	statusInfo, _, err := m0.Status(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statusInfo, tc.Equals, status.Pending)
	statusInfo, _, err = m0.InstanceStatus(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	if statusInfo != status.Pending && statusInfo != status.Provisioning {
		c.Errorf("statusInfo.Status was %q not one of %q or %q",
			statusInfo, status.Pending, status.Provisioning)
	}
}

func (s *ProvisionerTaskSuite) TestMachineErrorsRetainInstances(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// create a machine
	inst0 := &testInstance{id: "0"}
	// create an instance out of band
	instUnknown := &testInstance{id: "unknown"}

	s.instances = []instances.Instance{inst0, instUnknown}
	s.machinesAPI.EXPECT().Machines(gomock.Any(), names.NewMachineTag("0")).Return([]apiprovisioner.MachineResult{{
		Err: &params.Error{Code: "some error"},
	}}, nil).MinTimes(1)

	// start the provisioner and ensure it doesn't kill any
	// instances if there are errors getting machines.
	task := s.newProvisionerTask(c,
		&mockDistributionGroupFinder{},
		mockToolsFinder{},
		numProvisionWorkersForTesting,
	)
	s.sendModelMachinesChange(c, "0")
	c.Assert(worker.Stop(task), tc.ErrorMatches, ".*getting machine.*")
}

func (s *ProvisionerTaskSuite) TestProvisioningMachinesWithRequestedRootDisk(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{c: c, id: "0", life: life.Alive}
	s.expectMachines(m0)

	s.machinesAPI.EXPECT().ProvisioningInfo(gomock.Any(), []names.MachineTag{names.NewMachineTag("0")}).Return(
		params.ProvisioningInfoResults{Results: []params.ProvisioningInfoResult{{
			Result: &params.ProvisioningInfo{
				ControllerConfig: internaltesting.FakeControllerConfig(),
				Base:             params.Base{Name: "ubuntu", Channel: "22.04"},
				RootDisk: &params.VolumeParams{
					Provider:   "static",
					Attributes: map[string]any{"persistent": true},
				},
			},
		}}}, nil)

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()

	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	startArg := machineStartInstanceArg("0")
	startArg.RootDisk = &storage.VolumeParams{
		Provider:   "static",
		Attributes: map[string]any{"persistent": true},
	}
	exp.StartInstance(gomock.Any(), newDefaultStartInstanceParamsMatcher(c, startArg)).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForProvisioned(c, m0)
}

func (s *ProvisionerTaskSuite) TestProvisioningMachinesWithRequestedVolumes(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{c: c, id: "0", life: life.Alive}
	s.expectMachines(m0)

	s.machinesAPI.EXPECT().ProvisioningInfo(gomock.Any(), []names.MachineTag{names.NewMachineTag("0")}).Return(
		params.ProvisioningInfoResults{Results: []params.ProvisioningInfoResult{{
			Result: &params.ProvisioningInfo{
				ControllerConfig: internaltesting.FakeControllerConfig(),
				Base:             params.Base{Name: "ubuntu", Channel: "22.04"},
				Volumes: []params.VolumeParams{{
					VolumeTag: "volume-0",
					SizeMiB:   1024,
					Provider:  "static",
					Attachment: &params.VolumeAttachmentParams{
						MachineTag: "machine-0",
						ReadOnly:   true,
					},
				}, {
					VolumeTag:  "volume-1",
					SizeMiB:    2048,
					Provider:   "persistent-pool",
					Attributes: map[string]any{"persistent": true},
					Attachment: &params.VolumeAttachmentParams{
						MachineTag: "machine-0",
					},
				}},
				VolumeAttachments: []params.VolumeAttachmentParams{{
					VolumeTag:  "volume-1",
					MachineTag: "machine-0",
					Provider:   "static",
					ReadOnly:   true,
					ProviderId: "666",
				}},
			},
		}}}, nil)

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()

	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	mTag := names.NewMachineTag("0")
	startArg := machineStartInstanceArg("0")
	startArg.Volumes = []storage.VolumeParams{{
		Tag:      names.NewVolumeTag("0"),
		Size:     1024,
		Provider: "static",
		Attachment: &storage.VolumeAttachmentParams{
			AttachmentParams: storage.AttachmentParams{
				Machine:  mTag,
				ReadOnly: true,
			},
			Volume: names.NewVolumeTag("0"),
		},
	}, {
		Tag:        names.NewVolumeTag("1"),
		Size:       2048,
		Provider:   "persistent-pool",
		Attributes: map[string]any{"persistent": true},
		Attachment: &storage.VolumeAttachmentParams{
			AttachmentParams: storage.AttachmentParams{
				Machine: mTag,
			},
			Volume: names.NewVolumeTag("1"),
		},
	}}
	startArg.VolumeAttachments = []storage.VolumeAttachmentParams{{
		AttachmentParams: storage.AttachmentParams{
			Machine:  mTag,
			Provider: "static",
			ReadOnly: true,
		},
		VolumeId: "666",
		Volume:   names.NewVolumeTag("1"),
	}}
	exp.StartInstance(gomock.Any(), newDefaultStartInstanceParamsMatcher(c, startArg)).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-0"},
	}, nil)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForProvisioned(c, m0)
}

func (s *ProvisionerTaskSuite) TestProvisioningDoesNotProvisionTheSameMachineAfterRestart(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// Start with an already provisioned machine.
	inst0 := &testInstance{id: "0"}
	s.instances = []instances.Instance{inst0}
	m0 := &testMachine{c: c, id: "0", life: life.Alive, instance: inst0}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	done := make(chan bool)
	s.machinesAPI.EXPECT().Machines(gomock.Any(), names.NewMachineTag("0")).
		DoAndReturn(func(context.Context, ...names.MachineTag) ([]apiprovisioner.MachineResult, error) {
			go func() { done <- true }()
			return []apiprovisioner.MachineResult{{
				Machine: m0,
			}}, nil
		})

	// Ensure event is ready as provisioner starts up.
	go func() {
		s.sendModelMachinesChange(c, "0")
	}()

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	select {
	case <-done:
	case <-c.Context().Done():
		c.Fatalf("timeout waiting for provisioner")
	}
}

func (s *ProvisionerTaskSuite) TestDyingMachines(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// Start with an already dying provisioned machine.
	inst0 := &testInstance{id: "0"}
	m0 := &testMachine{c: c, id: "0", life: life.Dying, instance: inst0}

	// And a dying unprovisioned one.
	m1 := &testMachine{c: c, id: "1", life: life.Dying}

	s.instances = []instances.Instance{inst0}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	s.expectMachines(m0, m1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0", "1")

	// It reaps the unprovisioned one.
	s.waitForRemovalMark(c, m1)

	// verify the other one's still fine
	c.Assert(m0.markForRemoval, tc.IsFalse)
}

// TestStuckDyingMachineDoesNotBlockOthers ensures that a dying, unprovisioned
// machine which cannot be marked dead, because it still hosts units, does not
// stop the other machines from being provisioned. See #22192.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineDoesNotBlockOthers(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	m1 := &testMachine{c: c, id: "1", life: life.Alive}
	s.expectMachines(m0, m1)
	s.expectProvisioningInfo(m1)

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	exp.StartInstance(gomock.Any(), gomock.Any()).Return(&environs.StartInstanceResult{
		Instance: &testInstance{id: "instance-1"},
	}, nil)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	// The stuck machine comes first, as it did when it stopped the batch.
	s.sendModelMachinesChange(c, "0", "1")
	s.waitForProvisioned(c, m1)

	workertest.CheckAlive(c, task)
	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)
}

// TestStuckDyingMachineIsMarkedDeadOnRetry ensures that a dying machine that
// could not be marked dead is tried again, and is marked dead once what was
// blocking it has gone.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineIsMarkedDeadOnRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	s.expectMachines(m0)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, 1)
	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)

	// What was blocking the machine has gone.
	m0.SetEnsureDeadErr(nil)
	s.sendMachineErrorRetryChange(c)

	s.waitForRemovalMark(c, m0)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 2)
}

// TestStuckDyingMachineIsRefreshedBeforeRetry ensures that a stuck machine is
// loaded again before it is tried again, so that a machine which has become
// dead in the meantime is removed instead of being tried again as dying.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineIsRefreshedBeforeRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	stale := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	fresh := &testMachine{c: c, id: "0", life: life.Dead}
	tag := names.NewMachineTag("0")
	gomock.InOrder(
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag).Return(
			[]apiprovisioner.MachineResult{{Machine: stale}}, nil),
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag).Return(
			[]apiprovisioner.MachineResult{{Machine: fresh}}, nil),
	)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, stale, 1)

	s.sendMachineErrorRetryChange(c)

	s.waitForRemovalMark(c, fresh)
	c.Check(stale.EnsureDeadCalls(), tc.Equals, 1)
	c.Check(stale.GetMarkForRemoval(), tc.IsFalse)
}

// TestStuckDyingMachineIsForgottenOnceGone ensures that a stuck machine that
// no longer exists is not tried again.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineIsForgottenOnceGone(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	tag := names.NewMachineTag("0")
	// Each of these is expected exactly once, so a third attempt to load the
	// machine fails the test.
	gomock.InOrder(
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag).Return(
			[]apiprovisioner.MachineResult{{Machine: m0}}, nil),
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag).Return(
			[]apiprovisioner.MachineResult{{Err: &params.Error{Code: params.CodeNotFound}}}, nil),
	)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, 1)

	// The first retry finds the machine gone. The second has nothing to do,
	// and the third only makes sure that the second has finished.
	s.sendMachineErrorRetryChange(c)
	s.sendMachineErrorRetryChange(c)
	s.sendMachineErrorRetryChange(c)

	c.Check(m0.EnsureDeadCalls(), tc.Equals, 1)
	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)
}

func (s *ProvisionerTaskSuite) TestStuckDyingMachinesReconciledOnRetry(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	var machines []*testMachine
	for _, id := range []string{"0", "1", "2", "3"} {
		machines = append(machines, &testMachine{
			c:             c,
			id:            id,
			life:          life.Dying,
			ensureDeadErr: errors.New("machine has units"),
		})
	}
	dead := &testMachine{c: c, id: "2", life: life.Dead}
	tags := transform.Slice(machines, func(m *testMachine) names.MachineTag {
		return names.NewMachineTag(m.id)
	})
	initial := transform.Slice(machines, func(m *testMachine) apiprovisioner.MachineResult {
		return apiprovisioner.MachineResult{Machine: m}
	})
	gomock.InOrder(
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tags).Return(initial, nil),
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tags).Return(
			[]apiprovisioner.MachineResult{
				{Err: &params.Error{Code: params.CodeNotFound}},
				{Err: &params.Error{Code: params.CodeUnauthorized}},
				{Machine: dead},
				{Machine: machines[3]},
			}, nil),
		// Only the machine that is still stuck should be loaded next time.
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tags[3]).Return(
			[]apiprovisioner.MachineResult{{Machine: machines[3]}}, nil),
	)
	s.expectNoTransientErrors()

	task, processed := s.newProvisionerTaskWithProcessedEvents(c, ctrl)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0", "1", "2", "3")
	s.waitForProcessedEvent(c, processed)

	// No watcher event accompanies the removal or life change. The retry
	// must discover them and discard their entries while preserving machine 3.
	s.sendMachineErrorRetryChange(c)
	s.waitForProcessedEvent(c, processed)
	s.waitForRemovalMark(c, dead)
	s.sendMachineErrorRetryChange(c)
	s.waitForProcessedEvent(c, processed)

	workertest.CleanKill(c, task)
	for _, m := range machines[:3] {
		c.Check(m.EnsureDeadCalls(), tc.Equals, 1)
	}
	c.Check(machines[3].EnsureDeadCalls(), tc.Equals, 3)
	c.Check(provisionertask.StuckMachines(task), tc.DeepEquals, map[string]int{"3": 3})
}

func (s *ProvisionerTaskSuite) TestStuckDyingMachinesPreservedAcrossMachineChanges(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{c: c, id: "0", life: life.Dying, ensureDeadErr: errors.New("machine has units")}
	m1 := &testMachine{c: c, id: "1", life: life.Dying, ensureDeadErr: errors.New("machine has units")}
	tag0, tag1 := names.NewMachineTag("0"), names.NewMachineTag("1")
	gomock.InOrder(
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag0, tag1).Return(
			[]apiprovisioner.MachineResult{{Machine: m0}, {Machine: m1}}, nil).Times(2),
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag0).Return(
			[]apiprovisioner.MachineResult{{Err: &params.Error{Code: params.CodeNotFound}}}, nil),
		s.machinesAPI.EXPECT().Machines(gomock.Any(), tag1).Return(
			[]apiprovisioner.MachineResult{{Machine: m1}}, nil).Times(3),
	)
	s.expectNoTransientErrors()

	task, processed := s.newProvisionerTaskWithProcessedEvents(c, ctrl)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0", "1")
	s.waitForProcessedEvent(c, processed)
	s.sendMachineErrorRetryChange(c)
	s.waitForProcessedEvent(c, processed)

	// This delta clears machine 0, but must neither discard machine 1 nor
	// reset its existing retry count.
	s.sendModelMachinesChange(c, "0")
	s.waitForProcessedEvent(c, processed)
	for range provisionertask.StuckMachineMaxAttempts - 2 {
		s.sendMachineErrorRetryChange(c)
		s.waitForProcessedEvent(c, processed)
	}
	// The retry map should now be empty, with no more machine lookups.
	s.sendMachineErrorRetryChange(c)
	s.waitForProcessedEvent(c, processed)

	workertest.CleanKill(c, task)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 2)
	c.Check(m1.EnsureDeadCalls(), tc.Equals, provisionertask.StuckMachineMaxAttempts)
	c.Check(provisionertask.StuckMachines(task), tc.HasLen, 0)
}

func (s *ProvisionerTaskSuite) TestStuckDyingMachineDuplicateIDsConsumeOneAttempt(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{c: c, id: "0", life: life.Dying, ensureDeadErr: errors.New("machine has units")}
	m1 := &testMachine{c: c, id: "1", life: life.Alive, instance: &testInstance{id: "1"}}
	s.expectMachines(m0, m1)
	s.expectMachines(m0)
	s.expectNoTransientErrors()

	task, processed := s.newProvisionerTaskWithProcessedEvents(c, ctrl)
	defer workertest.CleanKill(c, task)

	// Duplicates are non-adjacent and outnumber the retry limit.
	s.sendModelMachinesChange(c, "0", "1", "0", "0", "0", "0", "0")
	s.waitForProcessedEvent(c, processed)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 1)

	s.sendMachineErrorRetryChange(c)
	s.waitForProcessedEvent(c, processed)
	workertest.CleanKill(c, task)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 2)
	c.Check(provisionertask.StuckMachines(task), tc.DeepEquals, map[string]int{"0": 2})
}

func (s *ProvisionerTaskSuite) TestStuckDyingMachineNotRetainedWithoutRetryWatcher(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// Container provisioners do not supply a retry watcher.
	s.machineErrorRetryWatcher = nil
	m0 := &testMachine{c: c, id: "0", life: life.Dying, ensureDeadErr: errors.New("machine has units")}
	s.expectMachines(m0)

	task, processed := s.newProvisionerTaskWithProcessedEvents(c, ctrl)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForProcessedEvent(c, processed)
	// Further events still attempt the machine, despite it not being tracked.
	s.sendModelMachinesChange(c, "0")
	s.waitForProcessedEvent(c, processed)

	workertest.CleanKill(c, task)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 2)
	c.Check(provisionertask.StuckMachines(task), tc.HasLen, 0)
}

// TestStuckDyingMachineIsDroppedAtMaxAttempts ensures that a stuck machine is
// tried again until it has used all its attempts, and is then dropped.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineIsDroppedAtMaxAttempts(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	s.expectMachines(m0)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	// The change of the machine is the first attempt.
	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, 1)

	// Each retry signal is another attempt, until all the attempts are used.
	for range provisionertask.StuckMachineMaxAttempts - 1 {
		s.sendMachineErrorRetryChange(c)
	}
	// These have nothing left to do, and the first also makes sure that the
	// last attempt has finished.
	s.sendMachineErrorRetryChange(c)
	s.sendMachineErrorRetryChange(c)

	c.Check(m0.EnsureDeadCalls(), tc.Equals, provisionertask.StuckMachineMaxAttempts)
}

// TestStuckDyingMachineIsNotTriedAgainByOtherMachineChanges ensures that a
// change to another machine does not try a stuck machine again, as they can
// come at any time and in any number. Only the retry signal does.
func (s *ProvisionerTaskSuite) TestStuckDyingMachineIsNotTriedAgainByOtherMachineChanges(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	m1 := &testMachine{
		c:        c,
		id:       "1",
		life:     life.Alive,
		instance: &testInstance{id: "1"},
	}
	s.expectMachines(m0)
	s.expectMachines(m1)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, 1)

	// More changes to the other machine than there are attempts. The last one
	// makes sure that the one before it has finished.
	for range provisionertask.StuckMachineMaxAttempts + 1 {
		s.sendModelMachinesChange(c, "1")
	}
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 1)

	// The retry signal still tries it again.
	s.sendMachineErrorRetryChange(c)
	s.waitForEnsureDeadCalls(c, m0, 2)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 2)
}

// TestDroppedStuckDyingMachineIsTriedAgainWhenReported ensures that a machine
// which has been dropped is given fresh attempts when its ID is reported again,
// as it is when the provisioner is restarted.
func (s *ProvisionerTaskSuite) TestDroppedStuckDyingMachineIsTriedAgainWhenReported(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		ensureDeadErr: errors.New("machine has units"),
	}
	s.expectMachines(m0)
	s.expectNoTransientErrors()

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	// Use all the attempts, so that the machine is dropped. The last two
	// signals have nothing left to do, and the first also makes sure that the
	// last attempt has finished.
	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, 1)
	for range provisionertask.StuckMachineMaxAttempts + 1 {
		s.sendMachineErrorRetryChange(c)
	}
	c.Assert(m0.EnsureDeadCalls(), tc.Equals, provisionertask.StuckMachineMaxAttempts)

	// Reporting it again is a new first attempt, and it is retried again.
	s.sendModelMachinesChange(c, "0")
	s.waitForEnsureDeadCalls(c, m0, provisionertask.StuckMachineMaxAttempts+1)
	s.sendMachineErrorRetryChange(c)
	s.waitForEnsureDeadCalls(c, m0, provisionertask.StuckMachineMaxAttempts+2)

	c.Check(m0.EnsureDeadCalls(), tc.Equals, provisionertask.StuckMachineMaxAttempts+2)
}

// TestUnexpectedClassificationErrorStopsTask ensures that an error classifying
// a machine that is not dying still stops the task, so that it is tried again
// when the task is restarted.
func (s *ProvisionerTaskSuite) TestUnexpectedClassificationErrorStopsTask(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Alive,
		instanceIdErr: errors.New("boom"),
	}
	s.expectMachines(m0)

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.DirtyKill(c, task)

	s.sendModelMachinesChange(c, "0")

	err := workertest.CheckKilled(c, task)
	c.Assert(err, tc.ErrorMatches, `.*loading machine id:0, details:0: boom`)
}

// TestUnexpectedDyingMachineErrorStopsTask ensures that an error loading the
// instance of a dying machine is not treated as the machine being stuck, and
// still stops the task, as it does for any other machine.
func (s *ProvisionerTaskSuite) TestUnexpectedDyingMachineErrorStopsTask(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:             c,
		id:            "0",
		life:          life.Dying,
		instanceIdErr: errors.New("boom"),
	}
	s.expectMachines(m0)

	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.DirtyKill(c, task)

	s.sendModelMachinesChange(c, "0")

	err := workertest.CheckKilled(c, task)
	c.Assert(err, tc.ErrorMatches, `.*loading dying machine id:0, details:0: boom`)
	c.Check(m0.EnsureDeadCalls(), tc.Equals, 0)
}

// TestDeadNotProvisionedMachineIsRemoved ensures that a dead machine that failed
// provisioning is reaped.
func (s *ProvisionerTaskSuite) TestDeadNotProvisionedMachineIsRemoved(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// Create a dead machine without an instance.
	m0 := &testMachine{c: c, id: "0", life: life.Dead}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(nil, nil).MinTimes(1)
	s.expectMachines(m0)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")

	// The machine is marked for removal.
	s.waitForRemovalMark(c, m0)
}

// TestMachineAndDeadNotProvisionedMachineAreRemoved ensures that a dead machine that failed
// provisioning and a normal machine that was provisioned are both reaped.
func (s *ProvisionerTaskSuite) TestMachineAndDeadNotProvisionedMachineAreRemoved(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	// Create a dead machine without an instance.
	m0 := &testMachine{c: c, id: "0", life: life.Dead}
	inst1 := &testInstance{id: "1"}
	m1 := &testMachine{c: c, id: "1", life: life.Dead, instance: inst1}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return([]instances.Instance{inst1}, nil).MinTimes(1)
	exp.StopInstances(gomock.Any(), []instance.Id{"1"}).Return(nil)
	s.expectMachines(m0, m1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0", "1")

	// The machine is marked for removal.
	s.waitForRemovalMark(c, m0)
	s.waitForRemovalMark(c, m1)
}

// TestStopInstanceFailureDoesNotBlockOtherMachines ensures that a dead machine
// whose instance cannot be stopped does not prevent the removal of another
// dead machine whose instance was stopped.
func (s *ProvisionerTaskSuite) TestStopInstanceFailureDoesNotBlockOtherMachines(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	inst0 := &testInstance{id: "0"}
	m0 := &testMachine{c: c, id: "0", life: life.Dead, instance: inst0}
	inst1 := &testInstance{id: "1"}
	m1 := &testMachine{c: c, id: "1", life: life.Dead, instance: inst1}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return([]instances.Instance{inst0, inst1}, nil).MinTimes(1)
	exp.StopInstances(gomock.Any(), []instance.Id{"0", "1"}).Return(
		&environs.StopInstancesError{Failed: []instance.Id{"0"}})
	s.expectMachines(m0, m1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.DirtyKill(c, task)

	s.sendModelMachinesChange(c, "0", "1")

	// The failure is still reported, so that the stop is retried.
	err := workertest.CheckKilled(c, task)
	c.Assert(err, tc.ErrorMatches, `.*stopping instances: failed to stop instances: 0`)

	c.Check(m1.GetMarkForRemoval(), tc.IsTrue)
	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)
}

// TestUntypedStopInstancesFailureBlocksAllMachines ensures that when the broker
// does not say which instances failed to stop, no machine is removed.
func (s *ProvisionerTaskSuite) TestUntypedStopInstancesFailureBlocksAllMachines(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	inst0 := &testInstance{id: "0"}
	m0 := &testMachine{c: c, id: "0", life: life.Dead, instance: inst0}
	inst1 := &testInstance{id: "1"}
	m1 := &testMachine{c: c, id: "1", life: life.Dead, instance: inst1}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return([]instances.Instance{inst0, inst1}, nil).MinTimes(1)
	exp.StopInstances(gomock.Any(), []instance.Id{"0", "1"}).Return(errors.New("boom"))
	s.expectMachines(m0, m1)

	task := s.newProvisionerTaskWithBroker(c, broker, nil, numProvisionWorkersForTesting)
	defer workertest.DirtyKill(c, task)

	s.sendModelMachinesChange(c, "0", "1")

	err := workertest.CheckKilled(c, task)
	c.Assert(err, tc.ErrorMatches, `.*stopping instances: boom`)

	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)
	c.Check(m1.GetMarkForRemoval(), tc.IsFalse)
}

// TestDeadMachineWithNotFoundInstanceIDIsIgnored ensures that a dead machine
// with an instance ID lookup that returns NotFound is ignored.
func (s *ProvisionerTaskSuite) TestDeadMachineWithNotFoundInstanceIDIsIgnored(c *tc.C) {
	ctrl := s.setUpMocks(c)
	defer ctrl.Finish()

	m0 := &testMachine{
		c:    c,
		id:   "0",
		life: life.Dead,
		instanceIdErr: &params.Error{
			Code: params.CodeNotFound,
		},
	}

	broker := environmocks.NewMockEnviron(ctrl)
	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(nil, nil).MinTimes(1)

	s.machinesAPI.EXPECT().Machines(
		gomock.Any(),
		names.NewMachineTag("0"),
	).Return([]apiprovisioner.MachineResult{{
		Machine: m0,
	}}, nil).MinTimes(1)

	var queuedStopInstances atomic.Int32
	callbackCh := make(chan struct{})
	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, func(evt string) {
		switch evt {
		case "processed-machines":
			close(callbackCh)
		case "queued-stop-instances":
			queuedStopInstances.Add(1)
		}
	})
	defer workertest.CleanKill(c, task)

	s.sendModelMachinesChange(c, "0")

	select {
	case <-callbackCh:
	case <-c.Context().Done():
		c.Fatalf("timed out waiting for processed-machines event")
	}

	c.Check(queuedStopInstances.Load(), tc.Equals, int32(0))
	c.Check(m0.GetMarkForRemoval(), tc.IsFalse)
}

// setUpZonedEnviron creates a mock broker with instances based on those set
// on the test suite, and 3 availability zones.
func (s *ProvisionerTaskSuite) setUpZonedEnviron(ctrl *gomock.Controller, machines ...*testMachine) *providermocks.MockZonedEnviron {
	broker := providermocks.NewMockZonedEnviron(ctrl)
	if len(machines) == 0 {
		return broker
	}

	s.expectMachines(machines...)
	s.expectProvisioningInfo(machines...)

	instanceIds := make([]instance.Id, len(s.instances))
	for i, inst := range s.instances {
		instanceIds[i] = inst.Id()
	}

	// Environ has 3 availability zones: az1, az2, az3.
	zones := make(network.AvailabilityZones, 3)
	for i := range 3 {
		az := providermocks.NewMockAvailabilityZone(ctrl)
		az.EXPECT().Name().Return(fmt.Sprintf("az%d", i+1)).MinTimes(1)
		az.EXPECT().Available().Return(true).MinTimes(1)
		zones[i] = az
	}

	exp := broker.EXPECT()
	exp.AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	exp.InstanceAvailabilityZoneNames(gomock.Any(), instanceIds).
		DoAndReturn(func(context.Context, []instance.Id) (map[instance.Id]string, error) {
			close(s.setupDone)
			return map[instance.Id]string{}, nil
		})
	exp.AvailabilityZones(gomock.Any()).Return(zones, nil).MinTimes(1)
	return broker
}

func (s *ProvisionerTaskSuite) waitForWorkerSetup(c *tc.C) {
	select {
	case <-s.setupDone:
	case <-c.Context().Done():
		c.Fatalf("worker not set up")
	}
}

func (s *ProvisionerTaskSuite) waitForTask(c *tc.C, expectedCalls []string) {
	var calls []string
	for {
		select {
		case call := <-s.instanceBroker.callsChan:
			calls = append(calls, call)
		case <-c.Context().Done():
			c.Fatalf("stopping worker chan didn't stop")
		}
		if reflect.DeepEqual(expectedCalls, calls) {
			// we are done
			break
		}
	}
}

func (s *ProvisionerTaskSuite) sendModelMachinesChange(c *tc.C, ids ...string) {
	select {
	case s.modelMachinesChanges <- ids:
	case <-c.Context().Done():
		c.Fatal("timed out sending model machines change")
	}
}

func (s *ProvisionerTaskSuite) sendMachineErrorRetryChange(c *tc.C) {
	select {
	case s.machineErrorRetryChanges <- struct{}{}:
	case <-c.Context().Done():
		c.Fatal("timed out sending machine error retry change")
	}
}

func (s *ProvisionerTaskSuite) newProvisionerTask(
	c *tc.C,
	distributionGroupFinder provisionertask.DistributionGroupFinder,
	toolsFinder provisionertask.ToolsFinder,
	numProvisionWorkers int,
) provisionertask.ProvisionerTask {
	return s.newProvisionerTaskWithRetry(c,
		distributionGroupFinder,
		toolsFinder,
		provisionertask.RetryStrategy{
			RetryDelay: 0 * time.Second,
			RetryCount: 0,
		},
		numProvisionWorkers,
	)
}

func (s *ProvisionerTaskSuite) newProvisionerTaskWithRetry(
	c *tc.C,
	distributionGroupFinder provisionertask.DistributionGroupFinder,
	toolsFinder provisionertask.ToolsFinder,
	retryStrategy provisionertask.RetryStrategy,
	numProvisionWorkers int,
) provisionertask.ProvisionerTask {
	w, err := provisionertask.NewProvisionerTask(provisionertask.TaskConfig{
		ControllerUUID:               internaltesting.ControllerTag.Id(),
		ModelUUID:                    internaltesting.ModelTag.Id(),
		Logger:                       loggertesting.WrapCheckLog(c),
		ControllerAPI:                s.controllerAPI,
		MachinesAPI:                  s.machinesAPI,
		DistributionGroupFinder:      distributionGroupFinder,
		ToolsFinder:                  toolsFinder,
		MachineWatcher:               s.modelMachinesWatcher,
		RetryWatcher:                 s.machineErrorRetryWatcher,
		Broker:                       s.instanceBroker,
		ImageStream:                  imagemetadata.ReleasedStream,
		RetryStartInstanceStrategy:   retryStrategy,
		NumProvisionWorkers:          numProvisionWorkers,
		GetMachineInstanceInfoSetter: machineInstanceInfoSetter,
	})
	c.Assert(err, tc.ErrorIsNil)
	return w
}

func (s *ProvisionerTaskSuite) newProvisionerTaskWithProcessedEvents(
	c *tc.C, ctrl *gomock.Controller,
) (provisionertask.ProvisionerTask, <-chan struct{}) {
	broker := environmocks.NewMockEnviron(ctrl)
	broker.EXPECT().AllRunningInstances(gomock.Any()).Return(s.instances, nil).MinTimes(1)
	processed := make(chan struct{}, 1)
	task := s.newProvisionerTaskWithBrokerAndEventCb(c, broker, nil, numProvisionWorkersForTesting, func(event string) {
		switch event {
		case "processed-machines", "retried-machines-with-errors":
			select {
			case processed <- struct{}{}:
			case <-c.Context().Done():
			}
		}
	})
	return task, processed
}

func (s *ProvisionerTaskSuite) waitForProcessedEvent(c *tc.C, processed <-chan struct{}) {
	select {
	case <-processed:
	case <-c.Context().Done():
		c.Fatal("timed out waiting for provisioner task event")
	}
}

func (s *ProvisionerTaskSuite) newProvisionerTaskWithBroker(
	c *tc.C,
	broker environs.InstanceBroker,
	distributionGroups map[names.MachineTag][]string,
	numProvisionWorkers int,
) provisionertask.ProvisionerTask {
	return s.newProvisionerTaskWithBrokerAndEventCb(c, broker, distributionGroups, numProvisionWorkers, nil)
}

func (s *ProvisionerTaskSuite) newProvisionerTaskWithBrokerAndEventCb(
	c *tc.C,
	broker environs.InstanceBroker,
	distributionGroups map[names.MachineTag][]string,
	numProvisionWorkers int,
	evtCb func(string),
) provisionertask.ProvisionerTask {
	task, err := provisionertask.NewProvisionerTask(provisionertask.TaskConfig{
		ControllerUUID:          internaltesting.ControllerTag.Id(),
		ModelUUID:               internaltesting.ModelTag.Id(),
		Logger:                  loggertesting.WrapCheckLog(c),
		ControllerAPI:           s.controllerAPI,
		MachinesAPI:             s.machinesAPI,
		DistributionGroupFinder: &mockDistributionGroupFinder{groups: distributionGroups},
		ToolsFinder:             mockToolsFinder{},
		MachineWatcher:          s.modelMachinesWatcher,
		RetryWatcher:            s.machineErrorRetryWatcher,
		Broker:                  broker,
		ImageStream:             imagemetadata.ReleasedStream,
		RetryStartInstanceStrategy: provisionertask.RetryStrategy{
			RetryDelay: 0 * time.Second,
			RetryCount: 0,
		},
		NumProvisionWorkers:          numProvisionWorkers,
		EventProcessedCb:             evtCb,
		GetMachineInstanceInfoSetter: machineInstanceInfoSetter,
	})
	c.Assert(err, tc.ErrorIsNil)
	return task
}

func (s *ProvisionerTaskSuite) setUpMocks(c *tc.C) *gomock.Controller {
	ctrl := gomock.NewController(c)
	s.controllerAPI = NewMockControllerAPI(ctrl)
	s.machinesAPI = NewMockMachinesAPI(ctrl)
	s.modelConfig = s.newModelConfig(c, false, false)
	s.expectAuth()
	return ctrl
}

func (s *ProvisionerTaskSuite) newModelConfig(
	c *tc.C, enableOSRefreshUpdate, enableOSUpgrade bool,
) *config.Config {
	return s.newModelConfigWithAgentVersion(
		c, enableOSRefreshUpdate, enableOSUpgrade, internaltesting.FakeVersionNumber,
	)
}

func (s *ProvisionerTaskSuite) newModelConfigWithAgentVersion(
	c *tc.C,
	enableOSRefreshUpdate, enableOSUpgrade bool,
	agentVersion semversion.Number,
) *config.Config {
	modelConfig, err := config.New(config.NoDefaults, internaltesting.FakeConfig().Merge(internaltesting.Attrs{
		config.AgentVersionKey:          agentVersion.String(),
		config.EnableOSRefreshUpdateKey: enableOSRefreshUpdate,
		config.EnableOSUpgradeKey:       enableOSUpgrade,
	}))
	c.Assert(err, tc.ErrorIsNil)
	return modelConfig
}

func (s *ProvisionerTaskSuite) expectAuth() {
	s.controllerAPI.EXPECT().APIAddresses(gomock.Any()).Return([]string{"10.0.0.1"}, nil).AnyTimes()
	s.controllerAPI.EXPECT().ModelUUID(gomock.Any()).Return(internaltesting.ModelTag.Id(), nil).AnyTimes()
	s.controllerAPI.EXPECT().CACert(gomock.Any()).Return(internaltesting.CACert, nil).AnyTimes()
	s.controllerAPI.EXPECT().ModelConfig(gomock.Any()).DoAndReturn(
		func(context.Context) (*config.Config, error) {
			if s.modelConfigErr != nil {
				return nil, s.modelConfigErr
			}
			s.modelConfigCalls++
			return s.modelConfig, nil
		},
	).AnyTimes()
}

func (s *ProvisionerTaskSuite) expectMachines(machines ...*testMachine) {
	tags := transform.Slice(machines, func(m *testMachine) names.MachineTag {
		return names.NewMachineTag(m.id)
	})

	mResults := transform.Slice(machines, func(m *testMachine) apiprovisioner.MachineResult {
		return apiprovisioner.MachineResult{Machine: m}
	})

	s.machinesAPI.EXPECT().Machines(gomock.Any(), tags).Return(mResults, nil).MinTimes(1)
}

func (s *ProvisionerTaskSuite) expectProvisioningInfo(machines ...*testMachine) {
	tags := transform.Slice(machines, func(m *testMachine) names.MachineTag {
		return names.NewMachineTag(m.id)
	})

	base := jujuversion.DefaultSupportedLTSBase()

	piResults := transform.Slice(machines, func(m *testMachine) params.ProvisioningInfoResult {
		return params.ProvisioningInfoResult{
			Result: &params.ProvisioningInfo{
				ControllerConfig:            internaltesting.FakeControllerConfig(),
				Base:                        params.Base{Name: base.OS, Channel: base.Channel.String()},
				Constraints:                 constraints.MustParse(m.constraints),
				ProvisioningNetworkTopology: m.topology,
			},
			Error: nil,
		}
	})

	s.machinesAPI.EXPECT().ProvisioningInfo(gomock.Any(), tags).Return(
		params.ProvisioningInfoResults{Results: piResults}, nil).AnyTimes()
}

type MachineClassifySuite struct {
}

func TestMachineClassifySuite(t *testing.T) {
	tc.Run(t, &MachineClassifySuite{})
}

type machineClassificationTest struct {
	description    string
	life           life.Value
	status         status.Status
	instanceIdErr  string
	ensureDeadErr  string
	expectErrCode  string
	expectErrFmt   string
	expectErrIs    error
	statusErr      string
	classification provisionertask.MachineClassification
}

var machineClassificationTestsNoMaintenance = machineClassificationTest{
	description:    "Machine doesn't need maintaining",
	life:           life.Alive,
	status:         status.Started,
	classification: provisionertask.None,
}

var machineClassificationTestsDyingCannotBeMarkedDead = machineClassificationTest{
	description:    "Dying machine that cannot be marked dead is stuck",
	life:           life.Dying,
	ensureDeadErr:  params.CodeHasAssignedUnits,
	expectErrIs:    provisionertask.ErrMachineStuck,
	classification: provisionertask.None,
}

var machineClassificationTestsDyingInstanceIdError = machineClassificationTest{
	description:    "Dying machine with an unexpected instance ID error is an error, not stuck",
	life:           life.Dying,
	instanceIdErr:  params.CodeUnauthorized,
	expectErrFmt:   "loading dying machine id:%s, details:.*",
	classification: provisionertask.None,
}

var machineClassificationTestsAliveInstanceIdError = machineClassificationTest{
	description:    "Alive machine with an unexpected instance ID error is an error",
	life:           life.Alive,
	instanceIdErr:  params.CodeUnauthorized,
	expectErrFmt:   "loading machine id:%s, details:.*",
	classification: provisionertask.None,
}

func (s *MachineClassifySuite) TestMachineClassification(c *tc.C) {
	test := func(t machineClassificationTest, id string) {
		// Run a sub-test from the test table
		s2e := func(s string) error {
			// Little helper to turn a non-empty string into a useful error for "ErrorMatches"
			if s != "" {
				return &params.Error{Code: s}
			}
			return nil
		}

		c.Logf("%s: %s", id, t.description)
		machine := testMachine{
			c:             c,
			life:          t.life,
			instStatus:    t.status,
			machineStatus: t.status,
			id:            id,
			instanceIdErr: s2e(t.instanceIdErr),
			ensureDeadErr: s2e(t.ensureDeadErr),
			statusErr:     s2e(t.statusErr),
		}
		classification, err := provisionertask.ClassifyMachine(c.Context(), loggertesting.WrapCheckLog(c), &machine)
		switch {
		case t.expectErrIs != nil:
			c.Assert(err, tc.ErrorIs, t.expectErrIs)
		case t.expectErrFmt != "":
			c.Assert(err, tc.ErrorMatches, fmt.Sprintf(t.expectErrFmt, machine.Id()))
		default:
			c.Assert(err, tc.Equals, s2e(t.expectErrCode))
		}
		c.Assert(classification, tc.Equals, t.classification)
	}

	test(machineClassificationTestsNoMaintenance, "0")
	test(machineClassificationTestsDyingCannotBeMarkedDead, "1")
	test(machineClassificationTestsDyingInstanceIdError, "2")
	test(machineClassificationTestsAliveInstanceIdError, "3")
}

type testInstanceBroker struct {
	*testhelpers.Stub

	callsChan        chan string
	allInstancesFunc func(ctx context.Context) ([]instances.Instance, error)
}

func (t *testInstanceBroker) StartInstance(_ context.Context, args environs.StartInstanceParams) (*environs.StartInstanceResult, error) {
	t.AddCall("StartInstance", args)
	t.callsChan <- "StartInstance"
	return nil, t.NextErr()
}

func (t *testInstanceBroker) StopInstances(_ context.Context, ids ...instance.Id) error {
	t.AddCall("StopInstances", ids)
	t.callsChan <- "StopInstances"
	return t.NextErr()
}

func (t *testInstanceBroker) AllInstances(ctx context.Context) ([]instances.Instance, error) {
	t.AddCall("AllInstances")
	t.callsChan <- "AllInstances"
	return t.allInstancesFunc(ctx)
}

func (t *testInstanceBroker) AllRunningInstances(ctx context.Context) ([]instances.Instance, error) {
	t.AddCall("AllRunningInstances")
	t.callsChan <- "AllRunningInstances"
	return t.allInstancesFunc(ctx)
}

type testInstance struct {
	instances.Instance
	id string
}

func (i *testInstance) Id() instance.Id {
	return instance.Id(i.id)
}

type testMachine struct {
	*apiprovisioner.Machine

	c *tc.C

	mu sync.Mutex

	id             string
	life           life.Value
	instance       *testInstance
	keepInstance   bool
	markForRemoval bool
	constraints    string
	machineStatus  status.Status
	instStatus     status.Status
	instStatusMsg  string
	password       string
	topology       params.ProvisioningNetworkTopology

	containersCh chan []string

	instanceIdErr   error
	ensureDeadErr   error
	ensureDeadCalls int
	statusErr       error

	infoSet chan struct{}

	afterInstanceId func()
}

// setAfterInstanceIdOnce runs fn after the next InstanceId lookup computes
// its result, before that result is returned.
func (m *testMachine) setAfterInstanceIdOnce(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.afterInstanceId = fn
}

func (m *testMachine) Id() string {
	return m.id
}

func (m *testMachine) String() string {
	return m.Id()
}

func (m *testMachine) Life() life.Value {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.life
}

func (m *testMachine) SetLife(life life.Value) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.life = life
}

func (m *testMachine) WatchContainers(_ context.Context, cType instance.ContainerType) (watcher.StringsWatcher, error) {
	if m.containersCh == nil {
		return nil, errors.Errorf("unexpected call to watch %q containers on %q", cType, m.id)
	}
	w := watchertest.NewMockStringsWatcher(m.containersCh)
	return w, nil
}

func (m *testMachine) InstanceId(context.Context) (instance.Id, error) {
	m.mu.Lock()
	id, err := m.instanceIdLocked()
	after := m.afterInstanceId
	m.afterInstanceId = nil
	m.mu.Unlock()
	if after != nil {
		after()
	}
	return id, err
}

func (m *testMachine) instanceIdLocked() (instance.Id, error) {
	if m.instanceIdErr != nil {
		return "", m.instanceIdErr
	}
	if m.instance == nil {
		return "", params.Error{Code: "not provisioned"}
	}
	return m.instance.Id(), nil
}

func (m *testMachine) InstanceNames() (instance.Id, string, error) {
	instId, err := m.InstanceId(m.c.Context())
	return instId, "", err
}

func (m *testMachine) KeepInstance(context.Context) (bool, error) {
	return m.keepInstance, nil
}

func (m *testMachine) MarkForRemoval(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.markForRemoval = true
	return nil
}

func (m *testMachine) GetMarkForRemoval() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.markForRemoval
}

func (m *testMachine) Tag() names.Tag {
	return m.MachineTag()
}

func (m *testMachine) MachineTag() names.MachineTag {
	return names.NewMachineTag(m.id)
}

func (m *testMachine) SetInstanceStatus(ctx context.Context, status status.Status, message string, _ map[string]any) error {
	m.mu.Lock()
	m.instStatus = status
	m.instStatusMsg = message
	m.mu.Unlock()
	return nil
}

func (m *testMachine) InstanceStatus(context.Context) (status.Status, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.instStatus == "" {
		return "pending", "", nil
	}
	return m.instStatus, m.instStatusMsg, nil
}

func (m *testMachine) SetStatus(_ context.Context, status status.Status, _ string, _ map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.machineStatus = status
	return nil
}

func (m *testMachine) Status(context.Context) (status.Status, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.machineStatus == "" {
		return "pending", "", nil
	}
	return m.machineStatus, "", nil
}

func (m *testMachine) ModelAgentVersion(context.Context) (*semversion.Number, error) {
	return nil, errors.New("unexpected ModelAgentVersion call")
}

func (m *testMachine) SetUnprovisioned() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instance = nil
}

func (m *testMachine) SetInstanceInfo(
	_ context.Context,
	instId instance.Id, _ string, _ string, _ *instance.HardwareCharacteristics, _ []params.NetworkConfig, _ []params.Volume,
	_ map[string]params.VolumeAttachmentInfo,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instance = &testInstance{id: string(instId)}
	if m.infoSet != nil {
		select {
		case m.infoSet <- struct{}{}:
		case <-m.c.Context().Done():
			m.c.Fatal("timed out waiting to send status info set notification")
		}
	}
	return nil
}

func (m *testMachine) SetPassword(_ context.Context, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.password = password
	return nil
}

func (m *testMachine) GetPassword() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.password
}

func (m *testMachine) EnsureDead(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDeadCalls++
	if m.ensureDeadErr != nil {
		return m.ensureDeadErr
	}
	m.markForRemoval = true
	return nil
}

func (m *testMachine) SetEnsureDeadErr(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDeadErr = err
}

func (m *testMachine) EnsureDeadCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureDeadCalls
}

// startInstanceParamsMatcher is a GoMock matcher that applies a collection of
// conditions to an environs.StartInstanceParams.
// All conditions must be true in order for a positive match.
type startInstanceParamsMatcher struct {
	matchers map[string]func(environs.StartInstanceParams) bool
	failMsg  string
}

func (m *startInstanceParamsMatcher) Matches(params any) bool {
	siParams := params.(environs.StartInstanceParams)
	for msg, match := range m.matchers {
		if !match(siParams) {
			m.failMsg = msg
			return false
		}
	}
	return true
}

func (m *startInstanceParamsMatcher) String() string {
	return m.failMsg
}

func (m *startInstanceParamsMatcher) addMatch(msg string, match func(environs.StartInstanceParams) bool) {
	m.matchers[msg] = match
}

var (
	startInstanceArgTemplate = environs.StartInstanceParams{
		ControllerUUID: internaltesting.ControllerTag.Id(),
		Tools:          tools.List{{Version: semversion.MustParseBinary("2.99.0-ubuntu-amd64")}},
	}
	instanceConfigTemplate = instancecfg.InstanceConfig{
		ControllerTag:    internaltesting.ControllerTag,
		ControllerConfig: internaltesting.FakeControllerConfig(),
		Jobs:             []model.MachineJob{model.JobHostUnits},
		APIInfo: &api.Info{
			ModelTag: internaltesting.ModelTag,
			Addrs:    []string{"10.0.0.1"},
			CACert:   internaltesting.CACert,
		},
		Base:               corebase.MustParseBaseFromString("ubuntu@22.04"),
		TransientDataDir:   "/var/run/juju",
		DataDir:            "/var/lib/juju",
		LogDir:             "/var/log/juju",
		MetricsSpoolDir:    "/var/lib/juju/metricspool",
		CloudInitOutputLog: "/var/log/cloud-init-output.log",
		ImageStream:        "released",
	}
)

func machineStartInstanceArg(id string) *environs.StartInstanceParams {
	result := startInstanceArgTemplate
	instCfg := instanceConfigTemplate
	result.InstanceConfig = &instCfg
	tag := names.NewMachineTag(id)
	result.InstanceConfig.APIInfo.Tag = tag
	result.InstanceConfig.MachineId = id
	result.InstanceConfig.MachineAgentServiceName = fmt.Sprintf("%s-%s", jujunames.JujuAgentd, tag)
	return &result
}

func newDefaultStartInstanceParamsMatcher(c *tc.C, want *environs.StartInstanceParams) *startInstanceParamsMatcher {
	match := func(p environs.StartInstanceParams) bool {
		p.Abort = nil
		p.StatusCallback = nil
		p.CleanupCallback = nil
		if p.InstanceConfig != nil {
			cfgCopy := *p.InstanceConfig
			// The api password and machine nonce are generated to random values.
			// Just ensure they are not empty and tweak it so that the compare succeeds.
			if cfgCopy.APIInfo != nil {
				if cfgCopy.APIInfo.Password == "" {
					return false
				}
				cfgCopy.APIInfo.Password = want.InstanceConfig.APIInfo.Password
			}
			if cfgCopy.MachineNonce == "" {
				return false
			}
			cfgCopy.MachineNonce = ""
			p.InstanceConfig = &cfgCopy
		}
		if len(p.EndpointBindings) == 0 {
			p.EndpointBindings = nil
		}
		if len(p.Volumes) == 0 {
			p.Volumes = nil
		}
		if len(p.VolumeAttachments) == 0 {
			p.VolumeAttachments = nil
		}
		if len(p.ImageMetadata) == 0 {
			p.ImageMetadata = nil
		}
		match := reflect.DeepEqual(p, *want)
		if !match {
			c.Logf("got: %s\n", pretty.Sprint(p))
		}
		return match
	}
	m := newStartInstanceParamsMatcher(map[string]func(environs.StartInstanceParams) bool{
		fmt.Sprintf("core start params: %s\n", pretty.Sprint(*want)): match,
	})
	return m
}

// newAZConstraintStartInstanceParamsMatcher returns a matcher that tests
// whether the candidate environs.StartInstanceParams has a constraints value
// that includes exactly the input zones.
func newAZConstraintStartInstanceParamsMatcher(zones ...string) *startInstanceParamsMatcher {
	match := func(p environs.StartInstanceParams) bool {
		if !p.Constraints.HasZones() {
			return len(zones) == 0
		}
		cZones := *p.Constraints.Zones
		if len(cZones) != len(zones) {
			return false
		}
		for _, z := range zones {
			found := slices.Contains(cZones, z)
			if !found {
				return false
			}
		}
		return true
	}
	return newStartInstanceParamsMatcher(map[string]func(environs.StartInstanceParams) bool{
		fmt.Sprint("AZ constraints:", strings.Join(zones, ", ")): match,
	})
}

func newSpaceConstraintStartInstanceParamsMatcher(spaces ...string) *startInstanceParamsMatcher {
	match := func(p environs.StartInstanceParams) bool {
		if !p.Constraints.HasSpaces() {
			return false
		}
		cSpaces := p.Constraints.IncludeSpaces()
		if len(cSpaces) != len(spaces) {
			return false
		}
		for _, s := range spaces {
			found := slices.Contains(spaces, s)
			if !found {
				return false
			}
		}
		return true
	}
	return newStartInstanceParamsMatcher(map[string]func(environs.StartInstanceParams) bool{
		fmt.Sprint("space constraints:", strings.Join(spaces, ", ")): match,
	})
}

func newStartInstanceParamsMatcher(
	matchers map[string]func(environs.StartInstanceParams) bool,
) *startInstanceParamsMatcher {
	if matchers == nil {
		matchers = make(map[string]func(environs.StartInstanceParams) bool)
	}
	return &startInstanceParamsMatcher{matchers: matchers}
}

type mockDistributionGroupFinder struct {
	groups map[names.MachineTag][]string
}

func (mock *mockDistributionGroupFinder) DistributionGroupByMachineId(
	ctx context.Context,
	tags ...names.MachineTag,
) ([]apiprovisioner.DistributionGroupResult, error) {
	result := make([]apiprovisioner.DistributionGroupResult, len(tags))
	if len(mock.groups) == 0 {
		for i := range tags {
			result[i] = apiprovisioner.DistributionGroupResult{MachineIds: []string{}}
		}
	} else {
		for i, tag := range tags {
			if dg, ok := mock.groups[tag]; ok {
				result[i] = apiprovisioner.DistributionGroupResult{MachineIds: dg}
			} else {
				result[i] = apiprovisioner.DistributionGroupResult{
					MachineIds: []string{}, Err: &params.Error{Code: params.CodeNotFound, Message: "Fail"}}
			}
		}
	}
	return result, nil
}

type mockToolsFinder struct {
}

func (f mockToolsFinder) FindTools(ctx context.Context, number semversion.Number, os string, a string) (tools.List, error) {
	if number.Compare(semversion.MustParse("6.6.6")) == 0 {
		return nil, tools.ErrNoMatches
	}
	v, err := semversion.ParseBinary(fmt.Sprintf("%s-%s-%s", number, os, arch.HostArch()))
	if err != nil {
		return nil, err
	}
	if a == "" {
		return nil, errors.New("missing arch")
	}
	v.Arch = a
	return tools.List{&tools.Tools{Version: v}}, nil
}

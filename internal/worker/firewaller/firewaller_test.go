// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package firewaller_test

import (
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-macaroon-bakery/macaroon-bakery/v3/bakery"
	"github.com/juju/clock/testclock"
	"github.com/juju/collections/set"
	"github.com/juju/errors"
	"github.com/juju/loggo"
	"github.com/juju/names/v5"
	"github.com/juju/testing"
	jc "github.com/juju/testing/checkers"
	"github.com/juju/worker/v3"
	"github.com/juju/worker/v3/workertest"
	"go.uber.org/mock/gomock"
	gc "gopkg.in/check.v1"
	"gopkg.in/macaroon.v2"

	"github.com/juju/juju/api"
	apitesting "github.com/juju/juju/api/testing"
	"github.com/juju/juju/core/instance"
	"github.com/juju/juju/core/life"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/network/firewall"
	"github.com/juju/juju/core/relation"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/environs/config"
	"github.com/juju/juju/environs/context"
	"github.com/juju/juju/environs/instances"
	"github.com/juju/juju/internal/worker/firewaller"
	"github.com/juju/juju/internal/worker/firewaller/mocks"
	"github.com/juju/juju/rpc/params"
	coretesting "github.com/juju/juju/testing"
)

const allEndpoints = ""

// firewallerBaseSuite implements common functionality for embedding
// into each of the other per-mode suites.
type firewallerBaseSuite struct {
	testing.IsolationSuite

	firewaller           *mocks.MockFirewallerAPI
	remoteRelations      *mocks.MockRemoteRelationsAPI
	crossmodelFirewaller *mocks.MockCrossModelFirewallerFacadeCloser
	credentialsFacade    *mocks.MockCredentialAPI
	envFirewaller        *mocks.MockEnvironFirewaller
	envModelFirewaller   *mocks.MockEnvironModelFirewaller
	envInstances         *mocks.MockEnvironInstances

	machinesCh     chan []string
	openedPortsCh  chan []string
	remoteRelCh    chan []string
	subnetsCh      chan []string
	modelFwRulesCh chan struct{}

	clock testclock.AdvanceableClock

	firewallerStarted bool
	modelFlushed      chan bool
	modelFlushSkipped chan bool
	machineFlushed    chan names.MachineTag
	watchingMachine   chan names.MachineTag

	mode                string
	withIpv6            bool
	withModelFirewaller bool

	modelIngressRules firewall.IngressRules
	envModelPorts     firewall.IngressRules

	nextMachineId int
	nextUnitId    map[string]int

	deadMachines    set.Strings
	removedMachines set.Strings
	instancePorts   map[string]firewall.IngressRules
	envPorts        firewall.IngressRules

	mu             sync.Mutex
	unitPortRanges *unitPortRanges
}

func (s *firewallerBaseSuite) SetUpTest(c *gc.C) {
	s.IsolationSuite.SetUpTest(c)

	s.withIpv6 = true
	s.withModelFirewaller = true
	s.firewaller = nil
	s.firewallerStarted = false

	s.nextMachineId = 0
	s.nextUnitId = make(map[string]int)
	s.deadMachines = set.NewStrings()
	s.removedMachines = set.NewStrings()

	s.unitPortRanges = newUnitPortRanges()
	s.instancePorts = make(map[string]firewall.IngressRules)
	s.envPorts = firewall.IngressRules{}

	s.modelIngressRules = firewall.IngressRules{}
	s.envModelPorts = firewall.IngressRules{}
}

var _ worker.Worker = (*firewaller.Firewaller)(nil)

func (s *firewallerBaseSuite) ensureMocks(c *gc.C, ctrl *gomock.Controller) {
	if s.firewaller != nil {
		return
	}
	if s.clock == nil {
		s.clock = testclock.NewDilatedWallClock(coretesting.ShortWait)
	}

	s.firewaller = mocks.NewMockFirewallerAPI(ctrl)
	s.envFirewaller = mocks.NewMockEnvironFirewaller(ctrl)
	s.envModelFirewaller = mocks.NewMockEnvironModelFirewaller(ctrl)
	s.envInstances = mocks.NewMockEnvironInstances(ctrl)
	s.remoteRelations = mocks.NewMockRemoteRelationsAPI(ctrl)
	s.credentialsFacade = mocks.NewMockCredentialAPI(ctrl)
	s.crossmodelFirewaller = mocks.NewMockCrossModelFirewallerFacadeCloser(ctrl)

	s.machinesCh = make(chan []string, 5)
	s.openedPortsCh = make(chan []string, 10)
	s.remoteRelCh = make(chan []string, 5)
	s.subnetsCh = make(chan []string, 5)
	s.modelFwRulesCh = make(chan struct{}, 5)

	// This is the controller machine.
	m, _ := s.addMachine(ctrl)
	inst := s.startInstance(c, ctrl, m)
	inst.EXPECT().IngressRules(gomock.Any(), m.Tag().Id()).Return(nil, nil).AnyTimes()

	s.envFirewaller.EXPECT().IngressRules(gomock.Any()).DoAndReturn(func(ctx context.ProviderCallContext) (firewall.IngressRules, error) {
		return s.envPorts, nil
	}).AnyTimes()

	// Initial event.
	if s.withModelFirewaller {
		s.firewaller.EXPECT().ModelFirewallRules().AnyTimes().DoAndReturn(func() (firewall.IngressRules, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.modelIngressRules, nil
		})

		s.envModelFirewaller.EXPECT().ModelIngressRules(gomock.Any()).AnyTimes().DoAndReturn(func(arg0 context.ProviderCallContext) (firewall.IngressRules, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.envModelPorts, nil
		})

		s.envModelFirewaller.EXPECT().OpenModelPorts(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(func(_ context.ProviderCallContext, rules firewall.IngressRules) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			add, _ := s.envModelPorts.Diff(rules)
			s.envModelPorts = append(s.envModelPorts, add...)
			return nil
		})

		s.modelFwRulesCh <- struct{}{}
	}

	s.AddCleanup(func(_ *gc.C) {
		s.firewaller = nil
		s.envFirewaller = nil
		s.envModelFirewaller = nil
		s.envInstances = nil
		s.remoteRelations = nil
		s.credentialsFacade = nil
		s.crossmodelFirewaller = nil

		s.machinesCh = nil
		s.openedPortsCh = nil
		s.remoteRelCh = nil
		s.subnetsCh = nil
		s.modelFwRulesCh = nil
	})
}

func (s *firewallerBaseSuite) ensureMocksWithoutMachine(ctrl *gomock.Controller) {
	if s.firewaller != nil {
		return
	}
	if s.clock == nil {
		s.clock = testclock.NewDilatedWallClock(coretesting.ShortWait)
	}

	s.firewaller = mocks.NewMockFirewallerAPI(ctrl)
	s.envFirewaller = mocks.NewMockEnvironFirewaller(ctrl)
	s.envModelFirewaller = mocks.NewMockEnvironModelFirewaller(ctrl)
	s.envInstances = mocks.NewMockEnvironInstances(ctrl)
	s.remoteRelations = mocks.NewMockRemoteRelationsAPI(ctrl)
	s.credentialsFacade = mocks.NewMockCredentialAPI(ctrl)
	s.crossmodelFirewaller = mocks.NewMockCrossModelFirewallerFacadeCloser(ctrl)

	s.machinesCh = make(chan []string, 5)
	s.openedPortsCh = make(chan []string, 10)
	s.remoteRelCh = make(chan []string, 5)
	s.subnetsCh = make(chan []string, 5)
	s.modelFwRulesCh = make(chan struct{}, 5)

	// Initial event.
	if s.withModelFirewaller {
		s.modelFwRulesCh <- struct{}{}
	}

	s.AddCleanup(func(_ *gc.C) {
		s.firewaller = nil
		s.envFirewaller = nil
		s.envModelFirewaller = nil
		s.envInstances = nil
		s.remoteRelations = nil
		s.credentialsFacade = nil
		s.crossmodelFirewaller = nil

		s.machinesCh = nil
		s.openedPortsCh = nil
		s.remoteRelCh = nil
		s.subnetsCh = nil
		s.modelFwRulesCh = nil
	})
}

// assertIngressRules retrieves the ingress rules from the provided instance
// and compares them to the expected value.
func (s *firewallerBaseSuite) assertIngressRules(c *gc.C, machineId string,
	expected firewall.IngressRules) {
	start := time.Now()
	for {
		s.mu.Lock()
		got := s.instancePorts[machineId]
		if expected.EqualTo(got) {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		if time.Since(start) > coretesting.LongWait {
			c.Fatalf("timed out: expected %q; got %q", expected, got)
		}
		time.Sleep(coretesting.ShortWait)
	}
}

// assertEnvironPorts retrieves the open ports of environment and compares them
// to the expected.
func (s *firewallerBaseSuite) assertEnvironPorts(c *gc.C, expected firewall.IngressRules) {
	start := time.Now()
	for {
		s.mu.Lock()
		got := s.envPorts
		if got.EqualTo(expected) {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		if time.Since(start) > coretesting.LongWait {
			c.Fatalf("timed out: expected %q; got %q", expected, s.envPorts)
		}
		time.Sleep(coretesting.ShortWait)
	}
}

// assertModelIngressRules retrieves the ingress rules from the model firewall
// and compares them to the expected value
func (s *firewallerBaseSuite) assertModelIngressRules(c *gc.C, expected firewall.IngressRules) {
	start := time.Now()
	for {
		s.mu.Lock()
		got := s.envModelPorts
		if got.EqualTo(expected) {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		if time.Since(start) > coretesting.LongWait {
			c.Fatalf("timed out: expected %q; got %q", expected, got)
		}
		time.Sleep(coretesting.ShortWait)
	}
}

func (s *firewallerBaseSuite) waitForMachineFlush(c *gc.C) {
	select {
	case <-s.machineFlushed:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for firewaller worker machine flush")
	}
}

// waitForAttempts waits until attempts reports at least want.
func (s *firewallerBaseSuite) waitForAttempts(c *gc.C, attempts func() int32, want int32) {
	start := time.Now()
	for attempts() < want {
		if time.Since(start) > coretesting.LongWait {
			c.Fatalf("timed out waiting for %d attempts, got %d", want, attempts())
		}
		time.Sleep(coretesting.ShortWait)
	}
}

// advanceClock waits for a timer to be armed and then advances the clock by d.
func (s *firewallerBaseSuite) advanceClock(c *gc.C, clk *testclock.Clock, d time.Duration) {
	err := clk.WaitAdvance(d, coretesting.LongWait, 1)
	c.Assert(err, jc.ErrorIsNil)
}

// syncLoop sends a subnets change and waits for AllSpaceInfos to be called,
// ensuring any prior watcher event has finished and the worker loop is back at
// select.
func (s *firewallerBaseSuite) syncLoop(c *gc.C) {
	synced := make(chan struct{})
	s.firewaller.EXPECT().AllSpaceInfos().DoAndReturn(func() (network.SpaceInfo, error) {
		close(synced)
		return network.SpaceInfo{}, nil
	})
	s.subnetsCh <- []string{}
	select {
	case <-synced:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for firewaller loop to sync")
	}
}

func (s *firewallerBaseSuite) waitForModelFlush(c *gc.C) {
	select {
	case <-s.modelFlushed:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for firewaller worker model flush")
	}
}

func (s *firewallerBaseSuite) waitForSkipModelFlush(c *gc.C) {
	select {
	case <-s.modelFlushSkipped:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for firewaller worker to skip model flush")
	}
}

func (s *firewallerBaseSuite) waitForMachine(c *gc.C, id string) {
	select {
	case got := <-s.watchingMachine:
		c.Assert(got, gc.Equals, names.NewMachineTag(id))
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting to watch machine %v", id)
	}
}

func (s *firewallerBaseSuite) addMachine(ctrl *gomock.Controller) (*mocks.MockMachine, chan []string) {
	return s.addModelMachine(ctrl, false)
}

func (s *firewallerBaseSuite) addModelMachine(ctrl *gomock.Controller, manual bool) (*mocks.MockMachine, chan []string) {
	id := strconv.Itoa(s.nextMachineId)
	s.nextMachineId++

	m := mocks.NewMockMachine(ctrl)
	tag := names.NewMachineTag(id)
	s.firewaller.EXPECT().Machine(tag).DoAndReturn(func(names.MachineTag) (firewaller.Machine, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.removedMachines.Contains(id) {
			return nil, errors.NotFoundf("machine not found")
		}
		return m, nil
	}).MinTimes(1)
	m.EXPECT().Tag().Return(tag).AnyTimes()
	m.EXPECT().Life().DoAndReturn(func() life.Value {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.deadMachines.Contains(id) {
			return life.Dead
		}
		return life.Alive
	}).AnyTimes()
	m.EXPECT().IsManual().Return(manual, nil).MinTimes(1)

	var unitsCh chan []string
	if !manual {
		// Added machine watches units.
		unitsCh = make(chan []string, 5)
		unitWatch := watchertest.NewMockStringsWatcher(unitsCh)
		m.EXPECT().WatchUnits().Return(unitWatch, nil).AnyTimes()
		// Initial event.
		unitsCh <- nil
	}

	return m, unitsCh
}

func (s *firewallerBaseSuite) addApplication(ctrl *gomock.Controller, appName string, exposed bool) (*mocks.MockApplication, chan struct{}) {
	app := mocks.NewMockApplication(ctrl)
	appCh := make(chan struct{}, 5)
	appWatch := watchertest.NewMockNotifyWatcher(appCh)
	app.EXPECT().Watch().Return(appWatch, nil).AnyTimes()
	app.EXPECT().Name().Return(appName).AnyTimes()
	app.EXPECT().Tag().Return(names.NewApplicationTag(appName)).AnyTimes()
	app.EXPECT().ExposeInfo().Return(exposed, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	return app, appCh
}

func (s *firewallerBaseSuite) addUnit(c *gc.C, ctrl *gomock.Controller, app *mocks.MockApplication) (*mocks.MockUnit, *mocks.MockMachine, chan []string) {
	unitId := s.nextUnitId[app.Name()]
	s.nextUnitId[app.Name()] = unitId + 1
	unitTag := names.NewUnitTag(fmt.Sprintf("%s/%d", app.Name(), unitId))
	m, unitsCh := s.addMachine(ctrl)
	u := mocks.NewMockUnit(ctrl)
	s.firewaller.EXPECT().Unit(unitTag).Return(u, nil).AnyTimes()
	u.EXPECT().Life().Return(life.Alive)
	u.EXPECT().Tag().Return(unitTag).AnyTimes()
	u.EXPECT().Name().Return(unitTag.Id()).AnyTimes()
	u.EXPECT().Application().Return(app, nil).AnyTimes()
	u.EXPECT().AssignedMachine().Return(m.Tag(), nil).AnyTimes()

	// Add the unit to the machine.
	m.EXPECT().OpenedMachinePortRanges().DoAndReturn(func() (map[names.UnitTag]network.GroupedPortRanges, map[names.UnitTag]network.GroupedPortRanges, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.Logf("get OpenedMachinePortRanges for %q: %v", m.Tag().Id(), s.unitPortRanges.ByUnitEndpoint())
		opened := map[names.UnitTag]network.GroupedPortRanges{}
		if r, ok := s.unitPortRanges.ByUnitEndpoint()[unitTag.Id()]; ok {
			opened[unitTag] = r
		}
		return nil, opened, nil
	}).AnyTimes()

	unitsCh <- []string{unitTag.Id()}

	return u, m, unitsCh
}

func (s *firewallerBaseSuite) newFirewaller(c *gc.C) worker.Worker {
	s.modelFlushed = make(chan bool, 1)
	s.modelFlushSkipped = make(chan bool, 1)
	s.machineFlushed = make(chan names.MachineTag, 1)
	s.watchingMachine = make(chan names.MachineTag, 1)

	flushMachineNotify := func(id names.MachineTag) {
		select {
		case s.machineFlushed <- id:
		default:
		}
	}
	flushModelNotify := func() {
		select {
		case s.modelFlushed <- true:
		default:
		}
	}
	skipFlushModelNotify := func() {
		select {
		case s.modelFlushSkipped <- true:
		default:
		}
	}
	watchMachineNotify := func(tag names.MachineTag) {
		select {
		case s.watchingMachine <- tag:
		default:
		}
	}

	cfg := firewaller.Config{
		ModelUUID:              coretesting.ModelTag.Id(),
		Mode:                   s.mode,
		EnvironFirewaller:      s.envFirewaller,
		EnvironInstances:       s.envInstances,
		EnvironIPV6CIDRSupport: s.withIpv6,
		FirewallerAPI:          s.firewaller,
		RemoteRelationsApi:     s.remoteRelations,
		NewCrossModelFacadeFunc: func(*api.Info) (firewaller.CrossModelFirewallerFacadeCloser, error) {
			return s.crossmodelFirewaller, nil
		},
		Clock:                s.clock,
		Logger:               loggo.GetLogger("test"),
		CredentialAPI:        s.credentialsFacade,
		WatchMachineNotify:   watchMachineNotify,
		FlushModelNotify:     flushModelNotify,
		FlushMachineNotify:   flushMachineNotify,
		SkipFlushModelNotify: skipFlushModelNotify,
	}
	if s.withModelFirewaller {
		cfg.EnvironModelFirewaller = s.envModelFirewaller
	}

	mWatcher := watchertest.NewMockStringsWatcher(s.machinesCh)
	s.firewaller.EXPECT().WatchModelMachines().Return(mWatcher, nil)

	opWatcher := watchertest.NewMockStringsWatcher(s.openedPortsCh)
	s.firewaller.EXPECT().WatchOpenedPorts().Return(opWatcher, nil)

	remoteRelWatcher := watchertest.NewMockStringsWatcher(s.remoteRelCh)
	s.remoteRelations.EXPECT().WatchRemoteRelations().Return(remoteRelWatcher, nil)

	subnetsWatcher := watchertest.NewMockStringsWatcher(s.subnetsCh)
	s.firewaller.EXPECT().WatchSubnets().Return(subnetsWatcher, nil)

	if s.withModelFirewaller {
		fwRulesWatcher := watchertest.NewMockNotifyWatcher(s.modelFwRulesCh)
		s.firewaller.EXPECT().WatchModelFirewallRules().Return(fwRulesWatcher, nil)
	}

	initialised := make(chan bool)
	s.firewaller.EXPECT().AllSpaceInfos().DoAndReturn(func() (network.SpaceInfo, error) {
		defer close(initialised)
		return network.SpaceInfo{}, nil
	})

	s.envFirewaller.EXPECT().OpenPorts(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()

		c.Logf("open global ports: %v\n", rules)
		s.envPorts = openPorts(s.envPorts, rules)
		c.Logf("global ports are now: %v\n", s.envPorts)
		return nil
	}).AnyTimes()

	s.envFirewaller.EXPECT().ClosePorts(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()

		c.Logf("close global ports: %v\n", rules)
		s.envPorts = closePorts(s.envPorts, rules)
		c.Logf("global ports are now: %v\n", s.envPorts)
		return nil
	}).AnyTimes()

	fw, err := firewaller.NewFirewaller(cfg)
	c.Assert(err, jc.ErrorIsNil)

	select {
	case <-initialised:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for firewaller worker to start")
	}
	s.firewallerStarted = true

	return fw
}

func openPorts(existing, rules firewall.IngressRules) firewall.IngressRules {
	for _, o := range rules {
		found := false
		for i, up := range existing {
			if up.PortRange.String() == o.PortRange.String() {
				up.SourceCIDRs = up.SourceCIDRs.Union(o.SourceCIDRs)
				existing[i] = up
				found = true
				break
			}
		}
		if !found {
			existing = append(existing, o)
		}
	}
	return existing
}

func closePorts(existing, rules firewall.IngressRules) firewall.IngressRules {
	for _, cl := range rules {
		for i, up := range existing {
			if up.EqualTo(cl) {
				existing = append(existing[:i], existing[i+1:]...)
				break
			}
			if up.PortRange.String() == cl.PortRange.String() {
				up.SourceCIDRs = up.SourceCIDRs.Difference(cl.SourceCIDRs)
				existing[i] = up
				if len(up.SourceCIDRs) == 0 {
					existing = append(existing[:i], existing[i+1:]...)
				}
				break
			}
		}
	}
	return existing
}

func (s *firewallerBaseSuite) expectInstanceIngressRules(inst *mocks.MockEnvironInstance, machineId string) *gomock.Call {
	return inst.EXPECT().IngressRules(gomock.Any(), machineId).DoAndReturn(func(_ context.ProviderCallContext, id string) (firewall.IngressRules, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return append(firewall.IngressRules(nil), s.instancePorts[id]...), nil
	})
}

// startInstance starts a new instance for the given machine.
func (s *firewallerBaseSuite) startInstance(c *gc.C, ctrl *gomock.Controller, m *mocks.MockMachine) *mocks.MockEnvironInstance {
	instId := instance.Id("inst-" + m.Tag().Id())
	m.EXPECT().InstanceId().Return(instId, nil).AnyTimes()
	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()

	inst.EXPECT().OpenPorts(gomock.Any(), m.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()

		c.Logf("open ports for %q: %v\n", instId, rules)
		unitPorts := openPorts(s.instancePorts[machineId], rules)
		c.Logf("ports for %q are now: %v\n", instId, unitPorts)
		s.instancePorts[machineId] = unitPorts
		return nil
	}).AnyTimes()

	inst.EXPECT().ClosePorts(gomock.Any(), m.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()

		c.Logf("close ports for %q: %v\n", instId, rules)
		unitPorts := closePorts(s.instancePorts[machineId], rules)
		c.Logf("ports for %q are now: %v\n", instId, unitPorts)
		s.instancePorts[machineId] = unitPorts
		return nil
	}).AnyTimes()

	// Start the machine.
	s.machinesCh <- []string{m.Tag().Id()}
	if s.firewallerStarted {
		s.waitForMachineFlush(c)
	}

	return inst
}

type InstanceModeSuite struct {
	firewallerBaseSuite
}

var _ = gc.Suite(&InstanceModeSuite{})

func (s *InstanceModeSuite) SetUpTest(c *gc.C) {
	s.mode = config.FwInstance
	s.firewallerBaseSuite.SetUpTest(c)
}

func (s *InstanceModeSuite) TestStartStop(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.waitForMachine(c, "0")
	// Initial event.
	s.waitForModelFlush(c)
}

func (s *InstanceModeSuite) TestStartStopWithoutModelFirewaller(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	s.withModelFirewaller = false
	fw := s.newFirewaller(c)

	defer workertest.CleanKill(c, fw)
	s.waitForMachine(c, "0")
}

func (s *InstanceModeSuite) TestNotExposedApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachineFlush(c)
}

func (s *InstanceModeSuite) TestShouldFlushModelWhenFlushingMachine(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.modelIngressRules = firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("17070"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
	}
	s.ensureMocksWithoutMachine(ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.waitForSkipModelFlush(c)

	m := s.addMachineUnitAndEnsureMocks(c, ctrl)

	s.waitForMachine(c, m.Tag().Id())
	s.waitForMachineFlush(c)
	s.waitForModelFlush(c)
}

func (s *InstanceModeSuite) assertModelFlushRetriesOnParamsNotFound(c *gc.C, modelRulesErr error) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.modelIngressRules = firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR),
	}
	s.ensureMocksWithoutMachine(ctrl)

	modelRulesCalls := make(chan struct{}, 4)
	firstCall := true
	s.firewaller.EXPECT().ModelFirewallRules().AnyTimes().DoAndReturn(func() (firewall.IngressRules, error) {
		modelRulesCalls <- struct{}{}
		if firstCall {
			firstCall = false
			return nil, modelRulesErr
		}
		return s.modelIngressRules, nil
	})
	s.envModelFirewaller.EXPECT().ModelIngressRules(gomock.Any()).AnyTimes().DoAndReturn(func(arg0 context.ProviderCallContext) (firewall.IngressRules, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.envModelPorts, nil
	})
	s.envModelFirewaller.EXPECT().OpenModelPorts(gomock.Any(), gomock.Any()).AnyTimes().DoAndReturn(func(_ context.ProviderCallContext, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		add, _ := s.envModelPorts.Diff(rules)
		s.envModelPorts = append(s.envModelPorts, add...)
		return nil
	})

	m, _ := s.addMachine(ctrl)
	inst := s.startInstance(c, ctrl, m)
	inst.EXPECT().IngressRules(gomock.Any(), m.Tag().Id()).Return(nil, nil).AnyTimes()

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachine(c, m.Tag().Id())

	for i := 0; i < 2; i++ {
		select {
		case <-modelRulesCalls:
		case <-time.After(coretesting.LongWait):
			c.Fatalf("timed out waiting for model firewall rules call %d", i+1)
		}
	}

	s.waitForModelFlush(c)
	s.assertModelIngressRules(c, s.modelIngressRules)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestModelFlushRetriesOnParamsCodeNotFound(c *gc.C) {
	s.assertModelFlushRetriesOnParamsNotFound(c, &params.Error{Code: params.CodeNotFound, Message: "model not found"})
}

func (s *InstanceModeSuite) TestModelFlushRetriesOnErrorsNotFound(c *gc.C) {
	s.assertModelFlushRetriesOnParamsNotFound(c, errors.NotFoundf("model"))
}

func (s *InstanceModeSuite) TestNotExposedApplicationWithoutModelFirewaller(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	s.withModelFirewaller = false
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", false)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachineFlush(c)
}

func (s *InstanceModeSuite) TestExposedApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	s.mustClosePortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
	})

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestMultipleExposedApplications(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, _ := s.addUnit(c, ctrl, app1)
	s.startInstance(c, ctrl, m1)

	app2, _ := s.addApplication(ctrl, "mysql", true)
	u2, m2, _ := s.addUnit(c, ctrl, app2)
	s.startInstance(c, ctrl, m2)

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("3306/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	s.assertIngressRules(c, m2.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("3306/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.mustClosePortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("3306/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	s.assertIngressRules(c, m2.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestMachineWithoutInstanceId(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	// add a unit but don't start its instance yet.
	u1, m1, _ := s.addUnit(c, ctrl, app)

	// add another unit and start its instance, so that
	// we're sure the firewaller has seen the first instance.
	u2, m2, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.assertIngressRules(c, m2.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	s.startInstance(c, ctrl, m1)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("8080/tcp"),
	})
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestMachineWithOpenPortsBeforeProvisioned(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	inst := mocks.NewMockEnvironInstance(ctrl)
	var provisioned atomic.Bool
	var attempts atomic.Int32
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts.Add(1)
		if !provisioned.Load() {
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId, nil
	}).AnyTimes()

	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).AnyTimes()
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Machine is discovered before it has an instance ID. Opening a port
	// triggers the first flush and schedules the retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), nil)

	// Machine finishes provisioning.
	// Advancing the clock triggers the retry.
	provisioned.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// The machine is no longer pending. Clear any extra buffered startup flush
	// notification before verifying that advancing the clock does not retry it.
	select {
	case <-s.machineFlushed:
	default:
	}
	before := attempts.Load()
	clk.Advance(time.Hour)
	select {
	case <-s.machineFlushed:
		c.Fatal("machine was retried after a successful flush")
	case <-time.After(coretesting.ShortWait):
	}
	c.Check(attempts.Load(), gc.Equals, before)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMachineTransientInstanceAndSecurityGroupNotReady(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()

	inst := mocks.NewMockEnvironInstance(ctrl)
	var stage atomic.Int32
	notFoundCalled := make(chan struct{}, 1)

	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).DoAndReturn(func(_ context.ProviderCallContext, _ []instance.Id) ([]instances.Instance, error) {
		if stage.Load() == 0 {
			return nil, environs.ErrNoInstances
		}
		return []instances.Instance{inst}, nil
	}).AnyTimes()

	inst.EXPECT().IngressRules(gomock.Any(), m1.Tag().Id()).DoAndReturn(func(_ context.ProviderCallContext, machineId string) (firewall.IngressRules, error) {
		if stage.Load() < 2 {
			select {
			case notFoundCalled <- struct{}{}:
			default:
			}
			return nil, errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return append(firewall.IngressRules(nil), s.instancePorts[machineId]...), nil
	}).AnyTimes()

	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		if stage.Load() < 2 {
			select {
			case notFoundCalled <- struct{}{}:
			default:
			}
			return errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Discover the machine and unit before opening ports so we see a
	// single deterministic flush.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)

	// Stage 0: Instances() returns ErrNoInstances.
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), nil)

	// Stage 1: Instances() succeeds, OpenPorts() returns NotFound.
	stage.Store(1)
	s.advanceClock(c, clk, 5*time.Second)
	select {
	case <-notFoundCalled:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for OpenPorts NotFound")
	}
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), nil)

	// Stage 2: OpenPorts() succeeds after backoff (5s -> 10s).
	stage.Store(2)
	s.advanceClock(c, clk, 10*time.Second)
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestMachineRemovedWhilePendingRetry(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app1)

	var attempts1 atomic.Int32
	var removed atomic.Bool
	var calledAfterRemoval atomic.Bool
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts1.Add(1)
		if removed.Load() {
			calledAfterRemoval.Store(true)
		}
		return "", errors.NotProvisionedf("not provisioned")
	}).AnyTimes()

	// Discover machine 1 and open its port to schedule a retry at +5s.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(1))

	// Move two seconds forward, then discover machine 2 so its retry deadline
	// is later than machine 1's.
	s.advanceClock(c, clk, 2*time.Second)

	app2, _ := s.addApplication(ctrl, "other", true)
	u2, m2, _ := s.addUnit(c, ctrl, app2)

	var attempts2 atomic.Int32
	m2.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts2.Add(1)
		return instance.Id(""), errors.NotProvisionedf("not provisioned")
	}).AnyTimes()

	s.machinesCh <- []string{m2.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts2.Load(), gc.Equals, int32(1))

	// At +5s machine 1 retries; machine 2 is due at +7s.
	s.advanceClock(c, clk, 3*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(2))
	c.Check(attempts2.Load(), gc.Equals, int32(1))

	// Remove machine 1 while it is pending its next retry at +15s.
	s.mu.Lock()
	s.deadMachines.Add(m1.Tag().Id())
	s.mu.Unlock()
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	removed.Store(true)
	attemptsAfterRemoval := attempts1.Load()

	// At +7s machine 2 retries and schedules its next retry at +17s.
	s.advanceClock(c, clk, 2*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, attemptsAfterRemoval)
	c.Check(attempts2.Load(), gc.Equals, int32(2))

	// Advance past machine 1's would-be retry at +15s to machine 2's retry at
	// +17s. Observing machine 2's retry proves the +15s pass completed, so the
	// removed machine must not have been retried.
	s.advanceClock(c, clk, 10*time.Second)
	s.waitForAttempts(c, attempts2.Load, 3)
	c.Check(attempts1.Load(), gc.Equals, attemptsAfterRemoval)
	c.Check(calledAfterRemoval.Load(), jc.IsFalse)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMachineRemovedServerSideWhilePendingRetry(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	m1.EXPECT().InstanceId().Return(instance.Id(""), errors.NotProvisionedf("not provisioned")).AnyTimes()

	// Discover the machine and open a port to schedule a retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)

	// Simulate the machine being removed from the model before the machines
	// watcher delivers the change.
	s.mu.Lock()
	s.removedMachines.Add(m1.Tag().Id())
	s.mu.Unlock()

	// The retry tick sees NotFound and must not fail the worker.
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestFlushUnitsIgnoresMachineRemovedServerSide(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, unitsCh1 := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m1)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	u2, m2, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m2.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Simulate m1 being removed from the model before the machines watcher
	// delivers the change.
	s.mu.Lock()
	s.removedMachines.Add(m1.Tag().Id())
	s.mu.Unlock()

	// Removing u1 drives unitsChanged -> flushUnits -> flushMachine(m1),
	// which returns errMachineGone. flushUnits must swallow it and keep the
	// worker alive.
	u1.EXPECT().Life().Return(life.Dead)
	unitsCh1 <- []string{u1.Tag().Id()}
	s.waitForMachineFlush(c)

	// Confirm the worker continues handling events for remaining machines.
	s.mustClosePortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.assertIngressRules(c, m2.Tag().Id(), nil)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestFlushUnitsClearsPendingMachineRemovedServerSide(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, unitsCh1 := s.addUnit(c, ctrl, app)

	m1.EXPECT().InstanceId().Return(instance.Id(""), errors.NotProvisionedf("not provisioned")).AnyTimes()

	// Discover the machine and open a port to schedule a pending retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)

	// Simulate m1 being removed server-side before the machines watcher
	// delivers the change.
	s.mu.Lock()
	s.removedMachines.Add(m1.Tag().Id())
	s.mu.Unlock()

	// Removing u1 drives unitsChanged -> flushUnits -> flushMachine(m1),
	// which hits errMachineGone. flushUnits must clear m1 from
	// pendingMachines and stop the retry timer.
	u1.EXPECT().Life().Return(life.Dead)
	unitsCh1 <- []string{u1.Tag().Id()}
	s.waitForMachineFlush(c)
	select {
	case <-s.machineFlushed:
	default:
	}

	clk.Advance(time.Hour)
	select {
	case <-s.machineFlushed:
		c.Fatal("removed pending machine was retried after flushUnits")
	case <-time.After(coretesting.ShortWait):
	}
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestOpenedPortsChangedClearsPendingMachineRemovedServerSide(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	var gone atomic.Bool
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		if gone.Load() {
			return instance.Id(""), errors.NotFoundf("machine not found")
		}
		return instance.Id(""), errors.NotProvisionedf("not provisioned")
	}).AnyTimes()

	// Discover the machine and open a port to schedule a pending retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)

	// Simulate m1 being removed mid-flush so openedPortsChanged invokes
	// flushMachine and receives errMachineGone. openedPortsChanged must clear
	// m1 from pendingMachines and stop the retry timer.
	gone.Store(true)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.waitForMachineFlush(c)
	select {
	case <-s.machineFlushed:
	default:
	}

	clk.Advance(time.Hour)
	select {
	case <-s.machineFlushed:
		c.Fatal("removed pending machine was retried after openedPortsChanged")
	case <-time.After(coretesting.ShortWait):
	}
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestRetryTimerStoppedOnWorkerStop(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)
	m1.EXPECT().InstanceId().Return(instance.Id(""), errors.NotProvisionedf("not provisioned")).AnyTimes()

	// Schedule a retry, leaving a timer armed.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)

	// Kill the worker with the machine still pending.
	err := workertest.CheckKill(c, fw)
	c.Assert(err, jc.ErrorIsNil)

	// The retry timer must have been stopped on teardown.
	err = clk.WaitAdvance(30*time.Second, coretesting.ShortWait, 1)
	c.Assert(err, gc.NotNil)
}

func (s *InstanceModeSuite) TestMachinePendingRetryBackoff(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	var attempts atomic.Int32
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts.Add(1)
		return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
	}).AnyTimes()

	// Machine discovery registers the unit without opening any ports, so
	// only the subsequent port open triggers a flush and schedules the
	// first retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(1))

	// Retry 1 at +5s -> doubles delay to 10s (next retry at +15s).
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(2))

	// Retry 2 at +15s (+10s) -> doubles delay to 20s (next retry at +35s).
	s.advanceClock(c, clk, 10*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(3))

	// Retry 3 at +35s (+20s) -> doubles delay to 40s (next retry at +75s).
	s.advanceClock(c, clk, 20*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(4))

	// Retry 4 at +75s (+40s) -> caps delay at 1m (next retry at +135s).
	s.advanceClock(c, clk, 40*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(5))

	// Retry 5 at +135s (+1m) -> stays capped at 1m (next retry at +195s).
	s.advanceClock(c, clk, time.Minute)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(6))

	// Advance 20 minutes; retries continue indefinitely at the 1m max interval.
	s.advanceClock(c, clk, 20*time.Minute)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(7))

	// Another 1m triggers another retry.
	s.advanceClock(c, clk, time.Minute)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(8))
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMachinePendingRetryDebouncesEarlyDeferral(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	inst := mocks.NewMockEnvironInstance(ctrl)
	var provisioned atomic.Bool
	var attempts atomic.Int32
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts.Add(1)
		if !provisioned.Load() {
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId, nil
	}).AnyTimes()
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).AnyTimes()
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Discover the machine and open a port to schedule the first retry at +5s
	// with an initial 5s delay.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(1))

	// Advance 2s (before the +5s deadline) and trigger a second deferral via a
	// port change. scheduleMachineRetry must debounce this so nextRetry stays
	// at +5s and delay remains 5s.
	s.advanceClock(c, clk, 2*time.Second)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("443/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(2))

	// Advancing the remaining 3s to +5s triggers the scheduled retry, proving
	// nextRetry was not pushed out by the early deferral. This retry fails and
	// doubles the delay from 5s to 10s (next retry at +15s).
	s.advanceClock(c, clk, 3*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(3))

	// Provision the machine, then advance 5s to +10s: nothing should fire yet,
	// confirming the delay doubled to 10s rather than resetting to 5s.
	provisioned.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	select {
	case <-s.machineFlushed:
		c.Fatal("machine was retried before the 10s backoff elapsed")
	case <-time.After(coretesting.ShortWait):
	}
	c.Check(attempts.Load(), gc.Equals, int32(3))

	// Advancing another 5s to +15s fires the retry and applies both ports,
	// proving the early deferral did not double the delay to 20s.
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts.Load(), gc.Equals, int32(4))
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("443/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMachineMultiplePendingRetryBackoff(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app1)

	instId1 := instance.Id("inst-" + m1.Tag().Id())
	inst1 := mocks.NewMockEnvironInstance(ctrl)
	var attempts1 atomic.Int32
	var provisioned1 atomic.Bool
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts1.Add(1)
		if !provisioned1.Load() {
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId1, nil
	}).AnyTimes()
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId1}).DoAndReturn(func(_ context.ProviderCallContext, _ []instance.Id) ([]instances.Instance, error) {
		if !provisioned1.Load() {
			return nil, environs.ErrNoInstances
		}
		return []instances.Instance{inst1}, nil
	}).AnyTimes()
	s.expectInstanceIngressRules(inst1, m1.Tag().Id()).AnyTimes()
	inst1.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Discover machine 1 and open its port; this schedules its first retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(1))

	// Discover machine 2 two seconds later so its retry deadline is later
	// than machine 1's.
	s.advanceClock(c, clk, 2*time.Second)

	app2, _ := s.addApplication(ctrl, "other", true)
	u2, m2, _ := s.addUnit(c, ctrl, app2)

	var attempts2 atomic.Int32
	m2.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts2.Add(1)
		return "", errors.NotProvisionedf("machine %s not provisioned", m2.Tag().Id())
	}).AnyTimes()

	s.machinesCh <- []string{m2.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	c.Check(attempts2.Load(), gc.Equals, int32(1))

	// At +5s only machine 1 is due; machine 2 is due at +7s.
	s.advanceClock(c, clk, 3*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(2))
	c.Check(attempts2.Load(), gc.Equals, int32(1))

	// At +7s machine 2 is due.
	s.advanceClock(c, clk, 2*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(2))
	c.Check(attempts2.Load(), gc.Equals, int32(2))

	// Machine 1 becomes ready and is flushed successfully at +15s.
	provisioned1.Store(true)
	s.advanceClock(c, clk, 8*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(3))
	c.Check(attempts2.Load(), gc.Equals, int32(2))
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Machine 1 has left the pending set; only machine 2 is retried.
	s.advanceClock(c, clk, 2*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(3))
	c.Check(attempts2.Load(), gc.Equals, int32(3))

	s.advanceClock(c, clk, 30*time.Second)
	s.waitForMachineFlush(c)
	c.Check(attempts1.Load(), gc.Equals, int32(3))
	c.Check(attempts2.Load(), gc.Equals, int32(4))
}

func (s *InstanceModeSuite) TestMachinePartialFlushDoesNotReopenOnRetry(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()
	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).AnyTimes()

	var openCalls atomic.Int32
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		openCalls.Add(1)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	var closeCalls atomic.Int32
	closeDeferred := make(chan struct{}, 1)
	inst.EXPECT().ClosePorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		if closeCalls.Add(1) == 1 {
			closeDeferred <- struct{}{}
			return errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = closePorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Start machine and open initial port 80/tcp.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	c.Check(openCalls.Load(), gc.Equals, int32(1))

	// Simultaneously open 443/tcp and close 80/tcp in a single flush.
	// OpenPorts succeeds, while ClosePorts returns NotFound and defers.
	s.mu.Lock()
	s.unitPortRanges.Close(allEndpoints, network.MustParsePortRange("80/tcp"))
	s.unitPortRanges.Open(allEndpoints, network.MustParsePortRange("443/tcp"))
	op := newUnitPortRangesCommit(s.unitPortRanges, u1.Tag().Id())
	modified, err := op.Commit()
	s.mu.Unlock()
	c.Assert(err, jc.ErrorIsNil)
	c.Assert(modified, jc.IsTrue)
	s.openedPortsCh <- []string{m1.Tag().Id()}

	select {
	case <-closeDeferred:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for ClosePorts deferral")
	}
	s.waitForMachineFlush(c)

	// Advancing the clock retries ClosePorts without re-issuing OpenPorts.
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("443/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	c.Check(openCalls.Load(), gc.Equals, int32(2))
	c.Check(closeCalls.Load(), gc.Equals, int32(2))
}

func (s *InstanceModeSuite) TestMachineFlushTransientInstanceResponsesErrPartialInstances(c *gc.C) {
	s.testMachineFlushTransientInstanceResponse(c, nil, environs.ErrPartialInstances)
}

func (s *InstanceModeSuite) TestMachineFlushTransientInstanceResponsesNotFound(c *gc.C) {
	s.testMachineFlushTransientInstanceResponse(c, nil, errors.NotFoundf("instance not found"))
}

func (s *InstanceModeSuite) TestMachineFlushTransientInstanceResponsesEmptySlice(c *gc.C) {
	s.testMachineFlushTransientInstanceResponse(c, []instances.Instance{}, nil)
}

func (s *InstanceModeSuite) TestMachineFlushTransientInstanceResponsesNilElement(c *gc.C) {
	s.testMachineFlushTransientInstanceResponse(c, []instances.Instance{nil}, nil)
}

func (s *InstanceModeSuite) testMachineFlushTransientInstanceResponse(c *gc.C, insts []instances.Instance, instErr error) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()

	inst := mocks.NewMockEnvironInstance(ctrl)
	var ready atomic.Bool
	deferred := make(chan struct{}, 1)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).DoAndReturn(func(_ context.ProviderCallContext, _ []instance.Id) ([]instances.Instance, error) {
		if !ready.Load() {
			select {
			case deferred <- struct{}{}:
			default:
			}
			return insts, instErr
		}
		return []instances.Instance{inst}, nil
	}).AnyTimes()

	s.expectInstanceIngressRules(inst, m1.Tag().Id()).AnyTimes()
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	select {
	case <-deferred:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for deferred Instances call")
	}
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), nil)

	ready.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestReconcileInstanceIngressRulesNotFound(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, unitsCh := s.addUnit(c, ctrl, app)
	// Drain the initial empty units event so startMachine registers u1 before
	// reconcileInstances runs, avoiding an asynchronous unit event racing with
	// ready.Store(true).
	<-unitsCh

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})

	// Seed a stale provider-side rule that Juju does not want, to verify that
	// retrying a reconcile deferral still closes unwanted provider rules.
	staleRule := firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR)
	s.mu.Lock()
	s.instancePorts[m1.Tag().Id()] = firewall.IngressRules{staleRule}
	s.mu.Unlock()

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()

	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()

	var ready atomic.Bool
	var ingressRulesCalls atomic.Int32
	ingressRulesCalled := make(chan struct{}, 1)
	inst.EXPECT().IngressRules(gomock.Any(), m1.Tag().Id()).DoAndReturn(func(_ context.ProviderCallContext, _ string) (firewall.IngressRules, error) {
		ingressRulesCalls.Add(1)
		select {
		case ingressRulesCalled <- struct{}{}:
		default:
		}
		if !ready.Load() {
			return nil, errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return append(firewall.IngressRules(nil), s.instancePorts[m1.Tag().Id()]...), nil
	}).AnyTimes()

	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		if !ready.Load() {
			return errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	inst.EXPECT().ClosePorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		if !ready.Load() {
			return errors.NotFoundf("security group not ready")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = closePorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()

	// Replace the initial machines event so both machine-0 and machine-1 are
	// present when reconcileInstances() runs on startup.
	<-s.machinesCh
	s.machinesCh <- []string{"0", m1.Tag().Id()}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	select {
	case <-ingressRulesCalled:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for reconcileInstances IngressRules call")
	}

	// Wait for the worker loop to finish reconcileInstances (including
	// scheduleMachineRetry) before advancing the clock.
	s.syncLoop(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{staleRule})

	// The scheduled retry re-runs reconciliation once the security group is
	// ready, opening 17070/tcp and closing the stale 80/tcp rule.
	ready.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	c.Check(ingressRulesCalls.Load() >= 2, jc.IsTrue)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestReconcileInstanceNotProvisionedWithEmptyWantClosesStaleRules(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	// Machine 1 has no units or wanted ports, but has a stale provider rule.
	m1, _ := s.addMachine(ctrl)
	staleRule := firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR)
	s.mu.Lock()
	s.instancePorts[m1.Tag().Id()] = firewall.IngressRules{staleRule}
	s.mu.Unlock()

	instId := instance.Id("inst-" + m1.Tag().Id())
	var provisioned atomic.Bool
	deferred := make(chan struct{}, 1)
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		if !provisioned.Load() {
			select {
			case deferred <- struct{}{}:
			default:
			}
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId, nil
	}).AnyTimes()

	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).Times(1)
	inst.EXPECT().ClosePorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = closePorts(s.instancePorts[machineId], rules)
		return nil
	}).Times(1)

	<-s.machinesCh
	s.machinesCh <- []string{"0", m1.Tag().Id()}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	select {
	case <-deferred:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for reconcileInstances InstanceId deferral")
	}
	s.syncLoop(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{staleRule})

	// Once provisioned, retry must run reconcileMachine (not skip as empty
	// diff) and close the stale rule.
	provisioned.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), nil)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestReconcileInstanceDeferredThenEarlyWatcherFlushStillReconciles(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, unitsCh := s.addUnit(c, ctrl, app)
	<-unitsCh

	staleRule := firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR)
	s.mu.Lock()
	s.instancePorts[m1.Tag().Id()] = firewall.IngressRules{staleRule}
	s.mu.Unlock()

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()

	var ready atomic.Bool
	deferred := make(chan struct{}, 1)
	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).DoAndReturn(func(_ context.ProviderCallContext, _ []instance.Id) ([]instances.Instance, error) {
		if !ready.Load() {
			select {
			case deferred <- struct{}{}:
			default:
			}
			return nil, environs.ErrNoInstances
		}
		return []instances.Instance{inst}, nil
	}).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).Times(1)
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).Times(1)
	inst.EXPECT().ClosePorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = closePorts(s.instancePorts[machineId], rules)
		return nil
	}).Times(1)

	<-s.machinesCh
	s.machinesCh <- []string{"0", m1.Tag().Id()}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	select {
	case <-deferred:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for reconcileInstances Instances deferral")
	}
	s.syncLoop(c)

	// Before the 5s retry timer fires, the instance becomes ready and a watcher
	// port-open event triggers flushMachine. flushMachine must still run the
	// reconcile path so the stale rule is closed alongside opening 17070/tcp.
	ready.Store(true)
	s.advanceClock(c, clk, time.Second)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestReconcileInstanceClearsPendingRetryForNonFirewallerInstance(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	m1, _ := s.addMachine(ctrl)

	instId := instance.Id("inst-" + m1.Tag().Id())
	var provisioned atomic.Bool
	var attempts atomic.Int32
	deferred := make(chan struct{}, 1)
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		attempts.Add(1)
		if !provisioned.Load() {
			select {
			case deferred <- struct{}{}:
			default:
			}
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId, nil
	}).AnyTimes()
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{nonFirewallerInstance{}}, nil).AnyTimes()

	<-s.machinesCh
	s.machinesCh <- []string{"0", m1.Tag().Id()}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	select {
	case <-deferred:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for reconcileInstances InstanceId deferral")
	}
	s.syncLoop(c)

	// Provision as a non-firewaller instance and trigger the retry; pending
	// state must be cleared and no further retries scheduled.
	provisioned.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	s.waitForMachineFlush(c)

	before := attempts.Load()
	clk.Advance(time.Hour)
	select {
	case <-s.machineFlushed:
		c.Fatal("non-firewaller machine was retried after reconciliation")
	case <-time.After(coretesting.ShortWait):
	}
	c.Check(attempts.Load(), gc.Equals, before)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestReconcileInstanceMachineRemovedServerSideDuringReconcile(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	m1, _ := s.addMachine(ctrl)
	instanceIdCalled := make(chan struct{})
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		close(instanceIdCalled)
		return instance.Id(""), &params.Error{
			Code:    params.CodeNotFound,
			Message: "machine not found",
		}
	}).Times(1)

	<-s.machinesCh
	s.machinesCh <- []string{"0", m1.Tag().Id()}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	select {
	case <-instanceIdCalled:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for reconcileInstances InstanceId call")
	}
	s.syncLoop(c)
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMachineRetryNonRetryableOpenPortsErrorFailsWorker(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	clk := testclock.NewClock(time.Now())
	s.clock = clk
	s.AddCleanup(func(*gc.C) { s.clock = nil })
	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	inst := mocks.NewMockEnvironInstance(ctrl)
	var provisioned atomic.Bool
	m1.EXPECT().InstanceId().DoAndReturn(func() (instance.Id, error) {
		if !provisioned.Load() {
			return "", errors.NotProvisionedf("machine %s not provisioned", m1.Tag().Id())
		}
		return instId, nil
	}).AnyTimes()

	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.expectInstanceIngressRules(inst, m1.Tag().Id()).AnyTimes()
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).Return(errors.New("open ports boom"))

	// Discover the machine, then open a port to schedule a retry.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	s.waitForMachineFlush(c)

	// Provision the machine and trigger the retry; the non-retryable OpenPorts
	// error must fail the worker rather than being swallowed.
	provisioned.Store(true)
	s.advanceClock(c, clk, 5*time.Second)
	err := workertest.CheckKilled(c, fw)
	c.Assert(err, gc.ErrorMatches, ".*open ports boom")
}

func (s *InstanceModeSuite) TestMachineRetryNonRetryableClosePortsErrorFailsWorker(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()

	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	inst.EXPECT().OpenPorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.instancePorts[machineId] = openPorts(s.instancePorts[machineId], rules)
		return nil
	}).AnyTimes()
	inst.EXPECT().ClosePorts(gomock.Any(), m1.Tag().Id(), gomock.Any()).Return(errors.New("close ports boom"))

	// Discover the machine and open a port.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing the port fails with a non-retryable error and stops the worker.
	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	err := workertest.CheckKilled(c, fw)
	c.Assert(err, gc.ErrorMatches, "close ports boom")
}

func (s *InstanceModeSuite) TestMachineInstanceIdErrorFailsWorker(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	m1.EXPECT().InstanceId().Return(instance.Id(""), errors.New("instance id boom")).AnyTimes()

	// Discover the machine, then open a port to trigger the failing lookup.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	err := workertest.CheckKilled(c, fw)
	c.Assert(err, gc.ErrorMatches, "instance id boom")
}

func (s *InstanceModeSuite) TestMachineInstancesErrorFailsWorker(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m1.Tag().Id())
	m1.EXPECT().InstanceId().Return(instId, nil).AnyTimes()
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return(nil, errors.New("instances boom")).AnyTimes()

	// Discover the machine, then open a port to trigger the failing lookup.
	s.machinesCh <- []string{m1.Tag().Id()}
	s.waitForMachineFlush(c)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})
	err := workertest.CheckKilled(c, fw)
	c.Assert(err, gc.ErrorMatches, "instances boom")
}

// nonFirewallerInstance implements instances.Instance without implementing
// instances.InstanceFirewaller.
type nonFirewallerInstance struct {
	instances.Instance
}

func (s *InstanceModeSuite) TestReconcileInstancesSkipsNonFirewallerInstance(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.withModelFirewaller = false
	s.ensureMocksWithoutMachine(ctrl)

	m2, _ := s.addMachine(ctrl)
	instId2 := instance.Id("inst-" + m2.Tag().Id())
	m2.EXPECT().InstanceId().Return(instId2, nil).AnyTimes()
	inst2 := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId2}).Return([]instances.Instance{inst2}, nil).AnyTimes()

	reconciledM2 := make(chan struct{}, 1)
	inst2.EXPECT().IngressRules(gomock.Any(), m2.Tag().Id()).DoAndReturn(func(_ context.ProviderCallContext, _ string) (firewall.IngressRules, error) {
		reconciledM2 <- struct{}{}
		return nil, nil
	}).Times(1)

	// Add several non-firewaller machines so that the pre-PR early return is
	// likely to be exercised regardless of map iteration order.
	machineIDs := []string{m2.Tag().Id()}
	for i := 0; i < 8; i++ {
		m, _ := s.addMachine(ctrl)
		instId := instance.Id("inst-" + m.Tag().Id())
		m.EXPECT().InstanceId().Return(instId, nil).AnyTimes()
		s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{nonFirewallerInstance{}}, nil).AnyTimes()
		machineIDs = append(machineIDs, m.Tag().Id())
	}

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.machinesCh <- machineIDs
	select {
	case <-reconciledM2:
	case <-time.After(coretesting.LongWait):
		c.Fatal("timed out waiting for reconcileInstances to reconcile machine-0 after skipping non-firewaller instance")
	}
	workertest.CheckAlive(c, fw)
}

func (s *InstanceModeSuite) TestMultipleUnits(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m1)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	u2, m2, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.mustClosePortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), nil)
	s.assertIngressRules(c, m1.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestStartWithState(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	// Nothing open without firewaller.
	s.assertIngressRules(c, m.Tag().Id(), nil)

	// Starting the firewaller opens the ports.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestStartWithPartialState(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	app, _ := s.addApplication(ctrl, "wordpress", true)

	// Starting the firewaller, no open ports.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.assertIngressRules(c, "1", nil)

	// Complete steps to open port.
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)
	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestStartWithUnexposedApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	app, appCh := s.addApplication(ctrl, "wordpress", false)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Starting the firewaller, no open ports.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.assertIngressRules(c, m.Tag().Id(), nil)

	// Expose service.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestStartMachineWithManualMachine(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Wait for controller (started by setUpTest)
	s.waitForMachine(c, "0")

	m, _ := s.addModelMachine(ctrl, true)
	s.machinesCh <- []string{m.Tag().Id()}

	select {
	case tag := <-s.watchingMachine:
		c.Fatalf("shouldn't be watching manual machine %v", tag)
	case <-time.After(coretesting.ShortWait):
	}

	m, _ = s.addMachine(ctrl)
	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachine(c, m.Tag().Id())
}

func (s *InstanceModeSuite) addMachineUnitAndEnsureMocks(c *gc.C, ctrl *gomock.Controller) *mocks.MockMachine {
	// Create a new machine.
	id := strconv.Itoa(s.nextMachineId)
	s.nextMachineId++

	m := mocks.NewMockMachine(ctrl)
	tag := names.NewMachineTag(id)
	s.firewaller.EXPECT().Machine(tag).Return(m, nil).MinTimes(1)
	m.EXPECT().Tag().Return(tag).MinTimes(1)
	m.EXPECT().Life().DoAndReturn(func() life.Value {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.deadMachines.Contains(id) {
			return life.Dead
		}
		return life.Alive
	}).MinTimes(1)
	m.EXPECT().IsManual().Return(false, nil).MinTimes(1)

	// Create an app.
	app, _ := s.addApplication(ctrl, "wordpress", false)

	unitId := s.nextUnitId[app.Name()]
	s.nextUnitId[app.Name()] = unitId + 1
	unitTag := names.NewUnitTag(fmt.Sprintf("%s/%d", app.Name(), unitId))

	// Create a unit.
	u := mocks.NewMockUnit(ctrl)
	s.firewaller.EXPECT().Unit(unitTag).Return(u, nil).Times(1)
	u.EXPECT().Life().Return(life.Alive)
	u.EXPECT().Tag().Return(unitTag).Times(1)
	u.EXPECT().Application().Return(app, nil).Times(1)
	u.EXPECT().AssignedMachine().Return(m.Tag(), nil).Times(1)

	// Add the unit to the machine.
	m.EXPECT().OpenedMachinePortRanges().DoAndReturn(func() (map[names.UnitTag]network.GroupedPortRanges, map[names.UnitTag]network.GroupedPortRanges, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.Logf("get OpenedMachinePortRanges for %q: %v", m.Tag().Id(), s.unitPortRanges.ByUnitEndpoint())
		opened := map[names.UnitTag]network.GroupedPortRanges{}
		if r, ok := s.unitPortRanges.ByUnitEndpoint()[unitTag.Id()]; ok {
			opened[unitTag] = r
		}
		return nil, opened, nil
	}).Times(1)
	s.firewaller.EXPECT().ModelFirewallRules().MinTimes(1).DoAndReturn(func() (firewall.IngressRules, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.modelIngressRules, nil
	})
	s.envModelFirewaller.EXPECT().ModelIngressRules(gomock.Any()).MinTimes(1).DoAndReturn(func(arg0 context.ProviderCallContext) (firewall.IngressRules, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.envModelPorts, nil
	})
	s.envModelFirewaller.EXPECT().OpenModelPorts(gomock.Any(), gomock.Any()).MinTimes(1).DoAndReturn(func(_ context.ProviderCallContext, rules firewall.IngressRules) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		add, _ := s.envModelPorts.Diff(rules)
		s.envModelPorts = append(s.envModelPorts, add...)
		return nil
	})

	// Added machine watches units.
	unitsCh := make(chan []string, 5)
	unitWatch := watchertest.NewMockStringsWatcher(unitsCh)
	m.EXPECT().WatchUnits().Return(unitWatch, nil).Times(1)
	// Initial event.
	unitsCh <- []string{unitTag.Id()}

	instId := instance.Id("inst-" + m.Tag().Id())
	m.EXPECT().InstanceId().Return(instId, nil).Times(1)

	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).Times(1)
	inst.EXPECT().IngressRules(gomock.Any(), m.Tag().Id()).Return(nil, nil).Times(1)

	// Add a machine.
	s.machinesCh <- []string{tag.Id()}

	return m
}

func (s *InstanceModeSuite) TestSetClearExposedApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, appCh := s.addApplication(ctrl, "wordpress", false)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)
	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	// Not exposed application, so no open port.
	s.assertIngressRules(c, m.Tag().Id(), nil)

	// Expose service.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	appCh <- struct{}{}

	rules := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m.Tag().Id(), rules)

	// ClearExposed closes the ports again.
	app.EXPECT().ExposeInfo().Return(false, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestRemoveUnit(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m1)

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	u2, m2, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
	s.assertIngressRules(c, m2.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Remove unit.
	u1.EXPECT().Life().Return(life.Dead)
	unitsCh <- []string{u1.Tag().Id()}

	s.assertIngressRules(c, m1.Tag().Id(), nil)
	s.assertIngressRules(c, m2.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestControllerUnit(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "controller", true)
	u1, m1, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m1)

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("17070/tcp"),
	})

	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Remove unit.
	removed1 := make(chan bool)
	u1.EXPECT().Life().DoAndReturn(func() life.Value {
		close(removed1)
		return life.Dead
	})
	unitsCh <- []string{u1.Tag().Id()}

	select {
	case <-removed1:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for unit removal")
	}

	// Ingress rules remain.
	s.assertIngressRules(c, m1.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("17070/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *InstanceModeSuite) TestRemoveApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	rules1 := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m.Tag().Id(), rules1)

	// Remove application.
	u.EXPECT().Life().Return(life.Dead)
	unitsCh <- []string{u.Tag().Id()}

	app.EXPECT().ExposeInfo().Return(false, nil, errors.NotFoundf(app.Name())).MaxTimes(1)
	appCh <- struct{}{}

	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestRemoveMultipleApplications(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, appCh1 := s.addApplication(ctrl, "wordpress", true)
	u1, m1, unitsCh1 := s.addUnit(c, ctrl, app1)
	s.startInstance(c, ctrl, m1)
	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	app2, appCh2 := s.addApplication(ctrl, "mysql", true)
	u2, m2, unitsCh2 := s.addUnit(c, ctrl, app2)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("3306/tcp"),
	})

	rules1 := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m1.Tag().Id(), rules1)
	rules2 := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("3306/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m2.Tag().Id(), rules2)

	// Remove applications.
	u1.EXPECT().Life().Return(life.Dead)
	unitsCh1 <- []string{u1.Tag().Id()}

	removed1 := make(chan bool)
	app1.EXPECT().ExposeInfo().DoAndReturn(func() (bool, map[string]params.ExposedEndpoint, error) {
		defer close(removed1)
		return false, nil, errors.NotFoundf(app1.Name())
	})
	appCh1 <- struct{}{}

	u2.EXPECT().Life().Return(life.Dead)
	unitsCh2 <- []string{u2.Tag().Id()}

	app2.EXPECT().ExposeInfo().Return(false, nil, errors.NotFoundf(app1.Name())).MaxTimes(1)
	appCh2 <- struct{}{}

	s.assertIngressRules(c, m1.Tag().Id(), nil)
	s.assertIngressRules(c, m2.Tag().Id(), nil)

	select {
	case <-removed1:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for app1 removal")
	}
	s.waitForMachineFlush(c)
}

func (s *InstanceModeSuite) TestDeadMachine(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	rules1 := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m.Tag().Id(), rules1)

	// Remove unit and application, also tested without. Has no effect.
	u.EXPECT().Life().Return(life.Dead).AnyTimes()
	unitsCh <- []string{u.Tag().Id()}

	app.EXPECT().ExposeInfo().Return(false, nil, errors.NotFoundf(app.Name())).AnyTimes()
	appCh <- struct{}{}
	s.waitForMachineFlush(c)

	// Kill machine.
	s.mu.Lock()
	s.deadMachines.Add(m.Tag().Id())
	s.mu.Unlock()
	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachineFlush(c)

	s.assertIngressRules(c, m.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestRemoveMachine(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)
	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	rules1 := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertIngressRules(c, m.Tag().Id(), rules1)

	// Kill machine.
	s.deadMachines.Add(m.Tag().Id())
	s.machinesCh <- []string{m.Tag().Id()}
	s.waitForMachineFlush(c)

	// TODO (manadart 2019-02-01): This fails intermittently with a "not found"
	// error for the machine. This is not a huge problem in production, as the
	// worker will restart and proceed happily thereafter.
	// That error is detected here for expediency, but the ideal mitigation is
	// a refactoring of the worker logic as per LP:1814277.
	fw.Kill()
	err := fw.Wait()
	c.Assert(err == nil || params.IsCodeNotFound(err), jc.IsTrue)
}

func (s *InstanceModeSuite) TestStartWithStateOpenPortsBroken(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)

	instId := instance.Id("inst-" + m.Tag().Id())
	m.EXPECT().InstanceId().Return(instId, nil).AnyTimes()
	inst := mocks.NewMockEnvironInstance(ctrl)
	s.envInstances.EXPECT().Instances(gomock.Any(), []instance.Id{instId}).Return([]instances.Instance{inst}, nil).AnyTimes()
	s.machinesCh <- []string{m.Tag().Id()}

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	called := make(chan bool)
	inst.EXPECT().OpenPorts(gomock.Any(), m.Tag().Id(), gomock.Any()).DoAndReturn(func(_ context.ProviderCallContext, machineId string, rules firewall.IngressRules) error {
		defer close(called)
		return errors.New("open ports is broken")
	})
	s.openedPortsCh <- []string{m.Tag().Id()}

	// Nothing open without firewaller.
	s.assertIngressRules(c, m.Tag().Id(), nil)

	// Starting the firewaller should attempt to open the ports,
	// and fail due to the method being broken.
	// Starting the firewaller opens the ports.
	fw := s.newFirewaller(c)
	defer workertest.DirtyKill(c, fw)

	errc := make(chan error, 1)
	go func() { errc <- fw.Wait() }()
	select {
	case err := <-errc:
		c.Assert(err, gc.ErrorMatches, "open ports is broken")
	case <-time.After(coretesting.LongWait):
		fw.Kill()
		fw.Wait()
		c.Fatal("timed out waiting for firewaller to stop")
	}
}

func (s *InstanceModeSuite) TestDefaultModelFirewall(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.modelIngressRules = firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("17070"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
	}

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.waitForModelFlush(c)
	s.assertModelIngressRules(c, s.modelIngressRules)
}

func (s *InstanceModeSuite) TestShouldSkipFlushModelWhenNoMachines(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocksWithoutMachine(ctrl)

	fw := s.newFirewaller(c)
	workertest.CleanKill(c, fw)
}

func (s *InstanceModeSuite) TestConfigureModelFirewall(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.modelIngressRules = firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("17070"), firewall.AllNetworksIPV4CIDR),
	}

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.assertModelIngressRules(c, s.modelIngressRules)

	s.modelIngressRules = append(s.modelIngressRules,
		firewall.NewIngressRule(network.MustParsePortRange("666"), "192.168.0.0/24"))

	s.modelFwRulesCh <- struct{}{}

	s.assertModelIngressRules(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("666"), "192.168.0.0/24"),
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
		firewall.NewIngressRule(network.MustParsePortRange(strconv.Itoa(17070)), "0.0.0.0/0"),
	})
}

func (s *InstanceModeSuite) TestConfigureModelFirewallIpV4Only(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.withIpv6 = false
	s.modelIngressRules = firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("17070"), firewall.AllNetworksIPV4CIDR, firewall.AllNetworksIPV6CIDR),
	}

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	want := firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("22"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("17070"), firewall.AllNetworksIPV4CIDR),
	}
	s.assertModelIngressRules(c, want)
}

func (s *InstanceModeSuite) setupRemoteRelationRequirerRoleConsumingSide(c *gc.C) (chan []string, *macaroon.Macaroon) {
	mac, err := apitesting.NewMacaroon("id")
	c.Assert(err, jc.ErrorIsNil)
	s.remoteRelations.EXPECT().Relations([]string{"wordpress:db remote-mysql:server"}).Return(
		[]params.RemoteRelationResult{{
			Result: &params.RemoteRelation{
				Life:            "alive",
				Suspended:       false,
				Id:              666,
				Key:             "wordpress:db remote-mysql:server",
				ApplicationName: "wordpress",
				Endpoint: params.RemoteEndpoint{
					Role: "requirer",
				},
				UnitCount:             2,
				RemoteApplicationName: "remote-mysql",
				RemoteEndpointName:    "server",
				SourceModelUUID:       coretesting.ModelTag.Id(),
			},
		}}, nil).MinTimes(1)
	s.remoteRelations.EXPECT().RemoteApplications([]string{"remote-mysql"}).Return(
		[]params.RemoteApplicationResult{{
			Result: &params.RemoteApplication{
				Name:            "remote-mysql",
				OfferUUID:       "offer-uuid",
				Life:            "alive",
				Status:          "active",
				ModelUUID:       coretesting.ModelTag.Id(),
				IsConsumerProxy: false,
				ConsumeVersion:  66,
				Macaroon:        mac,
			},
		}}, nil).MinTimes(1)
	relTag := names.NewRelationTag("wordpress:db remote-mysql:server")
	s.remoteRelations.EXPECT().GetToken(relTag).Return("rel-token", nil).MinTimes(1)

	s.firewaller.EXPECT().ControllerAPIInfoForModel(coretesting.ModelTag.Id()).Return(
		&api.Info{
			Addrs:  []string{"1.2.3.4:1234"},
			CACert: coretesting.CACert,
		}, nil).AnyTimes()
	s.firewaller.EXPECT().MacaroonForRelation(relTag.Id()).Return(mac, nil).MinTimes(1)

	localEgressCh := make(chan []string, 1)
	remoteEgressWatch := watchertest.NewMockStringsWatcher(localEgressCh)
	s.firewaller.EXPECT().WatchEgressAddressesForRelation(relTag).Return(remoteEgressWatch, nil).MinTimes(1)
	s.crossmodelFirewaller.EXPECT().Close().Return(nil).MinTimes(1)

	s.remoteRelCh <- []string{"wordpress:db remote-mysql:server"}

	return localEgressCh, mac
}

func (s *InstanceModeSuite) TestRemoteRelationRequirerRoleConsumingSide(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	// Create the firewaller facade on the consuming model.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	published := make(chan bool)
	app, _ := s.addApplication(ctrl, "wordpress", true)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}
	relSubnetCh, mac := s.setupRemoteRelationRequirerRoleConsumingSide(c)

	// Have a unit on the consuming app enter the relation scope.
	// This will trigger the firewaller to publish the changes.
	event := params.IngressNetworksChangeEvent{
		RelationToken:   "rel-token",
		Networks:        []string{"10.0.0.0/24"},
		IngressRequired: true,
		Macaroons:       macaroon.Slice{mac},
		BakeryVersion:   bakery.LatestVersion,
	}
	s.crossmodelFirewaller.EXPECT().PublishIngressNetworkChange(event).DoAndReturn(func(_ params.IngressNetworksChangeEvent) error {
		published <- true
		return nil
	})

	relSubnetCh <- []string{"10.0.0.0/24"}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for ingress change to be published on enter scope")
	case <-published:
	}

	// Trigger watcher for unit on the consuming app (leave the relation scope).
	event.IngressRequired = false
	event.Networks = []string{}
	s.crossmodelFirewaller.EXPECT().PublishIngressNetworkChange(event).DoAndReturn(func(_ params.IngressNetworksChangeEvent) error {
		published <- true
		return nil
	})

	relSubnetCh <- []string{}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for ingress change to be published on leave scope")
	case <-published:
	}
}

func (s *InstanceModeSuite) TestRemoteRelationWorkerError(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	// Create the firewaller facade on the consuming model.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	published := make(chan bool)
	app, _ := s.addApplication(ctrl, "wordpress", true)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}
	relSubnetCh, mac := s.setupRemoteRelationRequirerRoleConsumingSide(c)

	// Have a unit on the consuming app enter the relation scope.
	event := params.IngressNetworksChangeEvent{
		RelationToken:   "rel-token",
		Networks:        []string{"10.0.0.0/24"},
		IngressRequired: true,
		Macaroons:       macaroon.Slice{mac},
		BakeryVersion:   bakery.LatestVersion,
	}
	s.crossmodelFirewaller.EXPECT().PublishIngressNetworkChange(event).DoAndReturn(func(_ params.IngressNetworksChangeEvent) error {
		published <- true
		return errors.New("fail")
	})

	relSubnetCh <- []string{"10.0.0.0/24"}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for ingress change to be published on enter scope")
	case <-published:
	}

	s.crossmodelFirewaller.EXPECT().PublishIngressNetworkChange(event).DoAndReturn(func(_ params.IngressNetworksChangeEvent) error {
		published <- true
		return nil
	})

	relSubnetCh <- []string{"10.0.0.0/24"}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for ingress change to be published on enter scope")
	case <-published:
	}
}

func (s *InstanceModeSuite) TestRemoteRelationProviderRoleConsumingSide(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	// Create the firewaller facade on the consuming model.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "mysql", true)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}

	mac, err := apitesting.NewMacaroon("id")
	c.Assert(err, jc.ErrorIsNil)
	s.remoteRelations.EXPECT().Relations([]string{"remote-wordpress:db mysql:server"}).Return(
		[]params.RemoteRelationResult{{
			Result: &params.RemoteRelation{
				Life:            "alive",
				Suspended:       false,
				Id:              666,
				Key:             "remote-wordpress:db mysql:server",
				ApplicationName: "mysql",
				Endpoint: params.RemoteEndpoint{
					Role: "provider",
				},
				UnitCount:             2,
				RemoteApplicationName: "remote-wordpress",
				RemoteEndpointName:    "db",
				SourceModelUUID:       coretesting.ModelTag.Id(),
			},
		}}, nil)
	s.remoteRelations.EXPECT().RemoteApplications([]string{"remote-wordpress"}).Return(
		[]params.RemoteApplicationResult{{
			Result: &params.RemoteApplication{
				Name:            "remote-wordpress",
				OfferUUID:       "offer-uuid",
				Life:            "alive",
				Status:          "active",
				ModelUUID:       coretesting.ModelTag.Id(),
				IsConsumerProxy: false,
				ConsumeVersion:  66,
				Macaroon:        mac,
			},
		}}, nil)
	relTag := names.NewRelationTag("remote-wordpress:db mysql:server")
	s.remoteRelations.EXPECT().GetToken(relTag).Return("rel-token", nil)

	s.firewaller.EXPECT().ControllerAPIInfoForModel(coretesting.ModelTag.Id()).Return(
		&api.Info{
			Addrs:  []string{"1.2.3.4:1234"},
			CACert: coretesting.CACert,
		}, nil).AnyTimes()
	s.firewaller.EXPECT().MacaroonForRelation(relTag.Id()).Return(mac, nil)

	watched := make(chan bool, 2)

	localEgressCh := make(chan []string, 1)
	remoteEgressWatch := watchertest.NewMockStringsWatcher(localEgressCh)
	arg := params.RemoteEntityArg{
		Token:     "rel-token",
		Macaroons: macaroon.Slice{mac},
	}
	s.crossmodelFirewaller.EXPECT().WatchEgressAddressesForRelation(arg).DoAndReturn(func(_ params.RemoteEntityArg) (watcher.StringsWatcher, error) {
		watched <- true
		return remoteEgressWatch, nil
	})
	s.crossmodelFirewaller.EXPECT().Close().AnyTimes()

	s.remoteRelCh <- []string{"remote-wordpress:db mysql:server"}
	localEgressCh <- []string{"10.0.0.0/24"}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for watcher call")
	case <-watched:
	}
}

func (s *InstanceModeSuite) TestRemoteRelationIngressRejected(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	// Create the firewaller facade on the consuming model.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "mysql", true)
	_, m, _ := s.addUnit(c, ctrl, app)
	s.machinesCh <- []string{m.Tag().Id()}

	mac, err := apitesting.NewMacaroon("id")
	c.Assert(err, jc.ErrorIsNil)
	s.remoteRelations.EXPECT().Relations([]string{"wordpress:db remote-mysql:server"}).Return(
		[]params.RemoteRelationResult{{
			Result: &params.RemoteRelation{
				Life:            "alive",
				Suspended:       false,
				Id:              666,
				Key:             "wordpress:db remote-mysql:server",
				ApplicationName: "wordpress",
				Endpoint: params.RemoteEndpoint{
					Role: "requirer",
				},
				UnitCount:             2,
				RemoteApplicationName: "remote-mysql",
				RemoteEndpointName:    "server",
				SourceModelUUID:       coretesting.ModelTag.Id(),
			},
		}}, nil).MinTimes(1)
	s.remoteRelations.EXPECT().RemoteApplications([]string{"remote-mysql"}).Return(
		[]params.RemoteApplicationResult{{
			Result: &params.RemoteApplication{
				Name:            "remote-mysql",
				OfferUUID:       "offer-uuid",
				Life:            "alive",
				Status:          "active",
				ModelUUID:       coretesting.ModelTag.Id(),
				IsConsumerProxy: false,
				ConsumeVersion:  66,
				Macaroon:        mac,
			},
		}}, nil).MinTimes(1)
	relTag := names.NewRelationTag("wordpress:db remote-mysql:server")
	s.remoteRelations.EXPECT().GetToken(relTag).Return("rel-token", nil).MinTimes(1)

	s.firewaller.EXPECT().ControllerAPIInfoForModel(coretesting.ModelTag.Id()).Return(
		&api.Info{
			Addrs:  []string{"1.2.3.4:1234"},
			CACert: coretesting.CACert,
		}, nil).AnyTimes()
	s.firewaller.EXPECT().MacaroonForRelation(relTag.Id()).Return(mac, nil).MinTimes(1)

	localEgressCh := make(chan []string, 1)
	remoteEgressWatch := watchertest.NewMockStringsWatcher(localEgressCh)
	s.firewaller.EXPECT().WatchEgressAddressesForRelation(relTag).Return(remoteEgressWatch, nil).MinTimes(1)
	s.crossmodelFirewaller.EXPECT().Close().Return(nil).MinTimes(1)

	s.remoteRelCh <- []string{"wordpress:db remote-mysql:server"}

	updated := make(chan bool)

	// Have a unit on the consuming app enter the relation scope.
	// This will trigger the firewaller to publish the changes.
	event := params.IngressNetworksChangeEvent{
		RelationToken:   "rel-token",
		Networks:        []string{"10.0.0.0/24"},
		IngressRequired: true,
		Macaroons:       macaroon.Slice{mac},
		BakeryVersion:   bakery.LatestVersion,
	}
	s.crossmodelFirewaller.EXPECT().PublishIngressNetworkChange(event).DoAndReturn(func(_ params.IngressNetworksChangeEvent) error {
		return &params.Error{Code: params.CodeForbidden, Message: "error"}
	})
	s.firewaller.EXPECT().SetRelationStatus(relTag.Id(), relation.Error, "error").DoAndReturn(func(string, relation.Status, string) error {
		updated <- true
		return nil
	})

	localEgressCh <- []string{"10.0.0.0/24"}

	select {
	case <-time.After(coretesting.LongWait):
		c.Fatal("time out waiting for relation to be updated")
	case <-updated:
	}
}

func (s *InstanceModeSuite) assertIngressCidrs(c *gc.C, ctrl *gomock.Controller, ingress []string, expected []string) {
	// Create the firewaller facade on the offering model.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Set up the offering model - create the local app.
	app, _ := s.addApplication(ctrl, "mysql", false)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("3306/tcp"),
	})

	// Set up the offering model - create the remote app.
	mac, err := apitesting.NewMacaroon("id")
	c.Assert(err, jc.ErrorIsNil)
	remoteRelParams := params.RemoteRelation{
		Life:            "alive",
		Suspended:       false,
		Id:              666,
		Key:             "remote-wordpress:db mysql:server",
		ApplicationName: "mysql",
		Endpoint: params.RemoteEndpoint{
			Role: "provider",
		},
		UnitCount:             2,
		RemoteApplicationName: "remote-wordpress",
		RemoteEndpointName:    "db",
		SourceModelUUID:       coretesting.ModelTag.Id(),
	}
	s.remoteRelations.EXPECT().Relations([]string{"remote-wordpress:db mysql:server"}).Return(
		[]params.RemoteRelationResult{{Result: &remoteRelParams}}, nil)
	s.remoteRelations.EXPECT().RemoteApplications([]string{"remote-wordpress"}).Return(
		[]params.RemoteApplicationResult{{
			Result: &params.RemoteApplication{
				Name:            "remote-wordpress",
				OfferUUID:       "offer-uuid",
				Life:            "alive",
				Status:          "active",
				ModelUUID:       coretesting.ModelTag.Id(),
				IsConsumerProxy: true,
				ConsumeVersion:  66,
				Macaroon:        mac,
			},
		}}, nil).MinTimes(1)
	relTag := names.NewRelationTag("remote-wordpress:db mysql:server")
	s.remoteRelations.EXPECT().GetToken(relTag).Return("rel-token", nil).MinTimes(1)

	localIngressCh := make(chan []string, 1)
	remoteIngressWatch := watchertest.NewMockStringsWatcher(localIngressCh)
	s.firewaller.EXPECT().WatchIngressAddressesForRelation(relTag).Return(remoteIngressWatch, nil).MinTimes(1)

	// No port changes yet.
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m.Tag().Id(), nil)

	// Save a new ingress network against the relation.
	s.remoteRelCh <- []string{"remote-wordpress:db mysql:server"}
	localIngressCh <- ingress

	// Ports opened.
	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("3306/tcp"), expected...),
	})

	// Change should be sent when ingress networks disappear.
	localIngressCh <- nil
	s.assertIngressRules(c, m.Tag().Id(), nil)

	localIngressCh <- ingress
	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("3306/tcp"), expected...),
	})

	// And again when relation is suspended.
	remoteRelParams.Suspended = true
	s.remoteRelations.EXPECT().Relations([]string{"remote-wordpress:db mysql:server"}).Return(
		[]params.RemoteRelationResult{{Result: &remoteRelParams}}, nil)
	s.remoteRelCh <- []string{"remote-wordpress:db mysql:server"}
	s.assertIngressRules(c, m.Tag().Id(), nil)

	// And again when relation is resumed.
	remoteRelParams.Suspended = false
	s.remoteRelations.EXPECT().Relations([]string{"remote-wordpress:db mysql:server"}).Return(
		[]params.RemoteRelationResult{{Result: &remoteRelParams}}, nil)
	s.remoteRelCh <- []string{"remote-wordpress:db mysql:server"}
	localIngressCh <- ingress
	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("3306/tcp"), expected...),
	})

	// And again when relation is destroyed.
	localIngressCh <- nil
	s.waitForMachineFlush(c)
	s.assertIngressRules(c, m.Tag().Id(), nil)
	s.remoteRelations.EXPECT().Relations([]string{"remote-wordpress:db mysql:server"}).Return(
		[]params.RemoteRelationResult{{Error: &params.Error{Code: params.CodeNotFound}}}, nil)
	s.remoteRelCh <- []string{"remote-wordpress:db mysql:server"}
}

func (s *InstanceModeSuite) TestRemoteRelationProviderRoleOffering(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	s.assertIngressCidrs(c, ctrl, []string{"10.0.0.4/16"}, []string{"10.0.0.4/16"})
}

func (s *InstanceModeSuite) TestRemoteRelationIngressFallbackToWhitelist(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	attr := map[string]interface{}{
		"name":               "name",
		"uuid":               coretesting.ModelTag.Id(),
		"type":               "foo",
		"saas-ingress-allow": "192.168.1.0/16",
	}
	cfg, err := config.New(config.UseDefaults, attr)
	c.Assert(err, jc.ErrorIsNil)
	s.firewaller.EXPECT().ModelConfig().Return(cfg, nil).AnyTimes()
	var ingress []string
	for i := 1; i < 30; i++ {
		ingress = append(ingress, fmt.Sprintf("10.%d.0.1/32", i))
	}
	s.assertIngressCidrs(c, ctrl, ingress, []string{"192.168.1.0/16"})
}

func (s *InstanceModeSuite) TestRemoteRelationIngressMergesCIDRS(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	ingress := []string{
		"192.0.1.254/31",
		"192.0.2.0/28",
		"192.0.2.16/28",
		"192.0.2.32/28",
		"192.0.2.48/28",
		"192.0.2.64/28",
		"192.0.2.80/28",
		"192.0.2.96/28",
		"192.0.2.112/28",
		"192.0.2.128/28",
		"192.0.2.144/28",
		"192.0.2.160/28",
		"192.0.2.176/28",
		"192.0.2.192/28",
		"192.0.2.208/28",
		"192.0.2.224/28",
		"192.0.2.240/28",
		"192.0.3.0/28",
		"192.0.4.0/28",
		"192.0.5.0/28",
		"192.0.6.0/28",
	}
	expected := []string{
		"192.0.1.254/31",
		"192.0.2.0/24",
		"192.0.3.0/28",
		"192.0.4.0/28",
		"192.0.5.0/28",
		"192.0.6.0/28",
	}
	s.assertIngressCidrs(c, ctrl, ingress, expected)
}

func (s *InstanceModeSuite) TestExposedApplicationWithExposedEndpoints(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Create a space with a single subnet.
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-1",
		Name: "myspace",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-1",
			CIDR:      "42.42.0.0/16",
			SpaceID:   "sp-1",
			SpaceName: "myspace",
		}},
	}}, nil)

	s.subnetsCh <- []string{}

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.mustOpenPortRanges(c, u, "url", []network.PortRange{
		network.MustParsePortRange("1337/tcp"),
		network.MustParsePortRange("1337/udp"),
	})

	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{"10.0.0.0/24"}},
		"url": {
			ExposeToCIDRs:  []string{"192.168.0.0/24", "192.168.1.0/24"},
			ExposeToSpaces: []string{"sp-1"},
		},
	}, nil)

	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We have opened port 80 for ALL endpoints (including "url"),
		// then exposed ALL endpoints to 10.0.0.0/24 and the "url"
		// endpoint to 192.168.{0,1}.0/24 and 42.42.0.0/16 (subnet
		// of space-1).
		//
		// We expect to see port 80 use all three CIDRs as valid input sources
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "10.0.0.0/24", "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
		//
		// The 1337/{tcp,udp} ports have only been opened for the "url"
		// endpoint and the "url" endpoint has been exposed to 192.168.{0,1}.0/24
		// and 42.42.0.0/16 (the subnet for space-1).
		//
		// The ports should only be reachable from these CIDRs. Note
		// that the expose for the wildcard ("") endpoint is ignored
		// here as the expose settings for the "url" endpoint must
		// supersede it.
		firewall.NewIngressRule(network.MustParsePortRange("1337/tcp"), "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
		firewall.NewIngressRule(network.MustParsePortRange("1337/udp"), "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
	})

	// Change the expose settings and remove the entry for the wildcard endpoint
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		"url": {
			ExposeToCIDRs:  []string{"192.168.0.0/24", "192.168.1.0/24"},
			ExposeToSpaces: []string{"sp-1"},
		},
	}, nil)
	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We unexposed the wildcard endpoint so only the "url" endpoint
		// remains exposed. This endpoint has ports 1337/{tcp,udp}
		// explicitly open as well as port 80 which is opened for ALL
		// endpoints. These three ports should be exposed to the
		// CIDRs used when the "url" endpoint was exposed
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
		firewall.NewIngressRule(network.MustParsePortRange("1337/tcp"), "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
		firewall.NewIngressRule(network.MustParsePortRange("1337/udp"), "192.168.0.0/24", "192.168.1.0/24",
			"42.42.0.0/16"),
	})
}

func (s *InstanceModeSuite) TestExposedApplicationWithExposedEndpointsWhenSpaceTopologyChanges(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Create two spaces and add a subnet to each one
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-1",
		Name: "myspace",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-1",
			CIDR:      "192.168.0.0/24",
			SpaceID:   "sp-1",
			SpaceName: "myspace",
		}},
	}, {
		ID:   "sp-2",
		Name: "myspace2",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-2",
			CIDR:      "192.168.1.0/24",
			SpaceID:   "sp-2",
			SpaceName: "myspace2",
		}},
	}}, nil)

	s.subnetsCh <- []string{}

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Expose app to space-1
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {
			ExposeToSpaces: []string{"sp-1"},
		},
	}, nil)

	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We expect to see port 80 use the subnet-1 CIDR
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "192.168.0.0/24"),
	})

	// Trigger a space topology change by moving subnet-2 into space 1
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-1",
		Name: "myspace",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-1",
			CIDR:      "192.168.0.0/24",
			SpaceID:   "sp-1",
			SpaceName: "myspace",
		}, {
			ID:        "subnet-2",
			CIDR:      "192.168.1.0/24",
			SpaceID:   "sp-1",
			SpaceName: "myspace2",
		}},
	}, {
		ID:      "sp-2",
		Name:    "myspace2",
		Subnets: network.SubnetInfos{}},
	}, nil)

	s.subnetsCh <- []string{}

	// Check that worker picked up the change and updated the rules
	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We expect to see port 80 use subnet-{1,2} CIDRs
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "192.168.0.0/24", "192.168.1.0/24"),
	})
}

func (s *InstanceModeSuite) TestExposedApplicationWithExposedEndpointsWhenSpaceDeleted(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Create two spaces and add a subnet to each one
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-1",
		Name: "myspace",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-1",
			CIDR:      "192.168.0.0/24",
			SpaceID:   "sp-1",
			SpaceName: "myspace",
		}},
	}, {
		ID:   "sp-2",
		Name: "myspace2",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-2",
			CIDR:      "192.168.1.0/24",
			SpaceID:   "sp-2",
			SpaceName: "myspace2",
		}},
	}}, nil)

	s.subnetsCh <- []string{}

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Expose app to space-1
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {
			ExposeToSpaces: []string{"sp-1"},
		},
	}, nil)

	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We expect to see port 80 use the subnet-1 CIDR
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "192.168.0.0/24"),
	})

	// Simulate the deletion of a space, with subnets moving back to alpha.
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-2",
		Name: "myspace2",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-2",
			CIDR:      "192.168.1.0/24",
			SpaceID:   "sp-2",
			SpaceName: "myspace2",
		}},
	}}, nil)

	s.subnetsCh <- []string{}

	// We expect to see NO ingress rules as the referenced space does not exist.
	s.assertIngressRules(c, m.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestExposedApplicationWithExposedEndpointsWhenSpaceHasNoSubnets(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	// Create a space with a single subnet.
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:   "sp-1",
		Name: "myspace",
		Subnets: network.SubnetInfos{{
			ID:        "subnet-1",
			CIDR:      "192.168.0.0/24",
			SpaceID:   "sp-1",
			SpaceName: "myspace",
		}},
	}}, nil)

	s.subnetsCh <- []string{}

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.mustOpenPortRanges(c, u, "url", []network.PortRange{
		network.MustParsePortRange("1337/tcp"),
	})

	// Expose app to space-1.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToSpaces: []string{"sp-1"}},
		"url":        {ExposeToSpaces: []string{"sp-1"}},
	}, nil)

	appCh <- struct{}{}

	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		// We expect to see port 80 and 1337 use the subnet-1 CIDR
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "192.168.0.0/24"),
		firewall.NewIngressRule(network.MustParsePortRange("1337/tcp"), "192.168.0.0/24"),
	})

	// Move endpoint back to alpha space. This will leave space-1 with no
	// endpoints.
	s.firewaller.EXPECT().AllSpaceInfos().Return(network.SpaceInfos{{
		ID:      "sp-1",
		Name:    "myspace",
		Subnets: network.SubnetInfos{},
	}}, nil)

	s.subnetsCh <- []string{}

	// We expect to see NO ingress rules (and warnings in the logs) as
	// there are no CIDRs to access the exposed application.
	s.assertIngressRules(c, m.Tag().Id(), nil)
}

func (s *InstanceModeSuite) TestExposeToIPV6CIDRsOnIPV4OnlyProvider(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	s.withIpv6 = false
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Expose app to space-1.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{"10.0.0.0/24", "2002::1234:abcd:ffff:c0a8:101/64"}},
	}, nil)

	appCh <- struct{}{}

	// Since the provider only supports IPV4 CIDRs, the firewall worker
	// will filter the IPV6 CIDRs when opening ports.
	s.assertIngressRules(c, m.Tag().Id(), firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "10.0.0.0/24"),
	})
}

type GlobalModeSuite struct {
	firewallerBaseSuite
}

var _ = gc.Suite(&GlobalModeSuite{})

func (s *GlobalModeSuite) SetUpTest(c *gc.C) {
	s.mode = config.FwGlobal
	s.firewallerBaseSuite.SetUpTest(c)
}

func (s *GlobalModeSuite) TestStartStop(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.waitForMachine(c, "0")
	// Initial event.
	s.waitForModelFlush(c)
}

func (s *GlobalModeSuite) TestGlobalMode(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, _ := s.addUnit(c, ctrl, app1)
	s.startInstance(c, ctrl, m1)

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	app2, _ := s.addApplication(ctrl, "mysql", true)
	u2, m2, _ := s.addUnit(c, ctrl, app2)
	s.startInstance(c, ctrl, m2)

	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
	})

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing a port opened by a different unit won't touch the environment.
	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
	})
	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing a port used just once changes the environment.
	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("8080/tcp"),
	})
	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing the last port also modifies the environment.
	s.mustClosePortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
	})
	s.assertEnvironPorts(c, nil)
}

func (s *GlobalModeSuite) TestStartWithUnexposedApplication(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	app, appCh := s.addApplication(ctrl, "wordpress", false)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Starting the firewaller, no open ports.
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.assertEnvironPorts(c, nil)

	// Expose service.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	appCh <- struct{}{}

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *GlobalModeSuite) TestRestart(c *gc.C) {
	// Start firewaller and open ports.
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Stop firewaller and close one and open a different port.
	err := worker.Stop(fw)
	c.Assert(err, jc.ErrorIsNil)
	s.firewallerStarted = false

	s.mustClosePortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("8080/tcp"),
	})
	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("8888/tcp"),
	})

	// Start firewaller and check port.
	u.EXPECT().Life().Return(life.Alive)
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)

	fw = s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.machinesCh <- []string{m.Tag().Id()}
	unitsCh <- []string{u.Tag().Id()}

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8888/tcp"), firewall.AllNetworksIPV4CIDR),
	})
}

func (s *GlobalModeSuite) TestRestartUnexposedApplication(c *gc.C) {
	// Start firewaller and open ports.
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, _ := s.addApplication(ctrl, "wordpress", true)
	u, m, unitsCh := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80-90/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80-90/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Stop firewaller and clear exposed flag on application.
	err := worker.Stop(fw)
	c.Assert(err, jc.ErrorIsNil)
	s.firewallerStarted = false

	app.EXPECT().ExposeInfo().Return(false, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)

	// Start firewaller and check port.
	u.EXPECT().Life().Return(life.Alive)

	fw = s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.machinesCh <- []string{m.Tag().Id()}
	unitsCh <- []string{u.Tag().Id()}

	s.assertEnvironPorts(c, nil)
}

func (s *GlobalModeSuite) TestRestartPortCount(c *gc.C) {
	// Start firewaller and open ports.
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app1, _ := s.addApplication(ctrl, "wordpress", true)
	u1, m1, unitsCh1 := s.addUnit(c, ctrl, app1)
	s.startInstance(c, ctrl, m1)

	s.mustOpenPortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
		network.MustParsePortRange("8080/tcp"),
	})

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Stop firewaller and add another application using the port.
	err := worker.Stop(fw)
	c.Assert(err, jc.ErrorIsNil)

	app2, _ := s.addApplication(ctrl, "mysql", true)
	u2, m2, unitsCh2 := s.addUnit(c, ctrl, app2)
	s.startInstance(c, ctrl, m2)
	s.mustOpenPortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	app1.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{firewall.AllNetworksIPV4CIDR}}}, nil)
	u1.EXPECT().Life().Return(life.Alive)
	u2.EXPECT().Life().Return(life.Alive)

	// Start firewaller and check port.
	fw = s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	s.machinesCh <- []string{m1.Tag().Id(), m2.Tag().Id()}
	unitsCh1 <- []string{u1.Tag().Id()}
	unitsCh2 <- []string{u2.Tag().Id()}

	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing a port opened by a different unit won't touch the environment.
	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
		firewall.NewIngressRule(network.MustParsePortRange("8080/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing a port used just once changes the environment.
	s.mustClosePortRanges(c, u1, allEndpoints, []network.PortRange{
		network.MustParsePortRange("8080/tcp"),
	})
	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), firewall.AllNetworksIPV4CIDR),
	})

	// Closing the last port also modifies the environment.
	s.mustClosePortRanges(c, u2, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})
	s.assertEnvironPorts(c, nil)
}
func (s *GlobalModeSuite) TestExposeToIPV6CIDRsOnIPV4OnlyProvider(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	s.ensureMocks(c, ctrl)

	s.withIpv6 = false
	fw := s.newFirewaller(c)
	defer workertest.CleanKill(c, fw)

	app, appCh := s.addApplication(ctrl, "wordpress", true)
	u, m, _ := s.addUnit(c, ctrl, app)
	s.startInstance(c, ctrl, m)

	s.mustOpenPortRanges(c, u, allEndpoints, []network.PortRange{
		network.MustParsePortRange("80/tcp"),
	})

	// Expose app to space-1.
	app.EXPECT().ExposeInfo().Return(true, map[string]params.ExposedEndpoint{
		allEndpoints: {ExposeToCIDRs: []string{"10.0.0.0/24", "2002::1234:abcd:ffff:c0a8:101/64"}},
	}, nil)

	appCh <- struct{}{}

	// Since the provider only supports IPV4 CIDRs, the firewall worker
	// will filter the IPV6 CIDRs when opening ports.
	s.assertEnvironPorts(c, firewall.IngressRules{
		firewall.NewIngressRule(network.MustParsePortRange("80/tcp"), "10.0.0.0/24"),
	})
}

type NoneModeSuite struct {
	firewallerBaseSuite
}

var _ = gc.Suite(&NoneModeSuite{})

func (s *NoneModeSuite) TestStopImmediately(c *gc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	cfg := firewaller.Config{
		ModelUUID:              coretesting.ModelTag.Id(),
		Mode:                   config.FwNone,
		EnvironFirewaller:      s.envFirewaller,
		EnvironInstances:       s.envInstances,
		EnvironIPV6CIDRSupport: s.withIpv6,
		FirewallerAPI:          s.firewaller,
		RemoteRelationsApi:     s.remoteRelations,
		NewCrossModelFacadeFunc: func(*api.Info) (firewaller.CrossModelFirewallerFacadeCloser, error) {
			return s.crossmodelFirewaller, nil
		},
		Clock:         s.clock,
		Logger:        loggo.GetLogger("test"),
		CredentialAPI: s.credentialsFacade,
	}

	fw, err := firewaller.NewFirewaller(cfg)
	defer workertest.CheckNilOrKill(c, fw)
	c.Assert(err, gc.ErrorMatches, `invalid firewall-mode "none"`)
}

// commitPortRanges applies mutate to the unit port ranges and commits the
// result, returning whether the ranges changed.
func (s *firewallerBaseSuite) commitPortRanges(c *gc.C, u *mocks.MockUnit, mutate func()) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	mutate()
	op := newUnitPortRangesCommit(s.unitPortRanges, u.Tag().Id())
	modified, err := op.Commit()
	c.Assert(err, jc.ErrorIsNil)
	return modified
}

func (s *firewallerBaseSuite) mustOpenPortRanges(c *gc.C, u *mocks.MockUnit, endpointName string, portRanges []network.PortRange) {
	modified := s.commitPortRanges(c, u, func() {
		for _, pr := range portRanges {
			s.unitPortRanges.Open(endpointName, pr)
		}
	})
	if !modified {
		return
	}

	m, err := u.AssignedMachine()
	c.Assert(err, jc.ErrorIsNil)

	if s.firewallerStarted {
		s.openedPortsCh <- []string{m.Id()}
	}
}

func (s *firewallerBaseSuite) mustClosePortRanges(c *gc.C, u *mocks.MockUnit, endpointName string, portRanges []network.PortRange) {
	modified := s.commitPortRanges(c, u, func() {
		for _, pr := range portRanges {
			s.unitPortRanges.Close(endpointName, pr)
		}
	})
	if !modified {
		return
	}

	m, err := u.AssignedMachine()
	c.Assert(err, jc.ErrorIsNil)

	if s.firewallerStarted {
		s.openedPortsCh <- []string{m.Id()}
	}
}

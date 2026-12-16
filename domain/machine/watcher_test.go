// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package machine_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/caas"
	"github.com/juju/juju/core/changestream"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/instance"
	coremachine "github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	coreobjectstore "github.com/juju/juju/core/objectstore"
	corestorage "github.com/juju/juju/core/storage"
	"github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain"
	"github.com/juju/juju/domain/application/charm"
	applicationservice "github.com/juju/juju/domain/application/service"
	applicationstorageservice "github.com/juju/juju/domain/application/service/storage"
	applicationstate "github.com/juju/juju/domain/application/state"
	"github.com/juju/juju/domain/deployment"
	internalcharm "github.com/juju/juju/domain/deployment/charm"
	charmresource "github.com/juju/juju/domain/deployment/charm/resource"
	domainmachine "github.com/juju/juju/domain/machine"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	"github.com/juju/juju/domain/machine/service"
	"github.com/juju/juju/domain/machine/state"
	objectstorestate "github.com/juju/juju/domain/objectstore/state"
	removalservice "github.com/juju/juju/domain/removal/service"
	removalstatecontroller "github.com/juju/juju/domain/removal/state/controller"
	removalstatemodel "github.com/juju/juju/domain/removal/state/model"
	domainstorage "github.com/juju/juju/domain/storage"
	domaintesting "github.com/juju/juju/domain/testing"
	"github.com/juju/juju/environs"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internalstorage "github.com/juju/juju/internal/storage"
	internaltesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/uuid"
)

type watcherSuite struct {
	changestreamtesting.ModelSuite

	svc *service.WatchableService
	st  *state.State
}

type noopLeadershipRevoker struct{}

func (noopLeadershipRevoker) RevokeLeadership(string, unit.Name) error {
	return nil
}

func TestWatcherSuite(t *testing.T) {
	tc.Run(t, &watcherSuite{})
}

func (s *watcherSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)

	modelUUID := uuid.MustNewUUID()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
			VALUES ($1, $2, 'test', 'prod',  'iaas', 'test-model', 'ec2')
		`, modelUUID.String(), internaltesting.ControllerTag.Id())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "machine")
	s.st = state.NewState(
		func(ctx context.Context) (database.TxnRunner, error) { return factory(ctx) },
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)
	s.svc = service.NewWatchableService(
		s.st,
		domain.NewWatcherFactory(factory, loggertesting.WrapCheckLog(c)),
		func(ctx context.Context) (service.Provider, error) {
			return service.NewNoopProvider(), nil
		},
		domain.NewStatusHistory(loggertesting.WrapCheckLog(c), clock.WallClock),
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)
}

func (s *watcherSuite) TestWatchModelMachinesReprovision(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("nonce-123"),
	})
	c.Assert(err, tc.ErrorIsNil)
	machineUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)
	err = s.svc.SetMachineCloudInstance(
		c.Context(), machineUUID, "i-1234", "old-instance", "nonce-123", nil,
	)
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchModelMachines(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Clearing cloud-instance data alone is not a reprovision request.
	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `
UPDATE machine_cloud_instance
SET display_name = NULL
WHERE machine_uuid = $1`, machineUUID.String())
			return err
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		err := s.st.DetachLostMachineCloudInstance(
			c.Context(), res.MachineName.String(), "i-1234",
			"reprovisioning requested", nil, time.Now(), domainmachine.ReprovisionStatusIDs{
				MachineStatusID:  2,
				InstanceStatusID: 1,
			},
		)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res.MachineName.String()}))
	})

	// Recording the replacement instance clears the marker without emitting
	// another provisioning event.
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.SetMachineCloudInstance(
			c.Context(), machineUUID, "i-5678", "replacement-instance",
			"replacement-nonce", nil,
		)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.Run(c, []string{res.MachineName.String()})
}

func (s *watcherSuite) TestWatchModelMachines(c *tc.C) {
	watcher, err := s.svc.WatchModelMachines(c.Context())
	c.Assert(err, tc.IsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	removalSt := removalstatemodel.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	// Should fire when a machine is created.
	var res0 service.AddMachineResults
	harness.AddTest(c, func(c *tc.C) {
		res0, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Nonce: new("nonce-123"),
		})
		c.Assert(err, tc.IsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res0.MachineName.String()}))
	})
	var res1 service.AddMachineResults
	harness.AddTest(c, func(c *tc.C) {
		res1, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Nonce: new("nonce-123"),
		})
		c.Assert(err, tc.IsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res1.MachineName.String()}))
	})
	// Should fire when the machine life changes.
	harness.AddTest(c, func(c *tc.C) {
		mUUID, err := s.svc.GetMachineUUID(c.Context(), res1.MachineName)
		c.Assert(err, tc.ErrorIsNil)
		_, err = removalSt.EnsureMachineNotAliveCascade(c.Context(), mUUID.String(), true)
		c.Assert(err, tc.IsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res1.MachineName.String()}))
	})
	// Should not fire on containers.
	harness.AddTest(c, func(c *tc.C) {
		_, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Directive: deployment.Placement{
				Type:      deployment.PlacementTypeContainer,
				Container: deployment.ContainerTypeLXD,
				Directive: res0.MachineName.String(),
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchModelMachinesInitialEventMachine(c *tc.C) {
	res0, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("nonce-123"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchModelMachines(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var changes []string
	select {
	case changes = <-watcher.Changes():
	case <-c.Context().Done():
		c.Fatalf("watcher did not emit initial changes: %v", c.Context().Err())
	}

	// The machine appears in the initial changes.
	c.Assert(changes, tc.HasLen, 1)
	c.Assert(changes[0], tc.Equals, res0.MachineName.String())
}

func (s *watcherSuite) TestWatchModelMachinesInitialEventContainer(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Directive: deployment.Placement{
			Type:      deployment.PlacementTypeContainer,
			Container: deployment.ContainerTypeLXD,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchModelMachines(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var changes []string
	select {
	case changes = <-watcher.Changes():
	case <-c.Context().Done():
		c.Fatalf("watcher did not emit initial changes: %v", c.Context().Err())
	}

	// Only the parent machine appears in the initial changes, not the
	// container.
	c.Assert(changes, tc.HasLen, 1)
	c.Assert(changes[0], tc.Equals, res.MachineName.String())
}

func (s *watcherSuite) TestWatchModelMachineLifeStartTimesInitialEvent(c *tc.C) {
	res0, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("nonce-123"),
	})
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchModelMachineLifeAndStartTimes(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	watcherC := watchertest.NewStringsWatcherC(c, watcher)

	watcherC.AssertChange(res0.MachineName.String())
}

func (s *watcherSuite) TestWatchModelMachineLifeStartTimesReprovision(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("old-nonce"),
	})
	c.Assert(err, tc.ErrorIsNil)
	machineUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)
	err = s.svc.SetMachineCloudInstance(
		c.Context(), machineUUID, "old-instance", "old-display-name",
		"old-nonce", nil,
	)
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchModelMachineLifeAndStartTimes(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	watcherC := watchertest.NewStringsWatcherC(c, watcher)
	watcherC.AssertChange(res.MachineName.String())

	err = s.st.DetachLostMachineCloudInstance(
		c.Context(), res.MachineName.String(), "old-instance",
		"reprovisioning requested", nil, time.Now(), domainmachine.ReprovisionStatusIDs{
			MachineStatusID:  2,
			InstanceStatusID: 1,
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	watcherC.AssertChange(res.MachineName.String())
}

func (s *watcherSuite) TestWatchModelMachineLifeStartTimes(c *tc.C) {
	removalSt := removalstatemodel.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	watcher, err := s.svc.WatchModelMachineLifeAndStartTimes(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	var res service.AddMachineResults
	harness.AddTest(c, func(c *tc.C) {
		var err error
		res, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Nonce: new("nonce-123"),
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res.MachineName.String()}))
	})

	harness.AddTest(c, func(c *tc.C) {
		mUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
		c.Assert(err, tc.ErrorIsNil)
		_, err = removalSt.EnsureMachineNotAliveCascade(c.Context(), mUUID.String(), true)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{res.MachineName.String()}))
	})

	harness.AddTest(c, func(c *tc.C) {
		err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "UPDATE machine SET agent_started_at = DATETIME('2022-02-02')")
			return err
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{"0"}))
	})

	harness.Run(c, nil)
}

func (s *watcherSuite) TestMachineCloudInstanceWatchWithSet(c *tc.C) {
	// Create a machineUUID and set its cloud instance.
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("nonce-123"),
	})
	c.Assert(err, tc.IsNil)
	machineUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
	c.Assert(err, tc.IsNil)
	hc := &instance.HardwareCharacteristics{
		Mem:      new(uint64(1024)),
		RootDisk: new(uint64(256)),
		CpuCores: new(uint64(4)),
		CpuPower: new(uint64(75)),
	}
	watcher, err := s.svc.WatchMachineCloudInstances(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Should notify when the machine cloud instance is set.
	harness.AddTest(c, func(c *tc.C) {
		err = s.svc.SetMachineCloudInstance(c.Context(), machineUUID, "42", "", "nonce", hc)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	harness.Run(c, struct{}{})
}

func (s *watcherSuite) TestMachineSSHHostKeysWatchWithSet(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Nonce: new("nonce-123"),
	})
	c.Assert(err, tc.ErrorIsNil)
	machineUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)
	err = s.svc.SetSSHHostKeys(c.Context(), machineUUID, []string{"ssh-ed25519 AAAA"})
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	hostKeyWatcher, err := s.svc.WatchMachineSSHHostKeys(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, hostKeyWatcher))

	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.SetSSHHostKeys(c.Context(), machineUUID, []string{"ssh-ed25519 BBBB"})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.SliceAssert([]string{machineUUID.String()}))
	})

	harness.Run(c, []string{machineUUID.String()})
}

// TestWatchMachineForReboot tests the functionality of watching machines for reboot.
// It creates a machine hierarchy with a parent, a child (which will be watched), and a control child.
// Then it creates a watcher for the child and performs the following assertions:
// - The watcher is not notified when a sibling is asked for reboot.
// - The watcher is notified when the child is directly asked for reboot.
// - The watcher is notified when the parent is required for reboot.
// The tests are run using the watchertest harness.
func (s *watcherSuite) TestWatchMachineForReboot(c *tc.C) {
	// Create machine hierarchy to reboot from parent, with a child (which will be watched) and a control child
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Directive: deployment.Placement{
			Type:      deployment.PlacementTypeContainer,
			Container: deployment.ContainerTypeLXD,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	parentUUID, err := s.svc.GetMachineUUID(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(res.ChildMachineName, tc.NotNil)
	childUUID, err := s.svc.GetMachineUUID(c.Context(), *res.ChildMachineName)
	c.Assert(err, tc.ErrorIsNil)
	controlContainerNames, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Directive: deployment.Placement{
			Type:      deployment.PlacementTypeContainer,
			Container: deployment.ContainerTypeLXD,
			Directive: "0",
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(controlContainerNames.ChildMachineName, tc.NotNil)
	controlUUID, err := s.svc.GetMachineUUID(c.Context(), *controlContainerNames.ChildMachineName)
	c.Assert(err, tc.ErrorIsNil)

	// Create watcher for child
	watcher, err := s.svc.WatchMachineReboot(c.Context(), childUUID)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Ensure that the watcher is not notified when a sibling is asked for reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.RequireMachineReboot(c.Context(), controlUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// Ensure that the watcher is notified when the child is directly asked for reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.RequireMachineReboot(c.Context(), childUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	// Ensure that the watcher is notified when the parent is required for reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.RequireMachineReboot(c.Context(), parentUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	// Ensure that the watcher is not notified when a sibling is cleared from reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.ClearMachineReboot(c.Context(), controlUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// Ensure that the watcher is notified when the child is directly cleared from reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.ClearMachineReboot(c.Context(), childUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	// Ensure that the watcher is notified when the parent is cleared from reboot
	harness.AddTest(c, func(c *tc.C) {
		err := s.svc.ClearMachineReboot(c.Context(), parentUUID)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.Check(watchertest.SliceAssert(struct{}{}))
	})

	harness.Run(c, struct{}{})
}

// TestWatchMachineLife tests the functionality of watching machine lifecycle
// changes.
func (s *watcherSuite) TestWatchMachineLife(c *tc.C) {
	watcher, err := s.svc.WatchMachineLife(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	harness.AddTest(c, func(c *tc.C) {
		_, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Create a second machine, make sure it doesn't trigger a change.
	harness.AddTest(c, func(c *tc.C) {
		_, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	harness.Run(c, struct{}{})
}

func (s *watcherSuite) TestWatchMachineLifeAndDependantsNotFound(c *tc.C) {
	_, err := s.svc.WatchMachineLifeAndDependants(c.Context(), "0")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestWatchMachineLifeAndDependants tests the functionality of watching machine
// lifecycle changes and lifecycle/deletion of dependants.
func (s *watcherSuite) TestWatchMachineLifeAndDependants(c *tc.C) {
	m, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchMachineLifeAndDependants(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))
	// Create a second machine, make sure it doesn't trigger a change.
	harness.AddTest(c, func(c *tc.C) {
		_, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	// Add a container and make sure a change is seen.
	var containerName *coremachine.Name
	harness.AddTest(c, func(c *tc.C) {
		container, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Directive: deployment.Placement{
				Type:      deployment.PlacementTypeContainer,
				Container: deployment.ContainerTypeLXD,
				Directive: m.MachineName.String(),
			},
		})
		c.Assert(err, tc.ErrorIsNil)
		containerName = container.ChildMachineName
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	// Remove the container's machine_parent relationship, as the machine
	// removal job does, and make sure a change is seen: the parent machine
	// is notified when its last child machine is removed, so its agent can
	// reattempt EnsureDead.
	harness.AddTest(c, func(c *tc.C) {
		containerUUID, err := s.svc.GetMachineUUID(c.Context(), *containerName)
		c.Assert(err, tc.ErrorIsNil)

		err = s.ModelTxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx,
				"DELETE FROM machine_parent WHERE machine_uuid = $1",
				containerUUID.String(),
			)
			return err
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.Run(c, struct{}{})
}

// TestWatchMachineLifeAndDependantsWithUnits tests the functionality of
// watching machine lifecycle changes and lifecycle/deletion of dependants.
func (s *watcherSuite) TestWatchMachineLifeAndDependantsWithUnits(c *tc.C) {
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "pelican")
	appService := s.setupApplicationService(c, factory)
	removalService := s.setupRemovalService(c, factory)

	appUUID := s.createIAASApplication(c, appService, "some-app", applicationservice.AddIAASUnitArg{})
	unitUUIDs, _ := s.getAppUnitAndMachineUUIDs(c, appUUID)
	unitUUID := unitUUIDs[0]

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchMachineLifeAndDependants(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))
	harness.AddTest(c, func(c *tc.C) {
		// Dump another unit on the same machine, which will prevent the
		// removal of the machine when the unit is removed.
		_, _, err := appService.AddIAASUnits(c.Context(), "some-app", applicationservice.AddIAASUnitArg{
			AddUnitArg: applicationservice.AddUnitArg{
				Placement: &instance.Placement{Scope: instance.MachineScope, Directive: "0"},
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Removing the unit should trigger a change
		_, err := removalService.RemoveUnit(c.Context(), unit.UUID(unitUUID), false, false, 0)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		appUUID = s.createIAASApplication(c, appService, "other-app", applicationservice.AddIAASUnitArg{})
		c.Assert(err, tc.ErrorIsNil)

		unitUUIDs, _ := s.getAppUnitAndMachineUUIDs(c, appUUID)
		unitUUID = unitUUIDs[0]
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		// Removing the unit should trigger a change
		_, err := removalService.RemoveUnit(c.Context(), unit.UUID(unitUUID), false, false, 0)
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertNoChange()
	})

	harness.Run(c, struct{}{})
}

// TestWatchMachineLifeAndDependantsWithStorage tests the functionality of
// watching machine lifecycle changes and lifecycle/deletion of dependants.
func (s *watcherSuite) TestWatchMachineLifeAndDependantsWithStorage(c *tc.C) {
	m, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	mUUID, err := s.svc.GetMachineUUID(c.Context(), m.MachineName)
	c.Assert(err, tc.ErrorIsNil)

	mfsUUID := s.createMachineFilesystem(c, mUUID.String())
	mvUUID := s.createMachineVolume(c, mUUID.String())
	fsUUID := s.createAttachedFilesystem(c, mUUID.String())
	vUUID := s.createAttachedVolume(c, mUUID.String())
	pvUUID := s.createPlanAttachedVolume(c, mUUID.String())

	s.AssertChangeStreamIdle(c, "before watcher start")

	watcher, err := s.svc.WatchMachineLifeAndDependants(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))
	harness.AddTest(c, func(c *tc.C) {
		s.deleteFilesystem(c, mfsUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		s.deleteFilesystem(c, fsUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		s.deleteVolume(c, mvUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		s.deleteVolume(c, vUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		s.deleteVolume(c, pvUUID)
	}, func(w watchertest.WatcherC[struct{}]) {
		w.AssertChange()
	})

	harness.Run(c, struct{}{})
}

func (s *watcherSuite) TestWatchMachineContainerLifeInit(c *tc.C) {
	watcher, err := s.svc.WatchMachineContainerLife(c.Context(), "1")
	c.Assert(err, tc.ErrorIsNil)

	var changes []string
	select {
	case changes = <-watcher.Changes():
	case <-c.Context().Done():
		c.Fatalf("watcher did not emit initial changes: %v", c.Context().Err())
	}

	c.Assert(changes, tc.HasLen, 0)
}

func (s *watcherSuite) TestWatchMachineContainerLifeInitMachine(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	watcher, err := s.svc.WatchMachineContainerLife(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)

	var changes []string
	select {
	case changes = <-watcher.Changes():
	case <-c.Context().Done():
		c.Fatalf("watcher did not emit initial changes: %v", c.Context().Err())
	}

	c.Assert(changes, tc.HasLen, 0)
}

func (s *watcherSuite) TestWatchMachineContainerLifeInitMachineContainer(c *tc.C) {
	res, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
		Directive: deployment.Placement{
			Type:      deployment.PlacementTypeContainer,
			Container: deployment.ContainerTypeLXD,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	watcher, err := s.svc.WatchMachineContainerLife(c.Context(), res.MachineName)
	c.Assert(err, tc.ErrorIsNil)

	var changes []string
	select {
	case changes = <-watcher.Changes():
	case <-c.Context().Done():
		c.Fatalf("watcher did not emit initial changes: %v", c.Context().Err())
	}

	c.Assert(changes, tc.HasLen, 1)
	c.Assert(changes[0], tc.Equals, res.MachineName.String()+"/lxd/0")
}

func (s *watcherSuite) TestWatchMachineContainerLife(c *tc.C) {
	res0, err := s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	watcher, err := s.svc.WatchMachineContainerLife(c.Context(), res0.MachineName)
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))
	harness.AddTest(c, func(c *tc.C) {
		_, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		_, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Directive: deployment.Placement{
				Type:      deployment.PlacementTypeContainer,
				Container: deployment.ContainerTypeLXD,
				Directive: res0.MachineName.String(),
			},
		})
		c.Assert(err, tc.ErrorIsNil)

	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertChange()
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) TestWatchMachineContainerLifeNoDispatch(c *tc.C) {
	watcher, err := s.svc.WatchMachineContainerLife(c.Context(), "1")
	c.Assert(err, tc.ErrorIsNil)

	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	harness.AddTest(c, func(c *tc.C) {
		var err error
		_, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.AddTest(c, func(c *tc.C) {
		_, err = s.svc.AddMachine(c.Context(), domainmachine.AddMachineArgs{
			Platform: deployment.Platform{
				Channel: "24.04",
				OSType:  deployment.Ubuntu,
			},
			Directive: deployment.Placement{
				Type:      deployment.PlacementTypeContainer,
				Container: deployment.ContainerTypeLXD,
				Directive: "0",
			},
		})
		c.Assert(err, tc.ErrorIsNil)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	harness.Run(c, []string(nil))
}

func (s *watcherSuite) setupRemovalService(c *tc.C, factory domain.WatchableDBFactory) *removalservice.WatchableService {
	log := loggertesting.WrapCheckLog(c)

	modelState := removalstatemodel.NewState(func(ctx context.Context) (database.TxnRunner, error) { return s.ModelTxnRunner(), nil }, log)
	svc := removalservice.NewWatchableService(
		removalstatecontroller.NewState(func(ctx context.Context) (database.TxnRunner, error) { return s.NoopTxnRunner(), nil }, log),
		modelState,
		domain.NewWatcherFactory(factory, log),
		noopLeadershipRevoker{},
		nil,
		model.UUID(s.ModelUUID()),
		clock.WallClock,
		log,
	)

	return svc
}

func (s *watcherSuite) setupApplicationService(c *tc.C, factory domain.WatchableDBFactory) *applicationservice.WatchableService {
	modelDB := func(ctx context.Context) (database.TxnRunner, error) {
		return s.ModelTxnRunner(), nil
	}

	providerGetter := func(ctx context.Context) (applicationservice.Provider, error) {
		return appProvider{}, nil
	}
	caasProviderGetter := func(ctx context.Context) (applicationservice.CAASProvider, error) {
		return appProvider{}, nil
	}
	cloudInfoGetter := func(ctx context.Context) (applicationservice.CloudInfoProvider, error) {
		return nil, coreerrors.NotSupported
	}
	storageProviderRegistryGetter := corestorage.ConstModelStorageRegistry(
		func() internalstorage.ProviderRegistry {
			return internalstorage.NotImplementedProviderRegistry{}
		},
	)
	state := applicationstate.NewState(modelDB, model.UUID(s.ModelUUID()), clock.WallClock, loggertesting.WrapCheckLog(c))
	storageSvc := applicationstorageservice.NewService(
		state,
		applicationstorageservice.NewStoragePoolProvider(
			storageProviderRegistryGetter, state,
		),
		loggertesting.WrapCheckLog(c),
	)

	return applicationservice.NewWatchableService(
		state,
		storageSvc,
		domaintesting.NoopLeaderEnsurer(),
		domain.NewWatcherFactory(factory, loggertesting.WrapCheckLog(c)),
		nil,
		providerGetter,
		caasProviderGetter,
		cloudInfoGetter,
		nil,
		domain.NewStatusHistory(loggertesting.WrapCheckLog(c), clock.WallClock),
		model.UUID(s.ModelUUID()),
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)
}

func (s *watcherSuite) createIAASApplication(c *tc.C, svc *applicationservice.WatchableService, name string, units ...applicationservice.AddIAASUnitArg) string {
	ch := &stubCharm{name: "test-charm"}
	appID, err := svc.CreateIAASApplication(c.Context(), name, ch, corecharm.Origin{
		Source: corecharm.CharmHub,
		Platform: corecharm.Platform{
			Channel:      "24.04",
			OS:           "ubuntu",
			Architecture: "amd64",
		},
	}, applicationservice.AddApplicationArgs{
		ReferenceName: name,
		DownloadInfo: &charm.DownloadInfo{
			Provenance:  charm.ProvenanceDownload,
			DownloadURL: "http://example.com",
		},
		ResolvedResources: applicationservice.ResolvedResources{{
			Name:     "buzz",
			Revision: new(42),
			Origin:   charmresource.OriginStore,
		}},
	}, units...)
	c.Assert(err, tc.ErrorIsNil)

	s.setCharmObjectStoreMetadata(c, appID.String())

	return appID.String()
}

func (s *watcherSuite) setCharmObjectStoreMetadata(c *tc.C, appID string) {
	modelDB := func(ctx context.Context) (database.TxnRunner, error) {
		return s.ModelTxnRunner(), nil
	}

	uuid := tc.Must(c, uuid.NewUUID).String()
	objectStoreUUID, err := objectstorestate.NewState(modelDB, clock.WallClock).PutMetadata(c.Context(), uuid, coreobjectstore.Metadata{
		SHA256: fmt.Sprintf("%v-sha256", appID),
		SHA384: fmt.Sprintf("%v-sha384", appID),
		Path:   fmt.Sprintf("/path/to/%v", appID),
		Size:   100,
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET object_store_uuid = $1
WHERE uuid IN (
	SELECT charm_uuid
	FROM application
	WHERE uuid = $2
)`, objectStoreUUID, appID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) getAppUnitAndMachineUUIDs(c *tc.C, appUUID string) (units []string, machines []string) {
	result := make(map[string]string)
	err := s.ModelTxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		result = map[string]string{}

		rows, err := tx.QueryContext(ctx, `
SELECT u.uuid, m.uuid
FROM unit AS u
JOIN net_node AS nn ON nn.uuid = u.net_node_uuid
JOIN machine AS m ON m.net_node_uuid = nn.uuid
WHERE u.application_uuid = $1
`, appUUID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				unitUUID    string
				machineUUID string
			)
			if err := rows.Scan(&unitUUID, &machineUUID); err != nil {
				return err
			}
			result[unitUUID] = machineUUID
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)

	var allUnitUUIDs []string
	var allMachineUUIDs []string
	for unitUUID, machineUUID := range result {
		allUnitUUIDs = append(allUnitUUIDs, unitUUID)

		// If the machine UUID is empty, it means that the unit is not
		// associated with any machine.
		if machineUUID == "" {
			continue
		}
		allMachineUUIDs = append(allMachineUUIDs, machineUUID)
	}

	return allUnitUUIDs, allMachineUUIDs
}

func (s *watcherSuite) deleteFilesystem(c *tc.C, fsUUID string) {
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
DELETE FROM machine_filesystem WHERE filesystem_uuid = $1
			`, fsUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
DELETE FROM storage_filesystem_attachment WHERE storage_filesystem_uuid = $1
			`, fsUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
DELETE FROM storage_filesystem WHERE uuid = $1
			`, fsUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) deleteVolume(c *tc.C, volUUID string) {
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
DELETE FROM machine_volume WHERE volume_uuid = $1
			`, volUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
DELETE FROM storage_volume_attachment WHERE storage_volume_uuid = $1
			`, volUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
DELETE FROM storage_volume_attachment_plan WHERE storage_volume_uuid = $1
			`, volUUID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
DELETE FROM storage_volume WHERE uuid = $1
			`, volUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *watcherSuite) createMachineFilesystem(
	c *tc.C, machineUUID string,
) string {
	fsUUID := tc.Must(c, domainstorage.NewFilesystemUUID).String()
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)
		`, fsUUID, "0", 0, 0)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO machine_filesystem (machine_uuid, filesystem_uuid) VALUES ($1, $2)
		`, machineUUID, fsUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
	return fsUUID
}

func (s *watcherSuite) createMachineVolume(
	c *tc.C, machineUUID string,
) string {
	volUUID := tc.Must(c, domainstorage.NewVolumeUUID).String()
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id) VALUES ($1, $2, $3, $4)
		`, volUUID, "0", 0, 0)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO machine_volume (machine_uuid, volume_uuid) VALUES ($1, $2)
		`, machineUUID, volUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
	return volUUID
}

func (s *watcherSuite) createAttachedVolume(
	c *tc.C, machineUUID string,
) string {
	volUUID := tc.Must(c, domainstorage.NewVolumeUUID).String()
	vaUUID := tc.Must(c, domainstorage.NewVolumeAttachmentUUID).String()
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id)
VALUES ($1, $2, $3, $4)
		`, volUUID, "1", 0, 0)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO storage_volume_attachment (uuid, storage_volume_uuid, life_id,
                                       provision_scope_id, net_node_uuid)
VALUES ($1, $2, $3, $4, (SELECT net_node_uuid FROM machine WHERE uuid = $5))
		`, vaUUID, volUUID, 0, 0, machineUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
	return volUUID
}

func (s *watcherSuite) createPlanAttachedVolume(
	c *tc.C, machineUUID string,
) string {
	volUUID := tc.Must(c, domainstorage.NewVolumeUUID).String()
	vaUUID := tc.Must(c, domainstorage.NewVolumeAttachmentUUID).String()
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO storage_volume (uuid, volume_id, life_id, provision_scope_id)
VALUES ($1, $2, $3, $4)
		`, volUUID, "2", 0, 0)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO storage_volume_attachment_plan (uuid, storage_volume_uuid, life_id,
                                            provision_scope_id, net_node_uuid)
VALUES ($1, $2, $3, $4, (SELECT net_node_uuid FROM machine WHERE uuid = $5))
		`, vaUUID, volUUID, 0, 0, machineUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
	return volUUID
}

func (s *watcherSuite) createAttachedFilesystem(
	c *tc.C, machineUUID string,
) string {
	fsUUID := tc.Must(c, domainstorage.NewFilesystemUUID).String()
	faUUID := tc.Must(c, domainstorage.NewFilesystemAttachmentUUID).String()
	txn := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO storage_filesystem (uuid, filesystem_id, life_id, provision_scope_id)
VALUES ($1, $2, $3, $4)
		`, fsUUID, "1", 0, 0)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO storage_filesystem_attachment (uuid, storage_filesystem_uuid,
                                          life_id, provision_scope_id,
                                          net_node_uuid)
VALUES ($1, $2, $3, $4, (SELECT net_node_uuid FROM machine WHERE uuid = $5))
		`, faUUID, fsUUID, 0, 0, machineUUID)
		if err != nil {
			return err
		}
		return nil
	}
	err := s.ModelTxnRunner().StdTxn(c.Context(), txn)
	c.Assert(err, tc.ErrorIsNil)
	return fsUUID
}

type stubCharm struct {
	name        string
	subordinate bool
}

func (s *stubCharm) Meta() *internalcharm.Meta {
	name := s.name
	if name == "" {
		name = "test"
	}
	return &internalcharm.Meta{
		Name:        name,
		Subordinate: s.subordinate,
		Resources: map[string]charmresource.Meta{
			"buzz": {
				Name:        "buzz",
				Type:        charmresource.TypeFile,
				Path:        "/path/to/buzz.tgz",
				Description: "buzz description",
			},
		},
	}
}

func (s *stubCharm) Manifest() *internalcharm.Manifest {
	return &internalcharm.Manifest{
		Bases: []internalcharm.Base{{
			Name: "ubuntu",
			Channel: internalcharm.Channel{
				Risk: internalcharm.Stable,
			},
			Architectures: []string{"amd64"},
		}},
	}
}

func (s *stubCharm) Config() *internalcharm.ConfigSpec {
	return &internalcharm.ConfigSpec{
		Options: map[string]internalcharm.Option{
			"foo": {
				Type:    "string",
				Default: "bar",
			},
		},
	}
}

func (s *stubCharm) Actions() *internalcharm.Actions {
	return nil
}

func (s *stubCharm) Revision() int {
	return 0
}

func (s *stubCharm) Version() string {
	return ""
}

type appProvider struct {
	applicationservice.Provider
	applicationservice.CAASProvider
}

func (appProvider) PrecheckInstance(ctx context.Context, args environs.PrecheckInstanceParams) error {
	return nil
}

func (appProvider) ConstraintsValidator(ctx context.Context) (constraints.Validator, error) {
	return constraints.NewValidator(), nil
}

func (appProvider) Application(string, caas.DeploymentType) caas.Application {
	return &caasApplication{}
}

type caasApplication struct {
	caas.Application
}

func (caasApplication) Units() ([]caas.Unit, error) {
	return []caas.Unit{{
		Id: "some-app-0",
	}}, nil
}

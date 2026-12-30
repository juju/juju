// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package operation_test

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/juju/clock"
	"github.com/juju/tc"

	"github.com/juju/juju/core/changestream"
	coremachine "github.com/juju/juju/core/machine"
	corestatus "github.com/juju/juju/core/status"
	coreunit "github.com/juju/juju/core/unit"
	coreunittesting "github.com/juju/juju/core/unit/testing"
	"github.com/juju/juju/core/watcher/watchertest"
	"github.com/juju/juju/domain"
	"github.com/juju/juju/domain/operation/internal"
	"github.com/juju/juju/domain/operation/service"
	"github.com/juju/juju/domain/operation/state"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	internaluuid "github.com/juju/juju/internal/uuid"
)

type watcherSuite struct {
	changestreamtesting.ModelSuite

	svc *service.WatchableService
}

func TestWatcherSuite(t *testing.T) {
	tc.Run(t, &watcherSuite{})
}

func (s *watcherSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)

	// Setup the watcher factory for the "operation" namespace.
	factory := changestream.NewWatchableDBFactoryForNamespace(s.GetWatchableDB, "operation")
	s.svc = service.NewWatchableService(
		state.NewState(
			s.TxnRunnerFactory(),
			clock.WallClock,
			loggertesting.WrapCheckLog(c),
		),
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
		nil, // object store not needed for these tests.
		nil, // leadership service not needed for these tests.
		domain.NewWatcherFactory(factory, loggertesting.WrapCheckLog(c)),
	)
}

func (s *watcherSuite) TestWatchUnitTaskNotificationsCreation(c *tc.C) {
	unitName := "foo/0"
	unitUUID := s.addUnit(c, unitName)

	operationUUID := s.addOperation(c)
	task0UUID := s.addOperationTaskWithID(c, operationUUID, "task-0", corestatus.Pending)
	task1UUID := s.addOperationTaskWithID(c, operationUUID, "task-1", corestatus.Pending)
	s.addOperationUnitTask(c, task0UUID, unitUUID)
	s.addOperationUnitTask(c, task1UUID, unitUUID)

	unitNameParsed := coreunittesting.GenNewName(c, unitName)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchUnitTaskNotifications(c.Context(), unitNameParsed)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Change one task to running.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, task0UUID, corestatus.Running)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})
	// Change the other to cancelled.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, task1UUID, corestatus.Cancelled)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Initial event: both pending tasks should be emitted.
	harness.Run(c, []string{"task-0", "task-1"})
}

func (s *watcherSuite) TestWatchUnitTaskNotificationsCreateRunning(c *tc.C) {
	unitName := "bar/0"
	unitUUID := s.addUnit(c, unitName)
	operationUUID := s.addOperation(c)
	task0UUID := s.addOperationTaskWithID(c, operationUUID, "task-0", corestatus.Running)
	task1UUID := s.addOperationTaskWithID(c, operationUUID, "task-1", corestatus.Running)
	s.addOperationUnitTask(c, task0UUID, unitUUID)
	s.addOperationUnitTask(c, task1UUID, unitUUID)

	unitNameParsed := coreunittesting.GenNewName(c, unitName)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchUnitTaskNotifications(c.Context(), unitNameParsed)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Complete one task, no emitted event.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, task0UUID, corestatus.Completed)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Initial event: empty.
	harness.Run(c, nil)
}

func (s *watcherSuite) TestWatchUnitTaskNotificationsMixedPendingAndNonPending(c *tc.C) {
	unitName := "baz/0"
	unitUUID := s.addUnit(c, unitName)
	// Create both pending and non-pending tasks
	operationUUID := s.addOperation(c)
	task0UUID := s.addOperationTaskWithID(c, operationUUID, "task-0", corestatus.Pending)
	task1UUID := s.addOperationTaskWithID(c, operationUUID, "task-1", corestatus.Running)
	s.addOperationUnitTask(c, task0UUID, unitUUID)
	s.addOperationUnitTask(c, task1UUID, unitUUID)

	unitNameParsed := coreunittesting.GenNewName(c, unitName)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchUnitTaskNotifications(c.Context(), unitNameParsed)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Change pending task to aborting, emitted event.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, task1UUID, corestatus.Aborting)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(watchertest.StringSliceAssert[string]("task-1"))
	})

	// Initial event: only non-pending tasks should be emitted.
	harness.Run(c, []string{"task-0"})
}

func (s *watcherSuite) TestWatchMachineTaskNotificationsCreatePending(c *tc.C) {
	machineName := "0"
	machineUUID := s.addMachine(c, machineName)

	operationUUID := s.addOperation(c)
	task0UUID := s.addOperationTaskWithID(c, operationUUID, "task-0", corestatus.Pending)
	task1UUID := s.addOperationTaskWithID(c, operationUUID, "task-1", corestatus.Pending)
	s.addOperationMachineTask(c, task0UUID, machineUUID)
	s.addOperationMachineTask(c, task1UUID, machineUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchMachineTaskNotifications(c.Context(), coremachine.Name(machineName))
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Complete the running task.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, task1UUID, corestatus.Completed)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Initial event: all tasks should be emitted (both pending).
	harness.Run(c, []string{"task-0", "task-1"})
}

func (s *watcherSuite) TestWatchMachineTaskNotificationsPendingToAborting(c *tc.C) {
	machineName := "1"
	machineUUID := s.addMachine(c, machineName)

	operationUUID := s.addOperation(c)
	taskUUID := s.addOperationTaskWithID(c, operationUUID, "task-0", corestatus.Pending)
	s.addOperationMachineTask(c, taskUUID, machineUUID)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchMachineTaskNotifications(c.Context(), coremachine.Name(machineName))
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	// Change to aborting, no change emitted.
	harness.AddTest(c, func(c *tc.C) {
		s.setTaskStatus(c, taskUUID, corestatus.Aborting)
	}, func(w watchertest.WatcherC[[]string]) {
		w.AssertNoChange()
	})

	// Initial event: pending task should be emitted for machines.
	harness.Run(c, []string{"task-0"})
}

func (s *watcherSuite) TestWatchUnitTaskNotificationsNotFound(c *tc.C) {
	unitNameParsed, err := coreunit.NewName("missing/0")
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.svc.WatchUnitTaskNotifications(c.Context(), unitNameParsed)
	c.Assert(err, tc.ErrorMatches, `.*unit "missing/0" not found.*`)
}

func (s *watcherSuite) TestWatchMachineTaskNotificationsNotFound(c *tc.C) {
	_, err := s.svc.WatchMachineTaskNotifications(c.Context(), coremachine.Name("999"))
	c.Assert(err, tc.ErrorMatches, `.*machine "999" not found.*`)
}

func (s *watcherSuite) TestWatchTaskLogs(c *tc.C) {
	// Arrange
	operationUUID := s.addOperation(c)
	taskID := "task-0"
	taskUUID := s.addOperationTaskWithID(c, operationUUID, taskID, corestatus.Running)
	logMessages := []string{
		"task one",
		"task two",
	}
	initialLogStrings := s.addOperationTaskLogs(c, taskUUID.String(), logMessages)

	s.AssertChangeStreamIdle(c, "before watcher start")
	watcher, err := s.svc.WatchTaskLogs(c.Context(), taskID)
	c.Assert(err, tc.ErrorIsNil)
	harness := watchertest.NewHarness(s, watchertest.NewWatcherC(c, watcher))

	var expectedLogStrings []string
	harness.AddTest(c, func(c *tc.C) {
		messages := make([]string, 15)
		for i := range 15 {
			messages[i] = fmt.Sprintf("task %d", i)
		}
		expectedLogStrings = s.addOperationTaskLogs(c, taskUUID.String(), messages)
	}, func(w watchertest.WatcherC[[]string]) {
		w.Check(
			watchertest.StringSliceAssert[string](expectedLogStrings...),
		)
	})

	harness.Run(c, initialLogStrings)
}

// runQuery is a helper method to run SQL queries, copying the pattern from state tests.
func (s *watcherSuite) runQuery(c *tc.C, query string, args ...any) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// addUnit creates a unit with all required dependencies, copying the pattern from state tests.
func (s *watcherSuite) addUnit(c *tc.C, unitName string) internaluuid.UUID {
	appUUID := internaluuid.MustNewUUID().String()
	charmUUID := internaluuid.MustNewUUID().String()
	spaceUUID := internaluuid.MustNewUUID().String()
	netNodeUUID := internaluuid.MustNewUUID().String()

	// Extract application name from unit name (e.g., "test-app/0" -> "test-app")
	appName := unitName
	if before, _, ok := strings.Cut(unitName, "/"); ok {
		appName = before
	}

	// Insert net_node first
	s.runQuery(c, `
INSERT INTO net_node (uuid)
VALUES ($1)`, netNodeUUID)

	// Insert space first (use unique name to avoid conflicts)
	spaceName := "test-space-" + spaceUUID[:8]
	s.runQuery(c, `
INSERT INTO space (uuid, name)
VALUES ($1, $2)`, spaceUUID, spaceName)

	// Insert charm (use unique name to avoid conflicts)
	charmName := "test-charm-" + charmUUID[:8]
	s.runQuery(c, `
INSERT INTO charm (uuid, source_id, reference_name, revision, available)
VALUES ($1, 1, $2, 1, true)`, charmUUID, charmName)

	// Insert application with extracted name from unit name
	s.runQuery(c, `
INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid)
VALUES ($1, $2, $3, $4, $5)`, appUUID, appName, "0", charmUUID, spaceUUID)

	unitUUID := internaluuid.MustNewUUID()
	// Insert unit
	s.runQuery(c, `
INSERT INTO unit (uuid, name, life_id, application_uuid, net_node_uuid, charm_uuid)
VALUES ($1, $2, $3, $4, $5, $6)`, unitUUID.String(), unitName, "0", appUUID, netNodeUUID, charmUUID)
	return unitUUID
}

// addMachine creates a machine with all required dependencies, copying the pattern from state tests.
func (s *watcherSuite) addMachine(c *tc.C, machineName string) internaluuid.UUID {
	netNodeUUID := internaluuid.MustNewUUID().String()

	// Insert net_node first
	s.runQuery(c, `
INSERT INTO net_node (uuid)
VALUES ($1)`, netNodeUUID)

	machineUUID := internaluuid.MustNewUUID()
	// Insert machine
	s.runQuery(c, `
INSERT INTO machine (uuid, name, life_id, net_node_uuid)
VALUES ($1, $2, $3, $4)`, machineUUID.String(), machineName, "0", netNodeUUID)

	return machineUUID
}

// addOperation creates an operation, copying the pattern from state tests.
func (s *watcherSuite) addOperation(c *tc.C) internaluuid.UUID {
	uuid := internaluuid.MustNewUUID()
	s.runQuery(c, `
INSERT INTO operation (uuid, operation_id, summary, enqueued_at, parallel, execution_group)
VALUES ($1, 1, 'test-operation', datetime('now'), false, 'test-group')`, uuid.String())
	return uuid
}

// addOperationTaskWithID creates an operation task with specific ID and status, copying the pattern from state tests.
func (s *watcherSuite) addOperationTaskWithID(c *tc.C, operationUUID internaluuid.UUID, taskID string, status corestatus.Status) internaluuid.UUID {
	uuid := internaluuid.MustNewUUID()
	s.runQuery(c, `
INSERT INTO operation_task (uuid, operation_uuid, task_id, enqueued_at)
VALUES ($1, $2, $3, datetime('now'))`, uuid.String(), operationUUID.String(), taskID)
	s.runQuery(c, `
INSERT INTO operation_task_status (task_uuid, status_id)
SELECT $1, id FROM operation_task_status_value WHERE status = $2`, uuid.String(), string(status))
	return uuid
}

// addOperationUnitTask links an operation task to a unit, copying the pattern from state tests.
func (s *watcherSuite) addOperationUnitTask(c *tc.C, taskUUID, unitUUID internaluuid.UUID) {
	s.runQuery(c, `
INSERT INTO operation_unit_task (task_uuid, unit_uuid)
VALUES ($1, $2)`, taskUUID.String(), unitUUID.String())
}

// addOperationMachineTask links an operation task to a machine, copying the pattern from state tests.
func (s *watcherSuite) addOperationMachineTask(c *tc.C, taskUUID, machineUUID internaluuid.UUID) {
	s.runQuery(c, `
INSERT INTO operation_machine_task (task_uuid, machine_uuid)
VALUES ($1, $2)`, taskUUID.String(), machineUUID.String())
}

// setTaskStatus updates the status of an existing task.
func (s *watcherSuite) setTaskStatus(c *tc.C, taskUUID internaluuid.UUID, status corestatus.Status) {
	s.runQuery(c, `
UPDATE operation_task_status
SET status_id = (SELECT id FROM operation_task_status_value WHERE status = $1),
    updated_at = datetime('now')
WHERE task_uuid = $2
`, string(status), taskUUID.String())
}

// addOperationTaskLogs inserts a batch of log messages for a task in a single transaction.
func (s *watcherSuite) addOperationTaskLogs(c *tc.C, taskUUID string, contents []string) []string {
	results := make([]string, 0, len(contents))

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		results = nil

		for _, content := range contents {
			date := time.Now().UTC()

			_, err := tx.ExecContext(ctx, `
INSERT INTO operation_task_log (task_uuid, content, created_at) VALUES ($1, $2, $3)
`, taskUUID, content, date)
			if err != nil {
				return err
			}

			str, err := internal.TaskLogMessage{
				Message:   content,
				Timestamp: date,
			}.TransformToCore().Encode()
			if err != nil {
				return err
			}
			results = append(results, str)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return results
}

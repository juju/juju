// Copyright 2025 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	"github.com/juju/juju/core/instance"
	corelife "github.com/juju/juju/core/life"
	coremachine "github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	corenetwork "github.com/juju/juju/core/network"
	corerelation "github.com/juju/juju/core/relation"
	corerelationtesting "github.com/juju/juju/core/relation/testing"
	corestatus "github.com/juju/juju/core/status"
	coreunit "github.com/juju/juju/core/unit"
	unittesting "github.com/juju/juju/core/unit/testing"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment"
	"github.com/juju/juju/domain/life"
	domainmachine "github.com/juju/juju/domain/machine"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	machinestate "github.com/juju/juju/domain/machine/state"
	modelerrors "github.com/juju/juju/domain/model/errors"
	domainnetwork "github.com/juju/juju/domain/network"
	networkservice "github.com/juju/juju/domain/network/service"
	networkstate "github.com/juju/juju/domain/network/state"
	"github.com/juju/juju/domain/status"
	statuserrors "github.com/juju/juju/domain/status/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type modelStateSuite struct {
	baseSuite

	state *ModelState
}

func TestModelStateSuite(t *testing.T) {
	tc.Run(t, &modelStateSuite{})
}

func (s *modelStateSuite) SetUpTest(c *tc.C) {
	s.baseSuite.SetUpTest(c)

	_, err := s.DB().ExecContext(c.Context(), "INSERT INTO availability_zone VALUES('deadbeef-0bad-400d-8000-4b1d0d06f00d', 'az-1')")
	c.Assert(err, tc.ErrorIsNil)

	s.state = NewModelState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c))
}

func (s *modelStateSuite) TestGetModelStatusInfo(c *tc.C) {
	modelUUID := tc.Must0(c, model.NewUUID)
	controllerUUID, err := uuid.NewUUID()
	c.Check(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, credential_owner)
VALUES (?, ?, 'test', 'prod', 'iaas', 'test-model', 'ec2', 'owner')
		`, modelUUID.String(), controllerUUID.String())
		return err
	})
	c.Check(err, tc.ErrorIsNil)

	modelInfo, err := s.state.GetModelStatusInfo(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelInfo.Type, tc.Equals, model.IAAS)
}

func (s *modelStateSuite) TestGetModelStatusInfoNotFound(c *tc.C) {
	state := NewModelState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelStatusInfo(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelStateSuite) TestIsControllerModelNotControllerModel(c *tc.C) {
	modelUUID := tc.Must0(c, model.NewUUID)
	controllerUUID, err := uuid.NewUUID()
	c.Check(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, credential_owner)
VALUES (?, ?, 'test', 'prod', 'iaas', 'test-model', 'ec2', 'owner')
		`, modelUUID.String(), controllerUUID.String())
		return err
	})
	c.Check(err, tc.ErrorIsNil)

	isControllerModel, err := s.state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isControllerModel, tc.IsFalse)
}

func (s *modelStateSuite) TestIsControllerModel(c *tc.C) {
	modelUUID := tc.Must0(c, model.NewUUID)
	controllerUUID, err := uuid.NewUUID()
	c.Check(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, credential_owner, is_controller_model)
VALUES (?, ?, 'test', 'prod', 'iaas', 'test-model', 'ec2', 'owner', true)
		`, modelUUID.String(), controllerUUID.String())
		return err
	})
	c.Check(err, tc.ErrorIsNil)

	isControllerModel, err := s.state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isControllerModel, tc.IsTrue)
}

func (s *modelStateSuite) TestIsControllerModelNotFound(c *tc.C) {
	state := NewModelState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c))

	_, err := state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelStateSuite) TestGetAllRelationStatuses(c *tc.C) {
	// Arrange: add two relation, one with a status, but not the second one.
	now := time.Now().Truncate(time.Minute).UTC()

	relationID := 7
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, relationID)
	_ = s.addRelationWithLifeAndID(c, corelife.Alive, 8)

	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Suspended, "this is a test", now)

	// Act
	result, err := s.state.GetAllRelationStatuses(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.DeepEquals, []status.RelationStatusInfo{{
		RelationUUID: relationUUID,
		RelationID:   relationID,
		StatusInfo: status.StatusInfo[status.RelationStatusType]{
			Status:  status.RelationStatusTypeSuspended,
			Message: "this is a test",
			Since:   &now,
		},
	}})
}

func (s *modelStateSuite) TestGetAllRelationStatusesNone(c *tc.C) {
	// Act
	result, err := s.state.GetAllRelationStatuses(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetApplicationUUIDByName(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	gotID, err := s.state.GetApplicationUUIDByName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotID, tc.Equals, id)
}

func (s *modelStateSuite) TestGetApplicationUUIDByNameNotFound(c *tc.C) {
	_, err := s.state.GetApplicationUUIDByName(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestGetApplicationUUIDAndNameByUnitName(c *tc.C) {
	expectedAppUUID, _ := s.createIAASApplicationWithNUnits(c, "foo", 1)

	appUUID, appName, err := s.state.GetApplicationUUIDAndNameByUnitName(c.Context(), coreunit.Name("foo/0"))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(appUUID, tc.Equals, expectedAppUUID)
	c.Check(appName, tc.Equals, "foo")
}

func (s *modelStateSuite) TestGetApplicationUUIDAndNameByUnitNameNotFound(c *tc.C) {
	_, _, err := s.state.GetApplicationUUIDAndNameByUnitName(c.Context(), "failme")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestSetApplicationStatus(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err := s.state.SetApplicationStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status, err := s.state.GetApplicationStatus(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetApplicationStatusMultipleTimes(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	err := s.state.SetApplicationStatus(c.Context(), id, status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusBlocked,
		Message: "blocked",
		Since:   new(time.Now().UTC()),
	})
	c.Assert(err, tc.ErrorIsNil)

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err = s.state.SetApplicationStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status, err := s.state.GetApplicationStatus(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetApplicationStatusWithNoData(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Since:   new(now),
	}

	err := s.state.SetApplicationStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status, err := s.state.GetApplicationStatus(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetApplicationStatusApplicationNotFound(c *tc.C) {
	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err := s.state.SetApplicationStatus(c.Context(), "foo", expected)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestSetApplicationStatusInvalidStatus(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status: status.WorkloadStatusType(99),
	}

	err := s.state.SetApplicationStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorMatches, `unknown status.*`)
}

func (s *modelStateSuite) TestGetApplicationStatusApplicationNotFound(c *tc.C) {
	_, err := s.state.GetApplicationStatus(c.Context(), "foo")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestGetApplicationStatusNotSet(c *tc.C) {
	id, _ := s.createIAASApplication(c, "foo", life.Alive, nil)

	sts, err := s.state.GetApplicationStatus(c.Context(), id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(sts, tc.DeepEquals, status.StatusInfo[status.WorkloadStatusType]{
		Status: status.WorkloadStatusUnset,
	})
}

func (s *modelStateSuite) TestSetOperatorStatus(c *tc.C) {
	id, _ := s.createCAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err := s.state.SetOperatorStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status := s.getOperatorStatus(c, id)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetOperatorStatusMultipleTimes(c *tc.C) {
	id, _ := s.createCAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	err := s.state.SetOperatorStatus(c.Context(), id, status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusBlocked,
		Message: "blocked",
		Since:   new(time.Now().UTC()),
	})
	c.Assert(err, tc.ErrorIsNil)

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err = s.state.SetOperatorStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status := s.getOperatorStatus(c, id)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetOperatorStatusWithNoData(c *tc.C) {
	id, _ := s.createCAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Since:   new(now),
	}

	err := s.state.SetOperatorStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorIsNil)

	status := s.getOperatorStatus(c, id)
	c.Check(status, tc.DeepEquals, expected)
}

func (s *modelStateSuite) TestSetOperatorStatusApplicationNotFound(c *tc.C) {
	now := time.Now().UTC()
	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "message",
		Data:    []byte("data"),
		Since:   new(now),
	}

	err := s.state.SetOperatorStatus(c.Context(), "foo", expected)
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestSetOperatorStatusInvalidStatus(c *tc.C) {
	id, _ := s.createCAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	expected := status.StatusInfo[status.WorkloadStatusType]{
		Status: status.WorkloadStatusType(99),
	}

	err := s.state.SetOperatorStatus(c.Context(), id, expected)
	c.Assert(err, tc.ErrorMatches, `unknown status.*`)
}

func (s *modelStateSuite) TestSetRelationStatus(c *tc.C) {
	// Arrange: Create relation and statuses.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Joining, "", now)

	sts := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: "message",
		Since:   new(now),
	}

	// Act:
	err := s.state.SetRelationStatus(c.Context(), relationUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, sts)
}

// TestSetRelationStatusMultipleTimes sets the status multiple times to ensure
// that it is updated correctly the second time.
func (s *modelStateSuite) TestSetRelationStatusMultipleTimes(c *tc.C) {
	// Arrange: Add relation and create statuses.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Joining, "", now)

	sts1 := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: "message",
		Since:   new(now),
	}

	sts2 := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeBroken,
		Message: "message2",
		Since:   new(now),
	}

	// Act: Set status twice.
	err := s.state.SetRelationStatus(c.Context(), relationUUID, sts1)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetRelationStatus(c.Context(), relationUUID, sts2)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, sts2)
}

// TestSetRelationStatusInvalidTransition checks that an invalid relation status
// transition is blocked.
func (s *modelStateSuite) TestSetRelationStatusInvalidTransition(c *tc.C) {
	// Arrange: Add relation and set status to broken.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Broken, "", now)

	// Arrange: Create joining status, which cannot be transitioned to from broken.
	sts := status.StatusInfo[status.RelationStatusType]{
		Status: status.RelationStatusTypeJoining,
		Since:  new(now),
	}

	// Act: Change status to suspended.
	err := s.state.SetRelationStatus(c.Context(), relationUUID, sts)

	// Assert:
	c.Assert(err, tc.ErrorIs, statuserrors.RelationStatusTransitionNotValid)
}

// TestSetRelationStatusSuspendingToSuspended checks that the message from
// Suspending status is preserved when the status is updated to Suspended.
func (s *modelStateSuite) TestSetRelationStatusSuspendingToSuspended(c *tc.C) {
	// Arrange: Add relation and create suspending status with message.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	message := "suspending message"
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Suspending, message, now)

	// Arrange: Create suspended status without message to set.
	suspendedStatus := status.StatusInfo[status.RelationStatusType]{
		Status: status.RelationStatusTypeSuspended,
		Since:  new(now),
	}

	// Act: Change status to suspended.
	err := s.state.SetRelationStatus(c.Context(), relationUUID, suspendedStatus)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: message,
		Since:   new(now),
	})
}

func (s *modelStateSuite) TestSetRelationStatusRelationNotFound(c *tc.C) {
	// Arrange: Create relation and statuses.
	sts := status.StatusInfo[status.RelationStatusType]{
		Since: new(time.Now().UTC()),
	}

	// Act:
	err := s.state.SetRelationStatus(c.Context(), "bad-uuid", sts)

	// Assert:
	c.Assert(err, tc.ErrorIs, statuserrors.RelationNotFound)
}

func (s *modelStateSuite) TestSetRemoteRelationStatus(c *tc.C) {
	// Arrange: Create relation and statuses.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Joining, "", now)

	sts := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: "message",
		Since:   new(now),
	}

	// Act:
	err := s.state.SetRemoteRelationStatus(c.Context(), relationUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, sts)
}

func (s *modelStateSuite) TestSetRemoteRelationStatusMultipleTimes(c *tc.C) {
	// Arrange: Add relation and create statuses.
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Joining, "", now)

	sts1 := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: "message",
		Since:   new(now),
	}

	sts2 := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeBroken,
		Message: "message2",
		Since:   new(now),
	}

	// Act: Set status twice.
	err := s.state.SetRemoteRelationStatus(c.Context(), relationUUID, sts1)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetRemoteRelationStatus(c.Context(), relationUUID, sts2)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, sts2)
}

func (s *modelStateSuite) TestSetRemoteRelationStatusRelationNotFound(c *tc.C) {
	// Arrange: Create relation and statuses.
	sts := status.StatusInfo[status.RelationStatusType]{
		Since: new(time.Now().UTC()),
	}

	// Act:
	err := s.state.SetRemoteRelationStatus(c.Context(), "bad-uuid", sts)

	// Assert:
	c.Assert(err, tc.ErrorIs, statuserrors.RelationNotFound)
}

func (s *modelStateSuite) TestGetRelationUUIDByID(c *tc.C) {
	relationID := 7
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, relationID)

	gotUUID, err := s.state.GetRelationUUIDByID(c.Context(), relationID)
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(gotUUID, tc.Equals, relationUUID)
}

func (s *modelStateSuite) TestGetRelationUUIDByIDNotFound(c *tc.C) {
	_, err := s.state.GetRelationUUIDByID(c.Context(), 666)
	c.Assert(err, tc.ErrorIs, statuserrors.RelationNotFound)
}

func (s *modelStateSuite) TestImportRelationStatus(c *tc.C) {
	// Arrange: Create relation and statuses.
	relationID := 7
	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, relationID)
	now := time.Now().UTC()
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Joining, "", now)

	sts := status.StatusInfo[status.RelationStatusType]{
		Status:  status.RelationStatusTypeSuspended,
		Message: "message",
		Since:   new(now),
	}

	// Act:
	err := s.state.ImportRelationStatus(c.Context(), relationUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	// Assert:
	foundStatus := s.getRelationStatus(c, relationUUID)
	c.Assert(foundStatus, tc.DeepEquals, sts)
}

func (s *modelStateSuite) TestImportRelationStatusRelationNotFound(c *tc.C) {
	// Arrange: Create relation and statuses.
	sts := status.StatusInfo[status.RelationStatusType]{
		Since: new(time.Now().UTC()),
	}

	// Act:
	err := s.state.ImportRelationStatus(c.Context(), corerelationtesting.GenRelationUUID(c), sts)

	// Assert:
	c.Assert(err, tc.ErrorIs, statuserrors.RelationNotFound)
}

func (s *modelStateSuite) getRelationStatus(c *tc.C, relationUUID corerelation.UUID) status.StatusInfo[status.RelationStatusType] {
	var (
		statusType int
		message    string
		updated_at *time.Time
	)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRow(`
SELECT relation_status_type_id, message, updated_at
FROM   relation_status
WHERE  relation_uuid = ?
`, relationUUID).Scan(&statusType, &message, &updated_at)
	})
	c.Assert(err, tc.ErrorIsNil)
	encodedStatus, err := status.DecodeRelationStatus(statusType)
	c.Assert(err, tc.ErrorIsNil)
	return status.StatusInfo[status.RelationStatusType]{
		Status:  encodedStatus,
		Message: message,
		Since:   updated_at,
	}
}

func (s *modelStateSuite) TestSetK8sPodStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	status := status.StatusInfo[status.K8sPodStatusType]{
		Status:  status.K8sPodStatusRunning,
		Message: "it's running",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return s.state.setK8sPodStatus(ctx, tx, unitUUID, status)
	})
	c.Assert(err, tc.ErrorIsNil)
	s.assertUnitStatus(
		c, "k8s_pod", unitUUID, int(status.Status), status.Message, status.Since, status.Data)
}

func (s *modelStateSuite) TestSetUnitAgentStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	status := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusExecuting,
		Message: "it's executing",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitAgentStatus(c.Context(), unitUUID, status)
	c.Assert(err, tc.ErrorIsNil)
	s.assertUnitStatus(
		c, "unit_agent", unitUUID, int(status.Status), status.Message, status.Since, status.Data)
}

func (s *modelStateSuite) TestSetUnitAgentStatusNotFound(c *tc.C) {
	status := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusExecuting,
		Message: "it's executing",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	unitUUID := unittesting.GenUnitUUID(c)

	err := s.state.SetUnitAgentStatus(c.Context(), unitUUID, status)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestGetUnitAgentStatusUnset(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	_, err := s.state.GetUnitAgentStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitStatusNotFound)
}

func (s *modelStateSuite) TestGetUnitAgentStatusDead(c *tc.C) {
	_, unitUUIDs := s.createSubordinateIAASApplication(
		c, "foo", life.Dead, s.workloadStatus(time.Now()),
		s.createIAASUnitArg(c),
	)
	unitUUID := unitUUIDs[0]

	_, err := s.state.GetUnitAgentStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitIsDead)
}

func (s *modelStateSuite) TestGetUnitAgentStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	status := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusExecuting,
		Message: "it's executing",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitAgentStatus(c.Context(), unitUUID, status)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetUnitAgentStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)
}

func (s *modelStateSuite) TestGetUnitAgentStatusPresent(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	c.Assert(len(unitUUIDs), tc.Equals, 1)
	unitUUID := unitUUIDs[0]

	status := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusExecuting,
		Message: "it's executing",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitAgentStatus(c.Context(), unitUUID, status)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetUnitPresence(c.Context(), coreunit.Name("foo/0"), "token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetUnitAgentStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsTrue)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)

	err = s.state.DeleteUnitPresence(c.Context(), coreunit.Name("foo/0"))
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetUnitAgentStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)
}

func (s *modelStateSuite) TestGetMachineAgentStatusPresent(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	status := status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "it's starting",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetMachineStatus(c.Context(), "0", status)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetMachinePresence(c.Context(), coremachine.Name("0"), "token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetMachineStatus(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsTrue)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)

	err = s.state.DeleteMachinePresence(c.Context(), coremachine.Name("0"))
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetMachineStatus(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)
}

// TestDeleteMachinePresenceWithToken covers a machine agent that logs in
// again before its previous connection is closed. The old connection leaving
// must not remove the presence recorded by the new one, but the new one
// leaving must.
func (s *modelStateSuite) TestDeleteMachinePresenceWithToken(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	err := s.state.SetMachinePresence(c.Context(), coremachine.Name("0"), "old-token")
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetMachinePresence(c.Context(), coremachine.Name("0"), "new-token")
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.DeleteMachinePresenceWithToken(c.Context(), coremachine.Name("0"), "old-token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetMachineStatus(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsTrue)

	err = s.state.DeleteMachinePresenceWithToken(c.Context(), coremachine.Name("0"), "new-token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetMachineStatus(c.Context(), "0")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsFalse)
}

func (s *modelStateSuite) TestDeleteMachinePresenceWithTokenNotFound(c *tc.C) {
	err := s.state.DeleteMachinePresenceWithToken(c.Context(), coremachine.Name("666"), "token")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) TestGetMachineAgentStatusPresentViaChildMachine(c *tc.C) {
	_, parentName, _, childName := s.createContainerMachine(c)

	status := status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "it's starting",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetMachineStatus(c.Context(), parentName.String(), status)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetMachinePresence(c.Context(), childName, "token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetMachineStatus(c.Context(), parentName.String())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsTrue)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)

	err = s.state.DeleteMachinePresence(c.Context(), childName)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetMachineStatus(c.Context(), parentName.String())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, status)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusUnitNotFound(c *tc.C) {
	_, err := s.state.GetUnitWorkloadStatus(c.Context(), "missing-uuid")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusDead(c *tc.C) {
	u1 := s.createIAASUnitArg(c)
	_, unitUUIDs := s.createIAASApplication(
		c, "foo", life.Dead, s.workloadStatus(time.Now()), u1,
	)
	unitUUID := unitUUIDs[0]

	_, err := s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitIsDead)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusUnsetStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	_, err := s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitStatusNotFound)
}

func (s *modelStateSuite) TestSetWorkloadStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	sts := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, sts)

	// Run SetUnitWorkloadStatus followed by GetUnitWorkloadStatus to ensure that
	// the new status overwrites the old one.
	sts = status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusTerminated,
		Message: "it's terminated",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}

	err = s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, sts)
}

func (s *modelStateSuite) TestSetUnitWorkloadStatusToError(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	sts := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusError,
		Message: "it's an error!",
		Data:    []byte("some data"),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsFalse)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, sts)
}

func (s *modelStateSuite) TestSetWorkloadStatusPresent(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	sts := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetUnitPresence(c.Context(), coreunit.Name("foo/0"), "token")
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err := s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsTrue)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, sts)

	// Run SetUnitWorkloadStatus followed by GetUnitWorkloadStatus to ensure that
	// the new status overwrites the old one.
	sts = status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusTerminated,
		Message: "it's terminated",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}

	err = s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, sts)
	c.Assert(err, tc.ErrorIsNil)

	gotStatus, err = s.state.GetUnitWorkloadStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatus.Present, tc.IsTrue)
	assertStatusInfoEqual(c, gotStatus.StatusInfo, sts)
}

func (s *modelStateSuite) TestSetUnitWorkloadStatusNotFound(c *tc.C) {
	status := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusTerminated,
		Message: "it's terminated",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}

	err := s.state.SetUnitWorkloadStatus(c.Context(), "missing-uuid", status)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestGetUnitK8sPodStatusUnset(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	sts, err := s.state.GetUnitK8sPodStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(sts, tc.DeepEquals, status.StatusInfo[status.K8sPodStatusType]{
		Status: status.K8sPodStatusUnset,
	})
}

func (s *modelStateSuite) TestGetUnitK8sPodStatusUnitNotFound(c *tc.C) {
	_, err := s.state.GetUnitK8sPodStatus(c.Context(), "missing-uuid")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestGetUnitK8sPodStatusDead(c *tc.C) {
	u1 := s.createCAASUnitArg(c)
	_, unitUUIDs := s.createCAASApplication(
		c, "foo", life.Dead, s.workloadStatus(time.Now()), u1,
	)
	unitUUID := unitUUIDs[0]

	_, err := s.state.GetUnitK8sPodStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitIsDead)
}

func (s *modelStateSuite) TestGetUnitK8sPodStatus(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	now := time.Now()

	err := s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return s.state.setK8sPodStatus(ctx, tx, unitUUID, status.StatusInfo[status.K8sPodStatusType]{
			Status:  status.K8sPodStatusRunning,
			Message: "it's running",
			Data:    []byte(`{"foo": "bar"}`),
			Since:   &now,
		})
	})
	c.Assert(err, tc.ErrorIsNil)

	sts, err := s.state.GetUnitK8sPodStatus(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	assertStatusInfoEqual(c, sts, status.StatusInfo[status.K8sPodStatusType]{
		Status:  status.K8sPodStatusRunning,
		Message: "it's running",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   &now,
	})
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusesForApplication(c *tc.C) {
	appId, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	status := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, status)
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetUnitWorkloadStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(results, tc.HasLen, 1)
	result, ok := results["foo/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(result.Present, tc.IsFalse)
	assertStatusInfoEqual(c, result.StatusInfo, status)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusesForApplicationMultipleUnits(c *tc.C) {
	appId, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 2)
	unitUUID1 := unitUUIDs[0]
	unitUUID2 := unitUUIDs[1]

	status1 := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID1, status1)
	c.Assert(err, tc.ErrorIsNil)

	status2 := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusTerminated,
		Message: "it's terminated",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitWorkloadStatus(c.Context(), unitUUID2, status2)
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetUnitWorkloadStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 2, tc.Commentf("expected 2, got %d", len(results)))

	result1, ok := results["foo/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(result1.Present, tc.IsFalse)
	assertStatusInfoEqual(c, result1.StatusInfo, status1)

	result2, ok := results["foo/1"]
	c.Assert(ok, tc.IsTrue)
	c.Check(result2.Present, tc.IsFalse)
	assertStatusInfoEqual(c, result2.StatusInfo, status2)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusesForApplicationMultipleUnitsPresent(c *tc.C) {
	appId, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 2)
	unitUUID1 := unitUUIDs[0]
	unitUUID2 := unitUUIDs[1]

	status1 := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID1, status1)
	c.Assert(err, tc.ErrorIsNil)

	status2 := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusTerminated,
		Message: "it's terminated",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitWorkloadStatus(c.Context(), unitUUID2, status2)
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetUnitPresence(c.Context(), coreunit.Name("foo/1"), "token")
	c.Assert(err, tc.ErrorIsNil)

	results, err := s.state.GetUnitWorkloadStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 2, tc.Commentf("expected 2, got %d", len(results)))

	result1, ok := results["foo/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(result1.Present, tc.IsFalse)
	assertStatusInfoEqual(c, result1.StatusInfo, status1)

	result2, ok := results["foo/1"]
	c.Assert(ok, tc.IsTrue)
	c.Check(result2.Present, tc.IsTrue)
	assertStatusInfoEqual(c, result2.StatusInfo, status2)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusesForApplicationNotFound(c *tc.C) {
	_, err := s.state.GetUnitWorkloadStatusesForApplication(c.Context(), "missing")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestGetUnitWorkloadStatusesForApplicationNoUnits(c *tc.C) {
	appId, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	results, err := s.state.GetUnitWorkloadStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(results, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetUnitAgentStatusesForApplication(c *tc.C) {
	appID, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 2)
	unitUUID1 := unitUUIDs[0]
	unitUUID2 := unitUUIDs[1]

	status1 := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusExecuting,
		Message: "it's executing",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetUnitAgentStatus(c.Context(), unitUUID1, status1)
	c.Assert(err, tc.ErrorIsNil)

	status2 := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusAllocating,
		Message: "it's allocating m8",
		Data:    []byte(`{"foo": "baz"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitAgentStatus(c.Context(), unitUUID2, status2)
	c.Assert(err, tc.ErrorIsNil)

	gotStatuses, err := s.state.GetUnitAgentStatusesForApplication(c.Context(), appID)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(gotStatuses, tc.HasLen, 2)
	assertStatusInfoEqual(c, gotStatuses[coreunit.Name("foo/0")], status1)
	assertStatusInfoEqual(c, gotStatuses[coreunit.Name("foo/1")], status2)
}

func (s *modelStateSuite) TestGetAllUnitStatusesForApplication(c *tc.C) {
	appId, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]

	workloadStatus := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}
	agentStatus := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusAllocating,
		Message: "it's allocating",
		Data:    []byte(`{"baz": "qux"}`),
		Since:   new(time.Now()),
	}
	k8sPodStatus := status.StatusInfo[status.K8sPodStatusType]{
		Status:  status.K8sPodStatusRunning,
		Message: "it's running",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		err := s.state.setK8sPodStatus(ctx, tx, unitUUID, k8sPodStatus)
		if err != nil {
			return err
		}
		err = s.state.setUnitAgentStatus(ctx, tx, unitUUID, agentStatus)
		if err != nil {
			return err
		}
		err = s.state.setUnitWorkloadStatus(ctx, tx, unitUUID, workloadStatus)
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	fullStatuses, err := s.state.GetAllFullUnitStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(fullStatuses, tc.HasLen, 1)
	fullStatus, ok := fullStatuses["foo/0"]
	c.Assert(ok, tc.IsTrue)

	assertStatusInfoEqual(c, fullStatus.WorkloadStatus, workloadStatus)
	assertStatusInfoEqual(c, fullStatus.AgentStatus, agentStatus)
	assertStatusInfoEqual(c, fullStatus.K8sPodStatus, k8sPodStatus)
}

func (s *modelStateSuite) TestGetUnitK8sPodStatusForApplicationMultipleUnits(c *tc.C) {
	appId, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 2)
	unitUUID1 := unitUUIDs[0]
	unitUUID2 := unitUUIDs[1]

	workloadStatus := status.StatusInfo[status.WorkloadStatusType]{
		Status: status.WorkloadStatusActive,
	}
	agentStatus := status.StatusInfo[status.UnitAgentStatusType]{
		Status: status.UnitAgentStatusIdle,
	}

	status1 := status.StatusInfo[status.K8sPodStatusType]{
		Status:  status.K8sPodStatusRunning,
		Message: "it's running!",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	err := s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		err := s.state.setUnitWorkloadStatus(ctx, tx, unitUUID1, workloadStatus)
		if err != nil {
			return err
		}
		err = s.state.setUnitAgentStatus(ctx, tx, unitUUID1, agentStatus)
		if err != nil {
			return err
		}
		return s.state.setK8sPodStatus(ctx, tx, unitUUID1, status1)
	})
	c.Assert(err, tc.ErrorIsNil)

	status2 := status.StatusInfo[status.K8sPodStatusType]{
		Status:  status.K8sPodStatusBlocked,
		Message: "it's blocked",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		err := s.state.setUnitWorkloadStatus(ctx, tx, unitUUID2, workloadStatus)
		if err != nil {
			return err
		}
		err = s.state.setUnitAgentStatus(ctx, tx, unitUUID2, agentStatus)
		if err != nil {
			return err
		}
		return s.state.setK8sPodStatus(ctx, tx, unitUUID2, status2)
	})
	c.Assert(err, tc.ErrorIsNil)

	fullStatuses, err := s.state.GetAllFullUnitStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(fullStatuses, tc.HasLen, 2)
	result1, ok := fullStatuses["foo/0"]
	c.Assert(ok, tc.IsTrue)
	assertStatusInfoEqual(c, result1.K8sPodStatus, status1)

	result2, ok := fullStatuses["foo/1"]
	c.Assert(ok, tc.IsTrue)
	assertStatusInfoEqual(c, result2.K8sPodStatus, status2)
}

func (s *modelStateSuite) TestGetAllUnitStatusesForApplicationNotFound(c *tc.C) {
	_, err := s.state.GetAllFullUnitStatusesForApplication(c.Context(), "missing")
	c.Assert(err, tc.ErrorIs, applicationerrors.ApplicationNotFound)
}

func (s *modelStateSuite) TestGetAllUnitStatusesForApplicationNoUnits(c *tc.C) {
	appId, _ := s.createIAASApplication(c, "foo", life.Alive, s.workloadStatus(time.Now()))

	fullStatuses, err := s.state.GetAllFullUnitStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(fullStatuses, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllUnitStatusesForApplicationUnitsWithoutStatuses(c *tc.C) {
	appId, _ := s.createIAASApplicationWithNUnits(c, "foo", 2)

	_, err := s.state.GetAllFullUnitStatusesForApplication(c.Context(), appId)
	c.Assert(err, tc.ErrorIs, statuserrors.UnitStatusNotFound)
}

func (s *modelStateSuite) TestGetAllFullUnitStatusesEmptyModel(c *tc.C) {
	res, err := s.state.GetAllUnitWorkloadAgentStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllFullUnitStatusesNotFound(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	_, err := s.state.GetAllUnitWorkloadAgentStatuses(c.Context())
	c.Assert(err, tc.ErrorIs, statuserrors.UnitStatusNotFound)
}

func (s *modelStateSuite) TestGetAllFullUnitStatuses(c *tc.C) {
	_, fooUnitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 2)
	u1UUID := fooUnitUUIDs[0]
	u2UUID := fooUnitUUIDs[1]
	_, barUnitUUIDs := s.createIAASApplicationWithNUnits(c, "bar", 1)
	u3UUID := barUnitUUIDs[0]

	u1Workload := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "u1 is active!",
		Data:    []byte(`{"u1": "workload"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetUnitWorkloadStatus(c.Context(), u1UUID, u1Workload)
	c.Assert(err, tc.ErrorIsNil)

	u1Agent := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusIdle,
		Message: "u1 is idle!",
		Data:    []byte(`{"u1": "agent"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitAgentStatus(c.Context(), u1UUID, u1Agent)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetUnitPresence(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)

	u2Workload := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusBlocked,
		Message: "u2 is blocked!",
		Data:    []byte(`{"u2": "workload"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitWorkloadStatus(c.Context(), u2UUID, u2Workload)
	c.Assert(err, tc.ErrorIsNil)

	u2Agent := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusAllocating,
		Message: "u2 is allocating!",
		Data:    []byte(`{"u2": "agent"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitAgentStatus(c.Context(), u2UUID, u2Agent)
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetUnitPresence(c.Context(), "foo/1", "token")
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.DeleteUnitPresence(c.Context(), "foo/1")
	c.Assert(err, tc.ErrorIsNil)

	u3Workload := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusMaintenance,
		Message: "u3 is maintenance!",
		Data:    []byte(`{"u3": "workload"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitWorkloadStatus(c.Context(), u3UUID, u3Workload)
	c.Assert(err, tc.ErrorIsNil)

	u3Agent := status.StatusInfo[status.UnitAgentStatusType]{
		Status:  status.UnitAgentStatusRebooting,
		Message: "u3 is rebooting!",
		Data:    []byte(`{"u3": "agent"}`),
		Since:   new(time.Now()),
	}
	err = s.state.SetUnitAgentStatus(c.Context(), u3UUID, u3Agent)
	c.Assert(err, tc.ErrorIsNil)

	res, err := s.state.GetAllUnitWorkloadAgentStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(res, tc.HasLen, 3)

	u1Full, ok := res["foo/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(u1Full.WorkloadStatus.Status, tc.Equals, status.WorkloadStatusActive)
	c.Check(u1Full.WorkloadStatus.Message, tc.Equals, "u1 is active!")
	c.Check(u1Full.WorkloadStatus.Data, tc.DeepEquals, []byte(`{"u1": "workload"}`))
	c.Check(u1Full.AgentStatus.Status, tc.Equals, status.UnitAgentStatusIdle)
	c.Check(u1Full.AgentStatus.Message, tc.Equals, "u1 is idle!")
	c.Check(u1Full.AgentStatus.Data, tc.DeepEquals, []byte(`{"u1": "agent"}`))
	c.Check(u1Full.Present, tc.Equals, true)

	u2Full, ok := res["foo/1"]
	c.Assert(ok, tc.IsTrue)
	c.Check(u2Full.WorkloadStatus.Status, tc.Equals, status.WorkloadStatusBlocked)
	c.Check(u2Full.WorkloadStatus.Message, tc.Equals, "u2 is blocked!")
	c.Check(u2Full.WorkloadStatus.Data, tc.DeepEquals, []byte(`{"u2": "workload"}`))
	c.Check(u2Full.AgentStatus.Status, tc.Equals, status.UnitAgentStatusAllocating)
	c.Check(u2Full.AgentStatus.Message, tc.Equals, "u2 is allocating!")
	c.Check(u2Full.AgentStatus.Data, tc.DeepEquals, []byte(`{"u2": "agent"}`))
	c.Check(u2Full.Present, tc.Equals, false)

	u3Full, ok := res["bar/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(u3Full.WorkloadStatus.Status, tc.Equals, status.WorkloadStatusMaintenance)
	c.Check(u3Full.WorkloadStatus.Message, tc.Equals, "u3 is maintenance!")
	c.Check(u3Full.WorkloadStatus.Data, tc.DeepEquals, []byte(`{"u3": "workload"}`))
	c.Check(u3Full.AgentStatus.Status, tc.Equals, status.UnitAgentStatusRebooting)
	c.Check(u3Full.AgentStatus.Message, tc.Equals, "u3 is rebooting!")
	c.Check(u3Full.AgentStatus.Data, tc.DeepEquals, []byte(`{"u3": "agent"}`))
	c.Check(u3Full.Present, tc.Equals, false)
}

func (s *modelStateSuite) TestGetAllUnitWorkloadAgentStatusesIgnoresSyntheticCMRUnits(c *tc.C) {
	_, unitUUIDs := s.createIAASApplicationWithNUnits(c, "foo", 1)
	unitUUID := unitUUIDs[0]
	workloadStatus := status.StatusInfo[status.WorkloadStatusType]{
		Status: status.WorkloadStatusActive,
		Since:  new(time.Now()),
	}
	err := s.state.SetUnitWorkloadStatus(c.Context(), unitUUID, workloadStatus)
	c.Assert(err, tc.ErrorIsNil)

	agentStatus := status.StatusInfo[status.UnitAgentStatusType]{
		Status: status.UnitAgentStatusIdle,
		Since:  new(time.Now()),
	}
	err = s.state.SetUnitAgentStatus(c.Context(), unitUUID, agentStatus)
	c.Assert(err, tc.ErrorIsNil)

	remoteAppUUID, _ := s.createIAASApplicationWithNUnits(c, "remote-app", 1)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET source_id = 2, architecture_id = NULL
WHERE uuid = (SELECT charm_uuid FROM application WHERE uuid = ?)`, remoteAppUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	result, err := s.state.GetAllUnitWorkloadAgentStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(result, tc.HasLen, 1)

	unitStatus, ok := result["foo/0"]
	c.Assert(ok, tc.IsTrue)
	c.Check(unitStatus.WorkloadStatus.Status, tc.Equals, workloadStatus.Status)
	c.Check(unitStatus.AgentStatus.Status, tc.Equals, agentStatus.Status)
	_, ok = result["remote-app/0"]
	c.Check(ok, tc.IsFalse)
}

func (s *modelStateSuite) TestGetAllApplicationStatusesEmptyModel(c *tc.C) {
	statuses, err := s.state.GetAllApplicationStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllApplicationStatusesUnsetStatuses(c *tc.C) {
	s.createIAASApplication(c, "foo", life.Alive, nil,
		s.createIAASUnitArg(c),
	)
	s.createIAASApplication(c, "bar", life.Alive, nil)

	statuses, err := s.state.GetAllApplicationStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllApplicationStatuses(c *tc.C) {
	app1ID, _ := s.createIAASApplicationWithNUnits(c, "foo", 1)
	app2ID, _ := s.createIAASApplication(c, "bar", life.Alive, s.workloadStatus(time.Now()))
	s.createIAASApplication(c, "goo", life.Alive, s.workloadStatus(time.Now()))

	app1Status := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusActive,
		Message: "it's active",
		Data:    []byte(`{"foo": "bar"}`),
		Since:   new(time.Now()),
	}
	app2Status := status.StatusInfo[status.WorkloadStatusType]{
		Status:  status.WorkloadStatusBlocked,
		Message: "it's blocked",
		Data:    []byte(`{"bar": "foo"}`),
		Since:   new(time.Now()),
	}
	err := s.state.SetApplicationStatus(c.Context(), app1ID, app1Status)
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetApplicationStatus(c.Context(), app2ID, app2Status)
	c.Assert(err, tc.ErrorIsNil)

	statuses, err := s.state.GetAllApplicationStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	res1, ok := statuses["foo"]
	c.Assert(ok, tc.IsTrue)
	assertStatusInfoEqual(c, res1, app1Status)

	res2, ok := statuses["bar"]
	c.Assert(ok, tc.IsTrue)
	assertStatusInfoEqual(c, res2, app2Status)
}

func (s *modelStateSuite) TestSetUnitPresence(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 2)

	err := s.state.SetUnitPresence(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)

	var lastSeen time.Time
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT uap.last_seen
FROM   unit_agent_presence AS uap
JOIN   unit AS u ON u.uuid = uap.unit_uuid
WHERE  u.name = ?`, "foo/0").Scan(&lastSeen); err != nil {
			return err
		}
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(lastSeen.IsZero(), tc.IsFalse)
	c.Check(lastSeen.After(time.Now().Add(-time.Minute)), tc.IsTrue)
}

func (s *modelStateSuite) TestSetUnitPresenceNotFound(c *tc.C) {
	err := s.state.SetUnitPresence(c.Context(), "foo/665", "token")
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

func (s *modelStateSuite) TestDeleteUnitPresenceNotFound(c *tc.C) {
	err := s.state.DeleteUnitPresence(c.Context(), "foo/665")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) TestDeleteUnitPresence(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 2)

	err := s.state.SetUnitPresence(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)

	var lastSeen time.Time
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT uap.last_seen
FROM   unit_agent_presence AS uap
JOIN   unit AS u ON u.uuid = uap.unit_uuid
WHERE  u.name = ?`, "foo/0").Scan(&lastSeen); err != nil {
			return err
		}
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(lastSeen.IsZero(), tc.IsFalse)
	c.Check(lastSeen.After(time.Now().Add(-time.Minute)), tc.IsTrue)

	err = s.state.DeleteUnitPresence(c.Context(), "foo/0")
	c.Assert(err, tc.ErrorIsNil)

	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   unit_agent_presence AS uap
JOIN   unit AS u ON u.uuid = uap.unit_uuid
WHERE  u.name = ?`, "foo/0").Scan(&count); err != nil {
			return err
		}
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func (s *modelStateSuite) TestDeleteUnitPresenceWithToken(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	err := s.state.SetUnitPresence(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.DeleteUnitPresenceWithToken(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)

	c.Check(s.countUnitPresence(c, "foo/0"), tc.Equals, 0)
}

// TestDeleteUnitPresenceWithTokenKeepsNewerPresence covers an agent that logs
// in again before its previous connection is closed. The old connection
// leaving must not remove the presence recorded by the new one.
func (s *modelStateSuite) TestDeleteUnitPresenceWithTokenKeepsNewerPresence(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	err := s.state.SetUnitPresence(c.Context(), "foo/0", "old-token")
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetUnitPresence(c.Context(), "foo/0", "new-token")
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.DeleteUnitPresenceWithToken(c.Context(), "foo/0", "old-token")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.countUnitPresence(c, "foo/0"), tc.Equals, 1)

	err = s.state.DeleteUnitPresenceWithToken(c.Context(), "foo/0", "new-token")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.countUnitPresence(c, "foo/0"), tc.Equals, 0)
}

func (s *modelStateSuite) TestDeleteUnitPresenceWithTokenNoPresence(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 1)

	err := s.state.DeleteUnitPresenceWithToken(c.Context(), "foo/0", "token")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) TestDeleteUnitPresenceWithTokenNotFound(c *tc.C) {
	err := s.state.DeleteUnitPresenceWithToken(c.Context(), "foo/665", "token")
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) countUnitPresence(c *tc.C, name coreunit.Name) int {
	var count int
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM   unit_agent_presence AS uap
JOIN   unit AS u ON u.uuid = uap.unit_uuid
WHERE  u.name = ?`, name).Scan(&count)
	})
	c.Assert(err, tc.ErrorIsNil)
	return count
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesNoApplications(c *tc.C) {
	s.insertApplicationStatusModel(c, model.IAAS)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesCMRSyntheticApplication(c *tc.C) {
	s.insertApplicationStatusModel(c, model.IAAS)
	appUUID, _ := s.createIAASApplication(c, "foo", life.Alive, nil)

	// Convert the application to a CMRSyntheticApplication by setting source_id to 2
	// and architecture_id to NULL.

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm SET source_id=2, architecture_id=NULL
WHERE uuid=(SELECT charm_uuid FROM application WHERE uuid=?)`, appUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesNoAppStatuses(c *tc.C) {
	s.insertApplicationStatusModel(c, model.IAAS)
	appUUID, _ := s.createIAASApplication(c, "foo", life.Alive, nil,
		s.createIAASUnitArg(c),
		s.createIAASUnitArg(c),
	)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:   appUUID,
			Life: life.Alive,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					MachineName:     new(coremachine.Name("0")),
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
				"foo/1": {
					Life:            life.Alive,
					ApplicationName: "foo",
					MachineName:     new(coremachine.Name("1")),
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatuses(c *tc.C) {
	s.insertApplicationStatusModel(c, model.IAAS)
	now := time.Now()

	unitUUID := tc.Must(c, coreunit.NewUUID)
	netNodeUUID1 := tc.Must(c, domainnetwork.NewNetNodeUUID)
	u1 := application.AddIAASUnitArg{
		MachineNetNodeUUID: netNodeUUID1,
		MachineUUID:        tc.Must(c, coremachine.NewUUID),
		AddUnitArg: application.AddUnitArg{
			UnitUUID:    unitUUID,
			NetNodeUUID: netNodeUUID1,
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status:  status.UnitAgentStatusIdle,
					Message: "it's idle",
					Data:    []byte(`{"foo": "bar"}`),
					Since:   new(now),
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusActive,
					Message: "it's active",
					Data:    []byte(`{"bar": "foo"}`),
					Since:   new(now),
				},
			},
		},
	}
	unitUUID2 := tc.Must(c, coreunit.NewUUID)
	netNodeUUID2 := tc.Must(c, domainnetwork.NewNetNodeUUID)
	u2 := application.AddIAASUnitArg{
		MachineNetNodeUUID: netNodeUUID2,
		MachineUUID:        tc.Must(c, coremachine.NewUUID),
		AddUnitArg: application.AddUnitArg{
			UnitUUID:    unitUUID2,
			NetNodeUUID: netNodeUUID2,
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status:  status.UnitAgentStatusError,
					Message: "error",
					Data:    []byte(`{"error": "error"}`),
					Since:   new(now),
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusError,
					Message: "also in error",
					Data:    []byte(`{"error": "oh noes"}`),
					Since:   new(now),
				},
			},
		},
	}

	appStatus := s.workloadStatus(now)
	appUUID, _ := s.createIAASApplication(c, "foo", life.Alive, appStatus, u1, u2)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:     appUUID,
			Life:   life.Alive,
			Status: *appStatus,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					MachineName:     new(coremachine.Name("0")),
					AgentStatus: status.StatusInfo[status.UnitAgentStatusType]{
						Status:  status.UnitAgentStatusIdle,
						Message: "it's idle",
						Data:    []byte(`{"foo": "bar"}`),
						Since:   new(now),
					},
					WorkloadStatus: status.StatusInfo[status.WorkloadStatusType]{
						Status:  status.WorkloadStatusActive,
						Message: "it's active",
						Data:    []byte(`{"bar": "foo"}`),
						Since:   new(now),
					},
					K8sPodStatus: status.StatusInfo[status.K8sPodStatusType]{
						Status: status.K8sPodStatusUnset,
						Since:  new(now),
					},
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
				"foo/1": {
					Life:            life.Alive,
					ApplicationName: "foo",
					MachineName:     new(coremachine.Name("1")),
					AgentStatus: status.StatusInfo[status.UnitAgentStatusType]{
						Status:  status.UnitAgentStatusError,
						Message: "error",
						Data:    []byte(`{"error": "error"}`),
						Since:   new(now),
					},
					WorkloadStatus: status.StatusInfo[status.WorkloadStatusType]{
						Status:  status.WorkloadStatusError,
						Message: "also in error",
						Data:    []byte(`{"error": "oh noes"}`),
						Since:   new(now),
					},
					K8sPodStatus: status.StatusInfo[status.K8sPodStatusType]{
						Status: status.K8sPodStatusUnset,
						Since:  new(now),
					},
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesSubordinate(c *tc.C) {
	s.insertApplicationStatusModel(c, model.IAAS)
	now := time.Now()
	u1 := s.createIAASUnitArg(c)
	u2 := s.createIAASUnitArg(c)
	netNodeUUID3 := tc.Must(c, domainnetwork.NewNetNodeUUID)
	u3 := application.AddIAASUnitArg{
		MachineNetNodeUUID: netNodeUUID3,
		MachineUUID:        tc.Must(c, coremachine.NewUUID),
		AddUnitArg: application.AddUnitArg{
			NetNodeUUID: netNodeUUID3,
			UnitStatusArg: application.UnitStatusArg{
				AgentStatus: &status.StatusInfo[status.UnitAgentStatusType]{
					Status:  status.UnitAgentStatusError,
					Message: "error",
					Data:    []byte(`{"error": "error"}`),
					Since:   new(now),
				},
				WorkloadStatus: &status.StatusInfo[status.WorkloadStatusType]{
					Status:  status.WorkloadStatusError,
					Message: "also in error",
					Data:    []byte(`{"error": "oh noes"}`),
					Since:   new(now),
				},
			},
		},
	}

	appStatus := s.workloadStatus(now)
	appUUID0, units0 := s.createIAASApplication(c, "foo", life.Alive, appStatus, u1)
	c.Assert(units0, tc.HasLen, 1)

	appUUID1, units1 := s.createSubordinateIAASApplication(c, "sub", life.Alive, appStatus, u2, u3)
	c.Assert(units1, tc.HasLen, 2)
	for _, unit := range units1 {
		// This will cause the subordinates to have incorrect machine names
		// in the checking code, but we're not setting up full relations. So
		// this ends up being a bit of a hack.
		s.setApplicationSubordinate(c, units0[0], unit)
	}

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:          appUUID0,
			Life:        life.Alive,
			Status:      *appStatus,
			Subordinate: false,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					MachineName:     new(coremachine.Name("0")),
					SubordinateNames: map[coreunit.Name]struct{}{
						"sub/0": {},
						"sub/1": {},
					},
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
		"sub": {
			ID:          appUUID1,
			Life:        life.Alive,
			Status:      *appStatus,
			Subordinate: true,
			CharmLocator: charm.CharmLocator{
				Name:         "sub",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Units: map[coreunit.Name]status.Unit{
				"sub/0": {
					Life:            life.Alive,
					ApplicationName: "sub",
					Subordinate:     true,
					PrincipalName:   new(coreunit.Name("foo/0")),
					CharmLocator: charm.CharmLocator{
						Name:         "sub",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
					MachineName: new(coremachine.Name("1")),
				},
				"sub/1": {
					Life:            life.Alive,
					ApplicationName: "sub",
					Subordinate:     true,
					PrincipalName:   new(coreunit.Name("foo/0")),
					AgentStatus: status.StatusInfo[status.UnitAgentStatusType]{
						Status:  status.UnitAgentStatusError,
						Message: "error",
						Data:    []byte(`{"error": "error"}`),
						Since:   new(now),
					},
					WorkloadStatus: status.StatusInfo[status.WorkloadStatusType]{
						Status:  status.WorkloadStatusError,
						Message: "also in error",
						Data:    []byte(`{"error": "oh noes"}`),
						Since:   new(now),
					},
					K8sPodStatus: status.StatusInfo[status.K8sPodStatusType]{
						Status: status.K8sPodStatusUnset,
						Since:  new(now),
					},
					CharmLocator: charm.CharmLocator{
						Name:         "sub",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
					MachineName: new(coremachine.Name("2")),
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesWorkloadVersion(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	appUUID, unitUUDs := s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
		s.createCAASUnitArg(c),
	)
	c.Assert(unitUUDs, tc.HasLen, 2)
	s.setWorkloadVersion(c, appUUID, unitUUDs[0], "blah")

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:     appUUID,
			Life:   life.Alive,
			Status: *appStatus,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Scale:           new(2),
			WorkloadVersion: new("blah"),
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
					WorkloadVersion: new("blah"),
				},
				"foo/1": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sScaleCountsAliveUnits(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	_, unitUUIDs := s.createCAASApplication(
		c, "foo", life.Alive, nil,
		s.createCAASUnitArg(c),
		s.createCAASUnitArg(c),
	)
	c.Assert(unitUUIDs, tc.HasLen, 2)

	_, err := s.DB().ExecContext(c.Context(),
		"UPDATE unit SET life_id = ? WHERE uuid = ?", life.Dying, unitUUIDs[0].String())
	c.Assert(err, tc.ErrorIsNil)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(statuses, tc.HasLen, 1)
	c.Check(statuses["foo"].Scale, tc.DeepEquals, new(1))

	_, err = s.DB().ExecContext(c.Context(),
		"UPDATE unit SET life_id = ? WHERE uuid = ?", life.Dying, unitUUIDs[1].String())
	c.Assert(err, tc.ErrorIsNil)

	statuses, err = s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(statuses, tc.HasLen, 1)
	c.Check(statuses["foo"].Scale, tc.DeepEquals, new(0))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServiceAddress(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	appUUID, _ := s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id", "1.2.3.4")

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:     appUUID,
			Life:   life.Alive,
			Status: *appStatus,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Scale:            new(1),
			K8sProviderID:    new("provider-id"),
			K8sPublicAddress: new("1.2.3.4"),
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServiceMultipleAddresses(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id",
		"1.2.3.4",
		"1.2.3.5",
	)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.DeepEquals, new("1.2.3.4"))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServiceLocalCloudAddress(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id", "10.0.0.10")

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.DeepEquals, new("10.0.0.10"))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServicePrioritisesPublicAddress(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id",
		"8.8.8.8",
		"10.0.0.10",
	)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.DeepEquals, new("8.8.8.8"))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServicePrioritisesIPv4Address(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id",
		"fd00::10",
		"10.0.0.10",
	)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.DeepEquals, new("10.0.0.10"))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServiceSelectsAlphabeticalAddress(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id",
		"10.0.0.20",
		"10.0.0.10",
	)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.DeepEquals, new("10.0.0.10"))
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesK8sServiceNonLocalAddress(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
	)
	s.setK8sServiceAddress(c, "foo", "provider-id", "255.255.255.255")

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses["foo"].K8sPublicAddress, tc.IsNil)
}

func (s *modelStateSuite) setWorkloadVersion(c *tc.C, appUUID coreapplication.UUID, unitUUID coreunit.UUID, version string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE application_workload_version SET version=? WHERE application_uuid=?`, version, appUUID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE unit_workload_version SET version=? WHERE unit_uuid=?`, version, unitUUID); err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesWithRelations(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	appUUID, _ := s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
		s.createCAASUnitArg(c),
	)

	relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7)
	s.addRelationStatusWithMessage(c, relationUUID, corestatus.Active, "this is a test", now)
	s.addRelationToApplication(c, appUUID, relationUUID)

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:     appUUID,
			Life:   life.Alive,
			Status: *appStatus,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Relations: []corerelation.UUID{
				relationUUID,
			},
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Exposed: true,
			Scale:   new(2),
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
				"foo/1": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitStatusesWithMultipleRelations(c *tc.C) {
	s.insertApplicationStatusModel(c, model.CAAS)
	now := time.Now()
	appStatus := s.workloadStatus(now)
	appUUID, _ := s.createCAASApplication(
		c, "foo", life.Alive, appStatus,
		s.createCAASUnitArg(c),
		s.createCAASUnitArg(c),
	)

	var relations []corerelation.UUID
	for range 3 {
		relationUUID := s.addRelationWithLifeAndID(c, corelife.Alive, 7+len(relations))
		s.addRelationStatusWithMessage(c, relationUUID, corestatus.Active, "this is a test", now)
		s.addRelationToApplication(c, appUUID, relationUUID)
		relations = append(relations, relationUUID)
	}
	sort.Slice(relations, func(i, j int) bool {
		return relations[i].String() < relations[j].String()
	})

	statuses, err := s.state.GetApplicationAndUnitStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.DeepEquals, map[string]status.Application{
		"foo": {
			ID:     appUUID,
			Life:   life.Alive,
			Status: *appStatus,
			CharmLocator: charm.CharmLocator{
				Name:         "foo",
				Revision:     42,
				Source:       "charmhub",
				Architecture: architecture.ARM64,
			},
			Relations: relations,
			Platform: deployment.Platform{
				OSType:       deployment.Ubuntu,
				Channel:      "22.04/stable",
				Architecture: architecture.ARM64,
			},
			Channel: &deployment.Channel{
				Track:  "track",
				Risk:   "stable",
				Branch: "branch",
			},
			Exposed: true,
			Scale:   new(2),
			Units: map[coreunit.Name]status.Unit{
				"foo/0": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
				"foo/1": {
					Life:            life.Alive,
					ApplicationName: "foo",
					CharmLocator: charm.CharmLocator{
						Name:         "foo",
						Revision:     42,
						Source:       "charmhub",
						Architecture: architecture.ARM64,
					},
				},
			},
		},
	})
}

func (s *modelStateSuite) insertApplicationStatusModel(c *tc.C, modelType model.ModelType) {
	cloudType := "ec2"
	if modelType == model.CAAS {
		cloudType = "kubernetes"
	}

	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES (?, ?, 'test', 'prod', ?, 'test-cloud', ?)
	`, s.ModelUUID(), tc.Must(c, uuid.NewUUID).String(), modelType, cloudType)
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) TestGetApplicationAndUnitModelStatuses(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 2)

	appUnitCount, err := s.state.GetApplicationAndUnitModelStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(appUnitCount, tc.DeepEquals, map[string]int{
		"foo": 2,
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitModelStatusesExcludesNonAliveUnits(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 3)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE unit
SET    life_id = CASE name
    WHEN 'foo/1' THEN ?
    WHEN 'foo/2' THEN ?
    ELSE life_id
END
WHERE  name IN ('foo/1', 'foo/2')`, life.Dying, life.Dead)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	appUnitCount, err := s.state.GetApplicationAndUnitModelStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(appUnitCount, tc.DeepEquals, map[string]int{
		"foo": 1,
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitModelStatusesMultiple(c *tc.C) {
	s.createIAASApplicationWithNUnits(c, "foo", 2)
	s.createIAASApplicationWithNUnits(c, "bar", 1)

	appUnitCount, err := s.state.GetApplicationAndUnitModelStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(appUnitCount, tc.DeepEquals, map[string]int{
		"foo": 2,
		"bar": 1,
	})
}

func (s *modelStateSuite) TestGetApplicationAndUnitModelStatusesNoApplication(c *tc.C) {
	appUnitCount, err := s.state.GetApplicationAndUnitModelStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(appUnitCount, tc.DeepEquals, map[string]int{})
}

func (s *modelStateSuite) TestGetApplicationAndUnitModelStatusesNoUnits(c *tc.C) {
	now := time.Now()
	appStatus := s.workloadStatus(now)
	s.createIAASApplication(c, "foo", life.Alive, appStatus)

	appUnitCount, err := s.state.GetApplicationAndUnitModelStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	c.Check(appUnitCount, tc.DeepEquals, map[string]int{
		"foo": 0,
	})
}

// TestGetMachineStatusSuccess asserts the happy path of GetMachineStatus at the
// state layer.
func (s *modelStateSuite) TestGetMachineStatusSuccess(c *tc.C) {
	mUUID, machineName := s.createMachine(c)

	// Add a status value for this machine into the
	// machine_status table using the machineUUID and the status
	// value 2 for "running" (from machine_cloud_instance_status_value table).
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), `
UPDATE machine_status
SET status_id='1',
	message='started',
	updated_at='2024-07-12 12:00:00'
WHERE machine_uuid=?`, mUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus, tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: status.StatusInfo[status.MachineStatusType]{
			Status:  status.MachineStatusStarted,
			Message: "started",
			Since:   new(time.Date(2024, 7, 12, 12, 0, 0, 0, time.UTC)),
		},
	})
}

// TestGetMachineStatusWithData asserts the happy path of GetMachineStatus at
// the state layer.
func (s *modelStateSuite) TestGetMachineStatusSuccessWithData(c *tc.C) {
	mUUID, machineName := s.createMachine(c)

	// Add a status value for this machine into the
	// machine_status table using the machineUUID and the status
	// value 2 for "running" (from machine_cloud_instance_status_value table).
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), `
UPDATE machine_status
SET status_id='1',
	message='started',
	data='{"key":"data"}',
	updated_at='2024-07-12 12:00:00'
WHERE machine_uuid=?`, mUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus, tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: status.StatusInfo[status.MachineStatusType]{
			Status:  status.MachineStatusStarted,
			Message: "started",
			Data:    []byte(`{"key":"data"}`),
			Since:   new(time.Date(2024, 7, 12, 12, 0, 0, 0, time.UTC)),
		},
	})
}

// TestGetMachineStatusNotFoundError asserts that a NotFound error is returned
// when the machine is not found.
func (s *modelStateSuite) TestGetMachineStatusNotFoundError(c *tc.C) {
	_, err := s.state.GetMachineStatus(c.Context(), "666")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestGetMachineStatusPendingOnCreateMachine asserts that a Pending status is
// returned when creating a machine.
func (s *modelStateSuite) TestGetMachineStatusPendingOnCreateMachine(c *tc.C) {
	_, machineName := s.createMachine(c)

	obtainedStatus, err := s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus.Status, tc.Equals, status.MachineStatusPending)
}

// TestGetMachineMachineStatusNotFoundError asserts that a Pending status is
// returned when creating a machine.
func (s *modelStateSuite) TestGetMachineMachineStatusNotFoundError(c *tc.C) {
	mUUID, machineName := s.createMachine(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM machine_status WHERE machine_uuid=?", mUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIs, statuserrors.MachineStatusNotFound)
}

func (s *modelStateSuite) TestGetMachineFullStatuses(c *tc.C) {
	uuid0, mName0 := s.createMachine(c)
	uuid1, mName1 := s.createMachine(c)
	uuid2, mName2 := s.createMachine(c)

	netService := networkservice.NewService(
		networkstate.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c)),
		loggertesting.WrapCheckLog(c),
	)
	err := netService.SetMachineNetConfig(c.Context(), uuid0, []domainnetwork.NetInterface{
		{
			Name:             "eth0",
			Type:             corenetwork.EthernetDevice,
			MTU:              new(int64(1500)),
			MACAddress:       new("00:11:22:33:44:55"),
			ProviderID:       new(corenetwork.Id("p-id")),
			IsAutoStart:      true,
			IsEnabled:        true,
			ParentDeviceName: "parent",
			GatewayAddress:   new("10.0.0.1"),
			IsDefaultGateway: true,
			VLANTag:          100,
			Addrs: []domainnetwork.NetAddr{
				{
					InterfaceName:    "lo",
					AddressValue:     "127.0.0.1/8",
					AddressType:      corenetwork.IPv4Address,
					ConfigType:       corenetwork.ConfigLoopback,
					Origin:           corenetwork.OriginMachine,
					Scope:            corenetwork.ScopeMachineLocal,
					ProviderID:       new(corenetwork.Id("p-id2")),
					ProviderSubnetID: new(corenetwork.Id("p-id2")),
				},
				{
					InterfaceName:    "eth0",
					AddressValue:     "10.0.0.154/24",
					AddressType:      corenetwork.IPv4Address,
					ConfigType:       corenetwork.ConfigDHCP,
					Origin:           corenetwork.OriginProvider,
					Scope:            corenetwork.ScopeCloudLocal,
					ProviderID:       new(corenetwork.Id("p-id2")),
					ProviderSubnetID: new(corenetwork.Id("p-id2")),
				},
				{
					InterfaceName:    "eth1",
					AddressValue:     "2.51.45.181/24",
					AddressType:      corenetwork.IPv4Address,
					ConfigType:       corenetwork.ConfigDHCP,
					Origin:           corenetwork.OriginProvider,
					Scope:            corenetwork.ScopePublic,
					ProviderID:       new(corenetwork.Id("p-id3")),
					ProviderSubnetID: new(corenetwork.Id("p-id3")),
				},
			},
		},
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetMachineStatus(c.Context(), mName0.String(), status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "it's started",
		Data:    []byte(`{"foo": "bar"}`),
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetMachineStatus(c.Context(), mName1.String(), status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusPending,
		Message: "it's pending",
		Data:    []byte(`{"bar": "foo"}`),
	})
	c.Assert(err, tc.ErrorIsNil)

	err = s.state.SetMachinePresence(c.Context(), mName0, "token")
	c.Assert(err, tc.ErrorIsNil)

	// Seed a reported agent version for the first machine.
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO machine_agent_version (machine_uuid, version, architecture_id) VALUES (?, ?, ?)",
			uuid0, "4.0.15", 0)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	statuses, err := s.state.GetMachineFullStatuses(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)

	c.Assert(statuses, tc.HasLen, 3)
	c.Check(statuses[mName0].InstanceStatus.Since, tc.NotNil)
	c.Check(statuses[mName1].InstanceStatus.Since, tc.NotNil)
	c.Check(statuses[mName2].InstanceStatus.Since, tc.NotNil)

	// Clear all since values to make the test deterministic.
	m := statuses[mName0]
	m.MachineStatus.Since = nil
	m.InstanceStatus.Since = nil
	statuses[mName0] = m

	m = statuses[mName1]
	m.MachineStatus.Since = nil
	m.InstanceStatus.Since = nil
	statuses[mName1] = m

	m = statuses[mName2]
	m.MachineStatus.Since = nil
	m.InstanceStatus.Since = nil
	statuses[mName2] = m

	c.Check(statuses, tc.DeepEquals, map[coremachine.Name]status.Machine{
		mName0: {
			UUID:         uuid0,
			InstanceID:   instance.Id(mName0),
			DisplayName:  mName0.String(),
			DNSName:      "2.51.45.181",
			IPAddresses:  []string{"2.51.45.181", "10.0.0.154"},
			AgentVersion: "4.0.15",
			MachineStatus: status.MachineStatusInfo[status.MachineStatusType]{
				StatusInfo: status.StatusInfo[status.MachineStatusType]{
					Status:  status.MachineStatusStarted,
					Message: "it's started",
					Data:    []byte(`{"foo": "bar"}`),
				},
				Present: true,
			},
			InstanceStatus: status.StatusInfo[status.InstanceStatusType]{
				Status: status.InstanceStatusPending,
			},
			Platform: deployment.Platform{
				OSType:       0,
				Architecture: 0,
			},
			HardwareCharacteristics: instance.HardwareCharacteristics{
				Arch:             new("arm64"),
				Mem:              new(uint64(1024)),
				RootDisk:         new(uint64(256)),
				RootDiskSource:   new("/test"),
				CpuCores:         new(uint64(4)),
				CpuPower:         new(uint64(75)),
				Tags:             new([]string{"tag1", "tag2"}),
				AvailabilityZone: new("az-1"),
				VirtType:         new("virtual-machine"),
			},
		},
		mName1: {
			UUID:        uuid1,
			InstanceID:  instance.Id(mName1),
			DisplayName: mName1.String(),
			MachineStatus: status.MachineStatusInfo[status.MachineStatusType]{
				StatusInfo: status.StatusInfo[status.MachineStatusType]{
					Status:  status.MachineStatusPending,
					Message: "it's pending",
					Data:    []byte(`{"bar": "foo"}`),
				},
			},
			InstanceStatus: status.StatusInfo[status.InstanceStatusType]{
				Status: status.InstanceStatusPending,
			},
			Platform: deployment.Platform{
				OSType:       0,
				Architecture: 0,
			},
			HardwareCharacteristics: instance.HardwareCharacteristics{
				Arch:             new("arm64"),
				Mem:              new(uint64(1024)),
				RootDisk:         new(uint64(256)),
				RootDiskSource:   new("/test"),
				CpuCores:         new(uint64(4)),
				CpuPower:         new(uint64(75)),
				Tags:             new([]string{"tag1", "tag2"}),
				AvailabilityZone: new("az-1"),
				VirtType:         new("virtual-machine"),
			},
		},
		mName2: {
			UUID:        uuid2,
			InstanceID:  instance.Id(mName2),
			DisplayName: mName2.String(),
			MachineStatus: status.MachineStatusInfo[status.MachineStatusType]{
				StatusInfo: status.StatusInfo[status.MachineStatusType]{
					Status: status.MachineStatusPending,
				},
			},
			InstanceStatus: status.StatusInfo[status.InstanceStatusType]{
				Status: status.InstanceStatusPending,
			},
			Platform: deployment.Platform{
				OSType:       0,
				Architecture: 0,
			},
			HardwareCharacteristics: instance.HardwareCharacteristics{
				Arch:             new("arm64"),
				Mem:              new(uint64(1024)),
				RootDisk:         new(uint64(256)),
				RootDiskSource:   new("/test"),
				CpuCores:         new(uint64(4)),
				CpuPower:         new(uint64(75)),
				Tags:             new([]string{"tag1", "tag2"}),
				AvailabilityZone: new("az-1"),
				VirtType:         new("virtual-machine"),
			},
		},
	})
}

// TestGetMachineFullStatusesPrefersDefaultRouteSource checks that, with two
// cloud-local addresses of the same origin, the address on the default route
// device is returned first even though the other address has a lower value.
func (s *modelStateSuite) TestGetMachineFullStatusesPrefersDefaultRouteSource(c *tc.C) {
	// Arrange
	uuid, name := s.createMachine(c)
	s.setTwoDeviceNetConfig(c, uuid, true)

	// Act
	statuses, err := s.state.GetMachineFullStatuses(c.Context())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(statuses, tc.HasLen, 1)
	c.Check(statuses[name].DNSName, tc.Equals, "10.0.0.20")
	c.Check(statuses[name].IPAddresses, tc.DeepEquals, []string{
		"10.0.0.20", "10.0.0.10",
	})
}

// TestGetMachineFullStatusesNoDefaultRouteSource checks that when no device
// carries the default route, addresses retain value ordering.
func (s *modelStateSuite) TestGetMachineFullStatusesNoDefaultRouteSource(c *tc.C) {
	// Arrange
	uuid, name := s.createMachine(c)
	s.setTwoDeviceNetConfig(c, uuid, false)

	// Act
	statuses, err := s.state.GetMachineFullStatuses(c.Context())

	// Assert
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(statuses, tc.HasLen, 1)
	c.Check(statuses[name].DNSName, tc.Equals, "10.0.0.10")
	c.Check(statuses[name].IPAddresses, tc.DeepEquals, []string{
		"10.0.0.10", "10.0.0.20",
	})
}

// An IPv4-only route change must not change IPv6 public-address selection in
// unit, machine or status queries, even when those queries share a view.
func (s *modelStateSuite) TestPublicAddressesIgnoreIPv4DefaultRouteForIPv6(c *tc.C) {
	_, units := s.createIAASApplicationWithNUnits(c, "foo", 1)
	var machineUUID coremachine.UUID
	var machineName coremachine.Name
	err := s.DB().QueryRowContext(c.Context(), `
SELECT m.uuid, m.name
FROM unit AS u
JOIN machine AS m ON m.net_node_uuid = u.net_node_uuid
WHERE u.uuid = ?`, units[0].String()).Scan(&machineUUID, &machineName)
	c.Assert(err, tc.ErrorIsNil)
	netService := networkservice.NewService(
		networkstate.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c)),
		loggertesting.WrapCheckLog(c))
	interfaces := []domainnetwork.NetInterface{
		{
			Name:        "eth0",
			Type:        corenetwork.EthernetDevice,
			MACAddress:  new("00:11:22:33:44:55"),
			IsAutoStart: true,
			IsEnabled:   true,
			Addrs: []domainnetwork.NetAddr{
				{
					InterfaceName: "eth0",
					AddressValue:  "10.1.0.10/24",
					AddressType:   corenetwork.IPv4Address,
					ConfigType:    corenetwork.ConfigStatic,
					Origin:        corenetwork.OriginMachine,
					Scope:         corenetwork.ScopeCloudLocal,
				},
				{
					InterfaceName: "eth0",
					AddressValue:  "2001:db8:2::20/64",
					AddressType:   corenetwork.IPv6Address,
					ConfigType:    corenetwork.ConfigStatic,
					Origin:        corenetwork.OriginMachine,
					Scope:         corenetwork.ScopePublic,
				},
			},
		},
		{
			Name:        "eth1",
			Type:        corenetwork.EthernetDevice,
			MACAddress:  new("00:11:22:33:44:66"),
			IsAutoStart: true,
			IsEnabled:   true,
			Addrs: []domainnetwork.NetAddr{{
				InterfaceName: "eth1",
				AddressValue:  "2001:db8:1::10/64",
				AddressType:   corenetwork.IPv6Address,
				ConfigType:    corenetwork.ConfigStatic,
				Origin:        corenetwork.OriginMachine,
				Scope:         corenetwork.ScopePublic,
			}},
		},
	}
	err = netService.SetMachineNetConfig(c.Context(), machineUUID, interfaces)
	c.Assert(err, tc.ErrorIsNil)
	before, err := netService.GetUnitPublicAddress(c.Context(), "foo/0")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(before.Value, tc.Equals, "2001:db8:1::10")

	interfaces[0].IsDefaultGateway = true
	interfaces[0].GatewayAddress = new("10.1.0.1")
	err = netService.SetMachineNetConfig(c.Context(), machineUUID, interfaces)
	c.Assert(err, tc.ErrorIsNil)
	unitAddress, err := netService.GetUnitPublicAddress(c.Context(), "foo/0")
	c.Assert(err, tc.ErrorIsNil)
	machineAddress, err := netService.GetMachinePublicAddress(c.Context(), machineUUID)
	c.Assert(err, tc.ErrorIsNil)
	statuses, err := s.state.GetMachineFullStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(unitAddress.Value, tc.Equals, before.Value)
	c.Check(machineAddress.Value, tc.Equals, before.Value)
	c.Check(statuses[machineName].DNSName, tc.Equals, before.Value)
	c.Check(statuses[machineName].IPAddresses, tc.DeepEquals, []string{
		"2001:db8:1::10", "2001:db8:2::20", "10.1.0.10",
	})
}

func (s *modelStateSuite) TestGetMachineFullStatusesEmptyModel(c *tc.C) {
	statuses, err := s.state.GetMachineFullStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllMachineStatuses(c *tc.C) {
	// Arrange: 2 machine with statuses
	_, machineName1 := s.createMachine(c)
	_, machineName2 := s.createMachine(c)

	err := s.state.SetMachineStatus(c.Context(), machineName1.String(), status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "it's started",
		Data:    []byte(`{"foo": "bar"}`),
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetMachineStatus(c.Context(), machineName2.String(), status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusPending,
		Message: "it's pending",
		Data:    []byte(`{"bar": "foo"}`),
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	statuses, err := s.state.GetAllMachineStatuses(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 2)
	c.Check(statuses[machineName1.String()], tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: status.StatusInfo[status.MachineStatusType]{
			Status:  status.MachineStatusStarted,
			Message: "it's started",
			Data:    []byte(`{"foo": "bar"}`),
		},
	})
	c.Check(statuses[machineName2.String()], tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: status.StatusInfo[status.MachineStatusType]{
			Status:  status.MachineStatusPending,
			Message: "it's pending",
			Data:    []byte(`{"bar": "foo"}`),
		},
	})
}

func (s *modelStateSuite) TestGetAllMachineStatusesEmptyModel(c *tc.C) {
	statuses, err := s.state.GetAllMachineStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 0)
}

// TestSetMachineStatusSuccess asserts the happy path of SetMachineStatus at the
// state layer.
func (s *modelStateSuite) TestSetMachineStatusSuccess(c *tc.C) {
	_, machineName := s.createMachine(c)

	expectedStatus := status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "started",
		Since:   new(time.Now().UTC()),
	}
	err := s.state.SetMachineStatus(c.Context(), machineName.String(), expectedStatus)
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus, tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: expectedStatus,
	})
}

// TestSetMachineStatusSuccessWithData asserts the happy path of
// SetMachineStatus at the state layer.
func (s *modelStateSuite) TestSetMachineStatusSuccessWithData(c *tc.C) {
	_, machineName := s.createMachine(c)

	expectedStatus := status.StatusInfo[status.MachineStatusType]{
		Status:  status.MachineStatusStarted,
		Message: "started",
		Data:    []byte(`{"key": "data"}`),
		Since:   new(time.Now().UTC()),
	}
	err := s.state.SetMachineStatus(c.Context(), machineName.String(), expectedStatus)
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetMachineStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus, tc.DeepEquals, status.MachineStatusInfo[status.MachineStatusType]{
		StatusInfo: expectedStatus,
	})
}

// TestSetMachineStatusNotFoundError asserts that a NotFound error is returned
// when the machine is not found.
func (s *modelStateSuite) TestSetMachineStatusNotFoundError(c *tc.C) {
	err := s.state.SetMachineStatus(c.Context(), "666", status.StatusInfo[status.MachineStatusType]{
		Status: status.MachineStatusStarted,
	})
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestGetInstanceStatusSuccess asserts the happy path of InstanceStatus at the
// state layer.
func (s *modelStateSuite) TestGetInstanceStatusSuccess(c *tc.C) {
	machineUUID, machineName := s.createMachine(c)

	// Add a status value for this machine into the
	// machine_cloud_instance_status table using the machineUUID and the status
	// value 3 for "running" (from machine_cloud_instance_status_value table).
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), `
UPDATE machine_cloud_instance_status
SET status_id='3',
	message='running',
	updated_at='2024-07-12 12:00:00'
WHERE machine_uuid=?`, machineUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetInstanceStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	expectedStatus := status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "running",
		Since:   new(time.Date(2024, 7, 12, 12, 0, 0, 0, time.UTC)),
	}
	c.Check(obtainedStatus, tc.DeepEquals, expectedStatus)
}

// TestGetInstanceStatusSuccessWithData asserts the happy path of InstanceStatus
// at the state layer.
func (s *modelStateSuite) TestGetInstanceStatusSuccessWithData(c *tc.C) {
	machineUUID, machineName := s.createMachine(c)

	// Add a status value for this machine into the
	// machine_cloud_instance_status table using the machineUUID and the status
	// value 2 for "running" (from machine_cloud_instance_status_value table).
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), `
UPDATE machine_cloud_instance_status
SET status_id='3',
	message='running',
	data='{"key": "data"}',
	updated_at='2024-07-12 12:00:00'
WHERE machine_uuid=?`, machineUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetInstanceStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	expectedStatus := status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "running",
		Data:    []byte(`{"key": "data"}`),
		Since:   new(time.Date(2024, 7, 12, 12, 0, 0, 0, time.UTC)),
	}
	c.Check(obtainedStatus, tc.DeepEquals, expectedStatus)
}

// TestGetInstanceStatusNotFoundError asserts that GetInstanceStatus returns a
// NotFound error when the given machine cannot be found.
func (s *modelStateSuite) TestGetInstanceStatusNotFoundError(c *tc.C) {
	_, err := s.state.GetInstanceStatus(c.Context(), "666")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestGetInstanceStatusMachineStatusNotFoundError asserts that
// GetInstanceStatus returns a MachineStatusNotFound error when a status value
// cannot be found for the given machine.
func (s *modelStateSuite) TestGetInstanceStatusMachineStatusNotFoundError(c *tc.C) {
	machineUUID, machineName := s.createMachine(c)

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), `
DELETE FROM machine_cloud_instance_status
WHERE machine_uuid=?`, machineUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Don't add a status value for this instance into the
	// machine_cloud_instance_status table.
	_, err = s.state.GetInstanceStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIs, statuserrors.MachineStatusNotFound)
}

func (s *modelStateSuite) TestGetAllInstanceStatusesEmptyModel(c *tc.C) {
	statuses, err := s.state.GetAllInstanceStatuses(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(statuses, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllInstanceStatuses(c *tc.C) {
	// Arrange: 2 machine with statuses
	_, machineName1 := s.createMachine(c)
	_, machineName2 := s.createMachine(c)

	err := s.state.SetInstanceStatus(c.Context(), machineName1.String(), status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "it's running",
		Data:    []byte(`{"foo": "bar"}`),
	})
	c.Assert(err, tc.ErrorIsNil)
	err = s.state.SetInstanceStatus(c.Context(), machineName2.String(), status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusPending,
		Message: "it's pending",
		Data:    []byte(`{"bar": "foo"}`),
	})
	c.Assert(err, tc.ErrorIsNil)

	// Act
	statuses, err := s.state.GetAllInstanceStatuses(c.Context())

	// Assert:
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(statuses, tc.HasLen, 2)
	c.Assert(statuses[machineName1.String()], tc.DeepEquals, status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "it's running",
		Data:    []byte(`{"foo": "bar"}`),
	})
	c.Assert(statuses[machineName2.String()], tc.DeepEquals, status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusPending,
		Message: "it's pending",
		Data:    []byte(`{"bar": "foo"}`),
	})
}

// TestSetInstanceStatusSuccess asserts the happy path of SetInstanceStatus at
// the state layer.
func (s *modelStateSuite) TestSetInstanceStatusSuccess(c *tc.C) {
	_, machineName := s.createMachine(c)

	expectedStatus := status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "running",
	}
	err := s.state.SetInstanceStatus(c.Context(), machineName.String(), expectedStatus)
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetInstanceStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(obtainedStatus.Status, tc.Equals, expectedStatus.Status)
	c.Assert(obtainedStatus.Message, tc.Equals, expectedStatus.Message)
}

// TestSetInstanceStatusSuccessWithData asserts the happy path of
// SetInstanceStatus at the state layer.
func (s *modelStateSuite) TestSetInstanceStatusSuccessWithData(c *tc.C) {
	_, machineName := s.createMachine(c)

	expectedStatus := status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "running",
		Data:    []byte(`{"key": "data"}`),
		Since:   new(time.Date(2024, 7, 12, 12, 0, 0, 0, time.UTC)),
	}
	err := s.state.SetInstanceStatus(c.Context(), machineName.String(), expectedStatus)
	c.Assert(err, tc.ErrorIsNil)

	obtainedStatus, err := s.state.GetInstanceStatus(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedStatus, tc.DeepEquals, expectedStatus)
}

// TestSetInstanceStatusFoundFound asserts that SetInstanceStatus returns a
// NotFound error when the given machine instance cannot be found.
func (s *modelStateSuite) TestSetInstanceStatusNotFound(c *tc.C) {
	err := s.state.SetInstanceStatus(c.Context(), "666", status.StatusInfo[status.InstanceStatusType]{
		Status:  status.InstanceStatusRunning,
		Message: "running",
	})
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// addRelationStatusWithMessage inserts a relation status into the relation_status table.
func (s *modelStateSuite) addRelationStatusWithMessage(c *tc.C, relationUUID corerelation.UUID, status corestatus.Status,
	message string, since time.Time) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.Exec(`
INSERT INTO relation_status (relation_uuid, relation_status_type_id, message, updated_at)
SELECT ?, rst.id, ?, ?
FROM relation_status_type rst
WHERE rst.name = ?
`, relationUUID, message, since, status)
		return err
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) Failed to insert relation status %s, status %s, message %q",
		relationUUID, status, message))
}

// setTwoDeviceNetConfig gives the machine two cloud-local addresses. The
// higher-valued address on eth1 carries the default route if hasDefaultRoute
// is true; otherwise, neither device carries it.
func (s *modelStateSuite) setTwoDeviceNetConfig(
	c *tc.C, machineUUID coremachine.UUID, hasDefaultRoute bool,
) {
	netService := networkservice.NewService(
		networkstate.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c)),
		loggertesting.WrapCheckLog(c),
	)

	var gateway *string
	if hasDefaultRoute {
		gateway = new("10.0.0.1")
	}
	newInterface := func(
		name, mac, address string, isDefaultGateway bool,
	) domainnetwork.NetInterface {
		iface := domainnetwork.NetInterface{
			Name:        name,
			Type:        corenetwork.EthernetDevice,
			MACAddress:  new(mac),
			IsAutoStart: true,
			IsEnabled:   true,
			Addrs: []domainnetwork.NetAddr{{
				InterfaceName: name,
				AddressValue:  address,
				AddressType:   corenetwork.IPv4Address,
				ConfigType:    corenetwork.ConfigDHCP,
				Origin:        corenetwork.OriginMachine,
				Scope:         corenetwork.ScopeCloudLocal,
			}},
		}
		if isDefaultGateway {
			iface.IsDefaultGateway = true
			iface.GatewayAddress = gateway
		}
		return iface
	}

	err := netService.SetMachineNetConfig(c.Context(), machineUUID,
		[]domainnetwork.NetInterface{
			newInterface("eth0", "00:11:22:33:44:55", "10.0.0.10/24", false),
			newInterface("eth1", "00:11:22:33:44:66", "10.0.0.20/24", hasDefaultRoute),
		})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) createMachine(c *tc.C) (coremachine.UUID, coremachine.Name) {
	machineState := machinestate.NewState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c))

	_, machineNames, err := machineState.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			OSType:       deployment.Ubuntu,
			Architecture: architecture.AMD64,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	name := machineNames[0]
	mUUID, err := machineState.GetMachineUUID(c.Context(), name)
	c.Assert(err, tc.ErrorIsNil)

	err = machineState.SetMachineCloudInstance(
		c.Context(),
		mUUID.String(),
		instance.Id(name.String()),
		name.String(),
		"nonce",
		&instance.HardwareCharacteristics{
			Arch:             new("arm64"),
			Mem:              new(uint64(1024)),
			RootDisk:         new(uint64(256)),
			RootDiskSource:   new("/test"),
			CpuCores:         new(uint64(4)),
			CpuPower:         new(uint64(75)),
			Tags:             new([]string{"tag1", "tag2"}),
			AvailabilityZone: new("az-1"),
			VirtType:         new("virtual-machine"),
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	return mUUID, name
}

func (s *modelStateSuite) createContainerMachine(c *tc.C) (coremachine.UUID, coremachine.Name, coremachine.UUID, coremachine.Name) {
	machineState := machinestate.NewState(s.TxnRunnerFactory(), clock.WallClock, loggertesting.WrapCheckLog(c))

	_, machineNames, err := machineState.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Directive: deployment.Placement{
			Type:      deployment.PlacementTypeContainer,
			Container: deployment.ContainerTypeLXD,
		},
		Platform: deployment.Platform{
			OSType:       deployment.Ubuntu,
			Architecture: architecture.AMD64,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(machineNames, tc.HasLen, 2)

	parentName := machineNames[0]
	parentUUID, err := machineState.GetMachineUUID(c.Context(), parentName)
	c.Assert(err, tc.ErrorIsNil)

	childName := machineNames[1]
	childUUID, err := machineState.GetMachineUUID(c.Context(), childName)
	c.Assert(err, tc.ErrorIsNil)

	return parentUUID, parentName, childUUID, childName
}

func (s *modelStateSuite) assertUnitStatus(c *tc.C, statusType, unitUUID coreunit.UUID, statusID int, message string, since *time.Time, data []byte) {
	var (
		gotStatusID int
		gotMessage  string
		gotSince    *time.Time
		gotData     []byte
	)
	queryInfo := fmt.Sprintf(`SELECT status_id, message, data, updated_at FROM %s_status WHERE unit_uuid = ?`, statusType)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, queryInfo, unitUUID).
			Scan(&gotStatusID, &gotMessage, &gotData, &gotSince); err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotStatusID, tc.Equals, statusID)
	c.Check(gotMessage, tc.Equals, message)
	c.Check(gotSince, tc.DeepEquals, since)
	c.Check(gotData, tc.DeepEquals, data)
}

func (s *modelStateSuite) getOperatorStatus(c *tc.C, appUUID coreapplication.UUID) status.StatusInfo[status.WorkloadStatusType] {
	identID := applicationUUID{UUID: appUUID.String()}
	query, err := sqlair.Prepare(`
SELECT &statusInfo.*
FROM operator_status
WHERE application_uuid = $applicationUUID.uuid;
`, identID, statusInfo{})
	c.Assert(err, tc.ErrorIsNil)

	var sts statusInfo
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, query, identID).Get(&sts)
	})
	c.Assert(err, tc.ErrorIsNil)

	statusType, err := status.DecodeWorkloadStatus(sts.StatusID)
	c.Assert(err, tc.ErrorIsNil)

	return status.StatusInfo[status.WorkloadStatusType]{
		Status:  statusType,
		Message: sts.Message,
		Data:    sts.Data,
		Since:   sts.UpdatedAt,
	}
}

func assertStatusInfoEqual[T status.StatusID](c *tc.C, got, want status.StatusInfo[T]) {
	c.Check(got.Status, tc.Equals, want.Status)
	c.Check(got.Message, tc.Equals, want.Message)
	c.Check(got.Data, tc.DeepEquals, want.Data)
	c.Check(got.Since.Sub(*want.Since), tc.Equals, time.Duration(0))
}

// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/credential"
	"github.com/juju/juju/core/instance"
	corelife "github.com/juju/juju/core/life"
	coremodel "github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/network/ipfamily"
	"github.com/juju/juju/core/user"
	usertesting "github.com/juju/juju/core/user/testing"
	jujuversion "github.com/juju/juju/core/version"
	domainagentbinary "github.com/juju/juju/domain/agentbinary"
	"github.com/juju/juju/domain/constraints"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	"github.com/juju/juju/domain/model"
	modelerrors "github.com/juju/juju/domain/model/errors"
	modelinternal "github.com/juju/juju/domain/model/internal"
	networkerrors "github.com/juju/juju/domain/network/errors"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/domain/storage"
	storageerrors "github.com/juju/juju/domain/storage/errors"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type modelSuite struct {
	schematesting.ModelSuite

	controllerUUID uuid.UUID
}

func TestModelSuite(t *testing.T) {
	tc.Run(t, &modelSuite{})
}

func (s *modelSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)
	s.controllerUUID = uuid.MustNewUUID()
}

func (s *modelSuite) createTestModel(c *tc.C) coremodel.UUID {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	id := tc.Must0(c, coremodel.NewUUID)
	args := model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)
	return id
}

func (s *modelSuite) TestCreateAndReadModel(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	id := tc.Must0(c, coremodel.NewUUID)
	args := model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)

	// Check that it was written correctly.
	model, err := state.GetModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(model, tc.DeepEquals, coremodel.ModelInfo{
		UUID:               id,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Life:               corelife.Alive,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
	})

	// Ensure that we have a model life record.
	var lifeID int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT life_id FROM model_life WHERE model_uuid = $1`, id.String()).Scan(&lifeID)
		if err != nil {
			return errors.Errorf("getting model life: %w", err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(lifeID, tc.Equals, 0)

	// Ensure that we have a model agent record.
	var count int
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM model_agent WHERE model_uuid = $1`, id.String()).Scan(&count)
		if err != nil {
			return errors.Errorf("getting model agent: %w", err)
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(count, tc.Equals, 1)
}

func (s *modelSuite) TestCreateModelMultipleTimesWithSameUUID(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Ensure that we can't create the same model twice.

	id := tc.Must0(c, coremodel.NewUUID)
	args := model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)
	err = state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIs, modelerrors.AlreadyExists)
}

func (s *modelSuite) TestCreateModelMultipleTimesWithDifferentUUID(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Ensure that you can only ever insert one model.

	err := state.Create(c.Context(), model.ModelDetailArgs{
		UUID:               tc.Must0(c, coremodel.NewUUID),
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
	})
	c.Assert(err, tc.ErrorIsNil)

	err = state.Create(c.Context(), model.ModelDetailArgs{
		UUID:               tc.Must0(c, coremodel.NewUUID),
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
	})
	c.Assert(err, tc.ErrorIs, modelerrors.AlreadyExists)
}

func (s *modelSuite) TestCreateModelAndUpdate(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Ensure that you can't update it.

	id := tc.Must0(c, coremodel.NewUUID)
	err := state.Create(c.Context(), model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
	})
	c.Assert(err, tc.ErrorIsNil)

	db := s.DB()
	_, err = db.ExecContext(c.Context(), "UPDATE model SET name = 'new-name' WHERE uuid = $1", id)
	c.Assert(err, tc.ErrorMatches, `model table is immutable, only insertions are allowed`)
}

func (s *modelSuite) TestCreateModelAndDelete(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Ensure that you can't update it.

	id := tc.Must0(c, coremodel.NewUUID)
	err := state.Create(c.Context(), model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		Name:               "my-awesome-model",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          "ec2",
		CloudRegion:        "myregion",
	})
	c.Assert(err, tc.ErrorIsNil)

	db := s.DB()
	_, err = db.ExecContext(c.Context(), "DELETE FROM model WHERE uuid = $1", id)
	c.Assert(err, tc.ErrorMatches, `model table is immutable, only insertions are allowed`)
}

func (s *modelSuite) TestModelNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModel(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestGetModelMetrics(c *tc.C) {
	id := s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := s.DB().ExecContext(c.Context(), `
		INSERT INTO charm (uuid, reference_name) VALUES ('456', 'foo');
	`)
	c.Assert(err, tc.ErrorIsNil)

	_, err = s.DB().ExecContext(c.Context(), `
		INSERT INTO application (uuid, name, life_id, charm_uuid, space_uuid) VALUES ('123', 'foo', 0, '456', ?);
		`, network.AlphaSpaceId)
	c.Assert(err, tc.ErrorIsNil)

	// Check that it was written correctly.
	model, err := state.GetModelMetrics(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(model, tc.DeepEquals, coremodel.ModelMetrics{
		Model: coremodel.ModelInfo{
			UUID:               id,
			AgentVersion:       jujuversion.Current,
			LatestAgentVersion: jujuversion.Current,
			Life:               corelife.Alive,
			ControllerUUID:     s.controllerUUID,
			Name:               "my-awesome-model",
			Qualifier:          "prod",
			Type:               coremodel.IAAS,
			Cloud:              "aws",
			CloudType:          "ec2",
			CloudRegion:        "myregion",
			CredentialOwner:    usertesting.GenNewName(c, "myowner"),
			CredentialName:     "mycredential",
		},
		ApplicationCount: 1,
		MachineCount:     0,
		UnitCount:        0,
	})
}

func (s *modelSuite) TestGetModelMetricsNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelMetrics(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestSetModelConstraints is asserting the happy path of setting constraints on
// the model and having those values come back out as we expect from the state
// layer.
func (s *modelSuite) TestSetModelConstraints(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO space (uuid, name) VALUES
	(?, ?),
	(?, ?)`,
		uuid.MustNewUUID().String(), "space1",
		uuid.MustNewUUID().String(), "space2",
	)
	c.Assert(err, tc.ErrorIsNil)

	cons := constraints.Constraints{
		Arch:           new("amd64"),
		Container:      new(instance.LXD),
		CpuCores:       new(uint64(4)),
		Mem:            new(uint64(1024)),
		RootDisk:       new(uint64(1024)),
		RootDiskSource: new("root-disk-source"),
		Tags:           new([]string{"tag1", "tag2"}),
		InstanceRole:   new("instance-role"),
		InstanceType:   new("instance-type"),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: false},
		}),
		VirtType:         new("virt-type"),
		Zones:            new([]string{"zone1", "zone2"}),
		AllocatePublicIP: new(true),
		ImageID:          new("image-id"),
		IPFamily:         new(ipfamily.Dual),
	}

	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err := state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(getCons, tc.DeepEquals, cons)
}

// TestSetModelConstraintsPreservesOrder asserts that tags, spaces and zones are
// returned in the order they were set, including after they are replaced.
func (s *modelSuite) TestSetModelConstraintsPreservesOrder(c *tc.C) {
	s.createTestModel(c)
	state := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))

	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO space (uuid, name) VALUES
	('uuid-a', 'space-a'),
	('uuid-b', 'space-b'),
	('uuid-c', 'space-c')`)
	c.Assert(err, tc.ErrorIsNil)

	for _, cons := range []constraints.Constraints{{
		Tags: new([]string{"tag-c", "tag-a", "tag-b"}),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space-c"},
			{SpaceName: "space-a", Exclude: true},
			{SpaceName: "space-b"},
		}),
		Zones: new([]string{"zone-c", "zone-a", "zone-b"}),
	}, {
		Tags: new([]string{"tag-b", "tag-c", "tag-a"}),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space-b"},
			{SpaceName: "space-c"},
			{SpaceName: "space-a"},
		}),
		Zones: new([]string{"zone-b", "zone-c", "zone-a"}),
	}} {
		err := state.SetModelConstraints(c.Context(), cons)
		c.Assert(err, tc.ErrorIsNil)

		got, err := state.GetModelConstraints(c.Context())
		c.Assert(err, tc.ErrorIsNil)
		c.Check(got, tc.DeepEquals, cons)
	}

	// Move the first value of each list to the end, to show that the array
	// index determines the order rather than the order of insertion.
	for _, stmt := range []string{
		"UPDATE constraint_tag SET array_index = 3 WHERE tag = 'tag-b'",
		"UPDATE constraint_space SET array_index = 3 WHERE space = 'space-b'",
		"UPDATE constraint_zone SET array_index = 3 WHERE zone = 'zone-b'",
	} {
		_, err := s.DB().ExecContext(c.Context(), stmt)
		c.Assert(err, tc.ErrorIsNil)
	}

	got, err := state.GetModelConstraints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, constraints.Constraints{
		Tags: new([]string{"tag-c", "tag-a", "tag-b"}),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space-c"},
			{SpaceName: "space-a"},
			{SpaceName: "space-b"},
		}),
		Zones: new([]string{"zone-c", "zone-a", "zone-b"}),
	})
}

// TestSetModelConstraintsIPFamily asserts that the ip-family constraint is
// correctly persisted and retrieved, including the nil (unset) case.
func (s *modelSuite) TestSetModelConstraintsIPFamily(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Nil ip-family: should round-trip as nil.
	cons := constraints.Constraints{
		IPFamily: nil,
	}
	err := state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err := state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(getCons.IPFamily, tc.IsNil)

	// Set ip-family to "dual".
	cons.IPFamily = new(ipfamily.Dual)
	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err = state.GetModelConstraints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(getCons.IPFamily, tc.Not(tc.IsNil))
	c.Check(*getCons.IPFamily, tc.Equals, ipfamily.Dual)

	// Set ip-family to "ipv4".
	cons.IPFamily = new(ipfamily.IPv4)
	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err = state.GetModelConstraints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(getCons.IPFamily, tc.Not(tc.IsNil))
	c.Check(*getCons.IPFamily, tc.Equals, ipfamily.IPv4)
}

// TestSetModelConstraintsNullBools is a regression test for constraints to
// specifically assert that allocate public ip address can be null, false and
// true according to what the user wants.
//
// DQlite has a bug where null bool columns are reported back in select
// statements as false even thought the value in the database is NULL. To get
// around this bug we have updated the constraint table to strict and changed
// the type on "allocate_public_ip" to an integer.
func (s *modelSuite) TestSetModelConstraintsNullBools(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	// Nil Bool
	cons := constraints.Constraints{
		AllocatePublicIP: nil,
	}

	err := state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err := state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(getCons.AllocatePublicIP, tc.IsNil)

	// False Bool
	cons.AllocatePublicIP = new(false)
	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err = state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(*getCons.AllocatePublicIP, tc.IsFalse)

	// True Bool
	cons.AllocatePublicIP = new(true)
	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err = state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(*getCons.AllocatePublicIP, tc.IsTrue)
}

// TestSetModelConstraintsOverwrites tests that after having set model
// constraints another subsequent call overwrites what has previously been set.
func (s *modelSuite) TestSetModelConstraintsOverwrites(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := s.DB().ExecContext(c.Context(), `
INSERT INTO space (uuid, name) VALUES
	(?, ?),
	(?, ?)`,
		uuid.MustNewUUID().String(), "space1",
		uuid.MustNewUUID().String(), "space2",
	)
	c.Assert(err, tc.ErrorIsNil)

	cons := constraints.Constraints{
		Arch:           new("amd64"),
		Container:      new(instance.LXD),
		CpuCores:       new(uint64(4)),
		Mem:            new(uint64(1024)),
		RootDisk:       new(uint64(1024)),
		RootDiskSource: new("root-disk-source"),
		Tags:           new([]string{"tag1", "tag2"}),
		InstanceRole:   new("instance-role"),
		InstanceType:   new("instance-type"),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: false},
		}),
		VirtType:         new("virt-type"),
		Zones:            new([]string{"zone1", "zone2"}),
		AllocatePublicIP: new(true),
		ImageID:          new("image-id"),
	}

	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err := state.GetModelConstraints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(getCons, tc.DeepEquals, cons)

	// This is the update that should overwrite anything previously set.
	// We explicitly only setting zone as one of the external tables to
	// constraints. This helps validates the internal implementation that
	// previously set tags and spaces are removed correctly.
	cons = constraints.Constraints{
		Arch:    new("amd64"),
		Zones:   new([]string{"zone2"}),
		ImageID: new("image-id"),
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: true},
		}),
	}

	err = state.SetModelConstraints(c.Context(), cons)
	c.Assert(err, tc.ErrorIsNil)

	getCons, err = state.GetModelConstraints(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(getCons, tc.DeepEquals, cons)
}

// TestSetModelConstraintsFailedModelNotFound is asserting that if we set model
// constraints and the model does not exist we get back an error satisfying
// [modelerrors.NotFound].
func (s *modelSuite) TestSetModelConstraintFailedModelNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	err := state.SetModelConstraints(c.Context(), constraints.Constraints{
		Arch:      new("amd64"),
		Container: new(instance.NONE),
	})
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestSetModelConstraintsInvalidContainerType asserts that if we set model
// constraints with an unknown/invalid container type we get back an error
// satisfying [machineerrors.InvalidContainerType] and no changes are made to
// the database.
func (s *modelSuite) TestSetModelConstraintsInvalidContainerType(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	cons := constraints.Constraints{
		Container: new(instance.ContainerType("noexist")),
		ImageID:   new("image-id"),
	}

	err := state.SetModelConstraints(c.Context(), cons)
	c.Check(err, tc.ErrorIs, machineerrors.InvalidContainerType)

	_, err = state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIs, modelerrors.ConstraintsNotFound)
}

// TestSetModelConstraintFailedSpaceDoesNotExist asserts that if we set model
// constraints for a space that doesn't exist we get back an error satisfying
// [networkerrors.SpaceNotFound] and that no changes are made to the database.
func (s *modelSuite) TestSetModelConstraintFailedSpaceDoesNotExist(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	err := state.SetModelConstraints(c.Context(), constraints.Constraints{
		Spaces: new([]constraints.SpaceConstraint{
			{SpaceName: "space1", Exclude: false},
		}),
		ImageID: new("image-id"),
	})
	c.Check(err, tc.ErrorIs, networkerrors.SpaceNotFound)

	_, err = state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIs, modelerrors.ConstraintsNotFound)
}

// TestGetModelConstraintsNotFound asserts that if we ask for model constraints
// and they have not previously been set an error satisfying
// [modelerrors.ConstraintsNotFound].
func (s *modelSuite) TestGetModelConstraintsNotFound(c *tc.C) {
	s.createTestModel(c)

	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIs, modelerrors.ConstraintsNotFound)
}

// TestGetModelConstraintsModelNotFound asserts that if we ask for model
// constraints for a model that doesn't exist we get back an error satisfying
// [modelerrors.NotFound].
func (s *modelSuite) TestGetModelConstraintsModelNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelConstraints(c.Context())
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestGetModelCloudType(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	id := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               id,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mymodel",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)

	modelCloudType, err := state.GetModelCloudType(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(modelCloudType, tc.DeepEquals, cloudType)
}

func (s *modelSuite) TestGetModelCloudTypeNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelCloudType(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestGetModelCloudRegionAndCredential(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mymodel",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)

	owner, err := user.NewName("myowner")
	c.Assert(err, tc.ErrorIsNil)
	cloud, region, key, err := state.GetModelCloudRegionAndCredential(c.Context(), uuid)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cloud, tc.Equals, "aws")
	c.Check(region, tc.Equals, "myregion")
	c.Check(key, tc.DeepEquals, credential.Key{
		Name:  "mycredential",
		Cloud: "aws",
		Owner: owner,
	})
}

func (s *modelSuite) TestGetModelCloudRegionAndCredentialNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	_, _, _, err := state.GetModelCloudRegionAndCredential(c.Context(), uuid)
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

func (s *modelSuite) TestIsControllerModelTrue(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mycontrollermodel",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
		IsControllerModel:  true,
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)

	isControllerModel, err := state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isControllerModel, tc.IsTrue)
}

func (s *modelSuite) TestIsControllerModelFalse(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mycontrollermodel",
		Qualifier:          "prod",
		Type:               coremodel.IAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
		IsControllerModel:  false,
	}
	err := state.Create(c.Context(), args)
	c.Assert(err, tc.ErrorIsNil)

	isControllerModel, err := state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isControllerModel, tc.IsFalse)
}

func (s *modelSuite) TestIsControllerModelNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.IsControllerModel(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestGetControllerUUIDNotFound tests that if we ask for the controller uuid
// in the model database and no model record has been established an error
// satisfying [modelerrors.NotFound] is returned.
func (s *modelSuite) TestGetControllerUUIDNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetControllerUUID(c.Context())
	c.Assert(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestGetControllerUUID tests that if we ask for the controller uuid in the
// model database and a model record has been established we get back the
// correct controller uuid.
func (s *modelSuite) TestGetControllerUUID(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mycontrollermodel",
		Qualifier:          "prod",
		Type:               coremodel.CAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
		IsControllerModel:  false,
	}
	err := state.Create(c.Context(), args)
	c.Check(err, tc.ErrorIsNil)

	controllerUUID, err := state.GetControllerUUID(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(controllerUUID, tc.Equals, s.controllerUUID)
}

// TestGetModelType is testing the happy path of getting the model type for the
// current model.
func (s *modelSuite) TestGetModelType(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mycontrollermodel",
		Qualifier:          "prod",
		Type:               coremodel.CAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
		IsControllerModel:  false,
	}
	err := state.Create(c.Context(), args)
	c.Check(err, tc.ErrorIsNil)

	modelType, err := state.GetModelType(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(modelType, tc.Equals, coremodel.CAAS)
}

// TestGetModelTypeNotFound is testing the error path of getting the model type
// when no model record has been created. This is expected to provide an error
// that satisfies [modelerrors.NotFound].
func (s *modelSuite) TestGetModelTypeNotFound(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	_, err := state.GetModelType(c.Context())
	c.Check(err, tc.ErrorIs, modelerrors.NotFound)
}

// TestGetModelInfoSummary is testing the happy path of getting the model info
// summary for the current model.
func (s *modelSuite) TestGetModelInfoSummary(c *tc.C) {
	runner := s.TxnRunnerFactory()
	state := NewState(runner, loggertesting.WrapCheckLog(c))

	uuid := tc.Must0(c, coremodel.NewUUID)
	cloudType := "ec2"
	args := model.ModelDetailArgs{
		UUID:               uuid,
		AgentStream:        domainagentbinary.AgentStreamReleased,
		AgentVersion:       jujuversion.Current,
		LatestAgentVersion: jujuversion.Current,
		ControllerUUID:     s.controllerUUID,
		Name:               "mycontrollermodel",
		Qualifier:          "prod",
		Type:               coremodel.CAAS,
		Cloud:              "aws",
		CloudType:          cloudType,
		CloudRegion:        "myregion",
		CredentialOwner:    usertesting.GenNewName(c, "myowner"),
		CredentialName:     "mycredential",
		IsControllerModel:  false,
	}
	err := state.Create(c.Context(), args)
	c.Check(err, tc.ErrorIsNil)

	infoSummary, err := state.GetModelInfoSummary(c.Context())
	c.Check(err, tc.ErrorIsNil)
	c.Check(infoSummary, tc.DeepEquals, model.ModelInfoSummary{
		Name:           "mycontrollermodel",
		Qualifier:      "prod",
		UUID:           uuid,
		ModelType:      coremodel.CAAS,
		CloudName:      "aws",
		CloudType:      cloudType,
		CloudRegion:    "myregion",
		ControllerUUID: s.controllerUUID.String(),
		IsController:   false,
		AgentVersion:   jujuversion.Current,
		MachineCount:   0,
		UnitCount:      0,
		CoreCount:      0,
	})
}

// TestEnsureDefaultStoragePools is testing the happy path of ensuring
// default storage pool for the model.
func (s *modelSuite) TestEnsureDefaultStoragePools(c *tc.C) {
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: map[string]string{
				"foo": "bar",
			},
			Name:   "test-default-pool-1",
			Origin: storage.StoragePoolOriginProviderDefault,
			Type:   "my-provider",
			UUID:   tc.Must(c, storage.NewStoragePoolUUID),
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	var (
		nameVal, typeVal string
		originIDVal      int
	)
	err = s.DB().QueryRowContext(
		c.Context(),
		"SELECT name, origin_id, type FROM storage_pool WHERE uuid = ?",
		createArgs[0].UUID,
	).Scan(&nameVal, &originIDVal, &typeVal)
	c.Check(err, tc.ErrorIsNil)

	c.Check(nameVal, tc.Equals, "test-default-pool-1")
	c.Check(typeVal, tc.Equals, "my-provider")
	c.Check(originIDVal, tc.Equals, int(storage.StoragePoolOriginProviderDefault))

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT key, value FROM storage_pool_attribute WHERE storage_pool_uuid = ?",
		createArgs[0].UUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer rows.Close()

	dbVals := map[string]string{}
	var k, v string
	for rows.Next() {
		err = rows.Scan(&k, &v)
		c.Assert(err, tc.ErrorIsNil)
		dbVals[k] = v
	}

	c.Check(dbVals, tc.DeepEquals, createArgs[0].Attributes)
}

func (s *modelSuite) TestEnsureDefaultStoragePoolsWithNoAttributes(c *tc.C) {
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-1",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       tc.Must(c, storage.NewStoragePoolUUID),
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	var (
		nameVal, typeVal string
		originIDVal      int
	)
	err = s.DB().QueryRow(
		"SELECT name, origin_id, type FROM storage_pool WHERE uuid = ?",
		createArgs[0].UUID,
	).Scan(&nameVal, &originIDVal, &typeVal)
	c.Check(err, tc.ErrorIsNil)

	c.Check(nameVal, tc.Equals, "test-default-pool-1")
	c.Check(typeVal, tc.Equals, "my-provider")
	c.Check(originIDVal, tc.Equals, int(storage.StoragePoolOriginProviderDefault))

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT key, value FROM storage_pool_attribute WHERE storage_pool_uuid = ?",
		createArgs[0].UUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()
	c.Check(rows.Next(), tc.IsFalse)
}

// TestEnsureDefaultStoragePoolsWithExisting is asserting that if we ensure a
// set of default storage pools to the model and one of the storage pools
// already exists no error is produced and the other storage pools are
// persisted.
func (s *modelSuite) TestEnsureDefaultStoragePoolsWithExisting(c *tc.C) {
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-1",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       tc.Must(c, storage.NewStoragePoolUUID),
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	createArgs = append(createArgs, modelinternal.CreateModelDefaultStoragePoolArg{
		Attributes: nil,
		Name:       "test-default-pool-2",
		Origin:     storage.StoragePoolOriginProviderDefault,
		Type:       "my-provider",
		UUID:       tc.Must(c, storage.NewStoragePoolUUID),
	})
	err = st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT uuid FROM storage_pool",
	)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	var uuids []string
	for rows.Next() {
		var uuid string
		err = rows.Scan(&uuid)
		uuids = append(uuids, uuid)
		c.Assert(err, tc.ErrorIsNil)
	}

	c.Check(uuids, tc.SameContents, []string{
		createArgs[0].UUID.String(),
		createArgs[1].UUID.String(),
	})
}

func (s *modelSuite) TestSetModelStoragePools(c *tc.C) {
	poolUUID1 := tc.Must(c, storage.NewStoragePoolUUID)
	poolUUID2 := tc.Must(c, storage.NewStoragePoolUUID)
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-1",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID1,
		},
		{
			Attributes: nil,
			Name:       "test-default-pool-2",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID2,
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	setArgs := []modelinternal.SetModelStoragePoolArg{
		{
			StoragePoolUUID: poolUUID1,
			StorageKind:     storage.StorageKindFilesystem,
		},
		{
			StoragePoolUUID: poolUUID2,
			StorageKind:     storage.StorageKindBlock,
		},
	}

	err = st.SetModelStoragePools(c.Context(), setArgs)
	c.Check(err, tc.ErrorIsNil)

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT storage_pool_uuid, storage_kind_id FROM model_storage_pool",
	)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	setVals := map[string]int{}
	for rows.Next() {
		var (
			kindID int
			pUUID  string
		)
		err = rows.Scan(&pUUID, &kindID)
		c.Assert(err, tc.ErrorIsNil)
		setVals[pUUID] = kindID
	}

	c.Check(setVals, tc.DeepEquals, map[string]int{
		poolUUID1.String(): int(storage.StorageKindFilesystem),
		poolUUID2.String(): int(storage.StorageKindBlock),
	})
}

// TestSetModelStoragePoolsSamePool is a regression test for
// [ModelState.SetModelStoragePools] to check that using the same pool for
// multiple types of storage kinds works with no errors.
func (s *modelSuite) TestSetModelStoragePoolsSamePool(c *tc.C) {
	poolUUID1 := tc.Must(c, storage.NewStoragePoolUUID)
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-1",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID1,
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	setArgs := []modelinternal.SetModelStoragePoolArg{
		{
			StoragePoolUUID: poolUUID1,
			StorageKind:     storage.StorageKindFilesystem,
		},
		{
			StoragePoolUUID: poolUUID1,
			StorageKind:     storage.StorageKindBlock,
		},
	}

	err = st.SetModelStoragePools(c.Context(), setArgs)
	c.Check(err, tc.ErrorIsNil)

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT storage_pool_uuid, storage_kind_id FROM model_storage_pool",
	)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	setVals := map[string]int{}
	for rows.Next() {
		var (
			kindID int
			pUUID  string
		)
		err = rows.Scan(&pUUID, &kindID)
		c.Assert(err, tc.ErrorIsNil)
		setVals[pUUID] = kindID
	}

	c.Check(setVals, tc.DeepEquals, map[string]int{
		poolUUID1.String(): int(storage.StorageKindFilesystem),
		poolUUID1.String(): int(storage.StorageKindBlock),
	})
}

func (s *modelSuite) TestSetModelStoragePoolsOverwrite(c *tc.C) {
	// Initial set of model storage pools
	poolUUID1 := tc.Must(c, storage.NewStoragePoolUUID)
	createArgs := []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-1",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID1,
		},
	}

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	setArgs := []modelinternal.SetModelStoragePoolArg{
		{
			StoragePoolUUID: poolUUID1,
			StorageKind:     storage.StorageKindFilesystem,
		},
	}

	err = st.SetModelStoragePools(c.Context(), setArgs)
	c.Check(err, tc.ErrorIsNil)

	// Overwrite model storage pools
	poolUUID2 := tc.Must(c, storage.NewStoragePoolUUID)
	poolUUID3 := tc.Must(c, storage.NewStoragePoolUUID)
	createArgs = []modelinternal.CreateModelDefaultStoragePoolArg{
		{
			Attributes: nil,
			Name:       "test-default-pool-2",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID2,
		},
		{
			Attributes: nil,
			Name:       "test-default-pool-3",
			Origin:     storage.StoragePoolOriginProviderDefault,
			Type:       "my-provider",
			UUID:       poolUUID3,
		},
	}
	err = st.EnsureDefaultStoragePools(c.Context(), createArgs)
	c.Check(err, tc.ErrorIsNil)

	setArgs = []modelinternal.SetModelStoragePoolArg{
		{
			StoragePoolUUID: poolUUID2,
			StorageKind:     storage.StorageKindFilesystem,
		},
		{
			StoragePoolUUID: poolUUID3,
			StorageKind:     storage.StorageKindBlock,
		},
	}

	err = st.SetModelStoragePools(c.Context(), setArgs)
	c.Check(err, tc.ErrorIsNil)

	rows, err := s.DB().QueryContext(
		c.Context(),
		"SELECT storage_pool_uuid, storage_kind_id FROM model_storage_pool",
	)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	setVals := map[string]int{}
	for rows.Next() {
		var (
			kindID int
			pUUID  string
		)
		err = rows.Scan(&pUUID, &kindID)
		c.Assert(err, tc.ErrorIsNil)
		setVals[pUUID] = kindID
	}

	c.Check(setVals, tc.DeepEquals, map[string]int{
		poolUUID2.String(): int(storage.StorageKindFilesystem),
		poolUUID3.String(): int(storage.StorageKindBlock),
	})
}

// TestSetModelStoragePoolsPoolNotFound test that when setting a model storage
// pool and the pool does not exist the caller gets back an error satisfying
// [storageerrors.StoragePoolNotFound].
func (s *modelSuite) TestSetModelStoragePoolsPoolNotFound(c *tc.C) {
	poolUUID := tc.Must(c, storage.NewStoragePoolUUID)

	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	setArgs := []modelinternal.SetModelStoragePoolArg{
		{
			StoragePoolUUID: poolUUID,
			StorageKind:     storage.StorageKindFilesystem,
		},
	}

	err := st.SetModelStoragePools(c.Context(), setArgs)
	c.Check(err, tc.ErrorIs, storageerrors.StoragePoolNotFound)
}

func (s *modelSuite) TestIsImportingModelNotImporting(c *tc.C) {
	// Populate the model table in the model database
	modelUUID := uuid.MustNewUUID().String()
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := s.ModelTxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type) 
VALUES (?, ?, 'test-model', 'admin', 'iaas', 'test-cloud', 'ec2')
		`, modelUUID, "controller-uuid")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	isImporting, err := st.IsImportingModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isImporting, tc.Equals, false)
}

func (s *modelSuite) TestIsImportingModelImporting(c *tc.C) {
	// Populate the model table in the model database
	modelUUID := uuid.MustNewUUID().String()
	st := NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err := s.ModelTxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type) 
VALUES (?, ?, 'test-model', 'admin', 'iaas', 'test-cloud', 'ec2')
		`, modelUUID, "controller-uuid"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO model_migrating (uuid, model_uuid) VALUES (?, ?)
		`, uuid.MustNewUUID().String(), modelUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	isImporting, err := st.IsImportingModel(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(isImporting, tc.Equals, true)
}

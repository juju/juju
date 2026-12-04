// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package model

import (
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"database/sql"
	"encoding/hex"
	"io"
	"strings"
	"testing"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"

	coreagentbinary "github.com/juju/juju/core/agentbinary"
	coreapplication "github.com/juju/juju/core/application"
	corearch "github.com/juju/juju/core/arch"
	corebase "github.com/juju/juju/core/base"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/objectstore"
	"github.com/juju/juju/core/semversion"
	coreunit "github.com/juju/juju/core/unit"
	unittesting "github.com/juju/juju/core/unit/testing"
	jujuversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/domain"
	domainagentbinary "github.com/juju/juju/domain/agentbinary"
	agentbinarystate "github.com/juju/juju/domain/agentbinary/state/model"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	applicationstate "github.com/juju/juju/domain/application/state"
	"github.com/juju/juju/domain/deployment"
	"github.com/juju/juju/domain/life"
	domainmachine "github.com/juju/juju/domain/machine"
	machineerrors "github.com/juju/juju/domain/machine/errors"
	machinestate "github.com/juju/juju/domain/machine/state"
	modelagenterrors "github.com/juju/juju/domain/modelagent/errors"
	domainnetwork "github.com/juju/juju/domain/network"
	removalstatemodel "github.com/juju/juju/domain/removal/state/model"
	schematesting "github.com/juju/juju/domain/schema/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

type modelStateSuite struct {
	schematesting.ModelSuite
}

func TestModelStateSuite(t *testing.T) {
	tc.Run(t, &modelStateSuite{})
}

// TestGetModelAgentVersionSuccess tests that ControllerState.GetModelAgentVersion is
// correct in the expected case when the model exists.
func (s *modelStateSuite) TestGetModelAgentVersionSuccess(c *tc.C) {
	expectedVersion, err := semversion.Parse("4.21.54")
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	s.setModelTargetAgentVersion(c, expectedVersion.String())

	obtainedVersion, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedVersion, tc.DeepEquals, expectedVersion)
}

// TestGetModelAgentVersionModelNotFound tests that ControllerState.GetModelAgentVersion
// returns modelerrors.NotFound when the model does not exist in the DB.
func (s *modelStateSuite) TestGetModelAgentVersionModelNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	_, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestGetModelAgentVersionCantParseVersion tests that ControllerState.GetModelAgentVersion
// returns an appropriate error when the agent version in the DB is invalid.
func (s *modelStateSuite) TestGetModelAgentVersionCantParseVersion(c *tc.C) {
	s.setModelTargetAgentVersion(c, "invalid-version")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetModelTargetAgentVersion(c.Context())
	c.Check(err, tc.ErrorMatches, `parsing agent version: invalid version "invalid-version".*`)
}

// TestGetMachineTargetAgentVersion asserts the happy path of getting the target
// agent version for machine that exists.
func (s *modelStateSuite) TestGetMachineTargetAgentVersion(c *tc.C) {
	machineUUID, _ := s.addMachine(c)
	s.setMachineAgentVersion(c, machineUUID.String(), "4.0.0")
	s.setModelTargetAgentVersion(c, "4.0.1")

	st := NewState(s.TxnRunnerFactory())
	vers, err := st.GetMachineTargetAgentVersion(
		c.Context(),
		machineUUID.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(vers, tc.DeepEquals, coreagentbinary.Version{
		Number: semversion.MustParse("4.0.1"),
		Arch:   "amd64",
	})
}

// TestGetMachineTargetAgentVersionTargetVersionNotSet test that if no target
// agent version has been set we get back an error satisfying
// [modelagenterrors.AgentVersionNotFound].
func (s *modelStateSuite) TestGetMachineTargetAgentVersionTargetVersionNotSet(c *tc.C) {
	machineUUID, _ := s.addMachine(c)
	s.setMachineAgentVersion(c, machineUUID.String(), "4.0.0")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetMachineTargetAgentVersion(
		c.Context(),
		machineUUID.String(),
	)
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

func (s *modelStateSuite) TestGetMachineTargetAgentVersionCantParseVersion(c *tc.C) {
	machineUUID, _ := s.addMachine(c)
	s.setMachineAgentVersion(c, machineUUID.String(), "4.0.0")
	s.setModelTargetAgentVersion(c, "invalid-version")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetMachineTargetAgentVersion(c.Context(), machineUUID.String())
	c.Check(err, tc.ErrorMatches, `parsing machine .* agent version: invalid version "invalid-version".*`)
}

// TestGetMachineTargetAgentVersionNotFound is asserting that if the machine exists
// and the model's target agent version has been set but we don't have reported
// agent version for the machine we back an error satisfying
// [modelagenterrors.AgentVersionNotFound].
func (s *modelStateSuite) TestGetMachineTargetAgentVersionNotFound(c *tc.C) {
	machineUUID, _ := s.addMachine(c)
	s.setModelTargetAgentVersion(c, "4.0.1")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetMachineTargetAgentVersion(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestGetMachineTargetAgentVersionMachineNotFound is testing that if we try and get
// the target agent version for a machine that does not exist we get back a
// [machineerrors.MachineNotFound] error.
func (s *modelStateSuite) TestGetMachineTargetAgentVersionMachineNotFound(c *tc.C) {
	machineUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	_, err = st.GetMachineTargetAgentVersion(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestGetMachineRunningAgentBinaryVersion is testing that if we try and get
// the running agent version for a machine that does not exist we get back a
// [machineerrors.MachineNotFound] error.
func (s *modelStateSuite) TestGetMachineRunningAgentBinaryVersionMachineNotFound(c *tc.C) {
	machineUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	_, err = st.GetMachineRunningAgentBinaryVersion(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

// TestGetMachineRunningAgentBinaryVersionNotFound is testing that if machine
// has not set it's running agent binary version and we ask for it we get back
// an error satisfying [modelagenterrors.AgentVersionNotFound].
func (s *modelStateSuite) TestGetMachineRunningAgentBinaryVersionNotFound(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetMachineRunningAgentBinaryVersion(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestGetMachineRunningAgentBinaryVersion asserts the happy path.
func (s *modelStateSuite) TestGetMachineRunningAgentBinaryVersion(c *tc.C) {
	machineUUID, _ := s.addMachine(c)
	s.setMachineAgentVersion(c, machineUUID.String(), "4.1.1")

	st := NewState(s.TxnRunnerFactory())
	ver, err := st.GetMachineRunningAgentBinaryVersion(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver, tc.DeepEquals, coreagentbinary.Version{
		Number: semversion.MustParse("4.1.1"),
		Arch:   corearch.AMD64,
	})
}

// TestGetUnitTargetAgentVersion is testing the happy path of getting a units
// target agent binary version.
func (s *modelStateSuite) TestGetUnitTargetAgentBinaryVersion(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	s.setUnitAgentVersion(c, unitUUID, "4.0.0")
	s.setModelTargetAgentVersion(c, "4.0.1")

	st := NewState(s.TxnRunnerFactory())
	vers, err := st.GetUnitTargetAgentVersion(
		c.Context(),
		unitUUID,
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(vers, tc.DeepEquals, coreagentbinary.Version{
		Number: semversion.MustParse("4.0.1"),
		Arch:   "amd64",
	})
}

// TestGetUnitAgentVersionCantParseVersion test that when the target agent
// version can't be parsed by state we get back an error.
func (s *modelStateSuite) TestGetUnitTargetAgentVersionCantParseVersion(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	s.setUnitAgentVersion(c, unitUUID, "4.0.0")
	s.setModelTargetAgentVersion(c, "invalid-version")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetUnitTargetAgentVersion(c.Context(), unitUUID)
	c.Check(err, tc.ErrorMatches, `parsing unit .* target agent version "invalid-version": invalid version "invalid-version".*`)
}

// TestGetUnitAgentVersionNotFound asserts that if the unit has not record a
// agent binary version yet we get back a
// [modelagenterrors.AgentVersionNotFound] error.
func (s *modelStateSuite) TestGetUnitTargetAgentVersionNotFound(c *tc.C) {
	unitUUID := s.createTestingUnit(c)

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetUnitTargetAgentVersion(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestGetUnitTargetAgentVersionModelVersionNotFound is testing that if no
// target agent version has been set for the model we get back a
// [modelagenterrors.AgentVersionNotFound] error.
func (s *modelStateSuite) TestGetUnitTargetAgentVersionModelVersionNotFound(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	s.setUnitAgentVersion(c, unitUUID, "4.1.1")

	st := NewState(s.TxnRunnerFactory())
	_, err := st.GetUnitTargetAgentVersion(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestSetMachineRunningAgentBinaryVersionSuccess asserts that if we attempt to
// set the running agent binary version for a machine that doesn't exist we get
// back an error that satisfies [machineerrors.MachineNotFound].
func (s *modelStateSuite) TestSetMachineRunningAgentBinaryVersionMachineNotFound(c *tc.C) {
	machineUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	err = st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *modelStateSuite) TestMachineSetRunningAgentBinaryVersionMachineDead(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	removalSt := removalstatemodel.NewState(
		s.TxnRunnerFactory(),
		loggertesting.WrapCheckLog(c),
	)
	_, err := removalSt.EnsureMachineNotAliveCascade(c.Context(), machineUUID.String(), true)
	c.Assert(err, tc.ErrorIsNil)
	err = removalSt.MarkMachineAsDead(c.Context(), machineUUID.String())
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	err = st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.Arch("noexist"),
		},
	)
	c.Assert(err, tc.ErrorIs, machineerrors.MachineIsDead)
}

// TestSetMachineRunningAgentBinaryVersionNotSupportedArch tests that if we provide an
// architecture that isn't supported by the database we get back an error
// that satisfies [coreerrors.NotValid].
func (s *modelStateSuite) TestSetMachineRunningAgentBinaryVersionNotSupportedArch(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	st := NewState(s.TxnRunnerFactory())
	err := st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.Arch("noexist"),
		},
	)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

// TestSetMachineRunningAgentBinaryVersion asserts setting the initial agent
// binary version (happy path).
func (s *modelStateSuite) TestSetMachineRunningAgentBinaryVersion(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	st := NewState(s.TxnRunnerFactory())
	err := st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	var (
		obtainedMachineUUID string
		obtainedVersion     string
		obtainedArch        string
	)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		stmt := `
SELECT machine_uuid,
       version,
       name
FROM machine_agent_version
INNER JOIN architecture ON machine_agent_version.architecture_id = architecture.id
WHERE machine_uuid = ?
	`

		return tx.QueryRowContext(ctx, stmt, machineUUID).Scan(
			&obtainedMachineUUID,
			&obtainedVersion,
			&obtainedArch,
		)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedMachineUUID, tc.Equals, machineUUID.String())
	c.Check(obtainedVersion, tc.Equals, jujuversion.Current.String())
	c.Check(obtainedArch, tc.Equals, corearch.ARM64)
}

// TestSetMachineRunningAgentBinaryVersion asserts setting the initial agent
// binary version (happy path) and then updating the value.
func (s *modelStateSuite) TestSetMachineRunningAgentBinaryVersionUpdate(c *tc.C) {
	machineUUID, _ := s.addMachine(c)

	st := NewState(s.TxnRunnerFactory())
	err := st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	var (
		obtainedMachineUUID string
		obtainedVersion     string
		obtainedArch        string
	)
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		stmt := `
SELECT machine_uuid,
       version,
       name
FROM machine_agent_version
INNER JOIN architecture ON machine_agent_version.architecture_id = architecture.id
WHERE machine_uuid = ?
	`

		return tx.QueryRowContext(ctx, stmt, machineUUID).Scan(
			&obtainedMachineUUID,
			&obtainedVersion,
			&obtainedArch,
		)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedMachineUUID, tc.Equals, machineUUID.String())
	c.Check(obtainedVersion, tc.Equals, jujuversion.Current.String())

	// Update
	err = st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(obtainedArch, tc.Equals, corearch.ARM64)
}

// TestSetUnitRunningAgentBinaryVersionUnitNotFound asserts that if we attempt to set the
// running agent binary version for a unit that doesn't exist we get back
// an error that satisfies [applicationerrors.UnitNotFound].
func (s *modelStateSuite) TestSetUnitRunningAgentBinaryVersionUnitNotFound(c *tc.C) {
	unitUUID := unittesting.GenUnitUUID(c)

	st := NewState(s.TxnRunnerFactory())
	err := st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

// TestSetUnitRunningAgentBinaryVersionNotSupportedArch tests that if we provide
// an architecture that isn't supported by the database we get back an error
// that satisfies [coreerrors.NotSupported].
func (s *modelStateSuite) TestSetUnitRunningAgentBinaryVersionNotSupportedArch(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	st := NewState(s.TxnRunnerFactory())
	err := st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.Arch("noexist"),
		},
	)
	c.Assert(err, tc.ErrorIs, coreerrors.NotSupported)
}

// TestSetUnitRunningAgentBinaryVersion asserts setting the initial agent binary
// version (happy path).
func (s *modelStateSuite) TestSetUnitRunningAgentBinaryVersion(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	st := NewState(s.TxnRunnerFactory())
	err := st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	ver, err := st.GetUnitRunningAgentBinaryVersion(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.Arch, tc.Equals, corearch.ARM64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.Number.String(), tc.Equals, jujuversion.Current.String())
	c.Check(ver.Arch, tc.Equals, corearch.ARM64)
}

// TestSetRunningAgentBinaryVersionUpdate asserts setting the initial agent binary
// version (happy path) and then updating the value.
func (s *modelStateSuite) TestSetUnitRunningAgentBinaryVersionUpdate(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	st := NewState(s.TxnRunnerFactory())
	err := st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: jujuversion.Current,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	ver, err := st.GetUnitRunningAgentBinaryVersion(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.Arch, tc.Equals, corearch.ARM64)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.Number.String(), tc.Equals, jujuversion.Current.String())
	c.Check(ver.Arch, tc.Equals, corearch.ARM64)

	// Update
	newVersion := jujuversion.Current
	newVersion.Patch++
	err = st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: newVersion,
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	ver, err = st.GetUnitRunningAgentBinaryVersion(c.Context(), unitUUID)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.Number.String(), tc.Equals, newVersion.String())
	c.Check(ver.Arch, tc.Equals, corearch.ARM64)
}

// TestGetUnitRunningAgentBinaryVersionUnitNotFound tests that if we ask for the
// running unit agent binary version for a unit that doesn't exist we get
// [applicationerrors.UnitNotFound] error.
func (s *modelStateSuite) TestGetUnitRunningAgentBinaryVersionUnitNotFound(c *tc.C) {
	unitUUID := unittesting.GenUnitUUID(c)
	_, err := NewState(s.TxnRunnerFactory()).GetUnitRunningAgentBinaryVersion(
		c.Context(), unitUUID,
	)
	c.Assert(err, tc.ErrorIs, applicationerrors.UnitNotFound)
}

// TestGetUnitRunningAgentBinaryVersionNotFound tests that if no reported
// running agent binary version has been set for a unit we get an error that
// satisfies [modelagenterrors.AgentVersionNotFound].
func (s *modelStateSuite) TestGetUnitRunningAgentBinaryVersionNotFound(c *tc.C) {
	unitUUID := s.createTestingUnit(c)
	_, err := NewState(s.TxnRunnerFactory()).GetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
	)
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotFound)
}

// TestMachinesNotAtTargetAgentVersionEmpty tests that if the model has no
// machines we get back an empty list for
// [State.GetMachinesNotAtTargetAgentVersion].
func (s *modelStateSuite) TestMachinesNotAtTargetAgentVersionEmpty(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetMachinesNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(list), tc.Equals, 0)
}

// TestMachinesNotAtTargetAgentVersionUnreported is testing that when we have
// a machine that has no reported agent version in the database it appears in
// the list returned.
func (s *modelStateSuite) TestMachinesNotAtTargetAgentVersionUnreported(c *tc.C) {
	_, notRegName := s.addMachine(c)
	regUUID, _ := s.addMachine(c)

	s.setModelTargetAgentVersion(c, "4.0.1")
	s.setMachineAgentVersion(c, regUUID.String(), "4.0.1")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetMachinesNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []machine.Name{
		notRegName,
	})
}

// TestMachinesNotAtTargetAgentVersionFallingBehind is testing that when a
// machine's agent version is behind that of the target for the model it is
// reported in the list.
func (s *modelStateSuite) TestMachinesNotAtTargetAgentVersionFallingBehind(c *tc.C) {
	m1UUID, m1Name := s.addMachine(c)
	m2UUID, m2Name := s.addMachine(c)

	s.setModelTargetAgentVersion(c, "4.1.0")
	s.setMachineAgentVersion(c, m1UUID.String(), "4.0.1")
	s.setMachineAgentVersion(c, m2UUID.String(), "4.0.1")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetMachinesNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []machine.Name{
		m1Name, m2Name,
	})
}

// TestMachinesNotAtTargetAgentVersionAllUptoDate is testing that all the
// machines are at the same version as that of the target model agent version
// the list returned is empty.
func (s *modelStateSuite) TestMachinesNotAtTargetAgentVersionAllUptoDate(c *tc.C) {
	m1UUID, _ := s.addMachine(c)
	m2UUID, _ := s.addMachine(c)

	s.setModelTargetAgentVersion(c, "4.1.0")
	s.setMachineAgentVersion(c, m1UUID.String(), "4.1.0")
	s.setMachineAgentVersion(c, m2UUID.String(), "4.1.0")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetMachinesNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(list), tc.Equals, 0)
}

// TestUnitsNotAtTargetAgentVersionEmpty tests that if the model has no
// units we get back an empty list for
// [State.GetUnitsNotAtTargetAgentVersion].
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionEmpty(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(list), tc.Equals, 0)
}

// TestUnitsNotAtTargetAgentVersionUnreported is testing that when we have
// a unit that has no reported agent version in the database it appears in
// the list returned.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionUnreported(c *tc.C) {
	s.createTestingApplicationWithName(c, "foo")
	s.createTestingUnitForApplication(c, "foo")
	unit2UUID := s.createTestingUnitForApplication(c, "foo")
	s.setModelTargetAgentVersion(c, "4.0.1")
	s.setUnitAgentVersion(c, unit2UUID, "4.0.1")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []coreunit.Name{
		coreunit.Name("foo/0"),
	})
}

// TestUnitsNotAtTargetAgentVersionIgnoresSyntheticCMRUnits tests that
// synthetic CMR units are excluded because they do not run unit agents.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionIgnoresSyntheticCMRUnits(c *tc.C) {
	s.createTestingApplicationWithName(c, "foo")
	s.createTestingUnitForApplication(c, "foo")
	unitUUID := s.createTestingUnitForApplication(c, "foo")

	remoteAppUUID := s.createTestingApplicationWithName(c, "remote-app")
	s.createTestingUnitForApplication(c, "remote-app")

	// Convert the application to a synthetic CMR application after adding its
	// unit. The application state rejects adding units to synthetic apps.
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET source_id = 2, architecture_id = NULL
WHERE uuid = (
    SELECT charm_uuid
    FROM application
    WHERE uuid = ?
)`, remoteAppUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	s.setModelTargetAgentVersion(c, "4.0.1")
	s.setUnitAgentVersion(c, unitUUID, "4.0.1")

	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []coreunit.Name{
		coreunit.Name("foo/0"),
	})
}

// TestUnitsNotAtTargetAgentVersionIgnoresSyntheticCMRUnitsStaleVersion
// tests that a synthetic CMR unit is excluded even when a stale agent
// version is recorded for it. The charm source filter is applied in the CTE
// before the join on the target agent version view, so no version state on a
// CMR unit can make it appear in the list.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionIgnoresSyntheticCMRUnitsStaleVersion(c *tc.C) {
	s.createTestingApplicationWithName(c, "foo")
	unitUUID := s.createTestingUnitForApplication(c, "foo")

	remoteAppUUID := s.createTestingApplicationWithName(c, "remote-app")
	remoteUnitUUID := s.createTestingUnitForApplication(c, "remote-app")

	// Convert the application to a synthetic CMR application after adding its
	// unit. The application state rejects adding units to synthetic apps.
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET source_id = 2, architecture_id = NULL
WHERE uuid = (
    SELECT charm_uuid
    FROM application
    WHERE uuid = ?
)`, remoteAppUUID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	s.setModelTargetAgentVersion(c, "4.1.0")
	// Synthetic CMR units never report an agent version in practice, but
	// record a stale one to prove the exclusion holds regardless of any
	// recorded version state.
	s.setUnitAgentVersion(c, remoteUnitUUID, "4.0.1")
	// A normal unit behind the target version must still be reported.
	s.setUnitAgentVersion(c, unitUUID, "4.0.1")

	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []coreunit.Name{
		coreunit.Name("foo/0"),
	})
}

// TestUnitsNotAtTargetAgentVersionFallingBehind is testing that when a
// unit's agent version is behind that of the target for the model it is
// reported in the list.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionFallingBehind(c *tc.C) {
	s.createTestingApplicationWithName(c, "foo")
	unit1UUID := s.createTestingUnitForApplication(c, "foo")
	unit2UUID := s.createTestingUnitForApplication(c, "foo")
	s.setModelTargetAgentVersion(c, "4.1.0")
	s.setUnitAgentVersion(c, unit1UUID, "4.0.1")
	s.setUnitAgentVersion(c, unit2UUID, "4.0.1")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []coreunit.Name{
		coreunit.Name("foo/0"), coreunit.Name("foo/1"),
	})
}

// TestUnitsNotAtTargetAgentVersionAllUptoDate is testing that all the
// units are at the same version as that of the target model agent version
// the list returned is empty.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionAllUptoDate(c *tc.C) {
	s.createTestingApplicationWithName(c, "foo")
	unit1UUID := s.createTestingUnitForApplication(c, "foo")
	unit2UUID := s.createTestingUnitForApplication(c, "foo")
	s.setModelTargetAgentVersion(c, "4.1.0")
	s.setUnitAgentVersion(c, unit1UUID, "4.1.0")
	s.setUnitAgentVersion(c, unit2UUID, "4.1.0")
	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(list), tc.Equals, 0)
}

// TestUnitsNotAtTargetAgentVersionExcludesRemoteUnits verifies that synthetic
// cross-model-relation units are never reported as lagging. Such units use a
// CMR-source charm (charm_source.source_id = 2) and run no agent, so without
// the charm-source filter they would be caught by the "unit has no reported
// version" branch of the query. This made the migration precheck fail on any
// model with an active CMR. See juju/juju#22927.
func (s *modelStateSuite) TestUnitsNotAtTargetAgentVersionExcludesRemoteUnits(c *tc.C) {
	// A real, unreported unit is still reported.
	s.createTestingApplicationWithName(c, "foo")
	s.createTestingUnitForApplication(c, "foo")

	// A synthetic remote application and its agentless unit must be excluded.
	// Mark the charm as CMR source after adding the unit (the application state
	// rejects adding units to synthetic apps).
	remoteAppUUID := s.createTestingApplicationWithName(c, "remote-app")
	s.createTestingUnitForApplication(c, "remote-app")
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET source_id = 2, architecture_id = NULL
WHERE uuid = (SELECT charm_uuid FROM application WHERE uuid = ?)`,
			remoteAppUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	s.setModelTargetAgentVersion(c, "4.1.0")

	st := NewState(s.TxnRunnerFactory())
	list, err := st.GetUnitsNotAtTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(list, tc.DeepEquals, []coreunit.Name{
		coreunit.Name("foo/0"),
	})
}

// TestGetMachinesAgentBinaryMetadataNoMachines is testing that if the model
// has no machines we get back an empty list of machine agent binary metadata.
func (s *modelStateSuite) TestGetMachinesAgentBinaryMetadataNoMachines(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	data, err := st.GetMachinesAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(len(data), tc.Equals, 0)
}

// TestGetMachinesAgentBinaryMetadata tests the happy path of
// [State.GetMachinesAgentBinaryMetadata]. We assert that with multiple machines
// on different agent binaries the each machine is correctly associated.
func (s *modelStateSuite) TestGetMachinesAgentBinaryMetadata(c *tc.C) {
	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	versionARM64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.ARM64,
	}

	metaAMD64 := s.registerAgentBinary(c, versionAMD64)
	metaARM64 := s.registerAgentBinary(c, versionARM64)

	st := NewState(s.TxnRunnerFactory())
	expected := map[machine.Name]coreagentbinary.Metadata{}

	for range 5 {
		machineUUID, machineName := s.addMachine(c)
		err := st.SetMachineRunningAgentBinaryVersion(
			c.Context(), machineUUID.String(), versionAMD64,
		)
		c.Assert(err, tc.ErrorIsNil)
		expected[machineName] = metaAMD64
	}
	for range 5 {
		machineUUID, machineName := s.addMachine(c)
		err := st.SetMachineRunningAgentBinaryVersion(
			c.Context(), machineUUID.String(), versionARM64,
		)
		c.Assert(err, tc.ErrorIsNil)
		expected[machineName] = metaARM64
	}

	data, err := st.GetMachinesAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.DeepEquals, expected)
}

// TestGetMachinesAgentBinaryMetadataMachineNotSet is testing that given a set
// of machines within the model if at least one of these machines does not have
// an agent binary version set we get back an error that satisfies
// [modelagenterrors.AgentVersionNotSet].
//
// We would expect to see this situation arise when a machine has been
// provisioned by Juju but the machine agent running on the machine has not yet
// come to life and reported their agent version back up to the controller.
func (s *modelStateSuite) TestGetMachinesAgentBinaryMetadataMachineNotSet(c *tc.C) {
	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	s.registerAgentBinary(c, versionAMD64)

	st := NewState(s.TxnRunnerFactory())

	for range 5 {
		machineUUID, _ := s.addMachine(c)
		err := st.SetMachineRunningAgentBinaryVersion(
			c.Context(), machineUUID.String(), versionAMD64,
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	// This is our rogue machine with no agent version set.
	s.addMachine(c)

	data, err := st.GetMachinesAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotSet)
	c.Check(len(data), tc.Equals, 0)
}

// TestGetMachinesAgentBinaryMetadataMissingAgentBinary is testing that if every
// machine in the model correctly has their agent version set but the agent
// binary store is missing records for at least one of the agent binaries on
// the machine we get back an error that satisfies
// [modelagenterrors.MissingAgentBinaries]
func (s *modelStateSuite) TestGetMachinesAgentBinaryMetadataMissingAgentBinary(c *tc.C) {
	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	s.registerAgentBinary(c, versionAMD64)

	st := NewState(s.TxnRunnerFactory())

	for range 5 {
		machineUUID, _ := s.addMachine(c)
		err := st.SetMachineRunningAgentBinaryVersion(
			c.Context(), machineUUID.String(), versionAMD64,
		)
		c.Assert(err, tc.ErrorIsNil)
	}

	// This is the machine that is running an agent version for which there
	// exists no agent binaries in the store.
	machineUUID, _ := s.addMachine(c)
	err := st.SetMachineRunningAgentBinaryVersion(
		c.Context(),
		machineUUID.String(),
		coreagentbinary.Version{
			Number: semversion.MustParse("4.1.0"),
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	data, err := st.GetMachinesAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIs, modelagenterrors.MissingAgentBinaries)
	c.Check(len(data), tc.Equals, 0)
}

func (s *modelStateSuite) TestGetMachineAgentBinaryMetadataMachineNotFound(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	_, err := st.GetMachineAgentBinaryMetadata(c.Context(), "0")
	c.Assert(err, tc.ErrorIs, machineerrors.MachineNotFound)
}

func (s *modelStateSuite) TestGetMachineAgentBinaryMetadata(c *tc.C) {
	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	versionARM64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.ARM64,
	}

	metaAMD64 := s.registerAgentBinary(c, versionAMD64)
	metaARM64 := s.registerAgentBinary(c, versionARM64)

	st := NewState(s.TxnRunnerFactory())

	amdMachineUUID, amdMachineName := s.addMachine(c)
	err := st.SetMachineRunningAgentBinaryVersion(
		c.Context(), amdMachineUUID.String(), versionAMD64,
	)
	c.Assert(err, tc.ErrorIsNil)

	armMachineUUID, armMachineName := s.addMachine(c)
	err = st.SetMachineRunningAgentBinaryVersion(
		c.Context(), armMachineUUID.String(), versionARM64,
	)
	c.Assert(err, tc.ErrorIsNil)

	amdMeta, err := st.GetMachineAgentBinaryMetadata(c.Context(), amdMachineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(amdMeta, tc.DeepEquals, metaAMD64)

	armMeta, err := st.GetMachineAgentBinaryMetadata(c.Context(), armMachineName.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(armMeta, tc.DeepEquals, metaARM64)
}

func (s *modelStateSuite) TestGetMachineAgentBinaryMetadataMachineNotSet(c *tc.C) {
	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	s.registerAgentBinary(c, versionAMD64)

	st := NewState(s.TxnRunnerFactory())

	_, machineName := s.addMachine(c)

	_, err := st.GetMachineAgentBinaryMetadata(c.Context(), machineName.String())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotSet)
}

// TestGetUnitAgentBinaryMetadata tests the happy path of
// [State.GetUnitsAgentBinaryMetadata]. We assert that with multiple units on
// different agent binaries the each unit is correctly associated.
func (s *modelStateSuite) TestGetUnitAgentBinaryMetadata(c *tc.C) {
	s.insertModel(c, model.IAAS)

	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	versionARM64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.ARM64,
	}

	metaAMD64 := s.registerAgentBinary(c, versionAMD64)
	metaARM64 := s.registerAgentBinary(c, versionARM64)

	s.createTestingApplicationWithName(c, "foo")

	st := NewState(s.TxnRunnerFactory())
	expected := map[coreunit.Name]coreagentbinary.Metadata{}

	for i := range 5 {
		unitUUID := s.createTestingUnitForApplication(c, "foo")
		err := st.SetUnitRunningAgentBinaryVersion(c.Context(), unitUUID, versionAMD64)
		c.Assert(err, tc.ErrorIsNil)
		unitName, err := coreunit.NewNameFromParts("foo", i)
		c.Assert(err, tc.ErrorIsNil)
		expected[unitName] = metaAMD64
	}

	s.createTestingApplicationWithName(c, "foo1")
	for i := range 5 {
		unitUUID := s.createTestingUnitForApplication(c, "foo1")
		err := st.SetUnitRunningAgentBinaryVersion(c.Context(), unitUUID, versionARM64)
		c.Assert(err, tc.ErrorIsNil)
		unitName, err := coreunit.NewNameFromParts("foo1", i)
		c.Assert(err, tc.ErrorIsNil)
		expected[unitName] = metaARM64
	}

	data, err := st.GetUnitsAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.DeepEquals, expected)
}

// TestGetUnitsAgentBinaryMetadataCAAS verifies that CAAS unit agents do not
// require a corresponding binary in the model object store. Their binaries
// are delivered in the operator OCI image.
func (s *modelStateSuite) TestGetUnitsAgentBinaryMetadataCAAS(c *tc.C) {
	s.insertModel(c, model.CAAS)

	s.createTestingApplicationWithName(c, "foo")
	unitUUID := s.createTestingUnitForApplication(c, "foo")
	s.setUnitAgentVersion(c, unitUUID, "4.1.0")

	st := NewState(s.TxnRunnerFactory())
	data, err := st.GetUnitsAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.HasLen, 0)
}

// TestGetUnitsAgentBinaryMetadataIgnoresSyntheticCMRUnits verifies that stale
// agent version records on synthetic CMR units do not cause metadata export to
// fail or appear in the result.
func (s *modelStateSuite) TestGetUnitsAgentBinaryMetadataIgnoresSyntheticCMRUnits(c *tc.C) {
	s.insertModel(c, model.IAAS)

	version := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	expectedMetadata := s.registerAgentBinary(c, version)

	s.createTestingApplicationWithName(c, "foo")
	unitUUID := s.createTestingUnitForApplication(c, "foo")
	s.setUnitAgentVersion(c, unitUUID, version.Number.String())

	remoteAppUUID := s.createTestingApplicationWithName(c, "remote-app")
	remoteUnitUUID := s.createTestingUnitForApplication(c, "remote-app")
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
UPDATE charm
SET source_id = 2, architecture_id = NULL
WHERE uuid = (SELECT charm_uuid FROM application WHERE uuid = ?)`,
			remoteAppUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	// Synthetic CMR units do not report agent versions. Create a stale record to
	// ensure the metadata query and the count query exclude the same population.
	s.setUnitAgentVersion(c, remoteUnitUUID, version.Number.String())

	st := NewState(s.TxnRunnerFactory())
	data, err := st.GetUnitsAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(data, tc.DeepEquals, map[coreunit.Name]coreagentbinary.Metadata{
		"foo/0": expectedMetadata,
	})
}

// TestGetUnitsAgentBinaryMetadataUnitNotSet is testing that given a set
// of units within the model if at least one of these units does not have
// an agent binary version set we get back an error that satisfies
// [modelagenterrors.AgentVersionNotSet].
//
// We would expect to see this situation arise when a unit has been
// provisioned by Juju but the agent running on the unit has not yet
// come to life and reported their agent version back up to the controller.
func (s *modelStateSuite) TestGetUnitsAgentBinaryMetadataUnitNotSet(c *tc.C) {
	s.insertModel(c, model.IAAS)

	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	s.registerAgentBinary(c, versionAMD64)

	s.createTestingApplicationWithName(c, "foo")
	st := NewState(s.TxnRunnerFactory())

	for range 5 {
		unitUUID := s.createTestingUnitForApplication(c, "foo")
		err := st.SetUnitRunningAgentBinaryVersion(c.Context(), unitUUID, versionAMD64)
		c.Assert(err, tc.ErrorIsNil)
	}

	// This is our rogue machine with no agent version set.
	s.createTestingUnitForApplication(c, "foo")

	data, err := st.GetUnitsAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIs, modelagenterrors.AgentVersionNotSet)
	c.Check(len(data), tc.Equals, 0)
}

// TestGetUnitsAgentBinaryMetadataMissingAgentBinary is testing that if every
// unit in the model correctly has their agent version set but the agent
// binary store is missing records for at least one of the agent binaries on
// the unit we get back an error that satisfies
// [modelagenterrors.MissingAgentBinaries]
func (s *modelStateSuite) TestGetUnitAgentBinaryMetadataMissingAgentBinary(c *tc.C) {
	s.insertModel(c, model.IAAS)

	versionAMD64 := coreagentbinary.Version{
		Number: semversion.MustParse("4.1.0"),
		Arch:   corearch.AMD64,
	}
	s.registerAgentBinary(c, versionAMD64)

	s.createTestingApplicationWithName(c, "foo")
	st := NewState(s.TxnRunnerFactory())

	for range 5 {
		unitUUID := s.createTestingUnitForApplication(c, "foo")
		err := st.SetUnitRunningAgentBinaryVersion(c.Context(), unitUUID, versionAMD64)
		c.Assert(err, tc.ErrorIsNil)
	}

	// This is the unit that is running an agent version for which there
	// exists no agent binaries in the store.
	unitUUID := s.createTestingUnitForApplication(c, "foo")
	err := st.SetUnitRunningAgentBinaryVersion(
		c.Context(),
		unitUUID,
		coreagentbinary.Version{
			Number: semversion.MustParse("4.1.0"),
			Arch:   corearch.ARM64,
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	data, err := st.GetUnitsAgentBinaryMetadata(c.Context())
	c.Assert(err, tc.ErrorIs, modelagenterrors.MissingAgentBinaries)
	c.Check(len(data), tc.Equals, 0)
}

// TestSetAgentVersionStream asserts that setting the agent version stream for
// a model correctly updates the database value and is what gets returned when
// asking what is the value that has been set.
func (s *modelStateSuite) TestSetAgentVersionStream(c *tc.C) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		insertStmt := `
INSERT INTO agent_version (stream_id, target_version, latest_version) VALUES (1, '4.1.1', '4.1.1')
`
		_, err := tx.ExecContext(ctx, insertStmt)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())
	err = st.SetModelAgentStream(c.Context(), domainagentbinary.AgentStreamTesting)
	c.Assert(err, tc.ErrorIsNil)

	agentStream, err := st.GetModelAgentStream(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(agentStream, tc.Equals, domainagentbinary.AgentStreamTesting)

	// One more change for good measure.
	err = st.SetModelAgentStream(c.Context(), domainagentbinary.AgentStreamProposed)
	c.Assert(err, tc.ErrorIsNil)

	agentStream, err = st.GetModelAgentStream(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(agentStream, tc.Equals, domainagentbinary.AgentStreamProposed)
}

// TestGetMachineCountNotUsingBaseNilMachines tests that when no machines
// exist in the model [State.GetMachineCountNotUsingBase] returns zero. This is
// always regardless of the bases supplied.
func (s *modelStateSuite) TestGetMachineCountNotUsingBaseNilMachines(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machines, err := st.GetMachineCountNotUsingBase(c.Context(), []corebase.Base{
		corebase.MakeDefaultBase(corebase.UbuntuOS, "22.04"),
		corebase.MakeDefaultBase(corebase.UbuntuOS, "23.04"),
	})

	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 0)
}

// TestGetMachineCountNotUsingBaseEmptyBases tests that when no bases are
// supplied to check against the count of all machines in the model is returned.
func (s *modelStateSuite) TestGetMachineCountNotUsingBaseEmptyBases(c *tc.C) {
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	st := NewState(s.TxnRunnerFactory())

	machines, err := st.GetMachineCountNotUsingBase(c.Context(), []corebase.Base{})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 1)
}

// TestGetMachineCountNotUsingBaseHas tests that machines not running one of the
// bases in the supplied list are correctly identified. This test case expects
// machines to be found in the model.
func (s *modelStateSuite) TestGetMachineCountNotUsingBasesHas(c *tc.C) {
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"))
	st := NewState(s.TxnRunnerFactory())

	machines, err := st.GetMachineCountNotUsingBase(c.Context(), []corebase.Base{
		corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 2)
}

// TestGetMachineCountNotUsingBaseHasNone tests that when all machines in the
// model are running one of the supplied bases, that no machines are identified
// as part of the count.
func (s *modelStateSuite) TestGetMachineCountNotUsingBasesHasNot(c *tc.C) {
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "23.04"))
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"))
	st := NewState(s.TxnRunnerFactory())

	machines, err := st.GetMachineCountNotUsingBase(c.Context(), []corebase.Base{
		corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"),
		corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"),
		corebase.MakeDefaultBase(corebase.UbuntuOS, "23.04"),
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 0)
}

// TestSetModelTargetAgentVersionNotSet asserts that if no target agent version
// has been set for the model previously the operation produces an error.
//
// This isn't an expected error condition that a caller should ever have to care
// about. But we do want to see that it fails instead of being opinionated.
func (s *modelStateSuite) TestSetModelTargetAgentVersionNotSet(c *tc.C) {
	preCondition, err := semversion.Parse("4.0.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersion(c.Context(), preCondition, toVersion)
	c.Assert(err, tc.NotNil)
}

// TestSetModelTargetAgentVersionPreconditionFail asserts that in an attempt to
// set the model target agent version and the precondition fails the caller gets
// back an error and the operation does not succeed.
func (s *modelStateSuite) TestSetModelTargetAgentVersionPreconditionFail(c *tc.C) {
	preCondition, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.2.0")
	c.Assert(err, tc.ErrorIsNil)
	s.setModelTargetAgentVersion(c, "4.1.1")
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersion(c.Context(), preCondition, toVersion)
	c.Assert(err, tc.NotNil)

	ver, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.String(), tc.Equals, "4.1.1")
}

// TestSetModelTargetAgentVersion is a happy path test for
// [State.SetModelTargetAgentVersion].
func (s *modelStateSuite) TestSetModelTargetAgentVersion(c *tc.C) {
	preCondition, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.2.0")
	c.Assert(err, tc.ErrorIsNil)
	s.setModelTargetAgentVersion(c, "4.1.0")
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersion(c.Context(), preCondition, toVersion)
	c.Assert(err, tc.ErrorIsNil)

	ver, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.String(), tc.Equals, "4.2.0")
}

// TestSetModelTargetAgentVersionStreamNotSet asserts that if no target agent
// version has been set for the model previously the operation produces an
// error.
//
// This isn't an expected error condition that a caller should ever have to care
// about. But we do want to see that it fails instead of being opinionated.
func (s *modelStateSuite) TestSetModelTargetAgentVersionAndStreamNotSet(c *tc.C) {
	preCondition, err := semversion.Parse("4.0.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersionAndStream(
		c.Context(), preCondition, toVersion, domainagentbinary.AgentStreamTesting,
	)
	c.Assert(err, tc.NotNil)
}

// TestSetModelTargetAgentVersionAndStreamPreconditionFail asserts that in an
// attempt to set the model target agent version/stream and the precondition
// fails the caller gets back an error and the operation does not succeed.
func (s *modelStateSuite) TestSetModelTargetAgentVersionAndStreamPreconditionFail(c *tc.C) {
	preCondition, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.2.0")
	c.Assert(err, tc.ErrorIsNil)
	s.setModelTargetAgentVersionInfo(c, "4.1.1", "4.1.1", domainagentbinary.AgentStreamTesting)
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersionAndStream(
		c.Context(), preCondition, toVersion, domainagentbinary.AgentStreamDevel,
	)
	c.Assert(err, tc.NotNil)

	ver, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.String(), tc.Equals, "4.1.1")

	stream, err := st.GetModelAgentStream(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(stream, tc.Equals, domainagentbinary.AgentStreamTesting)
}

// TestSetModelTargetAgentVersionAndStream is a happy path test for
// [State.SetModelTargetAgentVersionAndStream].
func (s *modelStateSuite) TestSetModelTargetAgentVersionAndStream(c *tc.C) {
	preCondition, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.2.0")
	c.Assert(err, tc.ErrorIsNil)
	s.setModelTargetAgentVersionInfo(c, "4.1.0", "4.1.0", domainagentbinary.AgentStreamReleased)
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersionAndStream(
		c.Context(), preCondition, toVersion, domainagentbinary.AgentStreamDevel,
	)
	c.Assert(err, tc.ErrorIsNil)

	ver, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.String(), tc.Equals, "4.2.0")

	stream, err := st.GetModelAgentStream(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(stream, tc.Equals, domainagentbinary.AgentStreamDevel)
}

// TestSetModelTargetAgentVersionAndStreamNoStreamChange is a happy path test
// for [State.SetModelTargetAgentVersionAndStream]. This test is setting the
// agent stream to the same value it currently is. This test expects no errors
// and for the operation to succeed.
func (s *modelStateSuite) TestSetModelTargetAgentVersionAndStreamNoStreamChange(c *tc.C) {
	preCondition, err := semversion.Parse("4.1.0")
	c.Assert(err, tc.ErrorIsNil)
	toVersion, err := semversion.Parse("4.2.0")
	c.Assert(err, tc.ErrorIsNil)
	s.setModelTargetAgentVersionInfo(c, "4.1.0", "4.1.0", domainagentbinary.AgentStreamReleased)
	st := NewState(s.TxnRunnerFactory())

	err = st.SetModelTargetAgentVersionAndStream(
		c.Context(), preCondition, toVersion, domainagentbinary.AgentStreamReleased,
	)
	c.Assert(err, tc.ErrorIsNil)

	ver, err := st.GetModelTargetAgentVersion(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(ver.String(), tc.Equals, "4.2.0")

	stream, err := st.GetModelAgentStream(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(stream, tc.Equals, domainagentbinary.AgentStreamReleased)
}

func (s *modelStateSuite) TestUpdateLatestAgentVersion(c *tc.C) {
	s.setModelTargetAgentVersionInfo(c, "4.1.0", "4.1.0", domainagentbinary.AgentStreamReleased)
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateLatestAgentVersion(c.Context(), semversion.MustParse("9.10.11"))
	c.Assert(err, tc.ErrorIsNil)

	var latestAgentVersion string
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		stmt := `SELECT latest_version FROM agent_version`
		return tx.QueryRowContext(ctx, stmt).Scan(&latestAgentVersion)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(latestAgentVersion, tc.Equals, "9.10.11")
}

func (s *modelStateSuite) TestUpdateLatestAgentVersionLessThanCurrentLatest(c *tc.C) {
	s.setModelTargetAgentVersionInfo(c, "4.2.0", "4.0.0", domainagentbinary.AgentStreamReleased)
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateLatestAgentVersion(c.Context(), semversion.MustParse("4.1.0"))
	c.Assert(err, tc.ErrorIs, modelagenterrors.LatestVersionDowngradeNotSupported)
}

func (s *modelStateSuite) TestUpdateLatestAgentVersionLessThanCurrentTarget(c *tc.C) {
	s.setModelTargetAgentVersionInfo(c, "4.0.0", "4.2.0", domainagentbinary.AgentStreamReleased)
	st := NewState(s.TxnRunnerFactory())

	err := st.UpdateLatestAgentVersion(c.Context(), semversion.MustParse("4.1.0"))
	c.Assert(err, tc.ErrorIs, modelagenterrors.LatestVersionDowngradeNotSupported)
}

// TestGetAllMachinesWithBase verifies that GetAllMachinesWithBase returns the
// complete set of machines that have valid base and channel information recorded
// in the database.
func (s *modelStateSuite) TestGetAllMachinesWithBase(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())
	machineUUID1 := s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	machineUUID2 := s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"))

	machineBases, err := st.GetAllMachinesWithBase(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machineBases, tc.DeepEquals, map[string]corebase.Base{
		machineUUID1.String(): tc.Must2(c, corebase.ParseBase, "ubuntu", "24.04"),
		machineUUID2.String(): tc.Must2(c, corebase.ParseBase, "ubuntu", "25.04"),
	})
}

// TestGetAllMachinesWithBaseNoMachinesInModel verifies that calling
// GetAllMachinesWithBase on an empty machine platform state
// returns an empty result set and does not produce an error.
func (s *modelStateSuite) TestGetAllMachinesWithBaseNoMachinesInModel(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	machineBases, err := st.GetAllMachinesWithBase(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machineBases, tc.HasLen, 0)
}

// TestGetAllMachinesWithBaseNullChannels tests that machines with NULL
// channel values in the database are excluded from the result set, as they
// represent machines that do not have valid channel information set.
func (s *modelStateSuite) TestGetAllMachinesWithBaseNullChannels(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	s.addMachineWithNullChannelBase(c)
	s.addMachineWithNullChannelBase(c)
	machineBaseWithChannelUUID1 := s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))
	machineBaseWithChannelUUID2 := s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "25.04"))

	machineBases, err := st.GetAllMachinesWithBase(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(machineBases, tc.HasLen, 2)

	c.Check(machineBases, tc.DeepEquals, map[string]corebase.Base{
		machineBaseWithChannelUUID1.String(): tc.Must2(c, corebase.ParseBase, "ubuntu", "24.04"),
		machineBaseWithChannelUUID2.String(): tc.Must2(c, corebase.ParseBase, "ubuntu", "25.04"),
	})
}

// TestGetAllMachinesWithBaseEmptyChannels verifies that machines whose channel
// field is present but empty ("") trigger a coreerrors.NotValid error. An empty
// string is considered invalid channel metadata, and the state method must reject such
// entries rather than silently ignoring or returning them.
func (s *modelStateSuite) TestGetAllMachinesWithBaseEmptyChannels(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	s.addMachineWithBase(
		c,
		corebase.MakeDefaultBase(corebase.UbuntuOS, ""),
	)

	machineBases, err := st.GetAllMachinesWithBase(c.Context())
	c.Assert(err, tc.ErrorIs, coreerrors.NotValid)
	c.Check(machineBases, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllMachineTargetAgentVersionByArchesNoRecordedArches(c *tc.C) {
	expectedVersion, err := semversion.Parse("4.21.54")
	c.Assert(err, tc.ErrorIsNil)

	st := NewState(s.TxnRunnerFactory())

	found, err := st.GetAllMachineTargetAgentVersionByArches(c.Context(), expectedVersion.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(found, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetAllMachineTargetAgentVersionByArches(c *tc.C) {
	expectedVersion, err := semversion.Parse("4.21.54")
	c.Assert(err, tc.ErrorIsNil)

	versionAMD64 := coreagentbinary.Version{
		Number: expectedVersion,
		Arch:   corearch.AMD64,
	}
	versionARM64 := coreagentbinary.Version{
		Number: expectedVersion,
		Arch:   corearch.ARM64,
	}

	s.registerAgentBinary(c, versionAMD64)
	s.registerAgentBinary(c, versionARM64)

	st := NewState(s.TxnRunnerFactory())

	found, err := st.GetAllMachineTargetAgentVersionByArches(c.Context(), expectedVersion.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.HasLen, 2)
	c.Check(found, tc.SameContents, []string{"amd64", "arm64"})
}

func (s *modelStateSuite) TestGetAllMachineTargetAgentVersionByArchesMultipleVersions(c *tc.C) {
	expectedVersion, err := semversion.Parse("4.21.54")
	c.Assert(err, tc.ErrorIsNil)

	versionAMD64 := coreagentbinary.Version{
		Number: expectedVersion,
		Arch:   corearch.AMD64,
	}
	versionAMD64Alt1 := coreagentbinary.Version{
		Number: semversion.MustParse("4.21.52"),
		Arch:   corearch.AMD64,
	}
	versionPPC64ELAlt2 := coreagentbinary.Version{
		Number: semversion.MustParse("4.0.54"),
		Arch:   corearch.PPC64EL,
	}
	versionARM64 := coreagentbinary.Version{
		Number: expectedVersion,
		Arch:   corearch.ARM64,
	}

	s.registerAgentBinary(c, versionAMD64)
	s.registerAgentBinary(c, versionAMD64Alt1)
	s.registerAgentBinary(c, versionPPC64ELAlt2)
	s.registerAgentBinary(c, versionARM64)

	st := NewState(s.TxnRunnerFactory())

	found, err := st.GetAllMachineTargetAgentVersionByArches(c.Context(), expectedVersion.String())
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(found, tc.HasLen, 2)
	c.Check(found, tc.SameContents, []string{"amd64", "arm64"})
}

func (s *modelStateSuite) TestGetAllMachinesArchitectures(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))

	arches, err := st.GetAllMachinesArchitectures(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(arches, tc.DeepEquals, []string{"amd64"})
}

func (s *modelStateSuite) TestGetAllMachinesArchitecturesMultiple(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	s.addMachineWithBase(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"))

	arches, err := st.GetAllMachinesArchitectures(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(arches, tc.DeepEquals, []string{"amd64"})
}

func (s *modelStateSuite) TestGetAllMachinesArchitecturesNoMachines(c *tc.C) {
	st := NewState(s.TxnRunnerFactory())

	s.addMachineWithBaseAndArch(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"), architecture.AMD64)
	s.addMachineWithBaseAndArch(c, corebase.MakeDefaultBase(corebase.UbuntuOS, "24.04"), architecture.ARM64)

	arches, err := st.GetAllMachinesArchitectures(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(arches, tc.SameContents, []string{"amd64", "arm64"})
}

// addMachine is a testing utility function that adds a machine with a fixed
// name to the model. The machine's UUID is generated and returned.
func (s *modelStateSuite) addMachine(c *tc.C) (machine.UUID, machine.Name) {
	machineSt := machinestate.NewState(
		s.TxnRunnerFactory(),
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)
	_, machineNames, err := machineSt.AddMachine(c.Context(), domainmachine.AddMachineArgs{
		Platform: deployment.Platform{
			Channel: "24.04",
			OSType:  deployment.Ubuntu,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	machineUUID, err := machineSt.GetMachineUUID(c.Context(), machineNames[0])
	c.Assert(err, tc.ErrorIsNil)

	return machineUUID, machineNames[0]
}

// addMachineWithBase adds a new machine to the model using the provided base.
// The new machine's UUID is returned to the caller.
func (s *modelStateSuite) addMachineWithBase(
	c *tc.C, base corebase.Base,
) machine.UUID {
	return s.addMachineWithBaseAndArch(c, base, architecture.AMD64)
}

// addMachineWithBase adds a new machine to the model using the provided base.
// The new machine's UUID is returned to the caller.
func (s *modelStateSuite) addMachineWithBaseAndArch(
	c *tc.C, base corebase.Base, arch architecture.Architecture,
) machine.UUID {
	netNodeUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	machineUUID := tc.Must(c, machine.NewUUID)

	netNodeInsert := `
INSERT INTO net_node(uuid) VALUES (?)
`
	machineInsert := `
INSERT INTO machine (uuid, name, net_node_uuid, life_id)
VALUES (?, ?, ?, ?)
`

	machinePlatform := `
INSERT INTO machine_platform (machine_uuid, os_id, channel, architecture_id)
VALUES (?, ?, ?, ?)`

	err = s.ModelTxnRunner().StdTxn(
		c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, netNodeInsert, netNodeUUID.String())
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(
				ctx,
				machineInsert,
				machineUUID.String(),
				machineUUID.String(),
				netNodeUUID.String(),
				life.Alive,
			)
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(
				ctx,
				machinePlatform,
				machineUUID.String(),
				0, // This is always 0 as we only support Ubuntu for now.
				base.Channel.String(),
				arch,
			)
			return err
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID
}

// addMachineWithNullChannelBase adds a new machine to the model using the provided base
// with a field to toggle channel to be null when inserting into the database.
// The new machine's UUID is returned to the caller.
func (s *modelStateSuite) addMachineWithNullChannelBase(c *tc.C) machine.UUID {
	netNodeUUID, err := uuid.NewUUID()
	c.Assert(err, tc.ErrorIsNil)
	machineUUID := tc.Must(c, machine.NewUUID)

	netNodeInsert := `
INSERT INTO net_node(uuid) VALUES (?)
`
	machineInsert := `
INSERT INTO machine (uuid, name, net_node_uuid, life_id)
VALUES (?, ?, ?, ?)
`

	machinePlatform := `
INSERT INTO machine_platform (machine_uuid, os_id, channel, architecture_id)
VALUES (?, ?, ?, 0)`

	channel := sql.NullString{String: "", Valid: false}

	err = s.ModelTxnRunner().StdTxn(
		c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, netNodeInsert, netNodeUUID.String())
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(
				ctx,
				machineInsert,
				machineUUID.String(),
				machineUUID.String(),
				netNodeUUID.String(),
				life.Alive,
			)
			if err != nil {
				return err
			}

			_, err = tx.ExecContext(
				ctx,
				machinePlatform,
				machineUUID.String(),
				0, // This is always 0 as we only support Ubuntu for now.
				channel,
			)
			return err
		},
	)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID
}

// registerAgentBinary is a testing utility function that registers the fact
// that an agent binary exists in the models store for the provided version. The
// metadata for the newly created binary is returned to the caller upon creation.
func (s *modelStateSuite) registerAgentBinary(
	c *tc.C,
	version coreagentbinary.Version,
) coreagentbinary.Metadata {
	runner := s.TxnRunner()

	type objectStoreMeta struct {
		UUID   string `db:"uuid"`
		SHA256 string `db:"sha_256"`
		SHA384 string `db:"sha_384"`
		Size   int    `db:"size"`
	}

	storeUUID := uuid.MustNewUUID().String()
	stmt, err := sqlair.Prepare(`
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size)
VALUES ($objectStoreMeta.uuid, $objectStoreMeta.sha_256, $objectStoreMeta.sha_384, $objectStoreMeta.size)
`, objectStoreMeta{})
	c.Assert(err, tc.ErrorIsNil)

	hasher256 := sha256.New()
	hasher384 := sha512.New384()
	_, err = io.Copy(io.MultiWriter(hasher256, hasher384), strings.NewReader(storeUUID))
	c.Assert(err, tc.ErrorIsNil)
	sha256Hash := hex.EncodeToString(hasher256.Sum(nil))
	sha384Hash := hex.EncodeToString(hasher384.Sum(nil))

	metaRecord := objectStoreMeta{
		UUID:   storeUUID,
		SHA256: sha256Hash,
		SHA384: sha384Hash,
		Size:   1234,
	}
	err = runner.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, stmt, metaRecord).Run()
	})
	c.Assert(err, tc.ErrorIsNil)

	type dbMetadataPath struct {
		// UUID is the uuid for the metadata.
		UUID string `db:"metadata_uuid"`
		// Path is the path to the object.
		Path string `db:"path"`
	}
	path := "/path/" + storeUUID
	pathRecord := dbMetadataPath{
		UUID: storeUUID,
		Path: path,
	}
	pathStmt, err := sqlair.Prepare(`
INSERT INTO object_store_metadata_path (path, metadata_uuid)
VALUES ($dbMetadataPath.*)`, pathRecord)
	c.Assert(err, tc.ErrorIsNil)
	err = runner.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, pathStmt, pathRecord).Run()
	})
	c.Assert(err, tc.ErrorIsNil)

	err = agentbinarystate.NewModelState(s.TxnRunnerFactory()).RegisterAgentBinary(
		c.Context(),
		domainagentbinary.RegisterAgentBinaryArg{
			Arch:            version.Arch,
			ObjectStoreUUID: objectstore.UUID(storeUUID),
			Version:         version.Number.String(),
		},
	)
	c.Assert(err, tc.ErrorIsNil)

	return coreagentbinary.Metadata{
		SHA256:  sha256Hash,
		SHA384:  sha384Hash,
		Size:    1234,
		Version: version,
	}
}

// setModelTargetAgentVersion is a testing utility for establishing an initial
// target agent version for the model.
func (s *modelStateSuite) setModelTargetAgentVersion(c *tc.C, vers string) {
	s.setModelTargetAgentVersionInfo(c, vers, vers, domainagentbinary.AgentStreamReleased)
}

func (s *modelStateSuite) insertModel(c *tc.C, modelType model.ModelType) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES (?, 'controller-uuid', 'model-name', 'admin', ?, 'cloud', 'cloud-type')`,
			s.ModelUUID(), modelType.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

// setModelTargetAgentVersion is a testing utility for establishing an initial
// target agent version and stream for the model.
func (s *modelStateSuite) setModelTargetAgentVersionInfo(
	c *tc.C, latestVersion, targetVersion string, stream domainagentbinary.Stream,
) {
	db, err := domain.NewStateBase(s.TxnRunnerFactory()).DB(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	q := "INSERT INTO agent_version (*) VALUES ($M.stream_id, $M.target_version, $M.latest_version)"

	args := sqlair.M{
		"latest_version": latestVersion,
		"target_version": targetVersion,
		"stream_id":      int(stream),
	}
	stmt, err := sqlair.Prepare(q, args)
	c.Assert(err, tc.ErrorIsNil)

	err = db.Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		return tx.Query(ctx, stmt, args).Run()
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) setMachineAgentVersion(c *tc.C, machineUUID, running string) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO machine_agent_version (machine_uuid, version, architecture_id) values (?, ?, ?)",
			machineUUID, running, 0)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) setUnitAgentVersion(
	c *tc.C, unitUUID coreunit.UUID, running string,
) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO unit_agent_version (unit_uuid, version, architecture_id) values (?, ?, ?)",
			unitUUID.String(), running, 0)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *modelStateSuite) createTestingUnit(
	c *tc.C,
) coreunit.UUID {
	s.createTestingApplicationWithName(c, "foo")
	return s.createTestingUnitForApplication(c, "foo")
}

func (s *modelStateSuite) createTestingUnitForApplication(
	c *tc.C,
	appName string,
) coreunit.UUID {
	appState := applicationstate.NewState(s.TxnRunnerFactory(), model.UUID(s.ModelUUID()), clock.WallClock, loggertesting.WrapCheckLog(c))
	appID, err := appState.GetApplicationUUIDByName(c.Context(), appName)
	c.Assert(err, tc.ErrorIsNil)

	unitUUID := tc.Must(c, coreunit.NewUUID)
	netNodeUUID := tc.Must(c, domainnetwork.NewNetNodeUUID)
	snapshot, err := appState.GetApplicationCharmSnapshot(c.Context(), appID.String())
	c.Assert(err, tc.ErrorIsNil)
	_, _, err = appState.AddIAASUnits(c.Context(), appID, snapshot.CharmUUID, application.AddIAASUnitArg{
		MachineNetNodeUUID: netNodeUUID,
		MachineUUID:        tc.Must(c, machine.NewUUID),
		AddUnitArg: application.AddUnitArg{
			UnitUUID:    unitUUID,
			NetNodeUUID: netNodeUUID,
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	return unitUUID
}

func (s *modelStateSuite) createTestingApplicationWithName(
	c *tc.C,
	appName string,
) coreapplication.UUID {
	appState := applicationstate.NewState(s.TxnRunnerFactory(), model.UUID(s.ModelUUID()), clock.WallClock, loggertesting.WrapCheckLog(c))

	platform := deployment.Platform{
		Channel:      "22.04/stable",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track:  "track",
		Risk:   "stable",
		Branch: "branch",
	}
	ctx := c.Context()

	appID, _, err := appState.CreateIAASApplication(ctx, appName, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: appName,
					Provides: map[string]charm.Relation{
						"endpoint": {
							Name:  "endpoint",
							Role:  charm.RoleProvider,
							Scope: charm.ScopeGlobal,
						},
						"misc": {
							Name:  "misc",
							Role:  charm.RoleProvider,
							Scope: charm.ScopeGlobal,
						},
					},
				},
				Manifest: charm.Manifest{
					Bases: []charm.Base{
						{
							Name: "ubuntu",
							Channel: charm.Channel{
								Risk: charm.RiskStable,
							},
							Architectures: []string{"amd64"},
						},
					},
				},
				ReferenceName: appName,
				Source:        charm.CharmHubSource,
				Revision:      42,
				Hash:          "hash",
			},
			CharmDownloadInfo: &charm.DownloadInfo{
				Provenance:         charm.ProvenanceDownload,
				CharmhubIdentifier: "ident",
				DownloadURL:        "https://example.com",
				DownloadSize:       42,
			},
		},
	}, nil)
	c.Assert(err, tc.ErrorIsNil)
	return appID
}

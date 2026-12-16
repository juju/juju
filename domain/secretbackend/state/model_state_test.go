// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/core/network"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain/life"
	schematesting "github.com/juju/juju/domain/schema/testing"
	"github.com/juju/juju/domain/secretbackend/internal"
	"github.com/juju/juju/internal/uuid"
)

type modelStateSuite struct {
	schematesting.ModelSuite

	state *ModelState
}

func TestModelStateSuite(t *testing.T) {
	tc.Run(t, &modelStateSuite{})
}

func (s *modelStateSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)
	s.state = NewModelState(s.TxnRunnerFactory())
}

func (s *modelStateSuite) TestGetGrantedSecretsForBackend(c *tc.C) {
	appUUID, unitUUID := s.addApplicationWithUnit(c, "mysql")
	modelUUID := uuid.MustNewUUID().String()

	unitView := s.addSecret(c, "backend-1", "rev-unit")
	s.grant(c, unitView, internal.SecretRoleView,
		internal.SecretSubjectUnit, unitUUID)
	appManage := s.addSecret(c, "backend-1", "rev-app")
	s.grant(c, appManage, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)
	modelManage := s.addSecret(c, "backend-1", "rev-model")
	s.grant(c, modelManage, internal.SecretRoleManage,
		internal.SecretSubjectModel, modelUUID)

	// Granted, but held on another backend.
	otherBackend := s.addSecret(c, "backend-2", "rev-other")
	s.grant(c, otherBackend, internal.SecretRoleView,
		internal.SecretSubjectUnit, unitUUID)
	// Granted, but held in the internal backend.
	internalSecret := s.addSecret(c, "", "")
	s.grant(c, internalSecret, internal.SecretRoleView,
		internal.SecretSubjectUnit, unitUUID)

	got, err := s.state.GetGrantedSecretsForBackend(c.Context(), "backend-1",
		[]internal.SecretAccessor{
			{SubjectType: internal.SecretSubjectUnit, SubjectID: "mysql/0"},
			{SubjectType: internal.SecretSubjectApplication, SubjectID: "mysql"},
			{SubjectType: internal.SecretSubjectModel, SubjectID: modelUUID},
		},
		[]internal.SecretRole{internal.SecretRoleView, internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.SameContents, []coresecrets.SecretRevisionRef{
		{URI: unitView, RevisionID: "rev-unit"},
		{URI: appManage, RevisionID: "rev-app"},
		{URI: modelManage, RevisionID: "rev-model"},
	})
}

func (s *modelStateSuite) TestGetGrantedSecretsForBackendRole(c *tc.C) {
	appUUID, _ := s.addApplicationWithUnit(c, "mysql")
	uri := s.addSecret(c, "backend-1", "rev-app")
	s.grant(c, uri, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)
	accessors := []internal.SecretAccessor{{
		SubjectType: internal.SecretSubjectApplication, SubjectID: "mysql",
	}}

	got, err := s.state.GetGrantedSecretsForBackend(c.Context(), "backend-1",
		accessors, []internal.SecretRole{internal.SecretRoleView},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.HasLen, 0)

	got, err = s.state.GetGrantedSecretsForBackend(c.Context(), "backend-1",
		accessors, []internal.SecretRole{internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []coresecrets.SecretRevisionRef{
		{URI: uri, RevisionID: "rev-app"},
	})
}

func (s *modelStateSuite) TestGetGrantedSecretsForBackendOtherAccessor(c *tc.C) {
	appUUID, unitUUID := s.addApplicationWithUnit(c, "mysql")
	unitSecret := s.addSecret(c, "backend-1", "rev-unit")
	s.grant(c, unitSecret, internal.SecretRoleManage,
		internal.SecretSubjectUnit, unitUUID)
	appSecret := s.addSecret(c, "backend-1", "rev-app")
	s.grant(c, appSecret, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)

	got, err := s.state.GetGrantedSecretsForBackend(c.Context(), "backend-1",
		[]internal.SecretAccessor{
			{SubjectType: internal.SecretSubjectUnit, SubjectID: "mysql/1"},
			{SubjectType: internal.SecretSubjectUnit, SubjectID: "mysql"},
			{SubjectType: internal.SecretSubjectModel, SubjectID: appUUID},
		},
		[]internal.SecretRole{internal.SecretRoleView, internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetGrantedSecretsForBackendNoAccessors(c *tc.C) {
	appUUID, _ := s.addApplicationWithUnit(c, "mysql")
	uri := s.addSecret(c, "backend-1", "rev-app")
	s.grant(c, uri, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)

	got, err := s.state.GetGrantedSecretsForBackend(c.Context(), "backend-1",
		nil, []internal.SecretRole{internal.SecretRoleView, internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.HasLen, 0)
}

func (s *modelStateSuite) TestGetGrantedSecretsForDrain(c *tc.C) {
	appUUID, unitUUID := s.addApplicationWithUnit(c, "mysql")

	target := s.addSecret(c, "backend-1", "rev-target")
	s.grant(c, target, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)
	other := s.addSecret(c, "backend-2", "rev-other")
	s.grant(c, other, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)
	internalSecret := s.addSecret(c, "", "")
	s.grant(c, internalSecret, internal.SecretRoleManage,
		internal.SecretSubjectApplication, appUUID)

	unitOwned := s.addSecret(c, "backend-1", "rev-unit")
	s.grant(c, unitOwned, internal.SecretRoleManage,
		internal.SecretSubjectUnit, unitUUID)
	viewOnly := s.addSecret(c, "backend-1", "rev-view")
	s.grant(c, viewOnly, internal.SecretRoleView,
		internal.SecretSubjectApplication, appUUID)

	got, err := s.state.GetGrantedSecretsForDrain(c.Context(),
		[]internal.SecretAccessor{{
			SubjectType: internal.SecretSubjectApplication, SubjectID: "mysql",
		}},
		[]internal.SecretRole{internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.SameContents, []coresecrets.SecretRevisionRef{
		{URI: target, RevisionID: "rev-target"},
		{URI: other, RevisionID: "rev-other"},
		{URI: internalSecret, RevisionID: ""},
	})
}

func (s *modelStateSuite) TestGetGrantedSecretsForDrainUnitAndModel(c *tc.C) {
	_, unitUUID := s.addApplicationWithUnit(c, "mysql")
	modelUUID := uuid.MustNewUUID().String()

	unitInternal := s.addSecret(c, "", "")
	s.grant(c, unitInternal, internal.SecretRoleManage,
		internal.SecretSubjectUnit, unitUUID)
	modelExternal := s.addSecret(c, "backend-1", "rev-model")
	s.grant(c, modelExternal, internal.SecretRoleView,
		internal.SecretSubjectModel, modelUUID)

	got, err := s.state.GetGrantedSecretsForDrain(c.Context(),
		[]internal.SecretAccessor{
			{SubjectType: internal.SecretSubjectUnit, SubjectID: "mysql/0"},
			{SubjectType: internal.SecretSubjectModel, SubjectID: modelUUID},
		},
		[]internal.SecretRole{internal.SecretRoleView, internal.SecretRoleManage},
	)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.SameContents, []coresecrets.SecretRevisionRef{
		{URI: unitInternal, RevisionID: ""},
		{URI: modelExternal, RevisionID: "rev-model"},
	})
}

func (s *modelStateSuite) addApplicationWithUnit(
	c *tc.C, appName string,
) (string, string) {
	appUUID := uuid.MustNewUUID().String()
	charmUUID := uuid.MustNewUUID().String()
	netNodeUUID := uuid.MustNewUUID().String()
	unitUUID := uuid.MustNewUUID().String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		stmts := []struct {
			query string
			args  []any
		}{{
			query: `INSERT INTO charm (uuid, reference_name, architecture_id) VALUES (?, ?, 0)`,
			args:  []any{charmUUID, appName},
		}, {
			query: `INSERT INTO charm_metadata (charm_uuid, name) VALUES (?, ?)`,
			args:  []any{charmUUID, appName},
		}, {
			query: `
INSERT INTO application (uuid, charm_uuid, name, life_id, space_uuid)
VALUES (?, ?, ?, ?, ?)`,
			args: []any{appUUID, charmUUID, appName, life.Alive, network.AlphaSpaceId},
		}, {
			query: `INSERT INTO net_node (uuid) VALUES (?)`,
			args:  []any{netNodeUUID},
		}, {
			query: `
INSERT INTO unit (uuid, life_id, name, net_node_uuid, application_uuid, charm_uuid)
VALUES (?, ?, ?, ?, ?, ?)`,
			args: []any{
				unitUUID, life.Alive, appName + "/0", netNodeUUID, appUUID, charmUUID,
			},
		}}
		for _, stmt := range stmts {
			if _, err := tx.ExecContext(ctx, stmt.query, stmt.args...); err != nil {
				return err
			}
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return appUUID, unitUUID
}

func (s *modelStateSuite) addSecret(
	c *tc.C, backendID, revisionID string,
) *coresecrets.URI {
	uri := coresecrets.NewURI()
	revisionUUID := uuid.MustNewUUID().String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO secret (id) VALUES (?)`, uri.ID,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO secret_metadata (secret_id, version, rotate_policy_id, create_time, update_time)
VALUES (?, 1, 0, DATETIME('now'), DATETIME('now'))`, uri.ID,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO secret_revision (uuid, secret_id, revision, create_time)
VALUES (?, ?, 1, DATETIME('now'))`, revisionUUID, uri.ID,
		); err != nil {
			return err
		}
		if backendID == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO secret_value_ref (revision_uuid, backend_uuid, revision_id)
VALUES (?, ?, ?)`, revisionUUID, backendID, revisionID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return uri
}

func (s *modelStateSuite) grant(
	c *tc.C, uri *coresecrets.URI, role internal.SecretRole,
	subjectType internal.SecretSubjectType, subjectUUID string,
) {
	const modelScopeType = 2
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO secret_permission
    (secret_id, role_id, subject_uuid, subject_type_id, scope_uuid, scope_type_id)
VALUES (?, ?, ?, ?, ?, ?)`,
			uri.ID, role, subjectUUID, subjectType,
			uuid.MustNewUUID().String(), modelScopeType,
		)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

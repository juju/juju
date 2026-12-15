// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"

	coredatabase "github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	coresecrets "github.com/juju/juju/core/secrets"
	"github.com/juju/juju/domain"
	"github.com/juju/juju/domain/secretbackend/internal"
	"github.com/juju/juju/internal/errors"
)

// ModelState provides access to the model database for the secret access
// information needed to construct restricted secret backend clients.
type ModelState struct {
	*domain.StateBase
}

// NewModelState returns a new model secret backend state based on the input
// model database factory method.
func NewModelState(factory coredatabase.TxnRunnerFactory) *ModelState {
	return &ModelState{
		StateBase: domain.NewStateBase(factory),
	}
}

// GetGrantedSecretsForBackend returns revisions held in the specified
// backend that are granted to any of the accessors at any of the roles.
func (s *ModelState) GetGrantedSecretsForBackend(
	ctx context.Context, backendID string,
	accessors []internal.SecretAccessor, roleIDs []internal.SecretRole,
) ([]coresecrets.SecretRevisionRef, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT sm.secret_id AS &grantedSecret.secret_id,
       svr.revision_id AS &grantedSecretRevision.revision_id
FROM secret_metadata AS sm
JOIN secret_revision AS rev ON rev.secret_id = sm.secret_id
JOIN secret_value_ref AS svr ON svr.revision_uuid = rev.uuid
JOIN secret_permission AS sp ON sp.secret_id = sm.secret_id
LEFT JOIN unit AS suu
    ON sp.subject_uuid = suu.uuid
    AND sp.subject_type_id = $secretAccessorType.unit_type_id
LEFT JOIN application AS sua
    ON sp.subject_uuid = sua.uuid
    AND sp.subject_type_id = $secretAccessorType.app_type_id
WHERE sp.role_id IN ($secretRoles[:])
AND svr.backend_uuid = $secretBackendUUID.uuid
AND (
    sp.subject_type_id = $secretAccessorType.unit_type_id
        AND suu.name IN ($unitNames[:])
    OR sp.subject_type_id = $secretAccessorType.app_type_id
        AND sua.name IN ($applicationNames[:])
    OR sp.subject_type_id = $secretAccessorType.model_type_id
        AND sp.subject_uuid IN ($modelUUIDs[:])
)`

	applications, units, models := splitSecretAccessors(accessors)
	queryArgs := []any{
		applications,
		units,
		models,
		secretAccessorTypes,
		toSecretRoles(roleIDs),
		secretBackendUUID{UUID: backendID},
	}
	stmt, err := s.Prepare(query, append(
		queryArgs, grantedSecret{}, grantedSecretRevision{},
	)...)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return runGrantedSecretsQuery(ctx, db, stmt, queryArgs)
}

// GetGrantedSecretsForDrain returns revisions that are granted to any of the
// accessors at any of the roles, whichever backend holds them. Revisions
// held in the internal backend have an empty revision ID.
func (s *ModelState) GetGrantedSecretsForDrain(
	ctx context.Context,
	accessors []internal.SecretAccessor, roleIDs []internal.SecretRole,
) ([]coresecrets.SecretRevisionRef, error) {
	db, err := s.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT sm.secret_id AS &grantedSecret.secret_id,
       svr.revision_id AS &grantedSecretRevision.revision_id
FROM secret_metadata AS sm
JOIN secret_revision AS rev ON rev.secret_id = sm.secret_id
LEFT JOIN secret_value_ref AS svr ON svr.revision_uuid = rev.uuid
JOIN secret_permission AS sp ON sp.secret_id = sm.secret_id
LEFT JOIN unit AS suu
    ON sp.subject_uuid = suu.uuid
    AND sp.subject_type_id = $secretAccessorType.unit_type_id
LEFT JOIN application AS sua
    ON sp.subject_uuid = sua.uuid
    AND sp.subject_type_id = $secretAccessorType.app_type_id
WHERE sp.role_id IN ($secretRoles[:])
AND (
    sp.subject_type_id = $secretAccessorType.unit_type_id
        AND suu.name IN ($unitNames[:])
    OR sp.subject_type_id = $secretAccessorType.app_type_id
        AND sua.name IN ($applicationNames[:])
    OR sp.subject_type_id = $secretAccessorType.model_type_id
        AND sp.subject_uuid IN ($modelUUIDs[:])
)`

	applications, units, models := splitSecretAccessors(accessors)
	queryArgs := []any{
		applications,
		units,
		models,
		secretAccessorTypes,
		toSecretRoles(roleIDs),
	}
	stmt, err := s.Prepare(query, append(
		queryArgs, grantedSecret{}, grantedSecretRevision{},
	)...)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return runGrantedSecretsQuery(ctx, db, stmt, queryArgs)
}

// runGrantedSecretsQuery runs a prepared granted secrets query and returns
// the matching secret revision references.
func runGrantedSecretsQuery(
	ctx context.Context, db domain.TxnRunner, stmt *sqlair.Statement,
	queryArgs []any,
) ([]coresecrets.SecretRevisionRef, error) {
	var result []coresecrets.SecretRevisionRef
	err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var secrets grantedSecrets
		var revisions grantedSecretRevisions
		err := tx.Query(ctx, stmt, queryArgs...).GetAll(&secrets, &revisions)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying accessible secrets: %w", err)
		}
		result, err = toSecretRevisionRefs(secrets, revisions)
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return result, nil
}

type (
	applicationNames []string
	unitNames        []string
	modelUUIDs       []string
	secretRoles      []int
)

type secretAccessorType struct {
	Application internal.SecretSubjectType `db:"app_type_id"`
	Unit        internal.SecretSubjectType `db:"unit_type_id"`
	Model       internal.SecretSubjectType `db:"model_type_id"`
}

var secretAccessorTypes = secretAccessorType{
	Application: internal.SecretSubjectApplication,
	Unit:        internal.SecretSubjectUnit,
	Model:       internal.SecretSubjectModel,
}

type secretBackendUUID struct {
	UUID string `db:"uuid"`
}

type grantedSecret struct {
	ID string `db:"secret_id"`
}

type grantedSecretRevision struct {
	ID string `db:"revision_id"`
}

type grantedSecrets []grantedSecret
type grantedSecretRevisions []grantedSecretRevision

func splitSecretAccessors(
	accessors []internal.SecretAccessor,
) (applicationNames, unitNames, modelUUIDs) {
	var applications applicationNames
	var units unitNames
	var models modelUUIDs
	for _, accessor := range accessors {
		switch accessor.SubjectType {
		case internal.SecretSubjectApplication:
			applications = append(applications, accessor.SubjectID)
		case internal.SecretSubjectUnit:
			units = append(units, accessor.SubjectID)
		case internal.SecretSubjectModel:
			models = append(models, accessor.SubjectID)
		}
	}
	return applications, units, models
}

func toSecretRoles(roleIDs []internal.SecretRole) secretRoles {
	roles := make(secretRoles, len(roleIDs))
	for i, role := range roleIDs {
		roles[i] = int(role)
	}
	return roles
}

func toSecretRevisionRefs(
	secrets grantedSecrets, revisions grantedSecretRevisions,
) ([]coresecrets.SecretRevisionRef, error) {
	if len(secrets) != len(revisions) {
		return nil, errors.New("row length mismatch composing secret results")
	}
	result := make([]coresecrets.SecretRevisionRef, len(secrets))
	for i, item := range secrets {
		uri, err := coresecrets.ParseURI(item.ID)
		if err != nil {
			return nil, errors.Errorf("secret URI %q %w", item.ID, coreerrors.NotValid)
		}
		result[i] = coresecrets.SecretRevisionRef{
			URI:        uri,
			RevisionID: revisions[i].ID,
		}
	}
	return result, nil
}

// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/clock"

	coreapplication "github.com/juju/juju/core/application"
	coredatabase "github.com/juju/juju/core/database"
	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/logger"
	coremodel "github.com/juju/juju/core/model"
	corerelation "github.com/juju/juju/core/relation"
	coresecrets "github.com/juju/juju/core/secrets"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/domain"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/deployment/charm"
	modelerrors "github.com/juju/juju/domain/model/errors"
	relationerrors "github.com/juju/juju/domain/relation/errors"
	domainsecret "github.com/juju/juju/domain/secret"
	secreterrors "github.com/juju/juju/domain/secret/errors"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/uuid"
)

// State represents database interactions dealing with storage pools.
type State struct {
	*domain.StateBase
	clock  clock.Clock
	logger logger.Logger
}

// NewState returns a new secretMetadata state
// based on the input database factory method.
func NewState(factory coredatabase.TxnRunnerFactory, logger logger.Logger, clock clock.Clock) *State {
	return &State{
		StateBase: domain.NewStateBase(factory),
		clock:     clock,
		logger:    logger,
	}
}

// GetModelUUID returns the uuid of the model,
// or an error satisfying [modelerrors.NotFound]
func (st State) GetModelUUID(ctx context.Context) (coremodel.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	var modelUUID coremodel.UUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		modelUUID, err = st.getModelUUID(ctx, tx)
		return err
	})
	return modelUUID, errors.Capture(err)
}

func (st State) getModelUUID(ctx context.Context, tx *sqlair.TX) (coremodel.UUID, error) {
	result := modelUUID{}

	getModelUUIDStmt, err := st.Prepare("SELECT &modelUUID.uuid FROM model", result)
	if err != nil {
		return "", errors.Capture(err)
	}

	err = tx.Query(ctx, getModelUUIDStmt).Get(&result)
	if errors.Is(err, sqlair.ErrNoRows) {
		return "", modelerrors.NotFound
	}
	if err != nil {
		return "", errors.Errorf("looking up model UUID: %w", err)
	}
	return result.UUID, nil
}

// GetApplicationUUID returns the UUID of the application with the given name, returning an error satisfying
// [applicationerrors.ApplicationNotFound] if the application does not exist.
func (st State) GetApplicationUUID(ctx context.Context, appName string) (coreapplication.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	var appUUID coreapplication.UUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		appUUID, err = st.getApplicationUUID(ctx, tx, appName)
		return errors.Capture(err)
	})
	return appUUID, errors.Capture(err)
}

func (st State) getApplicationUUID(ctx context.Context, tx *sqlair.TX, appName string) (coreapplication.UUID, error) {
	app := application{Name: appName}

	selectApplicationUUIDStmt, err := st.Prepare(`
SELECT &application.uuid
FROM application
WHERE name=$application.name`, app)
	if err != nil {
		return "", errors.Capture(err)
	}

	if err = tx.Query(ctx, selectApplicationUUIDStmt, app).Get(&app); errors.Is(err, sqlair.ErrNoRows) {
		return "", errors.Errorf("application %q not found", appName).Add(applicationerrors.ApplicationNotFound)
	} else if err != nil {
		return "", errors.Errorf("looking up application UUID for %q: %w", appName, err)
	}
	return app.UUID, nil
}

// GetUnitUUID returns the UUID of the unit with the given name, returning an error satisfying
// [applicationerrors.UnitNotFound] if the unit does not exist.
func (st State) GetUnitUUID(ctx context.Context, name coreunit.Name) (coreunit.UUID, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	var unitUUID coreunit.UUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		unitUUID, err = st.getUnitUUID(ctx, tx, name)
		return errors.Capture(err)
	})
	return unitUUID, errors.Capture(err)
}

func (st State) getUnitUUID(ctx context.Context, tx *sqlair.TX, unitName coreunit.Name) (coreunit.UUID, error) {
	u := unit{Name: unitName}

	selectUnitUUIDStmt, err := st.Prepare(`
SELECT &unit.uuid
FROM unit
WHERE name=$unit.name`, u)
	if err != nil {
		return "", errors.Capture(err)
	}
	err = tx.Query(ctx, selectUnitUUIDStmt, u).Get(&u)
	if errors.Is(err, sqlair.ErrNoRows) {
		return "", errors.Errorf("unit %q not found", unitName).Add(applicationerrors.UnitNotFound)
	}
	if err != nil {
		return "", errors.Errorf("looking up unit UUID for %q: %w", unitName, err)
	}
	return u.UUID, errors.Capture(err)
}

// ReserveSecretURIs records that the given secret IDs have been minted for
// the specified unit but not yet persisted as charm secrets.
func (st State) ReserveSecretURIs(ctx context.Context, unitUUID coreunit.UUID, secretIDs []string) error {
	if len(secretIDs) == 0 {
		return nil
	}
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	now := st.clock.Now().UTC()
	reservations := make([]secretReservation, len(secretIDs))
	for i, id := range secretIDs {
		reservations[i] = secretReservation{
			SecretID:  id,
			UnitUUID:  unitUUID.String(),
			CreatedAt: now,
		}
	}

	insertStmt, err := st.Prepare(`
INSERT INTO secret_reservation (*)
VALUES ($secretReservation.*)`, secretReservation{})
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		return errors.Capture(tx.Query(ctx, insertStmt, reservations).Run())
	})
	return errors.Capture(err)
}

// GetUnitReservedSecretIDs returns the IDs of all secrets reserved by the
// given unit that have not yet been persisted.
func (st State) GetUnitReservedSecretIDs(ctx context.Context, unitUUID coreunit.UUID) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	u := entityRef{UUID: unitUUID.String()}
	selectStmt, err := st.Prepare(`
SELECT secret_id AS &secretID.id
FROM   secret_reservation
WHERE  unit_uuid = $entityRef.uuid`, secretID{}, u)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var ids []secretID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, selectStmt, u).GetAll(&ids)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Errorf("getting reserved secret IDs for unit %q: %w", unitUUID, err)
	}
	result := make([]string, len(ids))
	for i, s := range ids {
		result[i] = s.ID
	}
	return result, nil
}

// ImportSecretWithRevisions creates a secret with its metadata and revisions
// in a single transaction.
func (st State) ImportSecretWithRevisions(
	ctx context.Context,
	version int,
	uri *coresecrets.URI,
	owner domainsecret.Owner,
	metaParams domainsecret.UpsertSecretParams,
	revisions []domainsecret.UpsertRevisionParams) error {
	if len(revisions) == 0 {
		return errors.Errorf("cannot import secret with no revisions")
	}

	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := st.createSecretMetadata(ctx, tx, version, uri, metaParams); err != nil {
			return errors.Errorf("importing secret metadata: %w", err)
		}

		// Handle ownership.
		label := ""
		if metaParams.Label != nil {
			label = *metaParams.Label
		}
		switch owner.Kind {
		case coresecrets.ModelOwner:
			if err := st.setSecretModelOwner(ctx, tx, uri, label); err != nil {
				return errors.Capture(err)
			}
		case coresecrets.ApplicationOwner:
			if err := st.setSecretApplicationOwner(ctx, tx, uri, coreapplication.UUID(owner.UUID), label); err != nil {
				return errors.Capture(err)
			}
		case coresecrets.UnitOwner:
			if err := st.setSecretUnitOwner(ctx, tx, uri, coreunit.UUID(owner.UUID), label); err != nil {
				return errors.Capture(err)
			}
		}

		for _, rev := range revisions {
			if err := st.createSecretRevision(ctx, tx, uri, rev.Revision, rev); err != nil {
				return errors.Errorf("importing revision %d: %w", rev.Revision, err)
			}
		}
		return nil
	})
	return errors.Capture(err)
}

// checkApplicationSecretLabelExists checks if a given secret label exists for
// an application within the database context.
// It returns true if the label exists and is used by another secret other than the
// one with the provided ID (if any).
func (st State) checkApplicationSecretLabelExists(ctx context.Context, tx *sqlair.TX, appUUID coreapplication.UUID,
	label *string, secretID string) (bool, error) {
	// Ignore empty label
	if label == nil || *label == "" {
		return false, nil
	}

	input := secretApplicationOwner{SecretID: secretID, Label: *label, ApplicationUUID: appUUID.String()}
	count := count{}
	// TODO(secrets) - we check using 2 queries, but should do in DDL
	checkLabelExistsSQL := `
SELECT COUNT(*) AS &count.num
FROM (
    SELECT secret_id
    FROM   secret_application_owner
    WHERE  label = $secretApplicationOwner.label
    AND    application_uuid = $secretApplicationOwner.application_uuid
    UNION
    SELECT secret_id
    FROM   secret_unit_owner
       JOIN unit u ON u.uuid = unit_uuid
    WHERE  label = $secretApplicationOwner.label
    AND    u.application_uuid = $secretApplicationOwner.application_uuid
)
WHERE secret_id != $secretApplicationOwner.secret_id`

	checkExistsStmt, err := st.Prepare(checkLabelExistsSQL, input, count)
	if err != nil {
		return false, errors.Capture(err)
	}
	if err := tx.Query(ctx, checkExistsStmt, input).Get(&count); err != nil {
		return false, errors.Capture(err)
	}
	return count.Num > 0, nil
}

// checkUnitSecretLabelExists checks if a given secret label exists for
// a unit within the database context.
// It returns true if the label exists and is used by another secret than the
// one with the provided ID (if any).
func (st State) checkUnitSecretLabelExists(ctx context.Context, tx *sqlair.TX, unitUUID coreunit.UUID, label *string,
	secretID string) (bool, error) {
	// Ignore empty label
	if label == nil || *label == "" {
		return false, nil
	}

	input := secretUnitOwner{SecretID: secretID, Label: *label, UnitUUID: unitUUID.String()}
	count := count{}
	// TODO(secrets) - we check using 2 queries, but should do in DDL
	checkLabelExistsSQL := `
SELECT COUNT(*) AS &count.num
FROM (
    SELECT secret_id
    FROM   secret_application_owner AS sao
           JOIN unit AS u ON sao.application_uuid = u.application_uuid
    WHERE  label = $secretUnitOwner.label
    AND    u.uuid = $secretUnitOwner.unit_uuid
    UNION ALL
    SELECT secret_id
    FROM   secret_unit_owner AS suo
    WHERE  label = $secretUnitOwner.label
    AND    suo.unit_uuid = $secretUnitOwner.unit_uuid
)
WHERE secret_id != $secretUnitOwner.secret_id`

	checkExistsStmt, err := st.Prepare(checkLabelExistsSQL, input, count)
	if err != nil {
		return false, errors.Capture(err)
	}
	if err := tx.Query(ctx, checkExistsStmt, input).Get(&count); err != nil {
		return false, errors.Capture(err)
	}
	return count.Num > 0, nil
}

// checkUserSecretLabelExists checks if a given secret label exists for
// a user within the database context.
// It returns true if the label exists and is used by another secret than the
// one with the provided ID (if any).
func (st State) checkUserSecretLabelExists(ctx context.Context, tx *sqlair.TX, label *string, secretID string) (bool,
	error) {
	// Ignore empty label
	if label == nil || *label == "" {
		return false, nil
	}

	input := secretOwner{SecretID: secretID, Label: *label}
	count := count{}
	checkLabelExistsSQL := `
SELECT COUNT(*) AS &count.num
FROM   secret_model_owner
WHERE  label = $secretOwner.label
AND    secret_id != $secretOwner.secret_id`

	checkExistsStmt, err := st.Prepare(checkLabelExistsSQL, input, count)
	if err != nil {
		return false, errors.Capture(err)
	}
	if err := tx.Query(ctx, checkExistsStmt, input).Get(&count); err != nil {
		return false, errors.Capture(err)
	}
	return count.Num > 0, nil
}

// CreateUserSecret creates a user secret, returning an error satisfying
// [secreterrors.SecretAlreadyExists] if a user secret with the same
// label already exists, or [secreterrors.SecretLabelAlreadyExists]
// // if the optional label passed as param already exists.
func (st State) CreateUserSecret(
	ctx context.Context, version int, uri *coresecrets.URI, secret domainsecret.UpsertSecretParams,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkUserSecretLabelExists(ctx, tx, secret.Label, uri.ID)
		if err != nil {
			return errors.Capture(err)
		}
		if exists {
			return errors.Errorf("secret with label %q already exists",
				*secret.Label).Add(secreterrors.SecretLabelAlreadyExists)
		}
		if err := st.createUserSecret(ctx, tx, version, uri, secret); err != nil {
			return errors.Errorf("inserting secret records: %w", err)
		}
		return nil
	})
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func (st State) createUserSecret(
	ctx context.Context, tx *sqlair.TX, version int, uri *coresecrets.URI, secret domainsecret.UpsertSecretParams,
) error {
	if err := st.createSecret(ctx, tx, version, uri, secret); err != nil {
		return errors.Errorf("inserting secret records: %w", err)
	}

	label := ""
	if secret.Label != nil {
		label = *secret.Label
	}
	if err := st.setSecretModelOwner(ctx, tx, uri, label); err != nil {
		return errors.Errorf("setting secret model owner: %w", err)
	}
	return nil
}

// createSecretMetadata creates the records needed to store secret data
// without any revision.
func (st State) createSecretMetadata(ctx context.Context, tx *sqlair.TX, version int, uri *coresecrets.URI, secret domainsecret.UpsertSecretParams) error {
	insertQuery := `
INSERT INTO secret (id)
VALUES ($secretID.id)`

	insertStmt, err := st.Prepare(insertQuery, secretID{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, secretID{ID: uri.ID}).Run()
	if err != nil {
		return errors.Capture(err)
	}

	dbSecret := secretMetadata{
		ID:      uri.ID,
		Version: version,
	}
	updateSecretMetadataFromParams(secret, &dbSecret)
	if err := st.upsertSecret(ctx, tx, dbSecret); err != nil {
		return errors.Errorf("creating secret metadata: %w", err)
	}

	if secret.NextRotateTime != nil {
		if err := st.upsertSecretNextRotateTime(ctx, tx, uri, *secret.NextRotateTime); err != nil {
			return errors.Errorf("inserting next rotate time: %w", err)
		}
	}
	return nil
}

func (st State) createSecretRevision(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, revision int,
	secret domainsecret.UpsertRevisionParams) error {
	if len(secret.Data) == 0 && secret.ValueRef == nil {
		return errors.Errorf("cannot create a secret revision without content")
	}
	if secret.RevisionUUID == nil {
		return errors.Errorf("revision ID must be provided")
	}

	dbRevision := &secretRevision{
		UUID:       *secret.RevisionUUID,
		SecretID:   uri.ID,
		Revision:   revision,
		CreateTime: secret.CreateTime.UTC(),
		UpdateTime: secret.UpdateTime.UTC(),
	}

	if err := st.upsertSecretRevision(ctx, tx, dbRevision); err != nil {
		return errors.Errorf("inserting revision: %w", err)
	}

	if secret.ExpireTime != nil {
		if err := st.upsertSecretRevisionExpiry(ctx, tx, dbRevision.UUID, *secret.ExpireTime); err != nil {
			return errors.Errorf("inserting revision expiry: %w", err)
		}
	}

	if len(secret.Data) > 0 {
		if err := st.updateSecretContent(ctx, tx, dbRevision.UUID, secret.Data); err != nil {
			return errors.Errorf("updating content: %w", err)
		}
	}

	if secret.ValueRef != nil {
		if err := st.upsertSecretValueRef(ctx, tx, dbRevision.UUID, secret.ValueRef); err != nil {
			return errors.Errorf("updating backend value reference: %w", err)
		}
	}
	return nil
}

func (st State) setSecretModelOwner(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, label string) error {
	dbSecretOwner := secretModelOwner{SecretID: uri.ID, Label: label}
	if err := st.upsertSecretModelOwner(ctx, tx, dbSecretOwner); err != nil {
		return errors.Errorf("inserting user secret record: %w", err)
	}

	modelUUID, err := st.getModelUUID(ctx, tx)
	if err != nil {
		return errors.Errorf("getting model UUID: %w", err)
	}

	if err := st.grantSecretOwnerManage(ctx, tx, uri, modelUUID.String(), domainsecret.SubjectModel); err != nil {
		return errors.Errorf("granting owner manage access to model %q: %w", modelUUID.String(), err)
	}
	return nil
}

func (st State) setSecretApplicationOwner(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, appUUID coreapplication.UUID, label string) error {
	dbSecretOwner := secretApplicationOwner{
		SecretID:        uri.ID,
		ApplicationUUID: appUUID.String(),
		Label:           label,
	}
	if err := st.upsertSecretApplicationOwner(ctx, tx, dbSecretOwner); err != nil {
		return errors.Errorf("inserting application secret owner record: %w", err)
	}

	if err := st.grantSecretOwnerManage(ctx, tx, uri, appUUID.String(), domainsecret.SubjectApplication); err != nil {
		return errors.Errorf("granting owner manage access: %w", err)
	}
	return nil
}

func (st State) setSecretUnitOwner(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, unitUUID coreunit.UUID, label string) error {
	dbSecretOwner := secretUnitOwner{
		SecretID: uri.ID,
		UnitUUID: unitUUID.String(),
		Label:    label,
	}
	if err := st.upsertSecretUnitOwner(ctx, tx, dbSecretOwner); err != nil {
		return errors.Errorf("inserting unit secret owner record: %w", err)
	}

	if err := st.grantSecretOwnerManage(ctx, tx, uri, unitUUID.String(), domainsecret.SubjectUnit); err != nil {
		return errors.Errorf("granting owner manage access: %w", err)
	}
	return nil
}

// CreateCharmApplicationSecret creates a secret owned by the specified
// application, returning an error satisfying [secreterrors.SecretAlreadyExists]
// if a secret owned by the same application with the same label already exists.
// It also returns an error satisfying [applicationerrors.ApplicationNotFound]
// if the application does not exist, or [secreterrors.SecretLabelAlreadyExists]
// if the optional label passed as param already exists.
func (st State) CreateCharmApplicationSecret(ctx context.Context, version int, uri *coresecrets.URI, appUUID coreapplication.UUID,
	secret domainsecret.UpsertSecretParams,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkApplicationSecretLabelExists(ctx, tx, appUUID, secret.Label, uri.ID)
		if err != nil {
			return errors.Capture(err)
		}
		if exists {
			return errors.Errorf("secret with label %q already exists",
				*secret.Label).Add(secreterrors.SecretLabelAlreadyExists)
		}
		if err := st.createCharmApplicationSecret(ctx, tx, version, uri, appUUID, secret); err != nil {
			return errors.Errorf("inserting secret records: %w", err)
		}
		return nil
	})
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func (st State) createCharmApplicationSecret(
	ctx context.Context, tx *sqlair.TX, version int, uri *coresecrets.URI, appUUID coreapplication.UUID, secret domainsecret.UpsertSecretParams,
) error {
	if secret.AutoPrune != nil && *secret.AutoPrune {
		return secreterrors.AutoPruneNotSupported
	}

	label := ""
	if secret.Label != nil {
		label = *secret.Label
	}

	if err := st.createSecret(ctx, tx, version, uri, secret); err != nil {
		return errors.Errorf("inserting secret records: %w", err)
	}

	if err := st.setSecretApplicationOwner(ctx, tx, uri, appUUID, label); err != nil {
		return errors.Errorf("setting secret application owner: %w", err)
	}
	return nil
}

// CreateCharmUnitSecret creates a secret owned by the specified unit,
// returning an error satisfying [secreterrors.SecretAlreadyExists] if a secret
// owned by the same unit with the same label already exists.
// It also returns an error satisfying [applicationerrors.UnitNotFound] if
// the unit does not exist, or [secreterrors.SecretLabelAlreadyExists]
// if the optional label passed as param already exists.
func (st State) CreateCharmUnitSecret(
	ctx context.Context,
	version int,
	uri *coresecrets.URI,
	unitUUID coreunit.UUID,
	secret domainsecret.UpsertSecretParams,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		exists, err := st.checkUnitSecretLabelExists(ctx, tx, unitUUID, secret.Label, uri.ID)
		if err != nil {
			return errors.Capture(err)
		}
		if exists {
			return errors.Errorf("secret with label %q already exists",
				*secret.Label).Add(secreterrors.SecretLabelAlreadyExists)
		}
		if err := st.createCharmUnitSecret(ctx, tx, version, uri, unitUUID, secret); err != nil {
			return errors.Errorf("inserting secret records: %w", err)
		}
		return nil
	})
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func (st State) createCharmUnitSecret(
	ctx context.Context, tx *sqlair.TX, version int, uri *coresecrets.URI, unitUUID coreunit.UUID, secret domainsecret.UpsertSecretParams,
) error {
	if secret.AutoPrune != nil && *secret.AutoPrune {
		return secreterrors.AutoPruneNotSupported
	}

	label := ""
	if secret.Label != nil {
		label = *secret.Label
	}
	if err := st.createSecret(ctx, tx, version, uri, secret); err != nil {
		return errors.Errorf("inserting secret records: %w", err)
	}

	if err := st.setSecretUnitOwner(ctx, tx, uri, unitUUID, label); err != nil {
		return errors.Errorf("setting secret unit owner: %w", err)
	}
	return nil
}

// UpdateSecret creates a secret with the specified parameters, returning an
// error satisfying [secreterrors.SecretNotFound] if the secret does not exist.
// It also returns an error satisfying [secreterrors.SecretLabelAlreadyExists]
// if the secret owner already has a secret with the same label.
func (st State) UpdateSecret(
	ctx context.Context, uri *coresecrets.URI, secret domainsecret.UpsertSecretParams,
) error {
	if !secret.HasUpdate() {
		return errors.New("must specify a new value or metadata to update a secret")
	}

	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if secret.Label != nil && *secret.Label != "" {
			if err := st.checkSecretLabelConflict(ctx, tx, uri, *secret.Label); err != nil {
				return errors.Capture(err)
			}
		}
		err := st.updateSecret(ctx, tx, uri, secret)
		if err != nil {
			return errors.Errorf("updating secret records for secret %q: %w", uri, err)
		}
		return nil
	})
	return errors.Capture(err)
}

func (st State) checkSecretLabelConflict(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, label string) error {
	// Check to be sure a duplicate label won't be used.
	owner, err := st.getSecretOwner(ctx, tx, uri)
	if err != nil {
		return errors.Capture(err)
	}
	var labelExists bool
	switch kind := owner.Kind; kind {
	case domainsecret.ApplicationOwner:
		labelExists, err = st.checkApplicationSecretLabelExists(ctx, tx, coreapplication.UUID(owner.UUID), &label,
			uri.ID)
	case domainsecret.UnitOwner:
		labelExists, err = st.checkUnitSecretLabelExists(ctx, tx, coreunit.UUID(owner.UUID), &label, uri.ID)
	case domainsecret.ModelOwner:
		labelExists, err = st.checkUserSecretLabelExists(ctx, tx, &label, uri.ID)
	default:
		// Should never happen.
		return errors.Errorf("unexpected secret owner kind %q for secret %q", kind, uri.ID)
	}
	if err != nil {
		return errors.Capture(err)
	}
	if labelExists {
		return errors.Errorf("secret with label %q already exists", label).Add(secreterrors.SecretLabelAlreadyExists)
	}
	return nil
}

// createSecret creates the records needed to store secret data,
// excluding secret owner records.
func (st State) createSecret(
	ctx context.Context, tx *sqlair.TX, version int, uri *coresecrets.URI,
	secret domainsecret.UpsertSecretParams,
) error {
	if err := st.createSecretMetadata(ctx, tx, version, uri, secret); err != nil {
		return errors.Capture(err)
	}

	revParams := domainsecret.UpsertRevisionParams{
		Revision:     1,
		RevisionUUID: secret.RevisionUUID,
		Data:         secret.Data,
		ValueRef:     secret.ValueRef,
		ExpireTime:   secret.ExpireTime,
		CreateTime:   secret.UpdateTime,
		UpdateTime:   secret.UpdateTime,
	}

	if err := st.createSecretRevision(ctx, tx, uri, 1, revParams); err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) getSecretOwner(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI) (domainsecret.Owner, error) {
	input := secretID{ID: uri.ID}
	stmt, err := st.Prepare(`
SELECT &secretOwner.*
FROM   v_secret_owner
WHERE  secret_id = $secretID.id
`, input, secretOwner{})
	if err != nil {
		return domainsecret.Owner{}, errors.Capture(err)
	}

	var result []secretOwner
	err = tx.Query(ctx, stmt, input).GetAll(&result)
	if errors.Is(err, sqlair.ErrNoRows) || len(result) == 0 {
		return domainsecret.Owner{}, errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
	}
	if err != nil {
		return domainsecret.Owner{}, errors.Capture(err)
	}
	o := result[0]
	return domainsecret.Owner{UUID: o.OwnerUUID, Kind: coresecrets.OwnerKind(o.OwnerKind)}, nil
}

// GetSecretOwnerKinds returns the owner kind for each of the given secret URIs.
// Secrets not found in the database are silently omitted from the result.
func (st State) GetSecretOwnerKinds(ctx context.Context, uris []*coresecrets.URI) ([]domainsecret.SecretOwnerInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	if len(uris) == 0 {
		return nil, nil
	}

	type secretIDs []string
	ids := make(secretIDs, len(uris))
	for i, uri := range uris {
		ids[i] = uri.ID
	}

	stmt, err := st.Prepare(`
SELECT &secretOwner.*
FROM   v_secret_owner
WHERE  secret_id IN ($secretIDs[:])
`, ids, secretOwner{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var rows []secretOwner
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ids).GetAll(&rows)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Capture(err)
		}
		return nil
	}); err != nil {
		return nil, errors.Errorf("querying secret owner kinds: %w", err)
	}

	result := make([]domainsecret.SecretOwnerInfo, len(rows))
	for i, row := range rows {
		result[i] = domainsecret.SecretOwnerInfo{
			SecretID:  row.SecretID,
			OwnerKind: domainsecret.CharmSecretOwnerKind(row.OwnerKind),
		}
	}
	return result, nil
}

// createSecret creates the records needed to store secret data,
// excluding secret owner records.
func (st State) updateSecret(
	ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, secret domainsecret.UpsertSecretParams,
) error {
	// We need the latest revision so far, plus owner info for the secret,
	// so we may as well also include existing metadata as well so simplify
	// the update statement needed.
	existingSecretQuery := `
WITH latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    WHERE    sr.secret_id = $secretID.id
    GROUP BY sr.secret_id
)
SELECT
       sm.secret_id AS &secretInfo.secret_id,
       version AS &secretInfo.version,
       description AS &secretInfo.description,
       auto_prune AS &secretInfo.auto_prune,
       rp.policy AS &secretInfo.policy,
       sr.revision AS &secretInfo.latest_revision,
       sm.latest_revision_checksum AS &secretInfo.latest_revision_checksum,
       sr.uuid AS &secretInfo.latest_revision_uuid,
       (so.*) AS (&secretOwner.*)
FROM   secret_metadata AS sm
       JOIN latest_revision AS latest ON latest.secret_id = sm.secret_id
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       LEFT JOIN secret_rotate_policy AS rp ON rp.id = sm.rotate_policy_id
       LEFT JOIN v_secret_owner AS so ON so.secret_id = sm.secret_id`

	existingSecretStmt, err := st.Prepare(existingSecretQuery, secretID{}, secretInfo{}, secretOwner{})
	if err != nil {
		return errors.Capture(err)
	}

	var (
		dbSecrets      secretInfos
		dbsecretOwners []secretOwner
	)
	secretIDParam := secretID{ID: uri.ID}
	err = tx.Query(ctx, existingSecretStmt, secretIDParam).GetAll(&dbSecrets, &dbsecretOwners)
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
	}
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return errors.Capture(err)
	}

	existingResult, err := dbSecrets.toSecretMetadata(dbsecretOwners)
	if err != nil {
		return errors.Capture(err)
	}
	existing := existingResult[0]
	existingOwner := dbsecretOwners[0]

	dbSecret := secretMetadata{
		ID:                     dbSecrets[0].ID,
		Version:                dbSecrets[0].Version,
		Description:            dbSecrets[0].Description,
		AutoPrune:              dbSecrets[0].AutoPrune,
		RotatePolicyID:         int(domainsecret.MarshallRotatePolicy(&existing.RotatePolicy)),
		LatestRevisionChecksum: dbSecrets[0].LatestRevisionChecksum,
	}
	updateSecretMetadataFromParams(secret, &dbSecret)
	if err := st.upsertSecret(ctx, tx, dbSecret); err != nil {
		return errors.Errorf("updating secret %q: %w", uri, err)
	}

	if secret.Label != nil {
		if err := st.upsertSecretLabel(ctx, tx, existing.URI, *secret.Label, existingOwner); err != nil {
			return errors.Errorf("updating label for secret %q: %w", uri, err)
		}
	}

	// Will secret rotate? If not, delete next rotation row.
	if secret.RotatePolicy != nil && *secret.RotatePolicy == domainsecret.RotateNever {
		deleteNextRotate := "DELETE FROM secret_rotation WHERE secret_id=$secretID.id"
		deleteNextRotateStmt, err := st.Prepare(deleteNextRotate, secretID{})
		if err != nil {
			return errors.Capture(err)
		}
		err = tx.Query(ctx, deleteNextRotateStmt, secretIDParam).Run()
		if err != nil {
			return errors.Errorf("deleting next rotate record for secret %q: %w", uri, err)
		}
	}
	if secret.NextRotateTime != nil {
		if err := st.upsertSecretNextRotateTime(ctx, tx, uri, *secret.NextRotateTime); err != nil {
			return errors.Errorf("updating next rotate time for secret %q: %w", uri, err)
		}
	}

	var dbRevision *secretRevision
	shouldCreateNewRevision := (len(secret.Data) > 0 || secret.ValueRef != nil) && (secret.Checksum != existing.LatestRevisionChecksum ||
		// migrated charm-owned secrets from old models.
		secret.Checksum == "" && existing.LatestRevisionChecksum == "")
	dbRevision = &secretRevision{
		UUID:       dbSecrets[0].LatestRevisionUUID,
		SecretID:   uri.ID,
		Revision:   existing.LatestRevision + 1,
		CreateTime: secret.UpdateTime.UTC(),
		// Note: if the revision is updated (no new UUID), only the UpdateTime will be set
		UpdateTime: secret.UpdateTime.UTC(),
	}
	if shouldCreateNewRevision {
		if secret.RevisionUUID == nil {
			return errors.Errorf("revision ID must be provided")
		}
		dbRevision.UUID = *secret.RevisionUUID
	}

	if err := st.upsertSecretRevision(ctx, tx, dbRevision); err != nil {
		return errors.Errorf("inserting revision for secret %q: %w", uri, err)
	}
	if secret.ExpireTime != nil {
		if err := st.upsertSecretRevisionExpiry(ctx, tx, dbRevision.UUID, *secret.ExpireTime); err != nil {
			return errors.Errorf("inserting revision expiry for secret %q: %w", uri, err)
		}
	}

	if len(secret.Data) > 0 && shouldCreateNewRevision {
		if err := st.updateSecretContent(ctx, tx, dbRevision.UUID, secret.Data); err != nil {
			return errors.Errorf("updating content for secret %q: %w", uri, err)
		}
	}

	if secret.ValueRef != nil && shouldCreateNewRevision {
		if err := st.upsertSecretValueRef(ctx, tx, dbRevision.UUID, secret.ValueRef); err != nil {
			return errors.Errorf("updating backend value reference for secret %q: %w", uri, err)
		}
	}

	if err := st.markObsoleteRevisions(ctx, tx, uri); err != nil {
		return errors.Errorf("marking obsolete revisions for secret %q: %w", uri, err)
	}
	return nil
}

// markObsoleteRevisions marks secret revisions that are no longer in use as
// obsolete with pending_delete=true. A revision is considered "in use" if at
// least one local or remote consumer currently tracks it, or if it is the
// latest revision for the secret.
func (st State) markObsoleteRevisions(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI) error {
	query, err := st.Prepare(`
SELECT sr.uuid AS &secretRevision.uuid
FROM   secret_revision sr
       LEFT JOIN (
           -- revisions that have local consumers.
           SELECT DISTINCT current_revision AS revision FROM secret_unit_consumer suc
           WHERE  suc.secret_id = $secretRef.secret_id
           UNION
           -- revisions that have remote consumers.
           SELECT DISTINCT current_revision AS revision FROM secret_remote_unit_consumer suc
           WHERE  suc.secret_id = $secretRef.secret_id
           UNION
           -- the latest revision.
           SELECT MAX(revision) FROM secret_revision rev
           WHERE  rev.secret_id = $secretRef.secret_id
       ) in_use ON sr.revision = in_use.revision
WHERE sr.secret_id = $secretRef.secret_id
AND (in_use.revision IS NULL OR in_use.revision = 0);
`, secretRef{}, secretRevision{})
	if err != nil {
		return errors.Capture(err)
	}

	stmt, err := st.Prepare(`
INSERT INTO secret_revision_obsolete (*)
VALUES ($secretRevisionObsolete.*)
ON CONFLICT(revision_uuid) DO UPDATE SET
    obsolete=excluded.obsolete,
    pending_delete=excluded.pending_delete`, secretRevisionObsolete{})
	if err != nil {
		return errors.Capture(err)
	}

	var revisionUUIIDs secretRevisions
	err = tx.Query(ctx, query, secretRef{ID: uri.ID}).GetAll(&revisionUUIIDs)
	if errors.Is(err, sqlair.ErrNoRows) {
		// No obsolete revisions to mark.
		return nil
	}
	if err != nil {
		return errors.Capture(err)
	}

	obsoletes := make([]secretRevisionObsolete, len(revisionUUIIDs))
	for i, rev := range revisionUUIIDs {
		obsoletes[i] = secretRevisionObsolete{
			UUID:          rev.UUID,
			Obsolete:      true,
			PendingDelete: true,
		}
	}
	return errors.Capture(tx.Query(ctx, stmt, obsoletes).Run())
}

func (st State) upsertSecretLabel(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, label string, owner secretOwner) error {
	switch coresecrets.OwnerKind(owner.OwnerKind) {
	case coresecrets.ModelOwner:
		dbSecretOwner := secretModelOwner{
			SecretID: uri.ID,
			Label:    label,
		}
		if err := st.upsertSecretModelOwner(ctx, tx, dbSecretOwner); err != nil {
			return errors.Errorf("updating model secret record for secret %q: %w", uri, err)
		}
	case coresecrets.ApplicationOwner:
		dbSecretOwner := secretApplicationOwner{
			SecretID:        uri.ID,
			ApplicationUUID: owner.OwnerUUID,
			Label:           label,
		}
		if err := st.upsertSecretApplicationOwner(ctx, tx, dbSecretOwner); err != nil {
			return errors.Errorf("updating application secret record for secret %q: %w", uri, err)
		}
	case coresecrets.UnitOwner:
		dbSecretOwner := secretUnitOwner{
			SecretID: uri.ID,
			UnitUUID: owner.OwnerUUID,
			Label:    label,
		}
		if err := st.upsertSecretUnitOwner(ctx, tx, dbSecretOwner); err != nil {
			return errors.Errorf("updating unit secret record for secret %q: %w", uri, err)
		}
	}
	return nil
}

func updateSecretMetadataFromParams(p domainsecret.UpsertSecretParams, md *secretMetadata) {
	if p.Description != nil {
		md.Description = *p.Description
	}
	if p.AutoPrune != nil {
		md.AutoPrune = *p.AutoPrune
	}
	if p.RotatePolicy != nil {
		md.RotatePolicyID = int(*p.RotatePolicy)
	}
	if p.Checksum != "" {
		md.LatestRevisionChecksum = p.Checksum
	}
	md.CreateTime = p.CreateTime.UTC()
	md.UpdateTime = p.UpdateTime.UTC()
}

func (st State) upsertSecret(ctx context.Context, tx *sqlair.TX, dbSecret secretMetadata) error {
	insertMetadataQuery := `
INSERT INTO secret_metadata (*)
VALUES ($secretMetadata.*)
ON CONFLICT(secret_id) DO UPDATE SET
    version=excluded.version,
    description=excluded.description,
    rotate_policy_id=excluded.rotate_policy_id,
    auto_prune=excluded.auto_prune,
    latest_revision_checksum=excluded.latest_revision_checksum,
    update_time=excluded.update_time
`

	insertMetadataStmt, err := st.Prepare(insertMetadataQuery, secretMetadata{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertMetadataStmt, dbSecret).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) grantSecretOwnerManage(
	ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, ownerUUID string, ownerType domainsecret.GrantSubjectType,
) error {
	perm := secretPermission{
		SecretID:      uri.ID,
		RoleID:        domainsecret.RoleManage,
		SubjectUUID:   ownerUUID,
		SubjectTypeID: ownerType,
		ScopeUUID:     ownerUUID,
	}
	switch ownerType {
	case domainsecret.SubjectUnit:
		perm.ScopeTypeID = domainsecret.ScopeUnit
	case domainsecret.SubjectApplication:
		perm.ScopeTypeID = domainsecret.ScopeApplication
	case domainsecret.SubjectModel:
		perm.ScopeTypeID = domainsecret.ScopeModel
	}
	return st.grantAccess(ctx, tx, perm)
}

func (st State) upsertSecretModelOwner(ctx context.Context, tx *sqlair.TX, owner secretModelOwner) error {
	insertQuery := `
INSERT INTO secret_model_owner (secret_id, label)
VALUES      ($secretModelOwner.*)
ON CONFLICT(secret_id) DO UPDATE SET label=excluded.label`

	insertStmt, err := st.Prepare(insertQuery, secretModelOwner{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, owner).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) upsertSecretApplicationOwner(ctx context.Context, tx *sqlair.TX, owner secretApplicationOwner) error {
	insertQuery := `
INSERT INTO secret_application_owner (secret_id, application_uuid, label)
VALUES      ($secretApplicationOwner.*)
ON CONFLICT(secret_id, application_uuid) DO UPDATE SET label=excluded.label`

	insertStmt, err := st.Prepare(insertQuery, secretApplicationOwner{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, owner).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) upsertSecretUnitOwner(ctx context.Context, tx *sqlair.TX, owner secretUnitOwner) error {
	insertQuery := `
INSERT INTO secret_unit_owner (secret_id, unit_uuid, label)
VALUES ($secretUnitOwner.*)
ON CONFLICT(secret_id, unit_uuid) DO UPDATE SET label=excluded.label`

	insertStmt, err := st.Prepare(insertQuery, secretUnitOwner{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, owner).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) upsertSecretNextRotateTime(
	ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, next time.Time,
) error {
	insertQuery := `
INSERT INTO secret_rotation (*)
VALUES ($secretRotate.*)
ON CONFLICT(secret_id) DO UPDATE SET
    next_rotation_time=excluded.next_rotation_time`

	rotate := secretRotate{SecretID: uri.ID, NextRotateTime: next.UTC()}
	insertStmt, err := st.Prepare(insertQuery, rotate)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, rotate).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

func (st State) upsertSecretRevision(
	ctx context.Context, tx *sqlair.TX, dbRevision *secretRevision,
) error {
	insertQuery := `
INSERT INTO secret_revision (*)
VALUES ($secretRevision.*)
ON CONFLICT (uuid) DO UPDATE SET
    update_time=excluded.update_time`

	insertStmt, err := st.Prepare(insertQuery, secretRevision{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertStmt, dbRevision).Run()
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func (st State) upsertSecretRevisionExpiry(ctx context.Context, tx *sqlair.TX, revisionUUID string, expireTime time.Time) error {
	insertExpireTimeQuery := `
INSERT INTO secret_revision_expire (*)
VALUES ($secretRevisionExpire.*)
ON CONFLICT(revision_uuid) DO UPDATE SET
    expire_time=excluded.expire_time`

	expire := secretRevisionExpire{RevisionUUID: revisionUUID, ExpireTime: expireTime.UTC()}
	insertExpireTimeStmt, err := st.Prepare(insertExpireTimeQuery, expire)
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, insertExpireTimeStmt, expire).Run()
	if err != nil {
		return errors.Capture(err)
	}

	return nil
}

func (st State) upsertSecretValueRef(
	ctx context.Context, tx *sqlair.TX, revisionUUID string, valueRef *coresecrets.ValueRef,
) error {
	upsertQuery := `
INSERT INTO secret_value_ref (*)
VALUES ($secretValueRef.*)
ON CONFLICT(revision_uuid) DO UPDATE SET
    backend_uuid=excluded.backend_uuid,
    revision_id=excluded.revision_id`

	upsertStmt, err := st.Prepare(upsertQuery, secretValueRef{})
	if err != nil {
		return errors.Capture(err)
	}

	err = tx.Query(ctx, upsertStmt, secretValueRef{
		RevisionUUID: revisionUUID,
		BackendUUID:  valueRef.BackendID,
		RevisionID:   valueRef.RevisionID,
	}).Run()
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

type keysToKeep []string

func (st State) updateSecretContent(
	ctx context.Context, tx *sqlair.TX, revUUID string, content coresecrets.SecretData,
) error {
	// Delete any keys no longer in the content map.
	deleteQuery := `
DELETE FROM secret_content
WHERE  revision_uuid = $revisionUUID.uuid
AND    name NOT IN ($keysToKeep[:])`

	deleteStmt, err := st.Prepare(deleteQuery, revisionUUID{}, keysToKeep{})
	if err != nil {
		return errors.Capture(err)
	}

	insertQuery := `
INSERT INTO secret_content
VALUES (
    $secretContent.revision_uuid,
    $secretContent.name,
    $secretContent.content
)
ON CONFLICT(revision_uuid, name) DO UPDATE SET
    name=excluded.name,
    content=excluded.content`

	insertStmt, err := st.Prepare(insertQuery, secretContent{})
	if err != nil {
		return errors.Capture(err)
	}

	var keys keysToKeep
	for k := range content {
		keys = append(keys, k)
	}
	if err := tx.Query(ctx, deleteStmt, revisionUUID{UUID: revUUID}, keys).Run(); err != nil {
		return errors.Capture(err)
	}
	for key, value := range content {
		if err := tx.Query(ctx, insertStmt, secretContent{
			RevisionUUID: revUUID,
			Name:         key,
			Content:      value,
		}).Run(); err != nil {
			return errors.Capture(err)
		}
	}
	return nil
}

// GetApplicationUUIDsForNames return the application UUIDs for the specified application names.
// Only UUIDs for names that exist are included.
func (st State) GetApplicationUUIDsForNames(ctx context.Context, names domainsecret.ApplicationOwners) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	queryStmt, err := st.Prepare(`
SELECT uuid AS &application.uuid
FROM   application a
WHERE  a.name IN ($ApplicationOwners[:])
`, names, application{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var apps []application
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, queryStmt, names).GetAll(&apps)
		if err == nil || errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Errorf("querying application UUIDs for %q: %w", names, err)
	}); err != nil {
		return nil, errors.Capture(err)
	}
	var result []string
	for _, app := range apps {
		result = append(result, app.UUID.String())
	}
	return result, nil
}

// GetUnitUUIDsForNames return the unit UUIDs for the specified unit names.
// Only UUIDs for names that exist are included.
func (st State) GetUnitUUIDsForNames(ctx context.Context, names domainsecret.UnitOwners) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	queryStmt, err := st.Prepare(`
SELECT uuid AS &unit.uuid
FROM   unit u
WHERE  u.name IN ($UnitOwners[:])
`, names, unit{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var units []unit
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, queryStmt, names).GetAll(&units)
		if err == nil || errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Errorf("querying unit UUIDs for %q: %w", names, err)
	}); err != nil {
		return nil, errors.Capture(err)
	}
	var result []string
	for _, u := range units {
		result = append(result, u.UUID.String())
	}
	return result, nil
}

// GetOwnedSecretIDs returns a slice of the secret ID owned by the specified apps and/or units.
func (st State) GetOwnedSecretIDs(
	ctx context.Context, appOwnerUUIDs []string, unitOwnerUUIDs []string,
) ([]string, error) {
	if len(appOwnerUUIDs) == 0 && len(unitOwnerUUIDs) == 0 {
		return nil, errors.New("must supply at least one app owner or unit owner")
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbSecrets secretIDs
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		dbSecrets, err = st.getSecretsForOwners(ctx, tx, appOwnerUUIDs, unitOwnerUUIDs)
		return errors.Capture(err)
	}); err != nil {
		return nil, errors.Errorf("getting owned secret IDs: %w", err)
	}
	var result []string
	for _, secret := range dbSecrets {
		result = append(result, secret.ID)
	}
	return result, nil
}

func (st State) getSecretsForOwners(
	ctx context.Context, tx *sqlair.TX, appOwnerUUIDs domainsecret.ApplicationOwners, unitOwnerUUIDs domainsecret.UnitOwners,
) (secretIDs, error) {
	if len(appOwnerUUIDs) == 0 && len(unitOwnerUUIDs) == 0 {
		return nil, errors.New("must supply at least one app owner or unit owner")
	}

	query := `
SELECT sm.secret_id AS &secretID.id
FROM   secret_metadata sm
       LEFT JOIN secret_application_owner sao ON sao.secret_id = sm.secret_id
       LEFT JOIN secret_unit_owner suo ON suo.secret_id = sm.secret_id
WHERE  sao.application_uuid IN ($ApplicationOwners[:]) OR suo.unit_uuid IN ($UnitOwners[:])
`

	queryTypes := []any{
		secretID{},
		domainsecret.ApplicationOwners{},
		domainsecret.UnitOwners{},
	}

	queryStmt, err := st.Prepare(query, queryTypes...)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbSecrets secretIDs
	err = tx.Query(ctx, queryStmt, appOwnerUUIDs, unitOwnerUUIDs).GetAll(&dbSecrets)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	return dbSecrets, nil
}

// GetSecretByURI retrieves metadata and revisions of a secret by its URI and
// optional revision.
// Returns the secret metadata, a list of its revisions, or an error if the operation fails.
func (st State) GetSecretByURI(ctx context.Context, uri coresecrets.URI, revision *int) (*coresecrets.SecretMetadata,
	[]*coresecrets.SecretRevisionMetadata, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	var (
		secret    *coresecrets.SecretMetadata
		revisions [][]*coresecrets.SecretRevisionMetadata
	)
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		secret, err = st.getSecretBySecretID(ctx, tx, uri)
		if err != nil {
			// If a specific revision was requested and the secret doesn't exist,
			// surface a SecretRevisionNotFound error instead of SecretNotFound.
			if revision != nil && errors.Is(err, secreterrors.SecretNotFound) {
				return errors.Errorf("secret revision %d for %s not found", *revision, uri).
					Add(secreterrors.SecretRevisionNotFound)
			}
			return errors.Errorf("querying secrets: %w", err)
		}
		revisions, err = st.listSecretsRevisions(ctx, tx, []*coresecrets.SecretMetadata{secret}, revision)
		if err != nil {
			return errors.Errorf("querying secret revisions: %w", err)
		}
		return nil
	}); err != nil {
		return nil, nil, errors.Capture(err)
	}

	if len(revisions) != 1 {
		return nil, nil, errors.Errorf("programming error: expected 1 revision, got %d", len(revisions))
	}
	if revision != nil && len(revisions[0]) == 0 {
		return nil, nil, errors.Errorf("secret revision %d for %s not found", *revision, uri).
			Add(secreterrors.SecretRevisionNotFound)
	}

	return secret, revisions[0], nil
}

// ListSecretsByLabels retrieves secrets and their revisions filtered by
// specified labels and an optional revision.
func (st State) ListSecretsByLabels(ctx context.Context, labels domainsecret.Labels, revision *int) ([]*coresecrets.SecretMetadata,
	[][]*coresecrets.SecretRevisionMetadata, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	var (
		secrets   []*coresecrets.SecretMetadata
		revisions [][]*coresecrets.SecretRevisionMetadata
	)
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		secrets, err = st.listSecretsBySecretLabels(ctx, tx, labels)
		if err != nil {
			return errors.Errorf("querying secrets: %w", err)
		}
		revisions, err = st.listSecretsRevisions(ctx, tx, secrets, revision)
		if err != nil {
			return errors.Errorf("querying secret revisions: %w", err)
		}
		return nil
	}); err != nil {
		return nil, nil, errors.Capture(err)
	}

	if len(secrets) != len(revisions) {
		return nil, nil, errors.Errorf("programming error: expected %d secrets, got %d", len(secrets), len(revisions))
	}

	// filter out secrets that don't have the requested revision, if any
	if revision != nil {
		filteredSecrets, filteredRevisions := secrets[:0], revisions[:0]
		for i, rev := range revisions {
			if rev != nil {
				filteredSecrets = append(filteredSecrets, secrets[i])
				filteredRevisions = append(filteredRevisions, rev)
			}
		}
		secrets, revisions = filteredSecrets, filteredRevisions
	}
	return secrets, revisions, nil
}

// ListAllSecrets retrieves a list of all secrets and their associated revisions
// from the database in a single operation.
func (st State) ListAllSecrets(ctx context.Context) ([]*coresecrets.SecretMetadata, [][]*coresecrets.SecretRevisionMetadata, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}
	var (
		secrets   []*coresecrets.SecretMetadata
		revisions [][]*coresecrets.SecretRevisionMetadata
	)
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		secrets, err = st.listAllSecrets(ctx, tx)
		if err != nil {
			return errors.Errorf("querying secrets: %w", err)
		}
		revisions, err = st.listSecretsRevisions(ctx, tx, secrets, nil)
		if err != nil {
			return errors.Errorf("querying secret revisions: %w", err)
		}
		return nil
	}); err != nil {
		return nil, nil, errors.Capture(err)
	}

	return secrets, revisions, nil
}

func (st State) listSecretsRevisions(ctx context.Context, tx *sqlair.TX, secrets []*coresecrets.SecretMetadata,
	revision *int) ([][]*coresecrets.SecretRevisionMetadata, error) {
	result := make([][]*coresecrets.SecretRevisionMetadata, len(secrets))
	for i, secret := range secrets {
		secretRevisions, err := st.listSecretRevisions(ctx, tx, secret.URI, revision)
		if err != nil {
			return nil, errors.Errorf("querying secret revisions for %q: %w", secret.URI.ID, err)
		}
		result[i] = secretRevisions
	}
	return result, nil
}

// GetSecret returns the secret with the given URI, returning an error satisfying [secreterrors.SecretNotFound]
// if the secret does not exist.
func (st State) GetSecret(ctx context.Context, uri *coresecrets.URI) (*coresecrets.SecretMetadata, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var secret *coresecrets.SecretMetadata
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		secret, err = st.getSecretBySecretID(ctx, tx, *uri)
		if err != nil {
			return errors.Errorf("querying secret for %q: %w", uri.ID, err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}
	return secret, nil
}

// GetLatestRevision returns the latest revision number for the specified secret,
// returning an error satisfying [secreterrors.SecretNotFound] if the secret does not exist.
func (st State) GetLatestRevision(ctx context.Context, uri *coresecrets.URI) (int, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return 0, errors.Capture(err)
	}
	query := `
SELECT MAX(sr.revision) AS &secretInfo.latest_revision
FROM   secret_revision sr
WHERE  sr.secret_id = $secretInfo.secret_id
`
	info := secretInfo{
		ID: uri.ID,
	}
	stmt, err := st.Prepare(query, info)
	if err != nil {
		return 0, errors.Capture(err)
	}
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, info).Get(&info)
		if err != nil {
			return errors.Capture(err)
		}
		if info.LatestRevision == 0 {
			return errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
		}
		return nil
	}); err != nil {
		return 0, errors.Capture(err)
	}
	return info.LatestRevision, nil
}

// GetLatestRevisions returns the latest secret revisions for the specified URIs, keyed on secret ID.
// An error satisfying [secreterrors.SecretNotFound] is return if any of the secreta do not exist.
func (st State) GetLatestRevisions(ctx context.Context, uris []*coresecrets.URI) (map[string]int, error) {
	if len(uris) == 0 {
		return nil, nil
	}
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	type secretIDStr []string
	uriStr := make(secretIDStr, len(uris))
	for i, uri := range uris {
		uriStr[i] = uri.ID
	}

	stmt, err := st.Prepare(`
SELECT   sr.secret_id AS &lastestSecretRevision.secret_id,
         MAX(sr.revision) AS &lastestSecretRevision.latest_revision
FROM     secret_revision sr
WHERE    sr.secret_id IN ($secretIDStr[:])
GROUP BY sr.secret_id
`, uriStr, lastestSecretRevision{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var latestRevisions []lastestSecretRevision
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, uriStr).GetAll(&latestRevisions)
		if err == nil || errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return errors.Capture(err)
	}); err != nil {
		return nil, errors.Capture(err)
	}

	result := make(map[string]int)
	for _, rev := range latestRevisions {
		result[rev.SecretID] = rev.LatestRevision
	}
	for _, want := range uris {
		if _, ok := result[want.ID]; !ok {
			return nil, errors.Errorf("secret %q not found", want.ID).Add(secreterrors.SecretNotFound)
		}
	}

	return result, nil
}

// GetRotationExpiryInfo returns the rotation expiry information for the specified secret.
func (st State) GetRotationExpiryInfo(ctx context.Context, uri *coresecrets.URI) (*domainsecret.RotationExpiryInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	input := secretID{ID: uri.ID}
	result := secretInfo{}
	stmt, err := st.Prepare(`
WITH latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    WHERE    sr.secret_id = $secretID.id
    GROUP BY sr.secret_id
)
SELECT   sp.policy AS &secretInfo.policy,
         sro.next_rotation_time AS &secretInfo.next_rotation_time,
         sre.expire_time AS &secretInfo.latest_expire_time,
         sr.revision AS &secretInfo.latest_revision
FROM     secret_metadata AS sm
         JOIN latest_revision AS latest ON latest.secret_id = sm.secret_id
         JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                   AND sr.revision = latest.revision
         JOIN secret_rotate_policy AS sp ON sp.id = sm.rotate_policy_id
         LEFT JOIN secret_rotation AS sro ON sro.secret_id = sm.secret_id
         LEFT JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid`, input, result)

	if err != nil {
		return nil, errors.Capture(err)
	}

	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, input).Get(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
		}
		return errors.Capture(err)
	}); err != nil {
		return nil, errors.Capture(err)
	}
	info := &domainsecret.RotationExpiryInfo{
		RotatePolicy:   coresecrets.RotatePolicy(result.RotatePolicy),
		LatestRevision: result.LatestRevision,
	}
	if !result.NextRotateTime.IsZero() {
		info.NextRotateTime = &result.NextRotateTime
	}
	if !result.LatestExpireTime.IsZero() {
		info.LatestExpireTime = &result.LatestExpireTime
	}
	return info, nil
}

func (st State) listAllSecrets(ctx context.Context, tx *sqlair.TX) ([]*coresecrets.SecretMetadata, error) {
	return st.fetchSecrets(ctx, tx)
}

func (st State) getSecretBySecretID(
	ctx context.Context, tx *sqlair.TX, uri coresecrets.URI,
) (*coresecrets.SecretMetadata, error) {
	selectBySecretID := func(query string, types, params []any) (newQuery string, newTypes, newParams []any) {
		return query + "\nWHERE vsm.secret_id = $secretID.id",
			append(types, secretID{}),
			append(params, secretID{ID: uri.ID})
	}
	secrets, err := st.fetchSecrets(ctx, tx, selectBySecretID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	if len(secrets) == 0 {
		return nil, errors.Errorf("secret %q not found", uri).Add(secreterrors.SecretNotFound)
	}
	if len(secrets) > 1 {
		return nil, errors.Errorf("multiple secrets found for %q", uri)
	}
	return secrets[0], nil
}

// listSecretsBySecretLabels retrieves a list of secrets filtered by their labels
// using the provided labels array. Every secret with a label included in the list
// will be selected.
func (st State) listSecretsBySecretLabels(
	ctx context.Context, tx *sqlair.TX, labels []string,
) ([]*coresecrets.SecretMetadata, error) {
	selectByLabels := func(query string, types, params []any) (newQuery string, newTypes, newParams []any) {
		type labelList []string
		return query + "\nWHERE vsm.label IN ($labelList[:])",
			append(types, labelList{}),
			append(params, labelList(labels))
	}
	return st.fetchSecrets(ctx, tx, selectByLabels)
}

type queryModifierFunc func(query string, types, params []any) (newQuery string, newTypes, newParams []any)

func (st State) fetchSecrets(ctx context.Context,
	tx *sqlair.TX,
	queryModifierFuncs ...queryModifierFunc,
) ([]*coresecrets.SecretMetadata, error) {
	// TODO(gfouillet): remove this helper function and shift the logic to the caller.
	query := `
WITH latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    GROUP BY sr.secret_id
)
SELECT
    vsm.secret_id AS &secretInfo.secret_id,
    &secretInfo.version,
    &secretInfo.description,
    &secretInfo.auto_prune,
    &secretInfo.latest_revision_checksum,
    &secretInfo.create_time,
    &secretInfo.update_time,
    &secretInfo.policy,
    &secretInfo.next_rotation_time,
    expire_time AS &secretInfo.latest_expire_time,
    vsm.revision AS &secretInfo.latest_revision,
    &secretOwner.owner_kind,
    &secretOwner.owner_name,
	&secretOwner.owner_uuid,
    &secretOwner.label
FROM v_secret_metadata AS vsm
JOIN latest_revision AS latest ON latest.secret_id = vsm.secret_id
                              AND latest.revision = vsm.revision`

	queryTypes := []any{
		secretInfo{},
		secretOwner{},
	}
	queryParams := []any{}
	var (
		dbSecrets      secretInfos
		dbSecretOwners []secretOwner
	)

	for _, update := range queryModifierFuncs {
		// Apply modifier to the query.
		query, queryTypes, queryParams = update(query, queryTypes, queryParams)
	}

	query += "\nORDER BY vsm.secret_id"

	queryStmt, err := st.Prepare(query, queryTypes...)
	if err != nil {
		st.logger.Tracef(ctx, "failed to prepare err: %v, query: \n%s", err, query)
		return nil, errors.Capture(err)
	}
	err = tx.Query(ctx, queryStmt, queryParams...).GetAll(&dbSecrets, &dbSecretOwners)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	return dbSecrets.toSecretMetadata(dbSecretOwners)
}

// ListCharmSecrets returns charm secrets owned by the specified applications and/or units.
// At least one owner must be specified.
func (st State) ListCharmSecrets(ctx context.Context,
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
) ([]*coresecrets.SecretMetadata, [][]*coresecrets.SecretRevisionMetadata, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	var (
		secrets        []*coresecrets.SecretMetadata
		revisionResult [][]*coresecrets.SecretRevisionMetadata
	)
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		secrets, err = st.listCharmSecrets(ctx, tx, appOwners, unitOwners)
		if err != nil {
			return errors.Errorf("querying charm secrets: %w", err)
		}
		revisionResult = make([][]*coresecrets.SecretRevisionMetadata, len(secrets))
		for i, secret := range secrets {
			secretRevisions, err := st.listSecretRevisions(ctx, tx, secret.URI, nil)
			if err != nil {
				return errors.Errorf("querying secret revisions for %q: %w", secret.URI.ID, err)
			}
			revisionResult[i] = secretRevisions
		}
		return nil
	}); err != nil {
		return nil, nil, errors.Capture(err)
	}

	return secrets, revisionResult, nil
}

func (st State) listCharmSecrets(
	ctx context.Context, tx *sqlair.TX,
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
) ([]*coresecrets.SecretMetadata, error) {
	if len(appOwners) == 0 && len(unitOwners) == 0 {
		return nil, errors.New("must supply at least one app owner or unit owner")
	}

	var secrets []*coresecrets.SecretMetadata
	if len(appOwners) > 0 {
		appSecrets, err := st.listApplicationSecrets(ctx, tx, appOwners)
		if err != nil {
			return nil, errors.Errorf("listing application secrets: %w", err)
		}
		secrets = append(secrets, appSecrets...)
	}
	if len(unitOwners) > 0 {
		unitSecrets, err := st.listUnitSecrets(ctx, tx, unitOwners)
		if err != nil {
			return nil, errors.Errorf("listing unit secrets: %w", err)
		}
		secrets = append(secrets, unitSecrets...)
	}
	slices.SortStableFunc(secrets, func(a, b *coresecrets.SecretMetadata) int {
		return strings.Compare(a.URI.ID, b.URI.ID)
	})
	return secrets, nil
}

// listApplicationSecrets returns the secrets owned by the named applications.
// The query must be kept in step with [State.listUnitSecrets].
func (st State) listApplicationSecrets(
	ctx context.Context, tx *sqlair.TX, appOwners domainsecret.ApplicationOwners,
) ([]*coresecrets.SecretMetadata, error) {
	// Limit the aggregate to the owned secrets, so that listing the secrets of
	// one application does not scan every revision in the model.
	const query = `
WITH owners AS (
    SELECT $ownerKind.application_owner_kind AS owner_kind,
           a.name AS owner_name,
           sao.label AS label,
           sao.secret_id AS secret_id
    FROM   secret_application_owner AS sao
           JOIN application AS a ON a.uuid = sao.application_uuid
    WHERE  a.name IN ($ApplicationOwners[:])
),
latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    WHERE    sr.secret_id IN (SELECT o.secret_id FROM owners AS o)
    GROUP BY sr.secret_id
)
SELECT sm.secret_id AS &secretInfo.secret_id,
       sm.version AS &secretInfo.version,
       sm.description AS &secretInfo.description,
       sm.auto_prune AS &secretInfo.auto_prune,
       rp.policy AS &secretInfo.policy,
       sro.next_rotation_time AS &secretInfo.next_rotation_time,
       sre.expire_time AS &secretInfo.latest_expire_time,
       sm.latest_revision_checksum AS &secretInfo.latest_revision_checksum,
       sm.create_time AS &secretInfo.create_time,
       sm.update_time AS &secretInfo.update_time,
       sr.revision AS &secretInfo.latest_revision,
       (so.owner_kind,
       so.owner_name,
       so.label) AS (&secretOwner.*)
FROM   secret_metadata AS sm
       JOIN owners AS so ON so.secret_id = sm.secret_id
       JOIN latest_revision AS latest ON latest.secret_id = sm.secret_id
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       LEFT JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
       LEFT JOIN secret_rotate_policy AS rp ON rp.id = sm.rotate_policy_id
       LEFT JOIN secret_rotation AS sro ON sro.secret_id = sm.secret_id
ORDER BY sm.secret_id`

	stmt, err := st.Prepare(query, secretInfo{}, secretOwner{}, ownerKindParam, appOwners)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		dbSecrets      secretInfos
		dbsecretOwners []secretOwner
	)
	err = tx.Query(ctx, stmt, ownerKindParam, appOwners).GetAll(&dbSecrets, &dbsecretOwners)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	return dbSecrets.toSecretMetadata(dbsecretOwners)
}

// listUnitSecrets returns the secrets owned by the named units. The query must
// be kept in step with [State.listApplicationSecrets].
func (st State) listUnitSecrets(
	ctx context.Context, tx *sqlair.TX, unitOwners domainsecret.UnitOwners,
) ([]*coresecrets.SecretMetadata, error) {
	// Limit the aggregate to the owned secrets, so that listing the secrets of
	// one unit does not scan every revision in the model.
	const query = `
WITH owners AS (
    SELECT $ownerKind.unit_owner_kind AS owner_kind,
           u.name AS owner_name,
           suo.label AS label,
           suo.secret_id AS secret_id
    FROM   secret_unit_owner AS suo
           JOIN unit AS u ON u.uuid = suo.unit_uuid
    WHERE  u.name IN ($UnitOwners[:])
),
latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    WHERE    sr.secret_id IN (SELECT o.secret_id FROM owners AS o)
    GROUP BY sr.secret_id
)
SELECT sm.secret_id AS &secretInfo.secret_id,
       sm.version AS &secretInfo.version,
       sm.description AS &secretInfo.description,
       sm.auto_prune AS &secretInfo.auto_prune,
       rp.policy AS &secretInfo.policy,
       sro.next_rotation_time AS &secretInfo.next_rotation_time,
       sre.expire_time AS &secretInfo.latest_expire_time,
       sm.latest_revision_checksum AS &secretInfo.latest_revision_checksum,
       sm.create_time AS &secretInfo.create_time,
       sm.update_time AS &secretInfo.update_time,
       sr.revision AS &secretInfo.latest_revision,
       (so.owner_kind,
       so.owner_name,
       so.label) AS (&secretOwner.*)
FROM   secret_metadata AS sm
       JOIN owners AS so ON so.secret_id = sm.secret_id
       JOIN latest_revision AS latest ON latest.secret_id = sm.secret_id
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       LEFT JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
       LEFT JOIN secret_rotate_policy AS rp ON rp.id = sm.rotate_policy_id
       LEFT JOIN secret_rotation AS sro ON sro.secret_id = sm.secret_id
ORDER BY sm.secret_id`

	stmt, err := st.Prepare(query, secretInfo{}, secretOwner{}, ownerKindParam, unitOwners)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		dbSecrets      secretInfos
		dbsecretOwners []secretOwner
	)
	err = tx.Query(ctx, stmt, ownerKindParam, unitOwners).GetAll(&dbSecrets, &dbsecretOwners)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	return dbSecrets.toSecretMetadata(dbsecretOwners)
}

// ListUserSecretsToDrain returns secret drain revision info for any user secrets.
func (st State) ListUserSecretsToDrain(ctx context.Context) ([]*coresecrets.SecretMetadataForDrain, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT sm.secret_id AS &secretID.id,
       svr.backend_uuid AS &secretExternalRevision.backend_uuid,
       svr.revision_id AS &secretExternalRevision.revision_id,
       rev.revision AS &secretExternalRevision.revision
FROM      secret_metadata sm
JOIN      secret_revision rev ON rev.secret_id = sm.secret_id
LEFT JOIN secret_value_ref svr ON svr.revision_uuid = rev.uuid
JOIN      secret_model_owner mso ON mso.secret_id = sm.secret_id`

	queryStmt, err := st.Prepare(query, secretID{}, secretExternalRevision{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		dbSecrets    secretIDs
		dbsecretRevs secretExternalRevisions
	)

	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, queryStmt).GetAll(&dbSecrets, &dbsecretRevs)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Capture(err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	return dbSecrets.toSecretMetadataForDrain(dbsecretRevs)
}

// ListCharmSecretsToDrain returns secret drain revision info for
// the secrets owned by the specified apps and units.
func (st State) ListCharmSecretsToDrain(
	ctx context.Context,
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
) ([]*coresecrets.SecretMetadataForDrain, error) {
	if len(appOwners) == 0 && len(unitOwners) == 0 {
		return nil, errors.New("must supply at least one app owner or unit owner")
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	appOwnedSelect := `
app_owned AS
    (SELECT secret_id
     FROM   secret_application_owner so
     JOIN   application ON application.uuid = so.application_uuid
     AND application.name IN ($ApplicationOwners[:]))`[1:]

	unitOwnedSelect := `
unit_owned AS
    (SELECT secret_id
     FROM   secret_unit_owner so
     JOIN   unit ON unit.uuid = so.unit_uuid
     AND unit.name IN ($UnitOwners[:]))`[1:]

	queryTypes := []any{
		secretID{},
		secretExternalRevision{},
	}

	var (
		preQueryParts []string
		ownerParts    []string
		queryParams   []any
	)
	if len(appOwners) > 0 {
		preQueryParts = append(preQueryParts, appOwnedSelect)
		ownerParts = append(ownerParts, "SELECT secret_id FROM app_owned")
		queryParams = append(queryParams, appOwners)
	}
	if len(unitOwners) > 0 {
		preQueryParts = append(preQueryParts, unitOwnedSelect)
		ownerParts = append(ownerParts, "SELECT secret_id FROM unit_owned")
		queryParams = append(queryParams, unitOwners)
	}
	queryParts := []string{strings.Join(preQueryParts, ",\n")}

	query := `
SELECT sm.secret_id AS &secretID.id,
       svr.backend_uuid AS &secretExternalRevision.backend_uuid,
       svr.revision_id AS &secretExternalRevision.revision_id,
       rev.revision AS &secretExternalRevision.revision
FROM      secret_metadata sm
JOIN      secret_revision rev ON rev.secret_id = sm.secret_id
LEFT JOIN secret_value_ref svr ON svr.revision_uuid = rev.uuid`[1:]

	queryParts = append(queryParts, query)

	ownerJoin := fmt.Sprintf(`
JOIN (
%s
) so ON so.secret_id = sm.secret_id
`[1:], strings.Join(ownerParts, "\nUNION\n"))

	queryParts = append(queryParts, ownerJoin)

	queryStmt, err := st.Prepare("WITH "+strings.Join(queryParts, "\n"), append(queryTypes, queryParams...)...)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		dbSecrets    secretIDs
		dbsecretRevs secretExternalRevisions
	)

	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, queryStmt, queryParams...).GetAll(&dbSecrets, &dbsecretRevs)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Capture(err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	return dbSecrets.toSecretMetadataForDrain(dbsecretRevs)
}

// GetUserSecretURIByLabel returns the URI for the user secret with the specified label,
// or an error satisfying [secreterrors.SecretNotFound] if there's no corresponding URI.
func (st State) GetUserSecretURIByLabel(ctx context.Context, label string) (*coresecrets.URI, error) {
	if label == "" {
		return nil, errors.Errorf("empty secret label %w", coreerrors.NotValid)
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT sm.secret_id AS &secretInfo.secret_id
FROM   secret_metadata sm
JOIN   secret_model_owner mso ON sm.secret_id = mso.secret_id
WHERE  mso.label = $M.label
	`
	arg := sqlair.M{"label": label}

	queryStmt, err := st.Prepare(query, secretInfo{}, arg)
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbSecrets secretInfos
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, queryStmt, arg).GetAll(&dbSecrets)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying secret URI for label %q: %w", label, err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	if len(dbSecrets) == 0 {
		return nil, errors.Errorf("secret with label %q not found", label).Add(secreterrors.SecretNotFound)
	}
	return coresecrets.ParseURI(dbSecrets[0].ID)
}

// GetURIByConsumerLabel looks up the secret URI using the label previously
// registered by the specified unit,returning an error satisfying
// [secreterrors.SecretNotFound] if there's no corresponding URI.
// If the unit does not exist, an error satisfying [applicationerrors.UnitNotFound]
// is returned.
func (st State) GetURIByConsumerLabel(ctx context.Context, label string, unitName coreunit.Name) (*coresecrets.URI, error) {
	if label == "" {
		return nil, errors.Errorf("empty secret label %w", coreerrors.NotValid)
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT secret_id AS &secretUnitConsumer.secret_id,
       source_model_uuid AS &secretUnitConsumer.source_model_uuid
FROM   secret_unit_consumer suc
WHERE  suc.label = $secretUnitConsumer.label
AND    suc.unit_uuid = $secretUnitConsumer.unit_uuid
`

	queryStmt, err := st.Prepare(query, secretUnitConsumer{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbConsumers []secretUnitConsumer
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		suc := secretUnitConsumer{Label: label}
		suc.UnitUUID, err = st.getUnitUUID(ctx, tx, unitName)
		if err != nil {
			return errors.Capture(err)
		}

		err := tx.Query(ctx, queryStmt, suc).GetAll(&dbConsumers)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying secret URI for label %q: %w", label, err)
		}
		return nil
	}); err != nil {
		return nil, errors.Capture(err)
	}

	if len(dbConsumers) == 0 {
		return nil, errors.Errorf(
			"secret with label %q for unit %q not found", label, unitName).Add(secreterrors.SecretNotFound)
	}
	uri, err := coresecrets.ParseURI(dbConsumers[0].SecretID)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return uri.WithSource(dbConsumers[0].SourceModelUUID), nil
}

func (st State) listSecretRevisions(
	ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI, revision *int,
) ([]*coresecrets.SecretRevisionMetadata, error) {
	query := `
SELECT (sr.*) AS (&secretRevision.*),
       (svr.*) AS (&secretValueRef.*),
       (sre.*) AS (&secretRevisionExpire.*)
FROM   secret_revision sr
       LEFT JOIN secret_revision_expire sre ON sre.revision_uuid = sr.uuid
       LEFT JOIN secret_value_ref svr ON svr.revision_uuid = sr.uuid
WHERE  secret_id = $secretRevision.secret_id
`
	want := secretRevision{SecretID: uri.ID}
	if revision != nil {
		query = query + "\nAND revision = $secretRevision.revision"
		want.Revision = *revision
	}
	query += "\nORDER BY sr.revision"

	queryStmt, err := st.Prepare(query, secretRevision{}, secretRevisionExpire{}, secretValueRef{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		dbSecretRevisions       secretRevisions
		dbSecretValueRefs       secretValueRefs
		dbSecretRevisionsExpire secretRevisionsExpire
	)
	err = tx.Query(ctx, queryStmt, want).GetAll(&dbSecretRevisions, &dbSecretValueRefs, &dbSecretRevisionsExpire)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Errorf("retrieving secret revisions for %q: %w", uri, err)
	}

	return dbSecretRevisions.toSecretRevisions(dbSecretValueRefs, dbSecretRevisionsExpire)
}

// GetSecretValue returns the contents - either data or value reference - of a
// given secret revision, returning an error satisfying
// [secreterrors.SecretRevisionNotFound] if the secret revision does not exist.
func (st State) GetSecretValue(
	ctx context.Context, uri *coresecrets.URI, revision int) (coresecrets.SecretData, *coresecrets.ValueRef, error,
) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	// We look for either content or a value reference, which ever is present.
	contentQuery := `
SELECT (*) AS (&secretContent.*)
FROM   secret_content sc
JOIN   secret_revision rev ON sc.revision_uuid = rev.uuid
WHERE  rev.secret_id = $secretRevision.secret_id
AND    rev.revision = $secretRevision.revision`

	contentQueryStmt, err := st.Prepare(contentQuery, secretContent{}, secretRevision{})
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	valueRefQuery := `
SELECT (*) AS (&secretValueRef.*)
FROM   secret_value_ref val
JOIN   secret_revision rev ON val.revision_uuid = rev.uuid
WHERE  rev.secret_id = $secretRevision.secret_id
AND    rev.revision = $secretRevision.revision`

	valueRefQueryStmt, err := st.Prepare(valueRefQuery, secretValueRef{}, secretRevision{})
	if err != nil {
		return nil, nil, errors.Capture(err)
	}

	want := secretRevision{SecretID: uri.ID, Revision: revision}

	var (
		dbSecretValues    secretValues
		dbSecretValueRefs []secretValueRef
	)
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, contentQueryStmt, want).GetAll(&dbSecretValues)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("retrieving secret value for %q revision %d: %w", uri, revision, err)
		}
		// Do we have content from the db?
		if len(dbSecretValues) > 0 {
			return nil
		}

		// No content, try a value reference.
		err = tx.Query(ctx, valueRefQueryStmt, want).GetAll(&dbSecretValueRefs)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		if err != nil {
			return errors.Errorf("retrieving secret value ref for %q revision %d: %w", uri, revision, err)
		}
		return nil
	}); err != nil {
		return nil, nil, errors.Errorf("querying secret value: %w", err)
	}

	// Compose and return any secret content from the db.
	if len(dbSecretValues) > 0 {
		content := dbSecretValues.toSecretData()
		return content, nil, nil
	}

	// Process any value reference.
	if len(dbSecretValueRefs) == 0 {
		return nil, nil, errors.Errorf(
			"secret value ref for %q revision %d not found", uri, revision).Add(secreterrors.SecretRevisionNotFound)
	}
	if len(dbSecretValueRefs) != 1 {
		return nil, nil, errors.Errorf(
			"unexpected secret value refs for %q revision %d: got %d values", uri, revision, len(dbSecretValues))

	}
	return nil, &coresecrets.ValueRef{
		BackendID:  dbSecretValueRefs[0].BackendUUID,
		RevisionID: dbSecretValueRefs[0].RevisionID,
	}, nil
}

// checkExistsIfLocal returns true of the secret is local to this model.
// It returns an error satisfying [secreterrors.SecretNotFound] if the
// specified secret URI is from this model and the secret it refers to
// does not exist in the model.
func (st State) checkExistsIfLocal(ctx context.Context, tx *sqlair.TX, uri *coresecrets.URI) (bool, error) {
	query := `
WITH local AS (
    SELECT 'local' AS is_local FROM secret_metadata sm
    WHERE  sm.secret_id = $secretRef.secret_id
    AND    ($secretRef.source_uuid = '' OR $secretRef.source_uuid = (SELECT uuid FROM model))
),
remote AS (
    SELECT 'remote' AS is_local FROM model
    WHERE $secretRef.source_uuid <> '' AND uuid <> $secretRef.source_uuid
)
SELECT is_local as &M.is_local
FROM (SELECT * FROM local UNION SELECT * FROM remote)`

	result := sqlair.M{}

	ref := secretRef{ID: uri.ID, SourceUUID: uri.SourceUUID}
	queryStmt, err := st.Prepare(query, ref, result)
	if err != nil {
		return false, errors.Capture(err)
	}
	err = tx.Query(ctx, queryStmt, ref).Get(&result)
	if err == nil {
		isLocal := result["is_local"]
		return isLocal == "local", nil
	}
	if errors.Is(err, sqlair.ErrNoRows) {
		return false, secreterrors.SecretNotFound
	}
	if err != nil {
		return false, errors.Errorf("looking up secret URI %q: %w", uri, err)
	}
	return false, nil
}

// GetSecretConsumer returns the secret consumer info for the specified unit
// and secret, along with the latest revision for the secret.
// If the unit does not exist, an error satisfying [applicationerrors.UnitNotFound] is
// returned.If the secret does not exist, an error satisfying
// [secreterrors.SecretNotFound] is returned.
// If there's not currently a consumer record for the secret, the latest
// revision is still returned,along with an error satisfying
// [secreterrors.SecretConsumerNotFound].
func (st State) GetSecretConsumer(
	ctx context.Context, uri *coresecrets.URI, unitName coreunit.Name,
) (*coresecrets.SecretConsumerMetadata, int, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, 0, errors.Capture(err)
	}

	query := `
SELECT suc.label AS &secretUnitConsumer.label,
       suc.current_revision AS &secretUnitConsumer.current_revision
FROM   secret_unit_consumer suc
WHERE  suc.secret_id = $secretUnitConsumer.secret_id
AND    suc.unit_uuid = $secretUnitConsumer.unit_uuid`

	queryStmt, err := st.Prepare(query, secretUnitConsumer{})
	if err != nil {
		return nil, 0, errors.Capture(err)
	}

	selectLatestLocalRevision := `
SELECT MAX(revision) AS &secretRef.revision
FROM   secret_revision rev
WHERE  rev.secret_id = $secretRef.secret_id`
	selectLatestLocalRevisionStmt, err := st.Prepare(selectLatestLocalRevision, secretRef{})
	if err != nil {
		return nil, 0, errors.Capture(err)
	}

	selectLatestRemoteRevision := `
SELECT 
    latest_revision AS &secretRef.revision,
	migrated AS &secretRef.migrated
FROM   secret_reference ref
WHERE  ref.secret_id = $secretRef.secret_id`
	selectLatestRemoteRevisionStmt, err := st.Prepare(selectLatestRemoteRevision, secretRef{})
	if err != nil {
		return nil, 0, errors.Capture(err)
	}

	var (
		dbSecretConsumers secretUnitConsumers
		latestRevision    int
		migrated          bool
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		isLocal, err := st.checkExistsIfLocal(ctx, tx, uri)
		if err != nil {
			return errors.Capture(err)
		}

		unitUUID, err := st.getUnitUUID(ctx, tx, unitName)
		if err != nil {
			return errors.Capture(err)
		}
		consumerLookup := secretUnitConsumer{
			SecretID: uri.ID,
			UnitUUID: unitUUID,
		}
		secretConsumers := secretUnitConsumers{}
		err = tx.Query(ctx, queryStmt, consumerLookup).GetAll(&secretConsumers)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying secret consumers: %w", err)
		}

		latest := secretRef{}
		latestRevisionStmt := selectLatestLocalRevisionStmt
		if !isLocal {
			latestRevisionStmt = selectLatestRemoteRevisionStmt
		}
		err = tx.Query(ctx, latestRevisionStmt, secretRef{ID: uri.ID}).Get(&latest)
		if errors.Is(err, sqlair.ErrNoRows) {
			// Only return secret not found for local secrets.
			// For remote secrets we may not yet know the latest revision.
			if isLocal {
				return secreterrors.SecretNotFound
			}
		} else if err != nil {
			return errors.Errorf("looking up latest revision for %q: %w", uri.ID, err)
		}
		dbSecretConsumers = secretConsumers
		latestRevision = latest.Revision
		migrated = latest.Migrated

		return nil
	})
	if err != nil {
		return nil, 0, errors.Capture(err)
	}
	if len(dbSecretConsumers) == 0 {
		return nil, latestRevision, errors.Errorf("secret consumer for %q and unit %q %w", uri.ID, unitName, secreterrors.SecretConsumerNotFound)
	}
	consumers := dbSecretConsumers.toSecretConsumers()
	consumers[0].Migrated = migrated
	return consumers[0], latestRevision, nil
}

// SaveSecretConsumer saves the consumer metadata for the given secret and unit.
// If the unit does not exist, an error satisfying [applicationerrors.UnitNotFound] is returned.
// If the secret does not exist, an error satisfying [secreterrors.SecretNotFound] is returned.
func (st State) SaveSecretConsumer(ctx context.Context, uri *coresecrets.URI, unitName coreunit.Name, md coresecrets.SecretConsumerMetadata) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	insertQuery := `
INSERT INTO secret_unit_consumer (*)
VALUES ($secretUnitConsumer.*)
ON CONFLICT(secret_id, unit_uuid) DO UPDATE SET
    label=excluded.label,
    current_revision=excluded.current_revision`

	insertStmt, err := st.Prepare(insertQuery, secretUnitConsumer{})
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		isLocal, err := st.checkExistsIfLocal(ctx, tx, uri)
		if err != nil {
			return errors.Capture(err)
		}
		if !isLocal {
			return secreterrors.SecretIsNotLocal
		}
		unitUUID, err := st.getUnitUUID(ctx, tx, unitName)
		if err != nil {
			return errors.Capture(err)
		}

		consumer := secretUnitConsumer{
			SecretID:        uri.ID,
			SourceModelUUID: uri.SourceUUID,
			Label:           md.Label,
			CurrentRevision: md.CurrentRevision,
			UnitUUID:        unitUUID,
		}
		if err := tx.Query(ctx, insertStmt, consumer).Run(); err != nil {
			return errors.Capture(err)
		}

		if err := st.markObsoleteRevisions(ctx, tx, uri); err != nil {
			return errors.Errorf("marking obsolete revisions for secret %q: %w", uri, err)
		}

		return nil
	})
	return errors.Capture(err)
}

// AllSecretConsumers loads all local secret consumers keyed by secret id.
func (st State) AllSecretConsumers(ctx context.Context) (map[string][]domainsecret.ConsumerInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT suc.secret_id AS &secretUnitConsumerInfo.secret_id,
       suc.label AS &secretUnitConsumerInfo.label,
       suc.current_revision AS &secretUnitConsumerInfo.current_revision,
       u.name AS &secretUnitConsumerInfo.unit_name
FROM   secret_unit_consumer suc
       JOIN secret_metadata sm ON sm.secret_id = suc.secret_id
       JOIN unit u ON u.uuid = suc.unit_uuid
`

	queryStmt, err := st.Prepare(query, secretUnitConsumerInfo{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbSecretConsumers secretUnitConsumerInfos
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, queryStmt).GetAll(&dbSecretConsumers)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying secret consumers: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	consumers := dbSecretConsumers.toSecretConsumersBySecret()
	return consumers, nil
}

// AllSecretRemoteConsumers loads all secret remote consumers keyed by secret id.
func (st State) AllSecretRemoteConsumers(ctx context.Context) (map[string][]domainsecret.ConsumerInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT suc.secret_id AS &secretUnitConsumerInfo.secret_id,
       suc.current_revision AS &secretUnitConsumerInfo.current_revision,
       suc.unit_name AS &secretUnitConsumerInfo.unit_name
FROM   secret_remote_unit_consumer suc
`

	queryStmt, err := st.Prepare(query, secretUnitConsumerInfo{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var dbSecretConsumers secretUnitConsumerInfos
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, queryStmt).GetAll(&dbSecretConsumers)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying secret remote consumers: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	consumers := dbSecretConsumers.toSecretConsumersBySecret()
	return consumers, nil
}

// AllRemoteSecrets returns consumer info for secrets stored in
// an external model.
func (st State) AllRemoteSecrets(ctx context.Context) ([]domainsecret.RemoteSecretInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	q := `
SELECT suc.secret_id AS &secretUnitConsumerInfo.secret_id,
       suc.source_model_uuid AS &secretUnitConsumerInfo.source_model_uuid,
       suc.label AS &secretUnitConsumerInfo.label,
       suc.current_revision AS &secretUnitConsumerInfo.current_revision,
       sr.latest_revision AS &secretUnitConsumerInfo.latest_revision,
       u.name AS &secretUnitConsumerInfo.unit_name
FROM   secret_unit_consumer suc
       JOIN unit u ON u.uuid = suc.unit_uuid
       JOIN secret_reference sr ON sr.secret_id = suc.secret_id
`

	stmt, err := st.Prepare(q, secretUnitConsumerInfo{})
	if err != nil {
		return nil, errors.Capture(err)
	}
	var dbSecretConsumers secretUnitConsumerInfos
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt).GetAll(&dbSecretConsumers)
		if errors.Is(err, sqlair.ErrNoRows) {
			// No secrets found.
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}

	secrets := dbSecretConsumers.toRemoteSecrets()
	return secrets, nil
}

// GetRegularRelationUUIDByEndpointIdentifiers gets the UUID of a regular
// relation specified by two endpoint identifiers.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if endpoints cannot be
//     found.
func (st State) GetRegularRelationUUIDByEndpointIdentifiers(
	ctx context.Context,
	endpoint1, endpoint2 corerelation.EndpointIdentifier,
) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	type endpointIdentifier1 endpointIdentifier
	type endpointIdentifier2 endpointIdentifier
	e1 := endpointIdentifier1{
		ApplicationName: endpoint1.ApplicationName,
		EndpointName:    endpoint1.EndpointName,
	}
	e2 := endpointIdentifier2{
		ApplicationName: endpoint2.ApplicationName,
		EndpointName:    endpoint2.EndpointName,
	}
	stmt, err := st.Prepare(`
SELECT &relationUUID.*
FROM   relation r
JOIN   v_relation_endpoint_identifier e1 ON r.uuid = e1.relation_uuid
JOIN   v_relation_endpoint_identifier e2 ON r.uuid = e2.relation_uuid
WHERE  e1.application_name = $endpointIdentifier1.application_name 
AND    e1.endpoint_name    = $endpointIdentifier1.endpoint_name
AND    e2.application_name = $endpointIdentifier2.application_name 
AND    e2.endpoint_name    = $endpointIdentifier2.endpoint_name
`, relationUUID{}, e1, e2)

	var uuids []relationUUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuids = nil
		err = tx.Query(ctx, stmt, e1, e2).GetAll(&uuids)
		if errors.Is(err, sqlair.ErrNoRows) {
			return relationerrors.RelationNotFound
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}

	if len(uuids) > 1 {
		return "", errors.Errorf("found multiple relations for endpoint pair")
	}
	return uuids[0].UUID, nil
}

// GetPeerRelationUUIDByEndpointIdentifiers gets the UUID of a peer
// relation specified by a single endpoint identifier.
//
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if endpoint cannot be
//     found.
//
// Note: this method is a near-verbatim copy of
// (*domain/relation/state.State).GetPeerRelationUUIDByEndpointIdentifiers.
// The query is duplicated here intentionally so that domain/secret remains
// self-contained at the state layer (each domain owns its own SQL).
// Keep this method in sync with the relation-state implementation if the
// underlying schema changes.
func (st State) GetPeerRelationUUIDByEndpointIdentifiers(
	ctx context.Context,
	endpoint corerelation.EndpointIdentifier,
) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	e := endpointIdentifier{
		ApplicationName: endpoint.ApplicationName,
		EndpointName:    endpoint.EndpointName,
	}

	stmt, err := st.Prepare(`
SELECT &relationUUIDAndRole.*
FROM   relation r
JOIN   v_relation_endpoint e ON r.uuid = e.relation_uuid
WHERE  e.application_name = $endpointIdentifier.application_name
AND    e.endpoint_name    = $endpointIdentifier.endpoint_name
`, relationUUIDAndRole{}, e)
	if err != nil {
		return "", errors.Capture(err)
	}

	var uuidAndRole []relationUUIDAndRole
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		uuidAndRole = nil
		err = tx.Query(ctx, stmt, e).GetAll(&uuidAndRole)
		if errors.Is(err, sqlair.ErrNoRows) {
			return relationerrors.RelationNotFound
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}

	if len(uuidAndRole) > 1 {
		return "", errors.Errorf(
			"found multiple relations for peer application %q endpoint %q",
			e.ApplicationName, e.EndpointName,
		)
	}

	// Verify that the role is peer. Endpoint names are unique per charm, so if
	// the role is not peer the application does not have a peer relation with
	// the specified endpoint name, so return RelationNotFound.
	if uuidAndRole[0].Role != string(charm.RolePeer) {
		return "", relationerrors.RelationNotFound
	}

	return uuidAndRole[0].UUID, nil
}

// GetRelationEndpoints returns relation endpoints for the given relation UUID.
// The following error types can be expected to be returned:
//   - [relationerrors.RelationNotFound] is returned if the relation UUID is not found.
func (st State) GetRelationEndpoints(ctx context.Context, relUUID string) ([]corerelation.EndpointIdentifier, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	id := relationUUID{UUID: relUUID}
	q, err := st.Prepare(`
SELECT &endpointIdentifier.*
FROM   v_relation_endpoint
WHERE  relation_uuid = $relationUUID.uuid
ORDER BY CASE role
    WHEN 'requirer' THEN 0
    WHEN 'provider' THEN 1
    ELSE 2
END
`, id, endpointIdentifier{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var endpoints []endpointIdentifier
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, q, id).GetAll(&endpoints)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("relation %q not found", relUUID).Add(relationerrors.RelationNotFound)
		} else if err != nil {
			return errors.Capture(err)
		}
		return errors.Capture(err)
	})

	if length := len(endpoints); length > 2 {
		return nil, errors.Errorf("internal error: expected 1 or 2 endpoints in relation, got %d", length)
	}

	var result []corerelation.EndpointIdentifier
	for _, e := range endpoints {
		result = append(result, corerelation.EndpointIdentifier{
			ApplicationName: e.ApplicationName,
			EndpointName:    e.EndpointName,
			Role:            charm.RelationRole(e.Role),
		})
	}
	return result, errors.Capture(err)
}

// GrantAccess grants access to the secret for the specified subject with the specified scope.
// It returns an error satisfying [secreterrors.SecretNotFound] if the secret is not found.
// If an attempt is made to change an existing permission's scope or subject type, an error
// satisfying [secreterrors.InvalidSecretPermissionChange] is returned.
func (st State) GrantAccess(ctx context.Context, uri *coresecrets.URI, params domainsecret.GrantParams) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	checkInvariantQuery := `
SELECT sp.secret_id AS &secretID.id
FROM   secret_permission sp
WHERE  sp.secret_id = $secretPermission.secret_id
AND    sp.subject_uuid = $secretPermission.subject_uuid
AND    (sp.subject_type_id <> $secretPermission.subject_type_id
        OR sp.scope_uuid <> $secretPermission.scope_uuid
        OR sp.scope_type_id <> $secretPermission.scope_type_id)`

	checkInvariantStmt, err := st.Prepare(checkInvariantQuery, secretPermission{}, secretID{})
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		perm := secretPermission{
			SecretID: uri.ID,
			RoleID:   params.RoleID,
		}
		if isLocal, err := st.checkExistsIfLocal(ctx, tx, uri); err != nil {
			return errors.Capture(err)
		} else if !isLocal {
			// Should never happen.
			return secreterrors.SecretIsNotLocal
		}

		if err := st.checkSubjectUUIDExists(ctx, tx, params.SubjectUUID, params.SubjectTypeID); err != nil {
			return errors.Capture(err)
		}
		if err := st.checkScopeUUIDExists(ctx, tx, params.ScopeUUID, params.ScopeTypeID); err != nil {
			return errors.Capture(err)
		}

		perm.SubjectTypeID = params.SubjectTypeID
		perm.SubjectUUID = params.SubjectUUID
		perm.ScopeTypeID = params.ScopeTypeID
		perm.ScopeUUID = params.ScopeUUID

		// Check that the access scope or subject type is not changing.
		id := secretID{}
		err = tx.Query(ctx, checkInvariantStmt, perm).Get(&id)
		if err == nil {
			// Should never happen.
			return secreterrors.InvalidSecretPermissionChange
		} else if !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("checking duplicate permission record for secret %q: %w", uri, err)
		}

		return st.grantAccess(ctx, tx, perm)
	})
	return errors.Capture(err)
}

// NamespaceForWatchSecretMetadata returns namespace identifier for
// secret metadata watcher.
func (st State) NamespaceForWatchSecretMetadata() string {
	return "secret_metadata"
}

// NamespaceForWatchSecretRevisionObsolete returns namespace identifier for
// obsolete secret revision watcher.
func (st State) NamespaceForWatchSecretRevisionObsolete() string {
	return "secret_revision_obsolete"
}

const (
	selectUnitUUID        = `SELECT uuid AS &entityRef.uuid FROM unit WHERE uuid=$entityRef.uuid`
	selectApplicationUUID = `SELECT uuid AS &entityRef.uuid FROM application WHERE uuid=$entityRef.uuid`
	selectRelationUUID    = `SELECT uuid AS &entityRef.uuid FROM relation WHERE uuid=$entityRef.uuid`
	selectModelUUID       = `SELECT uuid AS &entityRef.uuid FROM model WHERE uuid=$entityRef.uuid`
)

func (st State) checkSubjectUUIDExists(
	ctx context.Context, tx *sqlair.TX, subjectUUID string, subjectTypeID domainsecret.GrantSubjectType,
) error {
	var (
		selectSubjectUUID        string
		selectSubjectQueryParams = []any{entityRef{UUID: subjectUUID}}
		subjectNotFoundError     error
	)
	switch subjectTypeID {
	case domainsecret.SubjectUnit:
		selectSubjectUUID = selectUnitUUID
		subjectNotFoundError = applicationerrors.UnitNotFound
	case domainsecret.SubjectApplication:
		selectSubjectUUID = selectApplicationUUID
		subjectNotFoundError = applicationerrors.ApplicationNotFound
	case domainsecret.SubjectModel:
		selectSubjectUUID = selectModelUUID
		subjectNotFoundError = modelerrors.NotFound
	}
	selectSubjectUUIDStmt, err := st.Prepare(selectSubjectUUID, selectSubjectQueryParams...)
	if err != nil {
		return errors.Capture(err)
	}
	result := entityRef{}
	err = tx.Query(ctx, selectSubjectUUIDStmt, selectSubjectQueryParams...).Get(&result)
	if err == nil {
		return nil
	}
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("%s %q not found", subjectTypeID, subjectUUID).Add(subjectNotFoundError)
	}

	subject := subjectUUID
	if subjectTypeID == domainsecret.SubjectModel {
		subject = "model"
	}
	return errors.Errorf("looking up secret grant subject UUID for %q: %w", subject, err)
}

func (st State) checkScopeUUIDExists(
	ctx context.Context, tx *sqlair.TX, scopeUUID string, scopeTypeID domainsecret.GrantScopeType,
) error {
	var (
		selectScopeUUID        string
		selectScopeQueryParams = []any{entityRef{UUID: scopeUUID}}
		scopeNotFoundError     error
	)
	switch scopeTypeID {
	case domainsecret.ScopeUnit:
		selectScopeUUID = selectUnitUUID
		scopeNotFoundError = applicationerrors.UnitNotFound
	case domainsecret.ScopeApplication:
		selectScopeUUID = selectApplicationUUID
		scopeNotFoundError = applicationerrors.ApplicationNotFound
	case domainsecret.ScopeModel:
		selectScopeUUID = selectModelUUID
		scopeNotFoundError = modelerrors.NotFound
	case domainsecret.ScopeRelation:
		selectScopeUUID = selectRelationUUID
		scopeNotFoundError = relationerrors.RelationNotFound
	}
	selectScopeUUIDStmt, err := st.Prepare(selectScopeUUID, selectScopeQueryParams...)
	if err != nil {
		return errors.Capture(err)
	}

	result := entityRef{}
	err = tx.Query(ctx, selectScopeUUIDStmt, selectScopeQueryParams...).Get(&result)
	if err == nil {
		return nil
	}
	if errors.Is(err, sqlair.ErrNoRows) {
		return errors.Errorf("%s %q not found", scopeTypeID, scopeUUID).Add(scopeNotFoundError)
	} else {
		scope := scopeUUID
		if scopeTypeID == domainsecret.ScopeModel {
			scope = "model"
		}
		return errors.Errorf("looking up secret grant scope UUID for %q: %w", scope, err)
	}
}

func (st State) grantAccess(ctx context.Context, tx *sqlair.TX, perm secretPermission) error {
	insertQuery := `
INSERT INTO secret_permission (*)
VALUES ($secretPermission.*)
ON CONFLICT(secret_id, subject_uuid) DO UPDATE SET
    role_id=excluded.role_id,
    -- These are needed to fire the immutable trigger.
    subject_type_id=excluded.subject_type_id,
    scope_type_id=excluded.scope_type_id,
    scope_uuid=excluded.scope_uuid`

	insertStmt, err := st.Prepare(insertQuery, secretPermission{})
	if err != nil {
		return errors.Capture(err)
	}

	if err := tx.Query(ctx, insertStmt, perm).Run(); err != nil {
		return errors.Capture(err)
	}
	return nil

}

// RevokeAccess revokes access to the secret for the specified subject.
// It returns an error satisfying [secreterrors.SecretNotFound] if the
// secret is not found.
func (st State) RevokeAccess(ctx context.Context, uri *coresecrets.URI, params domainsecret.RevokeParams) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	deleteQuery := `
DELETE FROM secret_permission
WHERE  secret_id = $secretPermission.secret_id
AND    subject_type_id = $secretPermission.subject_type_id
AND    subject_uuid = $secretPermission.subject_uuid`

	deleteStmt, err := st.Prepare(deleteQuery, secretPermission{})
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if isLocal, err := st.checkExistsIfLocal(ctx, tx, uri); err != nil {
			return errors.Capture(err)
		} else if !isLocal {
			// Should never happen.
			return secreterrors.SecretIsNotLocal
		}

		if err := st.checkSubjectUUIDExists(ctx, tx, params.SubjectUUID, params.SubjectTypeID); err != nil {
			return errors.Capture(err)
		}
		permissionToDelete := secretPermission{
			SecretID:      uri.ID,
			SubjectTypeID: params.SubjectTypeID,
			SubjectUUID:   params.SubjectUUID,
		}
		err = tx.Query(ctx, deleteStmt, permissionToDelete).Run()
		if err != nil {
			return errors.Errorf("deleting secret grant for %q on %q: %w", params.SubjectUUID, uri, err)
		}
		return nil
	})
	return errors.Capture(err)
}

// GetSecretAccess returns the access to the secret for the specified accessor.
// It returns an error satisfying [secreterrors.SecretNotFound]
// if the secret is not found.
func (st State) GetSecretAccess(
	ctx context.Context, uri *coresecrets.URI, params domainsecret.AccessParams,
) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	query := `
SELECT sr.role AS &secretRole.role
FROM   v_secret_permission sp
JOIN   secret_role sr ON sr.id = sp.role_id
WHERE  secret_id = $secretAccessor.secret_id
AND    subject_type_id = $secretAccessor.subject_type_id
AND    subject_id = $secretAccessor.subject_id`

	access := secretAccessor{
		SecretID:      uri.ID,
		SubjectTypeID: params.SubjectTypeID,
		SubjectID:     params.SubjectID,
	}
	selectRoleStmt, err := st.Prepare(query, access, secretRole{})
	if err != nil {
		return "", errors.Capture(err)
	}

	var result secretRole
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if isLocal, err := st.checkExistsIfLocal(ctx, tx, uri); err != nil {
			return errors.Capture(err)
		} else if !isLocal {
			// Should never happen.
			return secreterrors.SecretIsNotLocal
		}
		err = tx.Query(ctx, selectRoleStmt, access).Get(&result)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("looking up secret grant for %q on %q: %w", params.SubjectID, uri, err)
		}
		return nil
	})
	return result.Role, errors.Capture(err)
}

// GetSecretGrants returns the subjects which have the specified access to the secret.
// It returns an error satisfying [secreterrors.SecretNotFound] if the secret is not found.
func (st State) GetSecretGrants(
	ctx context.Context, uri *coresecrets.URI, role coresecrets.SecretRole,
) ([]domainsecret.GrantDetails, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT (sp.*) AS (&secretAccessor.*),
       (sp.*) AS (&secretAccessScope.*)
FROM   v_secret_permission sp
WHERE  secret_id = $secretID.id
AND    role_id = $secretAccessor.role_id
-- exclude remote applications
AND    NOT EXISTS (
         SELECT 1
         FROM   application_remote_consumer arc
         WHERE  arc.offer_connection_uuid = sp.subject_uuid
       )
`
	selectStmt, err := st.Prepare(query, secretID{}, secretAccessor{}, secretAccessScope{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	secretIDParam := secretID{
		ID: uri.ID,
	}
	secretRole := secretAccessor{
		RoleID: domainsecret.MarshallRole(role),
	}

	var (
		accessors    secretAccessors
		accessScopes secretAccessScopes
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if isLocal, err := st.checkExistsIfLocal(ctx, tx, uri); err != nil {
			return errors.Capture(err)
		} else if !isLocal {
			// Should never happen.
			return secreterrors.SecretIsNotLocal
		}
		err = tx.Query(ctx, selectStmt, secretIDParam, secretRole).GetAll(&accessors, &accessScopes)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		if err != nil {
			return errors.Errorf("looking up secret grants for %q: %w", uri, err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return accessors.toSecretGrants(accessScopes)
}

// AllSecretGrants returns access details for all local secrets, keyed on secret id.
func (st State) AllSecretGrants(ctx context.Context) (map[string][]domainsecret.GrantDetails, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT (sp.*) AS (&secretAccessor.*),
       (sp.*) AS (&secretAccessScope.*)
FROM   v_secret_permission sp
`

	selectStmt, err := st.Prepare(query, secretAccessor{}, secretAccessScope{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var (
		accessors    secretAccessors
		accessScopes secretAccessScopes
	)
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, selectStmt).GetAll(&accessors, &accessScopes)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		if err != nil {
			return errors.Errorf("looking up secret grants: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return accessors.toSecretGrantsBySecret(accessScopes)
}

type (
	units         []string
	applications  []string
	models        []string
	roles         []int
	revisionUUIDs []string
)

// ListGrantedSecretsForBackend returns the secret revision info for any
// secrets from the specified backend for which the specified consumers
// have been granted any of the specified roles.
func (st State) ListGrantedSecretsForBackend(
	ctx context.Context, backendID string, accessors []domainsecret.AccessParams, roleIDs []domainsecret.Role,
) ([]*coresecrets.SecretRevisionRef, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT (sm.secret_id) AS (&secretInfo.*),
       (svr.*) AS (&secretValueRef.*)
FROM   secret_metadata sm
JOIN   secret_revision rev ON rev.secret_id = sm.secret_id
JOIN   secret_value_ref svr ON svr.revision_uuid = rev.uuid
JOIN   secret_permission sp ON sp.secret_id = sm.secret_id
LEFT JOIN unit suu ON sp.subject_uuid = suu.uuid AND sp.subject_type_id = $secretAccessorType.unit_type_id
LEFT JOIN application sua ON sp.subject_uuid = sua.uuid AND sp.subject_type_id = $secretAccessorType.app_type_id
WHERE  sp.role_id IN ($roles[:])
AND    svr.backend_uuid = $secretBackendID.id
AND    (sp.subject_type_id = $secretAccessorType.unit_type_id AND suu.name IN ($units[:])
        OR sp.subject_type_id = $secretAccessorType.app_type_id AND sua.name IN ($applications[:])
        OR sp.subject_type_id = $secretAccessorType.model_type_id AND sp.subject_uuid IN ($models[:])
       )`

	appAccessors, unitAccessors, modelAccessors := splitAccessorsBySubjectType(accessors)

	queryParams := []any{
		appAccessors,
		unitAccessors,
		modelAccessors,
		secretAccessorTypeParam,
		secretRolesFromDomain(roleIDs),
		secretBackendID{ID: backendID},
	}

	queryStmt, err := st.Prepare(query, append(queryParams, secretInfo{}, secretValueRef{})...)
	if err != nil {
		return nil, errors.Capture(err)
	}

	return runGrantedSecretsQuery(ctx, db, queryStmt, queryParams)
}

// ListGrantedSecretsForDrain returns the secret revision info for any
// secrets for which the specified consumers have been granted any of the
// specified roles, regardless of which backend holds them. This is used
// when preparing access for a drain worker: the secrets being moved still
// live in the old backend (internal or another external one), so the
// accessor must be granted access to them on the target backend before they
// are moved.
func (st State) ListGrantedSecretsForDrain(
	ctx context.Context, accessors []domainsecret.AccessParams, roleIDs []domainsecret.Role,
) ([]*coresecrets.SecretRevisionRef, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	query := `
SELECT (sm.secret_id) AS (&secretInfo.*),
       (svr.*) AS (&secretValueRef.*)
FROM   secret_metadata sm
JOIN   secret_revision rev ON rev.secret_id = sm.secret_id
LEFT JOIN secret_value_ref svr ON svr.revision_uuid = rev.uuid
JOIN   secret_permission sp ON sp.secret_id = sm.secret_id
LEFT JOIN unit suu ON sp.subject_uuid = suu.uuid AND sp.subject_type_id = $secretAccessorType.unit_type_id
LEFT JOIN application sua ON sp.subject_uuid = sua.uuid AND sp.subject_type_id = $secretAccessorType.app_type_id
WHERE  sp.role_id IN ($roles[:])
AND    (sp.subject_type_id = $secretAccessorType.unit_type_id AND suu.name IN ($units[:])
        OR sp.subject_type_id = $secretAccessorType.app_type_id AND sua.name IN ($applications[:])
        OR sp.subject_type_id = $secretAccessorType.model_type_id AND sp.subject_uuid IN ($models[:])
       )`

	appAccessors, unitAccessors, modelAccessors := splitAccessorsBySubjectType(accessors)

	queryParams := []any{
		appAccessors,
		unitAccessors,
		modelAccessors,
		secretAccessorTypeParam,
		secretRolesFromDomain(roleIDs),
	}

	queryStmt, err := st.Prepare(query, append(queryParams, secretInfo{}, secretValueRef{})...)
	if err != nil {
		return nil, errors.Capture(err)
	}

	return runGrantedSecretsQuery(ctx, db, queryStmt, queryParams)
}

// splitAccessorsBySubjectType splits the given access params into the
// per-subject-type slices used to build the accessor predicate shared by
// ListGrantedSecretsForBackend and ListGrantedSecretsForDrain.
func splitAccessorsBySubjectType(accessors []domainsecret.AccessParams) (applications, units, models) {
	// Ideally we'd use IN tuple but sqlair doesn't support that.
	var (
		appAccessors   applications
		unitAccessors  units
		modelAccessors models
	)
	for _, a := range accessors {
		switch a.SubjectTypeID {
		case domainsecret.SubjectUnit:
			unitAccessors = append(unitAccessors, a.SubjectID)
		case domainsecret.SubjectApplication:
			appAccessors = append(appAccessors, a.SubjectID)
		case domainsecret.SubjectModel:
			modelAccessors = append(modelAccessors, a.SubjectID)
		default:
			continue
		}
	}
	return appAccessors, unitAccessors, modelAccessors
}

// secretRolesFromDomain converts domain role IDs into the roles type used by
// ListGrantedSecretsForBackend and ListGrantedSecretsForDrain.
func secretRolesFromDomain(roleIDs []domainsecret.Role) roles {
	secretRoles := make(roles, len(roleIDs))
	for i, r := range roleIDs {
		secretRoles[i] = int(r)
	}
	return secretRoles
}

// runGrantedSecretsQuery executes the given prepared statement and returns
// the matching secret revision references. Shared by
// ListGrantedSecretsForBackend and ListGrantedSecretsForDrain, which differ
// only in the query text and parameters used to build queryStmt.
func runGrantedSecretsQuery(
	ctx context.Context, db domain.TxnRunner, queryStmt *sqlair.Statement, queryParams []any,
) ([]*coresecrets.SecretRevisionRef, error) {
	var revisionResult []*coresecrets.SecretRevisionRef
	if err := db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var err error
		var (
			dbSecrets   secretInfos
			dbValueRefs secretValueRefs
		)
		err = tx.Query(ctx, queryStmt, queryParams...).GetAll(&dbSecrets, &dbValueRefs)
		if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("querying accessible secrets: %w", err)
		}
		revisionResult, err = dbSecrets.toSecretRevisionRef(dbValueRefs)
		return errors.Capture(err)
	}); err != nil {
		return nil, errors.Capture(err)
	}
	return revisionResult, nil
}

// GetSecretRevisionUUID returns the revision UUID for the specified secret URI and revision,
// or an error satisfying [secreterrors.SecretRevisionNotFound] if the revision is not found.
func (st State) GetSecretRevisionUUID(ctx context.Context, uri *coresecrets.URI, revision int) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	secretRev := secretRevision{
		SecretID: uri.ID,
		Revision: revision,
	}
	stmt, err := st.Prepare(`
SELECT uuid AS &secretRevision.uuid
FROM   secret_revision
WHERE  secret_id = $secretRevision.secret_id
    AND    revision = $secretRevision.revision`, secretRev)
	if err != nil {
		return "", errors.Capture(err)
	}
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, secretRev).Get(&secretRev)
		if errors.Is(err, sqlair.ErrNoRows) {
			return errors.Errorf("%w: %s/%d", secreterrors.SecretRevisionNotFound, uri, revision)
		}
		return errors.Capture(err)
	})
	if err != nil {
		return "", errors.Capture(err)
	}
	return secretRev.UUID, nil
}

type dbrevisionUUIDs []revisionUUID

// InitialWatchStatementForConsumedSecretsChange returns the initial watch
// statement and the table name for watching consumed secrets. The initial
// query returns the UUID of the latest revision of each secret for which
// the unit is behind that revision.
func (st State) InitialWatchStatementForConsumedSecretsChange(unitName coreunit.Name) (string, eventsource.NamespaceQuery) {
	queryFunc := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		// Select the revision UUID explicitly instead of relying on SQLite's
		// choice of ungrouped columns alongside MAX.
		q := `
WITH latest_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
    GROUP BY sr.secret_id
)
SELECT sr.uuid AS &revisionUUID.uuid
FROM   secret_unit_consumer AS suc
JOIN   unit AS u ON u.uuid = suc.unit_uuid
JOIN   latest_revision AS latest ON latest.secret_id = suc.secret_id
JOIN   secret_revision AS sr ON sr.secret_id = latest.secret_id
                           AND sr.revision = latest.revision
WHERE  u.name = $unit.name
AND    suc.current_revision < sr.revision`

		queryParams := []any{
			unit{Name: unitName},
		}

		stmt, err := st.Prepare(q, append(queryParams, revisionUUID{})...)
		if err != nil {
			return nil, errors.Capture(err)
		}

		var revUUIDs dbrevisionUUIDs
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			err := tx.Query(ctx, stmt, queryParams...).GetAll(&revUUIDs)
			if errors.Is(err, sqlair.ErrNoRows) {
				// No consumed secrets found.
				return nil
			}
			return errors.Capture(err)
		})
		if err != nil {
			return nil, errors.Capture(err)
		}

		result := make([]string, len(revUUIDs))
		for i, rev := range revUUIDs {
			result[i] = rev.UUID
		}
		return result, nil
	}
	return "secret_revision", queryFunc
}

// GetConsumedSecretURIsWithChanges returns the URIs of the secrets
// consumed by the specified unit that has new revisions. If revision UUIDs
// are specified, only those revisions are considered.
func (st State) GetConsumedSecretURIsWithChanges(
	ctx context.Context, unitName coreunit.Name, revisionIDs ...string,
) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	q := `
SELECT DISTINCT suc.secret_id AS &secretUnitConsumer.secret_id
FROM   secret_unit_consumer AS suc
JOIN   unit AS u ON u.uuid = suc.unit_uuid
JOIN   secret_revision AS sr ON sr.secret_id = suc.secret_id
WHERE  u.name = $unit.name
AND    suc.current_revision < sr.revision`

	queryParams := []any{
		unit{Name: unitName},
	}

	if len(revisionIDs) > 0 {
		queryParams = append(queryParams, revisionUUIDs(revisionIDs))
		q += `
AND    sr.uuid IN ($revisionUUIDs[:])`
	}

	stmt, err := st.Prepare(q, append(queryParams, secretUnitConsumer{})...)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var dbConsumers secretUnitConsumers
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, queryParams...).GetAll(&dbConsumers)
		if errors.Is(err, sqlair.ErrNoRows) {
			// No consumed secrets found.
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}

	secretURIs := make([]string, len(dbConsumers))
	for i, consumer := range dbConsumers {
		uri, err := coresecrets.ParseURI(consumer.SecretID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		secretURIs[i] = uri.String()
	}
	return secretURIs, nil
}

// InitialWatchStatementForConsumedRemoteSecretsChange returns the initial
// watch statement and the table name for watching consumed secrets hosted
// in a different model.
func (st State) InitialWatchStatementForConsumedRemoteSecretsChange(unitName coreunit.Name) (string, eventsource.NamespaceQuery) {
	queryFunc := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		q := `
SELECT   sr.secret_id AS &secretID.id
FROM     secret_unit_consumer suc
JOIN     unit u ON u.uuid = suc.unit_uuid
JOIN     secret_reference sr ON sr.secret_id = suc.secret_id
WHERE    u.name = $unit.name AND
         suc.current_revision < sr.latest_revision`

		input := unit{Name: unitName}

		stmt, err := st.Prepare(q, input, secretID{})
		if err != nil {
			return nil, errors.Capture(err)
		}
		var referenceIDs []secretID
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			err := tx.Query(ctx, stmt, input).GetAll(&referenceIDs)
			if errors.Is(err, sqlair.ErrNoRows) {
				// No consumed remote secrets found.
				return nil
			}
			return errors.Capture(err)
		})
		if err != nil {
			return nil, errors.Capture(err)
		}

		result := make([]string, len(referenceIDs))
		for i, rev := range referenceIDs {
			result[i] = rev.ID
		}
		return result, nil
	}
	return "secret_reference", queryFunc
}

// GetConsumedRemoteSecretURIsWithChanges returns the URIs of the secrets
// consumed by the specified unit that have new revisions and are hosted
// on a different model.
func (st State) GetConsumedRemoteSecretURIsWithChanges(
	ctx context.Context, unitName coreunit.Name, secretIDs ...string,
) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	u := unit{Name: unitName}
	s := dbSecretIDs(secretIDs)

	q := `
SELECT suc.secret_id AS &secretUnitConsumer.secret_id,
       suc.source_model_uuid AS &secretUnitConsumer.source_model_uuid
FROM   secret_unit_consumer suc
JOIN   unit u ON u.uuid = suc.unit_uuid
JOIN   secret_reference sr ON sr.secret_id = suc.secret_id
WHERE  u.name = $unit.name AND
       sr.secret_id IN ($dbSecretIDs[:]) AND
       suc.current_revision < sr.latest_revision`
	stmt, err := st.Prepare(q, u, s, secretUnitConsumer{})
	if err != nil {
		return nil, errors.Capture(err)
	}
	var consumers secretUnitConsumers
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, u, s).GetAll(&consumers)
		if errors.Is(err, sqlair.ErrNoRows) {
			// No consumed secrets found.
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}

	secretURIs := make([]string, len(consumers))
	for i, consumer := range consumers {
		uri, err := coresecrets.ParseURI(consumer.SecretID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		uri.SourceUUID = consumer.SourceModelUUID
		secretURIs[i] = uri.String()
	}
	return secretURIs, nil
}

type dbSecretIDs []string

// InitialWatchStatementForObsoleteRevision returns the initial watch statement
// and the table name for watching obsolete revisions.
func (st State) InitialWatchStatementForObsoleteRevision(
	appOwnerUUIDs domainsecret.ApplicationOwners, unitOwnerUUIDs domainsecret.UnitOwners,
) (string, eventsource.NamespaceQuery) {
	queryFunc := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		db, err := st.DB(ctx)
		if err != nil {
			return nil, errors.Capture(err)
		}

		q := `
SELECT    sr.secret_id AS &secretRevision.secret_id,
          sr.revision AS &secretRevision.revision,
          sro.revision_uuid AS &secretRevision.uuid
FROM      secret_revision_obsolete sro
JOIN      secret_revision sr ON sr.uuid = sro.revision_uuid
LEFT JOIN secret_application_owner sao ON sr.secret_id = sao.secret_id
LEFT JOIN secret_unit_owner suo ON sr.secret_id = suo.secret_id
WHERE     sro.obsolete = true AND
          (
            sao.application_uuid IN ($ApplicationOwners[:]) OR
            suo.unit_uuid IN ($UnitOwners[:])
          )
`
		stmt, err := st.Prepare(q, appOwnerUUIDs, unitOwnerUUIDs, secretRevision{})
		if err != nil {
			return nil, errors.Capture(err)
		}

		var revisions []secretRevision
		err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			err := tx.Query(
				ctx, stmt, appOwnerUUIDs, unitOwnerUUIDs,
			).GetAll(&revisions)
			if errors.Is(err, sqlair.ErrNoRows) {
				// It's ok, the revisions probably have already been pruned.
				return nil
			}
			return errors.Capture(err)
		})
		if err != nil {
			return nil, errors.Capture(err)
		}

		if len(revisions) == 0 {
			return nil, nil
		}

		result := make([]string, 0, len(revisions))
		for _, rev := range revisions {
			result = append(result, getRevisionID(rev.SecretID, rev.Revision))
		}
		return result, nil
	}
	return "secret_revision_obsolete", queryFunc
}

// GetRevisionIDsForObsolete filters the revision IDs that are obsolete and
// owned by the specified owners. RevisionUUIDs must be specified. Either
// appOwners or unitOwners must be specified. It returns a list of obsolete
// revision IDs.
func (st State) GetRevisionIDsForObsolete(
	ctx context.Context,
	appOwnerUUIDs domainsecret.ApplicationOwners,
	unitOwnerUUIDs domainsecret.UnitOwners,
	revUUIDs []string,
) ([]string, error) {
	if len(revUUIDs) == 0 {
		return nil, nil
	}
	if len(appOwnerUUIDs) == 0 &&
		len(unitOwnerUUIDs) == 0 {
		return nil, nil
	}
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	rUUIDs := revisionUUIDs(revUUIDs)
	q := `
SELECT    sr.secret_id AS &secretRevision.secret_id,
          sr.revision AS &secretRevision.revision,
          sro.revision_uuid AS &secretRevision.uuid
FROM      secret_revision_obsolete sro
JOIN      secret_revision sr ON sr.uuid = sro.revision_uuid
LEFT JOIN secret_application_owner sao ON sr.secret_id = sao.secret_id
LEFT JOIN secret_unit_owner suo ON sr.secret_id = suo.secret_id
WHERE     sro.obsolete = true AND
          sr.uuid IN ($revisionUUIDs[:]) AND
          (
            sao.application_uuid IN ($ApplicationOwners[:]) OR
            suo.unit_uuid IN ($UnitOwners[:])
          )
`
	stmt, err := st.Prepare(q, appOwnerUUIDs, unitOwnerUUIDs, rUUIDs, secretRevision{})
	if err != nil {
		return nil, errors.Capture(err)
	}

	var revisions []secretRevision
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(
			ctx, stmt, appOwnerUUIDs, unitOwnerUUIDs, rUUIDs,
		).GetAll(&revisions)
		if errors.Is(err, sqlair.ErrNoRows) {
			// It's ok, the revisions probably have already been pruned.
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}

	if len(revisions) == 0 {
		return nil, nil
	}

	result := make([]string, 0, len(revisions))
	for _, rev := range revisions {
		result = append(result, getRevisionID(rev.SecretID, rev.Revision))
	}
	return result, nil
}

// SecretRotated updates the next rotation time for the specified secret.
func (st State) SecretRotated(ctx context.Context, uri *coresecrets.URI, next time.Time) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := st.upsertSecretNextRotateTime(ctx, tx, uri, next)
		return errors.Capture(err)
	})
	return errors.Capture(err)
}

func (st State) getSecretsRotationChanges(
	ctx context.Context, runner domain.TxnRunner,
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
	secretIDs ...string,
) ([]domainsecret.RotationInfo, error) {
	if len(secretIDs) == 0 && len(appOwners) == 0 && len(unitOwners) == 0 {
		return nil, nil
	}

	q := `
SELECT
       sro.secret_id AS &secretRotationChange.secret_id,
       sro.next_rotation_time AS &secretRotationChange.next_rotation_time,
       MAX(sr.revision) AS &secretRotationChange.revision
FROM   secret_rotation sro
JOIN   secret_revision sr ON sr.secret_id = sro.secret_id`

	var queryParams []any
	var joins []string
	conditions := []string{}
	if len(secretIDs) > 0 {
		queryParams = append(queryParams, dbSecretIDs(secretIDs))
		conditions = append(conditions, "sro.secret_id IN ($dbSecretIDs[:])")
	}
	if len(appOwners) > 0 && len(unitOwners) > 0 {
		queryParams = append(queryParams, appOwners, unitOwners)
		joins = append(joins, `
        LEFT JOIN secret_application_owner sao ON sro.secret_id = sao.secret_id
        LEFT JOIN application ON application.uuid = sao.application_uuid
        LEFT JOIN secret_unit_owner suo ON sro.secret_id = suo.secret_id
        LEFT JOIN unit ON unit.uuid = suo.unit_uuid`[1:],
		)
		conditions = append(conditions, `(
    sao.application_uuid IS NOT NULL AND application.name IN ($ApplicationOwners[:])
    OR suo.unit_uuid IS NOT NULL AND unit.name IN ($UnitOwners[:])
)`)
	} else if len(appOwners) > 0 {
		queryParams = append(queryParams, appOwners)
		joins = append(joins, `
        LEFT JOIN secret_application_owner sao ON sro.secret_id = sao.secret_id
        LEFT JOIN application ON application.uuid = sao.application_uuid`[1:],
		)
		conditions = append(conditions, "sao.application_uuid IS NOT NULL AND application.name IN ($ApplicationOwners[:])")
	} else if len(unitOwners) > 0 {
		queryParams = append(queryParams, unitOwners)
		joins = append(joins, `
        LEFT JOIN secret_unit_owner suo ON sro.secret_id = suo.secret_id
        LEFT JOIN unit ON unit.uuid = suo.unit_uuid`[1:],
		)
		conditions = append(conditions, "suo.unit_uuid IS NOT NULL AND unit.name IN ($UnitOwners[:])")
	}
	if len(joins) > 0 {
		q += fmt.Sprintf("\n%s", strings.Join(joins, "\n"))
	}
	if len(conditions) > 0 {
		q += fmt.Sprintf("\nWHERE %s", strings.Join(conditions, "\nAND "))
	}
	q += `
GROUP BY sro.secret_id`
	st.logger.Tracef(ctx,
		"secretIDs %+v, appOwners: %+v, unitOwners: %+v, query: \n%s",
		secretIDs, appOwners, unitOwners, q,
	)

	stmt, err := st.Prepare(q, append(queryParams, secretRotationChange{})...)
	if err != nil {
		return nil, errors.Capture(err)
	}
	var data []secretRotationChange
	err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, queryParams...).GetAll(&data)
		if errors.Is(err, sqlair.ErrNoRows) {
			// It's ok because the secret or the rotation was just deleted.
			return nil
		}
		return errors.Capture(err)
	})

	if err != nil {
		return nil, errors.Capture(err)
	}
	result := make([]domainsecret.RotationInfo, len(data))
	for i, d := range data {
		result[i] = domainsecret.RotationInfo{
			Revision:        d.Revision,
			NextTriggerTime: d.NextRotateTime,
		}
		uri, err := coresecrets.ParseURI(d.SecretID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		result[i].URI = uri
	}
	return result, nil
}

// ChangeSecretBackend changes the secret backend for the specified secret.
func (st State) ChangeSecretBackend(
	ctx context.Context, revisionID uuid.UUID,
	valueRef *coresecrets.ValueRef, data coresecrets.SecretData,
) (err error) {
	if valueRef != nil && len(data) > 0 {
		return errors.New("both valueRef and data cannot be set")
	}
	if valueRef == nil && len(data) == 0 {
		return errors.New("either valueRef or data must be set")
	}
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	input := revisionUUID{
		UUID: revisionID.String(),
	}

	deleteValueRefQ, err := st.Prepare(`
DELETE FROM secret_value_ref
WHERE revision_uuid = $revisionUUID.uuid`, input)
	if err != nil {
		return errors.Capture(err)
	}
	deleteDataQ, err := st.Prepare(`
DELETE FROM secret_content
WHERE revision_uuid = $revisionUUID.uuid`, input)
	if err != nil {
		return errors.Capture(err)
	}
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if valueRef != nil {
			if err := st.upsertSecretValueRef(ctx, tx, input.UUID, valueRef); err != nil {
				return errors.Capture(err)
			}
		} else {
			if err = tx.Query(ctx, deleteValueRefQ, input).Run(); err != nil {
				return errors.Capture(err)
			}
		}
		if len(data) > 0 {
			if err := st.updateSecretContent(ctx, tx, input.UUID, data); err != nil {
				return errors.Capture(err)
			}
		} else {
			if err = tx.Query(ctx, deleteDataQ, input).Run(); err != nil {
				return errors.Capture(err)
			}
		}
		return errors.Capture(err)
	})
	if err != nil {
		return errors.Capture(err)
	}
	return nil
}

// InitialWatchStatementForSecretsRotationChanges returns the initial watch statement
// and the table name for watching rotations.
func (st State) InitialWatchStatementForSecretsRotationChanges(
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
) (string, eventsource.NamespaceQuery) {
	queryFunc := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		result, err := st.getSecretsRotationChanges(ctx, runner, appOwners, unitOwners)
		if err != nil {
			return nil, errors.Capture(err)
		}
		secretIDs := make([]string, len(result))
		for i, d := range result {
			secretIDs[i] = d.URI.ID
		}
		return secretIDs, nil
	}
	return "secret_rotation", queryFunc
}

// GetSecretsRotationChanges returns the rotation changes for the owners' secrets.
func (st State) GetSecretsRotationChanges(
	ctx context.Context, appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners, secretIDs ...string,
) ([]domainsecret.RotationInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return st.getSecretsRotationChanges(ctx, db, appOwners, unitOwners, secretIDs...)
}

// getSecretsRevisionExpiryChanges reports one revision for each secret with one
// of the given owners: the latest one that has an expiry, considering only the
// requested revisions if there are any. This is not necessarily the latest
// revision of the secret.
func (st State) getSecretsRevisionExpiryChanges(
	ctx context.Context, runner domain.TxnRunner,
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
	revisionIDs ...string,
) ([]domainsecret.ExpiryInfo, error) {
	if len(appOwners) == 0 && len(unitOwners) == 0 {
		return nil, nil
	}

	st.logger.Tracef(ctx,
		"getting secret revision expiry changes: revisionIDs %+v, appOwners: %+v, unitOwners: %+v",
		revisionIDs, appOwners, unitOwners,
	)

	var data []secretRevisionExpireChange
	err := runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		var (
			appChanges, unitChanges []secretRevisionExpireChange
			err                     error
		)
		if len(appOwners) > 0 {
			if len(revisionIDs) > 0 {
				appChanges, err = st.getApplicationSecretExpiriesForRevisions(ctx, tx, appOwners, revisionIDs)
			} else {
				appChanges, err = st.getApplicationSecretExpiries(ctx, tx, appOwners)
			}
			if err != nil {
				return errors.Errorf("getting application secret expiries: %w", err)
			}
		}
		if len(unitOwners) > 0 {
			if len(revisionIDs) > 0 {
				unitChanges, err = st.getUnitSecretExpiriesForRevisions(ctx, tx, unitOwners, revisionIDs)
			} else {
				unitChanges, err = st.getUnitSecretExpiries(ctx, tx, unitOwners)
			}
			if err != nil {
				return errors.Errorf("getting unit secret expiries: %w", err)
			}
		}
		data = slices.Concat(appChanges, unitChanges)
		return nil
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	result := make([]domainsecret.ExpiryInfo, len(data))
	for i, d := range data {
		result[i] = domainsecret.ExpiryInfo{
			RevisionUUID:    d.RevisionUUID,
			Revision:        d.Revision,
			NextTriggerTime: d.ExpireTime,
		}
		uri, err := coresecrets.ParseURI(d.SecretID)
		if err != nil {
			return nil, errors.Capture(err)
		}
		result[i].URI = uri
	}
	return result, nil
}

// getApplicationSecretExpiries returns the latest revision with an expiry of
// each secret owned by the named applications.
func (st State) getApplicationSecretExpiries(
	ctx context.Context, tx *sqlair.TX, appOwners domainsecret.ApplicationOwners,
) ([]secretRevisionExpireChange, error) {
	stmt, err := st.Prepare(`
WITH owned AS (
    SELECT sao.secret_id AS secret_id
    FROM   secret_application_owner AS sao
           JOIN application AS a ON a.uuid = sao.application_uuid
    WHERE  a.name IN ($ApplicationOwners[:])
),
latest_expiring_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
             JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
    WHERE    sr.secret_id IN (SELECT o.secret_id FROM owned AS o)
    GROUP BY sr.secret_id
)
SELECT sr.secret_id AS &secretRevisionExpireChange.secret_id,
       sre.revision_uuid AS &secretRevisionExpireChange.revision_uuid,
       sre.expire_time AS &secretRevisionExpireChange.expire_time,
       sr.revision AS &secretRevisionExpireChange.revision
FROM   latest_expiring_revision AS latest
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid`,
		secretRevisionExpireChange{}, appOwners)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return querySecretExpiries(ctx, tx, stmt, appOwners)
}

// getApplicationSecretExpiriesForRevisions returns the latest of the given
// revisions with an expiry, for each secret owned by the named applications.
func (st State) getApplicationSecretExpiriesForRevisions(
	ctx context.Context, tx *sqlair.TX, appOwners domainsecret.ApplicationOwners, revisions revisionUUIDs,
) ([]secretRevisionExpireChange, error) {
	stmt, err := st.Prepare(`
WITH owned AS (
    SELECT sao.secret_id AS secret_id
    FROM   secret_application_owner AS sao
           JOIN application AS a ON a.uuid = sao.application_uuid
    WHERE  a.name IN ($ApplicationOwners[:])
),
latest_expiring_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
             JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
    WHERE    sr.uuid IN ($revisionUUIDs[:])
    AND      sr.secret_id IN (SELECT o.secret_id FROM owned AS o)
    GROUP BY sr.secret_id
)
SELECT sr.secret_id AS &secretRevisionExpireChange.secret_id,
       sre.revision_uuid AS &secretRevisionExpireChange.revision_uuid,
       sre.expire_time AS &secretRevisionExpireChange.expire_time,
       sr.revision AS &secretRevisionExpireChange.revision
FROM   latest_expiring_revision AS latest
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid`,
		secretRevisionExpireChange{}, appOwners, revisions)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return querySecretExpiries(ctx, tx, stmt, appOwners, revisions)
}

// getUnitSecretExpiries returns the latest revision with an expiry of each
// secret owned by the named units.
func (st State) getUnitSecretExpiries(
	ctx context.Context, tx *sqlair.TX, unitOwners domainsecret.UnitOwners,
) ([]secretRevisionExpireChange, error) {
	stmt, err := st.Prepare(`
WITH owned AS (
    SELECT suo.secret_id AS secret_id
    FROM   secret_unit_owner AS suo
           JOIN unit AS u ON u.uuid = suo.unit_uuid
    WHERE  u.name IN ($UnitOwners[:])
),
latest_expiring_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
             JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
    WHERE    sr.secret_id IN (SELECT o.secret_id FROM owned AS o)
    GROUP BY sr.secret_id
)
SELECT sr.secret_id AS &secretRevisionExpireChange.secret_id,
       sre.revision_uuid AS &secretRevisionExpireChange.revision_uuid,
       sre.expire_time AS &secretRevisionExpireChange.expire_time,
       sr.revision AS &secretRevisionExpireChange.revision
FROM   latest_expiring_revision AS latest
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid`,
		secretRevisionExpireChange{}, unitOwners)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return querySecretExpiries(ctx, tx, stmt, unitOwners)
}

// getUnitSecretExpiriesForRevisions returns the latest of the given revisions
// with an expiry, for each secret owned by the named units.
func (st State) getUnitSecretExpiriesForRevisions(
	ctx context.Context, tx *sqlair.TX, unitOwners domainsecret.UnitOwners, revisions revisionUUIDs,
) ([]secretRevisionExpireChange, error) {
	stmt, err := st.Prepare(`
WITH owned AS (
    SELECT suo.secret_id AS secret_id
    FROM   secret_unit_owner AS suo
           JOIN unit AS u ON u.uuid = suo.unit_uuid
    WHERE  u.name IN ($UnitOwners[:])
),
latest_expiring_revision AS (
    SELECT   sr.secret_id AS secret_id, MAX(sr.revision) AS revision
    FROM     secret_revision AS sr
             JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid
    WHERE    sr.uuid IN ($revisionUUIDs[:])
    AND      sr.secret_id IN (SELECT o.secret_id FROM owned AS o)
    GROUP BY sr.secret_id
)
SELECT sr.secret_id AS &secretRevisionExpireChange.secret_id,
       sre.revision_uuid AS &secretRevisionExpireChange.revision_uuid,
       sre.expire_time AS &secretRevisionExpireChange.expire_time,
       sr.revision AS &secretRevisionExpireChange.revision
FROM   latest_expiring_revision AS latest
       JOIN secret_revision AS sr ON sr.secret_id = latest.secret_id
                                 AND sr.revision = latest.revision
       JOIN secret_revision_expire AS sre ON sre.revision_uuid = sr.uuid`,
		secretRevisionExpireChange{}, unitOwners, revisions)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return querySecretExpiries(ctx, tx, stmt, unitOwners, revisions)
}

func querySecretExpiries(
	ctx context.Context, tx *sqlair.TX, stmt *sqlair.Statement, args ...any,
) ([]secretRevisionExpireChange, error) {
	var changes []secretRevisionExpireChange
	err := tx.Query(ctx, stmt, args...).GetAll(&changes)
	if err != nil && !errors.Is(err, sqlair.ErrNoRows) {
		return nil, errors.Capture(err)
	}
	// Finding no rows is fine: the secret or the expiry was just deleted.
	return changes, nil
}

// InitialWatchStatementForSecretsRevisionExpiryChanges returns the initial watch statement
// and the table name for watching secret revision expiry changes.
func (st State) InitialWatchStatementForSecretsRevisionExpiryChanges(
	appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners,
) (string, eventsource.NamespaceQuery) {
	queryFunc := func(ctx context.Context, runner coredatabase.TxnRunner) ([]string, error) {
		result, err := st.getSecretsRevisionExpiryChanges(ctx, runner, appOwners, unitOwners)
		if err != nil {
			return nil, errors.Capture(err)
		}
		revisionUUIDs := make([]string, len(result))
		for i, d := range result {
			revisionUUIDs[i] = d.RevisionUUID
		}
		return revisionUUIDs, nil
	}
	return "secret_revision_expire", queryFunc
}

// GetSecretsRevisionExpiryChanges returns the expiry changes for the owners' secret revisions.
func (st State) GetSecretsRevisionExpiryChanges(
	ctx context.Context, appOwners domainsecret.ApplicationOwners, unitOwners domainsecret.UnitOwners, revisionUUIDs ...string,
) ([]domainsecret.ExpiryInfo, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return st.getSecretsRevisionExpiryChanges(ctx, db, appOwners, unitOwners, revisionUUIDs...)
}

// GetObsoleteUserSecretRevisionReadyToPrune returns the specified user secret revision with secret ID if it is ready to prune.
func (st State) GetObsoleteUserSecretRevisionsReadyToPrune(ctx context.Context) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	q := `
SELECT (sr.revision, sr.secret_id) AS (&obsoleteRevisionRow.*)
FROM      secret_model_owner smo
JOIN      secret_metadata sm ON sm.secret_id = smo.secret_id
JOIN      secret_revision sr ON sr.secret_id = smo.secret_id
LEFT JOIN secret_revision_obsolete sro ON sro.revision_uuid = sr.uuid
WHERE     sm.auto_prune = true AND sro.obsolete = true`
	stmt, err := st.Prepare(q, obsoleteRevisionRow{})
	if err != nil {
		return nil, errors.Capture(err)
	}
	var result obsoleteRevisionRows
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt).GetAll(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			// It's ok, the revision probably has already been pruned.
			return nil
		}
		return errors.Capture(err)
	})
	if err != nil {
		return nil, errors.Capture(err)
	}
	return result.toRevIDs(), nil
}

// removalJob represents a record in the removal table
// it's duplicated from domain/removal/state/model/types.go
type removalJob struct {
	UUID          string         `db:"uuid"`
	RemovalTypeID uint64         `db:"removal_type_id"`
	EntityUUID    string         `db:"entity_uuid"`
	Force         bool           `db:"force"`
	ScheduledFor  time.Time      `db:"scheduled_for"`
	Arg           sql.NullString `db:"arg"`
}

// ScheduleUserSecretRemoval schedules a removal job for the user secret with
// the input URI and revisions.
func (st State) ScheduleUserSecretRemoval(
	ctx context.Context,
	jobID string,
	uri *coresecrets.URI,
	revisions []int,
	when time.Time,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	removalRec := removalJob{
		UUID:          jobID,
		RemovalTypeID: 16, //UserSecretJob
		EntityUUID:    uri.String(),
		ScheduledFor:  when,
	}

	// If revisions are specified, encode them into the Arg field
	if len(revisions) > 0 {
		// Build JSON manually to avoid importing encoding/json
		var revStrs []string
		for _, rev := range revisions {
			revStrs = append(revStrs, strconv.Itoa(rev))
		}
		argJSON := fmt.Sprintf(`{"revisions":[%s]}`, strings.Join(revStrs, ","))
		removalRec.Arg = sql.NullString{String: argJSON, Valid: true}
	}

	stmt, err := st.Prepare("INSERT INTO removal (*) VALUES ($removalJob.*)", removalRec)
	if err != nil {
		return errors.Errorf("preparing user secret removal job: %w", err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err = tx.Query(ctx, stmt, removalRec).Run()
		if err != nil {
			return errors.Errorf("inserting secret removal job: %w", err)
		}
		return nil
	}))
}

// ScheduleObsoleteUserSecretRevisionsPruning schedules a removal job to prune
// all obsolete revisions of auto-prune user secrets.
func (st State) ScheduleObsoleteUserSecretRevisionsPruning(ctx context.Context, jobID string, when time.Time) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	removalRec := removalJob{
		UUID:          jobID,
		RemovalTypeID: 17, // ObsoleteUserSecretRevisionsJob
		ScheduledFor:  when,
	}

	stmt, err := st.Prepare("INSERT INTO removal (*) VALUES ($removalJob.*)", removalRec)
	if err != nil {
		return errors.Errorf("preparing obsolete user secret revisions pruning job: %w", err)
	}

	return errors.Capture(db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		if err := tx.Query(ctx, stmt, removalRec).Run(); err != nil {
			return errors.Errorf("inserting obsolete user secret revisions pruning job: %w", err)
		}
		return nil
	}))
}

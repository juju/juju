// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"

	"github.com/canonical/sqlair"
	"github.com/juju/collections/transform"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/domain"
	applicationerrors "github.com/juju/juju/domain/application/errors"
	"github.com/juju/juju/domain/life"
	"github.com/juju/juju/domain/unitless"
	unitlessinternal "github.com/juju/juju/domain/unitless/internal"
	"github.com/juju/juju/internal/errors"
)

type applicationUUID struct {
	UUID string `db:"uuid"`
}

type applicationUUIDs []string

type scriptletSource struct {
	ApplicationName string    `db:"application_name"`
	CharmUUID       string    `db:"charm_uuid"`
	Life            life.Life `db:"life_id"`
	Path            string    `db:"path"`
	Content         []byte    `db:"content"`
}

type applicationConfigHash struct {
	SHA256 string `db:"sha256"`
}

type relationUUID struct {
	UUID string `db:"uuid"`
}

type relationUnitUUID struct {
	UUID string `db:"uuid"`
}

type relationLife struct {
	LifeID life.Life `db:"life_id"`
}

// State provides persistence operations for unitless applications.
type State struct {
	*domain.StateBase
}

// NewState returns a new unitless state using the supplied transaction runner
// factory.
func NewState(factory database.TxnRunnerFactory) *State {
	return &State{
		StateBase: domain.NewStateBase(factory),
	}
}

// GetScriptletApplication returns the scriptlet application associated with an
// application. If the application does not exist or its charm has no scriptlets,
// it returns [applicationerrors.ApplicationNotFound].
func (st *State) GetScriptletApplication(
	ctx context.Context,
	applicationID string,
) (unitlessinternal.ScriptletApplication, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return unitlessinternal.ScriptletApplication{}, errors.Capture(err)
	}

	ident := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT cs.path AS &scriptletSource.path,
       cs.content AS &scriptletSource.content,
       a.name AS &scriptletSource.application_name,
       a.life_id AS &scriptletSource.life_id,
       a.charm_uuid AS &scriptletSource.charm_uuid
FROM application AS a
JOIN charm_scriptlet AS cs ON cs.charm_uuid = a.charm_uuid
WHERE a.uuid = $applicationUUID.uuid
ORDER BY cs.path;
`, scriptletSource{}, ident)
	if err != nil {
		return unitlessinternal.ScriptletApplication{}, errors.Errorf("preparing scriptlet application query: %w", err)
	}

	var rows []scriptletSource
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return unitlessinternal.ScriptletApplication{}, errors.Errorf("getting scriptlet application: %w", err)
	}
	if len(rows) == 0 {
		return unitlessinternal.ScriptletApplication{}, errors.New("getting scriptlet application").Add(applicationerrors.ApplicationNotFound)
	}

	return unitlessinternal.ScriptletApplication{
		UUID:      applicationID,
		Name:      rows[0].ApplicationName,
		Life:      rows[0].Life,
		CharmUUID: rows[0].CharmUUID,
		Sources: transform.Slice(rows, func(row scriptletSource) unitlessinternal.ScriptSource {
			return unitlessinternal.ScriptSource{
				LoadPath: row.Path,
				Source:   string(row.Content),
			}
		}),
	}, nil
}

// InitialWatchStatementScriptletApplications returns the initial query and
// namespace used to watch applications backed by scriptlets.
func (st *State) InitialWatchStatementScriptletApplications() (string, eventsource.NamespaceQuery) {
	query := func(ctx context.Context, runner database.TxnRunner) ([]string, error) {
		stmt, err := st.Prepare(`
SELECT DISTINCT a.uuid AS &applicationUUID.uuid
FROM application AS a
JOIN charm_scriptlet AS cs ON cs.charm_uuid = a.charm_uuid;
`, applicationUUID{})
		if err != nil {
			return nil, errors.Errorf("preparing initial scriptlet applications query: %w", err)
		}

		var rows []applicationUUID
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			err := tx.Query(ctx, stmt).GetAll(&rows)
			if errors.Is(err, sqlair.ErrNoRows) {
				return nil
			}
			return err
		})
		if err != nil {
			return nil, errors.Errorf("getting initial scriptlet applications: %w", err)
		}
		return transform.Slice(rows, func(row applicationUUID) string {
			return row.UUID
		}), nil
	}
	return st.ScriptletApplicationNamespace(), query
}

// ScriptletApplicationNamespace returns the namespace used to watch an
// application's lifecycle and charm.
func (st *State) ScriptletApplicationNamespace() string {
	return "application"
}

// InitialWatchStatementApplicationConfigHash returns the initial namespace
// and query for watching an application's config hash. The application is
// identified by applicationID.
func (st *State) InitialWatchStatementApplicationConfigHash(applicationID string) (string, eventsource.NamespaceQuery) {
	query := func(ctx context.Context, runner database.TxnRunner) ([]string, error) {
		ident := applicationUUID{UUID: applicationID}
		stmt, err := st.Prepare(`
SELECT ach.sha256 AS &applicationConfigHash.sha256
FROM application_config_hash AS ach
WHERE ach.application_uuid = $applicationUUID.uuid;
`, applicationConfigHash{}, ident)
		if err != nil {
			return nil, errors.Errorf("preparing initial application config hash query: %w", err)
		}

		// application_uuid is the primary key of application_config_hash,
		// so the query returns at most one row.
		var hash applicationConfigHash
		err = runner.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
			err := tx.Query(ctx, stmt, ident).Get(&hash)
			if errors.Is(err, sqlair.ErrNoRows) {
				return nil
			}
			return err
		})
		if err != nil {
			return nil, errors.Errorf("getting initial application config hash: %w", err)
		}
		if hash.SHA256 == "" {
			return nil, nil
		}
		return []string{hash.SHA256}, nil
	}
	return "application_config_hash", query
}

// FilterScriptletApplications returns the application UUIDs whose charms have
// scriptlet sources.
func (st *State) FilterScriptletApplications(ctx context.Context, applicationIDs []string) ([]string, error) {
	if len(applicationIDs) == 0 {
		return nil, nil
	}

	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}
	ids := applicationUUIDs(applicationIDs)
	stmt, err := st.Prepare(`
SELECT DISTINCT a.uuid AS &applicationUUID.uuid
FROM application AS a
JOIN charm_scriptlet AS cs ON cs.charm_uuid = a.charm_uuid
WHERE a.uuid IN ($applicationUUIDs[:]);
`, applicationUUID{}, ids)
	if err != nil {
		return nil, errors.Errorf("preparing scriptlet applications filter: %w", err)
	}

	var rows []applicationUUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ids).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, errors.Errorf("filtering scriptlet applications: %w", err)
	}
	return transform.Slice(rows, func(row applicationUUID) string {
		return row.UUID
	}), nil
}

// GetScriptletEvent returns the event payload for an application event.
// Currently only the event name is returned; event attributes will be
// populated as events gain them.
func (st *State) GetScriptletEvent(
	_ context.Context,
	_ string,
	eventName string,
) (unitless.Event, error) {
	return unitless.Event{Name: unitless.EventType(eventName)}, nil
}

// GetApplicationConfigHash returns the SHA256 hash of the application config
// for the application identified by applicationID. If the application has
// no config hash, an empty string is returned.
func (st *State) GetApplicationConfigHash(ctx context.Context, applicationID string) (string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return "", errors.Capture(err)
	}

	ident := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT ach.sha256 AS &applicationConfigHash.sha256
FROM application_config_hash AS ach
WHERE ach.application_uuid = $applicationUUID.uuid;
`, applicationConfigHash{}, ident)
	if err != nil {
		return "", errors.Errorf("preparing application config hash query: %w", err)
	}

	var hash applicationConfigHash
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident).Get(&hash)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", errors.Errorf("getting application config hash: %w", err)
	}
	return hash.SHA256, nil
}

// GetApplicationRelationUUIDs returns the UUIDs of relations that have an
// endpoint on the application identified by applicationID.
func (st *State) GetApplicationRelationUUIDs(ctx context.Context, applicationID string) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	ident := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT r.uuid AS &relationUUID.uuid
FROM relation AS r
JOIN relation_endpoint AS re ON re.relation_uuid = r.uuid
JOIN application_endpoint AS ae ON ae.uuid = re.endpoint_uuid
WHERE ae.application_uuid = $applicationUUID.uuid;
`, relationUUID{}, ident)
	if err != nil {
		return nil, errors.Errorf("preparing application relations query: %w", err)
	}

	var rows []relationUUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, errors.Errorf("getting application relations: %w", err)
	}
	return transform.Slice(rows, func(row relationUUID) string {
		return row.UUID
	}), nil
}

// GetApplicationRelatedUnitUUIDs returns the UUIDs of units in relations
// that have an endpoint on the application identified by applicationID.
func (st *State) GetApplicationRelatedUnitUUIDs(ctx context.Context, applicationID string) ([]string, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return nil, errors.Capture(err)
	}

	ident := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT ru.unit_uuid AS &relationUUID.uuid
FROM relation_unit AS ru
JOIN relation_endpoint AS re ON re.uuid = ru.relation_endpoint_uuid
JOIN relation_endpoint AS re2 ON re2.relation_uuid = re.relation_uuid
JOIN application_endpoint AS ae ON ae.uuid = re2.endpoint_uuid
WHERE ae.application_uuid = $applicationUUID.uuid;
`, relationUUID{}, ident)
	if err != nil {
		return nil, errors.Errorf("preparing application related units query: %w", err)
	}

	var rows []relationUUID
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident).GetAll(&rows)
		if errors.Is(err, sqlair.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, errors.Errorf("getting application related units: %w", err)
	}
	return transform.Slice(rows, func(row relationUUID) string {
		return row.UUID
	}), nil
}

// GetRelationLifeForApplication returns the relation's life and whether
// the relation has an endpoint on the application.
func (st *State) GetRelationLifeForApplication(
	ctx context.Context, relationID, applicationID string,
) (life.Life, bool, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return 0, false, errors.Capture(err)
	}

	ident := relationUUID{UUID: relationID}
	app := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT r.life_id AS &relationLife.life_id
FROM relation AS r
JOIN relation_endpoint AS re ON re.relation_uuid = r.uuid
JOIN application_endpoint AS ae ON ae.uuid = re.endpoint_uuid
WHERE r.uuid = $relationUUID.uuid AND ae.application_uuid = $applicationUUID.uuid;
`, relationLife{}, ident, app)
	if err != nil {
		return 0, false, errors.Errorf("preparing relation life query: %w", err)
	}

	var result relationLife
	found := true
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident, app).Get(&result)
		if errors.Is(err, sqlair.ErrNoRows) {
			found = false
			return nil
		}
		return err
	})
	if err != nil {
		return 0, false, errors.Errorf("getting relation life: %w", err)
	}
	return result.LifeID, found, nil
}

// GetRelationUnitForApplication reports whether the unit identified by
// unitUUID is in a relation of the application.
func (st *State) GetRelationUnitForApplication(
	ctx context.Context, unitUUID, applicationID string,
) (bool, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return false, errors.Capture(err)
	}

	ident := relationUUID{UUID: unitUUID}
	app := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT ru.unit_uuid AS &relationUnitUUID.uuid
FROM relation_unit AS ru
JOIN relation_endpoint AS re ON re.uuid = ru.relation_endpoint_uuid
JOIN relation_endpoint AS re2 ON re2.relation_uuid = re.relation_uuid
JOIN application_endpoint AS ae ON ae.uuid = re2.endpoint_uuid
WHERE ru.unit_uuid = $relationUUID.uuid AND ae.application_uuid = $applicationUUID.uuid;
`, relationUnitUUID{}, ident, app)
	if err != nil {
		return false, errors.Errorf("preparing relation unit query: %w", err)
	}

	found := true
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident, app).Get(&relationUnitUUID{})
		if errors.Is(err, sqlair.ErrNoRows) {
			found = false
			return nil
		}
		return err
	})
	if err != nil {
		return false, errors.Errorf("getting relation unit: %w", err)
	}
	return found, nil
}

// GetRelationUnitSettingsForApplication reports whether the relation unit
// identified by relationUnitID is in a relation of the application.
func (st *State) GetRelationUnitSettingsForApplication(
	ctx context.Context, relationUnitID, applicationID string,
) (bool, error) {
	db, err := st.DB(ctx)
	if err != nil {
		return false, errors.Capture(err)
	}

	ident := relationUnitUUID{UUID: relationUnitID}
	app := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT rush.relation_unit_uuid AS &relationUUID.uuid
FROM relation_unit_settings_hash AS rush
JOIN relation_unit AS ru ON ru.uuid = rush.relation_unit_uuid
JOIN relation_endpoint AS re ON re.uuid = ru.relation_endpoint_uuid
JOIN relation_endpoint AS re2 ON re2.relation_uuid = re.relation_uuid
JOIN application_endpoint AS ae ON ae.uuid = re2.endpoint_uuid
WHERE rush.relation_unit_uuid = $relationUnitUUID.uuid
AND ae.application_uuid = $applicationUUID.uuid;
`, relationUUID{}, ident, app)
	if err != nil {
		return false, errors.Errorf("preparing relation unit settings query: %w", err)
	}

	found := true
	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) error {
		err := tx.Query(ctx, stmt, ident, app).Get(&relationUUID{})
		if errors.Is(err, sqlair.ErrNoRows) {
			found = false
			return nil
		}
		return err
	})
	if err != nil {
		return false, errors.Errorf("getting relation unit settings: %w", err)
	}
	return found, nil
}

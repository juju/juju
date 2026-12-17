// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"
	"fmt"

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

// applicationInfo is the persistence representation of a deployed
// application's name, charm revision and followed channel.
type applicationInfo struct {
	Name         string         `db:"name"`
	Revision     sql.NullInt64  `db:"revision"`
	ChannelTrack sql.NullString `db:"channel_track"`
	ChannelRisk  sql.NullString `db:"channel_risk"`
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

// GetScriptletEvent returns the event payload for an application event,
// read from the given read-only transaction. Only the name is returned.
func (st *State) GetScriptletEvent(
	_ context.Context,
	_ *sqlair.TX,
	_ string,
	eventType string,
) (unitless.Event, error) {
	return unitless.Event{Name: unitless.EventType(eventType)}, nil
}

// GetApplicationInfo reads the application's name, charm revision and
// followed channel from tx, or returns [applicationerrors.ApplicationNotFound].
func (st *State) GetApplicationInfo(
	ctx context.Context, tx *sqlair.TX, applicationID string,
) (unitless.ApplicationInfo, error) {
	ident := applicationUUID{UUID: applicationID}
	stmt, err := st.Prepare(`
SELECT a.name AS &applicationInfo.name,
       c.revision AS &applicationInfo.revision,
       ac.track AS &applicationInfo.channel_track,
       ac.risk AS &applicationInfo.channel_risk
FROM   application AS a
JOIN   charm AS c ON c.uuid = a.charm_uuid
LEFT JOIN application_channel AS ac ON ac.application_uuid = a.uuid
WHERE  a.uuid = $applicationUUID.uuid;
`, applicationInfo{}, ident)
	if err != nil {
		return unitless.ApplicationInfo{}, errors.Errorf("preparing application info query: %w", err)
	}

	var row applicationInfo
	if err := tx.Query(ctx, stmt, ident).Get(&row); err != nil {
		if errors.Is(err, sqlair.ErrNoRows) {
			return unitless.ApplicationInfo{}, errors.Errorf("application %q not found", applicationID).Add(applicationerrors.ApplicationNotFound)
		}
		return unitless.ApplicationInfo{}, errors.Errorf("querying application info: %w", err)
	}

	info := unitless.ApplicationInfo{Name: row.Name}
	if row.Revision.Valid && row.Revision.Int64 >= 0 {
		info.Revision = new(int)
		*info.Revision = int(row.Revision.Int64)
	}
	if row.ChannelRisk.Valid {
		info.Channel = fmt.Sprintf("%s/%s", row.ChannelTrack.String, row.ChannelRisk.String)
	}
	return info, nil
}

// ReadTxn calls fn with a new read-only transaction, in which writes
// are prevented. fn must not retain the transaction or its context.
func (st *State) ReadTxn(
	ctx context.Context, fn func(context.Context, *sqlair.TX) error,
) error {
	db, err := st.DB(ctx)
	if err != nil {
		return errors.Capture(err)
	}

	// The pragmas are plain statements without types, so they are
	// prepared once and reused for each transaction.
	queryOnly, err := st.Prepare("PRAGMA query_only = true")
	if err != nil {
		return errors.Errorf("preparing query_only pragma: %w", err)
	}
	userVersion, err := st.Prepare("PRAGMA user_version")
	if err != nil {
		return errors.Errorf("preparing user_version pragma: %w", err)
	}
	resetQueryOnly, err := st.Prepare("PRAGMA query_only = false")
	if err != nil {
		return errors.Errorf("preparing query_only reset: %w", err)
	}

	err = db.Txn(ctx, func(ctx context.Context, tx *sqlair.TX) (err error) {
		if err := tx.Query(ctx, queryOnly).Run(); err != nil {
			return errors.Errorf("preventing writes: %w", err)
		}
		// Trivial read to force the start of the transaction; SQLite
		// otherwise defers it to the first real statement.
		if err := tx.Query(ctx, userVersion).Run(); err != nil {
			return errors.Errorf("starting read-only transaction: %w", err)
		}

		defer func() {
			// query_only persists on the connection beyond the
			// transaction, so it must be reset before the connection
			// is released to the pool. WithoutCancel: fn's context is
			// often cancelled exactly when this reset is most needed.
			if resetErr := tx.Query(context.WithoutCancel(ctx), resetQueryOnly).Run(); resetErr != nil && err == nil {
				err = errors.Errorf("re-enabling writes: %w", resetErr)
			}
		}()

		return errors.Capture(fn(ctx, tx))
	})
	return errors.Capture(err)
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

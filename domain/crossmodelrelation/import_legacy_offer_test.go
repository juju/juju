// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package crossmodelrelation_test

import (
	"context"
	"database/sql"
	"time"

	"github.com/juju/clock"
	"github.com/juju/description/v12"
	"github.com/juju/names/v6"
	"github.com/juju/tc"

	"github.com/juju/juju/core/database"
	"github.com/juju/juju/core/model"
	coremodelmigration "github.com/juju/juju/core/modelmigration"
	applicationmigration "github.com/juju/juju/domain/application/modelmigration"
	cmrmigration "github.com/juju/juju/domain/crossmodelrelation/modelmigration"
	machinemigration "github.com/juju/juju/domain/machine/modelmigration"
	migrationtesting "github.com/juju/juju/domain/modelmigration/testing"
	relationmigration "github.com/juju/juju/domain/relation/modelmigration"
	secretmigration "github.com/juju/juju/domain/secret/modelmigration"
	sequencemigration "github.com/juju/juju/domain/sequence/modelmigration"
	statusmigration "github.com/juju/juju/domain/status/modelmigration"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

// legacyOffer holds the identifiers of the Juju 3.6 offering side built by
// legacyOfferModel, so that tests can assert on what the import created.
type legacyOffer struct {
	offerUUID     string
	consumerUUID  string
	relationUUID  string
	remoteApp     string
	remoteUnit    string
	localUnit     string
	relationKey   string
	appSettings   map[string]string
	unitSettings  map[string]string
	unitsInScope  []string
	relationID    int
	suspendedName string
}

// legacyOfferModel returns the model description of an offering model with
// one established cross model relation, as exported by Juju 3.6: the
// offered application with a unit of its own, the remote application
// standing in for the consumer, and the relation between them, carrying the
// settings of both endpoints and the settings and scope membership of both
// units.
//
// The relation also carries the numeric relation ID, the suspended state
// and the status of the source model. Reallocating the numeric relation ID
// breaks agent checkpoints, and losing the settings or the scope
// membership of a unit changes what existing hooks see once the model has
// migrated.
func legacyOfferModel() (description.Model, legacyOffer) {
	offer := legacyOffer{
		offerUUID:     "cfa46843-ebf2-4fff-8519-c1fb5a9816f3",
		consumerUUID:  "13ea2791-5e78-40d8-88c5-e9451444b45d",
		relationUUID:  "6049aa01-76c9-462d-8440-964a6e26aac2",
		relationID:    42,
		suspendedName: "waiting for the consumer model",
	}
	offer.remoteApp = "remote-13ea27915e7840d888c5e9451444b45d"
	offer.remoteUnit = offer.remoteApp + "/0"
	offer.localUnit = "mysql/0"
	offer.relationKey = offer.remoteApp + ":db mysql:db"
	offer.appSettings = map[string]string{
		"mysql:password":              "keep-me",
		offer.remoteApp + ":database": "keep-me-too",
	}
	offer.unitSettings = map[string]string{
		offer.localUnit + ":database-user": "keep-local-unit-data",
		offer.remoteUnit + ":request":      "keep-unit-data",
	}
	offer.unitsInScope = []string{offer.localUnit, offer.remoteUnit}

	m := description.NewModel(description.ModelArgs{Type: model.IAAS.String()})
	// The offering application runs a unit of its own, on a machine of the
	// model, that is in the scope of the relation like the remote unit.
	machine := m.AddMachine(description.MachineArgs{Id: "0", Base: "ubuntu@24.04"})
	machine.SetInstance(description.CloudInstanceArgs{InstanceId: "inst-0"})
	machine.SetStatus(description.StatusArgs{Value: "started", Updated: time.Now().UTC()})
	machine.Instance().SetStatus(description.StatusArgs{Value: "running", Updated: time.Now().UTC()})
	a := m.AddApplication(description.ApplicationArgs{Name: "mysql", CharmURL: "ch:mysql-1"})
	unit := a.AddUnit(description.UnitArgs{Name: offer.localUnit, Machine: "0"})
	unit.SetAgentStatus(description.StatusArgs{Value: "idle", Updated: time.Now().UTC()})
	unit.SetWorkloadStatus(description.StatusArgs{Value: "active", Updated: time.Now().UTC()})
	a.SetCharmOrigin(description.CharmOriginArgs{
		Source: "charm-hub", ID: "deadbeef", Hash: "deadbeef2", Revision: 1,
		Channel: "latest/stable", Platform: "amd64/ubuntu/20.04",
	})
	a.SetCharmMetadata(description.CharmMetadataArgs{
		Name: "mysql",
		Provides: map[string]description.CharmMetadataRelation{
			"db": migrationtesting.Relation{Name_: "db", Role_: "provider", InterfaceName_: "db", Scope_: "global"},
		},
		// The peer endpoint lets tests import a purely local relation
		// alongside the cross model one.
		Peers: map[string]description.CharmMetadataRelation{
			"cluster": migrationtesting.Relation{Name_: "cluster", Role_: "peer", InterfaceName_: "cluster", Scope_: "global"},
		},
	})
	a.SetCharmManifest(description.CharmManifestArgs{Bases: []description.CharmManifestBase{
		migrationtesting.ManifestBase{Name_: "ubuntu", Channel_: "stable", Architectures_: []string{"amd64"}},
	}})
	a.AddOffer(description.ApplicationOfferArgs{
		OfferUUID: offer.offerUUID, OfferName: "mysql",
		ApplicationName: "mysql", Endpoints: map[string]string{"db": "db"},
	})

	rapp := m.AddRemoteApplication(description.RemoteApplicationArgs{
		Name: offer.remoteApp, IsConsumerProxy: true,
		SourceModelUUID: "4ddd6454-931d-4278-8779-b0b7208994d9",
	})
	rapp.AddEndpoint(description.RemoteEndpointArgs{
		Name: "db", Role: "requirer", Interface: "db",
	})

	rel := m.AddRelation(description.RelationArgs{
		Id: offer.relationID, Key: offer.relationKey,
		Suspended: true, SuspendedReason: offer.suspendedName,
	})
	ep := rel.AddEndpoint(description.EndpointArgs{
		ApplicationName: "mysql", Name: "db", Role: "provider", Interface: "db",
	})
	ep.SetApplicationSettings(map[string]any{"password": "keep-me"})
	ep.SetUnitSettings(offer.localUnit, map[string]any{
		"database-user": "keep-local-unit-data",
	})
	ep = rel.AddEndpoint(description.EndpointArgs{
		ApplicationName: offer.remoteApp, Name: "db",
		Role: "requirer", Interface: "db",
	})
	ep.SetApplicationSettings(map[string]any{"database": "keep-me-too"})
	ep.SetUnitSettings(offer.remoteUnit, map[string]any{
		"request": "keep-unit-data",
	})
	rel.SetStatus(description.StatusArgs{Value: "joined", Updated: time.Now().UTC()})

	// Legacy models exchange tokens rather than UUIDs. The relation token is
	// the identity that both sides of the relation agreed on, so the imported
	// relation keeps using it as its relation UUID.
	m.AddRemoteEntity(description.RemoteEntityArgs{
		ID: "application-" + offer.remoteApp, Token: offer.consumerUUID,
	})
	m.AddRemoteEntity(description.RemoteEntityArgs{
		ID:    "relation-" + offer.remoteApp + ".db#mysql.db",
		Token: offer.relationUUID,
	})
	m.AddOfferConnection(description.OfferConnectionArgs{
		OfferUUID: offer.offerUUID, RelationID: offer.relationID,
		RelationKey:     offer.relationKey,
		SourceModelUUID: "4ddd6454-931d-4278-8779-b0b7208994d9",
		UserName:        "admin",
	})

	// Keep the production order, including conversion of the 3.6 sequence
	// (next ID) to the 4.0 sequence (last allocated ID). The relation must be
	// imported with the ID of the source model, not with the next value of the
	// sequence.
	m.SetSequence("relation", offer.relationID+1)
	return m, offer
}

// registerLegacyOfferImports registers the import operations that the offering
// side of a legacy cross model relation depends on, in the production order:
// the cross model relation import creates the relation of the remote
// application consumer, and the relation import, which must therefore come
// after it, imports the data of that relation.
func registerLegacyOfferImports(
	c *tc.C,
	coordinator *coremodelmigration.Coordinator,
	includeRelationNetworks bool,
) {
	logger := loggertesting.WrapCheckLog(c)
	sequencemigration.RegisterImport(coordinator)
	machinemigration.RegisterImport(coordinator, clock.WallClock, logger)
	applicationmigration.RegisterImport(coordinator, clock.WallClock, logger)
	cmrmigration.RegisterImport(coordinator, clock.WallClock, logger)
	relationmigration.RegisterImport(coordinator, clock.WallClock, logger)
	if includeRelationNetworks {
		cmrmigration.RegisterImportRelationNetworks(coordinator, clock.WallClock, logger)
	}
	statusmigration.RegisterImport(coordinator, clock.WallClock, logger)
}

// TestImportLegacyOfferRelationPreservesIdentityAndData checks the offering
// side of an established 3.6 cross model relation before workers can republish
// any data: the numeric relation ID, the suspended state, the status, the
// application settings of both endpoints, and the settings and scope membership
// of both the local and the remote unit. A purely local peer relation is
// imported by the same run, so the regular and the consumer proxy relation
// imports are exercised together.
func (s *importSuite) TestImportLegacyOfferRelationPreservesIdentityAndData(c *tc.C) {
	m, offer := legacyOfferModel()
	local := m.AddRelation(description.RelationArgs{Id: 1, Key: "mysql:cluster"})
	lep := local.AddEndpoint(description.EndpointArgs{
		ApplicationName: "mysql", Name: "cluster", Role: "peer",
		Interface: "cluster", Scope: "global",
	})
	lep.SetApplicationSettings(map[string]any{"cluster-name": "keep-cluster"})
	lep.SetUnitSettings(offer.localUnit, map[string]any{
		"cluster-token": "keep-cluster-unit",
	})
	local.SetStatus(description.StatusArgs{Value: "joined", Updated: time.Now().UTC()})

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	registerLegacyOfferImports(c, coordinator, false)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var (
		relationID      int
		suspended       bool
		suspendedReason string
		relationStatus  string
	)
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
SELECT relation_id, suspended, COALESCE(suspended_reason, '')
FROM relation WHERE uuid = $1`, offer.relationUUID).
			Scan(&relationID, &suspended, &suspendedReason); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `
SELECT rst.name
FROM relation_status AS rs
JOIN relation_status_type AS rst ON rs.relation_status_type_id = rst.id
WHERE rs.relation_uuid = $1`, offer.relationUUID).Scan(&relationStatus)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationID, tc.Equals, offer.relationID)
	c.Check(suspended, tc.IsTrue)
	c.Check(suspendedReason, tc.Equals, offer.suspendedName)
	c.Check(relationStatus, tc.Equals, "joined")

	data := readRelationData(c, runner, offer.relationUUID)
	c.Check(data.appSettings, tc.DeepEquals, offer.appSettings)
	c.Check(data.unitSettings, tc.DeepEquals, offer.unitSettings)
	c.Check(data.units, tc.SameContents, offer.unitsInScope)

	// The local relation is imported by the same run, with its own data.
	var localRelationUUID string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT uuid FROM relation WHERE relation_id = $1`, 1).Scan(&localRelationUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	localData := readRelationData(c, runner, localRelationUUID)
	c.Check(localData.appSettings, tc.DeepEquals, map[string]string{
		"mysql:cluster-name": "keep-cluster",
	})
	c.Check(localData.unitSettings, tc.DeepEquals, map[string]string{
		offer.localUnit + ":cluster-token": "keep-cluster-unit",
	})
	c.Check(localData.units, tc.SameContents, []string{offer.localUnit})
}

// TestImportLegacyOfferRelationDataIsIdempotent checks that importing the
// data of the relation of the remote application consumer a second time
// leaves the state unchanged: the application settings are replaced with
// the same values, and a unit that is already in scope keeps the settings
// of its first entry.
func (s *importSuite) TestImportLegacyOfferRelationDataIsIdempotent(c *tc.C) {
	m, offer := legacyOfferModel()

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	registerLegacyOfferImports(c, coordinator, false)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	// Replay the relation import alone: the relation of the remote
	// application consumer already exists, so only its data is imported
	// again.
	replay := coremodelmigration.NewCoordinator(loggertesting.WrapCheckLog(c))
	relationmigration.RegisterImport(replay, clock.WallClock, loggertesting.WrapCheckLog(c))
	c.Assert(replay.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	data := readRelationData(c, runner, offer.relationUUID)
	c.Check(data.appSettings, tc.DeepEquals, offer.appSettings)
	c.Check(data.unitSettings, tc.DeepEquals, offer.unitSettings)
	c.Check(data.units, tc.SameContents, offer.unitsInScope)
}

// relationData is the settings and unit scope state of a relation in the
// model database.
type relationData struct {
	appSettings  map[string]string
	unitSettings map[string]string
	units        []string
}

// readRelationData reads the application settings, the unit settings and
// the unit scope membership of the relation with the given UUID from the
// model database.
func readRelationData(c *tc.C, runner database.TxnRunner, relationUUID string) relationData {
	var data relationData
	err := runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// Assign the whole struct rather than mutating its fields: the
		// transaction may be retried, and the accumulated state must not
		// carry over between attempts.
		data = relationData{
			appSettings:  make(map[string]string),
			unitSettings: make(map[string]string),
		}

		rows, err := tx.QueryContext(ctx, `
SELECT a.name, s.key, s.value
FROM relation_application_setting AS s
JOIN relation_endpoint AS re ON re.uuid = s.relation_endpoint_uuid
JOIN application_endpoint AS ae ON ae.uuid = re.endpoint_uuid
JOIN application AS a ON a.uuid = ae.application_uuid
WHERE re.relation_uuid = $1`, relationUUID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var app, key, value string
			if err := rows.Scan(&app, &key, &value); err != nil {
				return err
			}
			data.appSettings[app+":"+key] = value
		}
		if err := rows.Err(); err != nil {
			return err
		}

		rows, err = tx.QueryContext(ctx, `
SELECT u.name, s.key, s.value
FROM relation_unit_setting AS s
JOIN relation_unit AS ru ON ru.uuid = s.relation_unit_uuid
JOIN relation_endpoint AS re ON re.uuid = ru.relation_endpoint_uuid
JOIN unit AS u ON u.uuid = ru.unit_uuid
WHERE re.relation_uuid = $1`, relationUUID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var unit, key, value string
			if err := rows.Scan(&unit, &key, &value); err != nil {
				return err
			}
			data.unitSettings[unit+":"+key] = value
		}
		if err := rows.Err(); err != nil {
			return err
		}

		rows, err = tx.QueryContext(ctx, `
SELECT u.name
FROM relation_unit AS ru
JOIN relation_endpoint AS re ON re.uuid = ru.relation_endpoint_uuid
JOIN unit AS u ON u.uuid = ru.unit_uuid
WHERE re.relation_uuid = $1`, relationUUID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return err
			}
			data.units = append(data.units, name)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	return data
}

// TestImportLegacyOfferRelationNetworks checks the relation networks of the
// offering side of a legacy cross model relation. They are imported by the
// cross model relation domain, and located by relation key, so they need the
// relation of the remote application consumer to exist first. The admin
// override egress networks of the source model take precedence over the
// default ones.
func (s *importSuite) TestImportLegacyOfferRelationNetworks(c *tc.C) {
	m, offer := legacyOfferModel()
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey + ":ingress:default",
		RelationKey: offer.relationKey,
		CIDRS:       []string{"10.0.0.0/24"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey + ":egress:default",
		RelationKey: offer.relationKey,
		CIDRS:       []string{"192.168.0.0/16"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey + ":egress:override",
		RelationKey: offer.relationKey,
		CIDRS:       []string{"192.168.1.0/24"},
	})

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	registerLegacyOfferImports(c, coordinator, true)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	var ingressCIDRs, egressCIDRs []string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		ingressCIDRs, egressCIDRs = nil, nil

		var cidrs []string
		readCIDRs := func(query string) error {
			rows, err := tx.QueryContext(ctx, query, offer.relationUUID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var cidr string
				if err := rows.Scan(&cidr); err != nil {
					return err
				}
				cidrs = append(cidrs, cidr)
			}
			return rows.Err()
		}

		if err := readCIDRs(`
SELECT cidr FROM relation_network_ingress WHERE relation_uuid = $1`); err != nil {
			return err
		}
		ingressCIDRs = cidrs

		cidrs = nil
		if err := readCIDRs(`
SELECT cidr FROM relation_network_egress WHERE relation_uuid = $1`); err != nil {
			return err
		}
		egressCIDRs = cidrs
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(ingressCIDRs, tc.SameContents, []string{"10.0.0.0/24"})
	c.Check(egressCIDRs, tc.SameContents, []string{"192.168.1.0/24"})
}

// legacyTwoConnectionOffer holds the identifiers of the Juju 3.6 offering
// side built by legacyTwoConnectionOfferModel, so that the test can assert
// on what the import created.
type legacyTwoConnectionOffer struct {
	remoteApp     string
	remoteUnit    string
	consumerUUID  string
	relationUUID1 string
	relationUUID2 string
	relationID1   int
	relationID2   int
	relationKey1  string
	relationKey2  string
	appSettings1  map[string]string
	unitSettings1 map[string]string
	unitsInScope1 []string
}

// legacyTwoConnectionOfferModel returns the model description of an offering
// model whose consumer proxy relates to two offered applications, as
// exported by Juju 3.6: one remote application stands in for the consuming
// application, with one relation and one offer connection per offer. The
// proxy unit is in the scope of both relations, like in the source model,
// where the single proxy application holds the units of the consuming
// application.
func legacyTwoConnectionOfferModel() (description.Model, legacyTwoConnectionOffer) {
	offer := legacyTwoConnectionOffer{
		consumerUUID:  "13ea2791-5e78-40d8-88c5-e9451444b45d",
		relationUUID1: "6049aa01-76c9-462d-8440-964a6e26aac1",
		relationUUID2: "6049aa01-76c9-462d-8440-964a6e26aac2",
		relationID1:   42,
		relationID2:   43,
	}
	offer.remoteApp = "remote-13ea27915e7840d888c5e9451444b45d"
	offer.remoteUnit = offer.remoteApp + "/0"
	offer.relationKey1 = offer.remoteApp + ":db mysql:db"
	offer.relationKey2 = offer.remoteApp + ":db postgres:db"
	offer.appSettings1 = map[string]string{
		"mysql:password":              "keep-me",
		offer.remoteApp + ":database": "keep-me-too",
	}
	offer.unitSettings1 = map[string]string{
		"mysql/0:database-user":       "keep-local-unit-data",
		offer.remoteUnit + ":request": "keep-unit-data",
	}
	offer.unitsInScope1 = []string{"mysql/0", offer.remoteUnit}

	m := description.NewModel(description.ModelArgs{Type: model.IAAS.String()})

	addOfferedApp := func(name, offerUUID, unitName, machineID string) {
		machine := m.AddMachine(description.MachineArgs{Id: machineID, Base: "ubuntu@24.04"})
		machine.SetInstance(description.CloudInstanceArgs{InstanceId: "inst-" + machineID})
		machine.SetStatus(description.StatusArgs{Value: "started", Updated: time.Now().UTC()})
		machine.Instance().SetStatus(description.StatusArgs{Value: "running", Updated: time.Now().UTC()})
		a := m.AddApplication(description.ApplicationArgs{Name: name, CharmURL: "ch:" + name + "-1"})
		unit := a.AddUnit(description.UnitArgs{Name: unitName, Machine: machineID})
		unit.SetAgentStatus(description.StatusArgs{Value: "idle", Updated: time.Now().UTC()})
		unit.SetWorkloadStatus(description.StatusArgs{Value: "active", Updated: time.Now().UTC()})
		a.SetCharmOrigin(description.CharmOriginArgs{
			Source: "charm-hub", ID: "deadbeef", Hash: "deadbeef2", Revision: 1,
			Channel: "latest/stable", Platform: "amd64/ubuntu/20.04",
		})
		a.SetCharmMetadata(description.CharmMetadataArgs{
			Name: name,
			Provides: map[string]description.CharmMetadataRelation{
				"db": migrationtesting.Relation{Name_: "db", Role_: "provider", InterfaceName_: "db", Scope_: "global"},
			},
		})
		a.SetCharmManifest(description.CharmManifestArgs{Bases: []description.CharmManifestBase{
			migrationtesting.ManifestBase{Name_: "ubuntu", Channel_: "stable", Architectures_: []string{"amd64"}},
		}})
		a.AddOffer(description.ApplicationOfferArgs{
			OfferUUID: offerUUID, OfferName: name,
			ApplicationName: name, Endpoints: map[string]string{"db": "db"},
		})
	}
	addOfferedApp("mysql", "cfa46843-ebf2-4fff-8519-c1fb5a9816f1", "mysql/0", "0")
	addOfferedApp("postgres", "cfa46843-ebf2-4fff-8519-c1fb5a9816f2", "postgres/0", "1")

	rapp := m.AddRemoteApplication(description.RemoteApplicationArgs{
		Name: offer.remoteApp, IsConsumerProxy: true,
		SourceModelUUID: "4ddd6454-931d-4278-8779-b0b7208994d9",
	})
	rapp.AddEndpoint(description.RemoteEndpointArgs{
		Name: "db", Role: "requirer", Interface: "db",
	})

	addRelation := func(id int, key, offerer, offererUnit string) {
		rel := m.AddRelation(description.RelationArgs{Id: id, Key: key})
		ep := rel.AddEndpoint(description.EndpointArgs{
			ApplicationName: offerer, Name: "db", Role: "provider", Interface: "db",
		})
		ep.SetApplicationSettings(map[string]any{"password": "keep-me"})
		ep.SetUnitSettings(offererUnit, map[string]any{
			"database-user": "keep-local-unit-data",
		})
		ep = rel.AddEndpoint(description.EndpointArgs{
			ApplicationName: offer.remoteApp, Name: "db",
			Role: "requirer", Interface: "db",
		})
		ep.SetApplicationSettings(map[string]any{"database": "keep-me-too"})
		ep.SetUnitSettings(offer.remoteUnit, map[string]any{
			"request": "keep-unit-data",
		})
		rel.SetStatus(description.StatusArgs{Value: "joined", Updated: time.Now().UTC()})
	}
	addRelation(offer.relationID1, offer.relationKey1, "mysql", "mysql/0")
	addRelation(offer.relationID2, offer.relationKey2, "postgres", "postgres/0")

	m.AddRemoteEntity(description.RemoteEntityArgs{
		ID: "application-" + offer.remoteApp, Token: offer.consumerUUID,
	})
	m.AddRemoteEntity(description.RemoteEntityArgs{
		ID: "relation-" + offer.remoteApp + ".db#mysql.db", Token: offer.relationUUID1,
	})
	m.AddRemoteEntity(description.RemoteEntityArgs{
		ID: "relation-" + offer.remoteApp + ".db#postgres.db", Token: offer.relationUUID2,
	})
	m.AddOfferConnection(description.OfferConnectionArgs{
		OfferUUID: "cfa46843-ebf2-4fff-8519-c1fb5a9816f1", RelationID: offer.relationID1,
		RelationKey:     offer.relationKey1,
		SourceModelUUID: "4ddd6454-931d-4278-8779-b0b7208994d9",
		UserName:        "admin",
	})
	m.AddOfferConnection(description.OfferConnectionArgs{
		OfferUUID: "cfa46843-ebf2-4fff-8519-c1fb5a9816f2", RelationID: offer.relationID2,
		RelationKey:     offer.relationKey2,
		SourceModelUUID: "4ddd6454-931d-4278-8779-b0b7208994d9",
		UserName:        "admin",
	})

	m.SetSequence("relation", offer.relationID2+1)
	return m, offer
}

// TestImportLegacyProxyTwoOfferConnections checks the offering side of a
// legacy consumer proxy that relates to two offered applications: the first
// connection keeps the identity of the legacy proxy, and the additional
// connection is represented by a freshly named synthetic application. The
// relation data of both relations is imported: the application settings of
// the additional connection are written against its synthetic application,
// and the settings and scope membership of the proxy unit follow the
// synthetic units of that application.
func (s *importSuite) TestImportLegacyProxyTwoOfferConnections(c *tc.C) {
	m, offer := legacyTwoConnectionOfferModel()

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	registerLegacyOfferImports(c, coordinator, false)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	// The first connection keeps the identity of the legacy consumer proxy:
	// its relation data is keyed by the legacy proxy name.
	var relationID1 int
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT relation_id FROM relation WHERE uuid = $1`, offer.relationUUID1).Scan(&relationID1)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationID1, tc.Equals, offer.relationID1)

	data1 := readRelationData(c, runner, offer.relationUUID1)
	c.Check(data1.appSettings, tc.DeepEquals, offer.appSettings1)
	c.Check(data1.unitSettings, tc.DeepEquals, offer.unitSettings1)
	c.Check(data1.units, tc.SameContents, offer.unitsInScope1)

	// The additional connection is represented by a freshly named synthetic
	// application, the only other remote application of the model.
	var syntheticName string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT name FROM application WHERE name LIKE 'remote-%' AND name != $1`, offer.remoteApp).Scan(&syntheticName)
	})
	c.Assert(err, tc.ErrorIsNil)

	var relationID2 int
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT relation_id FROM relation WHERE uuid = $1`, offer.relationUUID2).Scan(&relationID2)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(relationID2, tc.Equals, offer.relationID2)

	// The relation data of the additional connection follows the synthetic
	// application: the application settings are written against it, and the
	// proxy unit enters the scope of the relation as its renamed synthetic
	// unit, with its settings.
	syntheticUnit := syntheticName + "/0"
	data2 := readRelationData(c, runner, offer.relationUUID2)
	c.Check(data2.appSettings, tc.DeepEquals, map[string]string{
		"postgres:password":         "keep-me",
		syntheticName + ":database": "keep-me-too",
	})
	c.Check(data2.unitSettings, tc.DeepEquals, map[string]string{
		"postgres/0:database-user": "keep-local-unit-data",
		syntheticUnit + ":request": "keep-unit-data",
	})
	c.Check(data2.units, tc.SameContents, []string{"postgres/0", syntheticUnit})

	// Replaying only the relation import preserves the data of both
	// connections, including the renamed proxy's settings and scope.
	replay := coremodelmigration.NewCoordinator(loggertesting.WrapCheckLog(c))
	relationmigration.RegisterImport(replay, clock.WallClock, loggertesting.WrapCheckLog(c))
	c.Assert(replay.Perform(c.Context(), scope, m), tc.ErrorIsNil)
	for relationUUID, before := range map[string]relationData{
		offer.relationUUID1: data1,
		offer.relationUUID2: data2,
	} {
		after := readRelationData(c, runner, relationUUID)
		c.Check(after.appSettings, tc.DeepEquals, before.appSettings)
		c.Check(after.unitSettings, tc.DeepEquals, before.unitSettings)
		c.Check(after.units, tc.SameContents, before.units)
	}
}

// TestImportLegacyProxyTwoOfferConnectionsRelationNetworks checks the
// relation networks of a legacy consumer proxy with two offer connections:
// the networks of the additional connection are located by the relation
// token, as the relation is represented in the model by a freshly named
// synthetic application and cannot be located by its legacy key. The admin
// override egress networks of the source model take precedence over the
// default ones.
func (s *importSuite) TestImportLegacyProxyTwoOfferConnectionsRelationNetworks(c *tc.C) {
	m, offer := legacyTwoConnectionOfferModel()
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey1 + ":ingress:default",
		RelationKey: offer.relationKey1,
		CIDRS:       []string{"10.0.0.0/24"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey1 + ":egress:default",
		RelationKey: offer.relationKey1,
		CIDRS:       []string{"192.168.0.0/16"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey1 + ":egress:override",
		RelationKey: offer.relationKey1,
		CIDRS:       []string{"192.168.1.0/24"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey2 + ":ingress:default",
		RelationKey: offer.relationKey2,
		CIDRS:       []string{"10.2.0.0/24"},
	})
	m.AddRelationNetwork(description.RelationNetworkArgs{
		ID:          offer.relationKey2 + ":egress:default",
		RelationKey: offer.relationKey2,
		CIDRS:       []string{"10.1.0.0/16"},
	})

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	registerLegacyOfferImports(c, coordinator, true)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)

	readCIDRs := func(table, relationUUID string) []string {
		var cidrs []string
		err := runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			cidrs = nil
			rows, err := tx.QueryContext(ctx,
				`SELECT cidr FROM `+table+` WHERE relation_uuid = $1`, relationUUID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var cidr string
				if err := rows.Scan(&cidr); err != nil {
					return err
				}
				cidrs = append(cidrs, cidr)
			}
			return rows.Err()
		})
		c.Assert(err, tc.ErrorIsNil)
		return cidrs
	}

	// The first connection imports its networks, with the admin override
	// egress taking precedence over the default.
	c.Check(readCIDRs("relation_network_ingress", offer.relationUUID1),
		tc.SameContents, []string{"10.0.0.0/24"})
	c.Check(readCIDRs("relation_network_egress", offer.relationUUID1),
		tc.SameContents, []string{"192.168.1.0/24"})

	// The additional connection imports its networks too, located by the
	// relation token rather than by its legacy key.
	c.Check(readCIDRs("relation_network_ingress", offer.relationUUID2),
		tc.SameContents, []string{"10.2.0.0/24"})
	c.Check(readCIDRs("relation_network_egress", offer.relationUUID2),
		tc.SameContents, []string{"10.1.0.0/16"})
}

// TestImportLegacyProxyTwoOfferConnectionsSecretGrant checks a secret
// granted to a legacy consumer proxy over its additional offer connection:
// the grant is located by the relation token, as the relation cannot be
// located by its legacy key, and is recorded for the synthetic application
// of the offer connection of the relation, not for the application of the
// first connection, which keeps the legacy proxy name.
func (s *importSuite) TestImportLegacyProxyTwoOfferConnectionsSecretGrant(c *tc.C) {
	m, offer := legacyTwoConnectionOfferModel()
	secretID := "ed736d84-0007-438c-8c0e-eac6e0d6dadd"
	m.AddSecret(description.SecretArgs{
		ID:    secretID,
		Owner: names.NewApplicationTag("mysql"),
		Revisions: []description.SecretRevisionArgs{
			{
				Number:  1,
				Created: time.Now().UTC(),
				Updated: time.Now().UTC(),
				Content: map[string]string{"token": "s3cr3t"},
			},
		},
		ACL: map[string]description.SecretAccessArgs{
			"application-" + offer.remoteApp: {
				Scope: "relation-" + offer.remoteApp + ":db postgres:db",
				Role:  "view",
			},
		},
		RemoteConsumers: []description.SecretRemoteConsumerArgs{
			{
				ID:              "consumer-id",
				Consumer:        names.NewUnitTag(offer.remoteApp + "/0"),
				CurrentRevision: 1,
			},
		},
	})

	_, scope, _ := s.setupCoordinatorScopeAndService(c)
	coordinator := coremodelmigration.NewCoordinator(
		loggertesting.WrapCheckLog(c),
	)
	logger := loggertesting.WrapCheckLog(c)

	// The secrets domain import resolves the built-in kubernetes backend
	// of the controller and the model record, neither of which the test
	// databases seed.
	err := s.ControllerTxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO cloud (uuid, name, cloud_type_id, endpoint, skip_tls_verify)
VALUES ('ed736d84-0007-438c-8c0e-eac6e0d6dad3', 'localhost', 1, 'placeholder', true)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, activated, cloud_uuid, model_type_id, life_id, name, qualifier)
VALUES ('ed736d84-0007-438c-8c0e-eac6e0d6dad1', true,
        'ed736d84-0007-438c-8c0e-eac6e0d6dad3', 0, 1, 'migrated', 'prod')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO secret_backend (uuid, name, backend_type_id)
VALUES ('ed736d84-0007-438c-8c0e-eac6e0d6dadf', 'kubernetes',
        (SELECT id FROM secret_backend_type WHERE type = 'kubernetes'))`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO secret_backend (uuid, name, backend_type_id)
VALUES ('ed736d84-0007-438c-8c0e-eac6e0d6dad0', 'internal',
        (SELECT id FROM secret_backend_type WHERE type = 'controller'))`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	runner, err := scope.ModelDB()(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type)
VALUES ('ed736d84-0007-438c-8c0e-eac6e0d6dad1', 'ed736d84-0007-438c-8c0e-eac6e0d6dad2',
        'migrated', 'prod', 'iaas', 'localhost', 'lxd')`)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	sequencemigration.RegisterImport(coordinator)
	machinemigration.RegisterImport(coordinator, clock.WallClock, logger)
	applicationmigration.RegisterImport(coordinator, clock.WallClock, logger)
	cmrmigration.RegisterImport(coordinator, clock.WallClock, logger)
	relationmigration.RegisterImport(coordinator, clock.WallClock, logger)
	// The secrets domain import must run before the cross model relation
	// secret import, which re-creates the grants of the imported secrets.
	secretmigration.RegisterImport(coordinator, logger)
	cmrmigration.RegisterImportSecret(coordinator, clock.WallClock, logger)
	statusmigration.RegisterImport(coordinator, clock.WallClock, logger)
	c.Assert(coordinator.Perform(c.Context(), scope, m), tc.ErrorIsNil)

	// The grant is recorded for the synthetic application of the additional
	// connection, scoped by the relation token of that connection.
	var subjectUUID, scopeUUID string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT subject_uuid, scope_uuid FROM secret_permission
WHERE secret_id = $1 AND scope_uuid = $2`, secretID, offer.relationUUID2).
			Scan(&subjectUUID, &scopeUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(scopeUUID, tc.Equals, offer.relationUUID2)

	var syntheticUUID, syntheticName string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT uuid, name FROM application WHERE name LIKE 'remote-%' AND name != $1`, offer.remoteApp).
			Scan(&syntheticUUID, &syntheticName)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(subjectUUID, tc.Equals, syntheticUUID)

	// The consumer of the secret is recorded for the synthetic unit of the
	// application holding the grant, not for the legacy proxy unit, so the
	// offering side resolves it to the offer connection of the grant.
	var consumerUnit string
	err = runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
SELECT sruc.unit_name
FROM   secret_remote_unit_consumer AS sruc
JOIN   application app ON app.name = substr(sruc.unit_name, 1, instr(sruc.unit_name, '/')-1)
WHERE  sruc.secret_id = $1 AND app.uuid = $2`, secretID, syntheticUUID).Scan(&consumerUnit)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(consumerUnit, tc.Equals, syntheticName+"/0")
}

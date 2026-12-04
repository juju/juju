// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"context"
	"database/sql"

	"github.com/juju/clock"
	"github.com/juju/collections/transform"
	"github.com/juju/tc"

	coreapplication "github.com/juju/juju/core/application"
	corecharm "github.com/juju/juju/core/charm"
	"github.com/juju/juju/core/devices"
	coremachine "github.com/juju/juju/core/machine"
	coremachinetesting "github.com/juju/juju/core/machine/testing"
	"github.com/juju/juju/core/model"
	"github.com/juju/juju/core/network"
	networktesting "github.com/juju/juju/core/network/testing"
	"github.com/juju/juju/core/objectstore"
	objectstoretesting "github.com/juju/juju/core/objectstore/testing"
	coreunit "github.com/juju/juju/core/unit"
	coreunittesting "github.com/juju/juju/core/unit/testing"
	"github.com/juju/juju/domain/application"
	"github.com/juju/juju/domain/application/architecture"
	"github.com/juju/juju/domain/application/charm"
	"github.com/juju/juju/domain/deployment"
	"github.com/juju/juju/domain/life"
	domainnetwork "github.com/juju/juju/domain/network"
	schematesting "github.com/juju/juju/domain/schema/testing"
	domainstorage "github.com/juju/juju/domain/storage"
	"github.com/juju/juju/internal/errors"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	"github.com/juju/juju/internal/uuid"
)

//go:generate go run github.com/canonical/gomock/mockgen -package state -destination charm_mock_test.go github.com/juju/juju/domain/deployment/charm Charm

type baseSuite struct {
	schematesting.ModelSuite

	modelUUID model.UUID
}

func (s *baseSuite) SetUpTest(c *tc.C) {
	s.ModelSuite.SetUpTest(c)

	s.modelUUID = tc.Must(c, model.NewUUID)
}

func (s *baseSuite) minimalMetadata(c *tc.C, name string) charm.Metadata {
	return charm.Metadata{
		Name: name,
	}
}

func (s *baseSuite) minimalMetadataWithPeerRelation(c *tc.C, name string, relationNames ...string) charm.Metadata {
	peers := make(map[string]charm.Relation)
	for _, relation := range relationNames {
		peers[relation] = charm.Relation{
			Name:  relation,
			Role:  charm.RolePeer,
			Scope: charm.ScopeGlobal,
		}
	}
	return charm.Metadata{
		Name:  name,
		Peers: peers,
	}
}

func (s *baseSuite) minimalManifest(c *tc.C) charm.Manifest {
	return charm.Manifest{
		Bases: []charm.Base{
			{
				Name: "ubuntu",
				Channel: charm.Channel{
					Risk: charm.RiskStable,
				},
				Architectures: []string{"amd64"},
			},
		},
	}
}

func (s *baseSuite) getApplicationCharmUUID(c *tc.C, appUUID coreapplication.UUID) string {
	var charmUUID string
	err := s.DB().QueryRowContext(c.Context(),
		"SELECT charm_uuid FROM application WHERE uuid = ?", appUUID.String(),
	).Scan(&charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

func (s *baseSuite) getApplicationCharmUUIDByName(c *tc.C, appName string) string {
	var charmUUID string
	err := s.DB().QueryRowContext(c.Context(),
		"SELECT charm_uuid FROM application WHERE name = ?", appName,
	).Scan(&charmUUID)
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

// getCharmMetadataName returns the charm metadata name for the supplied charm
// UUID.
func (s *baseSuite) getCharmMetadataName(c *tc.C, charmUUID corecharm.ID) string {
	var name string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(
			ctx,
			"SELECT name FROM charm_metadata WHERE charm_uuid = ?",
			charmUUID.String(),
		).Scan(&name)
	})
	c.Assert(err, tc.ErrorIsNil)
	return name
}

// newCharmWithStorage inserts a charm and a single filesystem storage
// definition directly into the model tables and returns the charm UUID.
func (s *baseSuite) newCharmWithStorage(
	c *tc.C,
	storageName string,
	countMax int,
) corecharm.ID {
	charmUUID := tc.Must(c, corecharm.NewID)
	charmName := "charm-" + charmUUID.String()

	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(
			ctx,
			`
INSERT INTO charm (uuid, reference_name, architecture_id, revision)
VALUES (?, ?, 0, ?)
`,
			charmUUID.String(),
			charmName,
			1,
		)
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(
			ctx,
			`
INSERT INTO charm_metadata (charm_uuid, name)
VALUES (?, ?)
`,
			charmUUID.String(),
			charmName,
		)
		if err != nil {
			return errors.Capture(err)
		}

		_, err = tx.ExecContext(
			ctx,
			`
INSERT INTO charm_storage (
	charm_uuid,
	name,
	description,
	storage_kind_id,
	shared,
	read_only,
	count_min,
	count_max,
	minimum_size_mib,
	location
)
VALUES (?, ?, ?, 1, false, false, 1, ?, 1024, '/')
`,
			charmUUID.String(),
			storageName,
			storageName,
			countMax,
		)
		if err != nil {
			return errors.Capture(err)
		}

		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return charmUUID
}

// getUnitName returns the unit name for the supplied unit UUID.
func (s *baseSuite) getUnitName(c *tc.C, unitUUID coreunit.UUID) string {
	var name string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(
			ctx,
			"SELECT name FROM unit WHERE uuid = ?",
			unitUUID.String(),
		).Scan(&name)
	})
	c.Assert(err, tc.ErrorIsNil)
	return name
}

// getUnitNetNodeUUID returns the net node UUID for the supplied unit UUID.
func (s *baseSuite) getUnitNetNodeUUID(
	c *tc.C, unitUUID coreunit.UUID,
) domainnetwork.NetNodeUUID {
	var uuid string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(
			ctx,
			"SELECT net_node_uuid FROM unit WHERE uuid = ?",
			unitUUID.String(),
		).Scan(&uuid)
	})
	c.Assert(err, tc.ErrorIsNil)

	netNodeUUID := domainnetwork.NetNodeUUID(uuid)
	c.Assert(netNodeUUID.Validate(), tc.ErrorIsNil)
	return netNodeUUID
}

// getUnitMachineUUID returns the machine UUID for the supplied unit UUID.
func (s *baseSuite) getUnitMachineUUID(c *tc.C, unitUUID coreunit.UUID) coremachine.UUID {
	var uuid string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(
			ctx,
			`SELECT m.uuid FROM machine m
JOIN unit u ON m.net_node_uuid = u.net_node_uuid
WHERE u.uuid = ?`,
			unitUUID.String(),
		).Scan(&uuid)
	})
	c.Assert(err, tc.ErrorIsNil)

	machineUUID, err := coremachine.ParseUUID(uuid)
	c.Assert(err, tc.ErrorIsNil)
	return machineUUID
}

// getMachineNetNodeUUID returns the net node UUID for the supplied machine
// UUID.
func (s *baseSuite) getMachineNetNodeUUID(
	c *tc.C, machineUUID coremachine.UUID,
) domainnetwork.NetNodeUUID {
	var uuid string
	err := s.DB().QueryRowContext(
		c.Context(),
		"SELECT net_node_uuid FROM machine WHERE uuid = ?",
		machineUUID.String(),
	).Scan(&uuid)
	c.Assert(err, tc.ErrorIsNil)

	netNodeUUID := domainnetwork.NetNodeUUID(uuid)
	c.Assert(netNodeUUID.Validate(), tc.ErrorIsNil)
	return netNodeUUID
}

func (s *baseSuite) addApplicationArgForResources(c *tc.C,
	name string,
	charmResources map[string]charm.Resource,
	addResourcesArgs []application.AddApplicationResourceArg,
) application.AddIAASApplicationArg {
	platform := deployment.Platform{
		Channel:      "666",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track:  "track",
		Risk:   "risk",
		Branch: "branch",
	}

	metadata := s.minimalMetadata(c, name)
	metadata.Resources = charmResources
	return application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Charm: charm.Charm{
				Metadata:      metadata,
				Manifest:      s.minimalManifest(c),
				Source:        charm.CharmHubSource,
				ReferenceName: name,
				Revision:      42,
				Architecture:  architecture.ARM64,
			},
			CharmDownloadInfo: &charm.DownloadInfo{
				Provenance:         charm.ProvenanceDownload,
				CharmhubIdentifier: "ident-1",
				DownloadURL:        "http://example.com/charm",
				DownloadSize:       666,
			},
			Channel:   channel,
			Resources: addResourcesArgs,
		},
	}
}

func (s *baseSuite) createObjectStoreBlob(c *tc.C, path string) objectstore.UUID {
	uuid := objectstoretesting.GenObjectStoreUUID(c)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO object_store_metadata (uuid, sha_256, sha_384, size) VALUES (?, 'foo', 'bar', 42)
`, uuid.String())
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, `
INSERT INTO object_store_metadata_path (path, metadata_uuid) VALUES (?, ?)
`, path, uuid.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
	return uuid
}

func (s *baseSuite) addIAASApplicationArgForStorage(c *tc.C,
	name string,
	charmStorage []charm.Storage,
	directives []domainstorage.DirectiveArg,
) application.AddIAASApplicationArg {
	platform := deployment.Platform{
		Channel:      "666",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track:  "track",
		Risk:   "risk",
		Branch: "branch",
	}

	metadata := s.minimalMetadata(c, name)
	metadata.Storage = make(map[string]charm.Storage)
	for _, stor := range charmStorage {
		metadata.Storage[stor.Name] = stor
	}
	args := application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Charm: charm.Charm{
				Metadata:      metadata,
				Manifest:      s.minimalManifest(c),
				Source:        charm.CharmHubSource,
				ReferenceName: name,
				Revision:      42,
				Architecture:  architecture.ARM64,
			},
			CharmDownloadInfo: &charm.DownloadInfo{
				Provenance:         charm.ProvenanceDownload,
				CharmhubIdentifier: "ident-1",
				DownloadURL:        "http://example.com/charm",
				DownloadSize:       666,
			},
			Channel:           channel,
			StorageDirectives: directives,
		},
	}
	return args
}

func (s *baseSuite) createNamedIAASUnit(c *tc.C) (coreunit.Name, coreunit.UUID) {
	n, u := s.createNNamedIAASUnit(c, 1)
	return n[0], u[0]
}

func (s *baseSuite) createNNamedIAASUnit(c *tc.C, n int) ([]coreunit.Name, []coreunit.UUID) {
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
	_, unitUUIDS := s.createIAASApplicationWithNUnits(c, "foo", life.Alive, n)
	names := make([]coreunit.Name, 0, n)
	for _, unitUUID := range unitUUIDS {
		n, err := state.GetUnitNameForUUID(c.Context(), unitUUID)
		c.Assert(err, tc.ErrorIsNil)
		names = append(names, n)
	}
	return names, unitUUIDS
}

func (s *baseSuite) createNamedCAASUnit(c *tc.C) (coreunit.Name, coreunit.UUID) {
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
	_, unitUUIDS := s.createCAASApplicationWithNUnits(c, "foo", life.Alive, 1)
	name, err := state.GetUnitNameForUUID(c.Context(), unitUUIDS[0])
	c.Assert(err, tc.ErrorIsNil)
	return name, unitUUIDS[0]
}

func (s *baseSuite) createIAASApplication(c *tc.C, name string, l life.Life, units ...application.AddIAASUnitArg) coreapplication.UUID {
	return s.createIAASApplicationWithEndpointBindings(c, name, l, nil, units...)
}

func (s *baseSuite) createIAASApplicationWithNUnits(
	c *tc.C,
	name string,
	l life.Life,
	unitCount int,
) (coreapplication.UUID, []coreunit.UUID) {
	return s.createIAASApplicationWithNUnitsAndStorage(c, name, l, unitCount, nil)
}

func (s *baseSuite) createIAASApplicationWithNUnitsAndStorage(
	c *tc.C,
	name string,
	l life.Life,
	unitCount int,
	storage map[string]charm.Storage,
) (coreapplication.UUID, []coreunit.UUID) {
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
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
	units := make([]application.AddIAASUnitArg, unitCount)
	unitUUIDs := make([]coreunit.UUID, unitCount)
	for i := range unitCount {
		unitUUID := tc.Must(c, coreunit.NewUUID)
		unitUUIDs[i] = unitUUID
		netNodeUUID := tc.Must(c, domainnetwork.NewNetNodeUUID)
		units[i].MachineUUID = tc.Must(c, coremachine.NewUUID)
		units[i].MachineNetNodeUUID = netNodeUUID
		units[i].NetNodeUUID = netNodeUUID
		units[i].UnitUUID = unitUUID
	}

	appUUID, _, err := state.CreateIAASApplication(ctx, name, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name:    name,
					Storage: storage,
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
					ExtraBindings: map[string]charm.ExtraBinding{
						"extra": {
							Name: "extra",
						},
					},
				},
				Manifest:      s.minimalManifest(c),
				ReferenceName: name,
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
			Devices: map[string]devices.Constraints{
				"dev0": {
					Type:       devices.DeviceType("type0"),
					Count:      42,
					Attributes: map[string]string{"k0": "v0", "k1": "v1"},
				},
				"dev1": {
					Type:       devices.DeviceType("type1"),
					Count:      3,
					Attributes: map[string]string{"k2": "v2"},
				},
				"dev2": {
					Type:  devices.DeviceType("type2"),
					Count: 1974,
				},
			},
		},
	}, units)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = ? WHERE name = ?", l, name)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, "UPDATE unit SET life_id = ? WHERE application_uuid = ?", l, appUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	return appUUID, unitUUIDs
}

// createIAASApplicationWithReferenceName creates an IAAS application with the given
// reference name. In this way two applications can be created with the same charm config.
func (s *baseSuite) createIAASApplicationWithReferenceName(c *tc.C, name string, l life.Life, referenceName string, units ...application.AddIAASUnitArg) coreapplication.UUID {
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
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

	appUUID, _, err := state.CreateIAASApplication(ctx, name, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: name,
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
					ExtraBindings: map[string]charm.ExtraBinding{
						"extra": {
							Name: "extra",
						},
					},
				},
				Manifest:      s.minimalManifest(c),
				ReferenceName: referenceName,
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
			Devices: map[string]devices.Constraints{
				"dev0": {
					Type:       devices.DeviceType("type0"),
					Count:      42,
					Attributes: map[string]string{"k0": "v0", "k1": "v1"},
				},
				"dev1": {
					Type:       devices.DeviceType("type1"),
					Count:      3,
					Attributes: map[string]string{"k2": "v2"},
				},
				"dev2": {
					Type:  devices.DeviceType("type2"),
					Count: 1974,
				},
			},
		},
	}, units)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = ? WHERE name = ?", l, name)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, "UPDATE unit SET life_id = ? WHERE application_uuid = ?", l, appUUID.String())
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	return appUUID
}

func (s *baseSuite) createIAASApplicationWithEndpointBindings(
	c *tc.C,
	name string,
	l life.Life,
	bindings map[string]network.SpaceName,
	units ...application.AddIAASUnitArg,
) coreapplication.UUID {
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))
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

	appID, _, err := state.CreateIAASApplication(ctx, name, application.AddIAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: name,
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
					ExtraBindings: map[string]charm.ExtraBinding{
						"extra": {
							Name: "extra",
						},
					},
				},
				Manifest:      s.minimalManifest(c),
				ReferenceName: name,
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
			Devices: map[string]devices.Constraints{
				"dev0": {
					Type:       devices.DeviceType("type0"),
					Count:      42,
					Attributes: map[string]string{"k0": "v0", "k1": "v1"},
				},
				"dev1": {
					Type:       devices.DeviceType("type1"),
					Count:      3,
					Attributes: map[string]string{"k2": "v2"},
				},
				"dev2": {
					Type:  devices.DeviceType("type2"),
					Count: 1974,
				},
			},
			EndpointBindings: bindings,
		},
	}, units)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = ? WHERE name = ?", l, name)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, "UPDATE unit SET life_id = ? WHERE application_uuid = ?", l, appID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	return appID
}

func (s *baseSuite) createSubnetForCAASModel(c *tc.C) {
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		// Only insert the subnet it if doesn't exist.
		var rowCount int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM subnet`).Scan(&rowCount); err != nil {
			return err
		}
		if rowCount != 0 {
			return nil
		}

		subnetUUID := uuid.MustNewUUID().String()
		_, err := tx.ExecContext(ctx, "INSERT INTO subnet (uuid, cidr) VALUES (?, ?)", subnetUUID, "0.0.0.0/0")
		if err != nil {
			return err
		}
		subnetUUID2 := uuid.MustNewUUID().String()
		_, err = tx.ExecContext(ctx, "INSERT INTO subnet (uuid, cidr) VALUES (?, ?)", subnetUUID2, "::/0")
		return err
	})
	c.Assert(err, tc.ErrorIsNil)
}

func (s *baseSuite) createCAASApplicationWithNUnits(
	c *tc.C, name string, l life.Life, unitCount int,
) (coreapplication.UUID, []coreunit.UUID) {
	units := make([]application.AddCAASUnitArg, unitCount)
	unitUUIDs := make([]coreunit.UUID, unitCount)
	for i := range unitCount {
		unitUUID := tc.Must(c, coreunit.NewUUID)
		unitUUIDs[i] = unitUUID
		units[i] = application.AddCAASUnitArg{
			AddUnitArg: application.AddUnitArg{
				UnitUUID:    unitUUID,
				NetNodeUUID: tc.Must(c, domainnetwork.NewNetNodeUUID),
			},
		}
	}
	appUUID := s.createCAASApplication(
		c, name, l, units...,
	)
	return appUUID, unitUUIDs
}

func (s *baseSuite) createCAASApplication(c *tc.C, name string, l life.Life, units ...application.AddCAASUnitArg) coreapplication.UUID {
	s.createSubnetForCAASModel(c)
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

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

	appID, err := state.CreateCAASApplication(ctx, name, application.AddCAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: name,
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
					ExtraBindings: map[string]charm.ExtraBinding{
						"extra": {
							Name: "extra",
						},
					},
				},
				Manifest:      s.minimalManifest(c),
				ReferenceName: name,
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
			Devices: map[string]devices.Constraints{
				"dev0": {
					Type:       devices.DeviceType("type0"),
					Count:      42,
					Attributes: map[string]string{"k0": "v0", "k1": "v1"},
				},
				"dev1": {
					Type:       devices.DeviceType("type1"),
					Count:      3,
					Attributes: map[string]string{"k2": "v2"},
				},
				"dev2": {
					Type:  devices.DeviceType("type2"),
					Count: 1974,
				},
			},
		},
		Scale: len(units),
	}, units)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = ? WHERE name = ?", l, name)
		if err != nil {
			return err
		}

		_, err = tx.ExecContext(ctx, "UPDATE unit SET life_id = ? WHERE application_uuid = ?", l, appID)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	return appID
}

func (s *baseSuite) createCAASScalingApplication(c *tc.C, name string, l life.Life, scale int) coreapplication.UUID {
	s.createSubnetForCAASModel(c)
	state := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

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

	appID, err := state.CreateCAASApplication(ctx, name, application.AddCAASApplicationArg{
		BaseAddApplicationArg: application.BaseAddApplicationArg{
			Platform: platform,
			Channel:  channel,
			Charm: charm.Charm{
				Metadata: charm.Metadata{
					Name: name,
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
				Manifest:      s.minimalManifest(c),
				ReferenceName: name,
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
		Scale: scale,
	}, nil)
	c.Assert(err, tc.ErrorIsNil)

	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE application SET life_id = ? WHERE name = ?", l, name)
		return err
	})
	c.Assert(err, tc.ErrorIsNil)

	return appID
}

func (s *baseSuite) createMigratingApplication(c *tc.C, name string) (coreapplication.UUID, corecharm.ID) {
	st := NewState(s.TxnRunnerFactory(), s.modelUUID, clock.WallClock, loggertesting.WrapCheckLog(c))

	platform := deployment.Platform{
		Channel:      "666",
		OSType:       deployment.Ubuntu,
		Architecture: architecture.ARM64,
	}
	channel := &deployment.Channel{
		Track:  "track",
		Risk:   "risk",
		Branch: "branch",
	}
	ctx := c.Context()
	id := tc.Must(c, coreapplication.NewUUID)
	args := application.InsertApplicationArgs{
		ApplicationUUID: id.String(),
		Platform:        platform,
		Charm: charm.Charm{
			Metadata:      s.minimalMetadata(c, name),
			Manifest:      s.minimalManifest(c),
			Source:        charm.CharmHubSource,
			ReferenceName: name,
			Revision:      42,
			Architecture:  architecture.AMD64,
		},
		Scale:   1,
		Channel: channel,
		Config: map[string]application.AddApplicationConfig{
			"foo": {
				Value: "bar",
				Type:  charm.OptionString,
			},
		},
		Settings: application.ApplicationSettings{
			Trust: true,
		},
	}
	err := st.InsertMigratingApplication(ctx, "666", args)
	c.Assert(err, tc.ErrorIsNil)

	var charmID corecharm.ID
	err = s.TxnRunner().StdTxn(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT charm_uuid FROM application WHERE uuid = ?", id.String()).Scan(&charmID)
	})
	c.Assert(err, tc.ErrorIsNil)

	return id, charmID
}

func (s *baseSuite) getApplicationUnits(c *tc.C, appUUID coreapplication.UUID) []coreunit.UUID {
	var dbVals []string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		dbVals = nil

		rows, err := tx.QueryContext(ctx, "SELECT uuid FROM unit WHERE application_uuid = ?", appUUID.String())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var uuid string
			if err := rows.Scan(&uuid); err != nil {
				return err
			}
			dbVals = append(dbVals, uuid)
		}
		return rows.Err()
	})
	c.Assert(err, tc.ErrorIsNil)
	return transform.Slice(dbVals, func(u string) coreunit.UUID { return coreunit.UUID(u) })
}

func (s *baseSuite) assertApplication(
	c *tc.C,
	name string,
	platform deployment.Platform,
	channel *deployment.Channel,
	scale application.ScaleState,
	available bool,
) {
	var (
		gotName      string
		gotUUID      string
		gotCharmUUID string
		gotPlatform  deployment.Platform
		gotChannel   deployment.Channel
		gotScale     application.ScaleState
		gotAvailable bool
	)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT uuid, charm_uuid, name FROM application WHERE name=?", name).Scan(&gotUUID, &gotCharmUUID, &gotName)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT scale, scaling, scale_target FROM application_scale WHERE application_uuid=?", gotUUID).
			Scan(&gotScale.Scale, &gotScale.Scaling, &gotScale.ScaleTarget)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT channel, os_id, architecture_id FROM application_platform WHERE application_uuid=?", gotUUID).
			Scan(&gotPlatform.Channel, &gotPlatform.OSType, &gotPlatform.Architecture)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT track, risk, branch FROM application_channel WHERE application_uuid=?", gotUUID).
			Scan(&gotChannel.Track, &gotChannel.Risk, &gotChannel.Branch)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		err = tx.QueryRowContext(ctx, "SELECT available FROM charm WHERE uuid=?", gotCharmUUID).Scan(&gotAvailable)
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Check(gotName, tc.Equals, name)
	c.Check(gotPlatform, tc.DeepEquals, platform)
	c.Check(gotScale, tc.DeepEquals, scale)
	c.Check(gotAvailable, tc.Equals, available)

	// Channel is optional, so we need to check it separately.
	if channel != nil {
		c.Check(gotChannel, tc.DeepEquals, *channel)
	} else {
		// Ensure it's empty if the original origin channel isn't set.
		// Prevent the db from sending back bogus values.
		c.Check(gotChannel, tc.DeepEquals, deployment.Channel{})
	}
}

func (s *baseSuite) addUnit(c *tc.C, unitName coreunit.Name, appUUID coreapplication.UUID) coreunit.UUID {
	return s.addUnitWithLife(c, unitName, appUUID, life.Alive)
}

func (s *baseSuite) addUnitWithLife(c *tc.C, unitName coreunit.Name, appUUID coreapplication.UUID, l life.Life) coreunit.UUID {
	unitUUID := coreunittesting.GenUnitUUID(c)
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		netNodeUUID := uuid.MustNewUUID().String()
		_, err := tx.Exec(`
INSERT INTO net_node (uuid)
VALUES (?)
`, netNodeUUID)
		if err != nil {
			return err
		}

		_, err = tx.Exec(`
INSERT INTO unit (uuid, name, life_id, net_node_uuid, application_uuid, charm_uuid)
SELECT ?, ?, ?, ?, uuid, charm_uuid
FROM application
WHERE uuid = ?
`, unitUUID, unitName, l, netNodeUUID, appUUID)
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return unitUUID
}

func (s *baseSuite) addMachineToUnit(c *tc.C, unitUUID coreunit.UUID) (coremachine.Name, coremachine.UUID) {
	machineUUID := coremachinetesting.GenUUID(c)
	machineName := coremachine.Name("0")
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.Exec(`
INSERT INTO machine (uuid, name, life_id, net_node_uuid)
SELECT ?, ?, ?, net_node_uuid
FROM unit
WHERE uuid = ?
`, machineUUID, machineName, 0 /* alive */, unitUUID)
		if err != nil {
			return err
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)
	return machineName, machineUUID
}

func (s *baseSuite) assertUnitPrincipal(c *tc.C, principalUUID coreunit.UUID, subordinateName coreunit.Name) {
	var foundPrincipalUUID string
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRow(`
SELECT u1.uuid
FROM unit u1
JOIN unit_principal up ON up.principal_uuid = u1.uuid
JOIN unit u2 ON u2.uuid = up.unit_uuid
WHERE u2.name = ?
`, subordinateName).Scan(&foundPrincipalUUID)
	})
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(foundPrincipalUUID, tc.Equals, principalUUID.String())
}

func (s *baseSuite) setUnitLife(c *tc.C, uuid coreunit.UUID, life life.Life) {
	_, err := s.DB().ExecContext(
		c.Context(),
		"UPDATE unit SET life_id = ? WHERE uuid = ?",
		int(life),
		uuid.String(),
	)
	c.Assert(err, tc.ErrorIsNil)
}

// addSpaceReturningName ensures a space with the given name exists in the database,
// creating it if necessary, and returns its name.
func (s *baseSuite) addSpaceReturningName(c *tc.C, name string) network.SpaceName {
	s.addSpace(c, name)
	return network.SpaceName(name)
}

// addSpace ensures a space with the given name exists in the database,
// creating it if necessary, and returns its name.
func (s *baseSuite) addSpace(c *tc.C, name string) string {
	spaceUUID := networktesting.GenSpaceUUID(c).String()
	err := s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO space (uuid, name)
VALUES (?, ?)`, spaceUUID, name)
		return errors.Capture(err)
	})
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("(Arrange) Failed to add a space: %v", err))
	return spaceUUID
}

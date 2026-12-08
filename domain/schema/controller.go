// Copyright 2022 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"embed"
	"fmt"
	"strings"

	"github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/core/semversion"
	coreversion "github.com/juju/juju/core/version"
	"github.com/juju/juju/domain/access/authorisation"
	"github.com/juju/juju/domain/schema/controller/triggers"
)

//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/cloud-triggers.gen.go -package=triggers -tables=cloud,cloud_ca_cert,cloud_credential,cloud_credential_attribute
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/controller-triggers.gen.go -package=triggers -tables=controller_config,controller_node,external_controller,controller_api_address,controller_agent_address,controller_client_address,controller_peer_address
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/migration-triggers.gen.go -package=triggers -tables=model_migration_export,model_migration_export_phase,model_migration_export_minion_sync,model_migration_import
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/upgrade-triggers.gen.go -package=triggers -tables=upgrade_info,upgrade_info_controller_node
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/objectstore-triggers.gen.go -package=triggers -tables=object_store_metadata_path,object_store_drain_info,object_store_backend
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/secret-triggers.gen.go -package=triggers -tables=secret_backend_rotation,model_secret_backend
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/model-triggers.gen.go -package=triggers -tables=model
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/model-authorized-keys-triggers.gen.go -package=triggers -tables=model_authorized_keys
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/user-authentication-triggers.gen.go -package=triggers -tables=user_authentication
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/logging-triggers.gen.go -package=triggers -tables=logging_loki_config
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/tracing-triggers.gen.go -package=triggers -tables=workload_tracing_config
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/model-database-deletion-triggers.gen.go -package=triggers -tables=model_database_deletion
//go:generate go run ./../../generate/triggergen -db=controller -destination=./controller/triggers/ssh-triggers.gen.go -package=triggers -tables=controller_ssh_server_port

//go:embed controller/sql/*.sql
var controllerSchemaDir embed.FS

const (
	tableExternalController tableNamespaceID = iota + reservedCustomNamespaceIDOffset
	tableControllerNode
	tableControllerConfig
	tableControllerAPIAddress
	tableModelMigrationExport
	tableModelMigrationExportPhase
	tableUpgradeInfo
	tableCloud
	tableCloudCACert
	tableCloudCredential
	tableCloudCredentialAttribute
	tableUpgradeInfoControllerNode
	tableObjectStoreMetadata
	tableObjectStoreDrainInfo
	tableSecretBackendRotation
	tableModelSecretBackend
	tableModelMetadata
	tableModelAuthorizedKeys
	tableUserAuthentication
	tableObjectStoreBackend
	tableLoggingLokiConfig
	tableModelMigrationExportMinionSync
	tableWorkloadTracingConfig
	tableModelDatabaseDeletion
	tableModelMigrationImport
	tableControllerAgentAddress
	tableControllerClientAddress
	tableControllerPeerAddress
	tableControllerSSHServerPort
)

// controllerPostPatchFilesByVersion is used to categorise the post patch files
// to particular versions of Juju. To include a new post patch file, it must be
// added to the list for the version in which it is first applied.
//
// Also, post-patch files are only applicable for differences in patch versions
// within the same major.minor version. So all entries should be of the same
// major.minor version as the current version. The full version is only included
// for clarity of reading
var controllerPostPatchFilesByVersion = []struct {
	version semversion.Number
	files   []string
}{}

// ControllerDDL is used to create the controller database schema at bootstrap.
func ControllerDDL() *schema.Schema {
	return ControllerDDLForVersion(coreversion.Current)
}

// ControllerDDLForVersion returns the controller database schema for the
// specified version. The version must match the current major.minor version
func ControllerDDLForVersion(version semversion.Number) *schema.Schema {
	if version.Major != coreversion.Current.Major || version.Minor != coreversion.Current.Minor {
		panic("Cannot return the controller DDL for a different major.minor version")
	}

	patches, err := readPatches(controllerSchemaDir, "controller/sql")
	if err != nil {
		panic(err)
	}

	patches = append(patches, openFGAModelV1Patch)

	// Changestream triggers.
	patches = append(patches,
		triggers.ChangeLogTriggersForCloud("uuid", tableCloud),
		triggers.ChangeLogTriggersForCloudCaCert("cloud_uuid", tableCloudCACert),
		triggers.ChangeLogTriggersForCloudCredential("uuid", tableCloudCredential),
		triggers.ChangeLogTriggersForCloudCredentialAttribute("cloud_credential_uuid", tableCloudCredentialAttribute),
		triggers.ChangeLogTriggersForExternalController("uuid", tableExternalController),
		triggers.ChangeLogTriggersForControllerConfig("key", tableControllerConfig),
		triggers.ChangeLogTriggersForControllerNode("controller_id", tableControllerNode),
		triggers.ChangeLogTriggersForControllerApiAddress("controller_id", tableControllerAPIAddress),
		triggers.ChangeLogTriggersForControllerAgentAddress("uuid", tableControllerAgentAddress),
		triggers.ChangeLogTriggersForControllerClientAddress("uuid", tableControllerClientAddress),
		triggers.ChangeLogTriggersForControllerPeerAddress("controller_id", tableControllerPeerAddress),
		triggers.ChangeLogTriggersForModelMigrationExport("model_uuid", tableModelMigrationExport),
		triggers.ChangeLogTriggersForModelMigrationExportPhase("model_uuid", tableModelMigrationExportPhase),
		triggers.ChangeLogTriggersForModelMigrationExportMinionSync("migration_uuid", tableModelMigrationExportMinionSync),
		triggers.ChangeLogTriggersForModelMigrationImport("model_uuid", tableModelMigrationImport),
		triggers.ChangeLogTriggersForUpgradeInfo("uuid", tableUpgradeInfo),
		triggers.ChangeLogTriggersForUpgradeInfoControllerNode("upgrade_info_uuid", tableUpgradeInfoControllerNode),
		triggers.ChangeLogTriggersForObjectStoreMetadataPath("path", tableObjectStoreMetadata),
		triggers.ChangeLogTriggersForObjectStoreDrainInfo("uuid", tableObjectStoreDrainInfo),
		triggers.ChangeLogTriggersForSecretBackendRotation("backend_uuid", tableSecretBackendRotation),
		triggers.ChangeLogTriggersForModelSecretBackend("model_uuid", tableModelSecretBackend),
		triggers.ChangeLogTriggersForModel("uuid", tableModelMetadata),
		triggers.ChangeLogTriggersForModelAuthorizedKeys("model_uuid", tableModelAuthorizedKeys),
		triggers.ChangeLogTriggersForUserAuthentication("user_uuid", tableUserAuthentication),
		triggers.ChangeLogTriggersForObjectStoreBackend("uuid", tableObjectStoreBackend),
		triggers.ChangeLogTriggersForLoggingLokiConfig("uuid", tableLoggingLokiConfig),
		triggers.ChangeLogTriggersForWorkloadTracingConfig("key", tableWorkloadTracingConfig),
		triggers.ChangeLogTriggersForModelDatabaseDeletion("namespace", tableModelDatabaseDeletion),
		triggers.ChangeLogTriggersForControllerSshServerPort("port", tableControllerSSHServerPort),
	)

	// Generic triggers.
	patches = append(patches,
		// We need to ensure that the internal and kubernetes backends are
		// immutable after they are created by the controller during bootstrap
		// time. Immutability is origin based: only built-in backends
		// (origin_id 0) are immutable, user-created backends are not.
		triggersForImmutableTable("secret_backend",
			"OLD.origin_id = 0",
			"built-in secret backends are immutable"),
	)

	var postPatchFiles []string
	for _, postPatch := range controllerPostPatchFilesByVersion {
		if postPatch.version.Compare(version) <= 0 {
			postPatchFiles = append(postPatchFiles, postPatch.files...)
		}
	}
	postPatches, err := readPostPatches(controllerSchemaDir, "controller/sql", postPatchFiles)
	if err != nil {
		panic(err)
	}

	ctrlSchema := schema.New()
	for _, fn := range patches {
		ctrlSchema.Add(fn())
	}

	for _, fn := range postPatches {
		ctrlSchema.Add(fn())
	}

	return ctrlSchema
}

func openFGAModelV1Patch() schema.Patch {
	modelJSON, err := authorisation.ModelV1JSON()
	if err != nil {
		panic(err)
	}
	return schema.MakePatch(fmt.Sprintf(`
INSERT INTO openfga_authorization_model (store_id, model_id, model)
VALUES ('%s', '%s', '%s');
`, authorisation.StoreID, authorisation.ModelV1ID, strings.ReplaceAll(modelJSON, "'", "''")))
}

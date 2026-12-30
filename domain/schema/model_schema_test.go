// Copyright 2023 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"strings"
	"testing"

	"github.com/juju/collections/set"
	"github.com/juju/tc"
	"github.com/juju/utils/v4"
	_ "github.com/mattn/go-sqlite3"

	charmtesting "github.com/juju/juju/core/charm/testing"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/core/version"
)

type modelSchemaSuite struct {
	schemaBaseSuite
}

func TestModelSchemaSuite(t *testing.T) {
	tc.Run(t, &modelSchemaSuite{})
}

func (s *modelSchemaSuite) TestAgentVersionViewsWithoutAndWithTarget(c *tc.C) {
	s.applyDDL(c, ModelDDL())
	s.assertExecSQL(c, `INSERT INTO charm (uuid, reference_name, source_id, architecture_id)
VALUES ('charm', 'mysql', 0, 0)`)
	s.assertExecSQL(c, `INSERT INTO application (uuid, charm_uuid, name, life_id, space_uuid)
VALUES ('app', 'charm', 'mysql', 0, ?)`, network.AlphaSpaceId)
	s.assertExecSQL(c, `INSERT INTO net_node (uuid) VALUES ('machine-node'), ('unit-node')`)
	s.assertExecSQL(c, `INSERT INTO machine (uuid, name, net_node_uuid, life_id)
VALUES ('machine', '0', 'machine-node', 0)`)
	s.assertExecSQL(c, `INSERT INTO unit (uuid, life_id, name, application_uuid, net_node_uuid, charm_uuid)
VALUES ('unit', 0, 'mysql/0', 'app', 'unit-node', 'charm')`)
	s.assertExecSQL(c, `INSERT INTO machine_agent_version (machine_uuid, version, architecture_id)
VALUES ('machine', '4.1.0', 0)`)
	s.assertExecSQL(c, `INSERT INTO unit_agent_version (unit_uuid, version, architecture_id)
VALUES ('unit', '4.1.0', 0)`)

	var machines, units int
	err := s.DB().QueryRowContext(c.Context(), `SELECT
(SELECT COUNT(*) FROM v_machine_target_agent_version),
(SELECT COUNT(*) FROM v_unit_target_agent_version)`).Scan(&machines, &units)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 0)
	c.Check(units, tc.Equals, 0)

	s.assertExecSQL(c, `INSERT INTO agent_version (stream_id, target_version, latest_version)
VALUES (0, '4.2.0', '4.2.0')`)
	err = s.DB().QueryRowContext(c.Context(), `SELECT
(SELECT COUNT(*) FROM v_machine_target_agent_version WHERE machine_uuid = 'machine' AND version = '4.1.0' AND target_version = '4.2.0'),
(SELECT COUNT(*) FROM v_unit_target_agent_version WHERE unit_uuid = 'unit' AND version = '4.1.0' AND target_version = '4.2.0')`).Scan(&machines, &units)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(machines, tc.Equals, 1)
	c.Check(units, tc.Equals, 1)
}

func (s *modelSchemaSuite) TestCheckNoPatchFilesForNonMatchingMajorMinor(c *tc.C) {
	for _, postPatch := range modelPostPatchFilesByVersion {
		if postPatch.version.Major != version.Current.Major || postPatch.version.Minor != version.Current.Minor {
			c.Fatalf("found post-patch file for version %v, but current version is %v", postPatch.version, version.Current)
		}
	}
}

func (s *modelSchemaSuite) TestCheckNoUnusedPostPatchFiles(c *tc.C) {
	encodedPatches := set.NewStrings()
	for _, postPatch := range modelPostPatchFilesByVersion {
		encodedPatches = encodedPatches.Union(set.NewStrings(postPatch.files...))
	}

	embedded, err := modelSchemaDir.ReadDir("model/sql")
	c.Assert(err, tc.ErrorIsNil)

	embeddedPatches := set.NewStrings()
	for _, entry := range embedded {
		name := entry.Name()
		if !strings.HasSuffix(name, ".PATCH.sql") {
			continue
		}
		embeddedPatches.Add(name)
	}

	unused := embeddedPatches.Difference(encodedPatches)
	c.Assert(unused.Size(), tc.Equals, 0, tc.Commentf("update modelPostPatchFilesByVersion, unused post-patch files: %v", unused.SortedValues()))
}

func (s *modelSchemaSuite) TestApplyDDLIdempotent(c *tc.C) {
	s.applyDDL(c, ModelDDL())
	s.reapplyDDL(c, ModelDDL())
}

func (s *modelSchemaSuite) TestModelDDLForVersionsApplyCumulatively(c *tc.C) {
	current := version.Current
	if current.Patch == 0 || len(modelPostPatchFilesByVersion) == 0 {
		c.Skip("no patches to test")
	}

	version := version.Current
	version.Patch = 0
	initalPatches := ModelDDLForVersion(version)
	s.applyDDL(c, initalPatches)

	for _, postPatch := range modelPostPatchFilesByVersion {
		ddl := ModelDDLForVersion(postPatch.version)
		c.Logf("Applying model DDL for version %v", postPatch.version)
		s.reapplyDDL(c, ddl)
	}
}

func (s *modelSchemaSuite) TestModelTables(c *tc.C) {
	s.applyDDL(c, ModelDDL())

	// Ensure that each table is present.
	expected := set.NewStrings(
		// Application
		"application",
		"application_agent",
		"application_channel",
		"application_config_hash",
		"application_config",
		"application_constraint",
		"application_controller",
		"application_exposed_endpoint_cidr",
		"application_exposed_endpoint_space",
		"application_k8s_resources_managed",
		"application_platform",
		"application_scale",
		"application_setting",
		"application_status",
		"application_workload_version",
		"device_constraint_attribute",
		"device_constraint",
		"k8s_service",
		"operator_status",
		"workload_status_value",

		// Annotations
		"annotation_application",
		"annotation_charm",
		"annotation_machine",
		"annotation_unit",
		"annotation_model",
		"annotation_storage_instance",
		"annotation_storage_filesystem",
		"annotation_storage_volume",

		// Block commands
		"block_command",
		"block_command_type",

		// Life
		"life",

		// Password
		"password_hash_algorithm",

		// Change log
		"change_log",
		"change_log_edit_type",
		"change_log_namespace",
		"change_log_witness",

		// Model
		"model",
		"model_agent",
		"model_life",
		"agent_stream",
		"agent_version",

		// Model config
		"model_config",
		"model_constraint",
		"model_migrating",

		// Model migration
		"log_transfer_progress",

		// Object store metadata
		"object_store_metadata",
		"object_store_metadata_path",
		"object_store_placement",

		// Node
		"fqdn_address",
		"hostname_address",
		"instance_tag",
		"net_node_fqdn_address",
		"net_node_hostname_address",
		"net_node",
		"network_address_scope",

		// Link layer device
		"link_layer_device",
		"link_layer_device_dns_domain",
		"link_layer_device_dns_address",
		"link_layer_device_parent",
		"link_layer_device_route",
		"link_layer_device_type",
		"provider_link_layer_device",
		"virtual_port_type",

		// Network address
		"ip_address_scope",
		"ip_address",
		"ip_address_type",
		"ip_address_origin",
		"ip_address_config_type",
		"provider_ip_address",

		// Unit
		"k8s_pod_port",
		"k8s_pod_status_value",
		"k8s_pod_status",
		"k8s_pod",
		"unit_agent_status_value",
		"unit_agent_status",
		"unit_agent_presence",
		"unit_agent_version",
		"unit_principal",
		"unit_state_charm",
		"unit_state_relation",
		"unit_state",
		"ssh_connection_request",
		"unit_workload_status",
		"unit_workload_version",
		"ssh_key_algorithm_type",
		"unit_virtual_ssh_host_key",
		"unit",

		// Resolve
		"unit_resolved",
		"resolve_mode",

		// Constraint
		"constraint",
		"constraint_tag",
		"constraint_space",
		"constraint_zone",

		// Machine
		"container_type",
		"machine",
		"machine_agent_presence",
		"machine_agent_version",
		"machine_cloud_instance_status_value",
		"machine_cloud_instance_status",
		"machine_cloud_instance",
		"machine_constraint",
		"machine_container_type",
		"machine_filesystem",
		"machine_lxd_profile",
		"machine_manual",
		"machine_parent",
		"machine_placement_scope",
		"machine_platform",
		"machine_placement",
		"machine_reprovision",
		"machine_requires_reboot",
		"machine_ssh_host_key",
		"machine_virtual_ssh_host_key",
		"machine_status_value",
		"machine_status",
		"machine_volume",

		// Charm
		"architecture",
		"charm_action",
		"charm_category",
		"charm_config_type",
		"charm_config",
		"charm_container_mount",
		"charm_container",
		"charm_device",
		"charm_download_info",
		"charm_extra_binding",
		"charm_hash",
		"charm_manifest_base",
		"charm_metadata",
		"charm_provenance",
		"charm_relation_role",
		"charm_relation_scope",
		"charm_relation",
		"charm_resource_kind",
		"charm_resource",
		"charm_run_as_kind",
		"charm_scriptlet",
		"charm_source",
		"charm_storage_kind",
		"charm_storage_property",
		"charm_storage",
		"charm_tag",
		"charm_term",
		"charm",
		"hash_kind",
		"os",

		// Resources
		"application_resource",
		"pending_application_resource",
		"resource_container_image_metadata_store",
		"resource_file_store",
		"resource_image_store",
		"resource_origin_type",
		"resource_retrieved_by_type",
		"resource_retrieved_by",
		"resource_state",
		"resource",
		"unit_resource",

		// Space
		"provider_space",
		"space",

		// Subnet
		"availability_zone_subnet",
		"availability_zone",
		"provider_network_subnet",
		"provider_network",
		"provider_subnet",
		"subnet",

		// Block device
		"block_device_link_device",
		"block_device",
		"block_device_provenance",

		// Storage
		"application_storage_directive",
		"model_storage_pool",
		"storage_attachment",
		"storage_filesystem_attachment",
		"storage_filesystem",
		"storage_filesystem_status",
		"storage_filesystem_status_value",
		"storage_instance",
		"storage_instance_filesystem",
		"storage_instance_volume",
		"storage_kind",
		"storage_pool_attribute",
		"storage_pool",
		"storage_pool_origin",
		"storage_provision_scope",
		"storage_unit_owner",
		"storage_volume_attachment_plan_attr",
		"storage_volume_attachment_plan",
		"storage_volume_attachment",
		"storage_volume_device_type",
		"storage_volume",
		"storage_volume_status",
		"storage_volume_status_value",
		"unit_storage_directive",

		// Secret
		"secret_rotate_policy",
		"secret",
		"secret_reference",
		"secret_metadata",
		"secret_rotation",
		"secret_value_ref",
		"secret_deleted_value_ref",
		"secret_content",
		"secret_revision",
		"secret_revision_obsolete",
		"secret_revision_expire",
		"secret_application_owner",
		"secret_model_owner",
		"secret_unit_owner",
		"secret_unit_consumer",
		"secret_remote_unit_consumer",
		"secret_permission",
		"secret_role",
		"secret_reservation",
		"secret_backend_issued_token",
		"secret_grant_subject_type",
		"secret_grant_scope_type",

		// Opened Ports
		"protocol",
		"port_range",

		// Relations
		"application_endpoint",
		"application_extra_endpoint",
		"relation_application_setting",
		"relation_application_settings_hash",
		"relation_endpoint",
		"relation_status_type",
		"relation_status",
		"relation_unit_setting",
		"relation_unit_settings_hash",
		"relation_unit_setting_archive",
		"relation_unit_departure",
		"relation_unit",
		"relation",
		"relation_network_ingress",
		"relation_network_egress",

		// Cleanup
		"removal_type",
		"removal",

		// Sequence
		"sequence",

		// Agent binary store.
		"agent_binary_store",

		// Offers
		"offer",
		"offer_endpoint",

		// Remote Application
		"application_remote_consumer",
		"application_remote_offerer",
		"application_remote_offerer_status",
		"application_remote_offerer_relation_macaroon",
		"offer_connection",

		// Operations
		"operation_action",
		"operation_machine_task",
		"operation",
		"operation_task",
		"operation_task_log",
		"operation_task_output",
		"operation_task_status",
		"operation_task_status_value",
		"operation_unit_task",
		"operation_parameter",

		// Generation
		"committed_generation",
		"committed_generation_application",
		"committed_generation_charm",
		"committed_generation_config",
		"committed_generation_resource",
		"generation",
		"generation_tracking_mode",
		"generation_application",
		"generation_unit",
	)
	got := readEntityNames(c, s.DB(), "table")
	wanted := expected.Union(internalTableNames)
	c.Assert(got, tc.SameContents, wanted.SortedValues(), tc.Commentf(
		"additive: %v, deletion: %v",
		set.NewStrings(got...).Difference(wanted).SortedValues(),
		wanted.Difference(set.NewStrings(got...)).SortedValues(),
	))
}

func (s *modelSchemaSuite) TestModelViews(c *tc.C) {
	c.Logf("Committing schema DDL")

	s.applyDDL(c, ModelDDL())

	// Ensure that each view is present.
	expected := set.NewStrings(
		"v_application_charm_download_info",
		"v_application_config",
		"v_application_constraint",
		"v_application_endpoint",
		"v_application_endpoint_uuid",
		"v_application_exposed_endpoint",
		"v_application_origin",
		"v_application_platform_channel",
		"v_application_resource",
		"v_application_subordinate",
		"v_charm_annotation_index",
		"v_charm_config",
		"v_charm_container",
		"v_charm_manifest",
		"v_charm_metadata",
		"v_charm_relation",
		"v_charm_resource",
		"v_charm_storage",
		"v_constraint",
		"v_endpoint",
		"v_hardware_characteristics",
		"v_ip_address_with_names",
		"v_ip_address_selection",
		"v_machine_agent_version",
		"v_machine_cloud_instance_status",
		"v_machine_constraint",
		"v_machine_platform",
		"v_machine_status",
		"v_machine_target_agent_version",
		"v_machine_is_controller",
		"v_model_config",
		"v_model_constraint_space",
		"v_model_constraint_tag",
		"v_model_constraint_zone",
		"v_model_constraint",
		"v_model_metrics",
		"v_object_store_metadata",
		"v_offer_detail",
		"v_port_range",
		"v_relation_endpoint",
		"v_relation_endpoint_identifier",
		"v_relation_status",
		"v_resource",
		"v_revision_updater_application_unit",
		"v_revision_updater_application",
		"v_secret_permission",
		"v_space_subnet",
		"v_unit_agent_status",
		"v_unit_attribute",
		"v_unit_password_hash",
		"v_unit_resource",
		"v_unit_target_agent_version",
		"v_unit_workload_status",
		"v_unit_workload_agent_status",
		"v_full_unit_status",
		"v_agent_binary_store",
		"v_all_unit_address",
		"v_unit_relation_network",
		"v_secret_metadata",
		"v_secret_owner",
	)
	got := readEntityNames(c, s.DB(), "view")
	c.Assert(got, tc.SameContents, expected.SortedValues(), tc.Commentf(
		"additive: %v, deletion: %v",
		set.NewStrings(got...).Difference(expected).SortedValues(),
		expected.Difference(set.NewStrings(got...)).SortedValues(),
	))
}

func (s *modelSchemaSuite) TestModelTriggers(c *tc.C) {
	s.applyDDL(c, ModelDDL())

	// Expected changelog triggers. Additional triggers are not included and
	// can be added to the addition list.
	expected := set.NewStrings(
		"trg_log_agent_version_update",

		"trg_log_application_delete",
		"trg_log_application_insert",
		"trg_log_application_update",

		"trg_log_application_config_hash_delete",
		"trg_log_application_config_hash_insert",
		"trg_log_application_config_hash_update",

		"trg_log_application_setting_delete",
		"trg_log_application_setting_insert",
		"trg_log_application_setting_update",

		"trg_log_application_endpoint_delete",
		"trg_log_application_endpoint_insert",
		"trg_log_application_endpoint_update",

		"trg_log_application_exposed_endpoint_cidr_delete",
		"trg_log_application_exposed_endpoint_cidr_insert",
		"trg_log_application_exposed_endpoint_cidr_update",

		"trg_log_application_exposed_endpoint_space_delete",
		"trg_log_application_exposed_endpoint_space_insert",
		"trg_log_application_exposed_endpoint_space_update",

		"trg_log_application_scale_delete",
		"trg_log_application_scale_insert",
		"trg_log_application_scale_update",

		"trg_log_block_device_delete",
		"trg_log_block_device_insert",
		"trg_log_block_device_update",

		"trg_log_charm_delete",
		"trg_log_charm_insert",
		"trg_log_charm_update",

		"trg_log_fqdn_address_delete",
		"trg_log_fqdn_address_insert",
		"trg_log_fqdn_address_update",
		"trg_log_net_node_fqdn_address_delete",
		"trg_log_net_node_fqdn_address_insert",
		"trg_log_net_node_fqdn_address_update",
		"trg_log_k8s_service_delete",
		"trg_log_k8s_service_insert",
		"trg_log_k8s_service_update",
		"trg_log_ip_address_delete",
		"trg_log_ip_address_insert",
		"trg_log_ip_address_update",
		"trg_log_link_layer_device_delete",
		"trg_log_link_layer_device_insert",
		"trg_log_link_layer_device_update",
		"trg_log_space_delete",
		"trg_log_space_insert",
		"trg_log_space_update",

		"trg_log_machine_cloud_instance_delete",
		"trg_log_machine_cloud_instance_insert",
		"trg_log_machine_cloud_instance_update",

		"trg_log_machine_delete",
		"trg_log_machine_insert",
		"trg_log_machine_update",

		"trg_log_machine_lxd_profile_delete",
		"trg_log_machine_lxd_profile_insert",
		"trg_log_machine_lxd_profile_update",

		"trg_log_machine_requires_reboot_delete",
		"trg_log_machine_requires_reboot_insert",
		"trg_log_machine_requires_reboot_update",
		"trg_log_machine_ssh_host_key_delete",
		"trg_log_machine_ssh_host_key_insert",
		"trg_log_machine_ssh_host_key_update",

		"trg_log_machine_reprovision_delete",
		"trg_log_machine_reprovision_insert",
		"trg_log_machine_reprovision_update",

		"trg_log_ssh_connection_request_delete",
		"trg_log_ssh_connection_request_insert",
		"trg_log_ssh_connection_request_update",

		"trg_log_model_config_delete",
		"trg_log_model_config_insert",
		"trg_log_model_config_update",

		"trg_log_object_store_metadata_path_delete",
		"trg_log_object_store_metadata_path_insert",
		"trg_log_object_store_metadata_path_update",

		"trg_log_port_range_delete",
		"trg_log_port_range_insert",
		"trg_log_port_range_update",

		"trg_log_secret_deleted_value_ref_delete",
		"trg_log_secret_deleted_value_ref_insert",
		"trg_log_secret_deleted_value_ref_update",

		"trg_log_secret_metadata_delete",
		"trg_log_secret_metadata_insert",
		"trg_log_secret_metadata_update",

		"trg_log_secret_reference_delete",
		"trg_log_secret_reference_insert",
		"trg_log_secret_reference_update",

		"trg_log_secret_revision_delete",
		"trg_log_secret_revision_insert",
		"trg_log_secret_revision_update",

		"trg_log_secret_revision_expire_delete",
		"trg_log_secret_revision_expire_insert",
		"trg_log_secret_revision_expire_update",

		"trg_log_secret_revision_obsolete_delete",
		"trg_log_secret_revision_obsolete_insert",
		"trg_log_secret_revision_obsolete_update",

		"trg_log_secret_rotation_delete",
		"trg_log_secret_rotation_insert",
		"trg_log_secret_rotation_update",

		"trg_log_storage_filesystem_insert_life_machine_provisioning_on_attachment",
		"trg_log_storage_filesystem_update_life_machine_provisioning",
		"trg_log_storage_filesystem_delete_life_machine_provisioning_last_attachment",

		"trg_log_storage_filesystem_insert_life_model_provisioning",
		"trg_log_storage_filesystem_update_life_model_provisioning",
		"trg_log_storage_filesystem_delete_life_model_provisioning",

		"trg_log_custom_filesystem_provider_id_model_provisioning",

		"trg_log_storage_filesystem_attachment_insert_life_machine_provisioning",
		"trg_log_storage_filesystem_attachment_update_life_machine_provisioning",
		"trg_log_storage_filesystem_attachment_delete_life_machine_provisioning",

		"trg_log_storage_filesystem_attachment_insert_life_model_provisioning",
		"trg_log_storage_filesystem_attachment_update_life_model_provisioning",
		"trg_log_storage_filesystem_attachment_delete_life_model_provisioning",

		"trg_log_custom_filesystem_attachment_provider_id_model_provisioning",

		"trg_log_storage_volume_insert_life_machine_provisioning_on_attachment",
		"trg_log_storage_volume_update_life_machine_provisioning",
		"trg_log_storage_volume_delete_life_machine_provisioning_last_attachment",

		"trg_log_storage_volume_insert_life_model_provisioning",
		"trg_log_storage_volume_update_life_model_provisioning",
		"trg_log_storage_volume_delete_life_model_provisioning",

		"trg_log_storage_volume_attachment_insert_life_machine_provisioning",
		"trg_log_storage_volume_attachment_update_life_machine_provisioning",
		"trg_log_storage_volume_attachment_delete_life_machine_provisioning",

		"trg_log_storage_volume_attachment_insert_life_model_provisioning",
		"trg_log_storage_volume_attachment_update_life_model_provisioning",
		"trg_log_storage_volume_attachment_delete_life_model_provisioning",

		"trg_log_storage_volume_attachment_plan_insert_life_machine_provisioning",
		"trg_log_storage_volume_attachment_plan_update_life_machine_provisioning",
		"trg_log_storage_volume_attachment_plan_delete_life_machine_provisioning",

		"trg_log_custom_storage_attachment_block_device_link_device_delete",
		"trg_log_custom_storage_attachment_block_device_link_device_insert",
		"trg_log_custom_storage_attachment_block_device_link_device_update",
		"trg_log_custom_storage_attachment_block_device_update",
		"trg_log_custom_storage_attachment_lifecycle_delete",
		"trg_log_custom_storage_attachment_lifecycle_update",
		"trg_log_custom_storage_attachment_storage_filesystem_attachment_delete",
		"trg_log_custom_storage_attachment_storage_filesystem_attachment_insert",
		"trg_log_custom_storage_attachment_storage_filesystem_attachment_update",
		"trg_log_custom_storage_attachment_storage_instance_filesystem_insert",
		"trg_log_custom_storage_attachment_storage_instance_volume_insert",
		"trg_log_custom_storage_attachment_storage_volume_attachment_delete",
		"trg_log_custom_storage_attachment_storage_volume_attachment_insert",
		"trg_log_custom_storage_attachment_storage_volume_attachment_update",

		"trg_log_subnet_delete",
		"trg_log_subnet_insert",
		"trg_log_subnet_update",

		"trg_log_relation_application_settings_hash_delete",
		"trg_log_relation_application_settings_hash_insert",
		"trg_log_relation_application_settings_hash_update",

		"trg_log_relation_unit_settings_hash_delete",
		"trg_log_relation_unit_settings_hash_insert",
		"trg_log_relation_unit_settings_hash_update",

		"trg_log_relation_delete",
		"trg_log_relation_insert",
		"trg_log_relation_update",

		"trg_log_relation_unit_delete",
		"trg_log_relation_unit_insert",
		"trg_log_relation_unit_update",

		"trg_log_unit_delete",
		"trg_log_unit_insert",
		"trg_log_unit_update",

		"trg_log_unit_principal_delete",
		"trg_log_unit_principal_insert",
		"trg_log_unit_principal_update",

		"trg_log_unit_resolved_delete",
		"trg_log_unit_resolved_insert",
		"trg_log_unit_resolved_update",

		"trg_log_removal_delete",
		"trg_log_removal_insert",
		"trg_log_removal_update",

		"trg_log_custom_unit_name_lifecycle_insert",
		"trg_log_custom_unit_name_lifecycle_update",
		"trg_log_custom_unit_name_lifecycle_delete",

		"trg_log_custom_machine_name_lifecycle_insert",
		"trg_log_custom_machine_name_lifecycle_update",
		"trg_log_custom_machine_name_lifecycle_delete",

		"trg_log_custom_unit_uuid_lifecycle_insert",
		"trg_log_custom_unit_uuid_lifecycle_update",
		"trg_log_custom_unit_uuid_lifecycle_delete",

		"trg_log_custom_machine_uuid_lifecycle_insert",
		"trg_log_custom_machine_uuid_lifecycle_update",
		"trg_log_custom_machine_uuid_lifecycle_delete",

		"trg_log_custom_application_uuid_lifecycle_insert",
		"trg_log_custom_application_uuid_lifecycle_update",
		"trg_log_custom_application_uuid_lifecycle_delete",

		"trg_log_custom_relation_uuid_lifecycle_insert",
		"trg_log_custom_relation_uuid_lifecycle_update",
		"trg_log_custom_relation_uuid_lifecycle_delete",

		"trg_log_custom_model_life_model_uuid_lifecycle_insert",
		"trg_log_custom_model_life_model_uuid_lifecycle_update",
		"trg_log_custom_model_life_model_uuid_lifecycle_delete",

		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_insert",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_update",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_unit_insert",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_unit_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_unit_update",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_filesystem_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_volume_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_storage_filesystem_attachment_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_storage_volume_attachment_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_storage_volume_attachment_plan_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_parent_insert",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_parent_delete",
		"trg_log_custom_machine_uuid_lifecycle_with_dependants_machine_parent_update",

		"trg_log_custom_secret_backend_issued_token_insert",
		"trg_log_custom_secret_revision_delete",

		"trg_log_custom_storage_attachment_unit_uuid_lifecycle_delete",
		"trg_log_custom_storage_attachment_unit_uuid_lifecycle_insert",
		"trg_log_custom_storage_attachment_unit_uuid_lifecycle_update",

		"trg_log_machine_insert_life_start_time",
		"trg_log_machine_update_life_start_time",
		"trg_log_machine_delete_life_start_time",

		"trg_log_application_remote_offerer_delete",
		"trg_log_application_remote_offerer_insert",
		"trg_log_application_remote_offerer_update",

		"trg_log_application_remote_consumer_delete",
		"trg_log_application_remote_consumer_insert",
		"trg_log_application_remote_consumer_update",

		"trg_log_model_migrating_insert",
		"trg_log_model_migrating_update",
		"trg_log_model_migrating_delete",

		"trg_log_application_status_delete",
		"trg_log_application_status_insert",
		"trg_log_application_status_update",

		"trg_log_custom_k8s_pod_status_delete",
		"trg_log_custom_k8s_pod_status_insert",
		"trg_log_custom_k8s_pod_status_update",

		"trg_log_offer_delete",
		"trg_log_offer_insert",
		"trg_log_offer_update",

		"trg_log_custom_unit_agent_status_delete",
		"trg_log_custom_unit_agent_status_insert",
		"trg_log_custom_unit_agent_status_update",

		"trg_log_custom_unit_workload_status_delete",
		"trg_log_custom_unit_workload_status_insert",
		"trg_log_custom_unit_workload_status_update",

		"trg_relation_network_egress_immutable_update",
		"trg_relation_network_ingress_immutable_update",

		"trg_log_relation_network_ingress_delete",
		"trg_log_relation_network_ingress_insert",
		"trg_log_relation_network_ingress_update",

		"trg_log_relation_network_egress_delete",
		"trg_log_relation_network_egress_insert",
		"trg_log_relation_network_egress_update",

		"trg_log_generation_delete",
		"trg_log_generation_insert",
		"trg_log_generation_update",

		"trg_log_generation_application_delete",
		"trg_log_generation_application_insert",
		"trg_log_generation_application_update",

		"trg_log_generation_unit_delete",
		"trg_log_generation_unit_insert",
		"trg_log_generation_unit_update",
	)

	// These are additional triggers that are not change log triggers, but
	// will be present in the schema.
	additional := set.NewStrings(
		"trg_model_immutable_delete",
		"trg_model_immutable_update",
		"trg_committed_generation_immutable_delete",
		"trg_committed_generation_immutable_update",
		"trg_committed_generation_application_immutable_delete",
		"trg_committed_generation_application_immutable_update",
		"trg_committed_generation_config_immutable_delete",
		"trg_committed_generation_config_immutable_update",
		"trg_committed_generation_charm_immutable_delete",
		"trg_committed_generation_charm_immutable_update",
		"trg_committed_generation_resource_immutable_delete",
		"trg_committed_generation_resource_immutable_update",
		"trg_application_controller_immutable_update",

		"trg_secret_permission_guard_update",
		"trg_sequence_guard_update",

		"trg_charm_action_immutable_update",
		"trg_charm_config_immutable_update",
		"trg_charm_container_immutable_update",
		"trg_charm_container_mount_immutable_update",
		"trg_charm_device_immutable_update",
		"trg_charm_extra_binding_immutable_update",
		"trg_charm_hash_immutable_update",
		"trg_charm_manifest_base_immutable_update",
		"trg_charm_metadata_immutable_update",
		"trg_charm_relation_immutable_update",
		"trg_charm_resource_immutable_update",
		"trg_charm_storage_immutable_update",
		"trg_charm_term_immutable_update",

		"trg_storage_pool_guard_update",
		"trg_storage_attachment_guard_life",
		"trg_storage_filesystem_attachment_guard_life",
		"trg_storage_filesystem_guard_life",
		"trg_storage_instance_guard_life",
		"trg_storage_volume_attachment_guard_life",
		"trg_storage_volume_attachment_plan_guard_life",
		"trg_storage_volume_guard_life",

		"trg_application_guard_life",
		"trg_machine_cloud_instance_guard_life",
		"trg_machine_guard_life",
		"trg_unit_guard_life",

		"trg_ensure_single_app_per_offer",
		"trg_offer_endpoint_immutable_update",

		"trg_log_operation_task_log_delete",
		"trg_log_operation_task_log_insert",
		"trg_log_operation_task_log_update",
		"trg_operation_parameter_immutable_update",
		"trg_operation_machine_task_immutable_update",
		"trg_operation_unit_task_immutable_update",
		"trg_log_custom_operation_task_status_pending_insert",
		"trg_log_custom_operation_task_status_pending_update",
		"trg_log_custom_operation_task_status_pending_or_aborting_insert",
		"trg_log_custom_operation_task_status_pending_or_aborting_update",

		"trg_insert_machine_task_if_not_unit_task",
		"trg_insert_unit_task_if_not_machine_task",

		"trg_log_custom_relation_unit_insert",
		"trg_log_custom_relation_unit_delete",
		"trg_relation_unit_departure",

		"trg_log_custom_relation_life_suspended_update",
		"trg_log_custom_relation_life_suspended_delete",

		"trg_model_migrating_immutable_update",
	)

	got := readEntityNames(c, s.DB(), "trigger")
	wanted := expected.Union(additional)
	c.Assert(got, tc.SameContents, wanted.SortedValues(), tc.Commentf(
		"additive: %v, deletion: %v",
		set.NewStrings(got...).Difference(wanted).SortedValues(),
		wanted.Difference(set.NewStrings(got...)).SortedValues(),
	))
}

func (s *modelSchemaSuite) TestModelTriggersForImmutableTables(c *tc.C) {
	s.applyDDL(c, ModelDDL())

	modelUUID := utils.MustNewUUID().String()
	controllerUUID := utils.MustNewUUID().String()
	s.assertExecSQL(c, `
INSERT INTO model (uuid, controller_uuid, name, qualifier, type, cloud, cloud_type, cloud_region)
VALUES (?, ?, 'my-model', 'prod', 'caas', 'cloud-1', 'kubernetes', 'cloud-region-1');`,
		modelUUID, controllerUUID)

	s.assertExecSQLError(c,
		"UPDATE model SET name = 'new-name' WHERE uuid = ?",
		"model table is immutable, only insertions are allowed", modelUUID)

	s.assertExecSQLError(c,
		"DELETE FROM model WHERE uuid = ?;",
		"model table is immutable, only insertions are allowed", modelUUID)
}

func (s *modelSchemaSuite) TestTriggersForUnmodifiableTables(c *tc.C) {
	s.applyDDL(c, ModelDDL())

	id := charmtesting.GenCharmID(c)

	s.assertExecSQL(c, `
INSERT INTO charm (uuid, reference_name, architecture_id, revision)
VALUES (?, 'foo', 0, 1)
`, id.String())
	s.assertExecSQL(c, `
INSERT INTO charm_metadata (charm_uuid, name)
VALUES (?, 'foo');`,
		id)
	s.assertExecSQLError(c,
		"UPDATE charm_metadata SET name = 'new-name' WHERE charm_uuid = ?",
		"charm_metadata table is unmodifiable, only insertions and deletions are allowed", id)

	s.assertExecSQL(c, "DELETE FROM charm_metadata WHERE charm_uuid = ?;", id)
}

func (s *modelSchemaSuite) TestTriggerGuardForLife(c *tc.C) {
	s.applyDDL(c, ModelDDL())

	// Ensure that the trigger for life is present.
	s.assertExecSQL(c, `
INSERT INTO net_node (uuid) VALUES ('node2');
INSERT INTO machine (uuid, net_node_uuid, name, life_id)
VALUES ('abc', 'node2', 'machine-1', '0');`)

	s.assertExecSQL(c, `UPDATE machine SET life_id = '1' WHERE uuid = 'abc';`)
	s.assertExecSQLError(c,
		`UPDATE machine SET life_id = '0' WHERE uuid = 'abc';`,
		"Cannot transition life for machine backwards",
	)
}

func (s *modelSchemaSuite) TestRevisionUpdaterApplicationUnitCounts(c *tc.C) {
	s.applyDDL(c, ModelDDL())
	s.insertRevisionUpdaterFixtures(c)

	s.assertRevisionUpdaterUnitCounts(c)
}

func (s *modelSchemaSuite) insertRevisionUpdaterFixtures(c *tc.C) {
	s.assertExecSQL(c, `
INSERT INTO charm (uuid, source_id, reference_name, revision, architecture_id)
VALUES ('charm-uuid', 1, 'foo', 1, 0);
INSERT INTO charm_metadata (charm_uuid, name) VALUES ('charm-uuid', 'foo');
INSERT INTO application (uuid, charm_uuid, name, life_id, space_uuid)
VALUES
    ('app-none-a', 'charm-uuid', 'none-a', 0, '656b4a82-e28c-53d6-a014-f0dd53417eb6'),
    ('app-two', 'charm-uuid', 'two', 0, '656b4a82-e28c-53d6-a014-f0dd53417eb6'),
    ('app-none-b', 'charm-uuid', 'none-b', 0, '656b4a82-e28c-53d6-a014-f0dd53417eb6');
INSERT INTO net_node (uuid) VALUES ('node-0'), ('node-1');
INSERT INTO unit (uuid, name, application_uuid, charm_uuid, net_node_uuid, life_id)
VALUES
    ('unit-0', 'two/0', 'app-two', 'charm-uuid', 'node-0', 0),
    ('unit-1', 'two/1', 'app-two', 'charm-uuid', 'node-1', 0);`)
}

func (s *modelSchemaSuite) assertRevisionUpdaterUnitCounts(c *tc.C) {
	rows, err := s.DB().QueryContext(c.Context(),
		`SELECT uuid, num_units FROM v_revision_updater_application_unit`)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = rows.Close() }()

	got := map[string]int{}
	rowCount := 0
	for rows.Next() {
		var uuid string
		var count int
		c.Assert(rows.Scan(&uuid, &count), tc.ErrorIsNil)
		got[uuid] = count
		rowCount++
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)

	var applicationCount int
	c.Assert(s.DB().QueryRowContext(c.Context(),
		`SELECT COUNT(*) FROM application`).Scan(&applicationCount), tc.ErrorIsNil)
	c.Check(rowCount, tc.Equals, applicationCount)
	c.Check(got, tc.DeepEquals, map[string]int{
		"app-none-a": 0,
		"app-two":    2,
		"app-none-b": 0,
	})
}

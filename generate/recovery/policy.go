// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

// recoveryExclusions is the replay exclusion contract for both databases.
// The decoder accepts these archive tables without selecting them, and the
// loader excludes them even if a caller constructs typed bindings directly.
// Replay restores logical controller/model identities and object metadata.
// Blob restoration and verification belong to the object-store recovery stage.
// Source change history is not replayed; target triggers record replay writes.
// Replay must finish before watchers start and obtain their initial snapshots.
// The replacement has new node membership and may have different endpoints,
// even when its externally advertised address is preserved.
var recoveryExclusions = map[string]string{
	"schema": "Keep the target's applied migration bookkeeping.",

	"change_log":           "Do not replay source change notifications.",
	"change_log_witness":   "Keep target watcher progress.",
	"change_log_edit_type": "Identical schema seeds need no replay.",
	"change_log_namespace": "Identical schema seeds need no replay.",

	"controller_node":               "Keep replacement controller nodes.",
	"controller_node_agent_version": "Keep replacement node agent versions.",
	"controller_node_password":      "Keep replacement node credentials.",
	"controller_node_nonce":         "Keep replacement node introduction nonces.",
	"controller_api_address":        "Keep replacement API endpoints.",
	"controller_agent_address":      "Keep replacement agent endpoints.",
	"controller_client_address":     "Keep replacement client endpoints.",
	"controller_peer_address":       "Keep replacement peer endpoints.",

	// The replacement may have a different name or address. ACME can issue
	// its certificate once DNS directs validation to the replacement.
	"autocert_cache": "Obtain a new ACME certificate after DNS cutover.",
	// Fresh bootstrap seeds the controller charm and assumes controller 0.
	// Keep the engine gated until recovery has reconciled credentials and
	// API addresses for the archived controller ID.
	"flag": "Recovery finalisation must set bootstrapped.",

	// A backup can include its own lease and pins, as well as ownership by
	// source controllers that no longer exist. Pinned leases cannot expire.
	"lease":                        "Reacquire ownership on the replacement.",
	"lease_pin":                    "Do not restore non-expiring source ownership.",
	"upgrade_info":                 "Keep target upgrade progress.",
	"upgrade_info_controller_node": "Keep target node upgrade progress.",

	// The archive stores objects by digest for either source backend.
	// A drain describes a transfer between two backends on the source.
	"object_store_backend":           "Keep the replacement's file backend.",
	"object_store_backend_s3_config": "Keep the replacement's backend configuration.",
	"object_store_drain_info":        "Drain progress belongs to the source backend pair.",
	"object_store_placement":         "Record target placements after the blobs are restored.",
	"log_transfer_progress":          "Controller-local transfer progress is not exported.",

	// Kubernetes service rows own the network nodes used by their addresses.
	// Restore them, while letting the replacement observe pod status and ports.
	"k8s_pod_port":           "The replacement observes pod ports.",
	"k8s_pod_status":         "The replacement observes pod status.",
	"machine_agent_presence": "Machine agents establish presence when they reconnect.",
	"unit_agent_presence":    "Unit agents establish presence when they reconnect.",
}

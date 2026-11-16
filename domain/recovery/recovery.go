// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"github.com/juju/juju/core/constraints"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/internal/errors"
	"github.com/juju/juju/internal/storage"
)

// ApplicationInfo describes one archived workload application, used for
// recovery substrate inventories on Kubernetes: the model's namespace must
// still hold the application's workload objects.
type ApplicationInfo struct {
	// UUID is the application's logical identity, preserved by recovery.
	// On Kubernetes it also derives the storage unique id annotation the
	// surviving StatefulSet must carry: a mismatching annotation would be
	// deleted and recreated at the first reconcile.
	UUID string

	// Name is the application's name; on Kubernetes it is also the name
	// of its StatefulSet in the model namespace.
	Name string

	// Units lists the archived unit ordinals of the application. Pods
	// churn by design and are recreated by the StatefulSet controller,
	// so they are reported only as scale context, never checked.
	Units []string

	// FilesystemProviderIDs lists the kubernetes persistent volume claim
	// names the archived storage filesystems record, one per attached
	// volume. A claim that no longer exists comes back empty at the
	// first reconcile, so it is reported as missing substrate.
	FilesystemProviderIDs []string
}

// ModelInfo describes a single model recorded in a backup archive.
type ModelInfo struct {
	// UUID is the model's logical identity, preserved by recovery.
	UUID string

	// Name is the model's name.
	Name string

	// ModelType is "iaas" or "caas".
	ModelType string

	// CloudName is the name of the model's cloud.
	CloudName string

	// CloudType is the provider family of the model's cloud, for example
	// "lxd", "ec2" or "kubernetes".
	CloudType string

	// Applications lists the archived Kubernetes workload applications
	// of the model. It is filled only for caas models and excludes the
	// controller application: the controller namespace is disposable
	// bootstrap output, not surviving substrate. The inventory powers the
	// read-only substrate check; it never gates recovery on its own.
	Applications []ApplicationInfo
}

// ArchiveInfo is the validated summary of a controller backup archive.
// It is produced before anything is provisioned and drives the recovery
// preflight checks.
type ArchiveInfo struct {
	// SourceBase is the operating system base for the replacement controller image.
	SourceBase string

	// SourceArch is the source controller's architecture, or empty if unknown.
	SourceArch string

	// MachineName is the source agent identity recorded in metadata.json.
	MachineName string

	// AgentVersion is the exact agent version of the source controller,
	// read from the archive metadata (the manifest).
	AgentVersion semversion.Number

	// ControllerUUID is the source controller's logical identity.
	ControllerUUID string

	// ControllerName is the source controller's name as recorded in the
	// controller configuration. Kubernetes recovers must bootstrap with
	// this name so the controller namespace keeps its source name. It is
	// empty when the archive does not record it.
	ControllerName string

	// ControllerModelUUID is the source controller model's identity.
	ControllerModelUUID string

	// CACert and CAPrivateKey are the source controller's CA material.
	// The replacement is bootstrapped with them, so surviving agents keep
	// trusting the controller through source trust.
	CACert       string
	CAPrivateKey string

	// SystemIdentity is the source controller agent's private SSH identity,
	// preserved so the replacement can reach surviving agents with the same
	// identity the archive recorded.
	SystemIdentity string

	// HANodes is the number of controller nodes the source had. Recovery
	// always produces a single-node replacement; values above one mean
	// the remaining controller machines load as dead rows.
	HANodes int64

	// CloudName is the name of the controller model's cloud.
	CloudName string

	// CloudType is the provider family of the controller model's cloud.
	// Recovery requires the replacement to use the same provider family.
	CloudType string

	// CloudRegion is the name of the cloud region the controller model
	// was created in, or empty when the model records none.
	CloudRegion string

	// ControllerConfig holds the archived controller configuration rows,
	// including the derived api-port and ssh-server-port values.
	ControllerConfig map[string]string

	// ControllerModelConfig holds the archived controller model
	// configuration rows, including the derived agent-stream value. It
	// carries the provider-specific settings, such as an LXD project,
	// that a replacement controller must allocate into.
	ControllerModelConfig map[string]string

	// ControllerServiceType, ControllerExternalName and ControllerExternalIPs
	// are the archived Kubernetes controller Service bootstrap configuration
	// (controller-service-type, controller-external-name,
	// controller-external-ips). They are empty for machine controllers and for
	// Kubernetes controllers bootstrapped without them; recovery then uses the
	// cloud's default service spec.
	ControllerServiceType  string
	ControllerExternalName string
	ControllerExternalIPs  []string

	// ModelConstraints are the archived controller model constraints.
	ModelConstraints constraints.Value

	// ControllerConstraints are the archived controller application
	// constraints, used to choose the replacement controller instance.
	ControllerConstraints constraints.Value

	// StoragePools holds the archived controller model storage pools in
	// the bootstrap representation: each entry carries the pool name
	// under "name", its type under "type" and its attributes.
	StoragePools map[string]storage.Attrs

	// Models is the full model inventory of the source controller,
	// including the controller model.
	Models []ModelInfo

	// Checksum is the archive's SHA-256 checksum, hex encoded, computed
	// while streaming the archive.
	Checksum string

	// Size is the archive file's size in bytes.
	Size int64
}

// MachinePatch carries the replacement machine's physical facts applied to
// the archived controller machine during recovery.
type MachinePatch struct {
	// Nonce is the replacement machine's provisioned introduction nonce.
	Nonce string

	// MachineName is the name of the archived controller machine the
	// replacement maps onto. It is resolved from the loaded dump by the
	// recovery stage; the caller need not set it.
	MachineName string

	// InstanceID is the replacement's actual provider instance ID. It
	// always overwrites the archived value.
	InstanceID string

	// DisplayName is the replacement's provider display name. It always
	// overwrites the archived value; empty is a genuine value on providers
	// that do not set one.
	DisplayName string

	// Arch is the replacement's architecture.
	Arch string

	// MemMB, Cores and RootDiskMB are the replacement's observed hardware.
	// Zero values leave the archived observations in place.
	MemMB      uint64
	Cores      uint64
	RootDiskMB uint64
}

// CheckAgentVersion enforces the exact-version recovery gate: an archive
// is only ever recovered onto the same agent version it was taken from,
// build number included.
func (i *ArchiveInfo) CheckAgentVersion(current semversion.Number) error {
	if i.AgentVersion.Compare(current) != 0 {
		return errors.Errorf(
			"archive was created by agent version %s but this binary is %s; "+
				"recovery requires the exact same version", i.AgentVersion, current)
	}
	return nil
}

// CheckAgentCompatibility enforces the version-line recovery gate: the
// client and the archive must share a major.minor version and, when
// pre-release, the same pre-release tag. Patch and build numbers may
// differ: the replacement agent is taken from the archive itself, and
// CheckAgentVersion pins its exact binary identity on the replacement.
func (i *ArchiveInfo) CheckAgentCompatibility(current semversion.Number) error {
	archived := i.AgentVersion
	// The tag's number is part of the pre-release identity: 4.1-beta3
	// and 4.1-beta4 are different lines, while release patches are not.
	sameLine := archived.Major == current.Major &&
		archived.Minor == current.Minor &&
		archived.Tag == current.Tag &&
		(archived.Tag == "" || archived.Patch == current.Patch)
	if !sameLine {
		return errors.Errorf(
			"archive was created by agent version %s but this binary is %s; "+
				"recovery requires the same major.minor version line "+
				"and pre-release tag", archived, current)
	}
	return nil
}

// CheckProviderFamily enforces the same-provider-family rule: the
// replacement controller must be bootstrapped on a cloud of the same
// provider type as the source controller model's cloud.
func (i *ArchiveInfo) CheckProviderFamily(targetCloudType string) error {
	if i.CloudType != targetCloudType {
		return errors.Errorf(
			"archive comes from a %q controller but the bootstrap cloud is %q; "+
				"recovery requires the same provider family", i.CloudType, targetCloudType)
	}
	return nil
}

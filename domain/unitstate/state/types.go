// Copyright 2024 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package state

import (
	"database/sql"
	"time"

	"github.com/juju/juju/core/network"
	"github.com/juju/juju/domain/removal"
	"github.com/juju/juju/domain/secret"
)

// charmSecretRemovalJobTypeID is used when scheduling deletion of unit- or
// application-owned secrets.
const charmSecretRemovalJobTypeID = uint64(removal.CharmSecretJob)

// secretRemovalJob represents a record in the removal table for scheduling
// secret deletion.
type secretRemovalJob struct {
	UUID          string         `db:"uuid"`
	RemovalTypeID uint64         `db:"removal_type_id"`
	EntityUUID    string         `db:"entity_uuid"`
	ScheduledFor  time.Time      `db:"scheduled_for"`
	Arg           sql.NullString `db:"arg"`
}

// secretPermissionRevoke holds the fields needed to delete a permission row
// from the secret_permission table.
type secretPermissionRevoke struct {
	SecretID      string                  `db:"secret_id"`
	SubjectUUID   string                  `db:"subject_uuid"`
	SubjectTypeID secret.GrantSubjectType `db:"subject_type_id"`
}

// secretPermissionGrant holds the fields needed to upsert a permission row
// into the secret_permission table.
type secretPermissionGrant struct {
	SecretID      string                  `db:"secret_id"`
	RoleID        secret.Role             `db:"role_id"`
	SubjectUUID   string                  `db:"subject_uuid"`
	SubjectTypeID secret.GrantSubjectType `db:"subject_type_id"`
	ScopeUUID     string                  `db:"scope_uuid"`
	ScopeTypeID   secret.GrantScopeType   `db:"scope_type_id"`
}

// secretID is a simple wrapper for querying a secret_id.
type secretID struct {
	ID string `db:"secret_id"`
}

// createSecretID is a sqlair wrapper for inserting a secret ID.
type createSecretID struct {
	ID string `db:"id"`
}

// reservationUnit holds the UUID of the unit that reserved a secret ID.
type reservationUnit struct {
	UnitUUID string `db:"unit_uuid"`
}

// unitApplicationUUID holds the application UUID of a unit.
type unitApplicationUUID struct {
	ApplicationUUID string `db:"application_uuid"`
}

// secretIDs is a sqlair slice type for batch IN queries on secret_id.
type secretIDs []string

// entityUUID identifies an entity.
type entityUUID struct {
	// UUID is the universally unique identifier for an entity.
	UUID string `db:"uuid"`
}

// entityLife identifies a unit.
type entityLife struct {
	// Life is the life of an entity.
	Life int `db:"life_id"`
}

type uuids []string

// unitName identifies a unit.
type unitName struct {
	// Name uniquely identifies a unit and indicates its application.
	// For example, postgresql/3.
	Name string `db:"name"`
}

// portRange represents a range of ports for a given protocol.
type portRange struct {
	Protocol string `db:"protocol"`
	FromPort int    `db:"from_port"`
	ToPort   int    `db:"to_port"`
}

// decode returns the network.PortRange representation of the portRange.
func (pr portRange) decode() network.PortRange {
	return network.PortRange{
		Protocol: pr.Protocol,
		FromPort: pr.FromPort,
		ToPort:   pr.ToPort,
	}
}

type relationUUIDAndRole struct {
	// UUID is the unique identifier of the relation.
	UUID string `db:"relation_uuid"`
	// Role is the name of the endpoints role, e.g. provider/requirer/peer.
	Role string `db:"role"`
}

// endpointIdentifier is an identifier for a relation endpoint.
type endpointIdentifier struct {
	// ApplicationName is the name of the application the endpoint belongs to.
	ApplicationName string `db:"application_name"`
	// EndpointName is the name of the endpoint.
	EndpointName string `db:"endpoint_name"`
}

// endpoint represents a network endpoint and its UUID.
type endpoint struct {
	UUID     string `db:"uuid"`
	Endpoint string `db:"endpoint"`
}

// endpointName represents a network endpoint's name.
type endpointName struct {
	Endpoint string `db:"endpoint"`
}

// endpoints represents a list of network endpoints.
type endpoints []string

type getUnitRelAndApp struct {
	UnitUUID     string `db:"unit_uuid"`
	RelationUUID string `db:"relation_uuid"`
}

type relationUnitAndApp struct {
	RelationUnitUUID string `db:"relation_unit_uuid"`
	ApplicationUUID  string `db:"application_uuid"`
}

type applicationSettingsHash struct {
	RelationEndpointUUID string `db:"relation_endpoint_uuid"`
	Hash                 string `db:"sha256"`
	Revision             int64  `db:"revision"`
}

type relationSettingsHash struct {
	RelationUUID string `db:"relation_uuid"`
	Hash         string `db:"sha256"`
	Revision     int64  `db:"revision"`
}

// relationSetting holds a relation setting. Its JSON tags fix the field names
// used by hashSettings so renaming Go fields does not change persisted hashes.
// Keep the tags in sync with relationSetting in domain/relation/state.
type relationSetting struct {
	SettingKey   string `db:"key" json:"SettingKey"`
	SettingValue string `db:"value" json:"SettingValue"`
}

// Key returns the setting key.
func (s relationSetting) Key() string {
	return s.SettingKey
}

// Value returns the setting value.
func (s relationSetting) Value() string {
	return s.SettingValue
}

type unitSettingsHash struct {
	RelationUnitUUID string `db:"relation_unit_uuid"`
	Hash             string `db:"sha256"`
	Revision         int64  `db:"revision"`
}

type relationAndApplicationUUID struct {
	RelationUUID  string `db:"relation_uuid"`
	ApplicationID string `db:"application_uuid"`
}

type relationApplicationSetting struct {
	UUID  string `db:"relation_endpoint_uuid"`
	Key   string `db:"key"`
	Value string `db:"value"`
}

type keys []string

type relationUnitSetting struct {
	UUID  string `db:"relation_unit_uuid"`
	Key   string `db:"key"`
	Value string `db:"value"`
}

type portRangeUUIDs []string

// endpointPortRangeUUID represents an endpointPortRange with the port range
// UUID.
type endpointPortRangeUUID struct {
	UUID     string `db:"uuid"`
	Protocol string `db:"protocol"`
	FromPort int    `db:"from_port"`
	ToPort   int    `db:"to_port"`
	Endpoint string `db:"endpoint"`
}

// decode returns the network.PortRange representation of the endpointPortRangeUUID.
func (p endpointPortRangeUUID) decode() network.PortRange {
	return network.PortRange{
		Protocol: p.Protocol,
		FromPort: p.FromPort,
		ToPort:   p.ToPort,
	}
}

// protocol represents a network protocol type and its ID in DQLite.
type protocol struct {
	ID   int    `db:"id"`
	Name string `db:"protocol"`
}

// unitPortRange represents a range of ports for a given protocol by id for a
// given unit's endpoint by uuid.
type unitPortRange struct {
	UUID         string `db:"uuid"`
	ProtocolID   int    `db:"protocol_id"`
	FromPort     int    `db:"from_port"`
	ToPort       int    `db:"to_port"`
	RelationUUID string `db:"relation_uuid,omitempty"`
	UnitUUID     string `db:"unit_uuid"`
}

// countResult holds the result of a COUNT query.
type countResult struct {
	Count int `db:"count"`
}

// unitState contains a YAML string representing the
// state for a unit's uniter, storage and secrets.
type unitState struct {
	// UniterState is the units uniter state YAML string.
	UniterState string `db:"uniter_state"`
	// StorageState is the units storage state YAML string.
	StorageState string `db:"storage_state"`
	// SecretState is the units secret state YAML string.
	SecretState string `db:"secret_state"`
}

// unitScalarState holds nullable checkpoint values. NULL inputs omit a field;
// valid empty strings clear it. Outputs retain NULL for stored or omitted fields.
type unitScalarState struct {
	UUID         string         `db:"unit_uuid"`
	UniterState  sql.NullString `db:"uniter_state"`
	StorageState sql.NullString `db:"storage_state"`
	SecretState  sql.NullString `db:"secret_state"`
}

// unitScalarStateFields selects requested values without binding state blobs.
type unitScalarStateFields struct {
	UniterState  bool `db:"uniter_state"`
	StorageState bool `db:"storage_state"`
	SecretState  bool `db:"secret_state"`
}

// secretIDAndRevision holds a (secret_id, max_revision) pair returned by the
// batch latest-revision GROUP BY query used in trackSecrets.
type secretIDAndRevision struct {
	SecretID string `db:"secret_id"`
	Revision int    `db:"revision"`
}

// secretUnitConsumerLatest holds the fields needed to upsert a
// secret_unit_consumer row when tracking the latest revision.
type secretUnitConsumerLatest struct {
	SecretID        string `db:"secret_id"`
	SourceModelUUID string `db:"source_model_uuid"`
	UnitUUID        string `db:"unit_uuid"`
	CurrentRevision int    `db:"current_revision"`
}

// secretRevisionUUID holds a single revision UUID returned by the obsolete
// revision query.
type secretRevisionUUID struct {
	UUID string `db:"uuid"`
}

// secretRevisionObsolete is used to mark a revision as obsolete and pending
// deletion in the secret_revision_obsolete table.
type secretRevisionObsolete struct {
	UUID          string `db:"revision_uuid"`
	Obsolete      bool   `db:"obsolete"`
	PendingDelete bool   `db:"pending_delete"`
}

// commitHookUnitInfo is data needed for a unit that does not change,
// allowing us to fetch it up front, outside the write transaction.
type commitHookUnitInfo struct {
	// UnitUUID identifies a unit
	UnitUUID string `db:"unit_uuid"`
	// UnitLife is the life of a unit.
	UnitLife int `db:"unit_life_id"`
	// MachineUUID identifies the unit's machine if it is assigned to one.
	MachineUUID sql.NullString `db:"machine_uuid"`
	// ApplicationUUID is the UUID of the unit's application.
	ApplicationUUID string `db:"application_uuid"`
}

// unitStateVal is a type for holding a key/value pair that is
// a constituent in unit state for charm and relation.
type unitStateKeyVal[T comparable] struct {
	UUID  string `db:"unit_uuid"`
	Key   T      `db:"key"`
	Value string `db:"value"`
}

type unitCharmStateKeyVal unitStateKeyVal[string]
type unitRelationStateKeyVal unitStateKeyVal[int]
type relationIDs []int

// unitRelationStateComparison includes persisted entries and new incoming
// relations. A null value identifies an entry that has not been persisted.
type unitRelationStateComparison struct {
	Key   int            `db:"key"`
	Value sql.NullString `db:"value"`
	// Retain is true only for incoming relations that still exist.
	Retain bool `db:"retain"`
}

func makeMapFromCharmUnitStateKeyVals(us []unitCharmStateKeyVal) map[string]string {
	m := map[string]string{}
	for _, kv := range us {
		m[kv.Key] = kv.Value
	}
	return m
}

func makeMapFromRelationUnitStateKeyVals(us []unitRelationStateKeyVal) map[int]string {
	m := map[int]string{}
	for _, kv := range us {
		m[kv.Key] = kv.Value
	}
	return m
}

type secretInfo struct {
	ID                     string    `db:"secret_id"`
	Version                int       `db:"version"`
	Description            string    `db:"description"`
	RotatePolicyID         int       `db:"rotate_policy_id"`
	AutoPrune              bool      `db:"auto_prune"`
	LatestRevisionChecksum string    `db:"latest_revision_checksum"`
	CreateTime             time.Time `db:"create_time"`
	UpdateTime             time.Time `db:"update_time"`
	LatestRevision         int       `db:"latest_revision"`
	LatestRevisionUUID     string    `db:"latest_revision_uuid"`
}

type secretRotatePolicyInfo struct {
	Policy string `db:"policy"`
}

type secretMetadata struct {
	ID                     string    `db:"secret_id"`
	Version                int       `db:"version"`
	Description            string    `db:"description"`
	AutoPrune              bool      `db:"auto_prune"`
	RotatePolicyID         int       `db:"rotate_policy_id"`
	CreateTime             time.Time `db:"create_time"`
	UpdateTime             time.Time `db:"update_time"`
	LatestRevisionChecksum string    `db:"latest_revision_checksum"`
}

type secretRotate struct {
	SecretID       string    `db:"secret_id"`
	NextRotateTime time.Time `db:"next_rotation_time"`
}

type secretRevision struct {
	UUID       string    `db:"uuid"`
	SecretID   string    `db:"secret_id"`
	Revision   int       `db:"revision"`
	CreateTime time.Time `db:"create_time"`
	UpdateTime time.Time `db:"update_time"`
}

type secretRevisionExpire struct {
	RevisionUUID string    `db:"revision_uuid"`
	ExpireTime   time.Time `db:"expire_time"`
}

type secretContent struct {
	RevisionUUID string `db:"revision_uuid"`
	Name         string `db:"name"`
	Content      string `db:"content"`
}

type secretValueRef struct {
	RevisionUUID string `db:"revision_uuid"`
	BackendUUID  string `db:"backend_uuid"`
	RevisionID   string `db:"revision_id"`
}

type secretApplicationOwner struct {
	SecretID        string `db:"secret_id"`
	ApplicationUUID string `db:"application_uuid"`
	Label           string `db:"label"`
}

type secretUnitOwner struct {
	SecretID string `db:"secret_id"`
	UnitUUID string `db:"unit_uuid"`
	Label    string `db:"label"`
}

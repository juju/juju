// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package latest

import (
	"github.com/juju/juju/domain/export/types/v4_2_0"
)

// ModelExport is the current target model-export payload type. It tracks the
// last entry of [github.com/juju/juju/domain/export.ExportVersions] / the
// version returned by export.LatestSupportedPayloadVersion.
type ModelExport = v4_2_0.ModelExport

// Model-export row type aliases for the latest schema version.
type (
	AgentStream                     = v4_2_0.AgentStream
	AgentVersion                    = v4_2_0.AgentVersion
	Application                     = v4_2_0.Application
	ApplicationConstraint           = v4_2_0.ApplicationConstraint
	ApplicationController           = v4_2_0.ApplicationController
	ApplicationEndpoint             = v4_2_0.ApplicationEndpoint
	Charm                           = v4_2_0.Charm
	CharmContainerMount             = v4_2_0.CharmContainerMount
	CharmHash                       = v4_2_0.CharmHash
	CharmManifestBase               = v4_2_0.CharmManifestBase
	CharmRelation                   = v4_2_0.CharmRelation
	CharmResource                   = v4_2_0.CharmResource
	Constraint                      = v4_2_0.Constraint
	ConstraintSpace                 = v4_2_0.ConstraintSpace
	ConstraintTag                   = v4_2_0.ConstraintTag
	ConstraintZone                  = v4_2_0.ConstraintZone
	ContainerType                   = v4_2_0.ContainerType
	ModelAgent                      = v4_2_0.ModelAgent
	ModelConfig                     = v4_2_0.ModelConfig
	ModelConstraint                 = v4_2_0.ModelConstraint
	NetNode                         = v4_2_0.NetNode
	ObjectStoreMetadata             = v4_2_0.ObjectStoreMetadata
	ProviderSpace                   = v4_2_0.ProviderSpace
	Relation                        = v4_2_0.Relation
	RelationApplicationSettingsHash = v4_2_0.RelationApplicationSettingsHash
	RelationEndpoint                = v4_2_0.RelationEndpoint
	RelationStatus                  = v4_2_0.RelationStatus
	RelationStatusType              = v4_2_0.RelationStatusType
	RelationUnit                    = v4_2_0.RelationUnit
	RelationUnitSettingsHash        = v4_2_0.RelationUnitSettingsHash
	Removal                         = v4_2_0.Removal
	Resource                        = v4_2_0.Resource
	Secret                          = v4_2_0.Secret
	SecretDeletedValueRef           = v4_2_0.SecretDeletedValueRef
	SecretMetadata                  = v4_2_0.SecretMetadata
	SecretRevision                  = v4_2_0.SecretRevision
	SecretValueRef                  = v4_2_0.SecretValueRef
	Sequence                        = v4_2_0.Sequence
	Space                           = v4_2_0.Space
	StorageFilesystem               = v4_2_0.StorageFilesystem
	StorageFilesystemAttachment     = v4_2_0.StorageFilesystemAttachment
	StoragePool                     = v4_2_0.StoragePool
	StoragePoolAttribute            = v4_2_0.StoragePoolAttribute
	Unit                            = v4_2_0.Unit
	UnitResource                    = v4_2_0.UnitResource
	UnitStateRelation               = v4_2_0.UnitStateRelation
)

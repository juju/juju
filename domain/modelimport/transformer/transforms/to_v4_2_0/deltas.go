// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package to_v4_2_0

import (
	"context"

	"github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/export/types/v4_2_0"
)

// deltas is the engineer-owned implementation of the Deltas interface
// declared in transform.go. When Deltas has methods, add receivers on
// this type or the package will not compile.
type deltas struct{}

var _ Deltas = deltas{}

// NewDeltas returns the engineer-written delta implementation for the
// 4.1.0 -> 4.2.0 transform.
func NewDeltas() Deltas { return deltas{} }

// Constraint converts the legacy integer representation to a nullable Boolean.
func (d deltas) Constraint(
	_ context.Context,
	src []v4_1_0.Constraint,
	_ *v4_1_0.ModelExport,
) ([]v4_2_0.Constraint, error) {
	result := make([]v4_2_0.Constraint, len(src))
	for i, constraint := range src {
		var allocatePublicIP *bool
		if constraint.AllocatePublicIp != nil {
			allocatePublicIP = new(*constraint.AllocatePublicIp != 0)
		}
		result[i] = v4_2_0.Constraint{
			UUID:             constraint.UUID,
			Arch:             constraint.Arch,
			CpuCores:         constraint.CpuCores,
			CpuPower:         constraint.CpuPower,
			Mem:              constraint.Mem,
			RootDisk:         constraint.RootDisk,
			RootDiskSource:   constraint.RootDiskSource,
			InstanceRole:     constraint.InstanceRole,
			InstanceType:     constraint.InstanceType,
			ContainerTypeID:  constraint.ContainerTypeID,
			VirtType:         constraint.VirtType,
			AllocatePublicIp: allocatePublicIP,
			ImageID:          constraint.ImageID,
			IpFamily:         constraint.IpFamily,
		}
	}
	return result, nil
}

func (d deltas) CharmMetadata(
	_ context.Context,
	src []v4_1_0.CharmMetadata,
	_ *v4_1_0.ModelExport,
) ([]v4_2_0.CharmMetadata, error) {
	result := make([]v4_2_0.CharmMetadata, len(src))
	for i, metadata := range src {
		result[i] = v4_2_0.CharmMetadata{
			CharmUUID:      metadata.CharmUUID,
			Name:           metadata.Name,
			Description:    metadata.Description,
			Summary:        metadata.Summary,
			Subordinate:    metadata.Subordinate,
			Unitless:       false,
			MinJujuVersion: metadata.MinJujuVersion,
			RunAsID:        metadata.RunAsID,
			Assumes:        metadata.Assumes,
		}
	}
	return result, nil
}

func (d deltas) CharmScriptlet(
	_ context.Context,
	_ *v4_1_0.ModelExport,
) ([]v4_2_0.CharmScriptlet, error) {
	// charm_scriptlet did not exist in 4.1.0.
	return nil, nil
}

func (d deltas) GenerationTrackingMode(
	_ context.Context,
	_ *v4_1_0.ModelExport,
) ([]v4_2_0.GenerationTrackingMode, error) {
	unit, application := int64(0), int64(1)
	return []v4_2_0.GenerationTrackingMode{
		{ID: &unit, Name: "unit"},
		{ID: &application, Name: "application"},
	}, nil
}

// CommittedGeneration returns no rows for 4.1.0 payloads. The source schema
// has no committed_generation table.
func (d deltas) CommittedGeneration(
	_ context.Context,
	_ *v4_1_0.ModelExport,
) ([]v4_2_0.CommittedGeneration, error) {
	return nil, nil
}

// CommittedGenerationApplication implements [Deltas].
func (d deltas) CommittedGenerationApplication(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.CommittedGenerationApplication, error) {
	return nil, nil
}

// CommittedGenerationCharm implements [Deltas].
func (d deltas) CommittedGenerationCharm(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.CommittedGenerationCharm, error) {
	return nil, nil
}

// CommittedGenerationConfig implements [Deltas].
func (d deltas) CommittedGenerationConfig(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.CommittedGenerationConfig, error) {
	return nil, nil
}

// CommittedGenerationResource implements [Deltas].
func (d deltas) CommittedGenerationResource(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.CommittedGenerationResource, error) {
	return nil, nil
}

// Generation implements [Deltas].
func (d deltas) Generation(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.Generation, error) {
	return nil, nil
}

// GenerationApplication implements [Deltas].
func (d deltas) GenerationApplication(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.GenerationApplication, error) {
	return nil, nil
}

// GenerationUnit implements [Deltas].
func (d deltas) GenerationUnit(ctx context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.GenerationUnit, error) {
	return nil, nil
}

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

func (d deltas) ApplicationExposedEndpointSpace(
	_ context.Context, src []v4_1_0.ApplicationExposedEndpointSpace, _ *v4_1_0.ModelExport,
) ([]v4_2_0.ApplicationExposedEndpointSpace, error) {
	result := make([]v4_2_0.ApplicationExposedEndpointSpace, 0, len(src))
	for _, row := range src {
		if row.ApplicationEndpointUUID != nil {
			result = append(result, v4_2_0.ApplicationExposedEndpointSpace{
				ApplicationUUID: row.ApplicationUUID, ApplicationEndpointUUID: *row.ApplicationEndpointUUID, SpaceUUID: row.SpaceUUID,
			})
		}
	}
	return result, nil
}

func (d deltas) ApplicationExposedEndpointCidr(
	_ context.Context, src []v4_1_0.ApplicationExposedEndpointCidr, _ *v4_1_0.ModelExport,
) ([]v4_2_0.ApplicationExposedEndpointCidr, error) {
	result := make([]v4_2_0.ApplicationExposedEndpointCidr, 0, len(src))
	for _, row := range src {
		if row.ApplicationEndpointUUID != nil {
			result = append(result, v4_2_0.ApplicationExposedEndpointCidr{
				ApplicationUUID: row.ApplicationUUID, ApplicationEndpointUUID: *row.ApplicationEndpointUUID, Cidr: row.Cidr,
			})
		}
	}
	return result, nil
}

func (d deltas) ApplicationExposedSpace(_ context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.ApplicationExposedSpace, error) {
	result := make([]v4_2_0.ApplicationExposedSpace, 0)
	seen := make(map[v4_2_0.ApplicationExposedSpace]struct{})
	for _, row := range src.ApplicationExposedEndpointSpace {
		if row.ApplicationEndpointUUID != nil {
			continue
		}
		exposure := v4_2_0.ApplicationExposedSpace{ApplicationUUID: row.ApplicationUUID, SpaceUUID: row.SpaceUUID}
		if _, ok := seen[exposure]; !ok {
			seen[exposure] = struct{}{}
			result = append(result, exposure)
		}
	}
	return result, nil
}

func (d deltas) ApplicationExposedCidr(_ context.Context, src *v4_1_0.ModelExport) ([]v4_2_0.ApplicationExposedCidr, error) {
	result := make([]v4_2_0.ApplicationExposedCidr, 0)
	seen := make(map[v4_2_0.ApplicationExposedCidr]struct{})
	for _, row := range src.ApplicationExposedEndpointCidr {
		if row.ApplicationEndpointUUID != nil {
			continue
		}
		exposure := v4_2_0.ApplicationExposedCidr{ApplicationUUID: row.ApplicationUUID, Cidr: row.Cidr}
		if _, ok := seen[exposure]; !ok {
			seen[exposure] = struct{}{}
			result = append(result, exposure)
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

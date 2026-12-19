// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package to_v4_2_0

import (
	"context"

	corelogger "github.com/juju/juju/core/logger"
	coreunit "github.com/juju/juju/core/unit"
	"github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/export/types/v4_2_0"
	"github.com/juju/juju/internal/logger"
)

// deltas is the engineer-owned implementation of the Deltas interface
// declared in transform.go. When Deltas has methods, add receivers on
// this type or the package will not compile.
type deltas struct {
	logger corelogger.Logger
}

var _ Deltas = deltas{}

// NewDeltas returns the engineer-written delta implementation for the
// 4.1.0 -> 4.2.0 transform.
func NewDeltas() Deltas {
	return deltas{logger: logger.GetLogger("juju.domain.modelimport.transformer")}
}

// SecretRemoteUnitConsumer associates tracked revisions with their offer
// connection. Unresolvable rows are dropped with a warning; the next normal
// secret read recreates tracking, but this conversion emits no watcher event.
func (d deltas) SecretRemoteUnitConsumer(
	ctx context.Context,
	src []v4_1_0.SecretRemoteUnitConsumer,
	model *v4_1_0.ModelExport,
) ([]v4_2_0.SecretRemoteUnitConsumer, error) {
	offerConnections := make(map[string]struct{}, len(model.ApplicationRemoteConsumer))
	for _, consumer := range model.ApplicationRemoteConsumer {
		offerConnections[consumer.OfferConnectionUUID] = struct{}{}
	}
	appUUIDs := make(map[string]string, len(model.Application))
	for _, app := range model.Application {
		appUUIDs[app.Name] = app.UUID
	}

	result := make([]v4_2_0.SecretRemoteUnitConsumer, 0, len(src))
	for _, consumer := range src {
		unitName := coreunit.Name(consumer.UnitName)
		if err := unitName.Validate(); err != nil {
			d.logger.Warningf(ctx, "dropping remote consumer %q of secret %q: invalid unit name: %v",
				consumer.UnitName, consumer.SecretID, err)
			continue
		}
		appUUID, ok := appUUIDs[unitName.Application()]
		if !ok {
			d.logger.Warningf(ctx, "dropping remote consumer %q of secret %q: application not found",
				consumer.UnitName, consumer.SecretID)
			continue
		}
		if _, ok := offerConnections[appUUID]; !ok {
			d.logger.Warningf(ctx, "dropping remote consumer %q of secret %q: offer connection not found",
				consumer.UnitName, consumer.SecretID)
			continue
		}
		result = append(result, v4_2_0.SecretRemoteUnitConsumer{
			SecretID:            consumer.SecretID,
			OfferConnectionUUID: appUUID,
			UnitName:            consumer.UnitName,
			CurrentRevision:     consumer.CurrentRevision,
		})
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

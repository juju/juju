// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package export

import (
	"slices"

	"gopkg.in/yaml.v3"

	coreerrors "github.com/juju/juju/core/errors"
	"github.com/juju/juju/core/semversion"
	ctrlv4_1_0 "github.com/juju/juju/domain/export/types/controller/v4_1_0"
	ctrlv4_2_0 "github.com/juju/juju/domain/export/types/controller/v4_2_0"
	"github.com/juju/juju/domain/export/types/latest"
	v4_0_18 "github.com/juju/juju/domain/export/types/v4_0_18"
	v4_1_0 "github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/export/types/v4_2_0"
	"github.com/juju/juju/internal/errors"
)

// PayloadDecodeFunc decodes YAML bytes into the concrete generated
// model- or controller-export payload type (vX_Y_Z.ModelExport or
// vX_Y_Z.ControllerExport) for one export version. Both registries below are
// keyed on it; which payload kind comes back is fixed by the registry the
// decoder was looked up in.
type PayloadDecodeFunc func(data []byte) (any, error)

// payloadDecoders maps each supported export version to the decoder producing
// its concrete generated payload type. Every entry of [ExportVersions] must
// have a decoder here; the completeness is asserted by tests so that adding a
// new export version forces this registry to be updated. [ProjectionViewForPayload]
// does not need a per-version entry: it runs on the transformed latest payload.
var payloadDecoders = map[semversion.Number]PayloadDecodeFunc{
	semversion.MustParse("4.0.18"): decodePayload[v4_0_18.ModelExport],
	semversion.MustParse("4.1.0"):  decodePayload[v4_1_0.ModelExport],
	semversion.MustParse("4.2.0"):  decodePayload[v4_2_0.ModelExport],
}

func decodePayload[T any](data []byte) (any, error) {
	out, err := decodeInto[T](data)
	if err != nil {
		return nil, errors.Capture(err)
	}
	return out, nil
}

// decodeInto decodes YAML data into a concrete generated payload value. The
// decoder uses gopkg.in/yaml.v3; the generated payload structs carry yaml
// struct tags, so the source-side encoder must marshal with matching tag
// semantics.
func decodeInto[T any](data []byte) (T, error) {
	var out T
	if err := yaml.Unmarshal(data, &out); err != nil {
		return out, errors.Capture(err)
	}
	return out, nil
}

// DecodePayload decodes YAML data into the concrete generated
// vX_Y_Z.ModelExport payload type for the given export version. It returns an
// error satisfying [coreerrors.NotSupported] when the version is not a known
// export payload version, and an error satisfying [coreerrors.NotValid] when
// the bytes cannot be decoded as that version's payload.
//
// An unknown version is reported through [CheckPayloadVersionSupported] so the
// operator is told which controller to upgrade rather than only which version
// was rejected.
func DecodePayload(version semversion.Number, data []byte) (any, error) {
	decode, ok := payloadDecoders[version]
	if !ok {
		if err := CheckPayloadVersionSupported(version); err != nil {
			return nil, errors.Capture(err)
		}
		// No decoder found for the version.
		return nil, errors.Errorf(
			"model export payload version %q has no decoder: %w", version, coreerrors.NotSupported)
	}
	payload, err := decode(data)
	if err != nil {
		return nil, errors.Errorf(
			"decoding model export payload at version %q: %w", version, err,
		).Add(coreerrors.NotValid)
	}
	return payload, nil
}

// controllerPayloadDecoders maps each supported controller export version to
// the decoder producing its concrete generated payload type. Every entry of
// [ControllerExportVersions] must have a decoder here; completeness is
// asserted by tests.
var controllerPayloadDecoders = map[semversion.Number]PayloadDecodeFunc{
	semversion.MustParse("4.1.0"): decodePayload[ctrlv4_1_0.ControllerExport],
	semversion.MustParse("4.2.0"): decodePayload[ctrlv4_2_0.ControllerExport],
}

// DecodeControllerPayload decodes YAML into the concrete controller payload
// type for the given version. Errors mirror DecodePayload semantics:
// [coreerrors.NotSupported] for an unknown version and [coreerrors.NotValid]
// for undecodable bytes.
func DecodeControllerPayload(version semversion.Number, data []byte) (any, error) {
	decode, ok := controllerPayloadDecoders[version]
	if !ok {
		if err := checkControllerPayloadVersionSupported(version); err != nil {
			return nil, errors.Capture(err)
		}
		// No decoder found for the version.
		return nil, errors.Errorf(
			"controller export payload version %q has no decoder: %w", version, coreerrors.NotSupported)
	}
	payload, err := decode(data)
	if err != nil {
		return nil, errors.Errorf(
			"decoding controller export payload at version %q: %w", version, err,
		).Add(coreerrors.NotValid)
	}
	return payload, nil
}

// checkControllerPayloadVersionSupported reports whether this controller
// holds the given controller-export schema version, returning an error
// satisfying [coreerrors.NotSupported] when it does not. The message names
// the controller to upgrade, mirroring [CheckPayloadVersionSupported] but
// evaluated against [ControllerExportVersions].
//
// Unlike [CheckPayloadVersionSupported], which the migrationtarget facade calls
// to precheck a version before the payload is fetched, this stays unexported:
// the controller payload is only ever decoded, by [DecodeControllerPayload]
// right below, so there is nothing to precheck separately. Export it when the
// backups import path needs to validate a version on its own.
func checkControllerPayloadVersionSupported(version semversion.Number) error {
	if slices.Contains(ControllerExportVersions, version) {
		return nil
	}
	return errors.Errorf(
		"controller export payload version %q is not one of the controller export formats this controller supports (%v); upgrade this controller first: %w",
		version, ControllerExportVersions, coreerrors.NotSupported)
}

// ProjectionView is the version-neutral projection of decoded model export
// payload fields needed by migration prechecks and target-side bootstrap.
type ProjectionView struct {
	// AgentTargetVersion is the model's target agent version from the
	// payload's agent_version row. It is zero when the payload carries no
	// agent_version row.
	AgentTargetVersion semversion.Number

	// AgentStream is the name of the agent_stream row referenced by the
	// payload's agent_version row. It is empty when the payload carries no
	// agent_version row.
	AgentStream string
}

// ProjectionViewForPayload builds the precheck projection from the transformed,
// target-version model-DB payload. Because the transformer normalizes every
// source version to [latest.ModelExport] before this runs, the projection only
// ever handles one payload shape: adding a new export version needs a decoder
// entry and a transformer step, but no change here.
func ProjectionViewForPayload(payload latest.ModelExport) (ProjectionView, error) {
	var view ProjectionView
	if err := setAgentTargetVersion(&view, len(payload.AgentVersion), func(i int) string {
		return payload.AgentVersion[i].TargetVersion
	}); err != nil {
		return ProjectionView{}, errors.Capture(err)
	}
	if err := setAgentStream(&view, payload); err != nil {
		return ProjectionView{}, errors.Capture(err)
	}
	return view, nil
}

// setAgentTargetVersion parses the payload's single agent_version row into the
// view. The agent_version table holds at most one row; more than one is a
// malformed payload.
func setAgentTargetVersion(view *ProjectionView, rows int, targetVersion func(int) string) error {
	if rows == 0 {
		return nil
	}
	if rows > 1 {
		return errors.Errorf(
			"model export payload has %d agent_version rows, expected at most 1 %w",
			rows, coreerrors.NotValid)
	}
	parsed, err := semversion.Parse(targetVersion(0))
	if err != nil {
		return errors.Errorf(
			"parsing model export payload agent target version: %w", err,
		).Add(coreerrors.NotValid)
	}
	view.AgentTargetVersion = parsed
	return nil
}

// setAgentStream resolves the agent_version foreign key instead of trusting
// potentially stale model config. A missing reference is a malformed payload.
// setAgentTargetVersion must establish the single-row invariant first.
func setAgentStream(view *ProjectionView, payload latest.ModelExport) error {
	if len(payload.AgentVersion) == 0 {
		return nil
	}
	streamID := payload.AgentVersion[0].StreamID
	for _, stream := range payload.AgentStream {
		if stream.ID == nil || *stream.ID != streamID {
			continue
		}
		if stream.Name == "" {
			return errors.Errorf(
				"model export payload agent_stream ID %d has an empty name: %w",
				streamID, coreerrors.NotValid)
		}
		view.AgentStream = stream.Name
		return nil
	}
	return errors.Errorf(
		"model export payload agent_version references missing agent_stream ID %d: %w",
		streamID, coreerrors.NotValid)
}

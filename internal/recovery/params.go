// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package recovery

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/core/machine"
	"github.com/juju/juju/core/semversion"
	"github.com/juju/juju/internal/cloudconfig/instancecfg"
	"github.com/juju/juju/internal/errors"
)

const (
	// ParamsFile is the recovery marker and populated parameters file.
	ParamsFile = agent.RecoveryParamsFile

	// ArchiveFile is the data-directory-relative path of the uploaded archive.
	ArchiveFile = "recovery/archive.tar.gz"

	// StartedFile records that database initialisation was claimed. It is
	// retained on failure so an interrupted initialisation is never
	// replayed.
	StartedFile = "recovery/initialisation-started"

	// InitialisedFile records that recovery initialisation succeeded for the
	// archive. Subsequent restarts start the agent directly without replaying
	// initialisation.
	InitialisedFile = "recovery/initialisation-complete"

	// CompletedFile records that the recovered controller was finalised
	// and ordinary workers may start.
	CompletedFile = "recovery/completed"
)

// Params holds the recovery inputs delivered with the replacement instance.
// Machine replacements embed StateInitializationParams in NodeConfig;
// Kubernetes replacements omit NodeConfig so credentials stay in the
// api-server's read-only bootstrap-params mount rather than the shared
// controller volume.
type Params struct {
	ArchivePath  string            `yaml:"archive-path"`
	SHA256       string            `yaml:"sha256"`
	AgentVersion semversion.Number `yaml:"agent-version"`
	// ControllerID retains the historical machine-name key on both substrates.
	ControllerID string                                `yaml:"machine-name"`
	Node         instancecfg.StateInitializationParams `yaml:"-"`
	NodeConfig   string                                `yaml:"node-config,omitempty"`
}

// Marshal returns the recovery parameters with the node configuration embedded.
func (p Params) Marshal() ([]byte, error) {
	data, err := p.Node.Marshal()
	if err != nil {
		return nil, errors.Capture(err)
	}
	p.NodeConfig = string(data)
	return yaml.Marshal(p)
}

// MarshalWithoutNode returns the recovery parameters without an embedded node
// configuration. Consumers load StateInitializationParams from the sibling
// bootstrap-params file when NodeConfig is omitted.
func (p Params) MarshalWithoutNode() ([]byte, error) {
	p.NodeConfig = ""
	return yaml.Marshal(p)
}

// Unmarshal parses and validates the recovery parameters, including the
// embedded node configuration when present. Empty or whitespace-only data is
// rejected as incomplete. When NodeConfig is omitted, the caller must supply
// StateInitializationParams separately (for example via ReadParams).
func (p *Params) Unmarshal(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("incomplete recovery parameters")
	}
	var parsed Params
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return errors.Capture(err)
	}
	sum := strings.TrimPrefix(parsed.SHA256, "sha256-")
	if parsed.ArchivePath == "" || len(sum) != 64 || parsed.AgentVersion == semversion.Zero ||
		parsed.ControllerID == "" {
		return errors.New("incomplete recovery parameters")
	}
	if _, err := hex.DecodeString(sum); err != nil {
		return errors.New("invalid recovery checksum")
	}
	if err := machine.Name(parsed.ControllerID).Validate(); err != nil {
		return errors.Capture(err)
	}
	if parsed.NodeConfig != "" {
		if err := parsed.Node.Unmarshal([]byte(parsed.NodeConfig)); err != nil {
			return errors.Capture(err)
		}
		if parsed.Node.AgentVersion != parsed.AgentVersion {
			return errors.New("incomplete recovery parameters")
		}
	}
	*p = parsed
	return nil
}

// ReadParams reads and validates the recovery parameters from dataDir. When
// NodeConfig is omitted, StateInitializationParams is loaded from dataDir's
// bootstrap-params file.
func ReadParams(dataDir string) (Params, error) {
	p, err := readParamsFile(dataDir)
	if err != nil {
		return Params{}, err
	}
	if p.NodeConfig == "" {
		bootstrapData, err := os.ReadFile(filepath.Join(dataDir, instancecfg.FileNameBootstrapParams))
		if err != nil {
			return Params{}, errors.Errorf("reading recovery bootstrap parameters: %w", err)
		}
		if err := p.Node.Unmarshal(bootstrapData); err != nil {
			return Params{}, errors.Capture(err)
		}
		if p.Node.AgentVersion != p.AgentVersion {
			return Params{}, errors.New("incomplete recovery parameters")
		}
	}
	return p, nil
}

func readParamsFile(dataDir string) (Params, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, ParamsFile))
	if err != nil {
		return Params{}, errors.Errorf("reading recovery parameters: %w", err)
	}
	var p Params
	if err := p.Unmarshal(data); err != nil {
		return Params{}, err
	}
	return p, nil
}

// ImportComplete checks the completion marker against the archive named in
// the recovery parameters. The agent can reach its wait before parameters
// are populated. Kubernetes keeps the node credentials in a separate mount.
func ImportComplete(dataDir string) (bool, error) {
	if _, err := os.Stat(filepath.Join(dataDir, InitialisedFile)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, errors.Capture(err)
	}
	params, err := readParamsFile(dataDir)
	if err != nil {
		return false, errors.Capture(err)
	}
	return HasMarker(dataDir, InitialisedFile, params.SHA256)
}

// IsRecovery reports whether dataDir contains recovery parameters. A missing
// file means ordinary startup; any regular file, empty or populated, marks a
// recovery target.
func IsRecovery(dataDir string) (bool, error) {
	return agent.IsRecovery(dataDir)
}

// HasMarker reports whether the marker exists and belongs to the archive.
func HasMarker(dataDir, name, checksum string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errors.Capture(err)
	}
	// The digest is compared in its canonical form: the same archive
	// must not be reported as another one when a marker or a parameter
	// spells the checksum differently.
	if canonicalChecksum(string(data)) != canonicalChecksum(checksum) {
		return false, errors.Errorf("recovery state file %q records a different archive checksum", name)
	}
	return true, nil
}

// BeginInitialisation records exclusive ownership before database
// initialisation. The marker is retained on failure: a partially
// initialised database must never be replayed or opened by another
// initialiser.
func BeginInitialisation(dataDir, checksum string) error {
	filename := filepath.Join(dataDir, StartedFile)
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		return errors.Capture(err)
	}
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.Errorf("claiming recovery initialisation: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(canonicalChecksum(checksum) + "\n"); err != nil {
		return errors.Capture(err)
	}
	if err := f.Sync(); err != nil {
		return errors.Capture(err)
	}
	dir, err := os.Open(filepath.Dir(filename))
	if err != nil {
		return errors.Capture(err)
	}
	defer dir.Close()
	return errors.Capture(dir.Sync())
}

// WriteMarker atomically persists a recovery marker recording the canonical
// archive checksum before consumers can proceed.
func WriteMarker(dataDir, name, checksum string) error {
	filename := filepath.Join(dataDir, name)
	dirPath := filepath.Dir(filename)
	if err := os.MkdirAll(dirPath, 0700); err != nil {
		return errors.Capture(err)
	}
	tmp, err := os.CreateTemp(dirPath, ".marker-*")
	if err != nil {
		return errors.Errorf("writing recovery marker: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(canonicalChecksum(checksum) + "\n"); err != nil {
		_ = tmp.Close()
		return errors.Capture(err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return errors.Capture(err)
	}
	if err := tmp.Close(); err != nil {
		return errors.Capture(err)
	}
	if err := os.Rename(tmpName, filename); err != nil {
		return errors.Capture(err)
	}
	cleanup = false
	dir, err := os.Open(dirPath)
	if err != nil {
		return errors.Capture(err)
	}
	defer dir.Close()
	return errors.Capture(dir.Sync())
}

// canonicalChecksum returns the form of a SHA-256 digest recorded in and
// compared against recovery markers: whitespace-trimmed and lowercase,
// without the optional "sha256-" prefix that parameters also accept.
func canonicalChecksum(sum string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(sum), "sha256-"))
}

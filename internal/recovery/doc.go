// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package recovery validates controller backup archives and replays their
// databases during recovery. The client verifies the archive checksum and
// decodes the controller and model dumps to build the preflight summary.
// For archives with a manifest, it checks that the manifest and archive
// entries agree.
//
// The client stages database dumps in its temporary directory. The replacement
// stages the dumps and files archive under the agent data directory for
// validation, replay and object restoration.
package recovery

// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package recovery runs the one-time finalisation of a recovered controller
// before ordinary workers start.
//
// Finalisation is gated on target-local markers in the agent data directory:
//
//  1. Verify the recovery database initialisation marker matches the archive.
//  2. If the completion marker is not yet recorded, run the substrate
//     finalisation operation, record the controller bootstrap flag and persist
//     the target-local completion marker.
//  3. Remove the staged recovery archive (best effort once completed).
//  4. Unlock the bootstrap gate so ordinary controller workers can start.
package recovery

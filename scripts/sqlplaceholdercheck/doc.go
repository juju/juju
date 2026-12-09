// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// sqlplaceholdercheck checks statically visible raw SQL at known database/sql
// and schema.MakePatch sinks and package-local forwarding wrappers.
// SQLite binds $N names in first-appearance order, not numeric order; repeated
// names share a binding. Number parameters $1, $2, ... in first-appearance
// order and supply arguments in that order to preserve positional binding.
//
// The checker uses syntactic sinks and wrappers rather than dataflow analysis.
// It resolves promoted helpers through same-package embedded types, but not
// through types in other packages. Dynamic queries and indirect callers may
// be missed. Prepare and PrepareContext are sinks only with one and two
// arguments respectively; calls to the Sqlair package are excluded.
// Prepared statements bind arguments later. Unrelated methods with the same
// names may be reported for anonymous placeholders or numbering. Bind counts
// are checked only for queries with at least one $N.
// For an intentional exception, place a line comment of the form
// "// sqlplaceholdercheck:ignore <reason>" immediately before the call.
// The form without the space after // is also accepted. Unused directives and
// directives without a reason are reported.
//
// This is not a PostgreSQL parser: bracketed expressions are treated as
// SQLite quoted identifiers, so ARRAY and subscript placeholders are missed.
// JSONB ? operators and dollar-quoted bodies may be misidentified. SQLite's
// ?NNN form is not distinguished from anonymous ? placeholders.
package main

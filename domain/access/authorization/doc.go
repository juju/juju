// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package authorization defines Juju's embedded OpenFGA authorization model and
// store constants.
//
// OpenFGA is an authorization engine typically deployed as a separate service:
// clients call its API, and OpenFGA manages its own database schema. Juju's
// integration instead embeds the OpenFGA engine in the controller process. Juju
// owns the schema and uses a custom datastore adapter so OpenFGA storage goes
// through Juju's transaction runner and uses the existing Dqlite database. This
// lets Juju write a resource and its grants in the same transaction when both
// are in the same database.
//
// # The store and authorization model
//
// An OpenFGA store groups the relationship tuples and authorization models used
// together. Juju seeds one store with a fixed ID in each controller's own
// database. A tuple records a fact, such as a user's grant on a model or an
// offer's link to its parent model.
//
// An OpenFGA authorization model defines what those facts mean. It specifies
// which relationships are valid and how permissions are inherited. For example,
// write access to a Juju model implies read access, and an offer can inherit
// admin access from its parent model. The authorization model is a set of
// rules, not a Juju model or a list of grants. Tuples identify resources by
// UUID; a tuple does not prove that the referenced resource still exists.
//
// At bootstrap, the controller schema seeds the store and model schema. The SQL
// is generated from model.fga and frozen after release so dependency updates
// cannot change the schema patch hash.
//
// # Updating the authorization model
//
//  1. Modify model.fga and give the authorization model a new ID.
//  2. Update the generator and the go:generate directive to target a new SQL
//     migration file. Keep earlier released SQL patches unchanged.
//  3. Run the generator to create a schema patch with the new model.
//  4. Check whether the new rules require changes to stored tuples. If they do,
//     plan the tuple migration before switching permission checks to the new
//     model.
//  5. Add tests for the changed rules and run `go test ./domain/schema` to
//     verify the latest seeded model and its correspondence with model.fga.
//
// # Porting upstream SQLite migrations
//
// Juju does not run OpenFGA's SQLite migrations directly. When updating the
// pinned OpenFGA version, compare the upstream SQLite migrations with Juju's
// controller schema (domain/schema/dqlite/controller/sql/0330-openfga.sql) and
// port the changes Juju needs. Record each reviewed file and its SHA-256 in the
// review manifest (sqlite-migrations.tsv). Mark it as ported, already covered,
// or not applicable, and reference the corresponding Juju schema change or
// explain why no change is needed.
//
// Tests in ./domain/access/authorization check the manifest against the pinned
// module. The check flags new, changed or removed migrations for review.
package authorization

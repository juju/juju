# OpenFGA in Juju

OpenFGA is an authorisation engine typically deployed as a separate service: clients call its API, and
OpenFGA manages its own database schema. Juju's integration instead embeds the
OpenFGA engine in the controller process. Juju owns the schema and uses a
custom datastore adapter so OpenFGA storage goes through Juju's transaction
runner and uses the existing Dqlite database. This lets Juju write a resource
and its grants in the same transaction when both are in the same database.

## The store and authorisation model

An OpenFGA **store** groups the relationship tuples and authorisation models
used together. Juju seeds one store with a fixed ID in each controller's own
database. A tuple records a fact, such as a user's grant on a model or an
offer's link to its parent model.

An OpenFGA **authorisation model** defines what those facts mean. It specifies
which relationships are valid and how permissions are inherited. For example,
write access to a Juju model implies read access, and an offer can inherit
admin access from its parent model. The authorisation model is a set of rules,
not a Juju model or a list of grants. Tuples identify resources by UUID; a
tuple does not prove that the referenced resource still exists.

Both local and external identities use the OpenFGA `user` type. The `everyone@external` user is represented as `user:*`, so a grant to that tag applies to both local
and external users.

At bootstrap, the [controller schema](../../schema/controller.go) seeds the
store and model v1 from the committed [model seed SQL](../../schema/controller/sql/0033-openfga-model-v1.sql).
The SQL is generated from [model_v1.fga](model_v1.fga) and frozen after release
so dependency updates cannot change the schema patch hash. The bootstrap test
compares the stored model semantically with the compiled DSL; a separate digest
check guards the committed SQL against accidental edits.

## Updating the authorisation model

1. Add a new versioned DSL file and give the authorisation model a new ID.
2. Add a schema patch with the generated model to the existing store. Register
   a `.PATCH.sql` post-patch for changes within the same major.minor version.
   Keep earlier model definitions, IDs and released patches unchanged. The v1
   generator never overwrites its destination.
3. Check whether the new rules require changes to stored tuples. If they do,
   plan the tuple migration before switching permission checks to the new model.
4. Add tests for the changed rules and run `go test ./domain/schema` to verify
   the seed and its correspondence with the DSL.

## Porting upstream SQLite migrations

Juju does not run OpenFGA's SQLite migrations directly. When updating the pinned
OpenFGA version, compare the upstream SQLite migrations with Juju's
[controller schema](../../schema/controller/sql/0032-openfga.sql) and port the
changes Juju needs. Record each reviewed file and its SHA-256 in the
[review manifest](sqlite-migrations.tsv). Mark it as **ported**, **already
covered**, or **not applicable**, and reference the corresponding Juju schema
change or explain why no change is needed.

Run `go test ./domain/access/authorisation` to check the manifest against the
pinned module. The check flags new, changed or removed migrations for review.

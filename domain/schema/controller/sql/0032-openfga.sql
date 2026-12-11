-- OpenFGA logical storage, owned by Juju's controller schema and adapted from
-- OpenFGA's schema upstream.
--
-- There is a lack of foreign-key constraints in this schema because the upstream
-- schema also lacks them and when running the OpenFGA conformance tests,
-- foreign-key constraints would cause failures.
CREATE TABLE openfga_store (
    id TEXT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    deleted_at TIMESTAMP
);

CREATE TABLE openfga_authorization_model (
    store_id TEXT NOT NULL,
    model_id TEXT NOT NULL,
    model TEXT NOT NULL,
    PRIMARY KEY (store_id, model_id)
);

CREATE TABLE openfga_assertion (
    store_id TEXT NOT NULL,
    model_id TEXT NOT NULL,
    assertions BLOB NOT NULL,
    PRIMARY KEY (store_id, model_id)
);

CREATE TABLE openfga_tuple (
    store_id TEXT NOT NULL,
    object_type TEXT NOT NULL,
    object_id TEXT NOT NULL,
    relation TEXT NOT NULL,
    user_object_type TEXT NOT NULL,
    user_object_id TEXT NOT NULL,
    user_relation TEXT NOT NULL,
    user_type TEXT NOT NULL,
    condition_name TEXT NOT NULL DEFAULT '',
    condition_context BLOB,
    ulid TEXT NOT NULL,
    inserted_at TIMESTAMP NOT NULL DEFAULT (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW')),
    PRIMARY KEY (store_id, object_type, object_id, relation, user_object_type, user_object_id, user_relation)
);

CREATE UNIQUE INDEX idx_openfga_tuple_ulid ON openfga_tuple (store_id, ulid);

CREATE INDEX idx_openfga_tuple_user
ON openfga_tuple (store_id, object_type, relation, user_object_type, user_object_id, user_relation);

CREATE INDEX idx_openfga_tuple_partial_user
ON openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id, user_relation)
WHERE user_type = 'user';

CREATE INDEX idx_openfga_tuple_partial_userset
ON openfga_tuple (store_id, object_type, object_id, relation, user_object_type, user_object_id, user_relation)
WHERE user_type = 'userset';

INSERT INTO openfga_store (id, name, created_at, updated_at)
VALUES ('01J00000000000000000000000', 'juju', '2026-11-11T00:00:00.000000000Z', '2026-11-11T00:00:00.000000000Z');

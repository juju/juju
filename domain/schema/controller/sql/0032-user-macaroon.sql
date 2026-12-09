-- user_macaroon_root_key holds the root keys for the per-user macaroon
-- root key store. The store keeps its own table, rather than splitting the
-- shared root key store by namespace, so stores can never be conflated with
-- each other.
CREATE TABLE user_macaroon_root_key (
    id TEXT NOT NULL PRIMARY KEY,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP NOT NULL,
    root_key TEXT NOT NULL
);

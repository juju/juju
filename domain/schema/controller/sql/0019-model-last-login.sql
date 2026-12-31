CREATE TABLE model_last_login (
    model_uuid TEXT NOT NULL,
    user_uuid TEXT NOT NULL,
    time TIMESTAMP NOT NULL,
    PRIMARY KEY (model_uuid, user_uuid),
    CONSTRAINT fk_model_last_login_model
    FOREIGN KEY (model_uuid)
    REFERENCES model (uuid),
    CONSTRAINT fk_model_last_login_user
    FOREIGN KEY (user_uuid)
    REFERENCES user (uuid)
);

CREATE INDEX idx_model_last_login_user_uuid_time
ON model_last_login (user_uuid, time);

CREATE VIEW v_user_last_login AS
-- Every user has one row; last_login is NULL if they have never logged in.
-- MAX(time) has no declared type in SQLite, so it cannot be scanned into
-- time.Time. Selecting the column itself retains the TIMESTAMP type.
SELECT
    u.uuid AS user_uuid,
    (
        SELECT login.time
        FROM model_last_login AS login
        WHERE login.user_uuid = u.uuid
        ORDER BY login.time DESC
        LIMIT 1
    ) AS last_login
FROM "user" AS u;

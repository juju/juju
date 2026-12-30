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
-- Select the timestamp column directly so SQLite retains its scan type.
SELECT DISTINCT
    login.time AS last_login,
    login.user_uuid AS user_uuid
FROM model_last_login AS login
WHERE NOT EXISTS (
    SELECT 1
    FROM model_last_login AS later
    WHERE later.user_uuid = login.user_uuid
      AND later.time > login.time
);

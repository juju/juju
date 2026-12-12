CREATE TABLE removal_type (
    id INT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL
);

CREATE UNIQUE INDEX idx_removal_type_name
ON removal_type (name);

INSERT INTO removal_type VALUES
(0, 'relation'),
(1, 'unit'),
(2, 'application'),
(3, 'machine'),
(4, 'model'),
(5, 'storage instance'),
(6, 'storage attachment'),
(7, 'storage volume'),
(8, 'storage filesystem'),
(9, 'storage volume attachment'),
(10, 'storage volume attachment plan'),
(11, 'storage filesystem attachment'),
(12, 'remote application offerer'),
(13, 'relation with remote offerer'),
(14, 'relation with remote consumer'),
(15, 'controller-model'),
(16, 'user secret'),
(17, 'obsolete user secret revisions'),
(18, 'charm secret'),
(19, 'resource'),
(20, 'charm'),
(21, 'undeployed unit');


CREATE TABLE removal (
    uuid TEXT NOT NULL PRIMARY KEY,
    removal_type_id INT NOT NULL,
    entity_uuid TEXT NOT NULL,
    force BOOLEAN NOT NULL DEFAULT FALSE,
    -- Indicates when the job should be actioned by the worker,
    -- allowing us to schedule removals in the future.
    scheduled_for DATETIME NOT NULL DEFAULT (STRFTIME('%Y-%m-%d %H:%M:%f', 'NOW', 'utc')),
    -- JSON for free-form job argumentation.
    arg TEXT,
    CONSTRAINT fk_removal_type
    FOREIGN KEY (removal_type_id)
    REFERENCES removal_type (id)
);

CREATE INDEX idx_removal_type_entity_arg
ON removal (removal_type_id, entity_uuid, arg);

CREATE INDEX idx_removal_scheduled_for
ON removal (scheduled_for);

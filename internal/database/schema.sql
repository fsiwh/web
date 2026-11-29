-- Table changes introduced by Go migration 31. Used only by sqlc.
ALTER TABLE responsibilities RENAME TO functions;
ALTER TABLE functions ADD COLUMN organization_id INTEGER NOT NULL DEFAULT 1;
CREATE TABLE user_functions (
    user_id INTEGER NOT NULL,
    function_id TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, function_id)
);

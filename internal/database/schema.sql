-- Table changes introduced by Go migration 31. Used only by sqlc.
ALTER TABLE responsibilities RENAME TO functions;
CREATE TABLE organizations (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE) STRICT;
ALTER TABLE functions ADD COLUMN organization_id INTEGER NOT NULL DEFAULT 1;
CREATE TABLE user_functions (
    user_id INTEGER NOT NULL,
    function_id TEXT NOT NULL,
    position INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, function_id)
);

CREATE TABLE public_ids (
    namespace TEXT NOT NULL,
    record_id TEXT NOT NULL,
    public_id TEXT NOT NULL,
    retired INTEGER NOT NULL DEFAULT 0,
    UNIQUE (namespace, record_id),
    UNIQUE (namespace, public_id)
) STRICT;

CREATE TABLE public_id_sequences (
    namespace TEXT PRIMARY KEY,
    last_id INTEGER NOT NULL
) STRICT;

-- Tables provided by Go migrations rather than the SQL migration directory.
CREATE TABLE public_ids (
    namespace TEXT NOT NULL,
    record_id TEXT NOT NULL,
    public_id TEXT NOT NULL,
    retired INTEGER NOT NULL DEFAULT 0,
    UNIQUE (namespace, record_id),
    UNIQUE (namespace, public_id)
);

CREATE TABLE organizations (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);

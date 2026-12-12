CREATE TABLE server_groups (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL COLLATE NOCASE UNIQUE,
    description TEXT    NOT NULL DEFAULT '',
    is_default  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

-- At most one default group.
CREATE UNIQUE INDEX server_groups_one_default ON server_groups (is_default) WHERE is_default = 1;

CREATE TABLE servers (
    id                INTEGER PRIMARY KEY,
    name              TEXT    NOT NULL,
    group_id          INTEGER NOT NULL REFERENCES server_groups (id),
    host              TEXT    NOT NULL,
    port              INTEGER NOT NULL,
    username          TEXT    NOT NULL,
    password          TEXT    NOT NULL DEFAULT '',
    private_key       TEXT    NOT NULL DEFAULT '',
    key_passphrase    TEXT    NOT NULL DEFAULT '',
    hostname          TEXT    NOT NULL DEFAULT '',
    datacenter        TEXT    NOT NULL DEFAULT 'NA',
    country           TEXT    NOT NULL DEFAULT 'NA',
    city              TEXT    NOT NULL DEFAULT 'NA',
    host_key          TEXT    NOT NULL DEFAULT '',
    system_info       TEXT    NOT NULL DEFAULT '', -- Server Info box: facts collected over SSH (JSON)
    system_info_at    INTEGER,
    last_connected_at INTEGER,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    UNIQUE (host, port)
);

CREATE INDEX servers_group_id ON servers (group_id);

CREATE TABLE settings (
    key        TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE scripts (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL COLLATE NOCASE UNIQUE,
    pre_install     TEXT    NOT NULL DEFAULT '',
    source_type     TEXT    NOT NULL CHECK (source_type IN ('body', 'command')),
    body            TEXT    NOT NULL DEFAULT '',
    install_command TEXT    NOT NULL DEFAULT '',
    post_install    TEXT    NOT NULL DEFAULT '',
    inputs          TEXT    NOT NULL DEFAULT '[]', -- JSON array
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    last_used_at    INTEGER
);

-- File library. Contents live in storage.files_dir under stored_name.
CREATE TABLE files (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL,
    stored_name  TEXT    NOT NULL UNIQUE,
    size         INTEGER NOT NULL,
    sha256       TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
);

CREATE TABLE processes (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL,
    type         TEXT    NOT NULL,             -- command | script | template | upload
    status       TEXT    NOT NULL,             -- running | succeeded | failed | cancelled
    has_errors   INTEGER NOT NULL DEFAULT 0,
    concurrency  INTEGER NOT NULL,
    on_error     TEXT    NOT NULL,             -- continue | stop
    target_label TEXT    NOT NULL,
    targets      TEXT    NOT NULL,             -- JSON: selected groups and servers
    config       TEXT    NOT NULL,             -- JSON snapshot of what runs
    total        INTEGER NOT NULL DEFAULT 0,
    done         INTEGER NOT NULL DEFAULT 0,
    failed       INTEGER NOT NULL DEFAULT 0,
    error        TEXT    NOT NULL DEFAULT '',
    started_at   INTEGER NOT NULL,
    ended_at     INTEGER
);

CREATE INDEX processes_status ON processes (status);

CREATE TABLE process_targets (
    id          INTEGER PRIMARY KEY,
    process_id  INTEGER NOT NULL REFERENCES processes (id) ON DELETE CASCADE,
    server_id   INTEGER NOT NULL,              -- no FK: history survives server deletion
    server_name TEXT    NOT NULL,
    host        TEXT    NOT NULL,
    status      TEXT    NOT NULL,              -- pending | running | succeeded | failed | skipped
    exit_code   INTEGER,
    error       TEXT    NOT NULL DEFAULT '',
    stdout      TEXT    NOT NULL DEFAULT '',
    stderr      TEXT    NOT NULL DEFAULT '',
    combined    INTEGER NOT NULL DEFAULT 0,    -- 1 when run in a PTY (stdout holds everything)
    truncated   INTEGER NOT NULL DEFAULT 0,
    out_hash    TEXT    NOT NULL DEFAULT '',
    err_text    TEXT    NOT NULL DEFAULT '',
    err_hash    TEXT    NOT NULL DEFAULT '',
    bytes_done  INTEGER NOT NULL DEFAULT 0,
    bytes_total INTEGER NOT NULL DEFAULT 0,
    steps       TEXT    NOT NULL DEFAULT '[]', -- per-step results of Template Runner targets (JSON array)
    started_at  INTEGER,
    ended_at    INTEGER
);

CREATE INDEX process_targets_process ON process_targets (process_id);
CREATE INDEX process_targets_server ON process_targets (server_id, status);

CREATE TABLE templates (
    id           INTEGER PRIMARY KEY,
    name         TEXT    NOT NULL COLLATE NOCASE UNIQUE,
    description  TEXT    NOT NULL DEFAULT '',
    steps        TEXT    NOT NULL DEFAULT '[]', -- JSON step tree
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    last_used_at INTEGER
);

-- Admin API tokens. Only the SHA-256 of a token is stored; the token
-- itself is shown once when it is created.
CREATE TABLE api_tokens (
    id            INTEGER PRIMARY KEY,
    name          TEXT    NOT NULL,
    token_hash    TEXT    NOT NULL UNIQUE,
    prefix        TEXT    NOT NULL,
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    last_used_at  INTEGER,
    last_used_ip  TEXT    NOT NULL DEFAULT ''
);

INSERT INTO server_groups (name, description, is_default, created_at, updated_at)
VALUES ('default', 'Default server group', 1, unixepoch() * 1000, unixepoch() * 1000);

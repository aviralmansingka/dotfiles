package pgbus

// migrations mirror sqlitebus's schema at its current version, plus blobs
// (attachment bytes) and a tsvector for search.
var migrations = []string{
	`
CREATE TABLE actors (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	first_seen TIMESTAMPTZ NOT NULL,
	last_seen  TIMESTAMPTZ NOT NULL
);

CREATE TABLE channels (
	path       TEXT PRIMARY KEY,
	private    BOOLEAN NOT NULL DEFAULT false,
	created_by TEXT NOT NULL REFERENCES actors(id),
	created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE messages (
	id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	channel         TEXT NOT NULL REFERENCES channels(path),
	re              BIGINT REFERENCES messages(id),
	reply_to        BIGINT REFERENCES messages(id),
	author          TEXT NOT NULL REFERENCES actors(id),
	text            TEXT NOT NULL,
	idempotency_key TEXT,
	payload_hash    BYTEA,
	created_at      TIMESTAMPTZ NOT NULL,
	revision        BIGINT NOT NULL DEFAULT 0,
	edited_at       TIMESTAMPTZ,
	deleted_at      TIMESTAMPTZ,
	search          TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', text)) STORED,
	CHECK (re IS NULL OR re < id),
	CHECK (reply_to IS NULL OR reply_to < id),
	CHECK ((idempotency_key IS NULL) = (payload_hash IS NULL))
);
CREATE UNIQUE INDEX messages_idempotency ON messages(author, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX messages_channel ON messages(channel, id);
CREATE INDEX messages_thread  ON messages(re, id) WHERE re IS NOT NULL;
CREATE INDEX messages_author  ON messages(author, id);
CREATE INDEX messages_search  ON messages USING GIN (search);

CREATE TABLE labels (
	message BIGINT NOT NULL REFERENCES messages(id),
	key     TEXT NOT NULL,
	value   TEXT NOT NULL,
	PRIMARY KEY (message, key)
);
CREATE INDEX labels_key_value ON labels(key, value, message);

CREATE TABLE mentions (
	message BIGINT NOT NULL REFERENCES messages(id),
	actor   TEXT NOT NULL REFERENCES actors(id),
	PRIMARY KEY (message, actor)
);
CREATE INDEX mentions_actor ON mentions(actor, message);

CREATE TABLE inbox (
	actor   TEXT NOT NULL,
	message BIGINT NOT NULL REFERENCES messages(id),
	reason  TEXT NOT NULL CHECK (reason IN ('mention', 'thread', 'channel', 'decision', 'failure', 'checkpoint')),
	read_at TIMESTAMPTZ,
	PRIMARY KEY (actor, message)
);
CREATE INDEX inbox_unread ON inbox(actor, message) WHERE read_at IS NULL;

CREATE TABLE follows (
	actor      TEXT NOT NULL REFERENCES actors(id),
	channel    TEXT REFERENCES channels(path),
	thread     BIGINT REFERENCES messages(id),
	created_at TIMESTAMPTZ NOT NULL,
	CHECK ((channel IS NULL) <> (thread IS NULL))
);
CREATE UNIQUE INDEX follows_channel ON follows(channel, actor) WHERE channel IS NOT NULL;
CREATE UNIQUE INDEX follows_thread  ON follows(thread, actor)  WHERE thread IS NOT NULL;
CREATE INDEX follows_actor ON follows(actor);

CREATE TABLE read_positions (
	actor        TEXT NOT NULL REFERENCES actors(id),
	channel      TEXT NOT NULL REFERENCES channels(path),
	last_read_id BIGINT NOT NULL CHECK (last_read_id >= 0),
	updated_at   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, channel)
);

CREATE TABLE heartbeats (
	run     TEXT PRIMARY KEY,
	beat_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE blobs (
	sha256 TEXT PRIMARY KEY CHECK (length(sha256) = 64),
	data   BYTEA NOT NULL
);

CREATE TABLE attachments (
	id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	message      BIGINT NOT NULL REFERENCES messages(id),
	position     INTEGER NOT NULL,
	name         TEXT NOT NULL,
	content_type TEXT NOT NULL,
	size         BIGINT NOT NULL CHECK (size >= 0),
	sha256       TEXT NOT NULL REFERENCES blobs(sha256),
	UNIQUE (message, position)
);
CREATE INDEX attachments_sha256 ON attachments(sha256);

CREATE TABLE changes (
	seq     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	message BIGINT REFERENCES messages(id),
	kind    TEXT NOT NULL CHECK (kind IN ('post', 'edit', 'delete', 'react', 'label', 'typing', 'attach')),
	actor   TEXT,
	at      TIMESTAMPTZ NOT NULL
);

CREATE TABLE reactions (
	message    BIGINT NOT NULL REFERENCES messages(id),
	emoji      TEXT NOT NULL CHECK (emoji ~ '^[a-z0-9]'),
	actor      TEXT NOT NULL REFERENCES actors(id),
	created_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (message, emoji, actor)
);

CREATE TABLE schedules (
	id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	author      TEXT NOT NULL REFERENCES actors(id),
	channel     TEXT NOT NULL,
	re          BIGINT REFERENCES messages(id),
	text        TEXT NOT NULL,
	labels      TEXT NOT NULL DEFAULT '{}',
	next_at     TIMESTAMPTZ,
	every_s     BIGINT,
	until_at    TIMESTAMPTZ,
	times_left  INTEGER,
	n           INTEGER NOT NULL DEFAULT 0,
	canceled_at TIMESTAMPTZ,
	created_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX schedules_due ON schedules(next_at) WHERE next_at IS NOT NULL;

CREATE TABLE slack_links (
	message BIGINT PRIMARY KEY REFERENCES messages(id),
	channel TEXT NOT NULL,
	ts      TEXT NOT NULL,
	origin  TEXT NOT NULL CHECK (origin IN ('slack', 'bus')),
	UNIQUE (channel, ts)
);

CREATE TABLE typing (
	actor   TEXT NOT NULL,
	channel TEXT NOT NULL,
	thread  BIGINT NOT NULL DEFAULT 0,
	until   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, channel, thread)
);

CREATE TABLE slack_cursor (
	id  INTEGER PRIMARY KEY CHECK (id = 1),
	seq BIGINT NOT NULL CHECK (seq >= 0)
);

CREATE TABLE sync_links (
	system  TEXT NOT NULL,
	key     TEXT NOT NULL,
	message BIGINT NOT NULL REFERENCES messages(id),
	origin  TEXT NOT NULL CHECK (origin IN ('remote', 'bus')),
	PRIMARY KEY (system, key),
	UNIQUE (system, message)
);
CREATE TABLE sync_cursors (
	system TEXT NOT NULL,
	name   TEXT NOT NULL,
	value  TEXT NOT NULL,
	PRIMARY KEY (system, name)
);

CREATE TABLE unfurls (
	url        TEXT PRIMARY KEY,
	card       TEXT NOT NULL,
	fetched_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE unfurl_hidden (
	message   BIGINT PRIMARY KEY REFERENCES messages(id),
	actor     TEXT NOT NULL,
	hidden_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE presence (
	actor TEXT PRIMARY KEY,
	until TIMESTAMPTZ NOT NULL
);

CREATE TABLE dispatch_floor (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	message BIGINT NOT NULL CHECK (message >= 0)
);

CREATE TABLE dispatch_jobs (
	id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	actor       TEXT NOT NULL,
	thread      BIGINT NOT NULL REFERENCES messages(id),
	message     BIGINT NOT NULL REFERENCES messages(id),
	state       TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'skipped')),
	tries       INTEGER NOT NULL DEFAULT 0,
	not_before  TIMESTAMPTZ NOT NULL,
	lease_until TIMESTAMPTZ,
	error       TEXT NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL,
	UNIQUE (actor, message)
);
CREATE INDEX dispatch_jobs_open ON dispatch_jobs(actor, thread, id) WHERE state IN ('queued', 'running');

CREATE TABLE dispatch_sessions (
	actor        TEXT NOT NULL,
	thread       BIGINT NOT NULL REFERENCES messages(id),
	harness      TEXT NOT NULL,
	session      TEXT NOT NULL,
	last_message BIGINT NOT NULL,
	state        TEXT NOT NULL DEFAULT '',
	updated_at   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, thread)
);
`,
}

const schemaVersionTable = `
CREATE TABLE IF NOT EXISTS schema_version (
	version    INTEGER PRIMARY KEY,
	applied_at TIMESTAMPTZ NOT NULL
)`

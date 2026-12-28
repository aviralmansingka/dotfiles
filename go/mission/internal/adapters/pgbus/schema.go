package pgbus

var migrations = []string{
	`
CREATE EXTENSION IF NOT EXISTS unaccent WITH SCHEMA public;
CREATE TEXT SEARCH CONFIGURATION mission_search (COPY = pg_catalog.simple);
ALTER TEXT SEARCH CONFIGURATION mission_search
	ALTER MAPPING FOR word, hword, hword_part WITH public.unaccent, pg_catalog.simple;

CREATE TABLE actors (
	id         TEXT COLLATE "C" PRIMARY KEY,
	name       TEXT COLLATE "C" NOT NULL DEFAULT '',
	first_seen TIMESTAMPTZ NOT NULL,
	last_seen  TIMESTAMPTZ NOT NULL
);

CREATE TABLE channels (
	path       TEXT COLLATE "C" PRIMARY KEY,
	private    BOOLEAN NOT NULL DEFAULT false,
	created_by TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE messages (
	id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	channel         TEXT COLLATE "C" NOT NULL REFERENCES channels(path),
	re              BIGINT REFERENCES messages(id),
	reply_to        BIGINT REFERENCES messages(id),
	author          TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	text            TEXT COLLATE "C" NOT NULL,
	idempotency_key TEXT COLLATE "C",
	payload_hash    BYTEA,
	created_at      TIMESTAMPTZ NOT NULL,
	revision        BIGINT NOT NULL DEFAULT 0,
	edited_at       TIMESTAMPTZ,
	deleted_at      TIMESTAMPTZ,
	search          TSVECTOR GENERATED ALWAYS AS (to_tsvector('mission_search', text)) STORED,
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
	key     TEXT COLLATE "C" NOT NULL,
	value   TEXT COLLATE "C" NOT NULL,
	PRIMARY KEY (message, key)
);
CREATE INDEX labels_key_value ON labels(key, value, message);

CREATE TABLE mentions (
	message BIGINT NOT NULL REFERENCES messages(id),
	actor   TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	PRIMARY KEY (message, actor)
);
CREATE INDEX mentions_actor ON mentions(actor, message);

CREATE TABLE inbox (
	actor   TEXT COLLATE "C" NOT NULL,
	message BIGINT NOT NULL REFERENCES messages(id),
	reason  TEXT COLLATE "C" NOT NULL CHECK (reason IN ('mention', 'thread', 'channel', 'decision', 'failure', 'checkpoint')),
	read_at TIMESTAMPTZ,
	snoozed_until TIMESTAMPTZ,
	done_at TIMESTAMPTZ,
	PRIMARY KEY (actor, message)
);
CREATE INDEX inbox_unread ON inbox(actor, message) WHERE read_at IS NULL;

CREATE TABLE follows (
	actor      TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	channel    TEXT COLLATE "C" REFERENCES channels(path),
	thread     BIGINT REFERENCES messages(id),
	created_at TIMESTAMPTZ NOT NULL,
	watched    BOOLEAN NOT NULL DEFAULT false,
	CHECK ((channel IS NULL) <> (thread IS NULL))
);
CREATE UNIQUE INDEX follows_channel ON follows(channel, actor) WHERE channel IS NOT NULL;
CREATE UNIQUE INDEX follows_thread  ON follows(thread, actor)  WHERE thread IS NOT NULL;
CREATE INDEX follows_actor ON follows(actor);

CREATE TABLE read_positions (
	actor        TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	channel      TEXT COLLATE "C" NOT NULL REFERENCES channels(path),
	last_read_id BIGINT NOT NULL CHECK (last_read_id >= 0),
	updated_at   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, channel)
);

CREATE TABLE heartbeats (
	run     TEXT COLLATE "C" PRIMARY KEY,
	beat_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE blobs (
	sha256 TEXT COLLATE "C" PRIMARY KEY CHECK (length(sha256) = 64),
	data   BYTEA
);

CREATE TABLE attachments (
	id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	message      BIGINT NOT NULL REFERENCES messages(id),
	position     INTEGER NOT NULL,
	name         TEXT COLLATE "C" NOT NULL,
	content_type TEXT COLLATE "C" NOT NULL,
	size         BIGINT NOT NULL CHECK (size >= 0),
	sha256       TEXT COLLATE "C" NOT NULL REFERENCES blobs(sha256),
	UNIQUE (message, position)
);
CREATE INDEX attachments_sha256 ON attachments(sha256);

CREATE TABLE changes (
	seq     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	message BIGINT REFERENCES messages(id),
	kind    TEXT COLLATE "C" NOT NULL CHECK (kind IN ('post', 'edit', 'delete', 'react', 'label', 'typing', 'attach')),
	actor   TEXT COLLATE "C",
	at      TIMESTAMPTZ NOT NULL
);

CREATE TABLE reactions (
	message    BIGINT NOT NULL REFERENCES messages(id),
	emoji      TEXT COLLATE "C" NOT NULL CHECK (emoji ~ '^[a-z0-9]'),
	actor      TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	created_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (message, emoji, actor)
);

CREATE TABLE schedules (
	id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	author      TEXT COLLATE "C" NOT NULL REFERENCES actors(id),
	channel     TEXT COLLATE "C" NOT NULL,
	re          BIGINT REFERENCES messages(id),
	text        TEXT COLLATE "C" NOT NULL,
	labels      TEXT COLLATE "C" NOT NULL DEFAULT '{}',
	next_at     TIMESTAMPTZ,
	every_s     BIGINT,
	until_at    TIMESTAMPTZ,
	times_left  INTEGER,
	n           INTEGER NOT NULL DEFAULT 0,
	canceled_at TIMESTAMPTZ,
	created_at  TIMESTAMPTZ NOT NULL,
	weekdays    BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX schedules_due ON schedules(next_at) WHERE next_at IS NOT NULL;

CREATE TABLE slack_links (
	message BIGINT PRIMARY KEY REFERENCES messages(id),
	channel TEXT COLLATE "C" NOT NULL,
	ts      TEXT COLLATE "C" NOT NULL,
	origin  TEXT COLLATE "C" NOT NULL CHECK (origin IN ('slack', 'bus')),
	UNIQUE (channel, ts)
);

CREATE TABLE typing (
	actor   TEXT COLLATE "C" NOT NULL,
	channel TEXT COLLATE "C" NOT NULL,
	thread  BIGINT NOT NULL DEFAULT 0,
	until   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, channel, thread)
);

CREATE TABLE slack_cursor (
	id  INTEGER PRIMARY KEY CHECK (id = 1),
	seq BIGINT NOT NULL CHECK (seq >= 0)
);

CREATE TABLE sync_links (
	system  TEXT COLLATE "C" NOT NULL,
	key     TEXT COLLATE "C" NOT NULL,
	message BIGINT NOT NULL REFERENCES messages(id),
	origin  TEXT COLLATE "C" NOT NULL CHECK (origin IN ('remote', 'bus')),
	PRIMARY KEY (system, key),
	UNIQUE (system, message)
);
CREATE TABLE sync_cursors (
	system TEXT COLLATE "C" NOT NULL,
	name   TEXT COLLATE "C" NOT NULL,
	value  TEXT COLLATE "C" NOT NULL,
	PRIMARY KEY (system, name)
);

CREATE TABLE unfurls (
	url        TEXT COLLATE "C" PRIMARY KEY,
	card       TEXT COLLATE "C" NOT NULL,
	fetched_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE unfurl_hidden (
	message   BIGINT PRIMARY KEY REFERENCES messages(id),
	actor     TEXT COLLATE "C" NOT NULL,
	hidden_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE presence (
	actor TEXT COLLATE "C" PRIMARY KEY,
	until TIMESTAMPTZ NOT NULL
);

CREATE TABLE dispatch_floor (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	message BIGINT NOT NULL CHECK (message >= 0)
);

CREATE TABLE dispatch_jobs (
	id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	actor       TEXT COLLATE "C" NOT NULL,
	thread      BIGINT NOT NULL REFERENCES messages(id),
	message     BIGINT NOT NULL REFERENCES messages(id),
	state       TEXT COLLATE "C" NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'skipped')),
	tries       INTEGER NOT NULL DEFAULT 0,
	not_before  TIMESTAMPTZ NOT NULL,
	lease_until TIMESTAMPTZ,
	error       TEXT COLLATE "C" NOT NULL DEFAULT '',
	created_at  TIMESTAMPTZ NOT NULL,
	UNIQUE (actor, message)
);
CREATE INDEX dispatch_jobs_open ON dispatch_jobs(actor, thread, id) WHERE state IN ('queued', 'running');

CREATE TABLE dispatch_sessions (
	actor        TEXT COLLATE "C" NOT NULL,
	thread       BIGINT NOT NULL REFERENCES messages(id),
	harness      TEXT COLLATE "C" NOT NULL,
	session      TEXT COLLATE "C" NOT NULL,
	last_message BIGINT NOT NULL,
	state        TEXT COLLATE "C" NOT NULL DEFAULT '',
	updated_at   TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (actor, thread)
);
`,
	`
ALTER TABLE dispatch_jobs DROP CONSTRAINT dispatch_jobs_thread_fkey;
ALTER TABLE dispatch_sessions DROP CONSTRAINT dispatch_sessions_thread_fkey;
`,
	`
ALTER TABLE dispatch_jobs RENAME COLUMN error TO note;
`,
	`
CREATE TABLE credentials (
	name       TEXT COLLATE "C" PRIMARY KEY,
	sealed     TEXT NOT NULL,
	version    BIGINT NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
`,
	`
CREATE TABLE missions (
	handle          TEXT COLLATE "C" PRIMARY KEY,
	mission_id      TEXT COLLATE "C" NOT NULL UNIQUE,
	repo            TEXT COLLATE "C" NOT NULL,
	spec            TEXT COLLATE "C" NOT NULL,
	body            TEXT COLLATE "C" NOT NULL,
	definition_hash TEXT COLLATE "C" NOT NULL,
	state           TEXT COLLATE "C" NOT NULL,
	status          TEXT COLLATE "C" NOT NULL,
	revision        INTEGER NOT NULL,
	ticket          TEXT COLLATE "C",
	updated_at      TIMESTAMPTZ NOT NULL
);
CREATE INDEX missions_repo ON missions(repo, handle);

CREATE TABLE mission_outbox (
	seq         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	handle      TEXT COLLATE "C" NOT NULL REFERENCES missions(handle),
	id          TEXT COLLATE "C" NOT NULL,
	event       TEXT COLLATE "C" NOT NULL,
	base_spec   TEXT COLLATE "C" NOT NULL DEFAULT '',
	tries       INTEGER NOT NULL DEFAULT 0,
	next_at     TIMESTAMPTZ NOT NULL,
	lease_until TIMESTAMPTZ,
	error       TEXT COLLATE "C" NOT NULL DEFAULT '',
	UNIQUE (handle, id)
);

CREATE TABLE mission_journal (
	id       BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	handle   TEXT COLLATE "C" NOT NULL REFERENCES missions(handle),
	revision INTEGER NOT NULL,
	base     INTEGER NOT NULL,
	writer   TEXT COLLATE "C" NOT NULL,
	result   TEXT COLLATE "C" NOT NULL,
	at       TIMESTAMPTZ NOT NULL
);
CREATE INDEX mission_journal_handle ON mission_journal(handle, id);

CREATE TABLE mission_repos (
	slug     TEXT COLLATE "C" PRIMARY KEY,
	id       TEXT COLLATE "C" NOT NULL,
	settings TEXT COLLATE "C" NOT NULL,
	remote   TEXT COLLATE "C" NOT NULL DEFAULT ''
);

CREATE TABLE mission_checkouts (
	repo    TEXT COLLATE "C" NOT NULL REFERENCES mission_repos(slug),
	machine TEXT COLLATE "C" NOT NULL,
	path    TEXT COLLATE "C" NOT NULL,
	PRIMARY KEY (repo, machine)
);
`,
	`
ALTER TABLE channels ADD COLUMN archived_at TIMESTAMPTZ;
ALTER TABLE channels ADD COLUMN archived_by TEXT COLLATE "C" NOT NULL DEFAULT '';

ALTER TABLE changes DROP CONSTRAINT changes_kind_check;
ALTER TABLE changes ADD CONSTRAINT changes_kind_check
	CHECK (kind IN ('post', 'edit', 'delete', 'react', 'label', 'typing', 'attach', 'archive'));

CREATE TABLE mission_projects (
	name  TEXT COLLATE "C" PRIMARY KEY,
	repo  TEXT COLLATE "C" NOT NULL REFERENCES mission_repos(slug),
	label TEXT COLLATE "C" NOT NULL DEFAULT ''
);
`,
	`
CREATE TABLE usage_turns (
	key     TEXT COLLATE "C" PRIMARY KEY,
	actor   TEXT COLLATE "C" NOT NULL,
	mission TEXT COLLATE "C" NOT NULL DEFAULT '',
	started TIMESTAMPTZ NOT NULL,
	ended   TIMESTAMPTZ NOT NULL,
	doc     TEXT NOT NULL
);
CREATE INDEX usage_turns_ended ON usage_turns(ended);
`,
	`
CREATE TABLE delegations (
	id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	sender     TEXT COLLATE "C" NOT NULL,
	recipient  TEXT COLLATE "C" NOT NULL,
	source     BIGINT NOT NULL REFERENCES messages(id),
	delivery   BIGINT NOT NULL DEFAULT 0,
	receipt    BIGINT NOT NULL DEFAULT 0,
	mission    TEXT COLLATE "C" NOT NULL DEFAULT '',
	channel    TEXT COLLATE "C" NOT NULL DEFAULT '',
	state      TEXT COLLATE "C" NOT NULL DEFAULT 'posted',
	created_at TIMESTAMPTZ NOT NULL,
	UNIQUE (source)
);
CREATE INDEX delegations_delivery ON delegations(delivery);
`,
	`
CREATE TABLE thread_holders (
	thread BIGINT PRIMARY KEY REFERENCES messages(id),
	actor  TEXT COLLATE "C" NOT NULL REFERENCES actors(id)
);
`,
	`
CREATE TABLE reports (
	id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	commander    TEXT COLLATE "C" NOT NULL,
	sender       TEXT COLLATE "C" NOT NULL,
	message      BIGINT NOT NULL UNIQUE REFERENCES messages(id),
	event        TEXT COLLATE "C" NOT NULL,
	project      TEXT COLLATE "C" NOT NULL,
	mission      TEXT COLLATE "C" NOT NULL,
	title        TEXT COLLATE "C" NOT NULL DEFAULT '',
	goal         TEXT COLLATE "C" NOT NULL DEFAULT '',
	pull_request TEXT COLLATE "C" NOT NULL DEFAULT '',
	detail       TEXT COLLATE "C" NOT NULL DEFAULT '',
	state        TEXT COLLATE "C" NOT NULL DEFAULT 'waiting',
	batch        BIGINT NOT NULL DEFAULT 0,
	posted       BIGINT NOT NULL DEFAULT 0,
	created_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX reports_batch ON reports(batch);

ALTER TABLE dispatch_jobs ADD COLUMN report BIGINT NOT NULL DEFAULT 0;
ALTER TABLE dispatch_floor ADD COLUMN reports BIGINT NOT NULL DEFAULT 0;
UPDATE dispatch_floor SET reports = (SELECT COALESCE(MAX(id), 0) FROM messages);
`,
	`
ALTER TABLE delegations DROP CONSTRAINT delegations_source_key;
ALTER TABLE delegations ADD UNIQUE (source, recipient, channel);
`,
	`
CREATE TABLE memory_notes (
	id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	owner        TEXT COLLATE "C" NOT NULL,
	project      TEXT COLLATE "C" NOT NULL DEFAULT '',
	kind         TEXT COLLATE "C" NOT NULL CHECK (kind IN ('rule', 'decision')),
	text         TEXT COLLATE "C" NOT NULL,
	source       BIGINT NOT NULL DEFAULT 0,
	author       TEXT COLLATE "C" NOT NULL,
	replaces     BIGINT NOT NULL DEFAULT 0,
	created_at   TIMESTAMPTZ NOT NULL,
	ended_at     TIMESTAMPTZ,
	ended_by     TEXT COLLATE "C" NOT NULL DEFAULT '',
	ended_source BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX memory_notes_owner ON memory_notes(owner, id);
`,
}

const schemaVersionTable = `
CREATE TABLE IF NOT EXISTS schema_version (
	version    INTEGER PRIMARY KEY,
	applied_at TIMESTAMPTZ NOT NULL
)`

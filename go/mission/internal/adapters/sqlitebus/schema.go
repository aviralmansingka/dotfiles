package sqlitebus

var migrations = []string{
	`
CREATE TABLE actors (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL DEFAULT '',
	first_seen TEXT NOT NULL,
	last_seen  TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE channels (
	path       TEXT PRIMARY KEY,
	private    INTEGER NOT NULL DEFAULT 0 CHECK (private IN (0, 1)),
	created_by TEXT NOT NULL REFERENCES actors(id),
	created_at TEXT NOT NULL
) WITHOUT ROWID;

-- id is an increasing read cursor. AUTOINCREMENT prevents reuse, not gaps.
CREATE TABLE messages (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	channel         TEXT NOT NULL REFERENCES channels(path),
	re              INTEGER REFERENCES messages(id),
	reply_to        INTEGER REFERENCES messages(id),
	author          TEXT NOT NULL REFERENCES actors(id),
	text            TEXT NOT NULL,
	idempotency_key TEXT,
	payload_hash    BLOB,
	created_at      TEXT NOT NULL,
	CHECK (re IS NULL OR re < id),
	CHECK (reply_to IS NULL OR reply_to < id),
	CHECK ((idempotency_key IS NULL) = (payload_hash IS NULL))
);
CREATE UNIQUE INDEX messages_idempotency ON messages(author, idempotency_key)
	WHERE idempotency_key IS NOT NULL;
CREATE INDEX messages_channel ON messages(channel, id);
CREATE INDEX messages_thread  ON messages(re, id) WHERE re IS NOT NULL;
CREATE INDEX messages_author  ON messages(author, id);

-- One value per key per message.
CREATE TABLE labels (
	message INTEGER NOT NULL REFERENCES messages(id),
	key     TEXT NOT NULL,
	value   TEXT NOT NULL,
	PRIMARY KEY (message, key)
) WITHOUT ROWID;
CREATE INDEX labels_key_value ON labels(key, value, message);

CREATE TABLE mentions (
	message INTEGER NOT NULL REFERENCES messages(id),
	actor   TEXT NOT NULL REFERENCES actors(id),
	PRIMARY KEY (message, actor)
) WITHOUT ROWID;
CREATE INDEX mentions_actor ON mentions(actor, message);

-- One entry per (actor, message), holding the strongest reason.
CREATE TABLE inbox (
	actor   TEXT NOT NULL,
	message INTEGER NOT NULL REFERENCES messages(id),
	reason  TEXT NOT NULL CHECK (reason IN ('mention', 'thread', 'channel')),
	read_at TEXT,
	PRIMARY KEY (actor, message)
) WITHOUT ROWID;
CREATE INDEX inbox_unread ON inbox(actor, message) WHERE read_at IS NULL;

-- A follow names exactly one of a channel or a thread root.
CREATE TABLE follows (
	actor      TEXT NOT NULL REFERENCES actors(id),
	channel    TEXT REFERENCES channels(path),
	thread     INTEGER REFERENCES messages(id),
	created_at TEXT NOT NULL,
	CHECK ((channel IS NULL) <> (thread IS NULL))
);
CREATE UNIQUE INDEX follows_channel ON follows(channel, actor) WHERE channel IS NOT NULL;
CREATE UNIQUE INDEX follows_thread  ON follows(thread, actor)  WHERE thread IS NOT NULL;
CREATE INDEX follows_actor ON follows(actor);

-- A channel cursor is separate from individual inbox read marks.
CREATE TABLE read_positions (
	actor        TEXT NOT NULL REFERENCES actors(id),
	channel      TEXT NOT NULL REFERENCES channels(path),
	last_read_id INTEGER NOT NULL CHECK (last_read_id >= 0),
	updated_at   TEXT NOT NULL,
	PRIMARY KEY (actor, channel)
) WITHOUT ROWID;
`,
	`
CREATE TABLE heartbeats (
	run     TEXT PRIMARY KEY,
	beat_at TEXT NOT NULL
) WITHOUT ROWID;
`,
	`
CREATE TABLE inbox_new (
	actor TEXT NOT NULL,
	message INTEGER NOT NULL REFERENCES messages(id),
	reason TEXT NOT NULL CHECK (reason IN ('mention', 'thread', 'channel', 'decision', 'failure', 'checkpoint')),
	read_at TEXT,
	PRIMARY KEY (actor, message)
) WITHOUT ROWID;
INSERT INTO inbox_new SELECT actor, message, reason, read_at FROM inbox;
DROP TABLE inbox;
ALTER TABLE inbox_new RENAME TO inbox;
CREATE INDEX inbox_unread ON inbox(actor, message) WHERE read_at IS NULL;
INSERT INTO follows(actor, thread, created_at)
SELECT mentions.actor, COALESCE(messages.re, messages.id), MIN(messages.created_at)
FROM mentions JOIN messages ON messages.id = mentions.message
GROUP BY mentions.actor, COALESCE(messages.re, messages.id)
ON CONFLICT DO NOTHING;
`,
	`
-- Attachment bytes live outside the database, at <bus>.files/<sha256>.
CREATE TABLE attachments (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	message      INTEGER NOT NULL REFERENCES messages(id),
	position     INTEGER NOT NULL,
	name         TEXT NOT NULL,
	content_type TEXT NOT NULL,
	size         INTEGER NOT NULL CHECK (size >= 0),
	sha256       TEXT NOT NULL CHECK (length(sha256) = 64),
	UNIQUE (message, position)
);
CREATE INDEX attachments_sha256 ON attachments(sha256);
`,
	`
CREATE TABLE changes (
	seq     INTEGER PRIMARY KEY AUTOINCREMENT,
	message INTEGER REFERENCES messages(id),
	kind    TEXT NOT NULL CHECK (kind IN ('post', 'edit', 'delete', 'react', 'label', 'typing', 'attach')),
	at      TEXT NOT NULL
);
INSERT INTO changes(message, kind, at) SELECT id, 'post', created_at FROM messages ORDER BY id;
`,
	`
ALTER TABLE messages ADD COLUMN revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE messages ADD COLUMN edited_at TEXT;
ALTER TABLE messages ADD COLUMN deleted_at TEXT;
`,
	`
CREATE TABLE reactions (
	message    INTEGER NOT NULL REFERENCES messages(id),
	emoji      TEXT NOT NULL CHECK (emoji GLOB '[a-z0-9]*'),
	actor      TEXT NOT NULL REFERENCES actors(id),
	created_at TEXT NOT NULL,
	PRIMARY KEY (message, emoji, actor)
) WITHOUT ROWID;
`,
	`
CREATE TABLE schedules (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	author      TEXT NOT NULL REFERENCES actors(id),
	channel     TEXT NOT NULL,
	re          INTEGER REFERENCES messages(id),
	text        TEXT NOT NULL,
	labels      TEXT NOT NULL DEFAULT '{}',
	next_at     TEXT,
	every_s     INTEGER,
	until_at    TEXT,
	times_left  INTEGER,
	n           INTEGER NOT NULL DEFAULT 0,
	canceled_at TEXT,
	created_at  TEXT NOT NULL
);
CREATE INDEX schedules_due ON schedules(next_at) WHERE next_at IS NOT NULL;
`,
	`
CREATE TABLE slack_links (
	message INTEGER PRIMARY KEY REFERENCES messages(id),
	channel TEXT NOT NULL,
	ts      TEXT NOT NULL,
	origin  TEXT NOT NULL CHECK (origin IN ('slack', 'bus')),
	UNIQUE (channel, ts)
);
`,
	`
CREATE TABLE typing (
	actor   TEXT NOT NULL,
	channel TEXT NOT NULL,
	thread  INTEGER NOT NULL DEFAULT 0,
	until   TEXT NOT NULL,
	PRIMARY KEY (actor, channel, thread)
) WITHOUT ROWID;
`,
	`
ALTER TABLE changes ADD COLUMN actor TEXT;
`,
	`
CREATE TABLE slack_cursor (
	id  INTEGER PRIMARY KEY CHECK (id = 1),
	seq INTEGER NOT NULL CHECK (seq >= 0)
);
`,
	`
CREATE TABLE sync_links (
	system  TEXT NOT NULL,
	key     TEXT NOT NULL,
	message INTEGER NOT NULL REFERENCES messages(id),
	origin  TEXT NOT NULL CHECK (origin IN ('remote', 'bus')),
	PRIMARY KEY (system, key),
	UNIQUE (system, message)
);
CREATE TABLE sync_cursors (
	system TEXT NOT NULL,
	name   TEXT NOT NULL,
	value  TEXT NOT NULL,
	PRIMARY KEY (system, name)
) WITHOUT ROWID;
`,
	`
CREATE TABLE unfurls (
	url        TEXT PRIMARY KEY,
	card       TEXT NOT NULL,
	fetched_at TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE unfurl_hidden (
	message   INTEGER PRIMARY KEY REFERENCES messages(id),
	actor     TEXT NOT NULL,
	hidden_at TEXT NOT NULL
);
`,
	`
CREATE TABLE presence (
	actor TEXT PRIMARY KEY,
	until TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE dispatch_floor (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	message INTEGER NOT NULL CHECK (message >= 0)
);

CREATE TABLE dispatch_jobs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	actor       TEXT NOT NULL,
	thread      INTEGER NOT NULL REFERENCES messages(id),
	message     INTEGER NOT NULL REFERENCES messages(id),
	state       TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'skipped')),
	tries       INTEGER NOT NULL DEFAULT 0,
	not_before  TEXT NOT NULL,
	lease_until TEXT,
	error       TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	UNIQUE (actor, message)
);
CREATE INDEX dispatch_jobs_open ON dispatch_jobs(actor, thread, id) WHERE state IN ('queued', 'running');

CREATE TABLE dispatch_sessions (
	actor        TEXT NOT NULL,
	thread       INTEGER NOT NULL REFERENCES messages(id),
	harness      TEXT NOT NULL,
	session      TEXT NOT NULL,
	last_message INTEGER NOT NULL,
	updated_at   TEXT NOT NULL,
	PRIMARY KEY (actor, thread)
) WITHOUT ROWID;
`,
	`
ALTER TABLE inbox ADD COLUMN snoozed_until TEXT;
ALTER TABLE inbox ADD COLUMN done_at TEXT;
`,
	`
ALTER TABLE schedules ADD COLUMN weekdays INTEGER NOT NULL DEFAULT 0 CHECK (weekdays IN (0, 1));
`,
	`
ALTER TABLE follows ADD COLUMN watched INTEGER NOT NULL DEFAULT 0 CHECK (watched IN (0, 1));
UPDATE follows SET watched = 1 WHERE channel IS NOT NULL;
`,
	`
CREATE VIRTUAL TABLE messages_fts USING fts5(text, content='messages', content_rowid='id', tokenize='unicode61 remove_diacritics 2');
INSERT INTO messages_fts(messages_fts) VALUES ('rebuild');
CREATE TRIGGER messages_fts_insert AFTER INSERT ON messages BEGIN
	INSERT INTO messages_fts(rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER messages_fts_update AFTER UPDATE OF text ON messages BEGIN
	INSERT INTO messages_fts(messages_fts, rowid, text) VALUES ('delete', old.id, old.text);
	INSERT INTO messages_fts(rowid, text) VALUES (new.id, new.text);
END;
`,
	`
ALTER TABLE dispatch_sessions ADD COLUMN state TEXT NOT NULL DEFAULT '';
`,
	`
CREATE TABLE dispatch_jobs_new (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	actor       TEXT NOT NULL,
	thread      INTEGER NOT NULL,
	message     INTEGER NOT NULL REFERENCES messages(id),
	state       TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'done', 'failed', 'skipped')),
	tries       INTEGER NOT NULL DEFAULT 0,
	not_before  TEXT NOT NULL,
	lease_until TEXT,
	error       TEXT NOT NULL DEFAULT '',
	created_at  TEXT NOT NULL,
	UNIQUE (actor, message)
);
INSERT INTO dispatch_jobs_new SELECT id, actor, thread, message, state, tries, not_before, lease_until, error, created_at FROM dispatch_jobs;
DROP TABLE dispatch_jobs;
ALTER TABLE dispatch_jobs_new RENAME TO dispatch_jobs;
CREATE INDEX dispatch_jobs_open ON dispatch_jobs(actor, thread, id) WHERE state IN ('queued', 'running');

CREATE TABLE dispatch_sessions_new (
	actor        TEXT NOT NULL,
	thread       INTEGER NOT NULL,
	harness      TEXT NOT NULL,
	session      TEXT NOT NULL,
	last_message INTEGER NOT NULL,
	updated_at   TEXT NOT NULL,
	state        TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (actor, thread)
) WITHOUT ROWID;
INSERT INTO dispatch_sessions_new SELECT actor, thread, harness, session, last_message, updated_at, state FROM dispatch_sessions;
DROP TABLE dispatch_sessions;
ALTER TABLE dispatch_sessions_new RENAME TO dispatch_sessions;
`,
	`
ALTER TABLE dispatch_jobs RENAME COLUMN error TO note;
`,
	`
CREATE TABLE credentials (
	name       TEXT PRIMARY KEY,
	sealed     TEXT NOT NULL,
	version    BIGINT NOT NULL,
	updated_at TEXT NOT NULL
);
`,
	`
CREATE TABLE missions (
	handle          TEXT PRIMARY KEY,
	mission_id      TEXT NOT NULL UNIQUE,
	repo            TEXT NOT NULL,
	spec            TEXT NOT NULL,
	body            TEXT NOT NULL,
	definition_hash TEXT NOT NULL,
	state           TEXT NOT NULL,
	status          TEXT NOT NULL,
	revision        INTEGER NOT NULL,
	ticket          TEXT,
	updated_at      TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX missions_repo ON missions(repo, handle);

CREATE TABLE mission_outbox (
	seq         INTEGER PRIMARY KEY AUTOINCREMENT,
	handle      TEXT NOT NULL REFERENCES missions(handle),
	id          TEXT NOT NULL,
	event       TEXT NOT NULL,
	base_spec   TEXT NOT NULL DEFAULT '',
	tries       INTEGER NOT NULL DEFAULT 0,
	next_at     TEXT NOT NULL,
	lease_until TEXT,
	error       TEXT NOT NULL DEFAULT '',
	UNIQUE (handle, id)
);

CREATE TABLE mission_journal (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	handle   TEXT NOT NULL REFERENCES missions(handle),
	revision INTEGER NOT NULL,
	base     INTEGER NOT NULL,
	writer   TEXT NOT NULL,
	result   TEXT NOT NULL,
	at       TEXT NOT NULL
);
CREATE INDEX mission_journal_handle ON mission_journal(handle, id);

CREATE TABLE mission_repos (
	slug     TEXT PRIMARY KEY,
	id       TEXT NOT NULL,
	settings TEXT NOT NULL,
	remote   TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE TABLE mission_checkouts (
	repo    TEXT NOT NULL REFERENCES mission_repos(slug),
	machine TEXT NOT NULL,
	path    TEXT NOT NULL,
	PRIMARY KEY (repo, machine)
) WITHOUT ROWID;
`,
	`
ALTER TABLE channels ADD COLUMN archived_at TEXT;
ALTER TABLE channels ADD COLUMN archived_by TEXT NOT NULL DEFAULT '';

CREATE TABLE changes_next (
	seq     INTEGER PRIMARY KEY AUTOINCREMENT,
	message INTEGER REFERENCES messages(id),
	kind    TEXT NOT NULL CHECK (kind IN ('post', 'edit', 'delete', 'react', 'label', 'typing', 'attach', 'archive')),
	at      TEXT NOT NULL,
	actor   TEXT
);
INSERT INTO changes_next(seq, message, kind, at, actor) SELECT seq, message, kind, at, actor FROM changes;
DROP TABLE changes;
ALTER TABLE changes_next RENAME TO changes;

CREATE TABLE mission_projects (
	name  TEXT PRIMARY KEY,
	repo  TEXT NOT NULL REFERENCES mission_repos(slug),
	label TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
`,
	`
CREATE TABLE usage_turns (
	key     TEXT PRIMARY KEY,
	actor   TEXT NOT NULL,
	mission TEXT NOT NULL DEFAULT '',
	started TEXT NOT NULL,
	ended   TEXT NOT NULL,
	doc     TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX usage_turns_ended ON usage_turns(ended);
`,
	`
CREATE TABLE delegations (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	sender     TEXT NOT NULL,
	recipient  TEXT NOT NULL,
	source     INTEGER NOT NULL REFERENCES messages(id),
	delivery   INTEGER NOT NULL DEFAULT 0,
	receipt    INTEGER NOT NULL DEFAULT 0,
	mission    TEXT NOT NULL DEFAULT '',
	channel    TEXT NOT NULL DEFAULT '',
	state      TEXT NOT NULL DEFAULT 'posted',
	created_at TEXT NOT NULL,
	UNIQUE (source)
);
CREATE INDEX delegations_delivery ON delegations(delivery);
`,
	`
CREATE TABLE thread_holders (
	thread INTEGER PRIMARY KEY REFERENCES messages(id),
	actor  TEXT NOT NULL REFERENCES actors(id)
);
`,
	`
CREATE TABLE reports (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	commander    TEXT NOT NULL,
	sender       TEXT NOT NULL,
	message      INTEGER NOT NULL UNIQUE REFERENCES messages(id),
	event        TEXT NOT NULL,
	project      TEXT NOT NULL,
	mission      TEXT NOT NULL,
	title        TEXT NOT NULL DEFAULT '',
	goal         TEXT NOT NULL DEFAULT '',
	pull_request TEXT NOT NULL DEFAULT '',
	detail       TEXT NOT NULL DEFAULT '',
	state        TEXT NOT NULL DEFAULT 'waiting',
	batch        INTEGER NOT NULL DEFAULT 0,
	posted       INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL
);
CREATE INDEX reports_batch ON reports(batch);

ALTER TABLE dispatch_jobs ADD COLUMN report INTEGER NOT NULL DEFAULT 0;
ALTER TABLE dispatch_floor ADD COLUMN reports INTEGER NOT NULL DEFAULT 0;
UPDATE dispatch_floor SET reports = (SELECT COALESCE(MAX(id), 0) FROM messages);
`,
	`
CREATE TABLE delegations_to_many (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	sender     TEXT NOT NULL,
	recipient  TEXT NOT NULL,
	source     INTEGER NOT NULL REFERENCES messages(id),
	delivery   INTEGER NOT NULL DEFAULT 0,
	receipt    INTEGER NOT NULL DEFAULT 0,
	mission    TEXT NOT NULL DEFAULT '',
	channel    TEXT NOT NULL DEFAULT '',
	state      TEXT NOT NULL DEFAULT 'posted',
	created_at TEXT NOT NULL,
	UNIQUE (source, recipient, channel)
);
INSERT INTO delegations_to_many SELECT id, sender, recipient, source, delivery, receipt, mission, channel, state, created_at FROM delegations;
DROP TABLE delegations;
ALTER TABLE delegations_to_many RENAME TO delegations;
CREATE INDEX delegations_delivery ON delegations(delivery);
`,
	`
CREATE TABLE memory_notes (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	owner        TEXT NOT NULL,
	project      TEXT NOT NULL DEFAULT '',
	kind         TEXT NOT NULL CHECK (kind IN ('rule', 'decision')),
	text         TEXT NOT NULL,
	source       INTEGER NOT NULL DEFAULT 0,
	author       TEXT NOT NULL,
	replaces     INTEGER NOT NULL DEFAULT 0,
	created_at   TEXT NOT NULL,
	ended_at     TEXT,
	ended_by     TEXT NOT NULL DEFAULT '',
	ended_source INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX memory_notes_owner ON memory_notes(owner, id);
`,
}

const schemaVersionTable = `
CREATE TABLE IF NOT EXISTS schema_version (
	version    INTEGER PRIMARY KEY,
	applied_at TEXT NOT NULL
)`

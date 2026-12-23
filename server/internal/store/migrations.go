package store

// Times are Unix milliseconds. Never edit a released migration; add one.
var migrations = []string{`
CREATE TABLE owner (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	username TEXT NOT NULL,
	password TEXT NOT NULL,
	-- goes up with every change, so work checked against an old password is dropped
	version INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE sessions (
	hash BLOB PRIMARY KEY,
	created INTEGER NOT NULL,
	seen INTEGER NOT NULL,
	reauth INTEGER NOT NULL
);
CREATE TABLE devices (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL CHECK (kind IN ('phone', 'kobo')),
	name TEXT NOT NULL,
	client_version TEXT NOT NULL,
	token_hash BLOB NOT NULL UNIQUE,
	created INTEGER NOT NULL,
	seen INTEGER NOT NULL,
	removed INTEGER
);
CREATE TABLE device_codes (
	hash BLOB PRIMARY KEY,
	expires INTEGER NOT NULL
);
CREATE TABLE settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE audit (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at INTEGER NOT NULL,
	event TEXT NOT NULL,
	address TEXT NOT NULL,
	device_name TEXT NOT NULL
);
`, `
CREATE TABLE books (
	id TEXT PRIMARY KEY,
	state TEXT NOT NULL,
	title TEXT NOT NULL,
	authors TEXT NOT NULL,
	sort_title TEXT NOT NULL,
	year INTEGER,
	language TEXT,
	description TEXT,
	isbn TEXT,
	added INTEGER NOT NULL,
	cover_version INTEGER NOT NULL DEFAULT 0,
	edited INTEGER NOT NULL DEFAULT 0,
	sha256 TEXT NOT NULL UNIQUE,
	size INTEGER NOT NULL,
	format TEXT NOT NULL,
	path TEXT NOT NULL,
	mtime INTEGER NOT NULL,
	deleted INTEGER
);
CREATE INDEX books_added ON books (added DESC, id DESC) WHERE deleted IS NULL;
CREATE TABLE rejected (
	path TEXT PRIMARY KEY,
	size INTEGER NOT NULL,
	mtime INTEGER NOT NULL,
	code TEXT NOT NULL
);
CREATE TABLE changes (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL,
	id TEXT NOT NULL,
	UNIQUE (kind, id)
);
`, `
-- A cover the owner chose is never replaced.
ALTER TABLE books ADD COLUMN cover_own INTEGER NOT NULL DEFAULT 0;
-- How often details were started, so a book that crashed us isn't retried.
ALTER TABLE books ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
`, `
CREATE TABLE reading (
	book_id TEXT PRIMARY KEY,
	-- The last status the reader chose, and the last page turn. The status
	-- shown is worked out from both, so the order they arrive in doesn't matter.
	chosen TEXT,
	chosen_at INTEGER NOT NULL DEFAULT 0,
	chosen_op TEXT NOT NULL DEFAULT '',
	read_at INTEGER NOT NULL DEFAULT 0,
	read_op TEXT NOT NULL DEFAULT '',
	device_id TEXT,
	total REAL,
	locator TEXT
);
CREATE TABLE highlights (
	id TEXT PRIMARY KEY,
	book_id TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	op TEXT NOT NULL,
	-- when it was deleted, by the server's clock; the body is kept a while
	deleted INTEGER,
	body TEXT NOT NULL
);
CREATE INDEX highlights_book ON highlights (book_id);
CREATE TABLE history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	book_id TEXT NOT NULL,
	device_id TEXT NOT NULL,
	at INTEGER NOT NULL,
	status TEXT NOT NULL,
	total REAL
);
CREATE INDEX history_book ON history (book_id, device_id, at);
CREATE TABLE ops (
	id TEXT PRIMARY KEY,
	hash BLOB NOT NULL,
	outcome TEXT NOT NULL,
	reason TEXT NOT NULL,
	at INTEGER NOT NULL
);
`}

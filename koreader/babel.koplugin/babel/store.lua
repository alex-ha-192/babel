-- The catalogue, what is waiting to be sent, and what Babel knows about each
-- book. Only the main process opens it. Every value goes in through a bound
-- parameter.
local SQ3 = require("lua-ljsqlite3/init")
local json = require("babel/json")

local store = {}
local Store = {}
Store.__index = Store

local SCHEMA = [[
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE IF NOT EXISTS books (
    id TEXT PRIMARY KEY, title TEXT, authors TEXT, search TEXT, year INTEGER, language TEXT,
    description TEXT, added_at TEXT, cover_version INTEGER, sha256 TEXT, size INTEGER,
    local_name TEXT, local_sha256 TEXT, deleted INTEGER NOT NULL DEFAULT 0, failed_sha256 TEXT);
CREATE INDEX IF NOT EXISTS books_order ON books (deleted, added_at DESC, id);
CREATE INDEX IF NOT EXISTS books_local ON books (local_name);
CREATE TABLE IF NOT EXISTS reading (
    book_id TEXT PRIMARY KEY, data TEXT, seen_read_at TEXT, marker TEXT, finished INTEGER);
CREATE TABLE IF NOT EXISTS queue (
    seq INTEGER PRIMARY KEY AUTOINCREMENT, op_id TEXT UNIQUE, slot TEXT, book_id TEXT, type TEXT, op TEXT);
CREATE TABLE IF NOT EXISTS remote (
    id TEXT PRIMARY KEY, book_id TEXT, data TEXT, dirty INTEGER NOT NULL DEFAULT 1);
CREATE INDEX IF NOT EXISTS remote_book ON remote (book_id);
CREATE TABLE IF NOT EXISTS marks (
    id TEXT PRIMARY KEY, book_id TEXT, datetime TEXT, pos0 TEXT, data TEXT);
CREATE INDEX IF NOT EXISTS marks_book ON marks (book_id)
]]

local function lower(text)
    local ok, result = pcall(function() return require("ffi/utf8proc").lowercase(text) end)
    return ok and result or text:lower()
end

function store.open(path)
    local conn = SQ3.open(path)
    conn:exec(SCHEMA)
    return setmetatable({ conn = conn, statements = {} }, Store)
end

function Store:close()
    self.conn:close()
    self.statements = {}
end

local function prepared(self, sql, ...)
    local stmt = self.statements[sql]
    if not stmt then
        stmt = self.conn:prepare(sql)
        self.statements[sql] = stmt
    end
    stmt:reset():clearbind()
    if select("#", ...) > 0 then stmt:bind(...) end
    return stmt
end

local function plain(v)
    if type(v) == "cdata" then return tonumber(v) end
    return v
end

function Store:run(sql, ...)
    local stmt = prepared(self, sql, ...)
    stmt:step()
    stmt:reset()
end

-- Rows as tables keyed by the given column names.
function Store:rows(sql, columns, ...)
    local stmt, out = prepared(self, sql, ...), {}
    while true do
        local row = stmt:step()
        if not row then break end
        local record = {}
        for i, column in ipairs(columns) do record[column] = plain(row[i]) end
        out[#out + 1] = record
    end
    stmt:reset()
    return out
end

function Store:value(sql, ...)
    local row = self:rows(sql, { "v" }, ...)[1]
    return row and row.v
end

function Store:begin()
    if not self.in_transaction then self.conn:exec("BEGIN"); self.in_transaction = true end
end

function Store:commit()
    if self.in_transaction then self.conn:exec("COMMIT"); self.in_transaction = false end
end

function Store:rollback()
    if self.in_transaction then self.conn:exec("ROLLBACK"); self.in_transaction = false end
end

-- Runs fn as one write. Writes on a Kobo are slow to make durable one by one.
function Store:transaction(fn)
    if self.in_transaction then return fn() end
    self:begin()
    local ok, err = pcall(fn)
    if not ok then
        self:rollback()
        error(err, 0)
    end
    self:commit()
end

function Store:get(key)
    return self:value("SELECT value FROM kv WHERE key = ?", key)
end

function Store:set(key, value)
    if value == nil then self:run("DELETE FROM kv WHERE key = ?", key)
    else self:run("INSERT OR REPLACE INTO kv (key, value) VALUES (?, ?)", key, tostring(value)) end
end

local BOOK = { "id", "title", "authors", "year", "language", "description", "added_at", "cover_version",
               "sha256", "size", "local_name", "local_sha256", "deleted" }
local SELECT_BOOK = "SELECT " .. table.concat(BOOK, ", ") .. " FROM books "

function Store:put_book(b)
    if b.deleted then
        self:run("UPDATE books SET deleted = 1 WHERE id = ?", b.id)
        return
    end
    self:run([[INSERT INTO books (id, title, authors, search, year, language, description, added_at,
        cover_version, sha256, size, deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
        ON CONFLICT(id) DO UPDATE SET title = excluded.title, authors = excluded.authors,
        search = excluded.search, year = excluded.year, language = excluded.language,
        description = excluded.description, added_at = excluded.added_at,
        cover_version = excluded.cover_version, sha256 = excluded.sha256, size = excluded.size, deleted = 0]],
        b.id, b.title, b.authors, lower(b.title .. "\n" .. b.authors), b.year, b.language, b.description,
        b.added_at, b.cover_version, b.sha256, b.size)
end

function Store:book(id)
    return self:rows(SELECT_BOOK .. "WHERE id = ?", BOOK, id)[1]
end

function Store:book_by_name(name)
    return self:rows(SELECT_BOOK .. "WHERE local_name = ?", BOOK, name)[1]
end

local function filter(search, only_local)
    local where, pattern = "WHERE deleted = 0", nil
    if only_local then where = where .. " AND local_name IS NOT NULL" end
    if search and search ~= "" then
        where = where .. " AND search LIKE ? ESCAPE '\\'"
        pattern = "%" .. lower(search):gsub("[\\%%_]", "\\%0") .. "%"
    end
    return where, pattern
end

function Store:count_books(search, only_local)
    local where, pattern = filter(search, only_local)
    local sql = "SELECT COUNT(*) FROM books " .. where
    if pattern then return self:value(sql, pattern) end
    return self:value(sql)
end

-- One screen of the library: books with their reading state.
function Store:page(offset, limit, search, only_local)
    local where, pattern = filter(search, only_local)
    -- What is being read comes first, the latest on top; then the newest books.
    local sql = SELECT_BOOK .. "LEFT JOIN reading ON reading.book_id = books.id " .. where
        .. [[ ORDER BY CASE WHEN json_extract(reading.data, '$.status') = 'reading'
            THEN json_extract(reading.data, '$.read_at') END DESC, added_at DESC, id LIMIT ? OFFSET ?]]
    if pattern then return self:rows(sql, BOOK, pattern, limit, offset) end
    return self:rows(sql, BOOK, limit, offset)
end

function Store:set_local(id, name, sha256)
    self:run("UPDATE books SET local_name = ?, local_sha256 = ?, failed_sha256 = NULL WHERE id = ?", name, sha256, id)
end

function Store:set_failed(id)
    self:run("UPDATE books SET failed_sha256 = sha256 WHERE id = ?", id)
end

local WANTED = [[ FROM books WHERE deleted = 0 AND (local_sha256 IS NULL OR local_sha256 != sha256)
    AND (failed_sha256 IS NULL OR failed_sha256 != sha256)]]

-- Books already here whose file has since changed on the server.
function Store:stale()
    return self:rows("SELECT " .. table.concat(BOOK, ", ") .. WANTED
        .. " AND local_name IS NOT NULL ORDER BY added_at DESC, id LIMIT 1", BOOK)[1]
end

-- Sync all: newest first.
function Store:wanted(limit)
    return self:rows("SELECT " .. table.concat(BOOK, ", ") .. WANTED .. " ORDER BY added_at DESC, id LIMIT ?",
        BOOK, limit)
end

function Store:wanted_count()
    return self:value("SELECT COUNT(*)" .. WANTED)
end

function Store:forget_failures()
    self:run("UPDATE books SET failed_sha256 = NULL")
end

-- Reading state -----------------------------------------------------------

function Store:reading(book_id)
    local row = self:rows("SELECT data, seen_read_at, marker, finished FROM reading WHERE book_id = ?",
        { "data", "seen_read_at", "marker", "finished" }, book_id)[1] or {}
    row.state = row.data and json.decode(row.data)
    return row
end

local function ensure_reading(self, book_id)
    self:run("INSERT OR IGNORE INTO reading (book_id) VALUES (?)", book_id)
end

function Store:put_reading(r)
    ensure_reading(self, r.book_id)
    self:run("UPDATE reading SET data = ?, finished = ? WHERE book_id = ?",
        json.encode(r), r.status == "finished" and 1 or 0, r.book_id)
end

function Store:set_seen(book_id, read_at)
    ensure_reading(self, book_id)
    self:run("UPDATE reading SET seen_read_at = ? WHERE book_id = ?", read_at, book_id)
end

function Store:set_marker(book_id, marker)
    ensure_reading(self, book_id)
    self:run("UPDATE reading SET marker = ? WHERE book_id = ?", marker, book_id)
end

-- Changes waiting to be sent ----------------------------------------------

-- A newer change to the same thing (same slot) replaces the one still waiting.
function Store:queue(slot, op)
    self:run("DELETE FROM queue WHERE slot = ?", slot)
    self:run("INSERT INTO queue (op_id, slot, book_id, type, op) VALUES (?, ?, ?, ?, ?)",
        op.op_id, slot, op.book_id, op.type, json.encode(op))
end

function Store:queued(limit)
    return self:rows("SELECT op_id, op FROM queue ORDER BY seq LIMIT ?", { "op_id", "op" }, limit)
end

function Store:queue_count()
    return self:value("SELECT COUNT(*) FROM queue")
end

function Store:has_queued(slot)
    return self:value("SELECT 1 FROM queue WHERE slot = ?", slot) ~= nil
end

function Store:unqueue(op_id)
    self:run("DELETE FROM queue WHERE op_id = ?", op_id)
end

-- Give a waiting change a new id, so that the server will judge it again.
function Store:renumber(op_id, new_id)
    local row = self:rows("SELECT op FROM queue WHERE op_id = ?", { "op" }, op_id)[1]
    if not row then return end
    local op = json.decode(row.op, 1024 * 1024)
    if not op then return self:unqueue(op_id) end
    op.op_id = new_id
    self:run("UPDATE queue SET op_id = ?, op = ? WHERE op_id = ?", new_id, json.encode(op), op_id)
end

-- Highlights as the server has them, and how ours map to them ---------------

function Store:put_remote(h)
    self:run("INSERT OR REPLACE INTO remote (id, book_id, data, dirty) VALUES (?, ?, ?, 1)",
        h.id, h.book_id, json.encode(h))
end

function Store:remote(book_id, all)
    local rows = self:rows("SELECT data FROM remote WHERE book_id = ?" .. (all and "" or " AND dirty = 1"),
        { "data" }, book_id)
    local out = {}
    for _, row in ipairs(rows) do out[#out + 1] = json.decode(row.data) end
    return out
end

function Store:remote_applied(id)
    self:run("UPDATE remote SET dirty = 0 WHERE id = ?", id)
end

function Store:marks(book_id)
    local rows = self:rows("SELECT id, datetime, pos0, data FROM marks WHERE book_id = ?",
        { "id", "datetime", "pos0", "data" }, book_id)
    for _, row in ipairs(rows) do
        local data = json.decode(row.data) or {}
        data.id, data.datetime, data.pos0 = row.id, row.datetime, row.pos0
        rows[_] = data
    end
    return rows
end

function Store:put_mark(book_id, mark)
    self:run("INSERT OR REPLACE INTO marks (id, book_id, datetime, pos0, data) VALUES (?, ?, ?, ?, ?)",
        mark.id, book_id, mark.datetime, mark.pos0, json.encode(mark))
end

function Store:delete_mark(id)
    self:run("DELETE FROM marks WHERE id = ?", id)
end

-- Another server, or a fresh start: forget what the old one told us. KOReader's
-- own Wi-Fi settings, remembered so they can be put back, are kept.
function Store:wipe()
    local old_wifi = self:get("old_wifi")
    for _, t in ipairs({ "kv", "books", "reading", "queue", "remote", "marks" }) do
        self.conn:exec("DELETE FROM " .. t)
    end
    self:set("old_wifi", old_wifi)
end

return store

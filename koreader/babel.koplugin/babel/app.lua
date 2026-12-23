-- The one controller: what is wanted from the network, and what to do with
-- what arrives. Screens read the store and listen for changes.
--
-- env: ui (UIManager), online() -> connected to a network, data_dir,
--      books_dir, secret_dir, proxy() -> proxy, or nil, or false when the
--      setting is unusable, device_name, wake() to bring Wi-Fi up the way
--      KOReader is set to, when_online(fn)
local lfs = require("libs/libkoreader-lfs")
local logger = require("logger")
local address = require("babel/address")
local fs = require("babel/fs")
local jobs = require("babel/jobs")
local records = require("babel/records")
local secret = require("babel/secret")
local store_module = require("babel/store")
local sync = require("babel/sync")
local Worker = require("babel/worker")

local app = {
    RETRY = { 5, 30, 120, 600 },
    COVER_CAP = 50 * 1024 * 1024,
}
local App = {}
App.__index = App

local function make_dir(path)
    if lfs.attributes(path, "mode") ~= "directory" then lfs.mkdir(path) end
end

function app.new(env)
    make_dir(env.data_dir)
    make_dir(env.data_dir .. "/covers")
    local path = env.data_dir .. "/babel.sqlite3"
    local ok, store = pcall(store_module.open, path)
    if not ok then
        -- Unreadable: set it aside, not deleted, as it may hold unsent changes.
        os.rename(path, path .. ".damaged")
        store = store_module.open(path)
    end
    return setmetatable({
        env = env, store = store, worker = Worker.new(env.ui), listeners = {},
        downloads = {}, covers = {}, want_sync = false, failures = 0,
    }, App)
end

function App:close()
    self:stop()
    self.store:close()
end

-- Screens ------------------------------------------------------------------

function App:listen(fn) self.listeners[fn] = true end
function App:unlisten(fn) self.listeners[fn] = nil end

function App:changed(what, arg)
    for fn in pairs(self.listeners) do
        local ok = pcall(fn, what, arg)
        if not ok then logger.warn("Babel: a screen failed to update") end
    end
end

-- State --------------------------------------------------------------------

function App:credentials()
    return secret.load(self.env.secret_dir)
end

function App:connected()
    return self:credentials() ~= nil
end

function App:removed()
    return self.store:get("removed") == "1"
end

function App:books_dir()
    return self.store:get("books_dir") or self.env.books_dir
end

function App:book_path(book)
    if not book.local_name or book.local_name:find("/", 1, true) then return nil end
    local path = self:books_dir() .. "/" .. book.local_name
    if lfs.attributes(path, "mode") == "file" then return path end
end

function App:cover_path(book, variant)
    if not book.cover_version or book.cover_version < 1 or not records.uuid(book.id) then return nil end
    return string.format("%s/covers/%s-%s-%d.jpg", self.env.data_dir, book.id, variant, book.cover_version)
end

local function config(self)
    local proxy = self.env.proxy()
    if proxy == false then return nil end
    return { secret_dir = self.env.secret_dir, proxy = proxy }
end

-- Jobs ---------------------------------------------------------------------

function App:on_removed()
    secret.remove(self.env.secret_dir)
    self.store:set("removed", "1")
    self.want_sync, self.downloads, self.covers = false, {}, {}
    self:changed("removed")
end

local RETRYABLE = { network = true, busy = true, timeout = true }

function App:failed(code)
    if code == "removed" then return self:on_removed() end
    self.last_error = code
    if RETRYABLE[code] and not self.retry_task then
        self.failures = self.failures + 1
        local wait = app.RETRY[self.failures]
        if wait then
            self.retry_task = function()
                self.retry_task = nil
                self:request_sync()
            end
            self.env.ui:scheduleIn(wait, self.retry_task)
        end
    end
    logger.dbg("Babel: job failed:", code)
    self:changed("error", code)
end

function App:start_sync(cfg)
    self.want_sync = false
    local waiting = self.store:queue_count()
    local ops = sync.pending_ops(self.store)
    local job = jobs.sync(cfg, { cursor = self.store:get("cursor"), ops = ops })
    return self.worker:run(job, function(message)
        if message.chunk then
            sync.apply(self.store, message.chunk)
        elseif message.commit then
            sync.commit(self.store, message.commit.cursor, message.commit.settings)
            self:changed("synced")
        end
    end, function(value, code)
        if value then
            self.failures, self.last_error = 0, nil
            self:changed("sync_done")
            -- More than one request's worth was waiting.
            -- Only while the queue shrinks, so a silent server cannot loop us.
            local left = self.store:queue_count()
            if #ops > 0 and sync.koreader_sync(self.store) and left > 0 and left < waiting then
                self.want_sync = true
            end
        else
            self:failed(code)
        end
        self:pump()
    end)
end

-- Failures of the connection or the Kobo, not of one book.
local ENDS_JOB = { network = true, tls = true, timeout = true, no_space = true, cannot_write = true,
                   unauthorized = true }

local function download_item(self, book)
    local name = book.local_name or records.file_name(book.id, book.title)
    return { id = book.id, size = book.size, sha256 = book.sha256, name = name,
             dest = self:books_dir() .. "/" .. name }
end

function App:start_download(cfg, book, from_sync_all)
    make_dir(self:books_dir())
    self.current_download = book.id
    local job = jobs.download(cfg, { items = { download_item(self, book) } })
    self:changed("download", book.id)
    return self.worker:run(job, function(message)
        if message.got then
            self.store:set_local(message.got, message.name, message.sha256)
            if from_sync_all then self.batch_done = (self.batch_done or 0) + 1 end
        elseif message.failed then
            -- A file the server cannot deliver intact is not asked for again and again.
            if not ENDS_JOB[message.code] then self.store:set_failed(message.failed) end
        end
    end, function(value, code)
        self.current_download = nil
        if not value then
            if code == "no_space" then self.out_of_space = true end
            self:failed(code)
        end
        self:changed("downloaded", book.id)
        self:pump()
    end)
end

function App:start_covers(cfg)
    local items = self.covers
    self.covers = {}
    return self.worker:run(jobs.covers(cfg, { items = items }), function(message)
        if message.cover then self:changed("cover", message.cover) end
    end, function(value, code)
        self:prune_covers()
        if not value then self:failed(code) end
        self:pump()
    end)
end

-- Starts the most urgent wanted job, if the network is there and no child runs.
function App:pump()
    if self.worker:busy() or self.connecting or not self.env.online() or not self:connected() then return end
    local cfg = config(self)
    if not cfg then return self:failed("bad_proxy") end
    if self.want_sync then return self:start_sync(cfg) end
    local id = table.remove(self.downloads, 1)
    if id then
        local book = self.store:book(id)
        if book and book.deleted == 0 then return self:start_download(cfg, book, false) end
        return self:pump()
    end
    if #self.covers > 0 then return self:start_covers(cfg) end
    if not self.out_of_space and self.last_error == nil then
        local changed_book = self.store:stale()
        if changed_book then return self:start_download(cfg, changed_book, false) end
    end
    if self:sync_all() and not self.out_of_space and self.last_error == nil then
        local book = self.store:wanted(1)[1]
        if book then return self:start_download(cfg, book, true) end
        self.batch_done = 0
        self:changed("sync_all")
    end
end

function App:request_sync()
    if self:removed() then return end
    self.want_sync = true
    self.last_error = nil
    self:pump()
end

function App:request_download(id)
    if not records.uuid(id) then return end
    self.out_of_space, self.last_error = false, nil
    for _, waiting in ipairs(self.downloads) do
        if waiting == id then return end
    end
    if self.current_download ~= id then self.downloads[#self.downloads + 1] = id end
    self:changed("download", id)
    self:pump()
end

function App:downloading(id)
    if self.current_download == id then return true end
    for _, waiting in ipairs(self.downloads) do
        if waiting == id then return true end
    end
    return false
end

-- Covers for the rows on screen and the next screen.
function App:request_covers(books, variant)
    local items = {}
    for _, book in ipairs(books) do
        local dest = self:cover_path(book, variant)
        if dest and lfs.attributes(dest, "mode") ~= "file" then
            items[#items + 1] = { id = book.id, variant = variant, version = book.cover_version, dest = dest }
        end
    end
    self.covers = items
    if #items > 0 then self:pump() end
end

function App:prune_covers()
    local dir, files, total = self.env.data_dir .. "/covers", {}, 0
    for name in lfs.dir(dir) do
        local path = dir .. "/" .. name
        local info = lfs.attributes(path)
        if info and info.mode == "file" then
            files[#files + 1] = { path = path, size = info.size, at = info.modification }
            total = total + info.size
        end
    end
    table.sort(files, function(a, b) return a.at < b.at end)
    for _, file in ipairs(files) do
        if total <= app.COVER_CAP then break end
        os.remove(file.path)
        total = total - file.size
    end
end

-- Sync all -----------------------------------------------------------------

function App:sync_all()
    return self.store:get("sync_all") == "1"
end

function App:set_sync_all(on)
    self.store:set("sync_all", on and "1" or "0")
    self.batch_done, self.out_of_space, self.last_error = 0, false, nil
    if on then
        self.store:forget_failures()
        self:request_sync()
    end
    self:changed("sync_all")
end

-- Numbers for the menu line: which one of how many is being fetched.
function App:sync_all_progress()
    local left = self.store:wanted_count()
    local done = self.batch_done or 0
    return done + 1, done + left, left
end

-- Reading ------------------------------------------------------------------

function App:mark_finished(id)
    local reading = self.store:reading(id).state or { book_id = id }
    reading.status = "finished"
    self.store:put_reading(reading)
    sync.queue_status(self.store, id, "finished")
    self:request_sync()
    self:changed("reading", id)
end

-- Connecting ---------------------------------------------------------------

-- on_done(true) or on_done(false, code). The secret is not kept anywhere.
function App:connect(server, username, password, on_done)
    local parsed, code = address.parse(server)
    if not parsed then return on_done(false, code) end
    if username == "" or password == "" or #username > 64 or #password > 256 then
        return on_done(false, "wrong_credentials")
    end
    local cfg = config(self)
    if not cfg then return on_done(false, "bad_proxy") end
    self:stop()
    local job = jobs.connect(cfg, { origin = parsed.origin, username = username, secret = password,
                                    name = self.env.device_name })
    self.connecting = true
    local ok = self.worker:run(job, nil, function(value, why)
        self.connecting = false
        if not value then return on_done(false, why) end
        -- What we knew belongs to another server or another account.
        if self.store:get("origin") ~= value.origin or self.store:get("username") ~= username then
            self.store:wipe()
        end
        self.store:set("origin", value.origin)
        self.store:set("username", username)
        self.store:set("device_id", value.device_id)
        self.store:set("removed", nil)
        self.store:set("cursor", nil)
        if not self.store:get("books_dir") then self.store:set("books_dir", self.env.books_dir) end
        make_dir(self:books_dir())
        on_done(true)
        self:request_sync()
    end)
    if not ok then
        self.connecting = false
        on_done(false, "cannot_start")
    end
end

-- Removes the token; books only if asked. on_done() when finished.
function App:disconnect(remove_books)
    local credentials = self:credentials()
    self:stop()
    secret.remove(self.env.secret_dir)
    if remove_books then
        local offset = 0
        while true do
            local books = self.store:rows("SELECT local_name FROM books WHERE local_name IS NOT NULL LIMIT 100 OFFSET ?",
                { "local_name" }, offset)
            if #books == 0 then break end
            for _, book in ipairs(books) do
                local path = self:book_path(book)
                if path then os.remove(path) end
            end
            offset = offset + #books
        end
    end
    self.store:wipe()
    local cfg = config(self)
    if credentials and cfg and self.env.online() then
        self.worker:run(jobs.forget(cfg, credentials), nil, function() end)
    end
    self:changed("disconnected")
end

function App:stop()
    self.worker:stop()
    self.current_download, self.connecting = nil, false
    if self.retry_task then
        self.env.ui:unschedule(self.retry_task)
        self.retry_task = nil
    end
end

-- Before suspend: a short chance to send what is waiting, then stop.
function App:flush(seconds)
    local socket = require("socket")
    if not self.env.online() or not self:connected() or self.store:queue_count() == 0
        or not sync.koreader_sync(self.store) then
        return self:stop()
    end
    self:stop()
    self.downloads, self.covers = {}, {}
    local all = self.store:get("sync_all")
    self.store:set("sync_all", "0") -- nothing but the waiting changes now
    self.want_sync = true
    self:pump()
    local deadline = socket.gettime() + seconds
    while self.worker:busy() and socket.gettime() < deadline do
        socket.sleep(0.05)
        self.worker:check()
    end
    self:stop()
    self.store:set("sync_all", all)
end

app.fs = fs

return app

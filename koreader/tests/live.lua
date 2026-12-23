local tests_dir, work, port, setup_code = arg[1], arg[2], arg[3], arg[4]
require("setupkoenv")
package.path = tests_dir .. "/?.lua;" .. package.path
G_defaults = require("luadefaults"):open()
local DataStorage = require("datastorage")
G_reader_settings = require("luasettings"):open(DataStorage:getDataDir() .. "/settings.reader.lua")
G_reader_settings:saveSetting("home_dir", work .. "/home")

local socket = require("socket")
local Device = require("device")
require("document/canvascontext"):init(Device)
local UIManager = require("ui/uimanager")
local Event = require("ui/event")
local NetworkMgr = require("ui/network/manager")
NetworkMgr.isConnected = function() return true end
NetworkMgr.willRerunWhenOnline = function() return false end
local t = require("harness")
local FileManager = require("apps/filemanager/filemanager")
local ReaderUI = require("apps/reader/readerui")

local function wait(seconds) coroutine.yield(seconds) end
local function wait_until(what, condition)
    local deadline = socket.gettime() + 20
    while not condition() do
        assert(socket.gettime() < deadline, "timed out waiting for " .. what)
        wait(0.05)
    end
end
local function step(name) print("LIVE " .. name); io.flush() end

local PASSWORD = "a long test password"

local function scenario()
    local plugin = assert(FileManager.instance.babel)
    local tls = require("babel/tls")
    tls.CAFILE = work .. "/data/dev-ca.pem"
    local api = require("babel/api")
    local ids = require("babel/ids")
    local json = require("babel/json")
    local rapidjson = require("rapidjson")
    local app = plugin.get_app()
    local origin = "https://localhost:" .. port

    -- The owner sets up, as the web page would.
    local web = assert(api.new({ origin = origin }))
    local status, data = web:json("POST", "/setup", { auth = false,
        body = { setup_code = setup_code, username = "owner", password = PASSWORD } })
    t.eq(status, 201, data and data.error and data.error.code)

    local result
    app:connect("localhost:" .. port, "owner", PASSWORD, function(ok, code) result = { ok, code } end)
    wait_until("the sign-in", function() return result end)
    t.eq(result[1], true, result[2])
    local function idle()
        wait(0.3)
        wait_until("the worker", function() return not app.worker:busy() end)
    end
    wait_until("three books", function() idle(); if app.store:count_books() == 3 then return true end app:request_sync() end)
    step("connected; catalogue read")

    app:set_sync_all(true)
    wait_until("all downloads", function() return app.store:wanted_count() == 0 end)
    idle()
    app:set_sync_all(false)
    local book = app.store:page(0, 1)[1]
    app:request_covers({ book }, "kobo-list")
    wait_until("a cover", function() return require("libs/libkoreader-lfs").attributes(app:cover_path(book, "kobo-list"), "mode") end)
    idle()
    step("Sync all downloaded every book; cover kept")

    local phone = assert(api.new({ origin = origin }))
    status, data = phone:json("POST", "/devices", { auth = false, body = { username = "owner", secret = PASSWORD,
        kind = "phone", name = "Phone", client_version = "1" } })
    t.eq(status, 201)
    phone.token = data.token
    local cursor
    local function phone_sync(ops)
        local code, reply = phone:json("POST", "/sync", { body = { cursor = cursor or rapidjson.null,
            client_now = ids.now(), ops = json.array(ops) }, safe_to_repeat = true })
        t.eq(code, 200, reply and reply.error and reply.error.code)
        cursor = reply.cursor
        return reply
    end

    local path = app:books_dir() .. "/" .. book.local_name
    local function open()
        ReaderUI:showReader(path)
        wait_until("the reader", function() return ReaderUI.instance and ReaderUI.instance.babel end)
        wait(0.5)
        return ReaderUI.instance, ReaderUI.instance.babel
    end
    local function close()
        ReaderUI.instance:onClose()
        wait_until("the reader to close", function() return not ReaderUI.instance end)
        idle()
    end
    FileManager.instance:onClose()

    -- Kobo to phone.
    local ui, babel = open()
    assert(babel.book, "not a Babel book")
    idle()
    for _ = 1, 2 do ui:handleEvent(Event:new("GotoViewRel", 1)); wait(0.2) end
    local start = ui.document:getNextVisibleWordStart(ui.rolling.xpointer)
    local finish = ui.document:getNextVisibleWordEnd(ui.document:getNextVisibleWordStart(start))
    ui.highlight.selected_text = { pos0 = start, pos1 = finish, text = ui.document:getTextFromXPointers(start, finish),
                                   drawer = "lighten", color = "green" }
    ui.highlight:saveHighlight()
    ui.highlight:clear()
    ui.bookmark:toggleBookmark()
    close()
    wait_until("the queue to empty", function() idle(); return app.store:queue_count() == 0 end)
    local reply = phone_sync({})
    local reading, highlight
    for _, r in ipairs(reply.reading) do if r.book_id == book.id then reading = r end end
    local bookmark
    for _, h in ipairs(reply.highlights) do
        if h.book_id == book.id and not h.deleted then
            if h.highlight.kind == "bookmark" then bookmark = h else highlight = h end
        end
    end
    assert(bookmark, "no bookmark on the server")
    t.eq(bookmark.highlight.locator.precision, "exact", "bookmark")
    assert(bookmark.highlight.locator.progression, "the phone cannot find the bookmark")
    assert(reading and reading.locator, "no position on the server")
    t.eq(reading.locator.precision, "exact", "position")
    assert(reading.locator.href and reading.locator.progression)
    assert(highlight, "no highlight on the server")
    t.eq(highlight.highlight.locator.precision, "exact", "highlight")
    t.eq(highlight.highlight.color, "green")
    step("the server placed the Kobo's position, highlight and bookmark exactly")

    -- Phone to Kobo: only what a phone knows, no XPointer.
    local where = reading.locator
    local mine = highlight.highlight.locator
    local theirs, marked = ids.uuid(), ids.uuid()
    wait(1.1)
    reply = phone_sync({
        { op_id = ids.uuid(), type = "position", book_id = book.id, at = ids.now(), locator = {
            file_sha256 = where.file_sha256, spine_index = 1, href = "b.xhtml", progression = 0.6,
            total_progression = 0.8, text = { exact = "Chapter 2" } } },
        { op_id = ids.uuid(), type = "highlight_put", book_id = book.id, at = ids.now(), highlight = {
            id = theirs, kind = "highlight", created_at = ids.now(), color = "blue", locator = {
                file_sha256 = where.file_sha256, spine_index = 1, href = "b.xhtml", progression = 0.01,
                total_progression = 0.5, text = { exact = "Chapter 2" } } } },
        -- A bookmark as the phone app 0.1.0 sends it: no text.
        { op_id = ids.uuid(), type = "highlight_put", book_id = book.id, at = ids.now(), highlight = {
            id = marked, kind = "bookmark", created_at = ids.now(), color = "yellow", locator = {
                file_sha256 = where.file_sha256, spine_index = 1, href = "b.xhtml", progression = 0.5,
                total_progression = 0.75 } } },
    })
    for _, r in ipairs(reply.results) do t.eq(r.outcome, "applied", r.reason) end
    local converted
    for _, h in ipairs(reply.highlights) do if h.id == theirs then converted = h.highlight.locator end end
    assert(converted and converted.xpointer, "the server gave no XPointer for the phone's highlight")

    app:request_sync()
    idle()
    ui, babel = open()
    wait_until("their highlight", function() return #ui.annotation.annotations == 4 end)
    local found
    for _, item in ipairs(ui.annotation.annotations) do
        if item.color == "blue" then found = item end
        if item.color == "green" then t.eq(item.pos0, mine.xpointer) end
    end
    local placed = 0
    for _, item in ipairs(ui.annotation.annotations) do
        if not item.drawer and require("babel/position").spine_index(item.page) == 1 then placed = placed + 1 end
    end
    t.eq(placed, 1, "the phone's bookmark is in chapter 2")
    t.eq(found and ui.document:getTextFromXPointers(found.pos0, found.pos1), "Chapter 2")
    t.eq(require("babel/position").spine_index(ui.rolling.xpointer), 1, "followed into chapter 2")
    step("the Kobo followed the phone and placed its highlight")

    -- Deleted on the Kobo, gone for the phone.
    for index, item in ipairs(ui.annotation.annotations) do
        if item.color == "blue" then ui.highlight:deleteHighlight(index); break end
    end
    close()
    wait_until("the queue to empty", function() idle(); return app.store:queue_count() == 0 end)
    reply = phone_sync({})
    local deleted = false
    for _, h in ipairs(reply.highlights) do if h.id == theirs and h.deleted then deleted = true end end
    t.eq(deleted, true)
    step("a deletion reached the phone")

    FileManager:showFiles(work .. "/home")
    wait(0.3)
    app:disconnect(true)
    idle()
    status = phone:json("GET", "/devices/self")
    t.eq(status, 200)
    web:close(); phone:close()
    step("disconnected")
end

local failed, finished
local co = coroutine.create(function()
    local ok, err = xpcall(scenario, debug.traceback)
    if not ok then failed = err end
    finished = true
end)
-- UIManager stops when the screen is empty; this stays underneath.
UIManager:show(require("ui/widget/container/widgetcontainer"):new{
    dimen = require("ui/geometry"):new{ x = 0, y = 0, w = 1, h = 1 } })
local function resume()
    local ok, delay = coroutine.resume(co)
    if not ok then failed, finished = tostring(delay), true end
    if coroutine.status(co) == "dead" then UIManager:quit()
    else UIManager:scheduleIn(delay or 0.05, resume) end
end
FileManager:showFiles(work .. "/home")
UIManager:scheduleIn(0.5, resume)
UIManager:run()
if failed or not finished then
    print("LIVE FAILED\n" .. tostring(failed))
    os.exit(1)
end
print("LIVE passed")
os.exit(0)

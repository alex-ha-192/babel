-- Drives the plugin inside a real KOReader, against fake_babel.py.
local tests_dir, work, shots = arg[1], arg[2], arg[3]
require("setupkoenv")
package.path = tests_dir .. "/?.lua;" .. package.path
G_defaults = require("luadefaults"):open()
local DataStorage = require("datastorage")
G_reader_settings = require("luasettings"):open(DataStorage:getDataDir() .. "/settings.reader.lua")
G_reader_settings:saveSetting("home_dir", work .. "/home")
-- Debug level, so that the log check in run.sh sees everything we might print.
require("dbg"):turnOn()

local rapidjson = require("rapidjson")
local socket = require("socket")
local lfs = require("libs/libkoreader-lfs")
local Device = require("device")
require("document/canvascontext"):init(Device)
local UIManager = require("ui/uimanager")
local Event = require("ui/event")
local Geom = require("ui/geometry")
local NetworkMgr = require("ui/network/manager")

local online = true
NetworkMgr.isConnected = function() return online end
NetworkMgr.willRerunWhenOnline = function() return false end

local t = require("harness")
t.setup(work)

local FileManager = require("apps/filemanager/filemanager")
local ReaderUI = require("apps/reader/readerui")

local function wait(seconds)
    coroutine.yield(seconds)
end

local function wait_until(what, condition, limit)
    local deadline = socket.gettime() + (limit or 15)
    while not condition() do
        assert(socket.gettime() < deadline, "timed out waiting for " .. what)
        wait(0.05)
    end
end

local function shot(name)
    wait(0.8)
    UIManager:forceRePaint()
    if shots and shots ~= "" then Device.screen:shot(shots .. "/" .. name .. ".png") end
end

local function tap(x, y)
    UIManager:sendEvent(Event:new("Gesture", { ges = "tap", pos = Geom:new{ x = x, y = y, w = 0, h = 0 }, time = 0 }))
    wait(0.3)
end

local function requests()
    local out = {}
    for line in (t.read(work .. "/babel.requests") or ""):gmatch("[^\n]+") do out[#out + 1] = rapidjson.decode(line) end
    return out
end

local function ops(kind, from)
    local out = {}
    for i, request in ipairs(requests()) do
        if i > (from or 0) then
            for _, op in ipairs(request.ops) do
                if op.type == kind then out[#out + 1] = op end
            end
        end
    end
    return out
end

local function push(data)
    local f = assert(io.open(work .. "/push.json", "w"))
    f:write(rapidjson.encode(data))
    f:close()
end

local BOOK1 = "00000001-0000-4000-8000-000000000001"
local BOOK2 = "00000002-0000-4000-8000-000000000002"

local function step(name)
    print("E2E " .. name)
    io.flush()
end

local function idle(app)
    wait(0.3)
    wait_until("the worker to finish", function() return not app.worker:busy() end)
end

local function scenario()
    local plugin = assert(FileManager.instance.babel, "plugin did not load")
    require("babel/tls").CAFILE = work .. "/ca.pem"
    local app = plugin.get_app()

    plugin:show_library() -- not connected yet: the connect screen
    shot("1-connect")
    UIManager:close(UIManager:getTopmostVisibleWidget())

    local result
    app:connect("localhost:" .. t.ports.babel, "owner", "wrong password here", function(ok, code) result = { ok, code } end)
    wait_until("a refusal", function() return result end)
    t.eq(result[1], false); t.eq(result[2], "wrong_credentials")
    result = nil
    app:connect("LocalHost:" .. t.ports.babel, "owner", "correct horse battery", function(ok, code) result = { ok, code } end)
    wait_until("the sign-in", function() return result end)
    t.eq(result[1], true, result[2])
    idle(app)
    t.eq(app.store:count_books(), 8, "books after first sync")
    step("connected and synced")

    plugin:show_library()
    idle(app)
    shot("2-library")
    local library = plugin.library
    t.eq(library.pages, 2, "pages")

    -- The menu button, then Sync all, then close the menu.
    local u = require("babel/ui/widgets").u
    local width = Device.screen:getWidth()
    tap(width - u(40), u(32))
    t.eq(library.menu, true, "menu open")
    shot("3-menu")
    tap(width - u(40), u(32))
    t.eq(library.menu, false, "menu closed")

    -- One tap on the arrow downloads.
    tap(width - u(80), u(66 + 118 / 2))
    wait_until("the download", function() return app.store:book(BOOK1).local_name end)
    idle(app)
    t.eq(app.store:book(BOOK2).local_name, nil)
    step("downloaded with one tap")
    shot("4-downloaded")

    -- The row itself opens the book's page.
    tap(width / 3, u(66 + 118 + 118 / 2))
    wait(0.3)
    t.eq(plugin.book_page and plugin.book_page.id, BOOK2)
    shot("5-book")
    UIManager:close(plugin.book_page)

    app:set_sync_all(true)
    wait_until("the hostile title to arrive", function() return app.store:book(BOOK2).local_name end)
    idle(app)
    local name = app.store:book(BOOK2).local_name
    assert(name:match("^00000002%-[%w _%-]+%.epub$"), "file name: " .. name)
    assert(lfs.attributes(app:books_dir() .. "/" .. name, "mode") == "file")
    step("sync all downloads; hostile title becomes a plain file name")
    app:set_sync_all(false)

    -- Reading ----------------------------------------------------------------
    local path = app:books_dir() .. "/" .. app.store:book(BOOK1).local_name
    UIManager:close(plugin.library)
    FileManager.instance:onClose()
    local function open()
        ReaderUI:showReader(path)
        wait_until("the reader", function() return ReaderUI.instance and ReaderUI.instance.babel end)
        wait(0.5)
        return ReaderUI.instance, ReaderUI.instance.babel
    end
    local function close()
        ReaderUI.instance:onClose()
        wait_until("the reader to close", function() return not ReaderUI.instance end)
        idle(app)
    end

    local before = #requests()
    local ui, babel = open()
    assert(babel.book, "not recognised as a Babel book")
    idle(app)
    close()
    t.eq(#ops("position", before), 0, "opening must not create a position")
    step("opening sends no position")

    before = #requests()
    ui, babel = open()
    for _ = 1, 3 do ui:handleEvent(Event:new("GotoViewRel", 1)); wait(0.2) end
    local here = ui.rolling.xpointer
    -- A highlight made the way KOReader makes one.
    local start = ui.document:getNextVisibleWordStart(here)
    local finish = ui.document:getNextVisibleWordEnd(ui.document:getNextVisibleWordStart(start))
    ui.highlight.selected_text = { pos0 = start, pos1 = finish, text = ui.document:getTextFromXPointers(start, finish),
                                   drawer = "lighten", color = "green" }
    ui.highlight:saveHighlight()
    ui.highlight:clear()
    close()
    local positions = ops("position", before)
    t.eq(#positions, 1, "one position")
    t.eq(positions[1].book_id, BOOK1)
    t.eq(positions[1].locator.xpointer, here)
    t.eq(positions[1].locator.spine_index, 0)
    assert(#positions[1].locator.text.exact > 30)
    assert(positions[1].locator.total_progression > 0.1)
    local puts = ops("highlight_put", before)
    t.eq(#puts, 1, "one highlight")
    t.eq(puts[1].highlight.color, "green")
    t.eq(puts[1].highlight.locator.xpointer, start)
    t.eq(puts[1].highlight.locator.xpointer_end, finish)
    local mine = puts[1].highlight.id
    step("page turns and a highlight are sent")

    -- The phone reads on and highlights.
    ui, babel = open()
    idle(app)
    local far = ui.document:getPageXPointer(7)
    local quote = require("babel/position").quote(ui.document, far)
    local a = ui.document:getNextVisibleWordStart(far)
    local b = ui.document:getNextVisibleWordEnd(a)
    local word = ui.document:getTextFromXPointers(a, b)
    close()
    local sha = app.store:book(BOOK1).sha256
    local theirs = "000000a7-0000-4000-8000-0000000000a7"
    push({
        reading = { { book_id = BOOK1, status = "reading", status_at = "2027-02-01T10:00:00.000Z",
            read_at = "2027-02-01T10:00:00.000Z", device_id = "000000d1-0000-4000-8000-0000000000d1",
            locator = { file_sha256 = sha, spine_index = 0, total_progression = 0.8, xpointer = far, text = quote } } },
        highlights = { { id = theirs, book_id = BOOK1, deleted = false, updated_at = "2027-02-01T10:00:00.000Z",
            highlight = { id = theirs, kind = "highlight", created_at = "2027-02-01T10:00:00.000Z", color = "pink",
                style = "underline", note = "From the phone",
                locator = { file_sha256 = sha, spine_index = 0, total_progression = 0.8, xpointer = a,
                            xpointer_end = b, text = { exact = word } } } } },
    })
    before = #requests()
    ui, babel = open()
    wait_until("the newer place", function() return ui.document:getCurrentPage() == 7 end)
    wait_until("their highlight", function() return #ui.annotation.annotations == 2 end)
    idle(app)
    local got
    for _, item in ipairs(ui.annotation.annotations) do if item.note == "From the phone" then got = item end end
    t.eq(got and got.pos0, a); t.eq(got.drawer, "underscore")
    shot("6-followed")
    close()
    t.eq(#ops("position", before), 0, "being moved must not create a position")
    t.eq(#ops("highlight_put", before), 0, "a received highlight must not echo")
    t.eq(#ops("highlight_delete", before), 0)
    step("the Kobo follows the phone without asking, nothing echoes")

    -- Editing theirs keeps the colour KOReader cannot name.
    before = #requests()
    ui, babel = open()
    for _, item in ipairs(ui.annotation.annotations) do
        if item.note == "From the phone" then item.note = "Edited on the Kobo" end
    end
    close()
    puts = ops("highlight_put", before)
    t.eq(#puts, 1); t.eq(puts[1].highlight.id, theirs); t.eq(puts[1].highlight.color, "pink")
    step("an edit keeps the other device's colour")

    -- Deleting one here deletes it there.
    before = #requests()
    ui, babel = open()
    for index, item in ipairs(ui.annotation.annotations) do
        if item.color == "green" then ui.highlight:deleteHighlight(index); break end
    end
    close()
    local deletes = ops("highlight_delete", before)
    t.eq(#deletes, 1); t.eq(deletes[1].highlight_id, mine)
    step("a deletion is sent")

    -- KOReader's data for the book is reset: nothing is deleted, and theirs returns.
    before = #requests()
    require("docsettings"):open(path):purge()
    ui, babel = open()
    idle(app)
    t.eq(#ui.annotation.annotations, 1, "server highlight placed again")
    close()
    t.eq(#ops("highlight_delete", before), 0, "a reset must not delete")
    step("lost reading data deletes nothing")

    -- A crash: the sidecar on disk is older than what our database knows.
    local sidecar = require("docsettings"):findSidecarFile(path)
    local old = t.read(sidecar)
    ui, babel = open()
    local x = ui.document:getNextVisibleWordStart(ui.document:getPageXPointer(3))
    local y = ui.document:getNextVisibleWordEnd(x)
    ui.highlight.selected_text = { pos0 = x, pos1 = y, text = ui.document:getTextFromXPointers(x, y),
                                   drawer = "lighten", color = "blue" }
    ui.highlight:saveHighlight()
    ui.highlight:clear()
    close()
    local f = assert(io.open(sidecar, "w"))
    f:write(old)
    f:close()
    before = #requests()
    ui, babel = open()
    idle(app)
    close()
    t.eq(#ops("highlight_delete", before), 0, "a stale sidecar must not delete")
    step("an out-of-date sidecar deletes nothing")

    -- Bookmarks. One from the phone has no XPointer and no text.
    local phone_mark = "000000b7-0000-4000-8000-0000000000b7"
    local function bookmark_op(deleted)
        push({ highlights = { { id = phone_mark, book_id = BOOK1, deleted = deleted,
            updated_at = "2027-02-02T10:00:00.000Z",
            highlight = not deleted and { id = phone_mark, kind = "bookmark", created_at = "2027-02-02T10:00:00.000Z",
                color = "yellow", style = "highlight",
                locator = { file_sha256 = sha, spine_index = 0, progression = 0.5, total_progression = 0.5 } } or nil } } })
    end
    local function marked(page)
        for _, item in ipairs(ui.annotation.annotations) do
            if not item.drawer and ui.document:getPageFromXPointer(item.page) == page then return item end
        end
    end
    before = #requests()
    ui, babel = open()
    idle(app)
    ui:handleEvent(Event:new("GotoPage", 5))
    wait(0.3)
    t.eq(ui.view.dogear_visible, false)
    bookmark_op(false)
    app:request_sync()
    wait_until("the phone's bookmark", function() return marked(5) end)
    t.eq(ui.view.dogear_visible, true, "corner folds without a page turn")
    shot("9-phone-bookmark")
    bookmark_op(true)
    app:request_sync()
    wait_until("the bookmark to go", function() return not marked(5) end)
    t.eq(ui.view.dogear_visible, false, "corner unfolds")
    -- One made here says what was on the page, so the phone can find it.
    ui.bookmark:toggleBookmark()
    close()
    t.eq(#ops("highlight_delete", before), 0)
    puts = ops("highlight_put", before)
    t.eq(#puts, 1); t.eq(puts[1].highlight.kind, "bookmark")
    assert(#puts[1].highlight.locator.text.exact > 30, "bookmark without a quote")
    step("bookmarks cross both ways and fold the corner")

    -- The book being read is on top, with its place, even before any sync.
    online = false
    ui, babel = open()
    ui:handleEvent(Event:new("GotoPage", 3))
    wait(0.3)
    local here_at = ui.document:getPosFromXPointer(ui.rolling.xpointer) / ui.document.info.doc_height
    ui.babel:show_library()
    local first = app.store:page(0, 1)[1]
    t.eq(first.id, BOOK1, "current book first")
    local place = app.store:reading(BOOK1).state.locator.total_progression
    assert(math.abs(place - here_at) < 0.01, "library percent is stale")
    shot("10-library-while-reading")
    ui.babel:read_book(path) -- already open: just closes the screens
    t.eq(ReaderUI.instance, ui)
    close()
    online = true
    app:request_sync()
    idle(app)
    step("the library knows where you are")

    -- Offline: changes wait, then go.
    before = #requests()
    online = false
    ui, babel = open()
    ui:handleEvent(Event:new("GotoViewRel", 1))
    wait(0.3)
    close()
    t.eq(#requests(), before)
    assert(app.store:queue_count() > 0)
    online = true
    app:request_sync()
    idle(app)
    t.eq(app.store:queue_count(), 0)
    t.eq(#ops("position", before), 1)
    step("offline changes are sent later")

    -- Suspend sends within its three seconds.
    before = #requests()
    ui, babel = open()
    idle(app)
    ui:handleEvent(Event:new("GotoViewRel", 1))
    wait(0.3)
    local started = socket.gettime()
    ui:handleEvent(Event:new("Suspend"))
    assert(socket.gettime() - started < 3.5)
    t.eq(#ops("position", before), 1, "sent before sleeping")
    close()
    step("sent before suspend")

    -- Removed on the server.
    assert(io.open(work .. "/removed", "w")):close()
    app:request_sync()
    idle(app)
    t.eq(app:removed(), true); t.eq(app:connected(), false)
    assert(lfs.attributes(path, "mode") == "file", "books stay")
    FileManager:showFiles(work .. "/home")
    wait(0.3)
    plugin = FileManager.instance.babel
    plugin:show_library()
    shot("7-removed")
    step("removal forgets the token and keeps the books")

    -- Connect again, then disconnect and remove the books.
    os.remove(work .. "/removed")
    result = nil
    app:connect("localhost:" .. t.ports.babel, "owner", "correct horse battery", function(ok, code) result = { ok, code } end)
    wait_until("the sign-in", function() return result end)
    t.eq(result[1], true, result[2])
    idle(app)
    online = false
    plugin:show_library()
    shot("8-offline")
    online = true
    app:disconnect(true)
    idle(app)
    t.eq(app:connected(), false)
    t.eq(lfs.attributes(path, "mode"), nil, "book removed")
    assert(lfs.attributes(work .. "/disconnected", "mode"), "server told")
    step("disconnect")

    -- The password is nowhere on the device (K-5), the token only in its place (K-4).
    local p = io.popen("grep -rl 'correct horse' " .. DataStorage:getDataDir() .. " " .. work .. "/home")
    t.eq(p:read("*a"), "", "password on disk")
    p:close()

    -- A large library stays quick.
    app.store:begin()
    for i = 1, 1000 do
        app.store:put_book({ id = string.format("%08x-0000-4000-8000-000000000000", i + 1000), title = "Book " .. i,
            authors = "Someone", added_at = "2027-01-01T00:00:00.000Z", cover_version = 0, sha256 = string.rep("b", 64),
            size = 10 })
    end
    app.store:commit()
    local Library = require("babel/ui/library")
    started = socket.gettime()
    local big = Library:new{ app = app, open_book = function() end, connect = function() end }
    UIManager:show(big)
    UIManager:forceRePaint()
    local opening = socket.gettime() - started
    started = socket.gettime()
    big:turn(1)
    UIManager:forceRePaint()
    print(string.format("E2E 1,000 books on this machine: open %.0f ms, next page %.0f ms",
        opening * 1000, (socket.gettime() - started) * 1000))
    UIManager:close(big)
end

local failed, finished
local co = coroutine.create(function()
    local ok, err = xpcall(scenario, debug.traceback)
    if not ok then failed = err end
    finished = true
end)
local function resume()
    local ok, delay = coroutine.resume(co)
    if not ok then failed = tostring(delay) end
    if coroutine.status(co) == "dead" then UIManager:quit()
    else UIManager:scheduleIn(delay or 0.05, resume) end
end
-- UIManager stops at once when there is nothing on the screen.
FileManager:showFiles(work .. "/home")
UIManager:scheduleIn(0.5, resume)
UIManager:run()
if not finished then failed = failed or "the scenario did not finish" end
if failed then
    print("E2E FAILED\n" .. failed)
    os.exit(1)
end
print("E2E passed")
os.exit(0)

-- One open Babel book: keeps our place and highlights in step with the server.
local Event = require("ui/event")
local UIManager = require("ui/uimanager")
local annotations = require("babel/annotations")
local ids = require("babel/ids")
local locator = require("babel/locator")
local sync = require("babel/sync")

local IDLE_SEND = 60 -- seconds after a page turn, if Wi-Fi is up

local reader = {}
local Reader = {}
Reader.__index = Reader

-- Returns a Reader when the open document is a Babel book, else nil.
function reader.open(app, ui)
    local document = ui.document
    if not ui.rolling or not document or not app:connected() and not app:removed() then return nil end
    local dir, name = tostring(document.file):match("^(.*)/([^/]+)$")
    if not dir then return nil end
    local book = app.store:book_by_name(name)
    if not book or dir ~= app:books_dir() or not book.local_sha256 then return nil end
    local version = ui.doc_settings:readSetting("cre_dom_version")
    local self = setmetatable({
        app = app, ui = ui, id = book.id, sha256 = book.local_sha256,
        normalized = version ~= nil and version >= document:getDomVersionWithNormalizedXPointers(),
        turned = false, baseline = ui.rolling.xpointer,
    }, Reader)

    -- Is KOReader's data for this book the data we saw before?
    app.store:transaction(function() self:start() end)

    self.listener = function(what)
        if what == "sync_done" then self:pulled() end
    end
    app:listen(self.listener)
    self:pulled()
    app:request_sync()
    return self
end

function Reader:start()
    local app, ui = self.app, self.ui
    local marker = app.store:reading(self.id).marker
    local intact = marker ~= nil and ui.doc_settings:readSetting("babel_marker") == marker
    annotations.collect(app.store, self.id, self:host(), intact)
    annotations.apply(app.store, self.id, self:host(), not intact)
    self:stamp()
    self.intact = true
end

-- Ties our marks to this state of KOReader's data. The new value reaches the
-- disk only together with the annotations, when KOReader saves the book's
-- settings. If that never happens (a crash, a flat battery), the two differ
-- next time and nothing is taken to have been deleted.
function Reader:stamp()
    local marker = ids.uuid()
    self.app.store:set_marker(self.id, marker)
    self.ui.doc_settings:saveSetting("babel_marker", marker)
end

-- What annotations.lua needs, using KOReader's own functions (K-13).
function Reader:host()
    local ui, document = self.ui, self.ui.document
    local function redraw()
        -- The folded corner follows bookmarks we add or take away, without
        -- waiting for a page turn.
        ui.bookmark:setDogearVisibility(document:getXPointer())
        UIManager:setDirty(ui.dialog, "ui")
    end
    return {
        list = function() return ui.annotation.annotations end,
        add = function(item)
            item.chapter = ui.toc:getTocTitleByPage(item.page)
            if not item.drawer then
                item.text = item.chapter and item.chapter ~= "" and ("in " .. item.chapter) or ""
            end
            local index = ui.annotation:addItem(item)
            if ui.view.footer then ui.view.footer:maybeUpdateFooter() end
            ui:handleEvent(Event:new("AnnotationsModified", { item, index_modified = index }))
            redraw()
        end,
        update = function(item)
            ui:handleEvent(Event:new("AnnotationsModified", { item }))
            redraw()
        end,
        remove = function(item)
            for index, other in ipairs(ui.annotation.annotations) do
                if other == item then
                    ui.bookmark:removeItemByIndex(index)
                    redraw()
                    return
                end
            end
        end,
        range = function(l) return locator.range(document, l, self.sha256, self.normalized) end,
        point = function(l)
            if l.file_sha256 ~= self.sha256 then return nil end
            if self.normalized and l.xpointer and document:isXPointerInDocument(l.xpointer) then
                return l.xpointer
            end
            return locator.near(document, l)
        end,
        locator = function(item)
            local from = item.drawer and item.pos0 or item.page
            if type(from) ~= "string" then return nil end
            local l = locator.at(document, from, self.sha256, self.normalized)
            if l and item.drawer then
                local position = require("babel/position")
                l.text = position.range_quote(document, item.pos0, item.pos1)
                if self.normalized then l.xpointer_end = item.pos1 end
            end
            return l
        end,
    }
end

-- Has the reader moved since we last looked? A redraw for a new font or a
-- turned screen leaves KOReader's own place unchanged.
function Reader:moved()
    local xp = self.ui.rolling.xpointer
    return xp ~= nil and xp ~= self.baseline
end

-- Called on every page turn: only notes the time.
function Reader:page_turned()
    self.turned_at = require("socket").gettime()
    if not self.idle_task and self.app.env.online() then
        self.idle_task = function()
            self.idle_task = nil
            if self.app.env.online() then
                self:collect()
                self.app:request_sync()
            end
        end
        UIManager:scheduleIn(IDLE_SEND, self.idle_task)
    end
end

-- Queues our place and highlights, if they changed.
function Reader:collect()
    self.app.store:transaction(function() self:queue_changes() end)
end

function Reader:queue_changes()
    if self:moved() then
        local xp = self.ui.rolling.xpointer
        local l = locator.at(self.ui.document, xp, self.sha256, self.normalized)
        if l then
            sync.queue_position(self.app.store, self.id, l, ids.now(self.turned_at))
            self.baseline, self.turned = xp, true
        end
    end
    if annotations.collect(self.app.store, self.id, self:host(), self.intact) > 0 then self:stamp() end
end

-- Moves to where the reading was left elsewhere, if that is newer and the
-- reader has not turned a page since opening or waking.
function Reader:follow()
    local store = self.app.store
    local reading = store:reading(self.id)
    local state = reading.state
    if not state or not state.read_at or (reading.seen_read_at and state.read_at <= reading.seen_read_at) then
        return
    end
    -- Our own change has not been judged yet.
    if store:has_queued("position:" .. self.id) then return end
    store:set_seen(self.id, state.read_at)
    if state.device_id == store:get("device_id") or self.turned or self:moved() then return end
    local document = self.ui.document
    local kind, where = locator.target(document, state.locator, self.sha256, self.normalized)
    if not kind then return end
    local page
    if kind == "xpointer" then page = document:getPageFromXPointer(where)
    else page = math.floor(where / 100 * document:getPageCount() + 0.5) end
    if page == document:getCurrentPage() then return end -- less than a page away
    if kind == "xpointer" then
        self.ui:handleEvent(Event:new("GotoXPointer", where))
    else
        self.ui:handleEvent(Event:new("GotoPercent", where))
    end
    self.baseline = self.ui.rolling.xpointer
end

function Reader:pulled()
    self.app.store:transaction(function()
        self:follow()
        -- The reader's own edits first, so that the server's copy cannot
        -- overwrite one that has not been noted yet.
        local mine = annotations.collect(self.app.store, self.id, self:host(), self.intact)
        local theirs = annotations.apply(self.app.store, self.id, self:host(), false)
        if mine + theirs > 0 then self:stamp() end
    end)
end

function Reader:wake()
    self.turned, self.baseline = false, self.ui.rolling.xpointer
    self.app:request_sync()
end

function Reader:close()
    if self.idle_task then UIManager:unschedule(self.idle_task) end
    self.app:unlisten(self.listener)
    self:collect()
end

return reader

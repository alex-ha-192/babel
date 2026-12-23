-- Highlights and page bookmarks, both directions. KOReader's annotations have no
-- id, so our database links each to one (its "mark").
--
-- host:
--   list()            KOReader's annotation list
--   add(item)         add through KOReader's own functions
--   update(item)      an existing item changed
--   remove(item)
--   range(locator)    pos0, pos1, text  or nil if the text is not there
--   point(locator)    an xpointer for a bookmark, or nil
--   locator(item)     the locator to send for an item
local ids = require("babel/ids")
local records = require("babel/records")
local sync = require("babel/sync")

local annotations = {}

local TO_SERVER = { yellow = "yellow", green = "green", blue = "blue", gray = "grey" }
local TO_KOREADER = { yellow = "yellow", green = "green", blue = "blue", grey = "gray", pink = "red" }

-- A selection highlight has a drawer; a page bookmark does not.
local function kind_of(item)
    return item.drawer and "highlight" or "bookmark"
end

local function anchor(item)
    return item.drawer and tostring(item.pos0) or tostring(item.page)
end

local function content(item)
    return table.concat({ anchor(item), tostring(item.pos1 or ""), item.drawer or "", item.color or "",
                          item.note or "" }, "\1")
end

-- Server colour and style, keeping what KOReader cannot express as long as the
-- reader has not changed it.
local function appearance(item, mark)
    local color = TO_SERVER[item.color or ""] or "yellow"
    if mark and mark.color and (item.color or "") == mark.local_color then color = mark.color end
    local style = (item.drawer == "underscore" or item.drawer == "strikeout") and "underline" or "highlight"
    return color, style
end

-- The note as it is sent: plain text, cut by characters.
local function note_of(item)
    return records.text(item.note or "", 10000, true) or ""
end

local function place(kind, pos0, pos1)
    return table.concat({ kind, tostring(pos0), kind == "highlight" and tostring(pos1) or "" }, "\1")
end

local function iso_from_local(datetime)
    local y, mo, d, h, mi, s = tostring(datetime):match("^(%d+)-(%d+)-(%d+) (%d+):(%d+):(%d+)$")
    if not y then return ids.now() end
    return ids.now(os.time({ year = y, month = mo, day = d, hour = h, min = mi, sec = s }))
end

-- Seconds since 1970 for the server's UTC time.
local function epoch_from_iso(iso)
    local y, mo, d, h, mi, s = tostring(iso):match("^(%d+)-(%d+)-(%d+)T(%d+):(%d+):(%d+)")
    if not y then return os.time() end
    local as_local = os.time({ year = y, month = mo, day = d, hour = h, min = mi, sec = s })
    return as_local + os.difftime(as_local, os.time(os.date("!*t", as_local)))
end

-- KOReader's local time format. The time is part of how items are told apart,
-- so it moves on a second until no other item has it.
local function free_datetime(list, iso)
    local taken = {}
    for _, item in ipairs(list) do taken[item.datetime or ""] = true end
    local at = epoch_from_iso(iso)
    local stamp = os.date("%Y-%m-%d %H:%M:%S", at)
    while taken[stamp] do
        at = at + 1
        stamp = os.date("%Y-%m-%d %H:%M:%S", at)
    end
    return stamp
end

local function new_mark(id, item, color)
    return { id = id, datetime = item.datetime, pos0 = anchor(item), hash = content(item),
             local_color = item.color or "", color = color }
end

-- Pairs KOReader's items with our marks: same time and place first, then same
-- time only (a highlight whose ends were moved keeps its time).
local function match(list, marks)
    local by_both, by_time, pairs_, unused = {}, {}, {}, {}
    for _, mark in ipairs(marks) do
        by_both[mark.datetime .. "\1" .. mark.pos0] = mark
        unused[mark] = true
    end
    local rest = {}
    for _, item in ipairs(list) do
        local mark = item.datetime and by_both[item.datetime .. "\1" .. anchor(item)]
        if mark and unused[mark] then
            unused[mark] = nil
            pairs_[item] = mark
        else
            rest[#rest + 1] = item
        end
    end
    for mark in pairs(unused) do by_time[mark.datetime] = mark end
    for _, item in ipairs(rest) do
        local mark = item.datetime and by_time[item.datetime]
        if mark and unused[mark] then
            unused[mark] = nil
            pairs_[item] = mark
        end
    end
    return pairs_, unused
end

-- Queues what the reader changed since last time. intact says KOReader's data
-- for this book is the data we saw before; if not, nothing counts as deleted.
function annotations.collect(store, book_id, host, intact)
    local list, marks = host.list(), store:marks(book_id)
    local matched, gone = match(list, marks)
    local changed = 0
    -- Items we have no mark for may still be the server's, after a disconnect
    -- or a fresh database: the same place is the same highlight.
    local taken, at_place = {}, {}
    for _, mark in ipairs(marks) do taken[mark.id] = true end
    for _, h in ipairs(store:remote(book_id, true)) do
        if not h.deleted and not taken[h.id] then
            local xp = h.locator.xpointer
            -- A bookmark may have been placed by its share of the chapter.
            if h.kind == "bookmark" then xp = host.point(h.locator) end
            if xp then at_place[place(h.kind, xp, h.locator.xpointer_end)] = h end
        end
    end
    for _, item in ipairs(list) do
        local mark = matched[item]
        local hash = content(item)
        if not mark then
            local key = place(kind_of(item), anchor(item), item.pos1)
            local same = at_place[key]
            if same then
                at_place[key] = nil
                mark = new_mark(same.id, item, same.color)
                if note_of(item) == (same.note or "") then
                    store:put_mark(book_id, mark)
                    changed = changed + 1
                else
                    mark.hash = ""
                end
            end
        end
        if not mark or mark.hash ~= hash then
            local locator = host.locator(item)
            if locator and item.datetime then
                local id = mark and mark.id or ids.uuid()
                local color, style = appearance(item, mark)
                sync.queue_highlight(store, book_id, {
                    id = id, kind = kind_of(item), created_at = iso_from_local(item.datetime),
                    locator = locator, color = color, style = style,
                    note = item.note and note_of(item) or nil,
                })
                store:put_mark(book_id, new_mark(id, item, color))
                changed = changed + 1
            end
        end
    end
    for mark in pairs(gone) do
        if intact then
            sync.queue_highlight_delete(store, book_id, mark.id)
            changed = changed + 1
        else
            store:run("UPDATE remote SET dirty = 1 WHERE id = ?", mark.id)
        end
        store:delete_mark(mark.id)
    end
    return changed
end

-- Puts the server's highlights into the open book. everything: place them all
-- again, after KOReader's data was lost.
function annotations.apply(store, book_id, host, everything)
    local changed = 0
    local marks, by_id = store:marks(book_id), {}
    for _, mark in ipairs(marks) do by_id[mark.id] = mark end
    local matched = match(host.list(), marks)
    local item_of = {}
    for item, mark in pairs(matched) do item_of[mark.id] = item end

    for _, h in ipairs(store:remote(book_id, everything)) do
        -- A change of ours that is still waiting is newer than what we have here.
        if not store:has_queued("highlight:" .. h.id) then
            local item, mark = item_of[h.id], by_id[h.id]
            if h.deleted then
                if item then host.remove(item); changed = changed + 1 end
                if mark then store:delete_mark(h.id) end
                store:remote_applied(h.id)
            elseif item then
                -- Only what the server really changed is written, so that
                -- colours and styles only KOReader knows survive.
                local color, style = appearance(item, mark)
                local differs = false
                if item.drawer and h.color ~= color then item.color, differs = TO_KOREADER[h.color], true end
                if item.drawer and h.style ~= style then
                    item.drawer, differs = h.style == "underline" and "underscore" or "lighten", true
                end
                if (h.note or "") ~= note_of(item) then
                    item.note, differs = h.note ~= "" and h.note or nil, true
                end
                if differs then host.update(item) end
                store:put_mark(book_id, new_mark(h.id, item, h.color))
                store:remote_applied(h.id)
                changed = changed + 1
            else
                local new
                if h.kind == "bookmark" then
                    local xp = host.point(h.locator)
                    if xp then new = { page = xp, text = "" } end
                else
                    local pos0, pos1, text = host.range(h.locator)
                    if pos0 then
                        new = { page = pos0, pos0 = pos0, pos1 = pos1, text = text,
                                drawer = h.style == "underline" and "underscore" or "lighten",
                                color = TO_KOREADER[h.color] }
                    end
                end
                if new then
                    new.note = h.note ~= "" and h.note or nil
                    new.datetime = free_datetime(host.list(), h.created_at)
                    host.add(new)
                    store:put_mark(book_id, new_mark(h.id, new, h.color))
                    store:remote_applied(h.id)
                    changed = changed + 1
                end
                -- Not found in this copy: left alone, tried again when it changes.
            end
        end
    end
    return changed
end

return annotations

-- Highlights against a stand-in for KOReader.
local t = require("harness")
local annotations = require("babel/annotations")
local store = require("babel/store")
local sync = require("babel/sync")

local BOOK = "00000001-0000-4000-8000-000000000001"
local ID = "000000a1-0000-4000-8000-0000000000a1"

local function setup(items)
    os.remove(t.work .. "/ann.sqlite3")
    local s = store.open(t.work .. "/ann.sqlite3")
    local host = { items = items or {} }
    host.list = function() return host.items end
    host.add = function(item) host.items[#host.items + 1] = item end
    host.update = function() end
    host.remove = function(item)
        for i, other in ipairs(host.items) do if other == item then table.remove(host.items, i) return end end
    end
    host.range = function(l) return l.xpointer, l.xpointer_end, l.text.exact end
    host.point = function(l) return l.xpointer end
    host.locator = function() return { file_sha256 = string.rep("a", 64), spine_index = 0, total_progression = 0 } end
    return s, host
end

local function item(fields)
    local base = { datetime = "2027-01-05 10:00:00", page = "/body/a.0", pos0 = "/body/a.0", pos1 = "/body/a.4",
                   drawer = "lighten", color = "yellow", text = "word" }
    for k, v in pairs(fields or {}) do base[k] = v end
    return base
end

local function echo(s)
    local rows = s:queued(10)
    local op = require("babel/json").decode(rows[#rows].op)
    s:unqueue(op.op_id)
    local h = op.highlight
    s:put_remote({ id = h.id, book_id = BOOK, kind = h.kind, color = h.color, style = h.style, note = h.note,
                   locator = h.locator, created_at = h.created_at })
end

t.test("an echo keeps styles only KOReader has", function()
    local s, host = setup({ item({ color = "purple", drawer = "strikeout" }) })
    annotations.collect(s, BOOK, host, true)
    echo(s)
    annotations.apply(s, BOOK, host, false)
    t.eq(host.items[1].color, "purple"); t.eq(host.items[1].drawer, "strikeout")
    s:close()
end)

t.test("long notes are cut between characters and stay whole here", function()
    local note = string.rep("\230\150\135", 10001)
    local s, host = setup({ item({ note = note }) })
    annotations.collect(s, BOOK, host, true)
    local op = require("babel/json").decode(s:queued(1)[1].op)
    t.eq(#op.highlight.note, 30000)
    echo(s)
    annotations.apply(s, BOOK, host, false)
    t.eq(host.items[1].note, note)
    s:close()
end)

t.test("a highlight already there is matched, not doubled", function()
    local s, host = setup({ item() })
    s:put_remote({ id = ID, book_id = BOOK, kind = "highlight", color = "yellow", style = "highlight",
                   locator = { xpointer = "/body/a.0", xpointer_end = "/body/a.4", text = { exact = "word" } } })
    annotations.collect(s, BOOK, host, false)
    annotations.apply(s, BOOK, host, true)
    t.eq(#host.items, 1); t.eq(s:queue_count(), 0); t.eq(s:marks(BOOK)[1].id, ID)
    s:close()
end)

t.test("missing items are deletions only when KOReader's data is intact", function()
    for _, intact in ipairs({ true, false }) do
        local s, host = setup({ item() })
        annotations.collect(s, BOOK, host, true)
        sync.apply(s, { results = { { op_id = s:queued(1)[1].op_id, outcome = "applied" } } })
        host.items = {}
        annotations.collect(s, BOOK, host, intact)
        t.eq(s:queue_count(), intact and 1 or 0)
        s:close()
    end
end)

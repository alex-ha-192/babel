-- The controller's loop guards, without a network.
local t = require("harness")
local records = require("babel/records")
local store = require("babel/store")
local sync = require("babel/sync")

local ID = "00000001-0000-4000-8000-000000000001"

local function open()
    os.remove(t.work .. "/app.sqlite3")
    return store.open(t.work .. "/app.sqlite3")
end

t.test("K-7 file names are built from letters, digits, space, dash and underscore", function()
    for _, title in ipairs({ "../../etc/passwd", "$(reboot) `x`", '"; rm -rf /', "a\nb\0c", string.rep("x", 5000),
                             string.rep("\230\150\135", 5000), "", "...", "\240\159\152\128" }) do
        local name = records.file_name(ID, title)
        assert(name:match("^00000001%-.+%.epub$"), name)
        assert(not name:find('[/\\%.$`"\'%z\n;|&<>*?:]', 10) or name:find("%.", 10) == #name - 4, name)
        assert(#name <= 200, "too long: " .. #name)
    end
    t.eq(records.file_name(ID, "Dracula!"), "00000001-Dracula.epub")
end)

t.test("K-9 server text cannot style or reorder itself", function()
    t.eq(records.text("\239\191\177bold\226\128\174 evil\1", 100), "bold evil")
    t.eq(records.text(42, 100), nil)
    t.eq(records.text("abcdef", 3), "abc")
end)

t.test("records with bad ids, hashes or sizes are dropped", function()
    t.eq(records.book({ id = "../x" }), nil)
    t.eq(records.book({ id = ID, file = { sha256 = "zz", size = 1 } }), nil)
    t.eq(records.book({ id = ID, file = { sha256 = string.rep("a", 64), size = 1e12 } }), nil)
    t.eq(records.locator({ file_sha256 = string.rep("a", 64), xpointer = '/body"]]os.exit()' }).xpointer, nil)
end)

t.test("a change refused because sync is off is kept under a new id", function()
    local s = open()
    sync.queue_status(s, ID, "finished")
    local first = s:queued(10)[1].op_id
    sync.apply(s, { results = { { op_id = first, outcome = "rejected", reason = "sync_disabled" } } })
    t.eq(s:queue_count(), 1)
    local second = s:queued(10)[1]
    assert(second.op_id ~= first)
    assert(second.op:find(second.op_id, 1, true))
    sync.commit(s, "c1", { koreader_sync = false })
    t.eq(#sync.pending_ops(s), 0)
    s:close()
end)

t.test("search treats % and _ as letters and SQL as text", function()
    local s = open()
    s:put_book(records.book({ id = ID, title = "100% _sure'; DROP TABLE books;--",
        file = { sha256 = string.rep("a", 64), size = 1 } }))
    t.eq(s:count_books("100%"), 1)
    t.eq(s:count_books("_sure'; drop"), 1)
    t.eq(s:count_books("1000"), 0)
    t.eq(s:count_books("%%"), 0)
    s:close()
end)

t.test("a changed file on the server is wanted again", function()
    local s = open()
    local book = records.book({ id = ID, title = "x", file = { sha256 = string.rep("a", 64), size = 1 } })
    s:put_book(book)
    t.eq(s:stale(), nil)
    s:set_local(ID, "x.epub", book.sha256)
    t.eq(s:stale(), nil)
    book.sha256 = string.rep("b", 64)
    s:put_book(book)
    t.eq(s:stale().id, ID)
    s:set_failed(ID)
    t.eq(s:stale(), nil)
    s:close()
end)

t.test("a short quote at the server's XPointer is still recognised", function()
    local locator = require("babel/locator")
    local page = "Chapter 2 and then a good deal more text than the phone quoted"
    -- Just enough of an engine: XPointers are offsets into one paragraph.
    local function at(n) return "/body/DocFragment[1]/body/p/text()." .. n end
    local function offset(xp) return tonumber(xp:match("%.(%d+)$")) end
    local doc = {
        isXPointerInDocument = function() return true end,
        getNextVisibleChar = function(_, xp) return offset(xp) < #page and at(offset(xp) + 1) or nil end,
        getPrevVisibleChar = function(_, xp) return offset(xp) > 0 and at(offset(xp) - 1) or nil end,
        getTextFromXPointers = function(_, a, b) return page:sub(offset(a) + 1, offset(b)) end,
    }
    local function target(exact)
        return (locator.target(doc, { file_sha256 = "s", xpointer = at(0), total_progression = 0.5,
                                      text = { exact = exact } }, "s", true))
    end
    t.eq(target("Chapter 2"), "xpointer")
    t.eq(target("Chapter 3"), "percent")
    t.eq(target("Chap"), "percent")
end)

t.test("a place read on this Kobo shows at once, and a finished book stays finished near its end", function()
    local s = open()
    local other = "00000002-0000-4000-8000-000000000002"
    for i, id in ipairs({ ID, other }) do
        s:put_book(records.book({ id = id, title = "x", added_at = "2027-01-0" .. i .. "T00:00:00.000Z",
            file = { sha256 = string.rep("a", 64), size = 1 } }))
    end
    t.eq(s:page(0, 2)[1].id, other, "newest first")
    local at = { file_sha256 = string.rep("a", 64), spine_index = 0, total_progression = 0.4 }
    sync.queue_position(s, ID, at)
    t.eq(s:page(0, 2)[1].id, ID, "the book being read comes first")
    t.eq(s:reading(ID).state.status, "reading")
    s:put_reading({ book_id = ID, status = "finished", status_at = "" })
    at.total_progression = 0.99
    sync.queue_position(s, ID, at)
    t.eq(s:reading(ID).state.status, "finished")
    at.total_progression = 0.2
    sync.queue_position(s, ID, at)
    t.eq(s:reading(ID).state.status, "reading")
    s:close()
end)

t.test("a bookmark with no XPointer is placed by its share of the chapter", function()
    local locator = require("babel/locator")
    local starts = { 1, 11, 31 }
    local doc = {
        getPageCount = function() return 40 end,
        isXPointerInDocument = function(_, xp) return starts[tonumber(xp:match("%[(%d+)%]$"))] ~= nil end,
        getPageFromXPointer = function(_, xp) return starts[tonumber(xp:match("%[(%d+)%]$"))] end,
        getPageXPointer = function(_, page) return page end,
    }
    t.eq(locator.near(doc, { spine_index = 1, progression = 0.5 }), 21)
    t.eq(locator.near(doc, { spine_index = 1, progression = 1 }), 30)
    t.eq(locator.near(doc, { spine_index = 2, progression = 0 }), 31)
    t.eq(locator.near(doc, { total_progression = 0.5 }), 21)
    t.eq(locator.near(doc, { spine_index = 9, progression = 0.5, total_progression = 1 }), 40)
    t.eq(locator.near(doc, {}), nil)
end)

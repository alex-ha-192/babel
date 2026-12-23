-- Everything the server sends is checked here before it is stored or shown
-- (K-6, K-7, K-9). A record that does not fit is dropped.
local util = require("util")

local records = {}

local MAX_BOOK = 200 * 1024 * 1024

function records.uuid(v)
    if type(v) == "string" and #v == 36
        and v:match("^%x%x%x%x%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x%x%x%x%-%x%x%x%x%x%x%x%x%x%x%x%x$")
        and not v:find("%u") then
        return v
    end
end

function records.sha256(v)
    if type(v) == "string" and #v == 64 and v:match("^[0-9a-f]+$") then return v end
end

-- UTC, as the server writes it. Kept as text: such strings sort by time.
function records.time(v)
    if type(v) == "string" and #v <= 32 and v:match("^%d%d%d%d%-%d%d%-%d%dT%d%d:%d%d:%d%d[%.%d]*Z$") then
        local y, fraction = v:sub(1, 19), v:match("%.(%d+)Z$") or ""
        return y .. "." .. (fraction .. "000"):sub(1, 3) .. "Z"
    end
end

-- Plain text for KOReader's text widgets: valid UTF-8, no control characters,
-- no direction overrides and none of the marks TextBoxWidget reads as styling.
function records.text(v, max_chars, keep_newlines)
    if type(v) ~= "string" then return nil end
    v = util.fixUtf8(v:sub(1, max_chars * 4), "?")
    v = v:gsub("\226\128[\170-\174]", ""):gsub("\226\129[\166-\169]", ""):gsub("\239\191[\176-\179]", "")
    if keep_newlines then
        v = v:gsub("[%z\1-\8\11-\31\127]", "")
    else
        v = v:gsub("[\9\10\13]", " "):gsub("[%z\1-\31\127]", "")
    end
    local count, out = 0, {}
    for c in v:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
        count = count + 1
        if count > max_chars then break end
        out[count] = c
    end
    return table.concat(out)
end

local function number_in(v, low, high)
    if type(v) == "number" and v >= low and v <= high then return v end
end

local function choice(v, allowed, default)
    for _, a in ipairs(allowed) do
        if v == a then return v end
    end
    return default
end

function records.book(b)
    if type(b) ~= "table" or not records.uuid(b.id) then return nil end
    if b.deleted == true then return { id = b.id, deleted = true } end
    local file = b.file
    if type(file) ~= "table" or not records.sha256(file.sha256) then return nil end
    local size = number_in(file.size, 1, MAX_BOOK)
    if not size or size % 1 ~= 0 then return nil end
    local authors = {}
    if type(b.authors) == "table" then
        for i = 1, 20 do
            local a = records.text(b.authors[i], 256)
            if a and a ~= "" then authors[#authors + 1] = a end
        end
    end
    local title = records.text(b.title, 512)
    return {
        id = b.id,
        deleted = false,
        title = title and title ~= "" and title or "?",
        authors = table.concat(authors, ", "),
        year = number_in(b.year, -4000, 9999),
        language = records.text(b.language, 35),
        description = records.text(b.description, 8192, true),
        added_at = records.time(b.added_at) or "",
        cover_version = math.floor(number_in(b.cover_version, 0, 2 ^ 31) or 0),
        sha256 = file.sha256,
        size = size,
    }
end

local function xpointer(v)
    if type(v) == "string" and #v <= 1024 and v:match("^/body[%w%[%]/%.%(%)_%-:]*$") then return v end
end
records.xpointer = xpointer

function records.locator(l)
    if type(l) ~= "table" or not records.sha256(l.file_sha256) then return nil end
    local text
    if type(l.text) == "table" then
        text = {
            before = records.text(l.text.before, 64, true),
            exact = records.text(l.text.exact, 10000, true),
            after = records.text(l.text.after, 64, true),
        }
    end
    return {
        file_sha256 = l.file_sha256,
        spine_index = number_in(l.spine_index, 0, 100000),
        progression = number_in(l.progression, 0, 1),
        total_progression = number_in(l.total_progression, 0, 1),
        xpointer = xpointer(l.xpointer),
        xpointer_end = xpointer(l.xpointer_end),
        text = text,
    }
end

function records.reading(r)
    if type(r) ~= "table" or not records.uuid(r.book_id) then return nil end
    return {
        book_id = r.book_id,
        status = choice(r.status, { "not_started", "reading", "finished" }, "not_started"),
        status_at = records.time(r.status_at) or "",
        read_at = records.time(r.read_at),
        device_id = records.uuid(r.device_id),
        locator = records.locator(r.locator),
    }
end

local COLORS = { "yellow", "green", "blue", "pink", "grey" }

function records.highlight(h)
    if type(h) ~= "table" or not records.uuid(h.id) or not records.uuid(h.book_id) then return nil end
    local out = { id = h.id, book_id = h.book_id, updated_at = records.time(h.updated_at) or "" }
    if h.deleted == true then
        out.deleted = true
        return out
    end
    local body = h.highlight
    if type(body) ~= "table" then return nil end
    out.kind = choice(body.kind, { "highlight", "bookmark" })
    out.locator = records.locator(body.locator)
    if not out.kind or not out.locator then return nil end
    out.created_at = records.time(body.created_at)
    out.color = choice(body.color, COLORS, "yellow")
    out.style = choice(body.style, { "highlight", "underline" }, "highlight")
    out.note = records.text(body.note, 10000, true)
    return out
end

-- File names are built here, never taken from the server (K-7).
function records.file_name(id, title)
    assert(records.uuid(id), "bad id")
    local clean = {}
    -- Letters (of any alphabet), digits, space, dash and underscore.
    for c in tostring(title):gmatch("[%z\1-\127\194-\244][\128-\191]*") do
        if #c > 1 then
            local first = c:byte()
            -- Drop punctuation and symbol blocks; keep the scripts.
            if first >= 195 and first ~= 226 and first ~= 239 and first ~= 240 then clean[#clean + 1] = c end
        elseif c:match("^[%a%d _%-]$") then
            clean[#clean + 1] = c
        end
        if #clean >= 120 then break end
    end
    local name = table.concat(clean):gsub("%s+", " "):match("^%s*(.-)%s*$")
    -- 80 characters at most, and short enough for a FAT file name in bytes.
    local out, chars = {}, 0
    for c in name:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
        if chars >= 80 - 14 or #table.concat(out) + #c > 180 then break end
        chars = chars + 1
        out[chars] = c
    end
    name = table.concat(out):match("^(.-)%s*$")
    return id:sub(1, 8) .. "-" .. (name ~= "" and name or "book") .. ".epub"
end

return records

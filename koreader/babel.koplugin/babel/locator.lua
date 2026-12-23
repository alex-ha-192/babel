-- Our place as the server wants it, and the server's place in our book.
local position = require("babel/position")
local records = require("babel/records")

local locator = {}

local function fraction(v)
    if v ~= v or v < 0 then return 0 end
    return v > 1 and 1 or v
end

-- doc: a CreDocument. normalized: false for books opened with an old DOM
-- version, whose XPointers mean something else to the server.
function locator.at(doc, xp, sha256, normalized)
    local spine = position.spine_index(xp)
    if not spine then return nil end
    local height = doc.info and doc.info.doc_height
    local total = height and height > 0 and doc:getPosFromXPointer(xp) / height or 0
    return {
        file_sha256 = sha256,
        spine_index = spine,
        total_progression = fraction(total),
        text = position.quote(doc, xp),
        xpointer = normalized and xp or nil,
    }
end

local function squash(text)
    return (text or ""):gsub("\194\173", ""):gsub("%s+", "")
end

-- Is the text at xp the one the server means? Compares the shorter of the two.
local function same_text(a, b)
    a, b = squash(a), squash(b)
    local n = math.min(#a, #b)
    if n == 0 then return false end
    -- A very short piece could be found almost anywhere.
    if n < 8 and #a ~= #b then return false end
    return a:sub(1, n) == b:sub(1, n)
end

-- Where to go for a server locator: "xpointer", xp  or  "percent", 0..100, or nil.
function locator.target(doc, l, sha256, normalized)
    if not l then return nil end
    local xp = l.xpointer
    if normalized and xp and l.file_sha256 == sha256 and doc:isXPointerInDocument(xp) then
        local exact = l.text and l.text.exact
        if exact and same_text(position.quote(doc, xp).exact, exact) then return "xpointer", xp end
    end
    if l.total_progression then return "percent", l.total_progression * 100 end
end

local function chapter_page(doc, n)
    local xp = "/body/DocFragment[" .. n .. "]"
    if doc:isXPointerInDocument(xp) then return doc:getPageFromXPointer(xp) end
    -- A book with one chapter gives it no number.
    if n == 1 and doc:isXPointerInDocument("/body/DocFragment") then return 1 end
end

-- Where a page bookmark goes when the server has no XPointer for it, as with a
-- bookmark made on the phone without any text: the page at the same share of
-- the chapter, or failing that of the book. An XPointer, or nil.
function locator.near(doc, l)
    local pages = doc:getPageCount()
    local page
    local n = l.spine_index and math.floor(l.spine_index) + 1
    local first = l.progression and n and chapter_page(doc, n)
    if first then
        local after = chapter_page(doc, n + 1) or pages + 1
        page = math.min(first + math.floor(l.progression * (after - first) + 0.001), after - 1)
        page = math.max(page, first)
    elseif l.total_progression then
        page = math.floor(l.total_progression * pages + 0.001) + 1
    end
    if page then return doc:getPageXPointer(math.max(1, math.min(page, pages))) end
end

-- The range for a server highlight, only when its text is really there (K-13).
function locator.range(doc, l, sha256, normalized)
    if not normalized or not l or l.file_sha256 ~= sha256 then return nil end
    local pos0, pos1 = l.xpointer, l.xpointer_end
    if not pos0 or not pos1 or not doc:isXPointerInDocument(pos0) or not doc:isXPointerInDocument(pos1) then
        return nil
    end
    local text = doc:getTextFromXPointers(pos0, pos1)
    if not text or not l.text or squash(text) ~= squash(l.text.exact) or squash(text) == "" then return nil end
    return pos0, pos1, records.text(text, 10000, true)
end

return locator

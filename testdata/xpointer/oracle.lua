-- Asks KOReader's own engine where things are. Run from lib/koreader of a
-- KOReader Linux release:
--   ./luajit <repo>/testdata/xpointer/oracle.lua <repo> <cache dir> <output.json>
local repo, cachedir, output = arg[1], arg[2], arg[3]
require("setupkoenv")
package.path = repo .. "/koreader/babel.koplugin/?.lua;" .. package.path
local position = require("babel/position")
local rapidjson = require("rapidjson")

local cre = require("libs/libkoreader-cre")
cre.initCache(cachedir, 1024 * 1024 * 8, true, 40)
cre.initHyphDict("./data/hyph/")
cre.registerFont("fonts/noto/NotoSerif-Regular.ttf")
local dom_version = cre.getLatestDomVersion()

local BOOKS = { "inline.epub", "blocks.epub", "scripts.epub", "kepub.kepub.epub",
                "spine.epub", "single.epub", "long.epub" }

-- Phrases aimed at the awkward parts of each book. Every one must be found.
local TARGETS = {
    ["inline.epub"] = { "deep", { "linked", "tail" }, "Leading and trailing space", { "three", "six" },
        "fish & chips", "1 < 2 > 0", "between", "after the comments", "raw <cdata> & text", "right.",
        "line two", "line four", "After the empty paragraphs", "in a line" },
    ["blocks.epub"] = { "nested two", { "Second item", "stress" }, "Definition of the term", "More quoted words",
        "A table", "beta", "indented line", "after a blank line", "A caption under nothing",
        "A footnote of some words", "done." },
    ["scripts.epub"] = { "日本語の文章", "一个字接着一个字", "family", "combining", "שלום עולם", "הדגשה",
        "باللغة العربية", "sits in English", "Русский текст" },
    ["kepub.kepub.epub"] = { "Chapter 2", "Stressed words here" },
    ["spine.epub"] = { "Marker0", "Marker1", "Marker2", "Marker3", "Marker4", "Marker5" },
    ["single.epub"] = { "Paragraph 0:", "Paragraph 29:" },
    ["long.epub"] = { "Only number 7 differs", "Only number 11 differs" },
}

local result = { cre_dom_version = dom_version, books = {} }
local missing = false
for _, name in ipairs(BOOKS) do
    local doc = cre.newDocView(600, 800, 1)
    doc:setIntProperty("crengine.render.requested_dom_version", dom_version)
    assert(doc:loadDocument(repo .. "/testdata/xpointer/books/" .. name), name)
    doc:renderDocument()
    local height = doc:getFullHeight()
    local cases, seen = {}, {}

    local function add(kind, xp, xp_end, text)
        local key = xp .. " " .. (xp_end or "")
        local spine = position.spine_index(xp)
        if seen[key] or not spine or not text.exact:match("%S") then return end
        seen[key] = true
        cases[#cases + 1] = {
            kind = kind, spine_index = spine, xpointer = xp, xpointer_end = xp_end,
            total_progression = math.floor(doc:getPosFromXPointer(xp) / height * 100000 + 0.5) / 100000,
            text = text,
        }
    end

    -- What KOReader reports at the top of each page: real reading positions.
    local pages = doc:getPages()
    for page = 1, pages, math.max(1, math.floor(pages / 40)) do
        doc:gotoPage(page)
        local xp = doc:getXPointer()
        add("page", xp, nil, position.quote(doc, xp))
    end

    -- Word starts and ranges spread through every chapter.
    local words = {}
    local at = doc:getNextVisibleWordStart("/body/DocFragment[1]/body")
        or doc:getNextVisibleWordStart("/body/DocFragment/body")
    local previous
    while at and at ~= previous do
        words[#words + 1] = at
        previous, at = at, doc:getNextVisibleWordStart(at)
    end
    assert(#words > 50, name .. ": the engine found hardly any words")
    local stride = math.max(1, math.floor(#words / 45))
    for i = 1, #words, stride do
        add("word", words[i], nil, position.quote(doc, words[i]))
    end
    for i = 2, #words, stride * 2 do
        local last = math.min(#words, i + (i % 13))
        local finish = doc:getNextVisibleWordEnd(words[last])
        if finish and position.spine_index(finish) == position.spine_index(words[i]) then
            add("range", words[i], finish, position.range_quote(doc, words[i], finish))
        end
    end
    doc:gotoPage(1) -- the search starts from the current page
    local function find(phrase)
        local matches = doc:findText(phrase, 0, false, true, false, 3)
        if not matches or #matches == 0 then
            io.stderr:write(name, ": NOT FOUND: ", phrase, "\n")
            missing = true
        end
        return matches or {}
    end
    for _, target in ipairs(TARGETS[name] or {}) do
        -- A pair is a range from the first phrase to the second, across elements.
        local from, to = target, nil
        if type(target) == "table" then from, to = target[1], target[2] end
        local starts = find(from)
        local ends = to and find(to) or starts
        for i, m in ipairs(starts) do
            local finish = ends[to and 1 or i]
            if finish then
                add("target", m.start, finish["end"], position.range_quote(doc, m.start, finish["end"]))
            end
        end
    end
    doc:close()

    result.books[#result.books + 1] = { file = "books/" .. name, cases = cases }
end

assert(not missing, "a target phrase was not found")
local f = assert(io.open(output, "w"))
f:write(rapidjson.encode(result, { pretty = true, sort_keys = true }), "\n")
f:close()

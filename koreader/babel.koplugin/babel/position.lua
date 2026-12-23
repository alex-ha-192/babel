-- Places in a book as KOReader's engine names them (XPointers), with the text
-- found there so the server and the other devices can check them.
-- Works on a CreDocument, or the engine object underneath it.
local position = {
    CONTEXT = 64, -- code points of text kept before and after
}

-- "/body/DocFragment[3]/..." is spine item 2. A book with one item has no number.
function position.spine_index(xp)
    local n = xp:match("^/body/DocFragment%[(%d+)%]")
    if n then return tonumber(n) - 1 end
    if xp:match("^/body/DocFragment/") or xp == "/body/DocFragment" then return 0 end
    return nil
end

local function chars(text)
    local list = {}
    for c in text:gmatch("[%z\1-\127\194-\244][\128-\191]*") do list[#list + 1] = c end
    return list
end

local function first(text, n)
    local list = chars(text)
    return table.concat(list, "", 1, math.min(n, #list))
end

local function last(text, n)
    local list = chars(text)
    return table.concat(list, "", math.max(1, #list - n + 1))
end

-- The position up to n characters on (or back), without leaving the chapter.
local function step(doc, xp, method, n)
    local spine, at = position.spine_index(xp), xp
    for _ = 1, n do
        local nxt = doc[method](doc, at)
        if not nxt or nxt == at or position.spine_index(nxt) ~= spine then break end
        at = nxt
    end
    return at
end

local function between(doc, from, to)
    if from == to then return "" end
    return doc:getTextFromXPointers(from, to) or ""
end

function position.before(doc, xp)
    return last(between(doc, step(doc, xp, "getPrevVisibleChar", position.CONTEXT), xp), position.CONTEXT)
end

function position.after(doc, xp)
    return first(between(doc, xp, step(doc, xp, "getNextVisibleChar", position.CONTEXT)), position.CONTEXT)
end

-- { before, exact, after } for a reading position: exact is what follows xp.
function position.quote(doc, xp)
    local stop = step(doc, xp, "getNextVisibleChar", position.CONTEXT)
    return {
        before = position.before(doc, xp),
        exact = first(between(doc, xp, stop), position.CONTEXT),
        after = position.after(doc, stop),
    }
end

-- The same for a highlight running from pos0 to pos1.
function position.range_quote(doc, pos0, pos1)
    return {
        before = position.before(doc, pos0),
        exact = first(between(doc, pos0, pos1), 10000),
        after = position.after(doc, pos1),
    }
end

return position

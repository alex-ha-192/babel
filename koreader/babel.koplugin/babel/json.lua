-- Server data is parsed as JSON and nothing else (K-6).
local rapidjson = require("rapidjson")

local json = {
    MAX_BYTES = 4 * 1024 * 1024,
    MAX_DEPTH = 32,
}

local function too_deep(text, limit)
    local depth, pos = 0, 1
    while true do
        local at = text:find('["%[%]{}]', pos)
        if not at then return false end
        local c = text:sub(at, at)
        pos = at + 1
        if c == '"' then
            while true do
                local stop = text:find('["\\]', pos)
                if not stop then return false end -- unterminated; the parser rejects it
                if text:sub(stop, stop) == '"' then pos = stop + 1; break end
                pos = stop + 2
            end
        elseif c == "[" or c == "{" then
            depth = depth + 1
            if depth > limit then return true end
        else
            depth = depth - 1
        end
    end
end

local function drop_nulls(value)
    for k, v in pairs(value) do
        if v == rapidjson.null then
            value[k] = nil
        elseif type(v) == "table" then
            drop_nulls(v)
        end
    end
end

-- Returns a table with JSON nulls removed, or nil. The top level must be an object or array.
function json.decode(text, max_bytes)
    if type(text) ~= "string" or #text > (max_bytes or json.MAX_BYTES) then return nil end
    if text:find("%z") or too_deep(text, json.MAX_DEPTH) then return nil end
    local ok, value = pcall(rapidjson.decode, text)
    if not ok or type(value) ~= "table" then return nil end
    drop_nulls(value)
    return value
end

function json.encode(value)
    return rapidjson.encode(value)
end

-- An empty Lua table would otherwise be written as {}.
function json.array(t)
    return rapidjson.array(t or {})
end

return json

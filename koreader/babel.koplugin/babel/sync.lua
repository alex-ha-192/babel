-- What goes to the server and what to do with what comes back. No network and
-- no interface here.
local records = require("babel/records")
local json = require("babel/json")
local ids = require("babel/ids")

local sync = {
    MAX_OPS = 200,
    MAX_BODY = 900 * 1024, -- the server takes 1 MiB
    CHUNK = 40,            -- items applied per message, to keep the interface free
}

function sync.koreader_sync(store)
    return store:get("koreader_sync") ~= "0"
end

-- The waiting changes to send now, as decoded ops.
function sync.pending_ops(store)
    local ops, size = {}, 0
    if not sync.koreader_sync(store) then return ops end
    for _, row in ipairs(store:queued(sync.MAX_OPS)) do
        size = size + #row.op
        if size > sync.MAX_BODY and #ops > 0 then break end
        local op = json.decode(row.op, 1024 * 1024)
        if op then
            ops[#ops + 1] = op
        else
            store:unqueue(row.op_id)
        end
    end
    return ops
end

function sync.request(cursor, ops)
    return {
        cursor = cursor or require("rapidjson").null,
        client_now = ids.now(),
        ops = json.array(ops),
    }
end

-- Splits a reply into chunks small enough to apply without a visible pause.
-- Runs in the child process.
function sync.chunks(response)
    local chunks, chunk, count = {}, nil, sync.CHUNK
    for _, kind in ipairs({ "results", "books", "reading", "highlights" }) do
        for _, item in ipairs(type(response[kind]) == "table" and response[kind] or {}) do
            if count >= sync.CHUNK then
                chunk, count = {}, 0
                chunks[#chunks + 1] = chunk
            end
            chunk[kind] = chunk[kind] or {}
            chunk[kind][#chunk[kind] + 1] = item
            count = count + 1
        end
    end
    return chunks
end

-- Applies one chunk. Each is written at once, so nothing the reader does in the
-- meantime shares a transaction with it; applying a chunk twice does no harm,
-- and the cursor moves only when the whole reply is in.
function sync.apply(store, chunk)
    store:transaction(function()
        for _, result in ipairs(chunk.results or {}) do
            local op_id = records.uuid(result.op_id)
            if op_id then
                if result.outcome == "rejected" and result.reason == "sync_disabled" then
                    -- Kept for when the switch is back on, under a new id.
                    store:renumber(op_id, ids.uuid())
                else
                    store:unqueue(op_id)
                end
            end
        end
        for _, item in ipairs(chunk.books or {}) do
            local book = records.book(item)
            if book then store:put_book(book) end
        end
        for _, item in ipairs(chunk.reading or {}) do
            local reading = records.reading(item)
            if reading then store:put_reading(reading) end
        end
        for _, item in ipairs(chunk.highlights or {}) do
            local highlight = records.highlight(item)
            if highlight then store:put_remote(highlight) end
        end
    end)
end

-- Saves the cursor once the data it covers is in.
function sync.commit(store, cursor, settings)
    store:transaction(function()
        if type(cursor) == "string" and #cursor <= 128 then store:set("cursor", cursor) end
        if type(settings) == "table" and settings.koreader_sync ~= nil then
            store:set("koreader_sync", settings.koreader_sync == false and "0" or "1")
        end
        store:set("synced_at", ids.now())
    end)
end

-- Queueing -----------------------------------------------------------------

local function op(kind, book_id, at, fields)
    fields.op_id, fields.type, fields.book_id, fields.at = ids.uuid(), kind, book_id, at or ids.now()
    return fields
end

-- Past this, a book marked as finished stays so (the server's rule).
local FINISHED_SHARE = 0.98

function sync.queue_position(store, book_id, locator, at)
    at = at or ids.now()
    store:queue("position:" .. book_id, op("position", book_id, at, { locator = locator }))
    -- The library shows where we are straight away, with or without Wi-Fi.
    local reading = store:reading(book_id).state or { book_id = book_id, status_at = "" }
    if reading.status ~= "finished" or (locator.total_progression or 0) <= FINISHED_SHARE then
        reading.status = "reading"
    end
    reading.read_at, reading.device_id, reading.locator = at, store:get("device_id"), locator
    store:put_reading(reading)
end

function sync.queue_status(store, book_id, status)
    store:queue("status:" .. book_id, op("status", book_id, nil, { status = status }))
end

function sync.queue_highlight(store, book_id, highlight)
    store:queue("highlight:" .. highlight.id, op("highlight_put", book_id, nil, { highlight = highlight }))
end

function sync.queue_highlight_delete(store, book_id, highlight_id)
    store:queue("highlight:" .. highlight_id, op("highlight_delete", book_id, nil, { highlight_id = highlight_id }))
end

return sync

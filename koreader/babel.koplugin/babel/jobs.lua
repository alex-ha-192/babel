-- What the worker's child process does. Nothing here touches the screen, the
-- document or the database: results go back as messages.
local socket = require("socket")
local lfs = require("libs/libkoreader-lfs")
local api = require("babel/api")
local jpeg = require("babel/jpeg")
local json = require("babel/json")
local secret = require("babel/secret")
local sync = require("babel/sync")

local jobs = {
    RETRY = { 1, 2, 4 }, -- Tailscale can lag a few seconds behind Wi-Fi
    MAX_PAGES = 200,
    MAX_COVER = 1024 * 1024,
    COVER_BOUNDS = { ["kobo-list"] = { 128, 192 }, ["kobo-detail"] = { 424, 636 } }, -- contract.md
}

local function removed(status, code)
    return status == 401 and (code == "device_removed" or code == "invalid_token" or code == "unauthorized")
end

local function connected_client(config)
    local credentials = secret.load(config.secret_dir)
    if not credentials then return nil, "removed" end
    return api.new({ origin = credentials.origin, proxy = config.proxy, credentials = credentials })
end

-- Retries only failures where no request can have arrived or repeating is safe.
local function with_retry(client, fn)
    local result = { fn() }
    for _, wait in ipairs(jobs.RETRY) do
        if result[1] or result[2] ~= "network" then break end
        client:close()
        socket.sleep(wait)
        result = { fn() }
    end
    return unpack(result, 1, 4)
end

-- args: username, secret, name. The secret is used for this one request.
function jobs.connect(config, args)
    return function()
        local client, code = api.new({ origin = args.origin, proxy = config.proxy })
        if not client then return nil, code end
        local opened
        opened, code = with_retry(client, function() return client:open() end)
        if not opened then return nil, code end
        local status, data, error_code = client:json("POST", "/devices", {
            auth = false,
            body = { username = args.username, secret = args.secret, kind = "kobo",
                     name = args.name, client_version = api.VERSION },
        })
        if not status then client:close(); return nil, data end
        if status ~= 201 then client:close(); return nil, error_code or "server" end
        local token, device = data.token, data.device
        if not secret.valid_token(token) or type(device) ~= "table" or type(device.id) ~= "string" then
            client:close()
            return nil, "protocol"
        end
        local origin = client.server.origin
        if not secret.save(config.secret_dir, origin, token) then
            -- Do not leave a device on the server whose token is nowhere.
            client.token = token
            client:json("DELETE", "/devices/self")
            client:close()
            return nil, "cannot_store"
        end
        client:close()
        return { origin = origin, device_id = device.id }
    end
end

-- args: cursor (or nil), ops
function jobs.sync(config, args)
    return function(emit)
        local client, code = connected_client(config)
        if not client then return nil, code end
        local cursor, ops, restarted = args.cursor, args.ops, false
        for _ = 1, jobs.MAX_PAGES do
            local status, data, error_code, retry_after = with_retry(client, function()
                return client:json("POST", "/sync", { body = sync.request(cursor, ops), safe_to_repeat = true })
            end)
            if not status then client:close(); return nil, data end
            if removed(status, error_code) then client:close(); return nil, "removed" end
            if status == 409 and error_code == "cursor_expired" and not restarted then
                restarted, cursor = true, nil
            elseif status ~= 200 then
                client:close()
                if status == 429 or status == 502 or status == 503 or status == 504 then
                    return nil, "busy"
                end
                return nil, "server"
            else
                if type(data.cursor) ~= "string" then client:close(); return nil, "protocol" end
                for _, chunk in ipairs(sync.chunks(data)) do emit({ chunk = chunk }) end
                emit({ commit = { cursor = data.cursor, settings = data.settings } })
                cursor, ops = data.cursor, {}
                if data.more ~= true then
                    client:close()
                    return {}
                end
            end
        end
        client:close()
        return nil, "protocol"
    end
end

-- args: items = { { id, size, sha256, dest, name } }
function jobs.download(config, args)
    return function(emit)
        local client, code = connected_client(config)
        if not client then return nil, code end
        for _, item in ipairs(args.items) do
            local last = 0
            local ok, why = with_retry(client, function()
                return client:download("/books/" .. item.id .. "/file", item.dest, item.size, item.sha256,
                    function(done)
                        -- Also tells the parent this child is alive.
                        local now = socket.gettime()
                        if now - last >= 1 then last = now; emit({ progress = item.id, done = done }) end
                    end)
            end)
            if ok then
                emit({ got = item.id, sha256 = item.sha256, name = item.name })
            else
                emit({ failed = item.id, code = why })
                if why == "unauthorized" then client:close(); return nil, "removed" end
                if why == "no_space" or why == "network" or why == "tls" or why == "timeout"
                    or why == "cannot_write" then
                    client:close()
                    return nil, why
                end
            end
        end
        client:close()
        return {}
    end
end

local function write_file(path, data)
    local part = path .. ".part"
    local f = io.open(part, "wb")
    if not f then return false end
    local ok = f:write(data) ~= nil
    ok = f:close() and ok
    ok = ok and os.rename(part, path)
    if not ok then os.remove(part) end
    return ok
end

-- args: items = { { id, variant, version, dest } }. Only the server's JPEGs (K-10).
function jobs.covers(config, args)
    return function(emit)
        local client, code = connected_client(config)
        if not client then return nil, code end
        for _, item in ipairs(args.items) do
            if lfs.attributes(item.dest, "mode") ~= "file" then
                local reply, why = client:request("GET", string.format("/books/%s/cover/%s?v=%d",
                    item.id, item.variant, item.version), { max_bytes = jobs.MAX_COVER })
                if not reply then
                    if why ~= "too_large" then client:close(); return nil, why end
                elseif reply.status == 401 then
                    client:close()
                    return nil, "removed"
                elseif reply.status == 200 and jpeg.fits(reply.body, unpack(jobs.COVER_BOUNDS[item.variant]))
                    and write_file(item.dest, reply.body) then
                    emit({ cover = item.id })
                end
            end
        end
        client:close()
        return {}
    end
end

-- Tells the server to forget this device. Best effort.
function jobs.forget(config, credentials)
    return function()
        local client = api.new({ origin = credentials.origin, proxy = config.proxy, credentials = credentials })
        if not client then return {} end
        client:json("DELETE", "/devices/self")
        client:close()
        return {}
    end
end

jobs.encode = json.encode

return jobs

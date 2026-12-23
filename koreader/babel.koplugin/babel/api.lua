-- A small HTTP/1.1 client over tls.lua: keep-alive, Content-Length and chunked
-- bodies, size and time limits, no redirects (K-1, K-2, K-8, K-12).
-- Runs in the worker process. It never logs; callers get short codes.
local socket = require("socket")
local sha2 = require("ffi/sha2")
local address = require("babel/address")
local json = require("babel/json")
local fs = require("babel/fs")
local secret = require("babel/secret")
local tls = require("babel/tls")

local api = {
    PREFIX = "/api/v1",
    TIMEOUT = 30,                        -- seconds for a whole JSON exchange
    STALL = 30,                          -- seconds a download may go without a byte
    MIN_RATE = 8 * 1024,                 -- bytes per second a download must average
    MAX_DOWNLOAD = 200 * 1024 * 1024,
    KEEP_FREE = 200 * 1000 * 1000,       -- never fill the Kobo beyond this
    VERSION = "0.1.0",
}

local MAX_HEADER_BYTES = 16 * 1024
local BLOCK = 16 * 1024

local Client = {}
Client.__index = Client

-- opts.origin: address text; opts.proxy: parsed proxy or nil;
-- opts.credentials: { origin, token } from secret.load, or nil.
function api.new(opts)
    local server, code = address.parse(opts.origin)
    if not server then return nil, code end
    local token
    if opts.credentials then
        if opts.credentials.origin ~= server.origin or not secret.valid_token(opts.credentials.token) then
            return nil, "wrong_origin"
        end
        token = opts.credentials.token
    end
    return setmetatable({ server = server, proxy = opts.proxy, token = token }, Client)
end

function Client:close()
    if self.conn then self.conn:close(); self.conn = nil end
end

function Client:open()
    if self.conn then return true end
    local conn, kind = tls.connect(self.server.host, self.server.port, self.proxy)
    if not conn then return nil, kind end
    self.conn = conn
    return true
end

local function net_error(err)
    if err == "timeout" or err == "wantread" or err == "wantwrite" then return "timeout" end
    return "network"
end

local function read_line(conn, budget, deadline)
    local out = {}
    while #out < budget do
        if not tls.arm(conn, deadline) then return nil, "timeout" end
        local ch, err = conn:receive(1)
        if not ch then return nil, net_error(err) end
        if ch == "\n" then
            local size = #out + 1
            if out[#out] == "\r" then out[#out] = nil end
            return table.concat(out), nil, size
        end
        out[#out + 1] = ch
    end
    return nil, "protocol"
end

local function read_head(conn, deadline)
    local used = 0
    local function next_line()
        local line, err, size = read_line(conn, MAX_HEADER_BYTES - used, deadline)
        if line then used = used + size end
        return line, err
    end
    local line, err = next_line()
    if not line then return nil, err end
    local status = line:match("^HTTP/1%.1 (%d%d%d)")
    if not status then return nil, "protocol" end
    local head = { status = tonumber(status), headers = {} }
    while true do
        line, err = next_line()
        if not line then return nil, err end
        if line == "" then return head end
        local name, value = line:match("^([%w%-]+):[ \t]*(.-)[ \t]*$")
        if not name then return nil, "protocol" end
        name = name:lower()
        if head.headers[name] and (name == "content-length" or name == "transfer-encoding") then
            return nil, "protocol"
        end
        head.headers[name] = value
    end
end

-- Reads exactly length bytes, handing each block to sink(block).
local function read_exact(conn, length, sink, clock)
    local left = length
    while left > 0 do
        local deadline = clock()
        if not tls.arm(conn, deadline) then return nil, "timeout" end
        local want = math.min(left, BLOCK)
        local data, err, partial = conn:receive(want)
        local got = data or partial
        if got and #got > 0 then
            left = left - #got
            local ok, code = sink(got)
            if not ok then return nil, code end
        end
        if not data and (not got or #got == 0 or (err ~= "timeout" and err ~= "wantread" and left > 0)) then
            return nil, net_error(err)
        end
    end
    return true
end

-- Reads the body into sink, never more than limit bytes.
local function read_body(conn, head, method, limit, sink, clock)
    local status = head.status
    if method == "HEAD" or status == 204 or status == 304 then return true end
    local encoding = head.headers["transfer-encoding"]
    local length = head.headers["content-length"]
    if encoding then
        if encoding:lower() ~= "chunked" or length then return nil, "protocol" end
        local total = 0
        for _ = 1, 100000 do
            local line, err = read_line(conn, 1024, clock())
            if not line then return nil, err end
            local hex = line:match("^(%x+)$") or line:match("^(%x+);")
            if not hex or #hex > 8 then return nil, "protocol" end
            local size = tonumber(hex, 16)
            if size == 0 then
                for _ = 1, 32 do
                    line, err = read_line(conn, 4096, clock())
                    if not line then return nil, err end
                    if line == "" then return true end
                end
                return nil, "protocol"
            end
            total = total + size
            if total > limit then return nil, "too_large" end
            local ok, code = read_exact(conn, size, sink, clock)
            if not ok then return nil, code end
            line, err = read_line(conn, 2, clock())
            if line ~= "" then return nil, err or "protocol" end
        end
        return nil, "protocol"
    end
    -- A body that ends only when the connection closes could be cut short unnoticed.
    if not length or not length:match("^%d+$") or #length > 12 then return nil, "protocol" end
    length = tonumber(length)
    if length > limit then return nil, "too_large" end
    return read_exact(conn, length, sink, clock)
end

local function valid_path(path)
    return type(path) == "string" and path:sub(1, 1) == "/"
        and path:match("^[%w%-%._~/%?=&%%]+$") ~= nil and not path:find("..", 1, true)
end

local function build_request(self, method, path, body, auth)
    local host = self.server.host
    if self.server.port ~= 443 then host = host .. ":" .. self.server.port end
    local lines = {
        method .. " " .. api.PREFIX .. path .. " HTTP/1.1",
        "Host: " .. host,
        "User-Agent: babel-koreader/" .. api.VERSION,
        "Accept-Encoding: identity",
    }
    if auth then lines[#lines + 1] = "Authorization: Bearer " .. self.token end
    if body then
        lines[#lines + 1] = "Content-Type: application/json"
        lines[#lines + 1] = "Content-Length: " .. #body
    end
    return table.concat(lines, "\r\n") .. "\r\n\r\n" .. (body or "")
end

-- Sends one request and reads the reply's head. A kept-alive connection that the
-- server has meanwhile closed is reopened once, if repeating the request is safe.
function Client:start(method, path, body, auth, safe_to_repeat, timeout)
    if not valid_path(path) then return nil, "bad_request" end
    if auth and not self.token then return nil, "not_connected" end
    local request = build_request(self, method, path, body, auth)
    for attempt = 1, 2 do
        local reused = self.conn ~= nil
        local ok, code = self:open()
        if not ok then return nil, code end
        local deadline = socket.gettime() + timeout
        local head, err
        ok, err = tls.send_all(self.conn, request, deadline)
        if ok then head, err = read_head(self.conn, deadline)
        else err = net_error(err) end
        if head then return head, nil, deadline end
        self:close()
        if not (attempt == 1 and reused and safe_to_repeat and err == "network") then
            return nil, err
        end
    end
end

local function finish(self, head)
    local connection = (head.headers["connection"] or ""):lower()
    if connection:find("close", 1, true) then self:close() end
end

-- opts: body (table), auth (default true), max_bytes, safe_to_repeat.
-- Returns { status, headers, body } or nil and a code.
function Client:request(method, path, opts)
    opts = opts or {}
    local body = opts.body and json.encode(opts.body)
    local safe = opts.safe_to_repeat
    if safe == nil then safe = method == "GET" end
    local head, code, deadline = self:start(method, path, body, opts.auth ~= false, safe, api.TIMEOUT)
    if not head then return nil, code end
    if head.status >= 300 and head.status < 400 and head.status ~= 304 then
        self:close()
        return nil, "redirect"
    end
    if head.status < 200 then self:close(); return nil, "protocol" end
    local parts = {}
    local ok
    ok, code = read_body(self.conn, head, method, opts.max_bytes or json.MAX_BYTES,
        function(data) parts[#parts + 1] = data; return true end,
        function() return deadline end)
    if not ok then self:close(); return nil, code end
    finish(self, head)
    return { status = head.status, headers = head.headers, body = table.concat(parts) }
end

local function error_code(data)
    local code = data and type(data.error) == "table" and data.error.code
    if type(code) == "string" and #code <= 40 and code:match("^[a-z_]+$") then return code end
    return nil
end

-- JSON in, JSON out. Returns status, data, the server's error code and Retry-After,
-- or nil and a code when there was no usable reply.
function Client:json(method, path, opts)
    local reply, code = self:request(method, path, opts)
    if not reply then return nil, code end
    if reply.status == 204 then return 204, {} end
    local data = json.decode(reply.body)
    local retry = tonumber(reply.headers["retry-after"])
    if reply.status >= 400 then return reply.status, data or {}, error_code(data), retry end
    if not data then return nil, "protocol" end
    return reply.status, data
end

-- Downloads into dest by way of dest.part (K-8). size and sha256 come from the
-- catalogue. progress(done) is called as bytes arrive.
-- Returns true, or nil and a code.
function Client:download(path, dest, size, sha256, progress)
    if type(size) ~= "number" or size < 1 or size > api.MAX_DOWNLOAD or size % 1 ~= 0 then
        return nil, "too_large"
    end
    if type(sha256) ~= "string" or #sha256 ~= 64 or not sha256:match("^[0-9a-f]+$") then
        return nil, "protocol"
    end
    local dir = dest:match("^(.*)/[^/]+$") or "."
    local part = dest .. ".part"
    os.remove(part)
    local free = fs.free_space(dir)
    if not free or free - size < api.KEEP_FREE then return nil, "no_space" end

    local head, code = self:start("GET", path, nil, true, true, api.TIMEOUT)
    if not head then return nil, code end
    if head.status ~= 200 then
        self:close()
        if head.status >= 300 and head.status < 400 then return nil, "redirect" end
        if head.status == 401 then return nil, "unauthorized" end
        return nil, head.status == 404 and "not_found" or "server"
    end
    local announced = head.headers["content-length"]
    if announced and tonumber(announced) ~= size then self:close(); return nil, "wrong_size" end

    local fd = fs.create(part, tonumber("644", 8))
    if not fd then self:close(); return nil, "cannot_write" end
    local hash, done = sha2.sha256(), 0
    local started = socket.gettime()
    local function clock()
        -- No longer than STALL for the next byte, and a floor on the average rate.
        return math.min(socket.gettime() + api.STALL, started + api.STALL + size / api.MIN_RATE)
    end
    local ok
    ok, code = read_body(self.conn, head, "GET", size, function(data)
        if not fs.write(fd, data) then return nil, "cannot_write" end
        hash(data)
        done = done + #data
        if progress then progress(done) end
        return true
    end, clock)
    if ok and done ~= size then ok, code = nil, "wrong_size" end
    if ok and hash() ~= sha256 then ok, code = nil, "wrong_hash" end
    if ok and not fs.sync(fd) then ok, code = nil, "cannot_write" end
    fs.close(fd)
    if ok and not os.rename(part, dest) then ok, code = nil, "cannot_write" end
    if not ok then
        os.remove(part)
        self:close()
        return nil, code
    end
    finish(self, head)
    return true
end

return api

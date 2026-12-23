-- Runs one job at a time in a child process, so the interface never waits for
-- the network. The child must not touch the screen, UIManager, the document or
-- the database. It talks back through a pipe, one JSON object per line.
local ffi = require("ffi")
local socket = require("socket")
local ffiutil = require("ffi/util")
local json = require("babel/json")
require("ffi/posix_h")
local C = ffi.C

local Worker = {
    POLL = 0.2,      -- seconds between looks at the pipe, only while a child runs
    SLICE = 0.03,    -- longest one look may spend handling messages
    STALL = 120,     -- a child silent this long is killed
    MAX_LINE = 8 * 1024 * 1024,
}
Worker.__index = Worker

local BLOCK = 65536

-- ui: something with scheduleIn, unschedule, preventStandby and allowStandby (UIManager).
function Worker.new(ui)
    return setmetatable({ ui = ui }, Worker)
end

function Worker:busy()
    return self.pid ~= nil
end

local function child_main(job, fd)
    local function send(message)
        local line = json.encode(message) .. "\n"
        local ptr, done = ffi.cast("const char *", line), 0
        while done < #line do
            local n = tonumber(C.write(fd, ptr + done, #line - done))
            if n <= 0 then C._exit(1) end
            done = done + n
        end
    end
    local ok, value, code = pcall(job, function(message) send({ message = message }) end)
    -- The text of a Lua error can carry data from the server, so it is not passed on.
    if not ok then send({ done = true, code = "crashed" })
    elseif value == nil then send({ done = true, code = code or "failed" })
    else send({ done = true, value = value }) end
    C.close(fd)
end

-- job(emit) returns a JSON-able table, or nil and a code. It may call emit(table).
-- on_message(table) and on_done(value, code) run in the main process.
function Worker:run(job, on_message, on_done)
    if self.pid then return nil, "busy" end
    local pid, fd = ffiutil.runInSubProcess(function(_, write_fd)
        child_main(job, write_fd)
    end, true)
    if not pid then return nil, "cannot_start" end
    self.pid, self.fd = pid, fd
    self.on_message, self.on_done = on_message, on_done
    self.pending, self.chunks, self.result = {}, {}, nil
    self.buffer = ffi.new("char[?]", BLOCK)
    self.last_heard = os.time()
    self.ui:preventStandby()
    self.poll = function() self:check() end
    self.ui:scheduleIn(self.POLL, self.poll)
    return true
end

-- Moves complete lines from the pipe into self.pending, without blocking.
function Worker:read_available(deadline)
    repeat
        local available = ffiutil.getNonBlockingReadSize(self.fd) or 0
        if available <= 0 then return false end
        local n = tonumber(C.read(self.fd, self.buffer, math.min(available, BLOCK)))
        if n <= 0 then return false end
        self.last_heard = os.time()
        local data = ffi.string(self.buffer, n)
        local start = 1
        while true do
            local newline = data:find("\n", start, true)
            if not newline then break end
            self.chunks[#self.chunks + 1] = data:sub(start, newline - 1)
            self.pending[#self.pending + 1] = table.concat(self.chunks)
            self.chunks, self.chunk_bytes = {}, 0
            start = newline + 1
        end
        if start <= #data then
            self.chunks[#self.chunks + 1] = data:sub(start)
            self.chunk_bytes = (self.chunk_bytes or 0) + #data - start + 1
            if self.chunk_bytes > self.MAX_LINE then return false, "protocol" end
        end
    until socket.gettime() > deadline
    return true -- there may be more
end

function Worker:handle(line)
    local message = json.decode(line, self.MAX_LINE)
    if not message then return end
    if message.done then
        self.result = message
    elseif message.message and self.on_message then
        self.on_message(message.message)
    end
end

-- Releases everything belonging to the current child. Safe to call once per child.
function Worker:release()
    local pid = self.pid
    if not pid then return end
    if not self.reaped then
        -- The child leads its own process group, but may not have set it up yet.
        C.kill(-pid, 9)
        C.kill(pid, 9)
        ffiutil.isSubProcessDone(pid, true)
    end
    C.close(self.fd)
    self.ui:unschedule(self.poll)
    self.ui:allowStandby()
    self.pid, self.fd, self.pending, self.chunks, self.buffer = nil, nil, nil, nil, nil
    self.chunk_bytes, self.reaped = 0, nil
end

function Worker:finish(value, code)
    local on_done = self.on_done
    self:release()
    self.on_done, self.on_message, self.result = nil, nil, nil
    if on_done then on_done(value, code) end
end

function Worker:check()
    if not self.pid then return end
    local pid = self.pid
    local deadline = socket.gettime() + self.SLICE
    -- Ask before reading: once the child has gone, nothing more can arrive.
    if not self.reaped and ffiutil.isSubProcessDone(self.pid) then self.reaped = true end
    local more, err = self:read_available(deadline)
    if err then return self:finish(nil, err) end
    local count = 0
    for i = 1, #self.pending do
        if socket.gettime() > deadline then break end
        local ok = pcall(self.handle, self, self.pending[i])
        count = i
        if self.pid ~= pid then return end -- a callback stopped us
        if not ok then return self:finish(nil, "failed") end
    end
    for _ = 1, count do table.remove(self.pending, 1) end
    local drained = #self.pending == 0 and not more
    if drained and self.result then
        return self:finish(self.result.value, self.result.code)
    end
    if drained and self.reaped then return self:finish(nil, "crashed") end
    if not self.reaped and drained and os.time() - self.last_heard > self.STALL then
        return self:finish(nil, "timeout")
    end
    self.ui:scheduleIn(drained and self.POLL or 0.02, self.poll)
end

-- Kills the child without calling on_done.
function Worker:stop()
    self.on_done, self.on_message, self.result = nil, nil, nil
    self:release()
end

return Worker

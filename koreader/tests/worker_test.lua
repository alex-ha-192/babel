local t = require("harness")
local socket = require("socket")
local ffiutil = require("ffi/util")
local Worker = require("babel/worker")

-- Stands in for UIManager and measures how long each scheduled call holds it.
local function fake_ui()
    local ui = { queue = {}, standby = 0, longest = 0 }
    function ui:scheduleIn(delay, fn) self.queue[#self.queue + 1] = { at = socket.gettime() + delay, fn = fn } end
    function ui:unschedule(fn)
        for i = #self.queue, 1, -1 do if self.queue[i].fn == fn then table.remove(self.queue, i) end end
    end
    function ui:preventStandby() self.standby = self.standby + 1 end
    function ui:allowStandby() self.standby = self.standby - 1 end
    function ui:run(limit)
        local stop = socket.gettime() + (limit or 20)
        while #self.queue > 0 do
            assert(socket.gettime() < stop, "worker never finished")
            local item = table.remove(self.queue, 1)
            socket.sleep(math.max(0, item.at - socket.gettime()))
            local started = socket.gettime()
            item.fn()
            self.longest = math.max(self.longest, socket.gettime() - started)
        end
    end
    return ui
end

local function run(job, setup)
    local ui = fake_ui()
    local worker = Worker.new(ui)
    if setup then setup(worker) end
    local result = { messages = 0 }
    assert(worker:run(job,
        function() result.messages = result.messages + 1 end,
        function(value, code) result.value, result.code, result.done = value, code, true end))
    ui:run()
    t.eq(ui.standby, 0, "standby released")
    t.eq(worker:busy(), false)
    return result, ui
end

t.test("messages and a large result arrive without holding the interface", function()
    local result, ui = run(function(emit)
        for i = 1, 500 do emit({ i = i }) end
        return { text = string.rep("x", 3 * 1024 * 1024) }
    end)
    t.eq(result.messages, 500); t.eq(#result.value.text, 3 * 1024 * 1024)
    assert(ui.longest < 0.2, "a tick took " .. ui.longest)
end)

t.test("failures come back as codes, without error text", function()
    t.eq(run(function() return nil, "tls" end).code, "tls")
    local result = run(function() error("a book title") end)
    t.eq(result.code, "crashed"); t.eq(result.value, nil)
    t.eq(run(function() require("ffi").C._exit(3) end).code, "crashed")
end)

t.test("a silent child is killed", function()
    local result = run(function() ffiutil.sleep(30) return {} end, function(w) w.STALL = 1 end)
    t.eq(result.code, "timeout")
end)

t.test("one child at a time, and stop releases everything", function()
    local ui = fake_ui()
    local worker = Worker.new(ui)
    local called = false
    assert(worker:run(function() ffiutil.sleep(30) end, nil, function() called = true end))
    local ok, why = worker:run(function() end)
    t.eq(ok, nil); t.eq(why, "busy")
    local started = socket.gettime()
    worker:stop()
    assert(socket.gettime() - started < 1)
    t.eq(ui.standby, 0); t.eq(#ui.queue, 0); t.eq(called, false); t.eq(worker:busy(), false)
end)

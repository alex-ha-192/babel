local rapidjson = require("rapidjson")

local t = { passed = 0, failed = {} }

function t.setup(work)
    t.work = work
    local f = assert(io.open(work .. "/ports.json"))
    t.ports = rapidjson.decode(f:read("*a"))
    f:close()
end

function t.test(name, fn)
    local ok, err = xpcall(fn, debug.traceback)
    if ok then t.passed = t.passed + 1
    else t.failed[#t.failed + 1] = name .. "\n" .. tostring(err) end
end

function t.eq(got, want, what)
    if got ~= want then
        error(string.format("%s: expected %s, got %s", what or "value", tostring(want), tostring(got)), 2)
    end
end

function t.read(path)
    local f = io.open(path, "rb")
    if not f then return nil end
    local data = f:read("*a")
    f:close()
    return data
end

-- What a test server has received since its handshake, or "".
function t.received(server)
    return t.read(t.work .. "/" .. server .. ".log") or ""
end

function t.forget(server)
    os.remove(t.work .. "/" .. server .. ".log")
end

function t.report()
    for _, failure in ipairs(t.failed) do print("FAIL " .. failure) end
    print(string.format("%d passed, %d failed", t.passed, #t.failed))
    return #t.failed == 0
end

return t

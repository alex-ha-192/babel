-- Random identifiers and times.
local socket = require("socket")

local ids = {}

local function random_bytes(n)
    local f = assert(io.open("/dev/urandom", "rb"))
    local data = f:read(n)
    f:close()
    assert(data and #data == n)
    return data
end

function ids.uuid()
    local b = { random_bytes(16):byte(1, 16) }
    b[7] = b[7] % 16 + 64   -- version 4
    b[9] = b[9] % 64 + 128  -- variant
    return string.format("%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x", unpack(b))
end

-- UTC with milliseconds, as the API wants it.
function ids.now(at)
    at = at or socket.gettime()
    local seconds = math.floor(at)
    return os.date("!%Y-%m-%dT%H:%M:%S", seconds) .. string.format(".%03dZ", math.floor((at - seconds) * 1000))
end

return ids

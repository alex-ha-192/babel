local t = require("harness")
local socket = require("socket")
local api = require("babel/api")
local tls = require("babel/tls")

tls.CAFILE = t.work .. "/ca.pem"

local TOKEN = "bbl_" .. string.rep("A", 43)

local function client(server, proxy)
    local origin = "https://localhost:" .. t.ports[server or "good"]
    return assert(api.new({ origin = origin, proxy = proxy, credentials = { origin = origin, token = TOKEN } }))
end

t.test("requests carry the token, reuse the connection and parse JSON", function()
    t.forget("good")
    local c = client()
    local status, data = c:json("GET", "/ok")
    t.eq(status, 200); t.eq(data.ok, true); t.eq(data.n, 1); t.eq(data.nothing, nil)
    status, data = c:json("GET", "/ok")
    t.eq(data.n, 2, "same connection")
    status, data = c:json("GET", "/chunked")
    t.eq(data.n, 3, "chunked")
    c:close()
    assert(t.received("good"):find("Authorization: Bearer " .. TOKEN, 1, true))
end)

t.test("Babel also works through a proxy", function()
    local c = client("good", { host = "127.0.0.1", port = t.ports.proxy })
    local _, data = c:json("GET", "/ok")
    t.eq(data.ok, true)
    _, data = c:json("GET", "/ok")
    t.eq(data.n, 2)
    c:close()
end)

t.test("a connection the server dropped is reopened for safe requests only", function()
    local c = client()
    c:json("GET", "/then-close")
    socket.sleep(0.2)
    local status = c:json("GET", "/ok")
    t.eq(status, 200)
    c:close()
    c:json("GET", "/then-close")
    socket.sleep(0.2)
    local got, why = c:json("POST", "/ok", { body = { a = 1 } })
    t.eq(got, nil); t.eq(why, "network")
    c:close()
end)

t.test("unauthenticated requests send no token", function()
    t.forget("good")
    local c = client()
    c:json("POST", "/ok", { auth = false, body = {} })
    c:close()
    assert(not t.received("good"):find("Authorization", 1, true))
end)

t.test("the token is only used with the address that issued it", function()
    local c, why = api.new({ origin = "https://localhost:1", credentials = { origin = "https://localhost:2", token = TOKEN } })
    t.eq(c, nil); t.eq(why, "wrong_origin")
end)

t.test("K-2 redirects are not followed", function()
    t.forget("other")
    local c = client()
    local got, why = c:json("GET", "/redirect")
    t.eq(got, nil); t.eq(why, "redirect")
    socket.sleep(0.1)
    t.eq(t.received("other"), "")
end)

t.test("request paths cannot smuggle headers or leave the API", function()
    local c = client()
    for _, path in ipairs({ "/ok\r\nX: y", "/a b", "ok", "/../opds", "https://evil/" }) do
        local got, why = c:json("GET", path)
        t.eq(got, nil, path); t.eq(why, "bad_request", path)
    end
end)

t.test("error codes and Retry-After", function()
    local c = client()
    local status, _, code, retry = c:json("GET", "/removed")
    t.eq(status, 401); t.eq(code, "device_removed")
    status, _, code, retry = c:json("GET", "/busy")
    t.eq(status, 503); t.eq(code, "busy"); t.eq(retry, 7)
    c:close()
end)

t.test("K-6 K-8 broken and oversized replies are refused", function()
    for path, want in pairs({
        ["/big"] = "too_large", ["/chunked-huge"] = "too_large", ["/chunked-cut"] = "network",
        ["/no-length"] = "protocol", ["/two-lengths"] = "protocol", ["/both-framings"] = "protocol",
        ["/long-header"] = "protocol", ["/bad-json"] = "protocol",
    }) do
        local c = client()
        local got, why = c:json("GET", path)
        t.eq(got, nil, path); t.eq(why, want, path)
        c:close()
    end
end)

t.test("a server that stalls or drips is given up on", function()
    local saved = api.TIMEOUT
    api.TIMEOUT = 1
    for _, path in ipairs({ "/stall-head", "/stall-mid-head", "/stall-body", "/drip" }) do
        local c = client()
        local started = socket.gettime()
        local got, why = c:json("GET", path)
        t.eq(got, nil, path); t.eq(why, "timeout", path)
        assert(socket.gettime() - started < 3, path .. " took too long")
        c:close()
    end
    api.TIMEOUT = saved
end)

t.test("bad certificates give a TLS error and no request", function()
    t.forget("expired")
    local got, why = client("expired"):json("GET", "/ok")
    t.eq(got, nil); t.eq(why, "tls")
    t.eq(t.received("expired"), "")
end)

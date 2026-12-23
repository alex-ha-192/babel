local t = require("harness")
local socket = require("socket")
local tls = require("babel/tls")

local bundled = tls.CAFILE
local test_ca = t.work .. "/ca.pem"

local function connect(server, host, proxy_name)
    local proxy = proxy_name and { host = "127.0.0.1", port = t.ports[proxy_name] }
    local conn, kind, why = tls.connect(host or "localhost", t.ports[server], proxy)
    if conn then
        conn:send("GET /api/v1/ok HTTP/1.1\r\nHost: localhost\r\n\r\n")
        conn:receive("*l")
        conn:close()
    end
    return conn ~= nil, kind, why
end

local function refused(server, host)
    for _, proxy in ipairs({ false, "proxy" }) do
        t.forget(server)
        local ok, kind = connect(server, host, proxy or nil)
        t.eq(ok, false, server .. " accepted")
        t.eq(kind, "tls", server .. " kind")
        socket.sleep(0.1)
        t.eq(t.received(server), "", server .. " received bytes")
    end
end

t.test("K-1 KOReader's own certificate list refuses the test authority", function()
    tls.CAFILE = bundled
    refused("good")
end)

t.test("K-2 a missing certificate list refuses everything", function()
    tls.CAFILE = t.work .. "/no-such-file"
    refused("good")
end)

tls.CAFILE = test_ca

t.test("a trusted certificate connects, directly and through a proxy", function()
    for _, proxy in ipairs({ false, "proxy" }) do
        t.forget("good")
        t.eq(connect("good", "localhost", proxy or nil), true)
        socket.sleep(0.1)
        assert(t.received("good"):find("GET /api/v1/ok", 1, true))
    end
    assert(t.received("proxy-good"):find("CONNECT localhost:" .. t.ports.good, 1, true))
    t.eq(connect("capitals"), true, "capitals in the certificate")
end)

for _, server in ipairs({ "selfsigned", "expired", "future", "wrongname", "cnonly", "wildcard", "wrongca", "tls11" }) do
    t.test("K-1 refused: " .. server, function() refused(server) end)
end

t.test("wildcards cover one label under a name with a dot", function()
    local function cert(name)
        return { extensions = function() return { ["2.5.29.17"] = { dNSName = { name } } } end }
    end
    t.eq(tls.cert_matches(cert("*.tail1.ts.net"), "babel.tail1.ts.net"), true)
    t.eq(tls.cert_matches(cert("*.tail1.ts.net"), "a.babel.tail1.ts.net"), false)
    t.eq(tls.cert_matches(cert("*.tail1.ts.net"), "tail1.ts.net"), false)
    t.eq(tls.cert_matches(cert("*.net"), "babel.net"), false)
    t.eq(tls.cert_matches(cert("babel.ts.net\0.evil.com"), "babel.ts.net"), false)
end)

t.test("stalls at every step end in time", function()
    local saved = tls.TIMEOUT
    tls.TIMEOUT = 1
    for _, case in ipairs({ { "silent" }, { "good", "proxy_stall" }, { "good", "proxy_refuse" },
                            { "good", "proxy_flood" } }) do
        local started = socket.gettime()
        t.eq(connect(case[1], "localhost", case[2]), false, case[2] or case[1])
        assert(socket.gettime() - started < 3, (case[2] or case[1]) .. " took too long")
    end
    tls.TIMEOUT = saved
end)

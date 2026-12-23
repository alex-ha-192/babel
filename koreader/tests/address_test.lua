local t = require("harness")
local address = require("babel/address")

t.test("K-2 addresses are cleaned", function()
    for input, origin in pairs({
        ["babel.tail1234.ts.net"] = "https://babel.tail1234.ts.net",
        ["  https://Babel.Tail1234.TS.net./books?x=1#y "] = "https://babel.tail1234.ts.net",
        ["HTTPS://babel.ts.net:443/"] = "https://babel.ts.net",
        ["babel.ts.net:8443"] = "https://babel.ts.net:8443",
        ["localhost"] = "https://localhost",
    }) do
        local got = address.parse(input)
        t.eq(got and got.origin, origin, input)
    end
end)

t.test("K-2 http, IP addresses and odd input are refused", function()
    for input, code in pairs({
        ["http://babel.ts.net"] = "http_refused",
        ["HTTP://babel.ts.net"] = "http_refused",
        ["ftp://babel.ts.net"] = "bad_address",
        ["192.168.1.4"] = "ip_refused",
        ["https://100.64.0.1:8443/x"] = "ip_refused",
        ["127.1"] = "ip_refused",
        ["2130706433"] = "ip_refused",
        ["0x7f000001"] = "ip_refused",
        ["0x7f.0.0.0x1"] = "ip_refused",
        ["[::1]"] = "ip_refused",
        ["fd7a:115c:a1e0::1"] = "ip_refused",
        [""] = "empty",
        ["   "] = "empty",
        ["user@babel.ts.net"] = "bad_address",
        ["babel.ts.net\r\nX: y"] = "bad_address",
        ["babel ts net"] = "bad_address",
        ["babel.ts.net:0"] = "bad_address",
        ["babel.ts.net:70000"] = "bad_address",
        ["-babel.ts.net"] = "bad_address",
        ["babel..net"] = "bad_address",
        ["b\195\164bel.net"] = "bad_address",
        [string.rep("a", 300) .. ".net"] = "bad_address",
    }) do
        local got, why = address.parse(input)
        t.eq(got, nil, input)
        t.eq(why, code, input)
    end
end)

t.test("proxy setting", function()
    local p = address.parse_proxy("http://127.0.0.1:1056")
    t.eq(p.host, "127.0.0.1"); t.eq(p.port, 1056)
    t.eq(address.parse_proxy("localhost:1056/").port, 1056)
    for _, bad in ipairs({ "", "socks5://127.0.0.1:1055", "https://proxy:3128", "http://u:p@proxy:3128",
                           "http://proxy", "http://proxy:99999" }) do
        local got, why = address.parse_proxy(bad)
        t.eq(got, nil, bad); t.eq(why, "bad_proxy", bad)
    end
end)

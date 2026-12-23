-- Reference: verified TLS for socket.http, independent of KOReader's own defaults.
-- Runs on KOReader v2026.07.1 (stock ssl.https there accepts any certificate).
local socket = require("socket")
local ssl = require("ssl")

local M = { CAFILE = "data/ca-bundle.crt", TIMEOUT = 10 }

local function dns_match(host, name)
    host, name = host:lower(), name:lower()
    if name:sub(1, 2) == "*." then
        local rest = host:match("^[^.]+%.(.+)$")
        return rest ~= nil and rest:find(".", 1, true) ~= nil and rest == name:sub(3)
    end
    return host == name
end

-- Only subjectAltName dNSName counts. The common name is ignored on purpose.
function M.cert_matches(cert, host)
    local san = (cert:extensions() or {})["2.5.29.17"]
    for _, name in ipairs(san and san.dNSName or {}) do
        if dns_match(host, name) then return true end
    end
    return false
end

local function read_line(sock, budget)
    local out = {}
    while #out < budget do
        local ch, err = sock:receive(1)
        if not ch then return nil, err end
        if ch == "\n" then return (table.concat(out):gsub("\r$", "")) end
        out[#out + 1] = ch
    end
    return nil, "proxy reply too long"
end

local function open_tunnel(sock, host, port)
    local target = host .. ":" .. port
    local ok, err = sock:send("CONNECT " .. target .. " HTTP/1.1\r\nHost: " .. target .. "\r\n\r\n")
    if not ok then return nil, err end
    local status
    status, err = read_line(sock, 1024)
    if not status then return nil, err end
    if not status:match("^HTTP/1%.[01] 2%d%d") then return nil, "proxy refused the connection" end
    for _ = 1, 64 do
        local line
        line, err = read_line(sock, 4096)
        if not line then return nil, err end
        if line == "" then return true end
    end
    return nil, "proxy reply too long"
end

-- Returns a verified TLS socket, or nil and a reason. No request byte is sent before every check passes.
function M.connect(host, port, proxy)
    local sock, ok, err = socket.tcp()
    sock:settimeout(M.TIMEOUT)
    if proxy then ok, err = sock:connect(proxy.host, proxy.port)
    else ok, err = sock:connect(host, port) end
    if not ok then sock:close(); return nil, err end
    if proxy then
        ok, err = open_tunnel(sock, host, port)
        if not ok then sock:close(); return nil, err end
    end
    local tls
    tls, err = ssl.wrap(sock, {
        mode = "client", protocol = "any", cafile = M.CAFILE,
        verify = { "peer", "fail_if_no_peer_cert" },
        options = { "all", "no_sslv2", "no_sslv3", "no_tlsv1", "no_tlsv1_1" },
    })
    if not tls then sock:close(); return nil, err end
    tls:settimeout(M.TIMEOUT)
    tls:sni(host)
    ok, err = tls:dohandshake()
    if not ok then tls:close(); return nil, "tls: " .. tostring(err) end
    if not tls:getpeerverification() then tls:close(); return nil, "tls: certificate not trusted" end
    local cert = tls:getpeercertificate()
    if not cert or not M.cert_matches(cert, host) then
        tls:close(); return nil, "tls: certificate is for another server"
    end
    return tls
end

return M

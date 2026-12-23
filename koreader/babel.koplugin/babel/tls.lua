-- Verified TLS, independent of KOReader's own defaults (K-1).
-- Released KOReader (v2026.07.1) accepts any certificate in ssl.https and cannot
-- tunnel HTTPS through a proxy, so every byte Babel sends goes through here.
local socket = require("socket")
local ssl = require("ssl")

local tls = {
    CAFILE = "data/ca-bundle.crt", -- KOReader's bundle, relative to its install folder
    TIMEOUT = 10,                  -- seconds for connecting, the proxy and the handshake, each
}

local function dns_match(host, name)
    host, name = host:lower(), name:lower()
    if name:sub(1, 2) == "*." then
        local rest = host:match("^[^.]+%.(.+)$")
        return rest ~= nil and rest:find(".", 1, true) ~= nil and rest == name:sub(3)
    end
    return host == name
end

-- Only subjectAltName dNSName counts. The common name is ignored on purpose.
function tls.cert_matches(cert, host)
    local san = (cert:extensions() or {})["2.5.29.17"]
    for _, name in ipairs(san and san.dNSName or {}) do
        if dns_match(host, name) then return true end
    end
    return false
end

-- Total time allowed for the next call on the socket.
local function arm(sock, deadline)
    local left = deadline - socket.gettime()
    if left <= 0 then return false end
    sock:settimeout(left, "t")
    return true
end

local function send_all(sock, data, deadline)
    local sent = 0
    while sent < #data do
        if not arm(sock, deadline) then return nil, "timeout" end
        local last, err, partial = sock:send(data, sent + 1)
        if last then sent = last
        elseif (err == "timeout" or err == "wantwrite") and partial and partial > sent then sent = partial
        else return nil, err end
    end
    return true
end

local function read_line(sock, budget, deadline)
    local out = {}
    while #out < budget do
        if not arm(sock, deadline) then return nil, "timeout" end
        local ch, err = sock:receive(1)
        if not ch then return nil, err end
        if ch == "\n" then return (table.concat(out):gsub("\r$", "")) end
        out[#out + 1] = ch
    end
    return nil, "proxy reply too long"
end

local function open_tunnel(sock, host, port)
    local deadline = socket.gettime() + tls.TIMEOUT
    local target = host .. ":" .. port
    local ok, err = send_all(sock, "CONNECT " .. target .. " HTTP/1.1\r\nHost: " .. target .. "\r\n\r\n", deadline)
    if not ok then return nil, err end
    local status
    status, err = read_line(sock, 1024, deadline)
    if not status then return nil, err end
    if not status:match("^HTTP/1%.[01] 2%d%d") then return nil, "proxy refused the connection" end
    for _ = 1, 64 do
        local line
        line, err = read_line(sock, 4096, deadline)
        if not line then return nil, err end
        if line == "" then return true end
    end
    return nil, "proxy reply too long"
end

local function file_readable(path)
    local f = io.open(path, "rb")
    if not f then return false end
    local first = f:read(1)
    f:close()
    return first ~= nil
end

-- Returns a verified TLS socket, or nil, a kind ("network" or "tls") and a reason.
-- No request byte is sent before every check passes.
-- host must already be a checked host name (see address.lua).
function tls.connect(host, port, proxy)
    if not file_readable(tls.CAFILE) then return nil, "tls", "certificate list is missing" end
    local sock, err = socket.tcp()
    if not sock then return nil, "network", err end
    sock:settimeout(tls.TIMEOUT, "t")
    local ok
    if proxy then ok, err = sock:connect(proxy.host, proxy.port)
    else ok, err = sock:connect(host, port) end
    if not ok then sock:close(); return nil, "network", err end
    if proxy then
        ok, err = open_tunnel(sock, host, port)
        if not ok then sock:close(); return nil, "network", err end
    end
    local conn
    conn, err = ssl.wrap(sock, {
        mode = "client", protocol = "any", cafile = tls.CAFILE,
        verify = { "peer", "fail_if_no_peer_cert" },
        options = { "all", "no_sslv2", "no_sslv3", "no_tlsv1", "no_tlsv1_1" },
    })
    if not conn then sock:close(); return nil, "tls", err end
    conn:settimeout(tls.TIMEOUT, "t")
    conn:sni(host)
    ok, err = conn:dohandshake()
    if not ok then conn:close(); return nil, "tls", tostring(err) end
    if not conn:getpeerverification() then conn:close(); return nil, "tls", "certificate not trusted" end
    local cert = conn:getpeercertificate()
    if not cert or not tls.cert_matches(cert, host) then
        conn:close(); return nil, "tls", "certificate is for another server"
    end
    return conn
end

tls.send_all = send_all
tls.arm = arm

return tls

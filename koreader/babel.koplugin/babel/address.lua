-- Server and proxy addresses (K-2). Only https, only host names, never a bare IP.
local address = {}

local function valid_port(text)
    if not text:match("^%d+$") or #text > 5 then return nil end
    local port = tonumber(text)
    if port < 1 or port > 65535 then return nil end
    return port
end

-- True when every byte is allowed in a DNS name and the name cannot be read
-- as an IP address by the system resolver ("127.1", "2130706433", "0x7f.1").
function address.valid_hostname(host)
    if type(host) ~= "string" or #host == 0 or #host > 253 then return false end
    if not host:match("^[a-z0-9%.%-]+$") then return false end
    if host:sub(1, 1) == "." or host:sub(-1) == "." or host:find("..", 1, true) then return false end
    local last
    for label in host:gmatch("[^%.]+") do
        if #label > 63 or label:sub(1, 1) == "-" or label:sub(-1) == "-" then return false end
        last = label
    end
    if last:match("^%d+$") or last:match("^0x%x*$") then return false end
    return true
end

-- Returns { host, port, origin } or nil and a code:
-- "empty", "http_refused", "ip_refused" or "bad_address".
function address.parse(input)
    if type(input) ~= "string" then return nil, "empty" end
    local text = input:match("^%s*(.-)%s*$")
    if text == "" then return nil, "empty" end
    if #text > 1024 or text:find("[%z\1-\32\127-\255\\]") then return nil, "bad_address" end
    local scheme, rest = text:match("^([%a][%w+.-]*)://(.*)$")
    if scheme then
        scheme = scheme:lower()
        if scheme == "http" then return nil, "http_refused" end
        if scheme ~= "https" then return nil, "bad_address" end
    else
        rest = text
    end
    local authority = rest:match("^([^/?#]*)")
    if authority:find("@", 1, true) then return nil, "bad_address" end
    if authority:sub(1, 1) == "[" then return nil, "ip_refused" end
    local host, port_text = authority:match("^([^:]*):(.*)$")
    local port = 443
    if host then
        if host:find(":", 1, true) or port_text:find(":", 1, true) then return nil, "ip_refused" end
        port = valid_port(port_text)
        if not port then return nil, "bad_address" end
    else
        host = authority
    end
    host = host:lower():gsub("%.$", "")
    if not address.valid_hostname(host) then
        if host:match("^[%d%.]+$") or host:match("^0x[%x%.x]*$") then return nil, "ip_refused" end
        return nil, "bad_address"
    end
    local origin = "https://" .. host
    if port ~= 443 then origin = origin .. ":" .. port end
    return { host = host, port = port, origin = origin }
end

-- KOReader's http_proxy setting. Only a plain HTTP CONNECT proxy is understood.
-- Returns { host, port } or nil and "bad_proxy"; callers must not then go direct.
function address.parse_proxy(input)
    if type(input) ~= "string" then return nil, "bad_proxy" end
    local text = input:match("^%s*(.-)%s*$")
    local scheme, rest = text:match("^([%a][%w+.-]*)://(.*)$")
    if scheme then
        if scheme:lower() ~= "http" then return nil, "bad_proxy" end
    else
        rest = text
    end
    local host, port_text = rest:match("^([%w%.%-]+):(%d+)/?$")
    local port = port_text and valid_port(port_text)
    if not port then return nil, "bad_proxy" end
    return { host = host:lower(), port = port }
end

return address

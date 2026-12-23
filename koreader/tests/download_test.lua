local t = require("harness")
local lfs = require("libs/libkoreader-lfs")
local api = require("babel/api")
local tls = require("babel/tls")

tls.CAFILE = t.work .. "/ca.pem"

local size = 256 * 1200
local sha = t.read(t.work .. "/book.sha256")
local origin = "https://localhost:" .. t.ports.good
local dest = t.work .. "/book.epub"

local function get(path, want_size, want_sha)
    local c = assert(api.new({ origin = origin, credentials = { origin = origin, token = "bbl_" .. string.rep("A", 43) } }))
    local seen = 0
    local ok, why = c:download(path, dest, want_size or size, want_sha or sha, function(n) seen = n end)
    c:close()
    return ok, why, seen
end

local function absent()
    t.eq(lfs.attributes(dest, "mode"), nil, "file")
    t.eq(lfs.attributes(dest .. ".part", "mode"), nil, ".part file")
end

t.test("K-8 a good download is checked and renamed", function()
    for _, path in ipairs({ "/file/good", "/file/chunked" }) do
        os.remove(dest)
        local ok, why, seen = get(path)
        t.eq(ok, true, why); t.eq(seen, size)
        t.eq(lfs.attributes(dest, "size"), size)
        t.eq(lfs.attributes(dest .. ".part", "mode"), nil)
    end
    os.remove(dest)
end)

t.test("K-8 corrupt, short, cut and endless replies leave no file", function()
    for path, want in pairs({
        ["/file/corrupt"] = "wrong_hash", ["/file/short"] = "wrong_size", ["/file/cut"] = "network",
        ["/file/endless"] = "too_large",
    }) do
        local ok, why = get(path)
        t.eq(ok, nil, path); t.eq(why, want, path)
        absent()
    end
    local ok, why = get("/file/good", size - 1)
    t.eq(ok, nil); t.eq(why, "wrong_size")
    absent()
end)

t.test("K-8 a stalled download ends", function()
    local saved = api.STALL
    api.STALL = 1
    local ok, why = get("/file/stall")
    api.STALL = saved
    t.eq(ok, nil); t.eq(why, "timeout")
    absent()
end)

t.test("K-8 space is checked first and sizes are bounded", function()
    local saved = api.KEEP_FREE
    api.KEEP_FREE = 2 ^ 60
    local ok, why = get("/file/good")
    api.KEEP_FREE = saved
    t.eq(ok, nil); t.eq(why, "no_space")
    absent()
    ok, why = get("/file/good", api.MAX_DOWNLOAD + 1)
    t.eq(why, "too_large")
    ok, why = get("/file/good", size, "nothex")
    t.eq(why, "protocol")
end)

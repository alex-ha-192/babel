-- The device token (K-4). It is kept together with the address that issued it,
-- so editing the settings over USB cannot send the token to another server.
local lfs = require("libs/libkoreader-lfs")
local address = require("babel/address")
local fs = require("babel/fs")

local secret = {}

local KOBO_DIR = "/usr/local/babel" -- on the root filesystem, not visible over USB

function secret.default_dir()
    local Device = require("device")
    if Device:isKobo() then return KOBO_DIR end
    local DataStorage = require("datastorage")
    return DataStorage:getSettingsDir() .. "/babel-secret"
end

local function valid_token(token)
    return type(token) == "string" and #token == 47 and token:match("^bbl_[A-Za-z0-9_%-]+$") ~= nil
end
secret.valid_token = valid_token

local function prepare_dir(dir)
    local mode = lfs.symlinkattributes(dir, "mode")
    if mode == nil then fs.mkdir(dir, tonumber("700", 8)) end
    if lfs.symlinkattributes(dir, "mode") ~= "directory" then return false end
    if not fs.chmod(dir, tonumber("700", 8)) then return false end
    return lfs.attributes(dir, "permissions") == "rwx------"
end

-- Returns true, or nil and "cannot_store". There is no fallback location.
function secret.save(dir, origin, token)
    local parsed = address.parse(origin)
    if not parsed or parsed.origin ~= origin or not valid_token(token) then return nil, "cannot_store" end
    if not prepare_dir(dir) then return nil, "cannot_store" end
    local path, tmp = dir .. "/token", dir .. "/token.tmp"
    os.remove(tmp)
    local fd = fs.create(tmp, tonumber("600", 8))
    if not fd then return nil, "cannot_store" end
    local ok = fs.write(fd, origin .. "\n" .. token .. "\n") and fs.sync(fd)
    ok = fs.close(fd) and ok
    ok = ok and fs.chmod(tmp, tonumber("600", 8)) and os.rename(tmp, path)
    if not ok then
        os.remove(tmp)
        return nil, "cannot_store"
    end
    return true
end

-- Returns { origin, token } or nil.
function secret.load(dir)
    local f = io.open(dir .. "/token", "rb")
    if not f then return nil end
    local data = f:read(1024)
    f:close()
    if not data then return nil end
    local origin, token = data:match("^([^\n]+)\n([^\n]+)\n$")
    local parsed = origin and address.parse(origin)
    if not parsed or parsed.origin ~= origin or not valid_token(token) then return nil end
    return { origin = origin, token = token }
end

function secret.remove(dir)
    os.remove(dir .. "/token.tmp")
    os.remove(dir .. "/token")
    return lfs.attributes(dir .. "/token", "mode") == nil
end

return secret

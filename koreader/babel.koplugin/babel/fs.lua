-- The few file operations that need more care than Lua's io library gives.
local ffi = require("ffi")
local bit = require("bit")
require("ffi/posix_h")
local C = ffi.C

pcall(ffi.cdef, "int mkdir(const char *, unsigned int);")
pcall(ffi.cdef, "int chmod(const char *, unsigned int);")

-- Not declared by KOReader. Linux uses 0200 (octal) on ARM and x86 alike.
local O_EXCL = ffi.os == "OSX" and 0x800 or 0x80

local fs = {}

function fs.mkdir(path, mode)
    return C.mkdir(path, mode) == 0
end

function fs.chmod(path, mode)
    return C.chmod(path, mode) == 0
end

-- Creates a new file; fails if anything, including a link, is already there.
function fs.create(path, mode)
    local fd = C.open(path, bit.bor(C.O_WRONLY, C.O_CREAT, O_EXCL), ffi.cast("int", mode))
    if fd < 0 then return nil end
    return fd
end

function fs.write(fd, data)
    local ptr = ffi.cast("const char *", data)
    local done = 0
    while done < #data do
        local n = tonumber(C.write(fd, ptr + done, #data - done))
        if n <= 0 then return false end
        done = done + n
    end
    return true
end

function fs.sync(fd)
    return C.fsync(fd) == 0
end

function fs.close(fd)
    return C.close(fd) == 0
end

-- Bytes an ordinary user can still write under dir, or nil.
function fs.free_space(dir)
    local st = ffi.new("struct statvfs")
    if C.statvfs(dir, st) ~= 0 then return nil end
    return tonumber(st.f_bavail) * tonumber(st.f_frsize)
end

return fs

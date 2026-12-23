local t = require("harness")
local jpeg = require("babel/jpeg")

local function header(width, height, marker)
    local function two(n) return string.char(math.floor(n / 256), n % 256) end
    return "\255\216\255\224" .. two(4) .. "ab" .. "\255" .. string.char(marker or 0xC0) .. two(11) .. "\8"
        .. two(height) .. two(width) .. "\1\1\17\0" .. "\255\218" .. two(8) .. "\1\1\0\0\63\0" .. "\255\217"
end

t.test("K-10 a cover's claimed size is checked before it is kept", function()
    t.eq(jpeg.fits(header(128, 192), 128, 192), true)
    t.eq(jpeg.fits(header(65000, 65000), 424, 636), false)
    t.eq(jpeg.fits(header(129, 10), 128, 192), false)
    t.eq(jpeg.fits(header(10, 10, 0xC2), 128, 192), true)
    t.eq(jpeg.fits(header(0, 10), 128, 192), false)
end)

t.test("K-10 the real test covers pass and broken headers do not", function()
    local tests = debug.getinfo(1, "S").source:match("^@(.*)/")
    t.eq(jpeg.fits(t.read(tests .. "/fixtures/cover-list.jpg"), 128, 192), true)
    t.eq(jpeg.fits(t.read(tests .. "/fixtures/cover-detail.jpg"), 424, 636), true)
    t.eq(jpeg.fits(t.read(tests .. "/fixtures/cover-detail.jpg"), 128, 192), false)
    local good = header(10, 10)
    for cut = 0, 25 do t.eq(jpeg.fits(good:sub(1, cut), 128, 192), false, "cut at " .. cut) end
    -- Two sizes, where the decoder and this check might pick differently.
    local twice = good:sub(1, 8) .. good:sub(9, 21) .. good:sub(9)
    t.eq(jpeg.fits(twice, 128, 192), false)
    t.eq(jpeg.fits("\255\216\255\224garbage", 128, 192), false)
end)

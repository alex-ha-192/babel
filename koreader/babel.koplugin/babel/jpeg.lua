-- The size a JPEG claims, read from its header alone, so that an oversized
-- cover is refused before anything sets aside memory for it (K-10).
local jpeg = {}

-- Returns width, height, or nil for anything that is not a plainly laid out JPEG.
function jpeg.size(data)
    if data:sub(1, 2) ~= "\255\216" then return nil end
    local at, width, height = 3, nil, nil
    while true do
        local prefix, marker = data:byte(at, at + 1)
        if prefix ~= 255 or not marker then return nil end
        if marker == 255 then -- fill byte
            at = at + 1
        else
            local high, low = data:byte(at + 2, at + 3)
            if not low then return nil end
            local length = high * 256 + low
            if length < 2 or at + 1 + length > #data then return nil end
            if marker == 0xDA then return width, height end -- the picture itself starts
            if marker >= 0xC0 and marker <= 0xCF and marker ~= 0xC4 and marker ~= 0xC8 and marker ~= 0xCC then
                if width or length < 8 then return nil end -- a second size would be ambiguous
                local h1, h2, w1, w2 = data:byte(at + 5, at + 8)
                width, height = w1 * 256 + w2, h1 * 256 + h2
                if width == 0 or height == 0 then return nil end
            elseif marker < 0xC0 or (marker >= 0xD0 and marker <= 0xD9) then
                return nil -- no such segment belongs before the picture
            end
            at = at + 2 + length
        end
    end
end

-- True when data is a JPEG no larger than width by height.
function jpeg.fits(data, width, height)
    local w, h = jpeg.size(data)
    return w ~= nil and w <= width and h <= height
end

return jpeg

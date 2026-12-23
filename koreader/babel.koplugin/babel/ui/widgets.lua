-- Small building blocks, sized in the units of the approved mockups: a screen
-- 632 wide, so 1 unit is 2 pixels on a Libra 2.
local Blitbuffer = require("ffi/blitbuffer")
local CenterContainer = require("ui/widget/container/centercontainer")
local Device = require("device")
local Font = require("ui/font")
local FrameContainer = require("ui/widget/container/framecontainer")
local Geom = require("ui/geometry")
local GestureRange = require("ui/gesturerange")
local HorizontalGroup = require("ui/widget/horizontalgroup")
local HorizontalSpan = require("ui/widget/horizontalspan")
local IconButton = require("ui/widget/iconbutton")
local ImageWidget = require("ui/widget/imagewidget")
local InputContainer = require("ui/widget/container/inputcontainer")
local LeftContainer = require("ui/widget/container/leftcontainer")
local LineWidget = require("ui/widget/linewidget")
local TextBoxWidget = require("ui/widget/textboxwidget")
local TextWidget = require("ui/widget/textwidget")
local UIManager = require("ui/uimanager")
local VerticalGroup = require("ui/widget/verticalgroup")
local VerticalSpan = require("ui/widget/verticalspan")

local Screen = Device.screen

local W = {}

local PLUGIN_DIR = debug.getinfo(1, "S").source:match("^@(.*)/babel/ui/[^/]+$") or "plugins/babel.koplugin"

function W.u(v)
    return math.floor(v * math.min(Screen:getWidth(), Screen:getHeight()) / 632 + 0.5)
end
local u = W.u

W.grey = Blitbuffer.COLOR_DARK_GRAY

-- KOReader scales font sizes by the screen; undo that so sizes are ours.
local function face(name, size)
    local factor = Screen:scaleBySize(1000) / 1000
    return Font:getFace(name, math.floor(u(size) / factor + 0.5))
end

-- Young Serif ships with the plugin. Font looks under ./fonts, so the path is
-- given relative to that.
local title_font = PLUGIN_DIR .. "/fonts/YoungSerif-Regular.ttf"
title_font = title_font:sub(1, 1) == "/" and string.rep("../", 20) .. title_font:sub(2) or "../" .. title_font

function W.serif(size)
    return face(title_font, size) or face("tfont", size)
end

function W.sans(size, bold)
    return face(bold and "NotoSans-Bold.ttf" or "cfont", size)
end

-- One line of plain text, cut with an ellipsis (K-9: never markup).
function W.text(text, font, width, color)
    return TextWidget:new{ text = text, face = font, max_width = width, fgcolor = color }
end

function W.paragraph(text, font, width, height)
    return TextBoxWidget:new{
        text = text, face = font, width = width, height = height,
        height_adjust = height ~= nil, height_overflow_show_ellipsis = height ~= nil,
    }
end

function W.hspace(v) return HorizontalSpan:new{ width = u(v) } end
function W.vspace(v) return VerticalSpan:new{ width = u(v) } end

function W.rule(width, thickness, color)
    return LineWidget:new{ dimen = Geom:new{ w = width, h = thickness }, background = color or Blitbuffer.COLOR_BLACK }
end

-- A fixed box with its content centred, or at the left edge.
function W.box(width, height, widget, left)
    local class = left and LeftContainer or CenterContainer
    return class:new{ dimen = Geom:new{ w = width, h = height }, widget }
end

function W.icon(name, size)
    return ImageWidget:new{ file = PLUGIN_DIR .. "/icons/" .. name .. ".svg", width = u(size), height = u(size),
                            alpha = true, is_icon = true }
end

-- A KOReader built-in icon as a button. Targets are at least 60 units, 10 mm.
function W.icon_button(icon, callback, show_parent)
    local size = u(28)
    local pad = math.floor((u(60) - size) / 2)
    return IconButton:new{ icon = icon, width = size, height = size, padding = pad,
                           callback = callback, show_parent = show_parent }
end

-- Makes any widget respond to a tap.
local Tap = InputContainer:extend{ callback = nil }

function Tap:init()
    self.dimen = Geom:new{ x = 0, y = 0, w = self[1]:getSize().w, h = self[1]:getSize().h }
    self.ges_events = { TapSelect = { GestureRange:new{ ges = "tap", range = function() return self.dimen end } } }
end

function Tap:paintTo(bb, x, y)
    self.dimen.x, self.dimen.y = x, y
    self[1]:paintTo(bb, x, y)
end

function Tap:onTapSelect(_, ges)
    self.callback(ges, self.dimen)
    return true
end

function W.tap(widget, callback)
    return Tap:new{ widget, callback = callback }
end

-- A wide button, black on white or white on black.
function W.button(label, width, height, filled, callback)
    local fg = filled and Blitbuffer.COLOR_WHITE or Blitbuffer.COLOR_BLACK
    return W.tap(FrameContainer:new{
        bordersize = u(2), radius = u(10), padding = 0, margin = 0,
        color = Blitbuffer.COLOR_BLACK,
        background = filled and Blitbuffer.COLOR_BLACK or Blitbuffer.COLOR_WHITE,
        W.box(width - u(4), height - u(4), W.text(label, W.sans(22, true), width - u(24), fg)),
    }, callback)
end

-- A whole-screen page. Subclasses give build() and optionally turn(delta), back().
local Page = InputContainer:extend{ covers_fullscreen = true }

function Page:init()
    self.dimen = Geom:new{ x = 0, y = 0, w = Screen:getWidth(), h = Screen:getHeight() }
    if Device:hasKeys() then
        self.key_events = {
            Close = { { Device.input.group.Back } },
            NextPage = { { Device.input.group.PgFwd } },
            PrevPage = { { Device.input.group.PgBack } },
        }
    end
    if Device:isTouchDevice() then
        self.ges_events = { Swipe = { GestureRange:new{ ges = "swipe", range = self.dimen } } }
    end
    self:refresh(true)
end

function Page:refresh(first)
    self[1] = FrameContainer:new{
        width = self.dimen.w, height = self.dimen.h, bordersize = 0, padding = 0, margin = 0,
        background = Blitbuffer.COLOR_WHITE, self:build(),
    }
    if not first then UIManager:setDirty(self, "ui") end
end

function Page:onShow()
    UIManager:setDirty(self, "ui")
    return true
end

function Page:onNextPage() if self.turn then self:turn(1) end return true end
function Page:onPrevPage() if self.turn then self:turn(-1) end return true end

function Page:onSwipe(_, ges)
    if ges.direction == "west" then return self:onNextPage()
    elseif ges.direction == "east" then return self:onPrevPage() end
    return false
end

function Page:onClose()
    if self.back and self:back() then return true end
    UIManager:close(self, "ui")
    return true
end

function Page:onCloseWidget()
    if self.closed then self:closed() end
    UIManager:setDirty(nil, "ui")
end

-- The top bar: something on the left, a centred title, something on the right.
function W.bar(title, left, right)
    local width = Screen:getWidth()
    local side = u(120)
    return VerticalGroup:new{
        align = "left",
        HorizontalGroup:new{
            W.box(side, u(64), left or HorizontalSpan:new{ width = 0 }, true),
            W.box(width - 2 * side, u(64), W.text(title, W.serif(27), width - 2 * side)),
            W.box(side, u(64), right or HorizontalSpan:new{ width = 0 }),
        },
        W.rule(width, u(2)),
    }
end

W.Page = Page
W.VerticalGroup = VerticalGroup
W.HorizontalGroup = HorizontalGroup
W.FrameContainer = FrameContainer

return W

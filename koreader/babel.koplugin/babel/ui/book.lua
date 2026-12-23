-- One book: cover, details, and the one thing to do with it.
local _ = require("gettext")
local ImageWidget = require("ui/widget/imagewidget")
local UIManager = require("ui/uimanager")
local T = require("ffi/util").template
local W = require("babel/ui/widgets")
local u = W.u

local LANGUAGES = {
    en = _("English"), fr = _("French"), de = _("German"), es = _("Spanish"), it = _("Italian"),
    pt = _("Portuguese"), nl = _("Dutch"), sv = _("Swedish"), da = _("Danish"), nb = _("Norwegian"),
    fi = _("Finnish"), pl = _("Polish"), ru = _("Russian"), el = _("Greek"), la = _("Latin"),
    zh = _("Chinese"), ja = _("Japanese"), ko = _("Korean"), ar = _("Arabic"), he = _("Hebrew"),
}

local Book = W.Page:extend{
    name = "babel_book",
    app = nil,
    id = nil,
    read_book = nil, -- function(path)
}

function Book:init()
    self.listener = function(what)
        if what == "disconnected" then UIManager:close(self, "ui") else self:refresh() end
    end
    self.app:listen(self.listener)
    W.Page.init(self)
    local book = self.app.store:book(self.id)
    if book then self.app:request_covers({ book }, "kobo-detail") end
end

function Book:closed()
    self.app:unlisten(self.listener)
end

function Book:cover(book)
    local path = self.app:cover_path(book, "kobo-detail")
    local width, height = u(212), u(318)
    local file = path and io.open(path, "rb")
    if file then
        file:close()
        local image = ImageWidget:new{ file = path, width = width, height = height, scale_factor = 0,
                                       file_do_cache = false }
        if pcall(image.getSize, image) then return W.box(width, height, image) end
    end
    return W.FrameContainer:new{ bordersize = u(2), padding = 0, margin = 0,
        W.box(width - u(4), height - u(4), W.paragraph(book.title, W.serif(24), width - u(32))) }
end

function Book:status(book)
    local reading = self.app.store:reading(book.id).state
    local at = reading and reading.locator and reading.locator.total_progression
    if reading and reading.status == "finished" then return _("Finished"), true end
    if reading and reading.status == "reading" then
        return at and T(_("%1% read"), math.floor(at * 100 + 0.5)) or _("Reading")
    end
    return _("Not started")
end

function Book:build()
    local width = self.dimen.w
    local book = self.app.store:book(self.id)
    local back = W.icon_button("chevron.left", function() self:onClose() end, self)
    if not book then return W.VerticalGroup:new{ align = "left", W.bar("", back) } end

    local column = width - u(32) * 2 - u(212) - u(30)
    local by = book.authors
    if book.year then by = by .. (by ~= "" and ", " or "") .. tostring(book.year) end
    local status, finished = self:status(book)
    local label, action = _("Download"), function()
        self.app:request_download(book.id)
        self.app.env.wake()
        self:refresh()
    end
    local path = self.app:book_path(book)
    if path then
        label, action = _("Read"), function() self.read_book(path) end
    elseif self.app:downloading(book.id) then
        label, action = _("Downloading"), function() end
    end
    local info = W.VerticalGroup:new{
        align = "left",
        W.paragraph(book.title, W.serif(34), column, u(132)),
        W.vspace(8),
        W.paragraph(by, W.sans(22), column, u(64)),
        W.vspace(18),
        W.text(LANGUAGES[(book.language or ""):match("^%a+") or ""] or book.language or "", W.sans(20), column, W.grey),
        W.text(status, W.sans(20), column, W.grey),
        W.vspace(16),
        W.button(label, column, u(70), true, action),
    }
    local body = W.VerticalGroup:new{
        align = "left",
        W.bar(book.title, back),
        W.vspace(32),
        W.HorizontalGroup:new{ align = "top", W.hspace(32), self:cover(book), W.hspace(30), info },
        W.vspace(32),
    }
    local bottom = finished and 32 or 128
    local room = self.dimen.h - body:getSize().h - u(bottom)
    body:resetLayout() -- it remembers its size; more is added below
    body[#body + 1] = W.HorizontalGroup:new{ W.hspace(32),
        W.box(width - u(64), room, W.paragraph(book.description or "", W.sans(23), width - u(64), room), true) }
    if not finished then
        body[#body + 1] = W.vspace(32)
        body[#body + 1] = W.HorizontalGroup:new{ W.hspace(32),
            W.button(_("Mark as finished"), width - u(64), u(64), false, function()
                self.app:mark_finished(book.id)
                self:refresh()
            end) }
    end
    return body
end

return Book

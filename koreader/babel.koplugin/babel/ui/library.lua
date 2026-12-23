-- The library: one screen of rows at a time, straight from the database.
local _ = require("gettext")
local ConfirmBox = require("ui/widget/confirmbox")
local InputDialog = require("ui/widget/inputdialog")
local ImageWidget = require("ui/widget/imagewidget")
local OverlapGroup = require("ui/widget/overlapgroup")
local UIManager = require("ui/uimanager")
local T = require("ffi/util").template
local W = require("babel/ui/widgets")
local u = W.u

local ROW = 118

local Library = W.Page:extend{
    name = "babel_library",
    app = nil,
    version = nil,
    open_book = nil,  -- function(book): show its page
    read_book = nil,
    connect = nil,    -- function(): show the connect screen
    query = nil,
    page = 1,
    menu = false,
}

function Library:init()
    self.listener = function(what, arg) self:on_change(what, arg) end
    self.app:listen(self.listener)
    W.Page.init(self)
    self:fetch_covers()
end

function Library:closed()
    self.app:unlisten(self.listener)
    if self.on_closed then self.on_closed() end
end

function Library:on_change(what)
    if what == "disconnected" then
        UIManager:close(self, "ui")
        return
    end
    -- Several changes in a row redraw once.
    if self.redraw then return end
    self.redraw = function()
        self.redraw = nil
        self:refresh()
        if what == "sync_done" or what == "synced" then self:fetch_covers() end
    end
    UIManager:scheduleIn(what == "cover" and 0.5 or 0.05, self.redraw)
end

function Library:offline()
    return not self.app.env.online()
end

function Library:per_page()
    local used = u(66) * 2 + (self:notice() and u(ROW) or 0)
    return math.max(1, math.floor((self.dimen.h - used) / u(ROW)))
end

-- The line under the bar, if there is something the reader needs to know.
function Library:notice()
    if self.app:removed() then
        return "wifi_off", _("This Kobo was removed"), _("Tap to connect again"), self.connect
    elseif self:offline() then
        return "wifi_off", _("No Wi-Fi"),
            T(_("Showing the %1 books on this Kobo"), self.app.store:count_books(self.query, true))
    end
end

function Library:fetch_covers()
    local per, offset = self:per_page(), 0
    offset = (self.page - 1) * per
    self.app:request_covers(self.app.store:page(offset, per * 2, self.query, self:offline()), "kobo-list")
end

function Library:turn(delta)
    local pages = self.pages or 1
    local target = math.max(1, math.min(pages, self.page + delta))
    if target ~= self.page then
        self.page = target
        self:refresh()
        self:fetch_covers()
    end
end

function Library:back()
    if self.menu then
        self.menu = false
        self:refresh()
        return true
    elseif self.query then
        self.query, self.page = nil, 1
        self:refresh()
        return true
    end
end

function Library:cover(book)
    local path = self.app:cover_path(book, "kobo-list")
    local frame_w, frame_h = u(64), u(96)
    if path then
        local image = ImageWidget:new{ file = path, width = frame_w, height = frame_h, scale_factor = 0,
                                       file_do_cache = false }
        if io.open(path, "rb") and pcall(image.getSize, image) then
            return W.box(frame_w, frame_h, image)
        end
    end
    return W.FrameContainer:new{ bordersize = u(1), padding = 0, margin = 0,
        W.box(frame_w - 2 * u(1), frame_h - 2 * u(1), W.text(book.title:match("^[%z\1-\127\194-\244][\128-\191]*") or "",
            W.serif(30))) }
end

-- The right-hand side of a row: what a tap will find.
function Library:status(book)
    if self.app:downloading(book.id) then return W.text(_("Downloading"), W.sans(20, true)) end
    if not self.app:book_path(book) then return W.icon("download", 30) end
    local reading = self.app.store:reading(book.id).state
    if reading and reading.status == "finished" then return W.text(_("Finished"), W.sans(20, true)) end
    local at = reading and reading.locator and reading.locator.total_progression
    if at and reading.status == "reading" then
        return W.text(string.format("%d%%", math.floor(at * 100 + 0.5)), W.sans(20, true))
    end
    return W.text(_("New"), W.sans(20, true))
end

function Library:row(book)
    local width, side = self.dimen.w, u(150)
    local text_width = width - u(24) - u(64) - u(22) - side - u(24)
    local status = self:status(book)
    local row = W.HorizontalGroup:new{
        align = "center",
        W.hspace(24),
        self:cover(book),
        W.hspace(22),
        W.box(text_width, u(ROW) - u(1), W.VerticalGroup:new{
            align = "left",
            W.text(book.title, W.serif(25), text_width),
            W.vspace(4),
            W.text(book.authors, W.sans(20), text_width, W.grey),
        }, true),
        W.box(side, u(ROW) - u(1), status),
        W.hspace(24),
    }
    return W.tap(W.VerticalGroup:new{ align = "left", row, W.rule(width, u(1), W.grey) }, function(ges)
        -- The download arrow is a button of its own: one tap downloads.
        if ges.pos.x > width - side - u(24) and not self.app:book_path(book) then
            self:download(book)
        else
            self.open_book(book.id)
        end
    end)
end

function Library:download(book)
    self.app:request_download(book.id)
    self.app.env.wake()
    self:refresh()
end

function Library:sync_line()
    if not self.app:sync_all() then
        return _("Download all books, and new ones as they arrive")
    end
    if self.app.out_of_space then return _("Stopped: not enough space left") end
    local now, total, left = self.app:sync_all_progress()
    if left == 0 then return T(_("All %1 books are on this Kobo"), self.app.store:count_books(nil, true)) end
    if self:offline() or self.app.last_error then return T(_("%1 books still to get"), left) end
    return T(_("Getting %1 of %2. You can keep reading."), now, total), (now - 1) / total
end

function Library:menu_panel()
    local width = self.dimen.w
    local on = self.app:sync_all()
    local line, fraction = self:sync_line()
    local text_width = width - u(24) * 2 - u(40) - u(20) * 2 - u(34)
    local details = W.VerticalGroup:new{
        align = "left",
        W.text(_("Sync all"), W.sans(24, true), text_width),
        W.vspace(3),
        W.paragraph(line, W.sans(20), text_width),
    }
    if fraction then
        details[#details + 1] = W.vspace(10)
        details[#details + 1] = W.FrameContainer:new{ bordersize = u(2), padding = 0, margin = 0,
            W.box(text_width - u(4), u(6), W.rule(math.max(1, math.floor((text_width - u(4)) * fraction)), u(6)), true) }
    end
    local check = W.FrameContainer:new{ bordersize = u(3), radius = u(5), padding = 0, margin = 0,
        background = require("ffi/blitbuffer").COLOR_WHITE,
        W.box(u(28), u(28), on and require("ui/widget/iconwidget"):new{ icon = "check", width = u(26), height = u(26) }
            or W.hspace(0)) }
    local sync_row = W.tap(W.box(width, u(122), W.HorizontalGroup:new{
        align = "center",
        W.icon("sync", 40), W.hspace(20), W.box(text_width, u(122), details, true), W.hspace(20), check,
    }), function()
        self.app:set_sync_all(not on)
        if not on then self.app.env.wake() end
        self:refresh()
    end)
    local disconnect = W.tap(W.box(width - u(224), u(70), W.text(_("Disconnect"), W.sans(22), width - u(224)), true),
        function() self:ask_disconnect() end)
    local version = W.box(u(176), u(70), W.text("Babel " .. (self.version or ""), W.sans(18), u(176), W.grey))
    return W.FrameContainer:new{
        bordersize = 0, padding = 0, margin = 0, background = require("ffi/blitbuffer").COLOR_WHITE,
        W.VerticalGroup:new{ align = "left", sync_row, W.rule(width, u(1), W.grey),
            W.HorizontalGroup:new{ W.hspace(24), disconnect, version, W.hspace(24) }, W.rule(width, u(5)) },
    }
end

function Library:ask_disconnect()
    local function go(remove)
        self.app:disconnect(remove)
    end
    UIManager:show(ConfirmBox:new{
        text = _("Disconnect this Kobo from Babel?"),
        ok_text = _("Disconnect"),
        ok_callback = function()
            UIManager:show(ConfirmBox:new{
                text = _("Also remove the downloaded books from this Kobo?"),
                ok_text = _("Remove books"),
                cancel_text = _("Keep books"),
                ok_callback = function() go(true) end,
                cancel_callback = function() go(false) end,
            })
        end,
    })
end

function Library:search()
    local dialog
    dialog = InputDialog:new{
        title = _("Search"),
        input = self.query or "",
        buttons = { {
            { text = _("Cancel"), id = "close", callback = function() UIManager:close(dialog) end },
            { text = _("Search"), is_enter_default = true, callback = function()
                local text = dialog:getInputText():match("^%s*(.-)%s*$")
                UIManager:close(dialog)
                self.query, self.page = text ~= "" and text or nil, 1
                self:refresh()
                self:fetch_covers()
            end },
        } },
    }
    UIManager:show(dialog)
    dialog:onShowKeyboard()
end

function Library:build()
    local width = self.dimen.w
    local store, only_local = self.app.store, self:offline()
    local per = self:per_page()
    local total = store:count_books(self.query, only_local)
    self.pages = math.max(1, math.ceil(total / per))
    self.page = math.min(self.page, self.pages)

    local body = W.VerticalGroup:new{ align = "left" }
    local right = W.HorizontalGroup:new{
        W.icon_button("appbar.search", function() self:search() end, self),
        W.icon_button(self.menu and "close" or "appbar.menu", function()
            self.menu = not self.menu
            self:refresh()
        end, self),
    }
    local left = W.icon_button("chevron.left", function() self:onClose() end, self)
    body[#body + 1] = W.bar(self.query or _("Babel library"), left, right)

    local icon, head, line, action = self:notice()
    if icon then
        local notice = W.box(width, u(ROW) - u(2), W.HorizontalGroup:new{
            align = "center",
            W.hspace(24), W.icon(icon, 36), W.hspace(22),
            W.VerticalGroup:new{ align = "left", W.text(head, W.sans(24, true)), W.vspace(3),
                                 W.text(line, W.sans(20), width - u(120)) },
        }, true)
        if action then notice = W.tap(notice, action) end
        body[#body + 1] = notice
        body[#body + 1] = W.rule(width, u(2))
    end

    local rows = W.VerticalGroup:new{ align = "left" }
    for _, book in ipairs(store:page((self.page - 1) * per, per, self.query, only_local)) do
        rows[#rows + 1] = self:row(book)
    end
    if total == 0 then
        rows[#rows + 1] = W.box(width, u(ROW), W.text(self.query and _("No books found") or _("No books yet"), W.sans(22)))
    end
    local used = body:getSize().h + u(66)
    body:resetLayout() -- it remembers its size; more is added below
    body[#body + 1] = W.FrameContainer:new{ bordersize = 0, padding = 0, margin = 0,
        width = width, height = self.dimen.h - used, rows }
    body[#body + 1] = W.box(width, u(66), W.HorizontalGroup:new{
        align = "center",
        W.icon_button("chevron.left", function() self:turn(-1) end, self),
        W.hspace(24),
        W.text(T(_("Page %1 of %2"), self.page, self.pages), W.sans(20)),
        W.hspace(24),
        W.icon_button("chevron.right", function() self:turn(1) end, self),
    })

    if not self.menu then return body end
    local panel = self:menu_panel()
    panel.overlap_offset = { 0, u(66) }
    -- The panel comes first for taps, last for painting.
    local overlap = OverlapGroup:new{ dimen = self.dimen:copy(), body, panel }
    function overlap:propagateEvent(event)
        for i = #self, 1, -1 do
            if self[i]:handleEvent(event) then return true end
        end
    end
    return overlap
end

return Library

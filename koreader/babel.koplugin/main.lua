-- Babel: your library, place and highlights on this Kobo.
local DataStorage = require("datastorage")
local Device = require("device")
local NetworkMgr = require("ui/network/manager")
local UIManager = require("ui/uimanager")
local WidgetContainer = require("ui/widget/container/widgetcontainer")
local _ = require("gettext")

local address = require("babel/address")
local app_module = require("babel/app")
local reader_module = require("babel/reader")
local secret = require("babel/secret")

-- One for the whole program: it outlives the file manager and reader screens.
local shared

local function proxy()
    if not G_reader_settings:isTrue("http_proxy_enabled") then return nil end
    local setting = G_reader_settings:readSetting("http_proxy")
    if not setting or setting == "" then return nil end
    -- A proxy that cannot be used is an error, never a reason to go direct.
    return address.parse_proxy(setting) or false
end

local function when_online(fn)
    if NetworkMgr:willRerunWhenOnline(fn) then return end
    fn()
end

-- Brings Wi-Fi up only if KOReader is set to do that without asking.
local function wake()
    if Device:hasWifiToggle() and not NetworkMgr:isConnected()
        and G_reader_settings:readSetting("wifi_enable_action") == "turn_on" then
        NetworkMgr:runWhenOnline(function() if shared then shared:pump() end end)
    end
end

local function get_app()
    if not shared then
        local home = G_reader_settings:readSetting("home_dir") or Device.home_dir or DataStorage:getFullDataDir()
        shared = app_module.new({
            ui = UIManager,
            online = function() return NetworkMgr:isConnected() end,
            data_dir = DataStorage:getSettingsDir() .. "/babel",
            books_dir = home:gsub("/+$", "") .. "/Babel",
            secret_dir = secret.default_dir(),
            proxy = proxy,
            device_name = "Kobo " .. (Device.model or ""):gsub("^Kobo_", ""):sub(1, 40),
            wake = wake,
            when_online = when_online,
        })
    end
    return shared
end

-- While connected, KOReader turns Wi-Fi on by itself and restores it after
-- sleep, so nothing ever has to ask. The old settings come back on disconnect.
local function set_network_behaviour(app)
    if not Device:hasWifiToggle() or app.store:get("old_wifi") then return end
    app.store:set("old_wifi", (G_reader_settings:readSetting("wifi_enable_action") or "-") .. " "
        .. (G_reader_settings:isTrue("auto_restore_wifi") and "1" or "0"))
    G_reader_settings:saveSetting("wifi_enable_action", "turn_on")
    G_reader_settings:makeTrue("auto_restore_wifi")
end

local function restore_network_behaviour(old)
    local action, restore = tostring(old):match("^(%S+) ([01])$")
    if not action then return end
    if action == "-" then G_reader_settings:delSetting("wifi_enable_action")
    else G_reader_settings:saveSetting("wifi_enable_action", action) end
    if restore == "1" then G_reader_settings:makeTrue("auto_restore_wifi")
    else G_reader_settings:makeFalse("auto_restore_wifi") end
end

local Babel = WidgetContainer:extend{
    name = "babel",
    is_doc_only = false,
}

local function put_first(order)
    if order.tools and order.tools[1] ~= "babel" then table.insert(order.tools, 1, "babel") end
end

function Babel:init()
    put_first(require("ui/elements/filemanager_menu_order"))
    put_first(require("ui/elements/reader_menu_order"))
    self.ui.menu:registerToMainMenu(self)
end

function Babel:addToMainMenu(menu_items)
    menu_items.babel = {
        text = _("Babel library"),
        callback = function() self:show_library() end,
    }
end

function Babel:show_connect()
    local app = get_app()
    require("babel/ui/connect").show(app, app.store:get("origin"), app.store:get("username"), function()
        set_network_behaviour(app)
        self:show_library()
    end)
end

function Babel:read_book(path)
    if self.library then UIManager:close(self.library); self.library = nil end
    if self.book_page then UIManager:close(self.book_page); self.book_page = nil end
    if self.ui.document then
        -- Already open underneath: closing the screens was enough.
        if self.ui.document.file == path then return end
        self.ui:switchDocument(path)
    else
        require("apps/reader/readerui"):showReader(path)
    end
end

function Babel:show_book(id)
    self.book_page = require("babel/ui/book"):new{
        app = get_app(), id = id,
        read_book = function(path) self:read_book(path) end,
    }
    UIManager:show(self.book_page)
end

function Babel:show_library()
    local app = get_app()
    if not app:connected() and not app:removed() then return self:show_connect() end
    -- Opened from inside a book: note where we are, so the list is up to date.
    if self.book then self.book:collect() end
    if self.library then UIManager:close(self.library) end
    self.library = require("babel/ui/library"):new{
        app = app,
        version = self.version,
        open_book = function(id) self:show_book(id) end,
        connect = function()
            UIManager:close(self.library)
            self:show_connect()
        end,
    }
    local listener
    listener = function(what)
        if what == "disconnected" then
            restore_network_behaviour(app.store:get("old_wifi"))
            app.store:set("old_wifi", nil)
            app:unlisten(listener)
        end
    end
    app:listen(listener)
    self.library.on_closed = function() app:unlisten(listener) end
    UIManager:show(self.library)
    wake()
    app:request_sync()
end

-- Events. Nothing here may slow a page turn or ask a question. --------------

function Babel:onReaderReady()
    local app = get_app()
    self.book = reader_module.open(app, self.ui)
    if self.book then wake() end
end

function Babel:onPageUpdate()
    if self.book then self.book:page_turned() end
end

Babel.onPosUpdate = Babel.onPageUpdate

function Babel:onCloseDocument()
    local book = self.book
    if not book then return end
    self.book = nil
    book:close()
    local app = get_app()
    if app.store:queue_count() > 0 then wake() end
    app:request_sync()
end

function Babel:onResume()
    if not shared then return end
    if self.book then
        wake()
        self.book:wake()
    end
end

function Babel:onSuspend()
    if not shared then return end
    if self.book then self.book:collect() end
    shared:flush(3)
end

function Babel:onNetworkConnected()
    local app = get_app()
    if not app:connected() then return end
    if self.book then self.book:collect() end
    UIManager:scheduleIn(0.5, function() app:request_sync() end)
end

function Babel:onNetworkDisconnecting()
    if shared then shared:stop() end
end

-- For the tests.
Babel.get_app = get_app
Babel.reset = function()
    if shared then shared:close() end
    shared = nil
end

return Babel

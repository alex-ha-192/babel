-- Server address, username, password. Once.
local _ = require("gettext")
local InfoMessage = require("ui/widget/infomessage")
local MultiInputDialog = require("ui/widget/multiinputdialog")
local UIManager = require("ui/uimanager")

local MESSAGES = {
    empty = _("Fill in the server address."),
    http_refused = _("Babel only connects over https."),
    ip_refused = _("Use the server's name, not an IP address."),
    bad_address = _("That server address is not valid."),
    wrong_credentials = _("The username or password is not right."),
    too_many_attempts = _("Too many tries. Wait a while, then try again."),
    tls = _("The server's certificate could not be checked. Nothing was sent."),
    network = _("The server could not be reached."),
    timeout = _("The server did not answer in time."),
    cannot_store = _("This device cannot keep the sign-in safely, so it was not connected."),
    bad_proxy = _("KOReader's proxy setting is not one Babel can use."),
}

local connect = {}

-- on_connected() runs after a successful sign-in.
function connect.show(app, server, username, on_connected)
    local dialog
    local function submit()
        local fields = dialog:getFields()
        local address, user, password = fields[1], fields[2], fields[3]
        -- The box is emptied before anything else happens (K-5).
        dialog.input_fields[3]:setText("")
        UIManager:close(dialog)
        local function go()
            local wait = InfoMessage:new{ text = _("Connecting…") }
            UIManager:show(wait)
            app:connect(address, user, password, function(ok, code)
                password = nil
                UIManager:close(wait)
                if ok then
                    on_connected()
                else
                    connect.show(app, address, user, on_connected)
                    UIManager:show(InfoMessage:new{ text = MESSAGES[code] or _("Connecting did not work.") })
                end
            end)
        end
        app.env.when_online(go)
    end
    dialog = MultiInputDialog:new{
        title = _("Connect to Babel"),
        fields = {
            { description = _("Server address"), text = server or "", hint = "babel.example.ts.net" },
            { description = _("Username"), text = username or "" },
            { description = _("Password"), text = "", text_type = "password" },
        },
        buttons = { {
            { text = _("Cancel"), id = "close", callback = function() UIManager:close(dialog) end },
            { text = _("Connect"), callback = submit },
        } },
    }
    UIManager:show(dialog)
    dialog:onShowKeyboard()
end

return connect

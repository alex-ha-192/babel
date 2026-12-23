-- Usage, from the lib/koreader folder of a KOReader Linux release:
--   ./luajit xpointer_oracle.lua book.epub cachedir "phrase one" "phrase two"
local book, cachedir = arg[1], arg[2]
require("setupkoenv")
local cre=require("libs/libkoreader-cre")
cre.initCache(cachedir,1024*1024*8,true,40); cre.initHyphDict("./data/hyph/")
cre.registerFont("fonts/noto/NotoSerif-Regular.ttf")
local d=cre.newDocView(800,1000,1); local v=cre.getLatestDomVersion(); print("dom",v)
d:setIntProperty("crengine.render.requested_dom_version",v)
print("load",d:loadDocument(book)); d:renderDocument()
for i = 3, #arg do
    for _, m in ipairs(d:findText(arg[i], 0, false, true, false, 5) or {}) do
        print(arg[i], m.start, m["end"], d:getTextFromXPointers(m.start, m["end"]))
    end
end

local tests_dir, work = arg[1], arg[2]
require("setupkoenv")
package.path = tests_dir .. "/?.lua;" .. tests_dir .. "/../babel.koplugin/?.lua;" .. package.path

local t = require("harness")
t.setup(work)
for _, name in ipairs({ "address_test", "json_test", "tls_test", "api_test", "download_test",
                        "secret_test", "worker_test", "app_test", "annotations_test", "cover_test" }) do
    require(name)
end
os.exit(t.report() and 0 or 1)

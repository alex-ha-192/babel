local t = require("harness")
local json = require("babel/json")

t.test("K-6 only JSON objects and arrays are accepted", function()
    for _, bad in ipairs({ "", "return 1", "os.execute('x')", "1", '"x"', "{", '{"a":1}x', "{a=1}" }) do
        t.eq(json.decode(bad), nil, bad)
    end
    t.eq(json.decode('{"title":"\\"]]os.execute(\\"x\\")--"}').title, '"]]os.execute("x")--')
end)

t.test("nulls are removed at every level", function()
    local v = json.decode('{"a":null,"b":{"c":null,"d":1}}')
    t.eq(v.a, nil); t.eq(v.b.c, nil); t.eq(v.b.d, 1)
end)

t.test("K-6 size and depth limits", function()
    t.eq(json.decode('{"a":"' .. string.rep("x", json.MAX_BYTES) .. '"}'), nil)
    t.eq(json.decode(string.rep("[", 100000) .. string.rep("]", 100000)), nil)
    -- Brackets inside strings do not count.
    assert(json.decode('{"a":"' .. string.rep("[", 100) .. '\\"{{"}'))
end)

t.test("empty arrays are written as arrays", function()
    t.eq(json.encode({ ops = json.array() }), '{"ops":[]}')
end)

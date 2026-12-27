-- Read the one-time local URL on stdin. Never put it in a command argument.
-- The caller must confirm that the app runner answers first. This module
-- returns no error for a missing service, so success here proves nothing.
local id = "org.pixelcompanion.desk"
local function open()
    local address = io.read("*l")
    local key = address and address:match("^http://127%.0%.0%.1:8788/#([a-f0-9]+)$")
    if not key or #key ~= 48 then return false end
    local client = require("liblipclua").init("org.pixelcompanion.launcher")
    if not client then return false end
    -- The app runner expects "sequence:app URI".
    local ok, result = pcall(function()
        return client:set_string_property(id, "go", "2:app://" .. id .. "?launch=" .. key)
    end)
    client:close()
    return ok and result ~= false
end
local ok, opened = pcall(open)
if not ok or not opened then os.exit(1) end

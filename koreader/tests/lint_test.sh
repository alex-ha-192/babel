#!/bin/sh
# lint.sh must pass the plugin and catch each of these.
set -u
tests=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
"$tests/lint.sh" || { echo "the plugin itself fails the lint" >&2; exit 1; }
failed=0
while IFS= read -r line; do
    printf '%s\n' "$line" > "$work/planted.lua"
    if "$tests/lint.sh" "$work" >/dev/null 2>&1; then
        echo "not caught: $line" >&2
        failed=1
    fi
done <<'PLANTED'
local s = require("socket").tcp()
local socket = require("socket") local s = socket.tcp()
socket.connect("example.com", 80)
local net = socket
local name = "socket.http" local http = require(name)
local http = require("socket.http")
local http = require 'ssl.https'
local r = require
local ok, m = pcall(require, "socket.http")
local ssl = require("ssl")
ffi.C.system("reboot")
C.popen("ls", "r")
C["system"]("x")
ffi.C["execv"]("x", nil)
local lib = ffi.load("c")
_G.loadstring("return 1")()
loadstring("x")
local f = load (data)
dofile(path)
local run = loadstring
os.execute("x")
os["execute"]("x")
ffiutil.execute("x")
local S = require("luasettings")
PLANTED
[ "$failed" = 0 ] && echo "lint catches all planted calls"
exit $failed

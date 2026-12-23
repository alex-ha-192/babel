#!/bin/sh
# Things the plugin must never do (K-1, K-6, K-7, K-11). Fails if it finds any.
#   lint.sh [plugin folder]
# It reads text, so it catches slips, not someone set on hiding a call.
set -u
plugin=$(cd "${1:-$(dirname "$0")/../babel.koplugin}" && pwd)
bad=0

# Every match of $1 is an error, except in files whose path ends in $3.
forbid() {
    found=$(grep -rnE --include='*.lua' -e "$1" "$plugin")
    if [ -n "${3:-}" ]; then found=$(printf '%s\n' "$found" | grep -vE "/($3):"); fi
    if [ -n "$found" ]; then
        printf '%s\nforbidden: %s\n' "$found" "$2" >&2
        bad=1
    fi
}

# Only these modules, and only by name written out. A new one is added here.
allowed='babel/[a-z/_]+|apps/reader/readerui|bit|datastorage|device|ffi|ffi/blitbuffer|ffi/posix_h|ffi/sha2|ffi/utf8proc|ffi/util|gettext|libs/libkoreader-lfs|logger|lua-ljsqlite3/init|rapidjson|socket|ssl|ui/[a-z/_]+|util'
uses=$(grep -rnowE --include='*.lua' -e 'require(\("[^"]*"\))?' "$plugin")
odd=$(printf '%s\n' "$uses" | grep -vE ":require\(\"($allowed)\"\)$")
if [ -n "$odd" ]; then
    printf '%s\nforbidden: a module that is not on the list, or a name that is not written out (K-1)\n' "$odd" >&2
    bad=1
fi

# Sockets and TLS belong to babel/tls.lua. Elsewhere, socket is only a clock.
forbid 'require\("ssl"\)' "TLS outside babel/tls.lua (K-1)" "babel/tls\.lua"
forbid 'socket(\.|\[)[[:space:]]*([^gs]|g[^e]|s[^l])|require\("socket"\)[[:space:]]*(\.[^g]|\[|:)' \
    "network use of socket outside babel/tls.lua (K-1)" "babel/tls\.lua"
forbid '=[[:space:]]*socket([^._[:alnum:]]|$)|[(,{][[:space:]]*socket[[:space:]]*[),}]' \
    "passing the socket module around (K-1)" "babel/tls\.lua"
forbid 'ui/network/(http|socket)|ui/(otamanager|trapper)|httpclient' "KOReader's own network code (K-1)"

forbid '(^|[^.:_[:alnum:]])(load|loadstring|loadfile|dofile)[[:space:]]*[("'"'"'{[]|[=(,][[:space:]]*(load|loadstring|loadfile|dofile)[[:space:]]*([),]|$)' \
    "running text as code (K-6, K-11)"
forbid '(_G|package)[[:space:]]*[.[]|getfenv|setfenv|rawget' "reaching globals the long way round (K-6)"
forbid 'LuaSettings|luadata|ui/persist' "settings files made of Lua code (K-6)"
forbid '(os|io)[[:space:]]*\[|os\.execute|io\.popen|\.execute[[:space:]]*\(' "shell commands (K-7)"
forbid 'C(\.|\[[[:space:]]*["'"'"'])(system|popen|exec[a-z]*|posix_spawn[a-z_]*|fork|dlopen)([^_[:alnum:]]|$)|C\[[^]]*\]|ffi\.load' \
    "starting programs or loading libraries through ffi (K-7)"
exit $bad

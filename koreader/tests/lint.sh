#!/bin/sh
# Things the plugin must never do (K-1, K-6, K-11). Fails if it finds any.
set -u
plugin=$(cd "$(dirname "$0")/../babel.koplugin" && pwd)
bad=0
forbid() {
    if grep -rnE --include='*.lua' -e "$1" "$plugin"; then
        echo "forbidden: $2" >&2
        bad=1
    fi
}
forbid "require\(?[[:space:]]*[\"'](ssl\.https|socket\.http|httpasync|httpclient|socketutil|httpasyncclient)[\"']" \
    "network code other than babel/tls.lua (K-1)"
forbid "(^|[^.:_[:alnum:]])(load|loadstring|loadfile|dofile)[[:space:]]*[\(\"'\[]" "running text as code (K-6, K-11)"
forbid "LuaSettings|luadata|require\([\"']persist[\"']\)" "settings files made of Lua code (K-6)"
forbid "os\.execute|io\.popen" "shell commands (K-7)"
if grep -rn --include='*.lua' -e "ssl\.wrap" "$plugin" | grep -v "/babel/tls\.lua:"; then
    echo "forbidden: TLS outside babel/tls.lua (K-1)" >&2
    bad=1
fi
exit $bad

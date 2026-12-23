#!/bin/sh
# Asks for the Tailscale auth key and saves it where only root can read it.
# Usage, from the deploy folder: sudo sh setkey.sh
set -eu
cd "$(dirname "$0")"
test "$(id -u)" = 0 || { echo "Run it with sudo: sudo sh setkey.sh" >&2; exit 1; }

printf 'Paste the Tailscale auth key and press Enter. It will not show as you paste.\nKey: '
trap 'stty echo 2>/dev/null || true' EXIT
stty -echo 2>/dev/null || true
read -r key
stty echo 2>/dev/null || true
echo

case $key in
tskey-auth-*) ;;
*) echo "That is not an auth key: it should start with tskey-auth-. Nothing was saved." >&2; exit 1 ;;
esac

umask 077
mkdir -p secrets
rm -f secrets/ts_authkey
printf '%s\n' "$key" >secrets/ts_authkey
echo "Saved."

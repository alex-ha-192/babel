#!/bin/sh
# Runs every fuzz target for the given time each (B-6). Usage: scripts/fuzz.sh 60s
set -eu
t=${1:?usage: fuzz.sh DURATION}
cd "$(dirname "$0")/../server"
for pkg in $(go list ./...); do
	for f in $(go test -list '^Fuzz' "$pkg" | grep '^Fuzz' || true); do
		echo "== $pkg $f"
		go test -run '^$' -fuzz "^$f\$" -fuzztime "$t" "$pkg"
	done
done

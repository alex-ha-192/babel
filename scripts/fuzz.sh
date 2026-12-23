#!/bin/sh
# Runs every fuzz target for the given time each (B-6). Usage: scripts/fuzz.sh 60s
set -eu
t=${1:?usage: fuzz.sh DURATION}
cd "$(dirname "$0")/../server"
for pkg in $(go list ./...); do
	# Listing fails on its own line, so a package that doesn't compile stops us.
	list=$(go test -list '^Fuzz' "$pkg")
	for f in $(printf '%s\n' "$list" | grep '^Fuzz' || true); do
		echo "== $pkg $f"
		go test -run '^$' -fuzz "^$f\$" -fuzztime "$t" "$pkg"
	done
done

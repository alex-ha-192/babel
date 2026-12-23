#!/bin/sh
# Builds the image and checks what S-1 and S-28 promise about it and about the
# files beside this script. CI runs it; it needs Docker.
set -eu
cd "$(dirname "$0")"

fail() { echo "FAIL: $*" >&2; exit 1; }

# Nothing may open Babel to more than the tailnet.
grep -Eq '^\s*ports:' compose.yaml && fail "compose.yaml publishes a port"
grep -q 'docker.sock' compose.yaml && fail "compose.yaml mounts the Docker socket"
grep -qi 'funnel' serve/serve.json && fail "serve.json mentions Funnel"

image=babel:check
docker build -q -t "$image" ../server >/dev/null

test "$(docker image inspect -f '{{.Config.User}}' "$image")" = 10001:10001 || fail "the image runs as another user"
docker run --rm --entrypoint /bin/sh "$image" -c true 2>/dev/null && fail "the image has a shell"
docker run --rm -e BABEL_LISTEN=0.0.0.0:8080 "$image" 2>/dev/null && fail "plain HTTP was offered to other machines"

work=$(mktemp -d)
cleanup() {
	docker rm -f babel-check >/dev/null 2>&1 || true
	rm -rf "$work" 2>/dev/null || true
}
trap cleanup EXIT
mkdir "$work/data" "$work/books"
chmod 0777 "$work/data" "$work/books"
docker run -d --name babel-check --read-only --cap-drop ALL --security-opt no-new-privileges \
	--memory 512m --pids-limit 128 --tmpfs /tmp:size=64m,noexec,nosuid,nodev \
	-e BABEL_METADATA=off -v "$work/data:/data" -v "$work/books:/books" "$image" >/dev/null
n=0
until docker exec babel-check /babel healthcheck >/dev/null 2>&1; do
	n=$((n + 1))
	test "$n" -lt 30 || { docker logs babel-check; fail "the server did not become healthy"; }
	sleep 1
done
echo "deploy checks passed"

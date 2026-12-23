# Server, web page and deployment

Read `security.md` and `contract.md` first. Folder: `/server`, plus `/deploy`, `/testdata` and the repository skeleton.

## Shape

Go 1.27, module `babel`. Direct dependencies allowed: `modernc.org/sqlite`, `golang.org/x/crypto` (argon2), `golang.org/x/image` (WebP, scaling), `golang.org/x/text` (NFC), `golang.org/x/sync`. Routing is `net/http.ServeMux`. Anything else needs a reason.

```
server/cmd/babel        serve, healthcheck, reset-password, serve --dev
server/internal/auth    passwords, sessions, devices, codes, limiter, route table
server/internal/epub    zip checks, OPF, plain text, covers
server/internal/locate  XPointer and quote conversion (pure functions, no I/O)
server/internal/library files on disk, scanning, trash
server/internal/meta    Open Library, Google Books, guarded HTTP client
server/internal/syncer  ops, clocks, cursor
server/internal/store   SQL, migrations
server/internal/web     embedded page, headers
server/internal/opds
testdata/contract  golden requests and responses shared by all three builders
testdata/hostile   generated bad books
testdata/xpointer  cases from the KOReader builder
```

`reset-password` runs inside the container (`docker compose exec babel /babel reset-password`), reads the new password from standard input, and ends all web sessions.

SQLite: WAL, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=FULL`, `trusted_schema=OFF`, one writer connection and a small read pool. `/data` is on local storage, never a network share.

Tables: `owner`, `sessions`, `devices`, `device_codes`, `books`, `files`, `reading`, `highlights`, `history`, `ops`, `settings`, `audit`, `changes` (one row per changed object, holding its latest sequence number, which is what the cursor reads).

## Stages

**S0. Shared start.** Repository skeleton, `docs/plan/`, licence file only once Alex has agreed, CI for Go with B-1 to B-6, golden files covering every operation and every error a client must handle, the hostile book generator. Done when CI is green and golden files validate against `openapi.yaml`.

**S1. Sign-in and devices.** Setup, sessions, devices, codes, limiter, route table, audit, headers. Covers S-1 to S-12, S-20, S-23, S-25, S-26.

**S2. Import.** Upload, checks, OPF reading, saving to `/books/<Author>/<Title>.epub`, duplicate check by hash, scanning `/books` at start and every 5 minutes (size and time first, hash only what changed), trash. Uploads are moved into place with a rename; across file systems, copy, sync, then rename. Covers S-13 to S-15, S-17, S-21, S-22, S-27. A book is ready to download as soon as it passes the checks; metadata comes later.

**S3. Metadata and covers.** Order: the file's own details, then Open Library by ISBN, then by title and author. Accept an automatic match only when the cleaned title is equal and an author's surname matches; otherwise keep the file's details. The file's own cover wins if it is at least 600 pixels high, else use the found one, else draw one. Edits by the owner are never overwritten. At most 1 request per second. The User-Agent is `Babel/<version>`; Open Library allows 3 per second to apps that give a contact address, so `BABEL_CONTACT` can hold one, and it is empty by default. Never send Alex's address without being told to. Covers S-16, S-18, S-19.

**S4. Sync and positions.** As in `contract.md`. `locate` is pure and fuzzed. Every case in `testdata/xpointer` is right or `approximate`. Property test: random ops from two devices in any order, with repeats and clock errors, always end in the same state.

**S5. Web page.** One page plus sign-in and first-run forms and two dialogs, following the mint mockups in light and dark, chosen by the computer's setting. Drop a file or folder anywhere; upload one at a time with progress; refuse other file types with a short message naming EPUB and KEPUB. While any book is `finding_details`, ask again every 2 s, else stop. Young Serif and Work Sans are embedded. Works by keyboard and screen reader. Covers S-9 to S-12 in a real browser with Playwright, including a hostile title and a check that no request leaves the origin.

**S6. OPDS and exports.** OPDS 1.2: root, recent, all, search, download, cover. Off by default. Its password is 24 random characters, stored as SHA-256, compared in constant time. It can only read. Test with KOReader's own OPDS plugin.

**S7. Deployment.** Files below, a setup guide written for Alex, and J7. Covers S-1, S-24, S-28.

## Speed targets

Measured on 2 cores and 512 MB with 2,000 books.

| What | Target |
|---|---|
| Empty sync | under 20 ms at the server, response under 1 KB |
| First sync of 2,000 books | under 1.5 s, under 1.5 MB |
| Position op with conversion, chapter already cached / not cached | under 10 ms / under 150 ms |
| Import of a 5 MB book, without metadata | under 2 s |
| Memory at rest | under 60 MB |

## Deployment

`deploy/compose.yaml`, to be tested by the builder. Image digests are filled in at build time.

```yaml
services:
  tailscale:
    image: tailscale/tailscale@sha256:...
    hostname: babel              # public in certificate logs, keep it neutral
    environment:
      TS_AUTHKEY: file:/run/secrets/ts_authkey
      TS_STATE_DIR: /var/lib/tailscale
      TS_USERSPACE: "true"
      TS_EXTRA_ARGS: --advertise-tags=tag:babel
      TS_SERVE_CONFIG: /config/serve.json
    secrets: [ts_authkey]
    volumes:
      - tailscale:/var/lib/tailscale
      - ./serve:/config:ro
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    restart: unless-stopped
  babel:
    image: ghcr.io/alex-ha-192/babel@sha256:...
    network_mode: service:tailscale
    environment:
      BABEL_LISTEN: 127.0.0.1:8080
    volumes:
      - ./data:/data
      - ./books:/books
    user: "10001:10001"
    read_only: true
    tmpfs: ["/tmp:size=64m,noexec,nosuid,nodev"]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    mem_limit: 512m
    pids_limit: 128
    healthcheck: {test: ["CMD", "/babel", "healthcheck"], interval: 60s}
    depends_on: [tailscale]
    restart: unless-stopped
secrets:
  ts_authkey: {file: ./secrets/ts_authkey}
volumes:
  tailscale:
```

No `ports:` anywhere. `serve.json` proxies 443 to `http://127.0.0.1:8080` and must not contain `AllowFunnel`; the setup guide has a check for that. Use a one-time, tagged auth key and delete the file after the first start.

Image: multi-stage build, `CGO_ENABLED=0`, `-trimpath`, final stage distroless static, non-root, pinned by digest.

Suggested Tailscale rules, for Alex to merge into his existing policy, because a policy replaces the whole tailnet's rules:

```json
{
  "tagOwners": {"tag:babel": ["autogroup:admin"], "tag:kobo": ["autogroup:admin"]},
  "grants": [
    {"src": ["autogroup:member"], "dst": ["tag:babel"], "ip": ["tcp:443"]},
    {"src": ["tag:kobo"], "dst": ["tag:babel"], "ip": ["tcp:443"]}
  ]
}
```

These only limit anything once the default "allow all" rule is gone. With them, a stolen Kobo reaches Babel's sign-in and nothing else, and Babel can't start connections to any machine.

On Proxmox, run Docker in a small virtual machine rather than an LXC container: a break-out then meets a second wall. Back up `/data` and `/books`. The backup holds password hashes and highlights, so encrypt it.

Babel's own network guard (S-18) refuses home addresses. As a second wall, have the Proxmox firewall block the virtual machine from the home network, apart from DNS and the router.

## Local development

`babel serve --dev` listens on loopback with HTTPS, using a throwaway certificate authority it creates in the data folder, and fills the library with public-domain test books. Clients never get a plain HTTP mode. The Android debug build trusts that authority through `debug-overrides` in the network rules; the plugin's tests pass its file to `tls.lua`. Neither exists in a release build.

# Architecture

Babel has three parts: a server with one web page, an Android app and a KOReader plugin. They share one [contract](contract.md), and the exact requests and responses are in [openapi.yaml](openapi.yaml).

```
 browser ──┐
 phone   ──┼── tailnet, HTTPS ── tailscale container ── loopback ── babel container ── data/, books/
 Kobo    ──┘
```

`tailscale serve` ends TLS with a real certificate. Babel listens only on loopback inside that container's network, so nothing else can reach the unencrypted port, not even other containers. No port is published.

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Server language | Go | One static binary. Zip, XML and image parsing is memory-safe, which matters because books are untrusted |
| Database | SQLite through `modernc.org/sqlite`, WAL mode | No second container, no C code |
| Web page | HTML, CSS and plain JavaScript inside the binary, with no framework | One screen does not need a build chain, and there is nothing to compromise in one |
| Accounts | One owner | Keeps sign-in and permissions small enough to check completely |
| Who converts positions | Only the server | One implementation, and no parsing work on the Kobo |
| Files | Every device gets the original uploaded file | Positions and checksums stay comparable |
| Android reader | Readium, with our own hardening | Mature pagination, fonts and highlights |
| Kobo networking | Our own certificate check, never KOReader's | KOReader v2026.07.1 accepts any certificate and can't send HTTPS through a proxy |
| Book details | Open Library, and Google Books only with a key | Open Library needs no key |
| KOReader's own "Progress sync" protocol | Not supported | Its login sends an MD5 of the password |

Left out on purpose: audiobooks, comics, PDF, statistics, reading in the browser, and the plugin updating itself.

## The server

| Folder | Contents |
|---|---|
| `server/cmd/babel` | `serve`, `healthcheck`, `reset-password`, and the `--dev` mode |
| `server/cmd/genhostile` | Makes the bad books in `testdata/hostile` |
| `server/internal/api` | Routes, scopes, headers, OPDS and exports |
| `server/internal/auth` | Passwords, sessions, devices, one-time codes, the limiter and the audit log |
| `server/internal/epub` | Zip checks and OPF reading |
| `server/internal/library` | Files on disk, scanning and trash |
| `server/internal/details`, `meta` | Finding titles and covers, through a guarded HTTP client |
| `server/internal/covers` | Checking, resizing and drawing covers |
| `server/internal/locate` | Converting between KOReader and Readium positions. Pure functions |
| `server/internal/reading` | Positions, highlights, history and sync |
| `server/internal/store` | SQLite, migrations and backups |
| `server/internal/web` | The web page |
| `server/internal/contract` | Checks the server and the golden files against `openapi.yaml` |

Direct dependencies are few on purpose: `modernc.org/sqlite`, `golang.org/x/crypto`, `golang.org/x/image`, `golang.org/x/text`, and a YAML reader for the contract checks.

`/data` must be on local storage, never a network share, because SQLite needs reliable locking.

### Book details

The order is the file's own details, then Open Library by ISBN, then by title and author. An automatic match is accepted only when the cleaned title is equal and an author's surname matches. Edits made by the owner are never overwritten.

### Speed targets

For 2 cores, 512 MB of memory and 2,000 books. These are goals, not measurements.

| What | Target |
|---|---|
| Empty sync | under 20 ms at the server, response under 1 KB |
| First sync of 2,000 books | under 1.5 s, under 1.5 MB |
| Position change, chapter already cached / not cached | under 10 ms / under 150 ms |
| Import of a 5 MB book, without looking up details | under 2 s |
| Memory at rest | under 60 MB |

## Developing against the server

`babel serve --dev` listens on loopback with HTTPS, using a throwaway certificate authority it makes in the data folder, and fills an empty library with public-domain samples. Clients never get a plain HTTP mode. The Android debug build trusts authorities installed on the device, and the plugin's tests pass the authority's file to `tls.lua`. Neither exists in a release build.

## Shared test data

| Folder | Contents |
|---|---|
| `testdata/contract` | Golden requests and responses |
| `testdata/hostile` | Generated bad books: zip bombs, scripts, outside links, broken files |
| `testdata/xpointer` | Positions taken from KOReader's own engine |

# Security design

The IDs below (S for the server, A for Android, K for KOReader, B for the build) are used in code comments and tests. To report a vulnerability, see [SECURITY.md](../SECURITY.md).

## What we protect

1. The owner password and device tokens.
2. The library server, and the machine and tailnet behind it.
3. The phone and the Kobo, which open files that strangers made.
4. Reading history and highlights, which are private.
5. The books, against loss.

Tailscale is one layer. Every requirement below must hold even if an attacker is already on the tailnet.

## Who might attack

| Attacker | What they can do |
|---|---|
| A malicious book | Runs through our parsers, the phone's WebView and the Kobo's C++ engine |
| A malicious or hijacked metadata source | Returns hostile text, images and redirects |
| Another device on the tailnet or home network | Sends any request, tries passwords, pretends to be the server |
| A website open in the owner's browser | Makes the browser send requests to Babel |
| Someone holding the Kobo | Reads everything on its storage. The Kobo has no encryption and no lock worth relying on |
| Someone holding the locked phone | Limited to what Android's encryption allows |
| A compromised dependency or build step | Runs inside our software |

## Accepted risks

- Books, titles and highlights on the Kobo can be read by whoever holds it. The hardware gives no way to prevent that. The loss is limited by K-3 to K-5.
- A new bug in KOReader's engine or Android's WebView could be triggered by a book. We reject malformed files early and limit what a break-in could reach; we can't fix those engines. Keep both updated.
- Whoever controls the server's host controls Babel.
- Titles, authors and ISBNs are sent to Open Library for matching. `BABEL_METADATA=off` stops it.

## Server requirements

| ID | Requirement | Test |
|---|---|---|
| S-1 | The server listens on `127.0.0.1` only. Any other address needs `BABEL_TLS_CERT` and `BABEL_TLS_KEY`, and it refuses to start without them. There is no flag to serve plain HTTP elsewhere | Start with `BABEL_LISTEN=0.0.0.0:8080` and no certificate: exits non-zero |
| S-2 | Passwords: 12 to 256 characters, Argon2id with m=64 MiB, t=3, p=1, 16-byte salt, compared in constant time. At most 2 hashes run at once; more wait up to 5 s, then 503 | Unit test on stored parameters; 20 parallel logins stay under the memory limit |
| S-3 | Unknown user and wrong password give the same status, body and similar timing. Hash a dummy password for unknown users | Compare responses; median time within 20% over 50 tries |
| S-4 | Failed sign-ins, codes and OPDS logins share one limiter, keyed by client address and globally. After 5 failures an address waits 1 s, doubling to 15 min. Globally, 30 failures a minute. A signed-in device is never locked out by it | Script the attempts; an existing token still works during a lockout |
| S-5 | First run needs a setup code, printed once to the container log, valid until used. Setup is impossible once an account exists | Call setup twice; second gives 409 |
| S-6 | Tokens and session IDs are 32 bytes from `crypto/rand`. The database holds only SHA-256 of them. They are shown once | Search a database dump for a known token: absent |
| S-7 | Every route declares the scopes it needs in one table. A route missing from the table fails the build's test. Default is deny | Table-driven test calls every route with no credentials and with every credential type, and checks the full grid in `contract.md` |
| S-8 | Removing a device takes effect on its next request and ends its open downloads within 5 s. Devices unused for 180 days are removed | Remove during a slow download |
| S-9 | Web sessions use cookie `__Host-babel` with Secure, HttpOnly, SameSite=Strict, Path=/. They end after 7 days idle or 30 days. A new ID is issued at sign-in | Inspect headers; try a pre-set ID |
| S-10 | State-changing requests go through `http.CrossOriginProtection`. Cookies are never accepted on device routes, tokens never on web-only routes | Send cross-site `Sec-Fetch-Site` and `Origin`: 403 |
| S-11 | Making a device code, changing the password or making an OPDS password needs the password entered in the last 15 min (phones with the `settings` scope may make the OPDS password) | Old session gets `reauth_required` |
| S-12 | Every web response has the headers under "Web headers" | Test on HTML, JSON, file, cover and error responses |
| S-13 | Uploads: at most 200 MiB, streamed to `/data/incoming`, never held in memory, one at a time per session, refused when less than 1 GiB is free | 201 MiB upload gives 413; memory stays flat |
| S-14 | Book archives are checked before anything else reads them, using the limits under "Book limits" | Every file in `testdata/hostile/` is refused with the listed code within 10 s and under 256 MiB |
| S-15 | XML is read with `encoding/xml`. Nothing fetches DTDs, entities or URLs from a book. Depth at most 256, size at most 10 MiB | Billion-laughs and external-entity files cause no growth and no network call |
| S-16 | Images are measured with `DecodeConfig` before decoding: at most 50 megapixels and 20 MiB. JPEG, PNG, GIF and WebP only. SVG covers are not used. Every cover we serve was re-encoded by us as JPEG | A tiny file claiming 60000 x 60000 is refused; served covers contain no original metadata |
| S-17 | File names on disk are built by us from cleaned title and author. All access to `/books` and `/data` goes through `os.Root`, so links can't lead outside | Titles such as `../../etc/passwd`, `CON`, 5000 characters, and a symlink in `/books` |
| S-18 | Outgoing requests go only to a fixed list: `openlibrary.org`, `covers.openlibrary.org`, `archive.org`, `*.archive.org`, and `www.googleapis.com` and `books.google.com` if a key is set. HTTPS only, 3 redirects at most, every hop checked, 10 s, 20 MiB. The dialler refuses private, loopback, link-local, multicast and 100.64.0.0/10 addresses, checked on the resolved address it connects to | Fake DNS and redirects pointing at 127.0.0.1, 169.254.169.254, 100.100.100.100, fd7a:115c:a1e0::1 |
| S-19 | Book text and fetched text are stored as plain text: tags removed, control and bidirectional-override characters removed, NFC, lengths capped. The web page writes them with `textContent` only | A title of `<img src=x onerror=...>` shows as text; test greps the scripts for `innerHTML` and similar |
| S-20 | All SQL uses parameters | Lint rule, plus hostile search strings |
| S-21 | Books download as `application/epub+zip` with `Content-Disposition: attachment` and `nosniff`. Nothing from inside a book is ever served on its own | Header test; no such route in the table |
| S-22 | Removing a book moves it to `/data/trash` for 30 days. Deleted highlights are kept for 90 days. No device token can delete a book | Scope grid; restore test |
| S-23 | An audit log records sign-ins, failures, devices added and removed, password and settings changes, with time and address, never secrets. Shown in the Devices dialog | Trigger each; grep for secrets |
| S-24 | Nightly database backup with `VACUUM INTO` to `/data/backups`, 7 kept, mode 0600 | Restore one in a test |
| S-25 | Server timeouts: headers 5 s, idle 60 s, JSON bodies 1 MiB and 15 s, headers 16 KiB. Unknown JSON fields in requests are refused | Slow-header and oversized-body tests |
| S-26 | Client address comes from `X-Forwarded-For` only if the connection is from loopback. Tailscale identity headers are ignored and never count as sign-in | Forged header test |
| S-27 | A crash while reading a book fails that book only. Import runs one at a time with a 60 s limit | Injected panic |
| S-28 | The container runs as a non-root user with a read-only root, no capabilities, `no-new-privileges`, and limits on memory (512 MiB) and processes. It never mounts the Docker socket. No shell in the image | `docker inspect` in CI |

### Web headers

```
Content-Security-Policy: default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types 'none'
X-Content-Type-Options: nosniff
Referrer-Policy: no-referrer
Cross-Origin-Opener-Policy: same-origin
Cross-Origin-Resource-Policy: same-origin
Permissions-Policy: camera=(), microphone=(), geolocation=()
Strict-Transport-Security: max-age=31536000
Cache-Control: no-store        (JSON and HTML; covers use private, max-age=31536000, immutable)
```

No inline script or style, including `style=""` attributes. Fonts are served by Babel, never by Google.

### Book limits

| Check | Limit | Error code |
|---|---|---|
| Starts as a zip, `mimetype` is `application/epub+zip`, `META-INF/container.xml` and an OPF exist | required | `not_an_epub` |
| Entries | 10,000 | `book_too_complex` |
| Total unpacked size, counted while reading, not from the header | 1 GiB | `book_too_large` |
| Compression ratio of any entry over 1 MiB | 200 to 1 | `book_too_complex` |
| One XHTML, CSS or XML entry | 10 MiB | `book_too_complex` |
| Entry names: absolute, containing `..`, backslash, NUL, or repeated after case folding and NFC | none allowed | `unsafe_archive` |
| Overlapping entries, links, nested encryption flags | none allowed | `unsafe_archive` |
| `encryption.xml` covering anything but fonts, or `rights.xml` | none allowed | `copy_protected` |
| Any image over 50 megapixels by its header | none allowed | `book_too_complex` |
| Spine items | 1 to 5,000 | `book_too_complex` |

Files dropped straight into `/books` go through the same checks. A failing file is left where it is, never offered to devices, and listed in the web page.

`testdata/hostile/` is generated by a script in the repository, with one file per row above, plus: billion laughs, external entity, script in every known position, remote image, remote CSS `@import`, `meta refresh`, iframe, form, `<base>`, `javascript:` link, `intent:` link, SVG chapter with script, chapter nested 10,000 deep, 5 MB single paragraph, and right-to-left override in the title.

## Android requirements

| ID | Requirement | Test |
|---|---|---|
| A-1 | HTTPS only. `cleartextTrafficPermitted="false"`, system certificates only, no custom trust manager or hostname verifier anywhere. Debug builds may trust the development authority through `debug-overrides` | MockWebServer with self-signed, expired and wrong-name certificates: refused. Lint rule bans `X509TrustManager` and `HostnameVerifier` |
| A-2 | The token goes only to the exact origin it was issued by. Redirects are not followed | Server replies 302 to another host: no request arrives there |
| A-3 | The password is used once to get a token, then dropped. It is never saved or logged. The password box blocks autofill saving into plain storage, screenshots and keyboard learning | Search app storage after connecting |
| A-4 | The token is stored in DataStore encrypted with AES-256-GCM (Tink), its key held by Android Keystore. Do not use `EncryptedSharedPreferences`, which is deprecated | Pull app data on a debug build: token absent |
| A-5 | `allowBackup="false"` and extraction rules that exclude everything, for cloud and device transfer | Manifest test |
| A-6 | Only the launcher activity is exported. No deep links in version 1. `PendingIntent`s are immutable | Manifest test against an allow-list |
| A-7 | Book chapters are cleaned before the WebView sees them, then a content policy is added as the first element of `<head>` (see `android.md`) | Hostile books on a device: a canary script never sets its flag, and a listening server gets no request |
| A-8 | The reader WebView has no network. Requests for anything but the book and Readium's own assets get an empty 403. File, content and universal access are off, DOM storage off, geolocation off, mixed content never, `blockNetworkLoads` on if the reader still works with it | Same test, for image, CSS, font, iframe, form, `fetch`, prefetch and WebSocket |
| A-9 | A link out of a book shows the full address and asks first. Only `http` and `https` open | `intent:`, `file:`, `content:`, `javascript:`, `tel:` do nothing |
| A-10 | Downloads go to app-private storage as `.part`, are limited to the announced size, checked against SHA-256, then renamed. A mismatch deletes the file | Corrupt, short and endless responses |
| A-11 | Server text is shown as text, never as HTML | Hostile title and note |
| A-12 | Release builds: not debuggable, WebView debugging off, R8 on, no request or token logging | Inspect the APK in CI |
| A-13 | No analytics, crash reporting, Firebase or Play Services. Fonts ship in the app. Permissions are only `INTERNET`, `ACCESS_NETWORK_STATE` and those WorkManager adds | Compare the merged manifest with an allow-list |
| A-14 | A 401 stops sync, deletes the token and shows the connect screen. Books and unsent changes stay. "Disconnect" deletes token, books and database | Test both |

## KOReader requirements

| ID | Requirement | Test |
|---|---|---|
| K-1 | All traffic goes through our own TLS module, `babel/tls.lua`: TLS 1.2 or newer, `verify = {"peer", "fail_if_no_peer_cert"}`, CA file named explicitly, name checked against the certificate before any byte is sent. `ssl.https`, `socket.http` with its own connection and `httpasync` are banned | Run the plugin on released KOReader against self-signed, expired, wrong-name, wrong-CA and TLS 1.1 servers, directly and through a proxy: no request reaches any. A grep in CI enforces the ban |
| K-2 | Only `https` addresses. An `http://` address or a bare IP is refused with a message. Redirects are not followed. There is no "ignore certificate" option. If the CA file is missing, refuse | Unit tests |
| K-3 | The Kobo's token can only read the library and sync. It can't upload, remove books, export, change settings or manage devices | Scope grid |
| K-4 | The token is stored outside the area visible over USB: `/usr/local/babel/token`, directory 0700, file 0600, written to a temporary file and renamed. If that fails on a Kobo, connecting fails with a message. Other systems use KOReader's settings folder | On the device, connect over USB and search for the token |
| K-5 | The password is never stored, and the box is cleared after use. A one-time code works in its place. KOReader's own input history must not keep it | Search `/mnt/onboard` afterwards |
| K-6 | Server data is parsed as JSON only, with a 4 MiB limit. Never `load`, `loadstring`, `dofile`, or a Lua settings file built by joining strings | CI grep, and a book titled `"]]os.execute("x")--` |
| K-7 | File names are built by the plugin: `<first 8 of id>-<cleaned title>.epub`, letters, digits, spaces, dash and underscore, 80 characters at most, always inside the Babel folder. Book IDs must match the UUID pattern. No shell commands with any server value | Titles with `../`, `$()`, quotes, newlines, 5000 characters |
| K-8 | Downloads: `.part`, stop at the announced size, SHA-256 check, rename. Refuse when free space would drop under 200 MB | Corrupt, short and endless responses |
| K-9 | Titles, authors and descriptions go only into plain text widgets, never an HTML or markup widget | Hostile strings |
| K-10 | Covers shown on the Kobo are only the JPEGs the server re-encoded, at most 1 MiB | Oversized response refused |
| K-11 | No remote code: the plugin never downloads or runs plugin code | Review |
| K-12 | Log lines never contain the token, password, titles or highlight text | Run a full session at debug level and grep |
| K-13 | Annotations we add go through KOReader's own annotation functions, with positions checked by `isXPointerInDocument` first | Bad positions are skipped, nothing crashes |

## Build and supply chain

| ID | Requirement |
|---|---|
| B-1 | GitHub Actions are pinned to full commit IDs, with `permissions: contents: read` by default. No `pull_request_target` |
| B-2 | Go: `go.sum` checked, `govulncheck` and `staticcheck` must pass. Android: Gradle wrapper checksum and dependency verification with SHA-256. Base image pinned by digest |
| B-3 | Weekly update pull requests for all three, and a weekly image scan |
| B-4 | A secret scan runs on every push. No secret is ever in the repository, the image or a build log |
| B-5 | Release files come from CI with SHA-256 sums. The signing key is available only to the release job |
| B-6 | Fuzz tests for the zip checks, OPF reader, position converter, cover decoder and sync request reader: 60 s on each pull request, 10 min weekly |

## If a device is lost

1. Web page, Devices, Remove. Its token dies at once.
2. Tailscale admin page, remove the machine.
3. The password does not need changing, because it is not on the device. Change it anyway if it was typed where someone could see.

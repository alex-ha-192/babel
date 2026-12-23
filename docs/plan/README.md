# Babel build plan

Written 23 December 2026. Babel is a small self-hosted library for EPUB and KEPUB books: one server with one web page, one Android app, one KOReader plugin.

| File | Who reads it |
|---|---|
| [security.md](security.md) | Everyone. Threats, and numbered requirements with a test for each |
| [contract.md](contract.md) | Everyone. Sign-in, devices, positions, highlights, sync rules |
| [openapi.yaml](openapi.yaml) | Everyone. Exact requests and responses. Wins over prose on field names |
| [server.md](server.md) | Server, web page and deployment builder |
| [android.md](android.md) | Android builder |
| [koreader.md](koreader.md) | KOReader builder |
| [reference/](reference/) | Working code that was run while planning: verified TLS for KOReader, and a tool that asks KOReader's own engine for text positions |

The look comes from the approved mockups at https://claude.ai/artifact/2Pgr4nCQ64z7cxvnDaaLZh (sources in `/mnt/project-files/mockups/source`) and from `behaviour.md`. Where this plan and the mockups differ, the difference is listed under "Changes from the mockups".

## Rules for every builder

1. Security requirements are acceptance criteria. A pull request names the requirement IDs it covers and includes their tests. A requirement without a passing test is not done.
2. Do not weaken a check to make something work. If a requirement can't be met, stop and report it.
3. The contract is shared. Change `openapi.yaml`, `contract.md` and the golden files in `testdata/contract/` in one pull request of their own, before any code that relies on the change.
4. Do not copy code from BookOrbit. It is AGPL with additional terms. Reading it for ideas is fine.
5. Every new dependency needs a one-line reason in the pull request. Prefer the standard library.
6. Never log tokens, passwords, codes, book titles or highlight text.
7. Say what was tested on real hardware and what was not. Kobo speed figures from a desktop are not Kobo results.

## Decisions

All are easy to change unless marked.

| Decision | Choice | Why |
|---|---|---|
| Server language | Go 1.27 | One static binary. Zip, XML, JPEG and PNG parsing is memory-safe, which matters because books are untrusted |
| Database | SQLite through `modernc.org/sqlite`, WAL mode | No second container, no C code |
| Web page | HTML, CSS and plain JavaScript embedded in the binary. No npm, no framework | One screen does not need a build chain, and there is nothing to compromise in one |
| Accounts | One owner account | It is Alex's library. More accounts can be added later |
| TLS | `tailscale serve` in a sidecar container ends TLS with a real certificate. Babel listens only on loopback inside that container's network | Nothing else can reach the unencrypted port, not even other containers |
| Who converts positions | Only the server | One implementation, and no parsing work on the Kobo |
| Same bytes everywhere | Both devices get the original uploaded file | Positions and checksums stay comparable. Files stay ordinary files |
| Android reader | Readium Kotlin Toolkit 3.4.0 with our own hardening | Mature pagination, fonts and highlights |
| Android UI | Compose Material 3 1.5.0, which has the Expressive components as stable | Matches the approved look |
| Kobo networking | Our own TLS check, never KOReader's | See finding 1 |
| How the Kobo reaches Babel (**Alex's choice**, 23 December) | Tailscale on the Kobo, through the `koreader-tailscale` plugin. Babel is never opened to the home network | Works on any Wi-Fi and keeps the server Tailscale-only |
| Who writes the code (**Alex's choice**) | Sonnet, wherever possible | Saves tokens |
| Licence (**ask Alex before the repository goes public**) | AGPL-3.0 | KOReader is AGPL and the plugin runs inside it |
| Metadata source | Open Library. Google Books only if a key is configured | Open Library needs no key |
| Stock KOReader "Progress sync" protocol | Not supported in version 1 | Its login sends an MD5 of the password. Our plugin replaces it |
| Left out of version 1 | Audiobooks, comics, PDF, statistics, web reader, plugin self-update, multiple users | Agreed as simplification, or not asked for |

## What checking turned up

1. **Released KOReader accepts any certificate.** Tested on v2026.07.1, the newest release with a published download: its standard HTTPS client sent an authorisation header to a server with a self-signed certificate, and to one with a certificate for a different name. The fix (commit `a85fba9e`, 23 October 2026) is only in nightly builds. `frontend/httpasync.lua` still turns checking off, even in nightlies. So the plugin must do its own check. `reference/babel_tls.lua` does, and refused every bad case in the same test.
2. **Released KOReader can't send HTTPS through a proxy**, which is how Tailscale works on a Kobo without a kernel module. `reference/babel_tls.lua` opens the tunnel itself. Tested through a local proxy.
3. **The stock Libra 2 kernel has no TUN device.** `koreader-tailscale` can run without one, using its HTTP proxy at `127.0.0.1:1056`. This comes from its documentation and has not been tried on a Libra 2. The older `videah/kobo-tailscale` scripts install a kernel module, Tailscale 1.48.1 and binaries from a 2017 Raspbian image as root. Do not use those.
4. **Readium runs book pages with JavaScript on and a native bridge attached.** A script inside a book would reach that bridge. The Android plan strips scripts and blocks them again with a content policy.
5. **Certificates publish the machine name.** Turning on HTTPS in Tailscale puts `<machine>.<tailnet>.ts.net` in a public log. Pick a neutral machine name.

## Order of work

Three threads run in parallel after a short shared start.

| Phase | Server and web | Android | KOReader |
|---|---|---|---|
| 0. Shared start, server thread, merged before the others open pull requests | Repository skeleton, CI, this plan copied to `docs/plan/`, golden files in `testdata/contract/`, hostile books in `testdata/hostile/` | | |
| 1. In parallel | S1 sign-in and devices, S2 import | A1 project and hardening, A2 reader with a bundled test book | K1 TLS and storage, K2 position fixtures (needed by S4), K3 library screens on local data |
| 2. In parallel | S3 metadata and covers, S4 sync and positions | A3 connect, library, downloads | K4 connect, downloads, Sync all |
| 3. In parallel | S5 web page, S6 OPDS and exports | A4 sync, A5 Your data | K5 position and highlight sync |
| 4. Together | S7 deployment, then the joint checks below | | |

Until the real server is ready, clients test against golden files. After S2 they can run the server locally with `babel serve --dev`.

### Joint checks before Alex uses it

- J1. Upload on the web page; the book appears on the phone and the Kobo.
- J2. Read on the phone, wake the Kobo: same paragraph, no question. Then the reverse, including going back to an earlier page.
- J3. Highlight on each device; it appears in the right place on the other. Delete one; it disappears on the other.
- J4. Both devices offline, both read, both reconnect. The later reading wins and no highlight is lost.
- J5. Remove the Kobo in the web page. Its next request fails, the phone still works.
- J6. Run every hostile book through all three. Nothing crashes, nothing leaves the network.
- J7. From another tailnet machine, scan the Babel host. Only port 443 answers. From the home network, nothing answers.
- J8. Independent security review of the whole repository against `security.md`, by a different session from the builders.

## Changes from the mockups

- The web page gains a sign-in form, a first-run form, and a **Devices** dialog for removing a lost phone or Kobo. Without it there is no way to cut off a lost device. The upload screen itself is unchanged apart from a small "Devices" text button.
- "Change" opens a dialog to pick another match, edit the details, change the cover or remove the book.
- The Kobo's password box also accepts a one-time code from the Devices dialog, so the real password never has to be typed on the Kobo. The screen looks the same.
- The OPDS switch starts **off**, because it opens a second way in. The mockup drew it on.
- The Android app gains a connect screen with the same three boxes as the Kobo.

## Needed from Alex

- Before the first real Android install: a signing key that Alex creates and keeps. Losing it means reinstalling the app. Until then builds use a debug key.
- At deployment: a Tailscale login, HTTPS turned on in the tailnet, and the access rules in `server.md`.
- A Libra 2 for the speed checks in `koreader.md`. No emulator can stand in for it.

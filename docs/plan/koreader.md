# KOReader plugin

Read `security.md` and `contract.md` first. Folder: `/koreader/babel.koplugin`. Target: Kobo Libra 2 on released KOReader v2026.07.1, and the current nightly.

## Ground rules

- Pure Lua, no binaries, no dependencies beyond what KOReader ships (`rapidjson`, `lua-ljsqlite3`, LuaSocket, LuaSec, `ffi/sha2`).
- Nothing about syncing is ever asked. The only thing shown is KOReader's own Wi-Fi message. Failures are silent and tried again later. Two exceptions: the connect screen, and one line in the library when the device was removed ("Connect again").
- Never slow down a page turn.

```
main.lua         menu entry, events
tls.lua          from reference/babel_tls.lua
api.lua          HTTP/1.1 over tls.lua: keep-alive, Content-Length and chunked, size limits, no redirects
worker.lua       child process and pipe
store.lua        SQLite: catalogue, state, queue
secret.lua       token file
position.lua     locators in and out
annotations.lua  highlights in and out
library.lua, book.lua, connect.lua, search.lua   screens
```

## The Kobo must stay quick

- **All network work runs in a child process** through `ffi/util.runInSubProcess` with a pipe, as KOReader does for cover extraction. The child connects, sends and receives, checks downloads, writes files, and returns JSON. Only the main process touches the database and the open book. One child at a time, one connection kept open for all its requests.
- The child never uses the document engine, the screen or `UIManager`.
- The parent reads the pipe from a scheduled check, every 200 ms while a child runs and not at all otherwise. No timers run when idle.
- Results are applied in slices of at most 30 ms.
- `onPageUpdate` only sets a flag and a time. The position is worked out when it is sent.
- The library reads from SQLite, one screen of rows at a time. It never waits for the network. Covers are fetched for the visible page and the next one, saved as files, and drawn as the server made them, at exact size. The files folder is capped at 50 MB.
- Use partial refreshes. Full flashes follow KOReader's own setting.
- Before suspend: if Wi-Fi is up and something is unsent, allow 3 s, then stop the child and let the device sleep. Never delay suspend otherwise. Hold off standby only while a child runs, and always release it, also after errors.

| What | Target on a Libra 2 |
|---|---|
| Opening the library, 1,000 books | under 1 s |
| Next page of the library | under 400 ms before the screen refresh |
| Added to a page turn | under 2 ms |
| Longest pause of the interface during sync or Sync all | under 50 ms |
| Wake to the right page, after Wi-Fi is up | under 2 s |
| Extra memory in the main process | under 15 MB |
| Work done while idle | none |

Log these with timings in a debug build. CI checks them on the desktop build only as a warning. The real numbers come from Alex's Libra 2.

## Networking on the Kobo

- Read the proxy from KOReader's `http_proxy` setting when `http_proxy_enabled` is on, and pass it to `tls.lua`. With `koreader-tailscale` in its no-TUN mode that is `http://127.0.0.1:1056`. The proxy sees only encrypted traffic and resolves the server name itself, so MagicDNS on the Kobo doesn't matter.
- Wi-Fi: on connecting, set KOReader's `wifi_enable_action` to `turn_on` and turn on restoring Wi-Fi after wake, and remember the old values to put back on disconnect. Only turn on Wi-Fi when waking inside a Babel book, opening one, opening the library, or closing a book with unsent changes. Follow `plugins/kosync.koplugin/main.lua` for event order.
- Tailscale can take a few seconds after Wi-Fi comes up. Retry the first connection after 1, 2 and 4 s before giving up quietly.

The setup guide for `koreader-tailscale` covers: checking the download, a one-time auth key tagged `tag:kobo`, deleting `auth.key` afterwards, leaving Tailscale SSH and "Accept subnet routes" off, and measuring battery use over a week.

## Positions

- Current place: `document:getXPointer()`. The quote is 64 characters from there with `getTextFromXPointers`.
- The spine index comes from `DocFragment[N]`, or 0 when there is no number.
- Moving: `GotoXPointer` after the checks in "Using a locator". Set a flag around our own moves so they aren't taken for page turns.
- Read `cre_dom_version` for each book. If it is older than `getDomVersionWithNormalizedXPointers`, send no `xpointer`, only the quote and `total_progression`.
- Only books in the Babel folder take part. Match by path in our database and the saved SHA-256. Never touch other books.

## Highlights

- KOReader's annotations have no ID. Keep a table in our own database linking the creation time and `pos0` to our UUID, with a hash of the last synced content.
- On close and suspend compare the list: new, changed, missing. **Missing counts as deleted only if we have a record of it and the book's KOReader data was loaded with at least one other sign of being intact** (our own marker saved in its `doc_settings`). If the marker is gone, the data was reset: treat everything as unknown, delete nothing, and place the server's highlights again.
- Adding goes through `ReaderAnnotation` and `ReaderHighlight` functions with the book open. For closed books, keep the change until the book is opened.
- When our own changes are applied, update the table in the same step so they don't come back as new.

## Stages

**K1. Safe base.** `tls.lua`, `api.lua`, `secret.lua`, `worker.lua`, CI on the Linux build of released KOReader and the nightly. Covers K-1, K-2, K-4, K-6, K-8, K-11, K-12. Start from the reference file and add tests for expired certificates, TLS 1.1, names with a trailing dot or capitals, and a server that stalls at each step.

**K2. Position fixtures.** The 200 cases for `testdata/xpointer`, made with the oracle on both KOReader versions. Give these to the server builder early; S4 waits for them.

**K3. Library screens** on a database filled from golden files: list, paging with the page-turn buttons, search, book page, top-bar menu, No Wi-Fi line. Young Serif is shipped with the plugin. Buttons at least 9 mm.

**K4. Connect and downloads.** Connect screen, one-tap download, Sync all: off at first, survives restarts, one book at a time, newest first, "Getting 37 of 202", stops when space runs low. Covers K-3, K-5, K-7, K-9, K-10.

**K5. Position and highlight sync.** Covers K-13 and J2 to J4.

**K6. On the Libra 2.** Speed table, battery over a week with Sync all on, and the checks in K-4 and K-5 over USB.

Menu: "Babel library" first in the menu's tools tab, as drawn. "Disconnect" sits in the library's top-bar menu under Sync all; it removes the token, asks whether to remove downloaded books, and calls `DELETE /devices/self` if it can.

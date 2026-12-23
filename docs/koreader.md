# KOReader design

The plugin is in `koreader/babel.koplugin`, written for the Kobo Libra 2 on KOReader v2026.07.1. Requirement IDs such as K-1 are in the [security design](security.md).

- Pure Lua, no binaries, and nothing beyond what KOReader ships.
- Syncing never asks a question. The only messages are KOReader's own about Wi-Fi, the connect screen, and one line in the library when the device was removed.
- A page turn is never slowed down.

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

These are goals. They have not been measured on a Kobo, and desktop figures don't stand in for one.

## Networking on the Kobo

- Read the proxy from KOReader's `http_proxy` setting when `http_proxy_enabled` is on, and pass it to `babel/tls.lua`. With `koreader-tailscale` in its no-TUN mode that is `http://127.0.0.1:1056`. The proxy sees only encrypted traffic and resolves the server name itself, so MagicDNS on the Kobo doesn't matter.
- Wi-Fi: on connecting, set KOReader's `wifi_enable_action` to `turn_on` and turn on restoring Wi-Fi after wake, and remember the old values to put back on disconnect. Only turn on Wi-Fi when waking inside a Babel book, opening one, opening the library, or closing a book with unsent changes. Follow `plugins/kosync.koplugin/main.lua` for event order.
- Tailscale can take a few seconds after Wi-Fi comes up. Retry the first connection after 1, 2 and 4 s before giving up quietly.

[Babel for KOReader](../koreader/README.md#tailscale-on-the-kobo) explains the setup.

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

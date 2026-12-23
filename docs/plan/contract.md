# Contract between server, phone and Kobo

Field names and types are in `openapi.yaml`. This file says what they mean.

## Basics

- Base path `/api/v1`. JSON in UTF-8. Times are UTC, RFC 3339 with milliseconds. IDs are lowercase UUIDs.
- Clients ignore response fields they don't know. The server refuses request fields it doesn't know.
- Errors: `{"error": {"code": "wrong_credentials", "message": "..."}}`. Clients act on `code` and the status, never on `message`.
- Each error code has one status: 400 `bad_request`; 401 `unauthorized`, `wrong_credentials`, `invalid_token`, `device_removed`; 403 `reauth_required`, `forbidden`, `cross_origin`, `wrong_setup_code`; 404 `not_found`; 409 `already_set_up`, `duplicate_book`, `cursor_expired`; 413 `too_large`; 422 `not_an_epub`, `unsafe_archive`, `book_too_large`, `book_too_complex`, `copy_protected`, `bad_image`; 429 `too_many_attempts`; 500 `internal`; 503 `busy`; 507 `not_enough_space`.
- Additions keep `/api/v1`. A breaking change needs `/api/v2`.
- 429 and 503 carry `Retry-After`. Clients retry network errors, 429, 502, 503 and 504 with waits of 5 s, 30 s, 2 min, 10 min, then at the next natural chance. Never retry other 4xx.

## Who can call what

| Scope | Routes | Web session | Phone | Kobo |
|---|---|---|---|---|
| none | `GET /healthz`, `GET,POST /setup`, `POST /session`, `POST /devices` | yes | yes | yes |
| `library:read` | `GET /books`, `/books/{id}`, `/books/{id}/file`, `/books/{id}/cover/{variant}` | yes | yes | yes |
| `sync` | `POST /sync` | no | yes | yes |
| `self` | `GET,DELETE /devices/self` | no | yes | yes |
| `settings` | `GET,PATCH /settings`, `POST /opds-password` | yes | yes | no |
| `export` | `GET /export/...` | yes | yes | no |
| `library:write` | upload, edit, matches, match previews, cover, remove | yes | no | no |
| `admin` | `GET /devices`, `DELETE /devices/{id}`, `POST /device-codes`, `POST /password`, `GET /audit`, session routes | yes | no | no |

OPDS lives at `/opds`, uses its own Basic login, and that login works nowhere else. When OPDS is off every `/opds` route is 404.

## Connecting a device

Phone and Kobo both show **Server address**, **Username**, **Password**.

1. The client cleans the address: trims spaces, adds `https://` if there is no scheme, refuses `http://`, drops any path.
2. `POST /devices` with `username`, `secret`, `kind` (`phone` or `kobo`), `name` (such as "Kobo Libra 2") and `client_version`. `secret` is the password or a one-time code.
3. The server returns 201 with the device and its token, shown once. The client stores the token, forgets the secret, and sends `Authorization: Bearer <token>` from then on.

One-time codes come from the Devices dialog on the web page: 10 characters from `ABCDEFGHJKMNPQRSTVWXYZ23456789`, shown as `XXXXX-XXXXX`, valid for 10 minutes, one use, one live at a time. Case and the dash don't matter. The server tries the code first when the secret has that shape, then the password. Both count toward the limiter in S-4, as one failure.

Tokens look like `bbl_` plus 43 base64url characters. They don't expire on a timer, because a Kobo may sit in a drawer for months; S-8 removes them after 180 unused days. On `401 device_removed` or `401 invalid_token` the client stops, deletes the token and asks to connect again. It keeps books and unsent changes, and sends them after reconnecting.

## Books

`id` is stable for the life of a book, through renames, moves and edited details. A file is known by its SHA-256. If a file in `/books` moves, the same hash keeps the same book. If the content at a path changes, the book keeps its ID and gets a new `file.sha256`; devices download it again.

Everyone gets the original bytes. KEPUB files are saved on the Kobo with the plain extension `.epub`, so KOReader opens them as EPUB.

Covers are JPEGs made by the server. `cover_version` goes up when one changes, and clients put it in the URL as `?v=`.

| Variant | Fits inside | Colour |
|---|---|---|
| `kobo-list` | 128 x 192 | grey |
| `kobo-detail` | 424 x 636 | grey |
| `small` | 192 x 288 | colour |
| `large` | 640 x 960 | colour |

If no cover is found the server draws one from the title and author, so a ready book always has one.

## Positions

A **locator** says where in a book something is. Clients fill in what their engine knows. The server fills in the rest, stores it, and sends the full version to everyone.

| Field | Phone sends | Kobo sends | Server guarantees in replies |
|---|---|---|---|
| `file_sha256` | yes | yes | the file it was worked out for |
| `spine_index` (from 0) | yes | yes, `DocFragment[N]` minus 1 | yes |
| `href` | yes | no | yes |
| `progression` in the chapter, 0 to 1 | yes | no | yes |
| `total_progression` in the book, 0 to 1 | yes | yes | yes, recalculated |
| `text.before`, `text.exact`, `text.after` | yes | yes | yes when known |
| `xpointer`, `xpointer_end` | no | yes | yes when known |
| `precision` | no | no | `exact` or `approximate` |

Lengths in Unicode code points: `before` and `after` up to 64, `exact` up to 10,000 for highlights. For a reading position `exact` is the first 32 to 64 characters visible at the top of the page. `xpointer_end` is only for highlights.

`total_progression` is the share of the book's text that comes before the position. Everyone shows this number, so the phone and the Kobo agree.

### How the server converts

1. Read the chapter with `encoding/xml` (not strict, HTML entities added) into a small tree, on demand, with a cache of the last 16 chapters.
2. Build the chapter's **plain text**: text nodes in order, runs of whitespace collapsed to one space, nodes that are only whitespace between blocks dropped. Keep a map from each character back to its text node.
3. From an XPointer: follow the path. From a quote: search the plain text for `before + exact + after`, then `exact`, choosing the match closest to `progression`.
4. **Check**: the text at the resolved place must equal the quote after collapsing whitespace. If the path and quote disagree, the quote wins. If the quote can't be found, keep `total_progression` only and mark it `approximate`.
5. Write the missing fields.

XPointer rules, confirmed on KOReader v2026.07.1 with `reference/xpointer_oracle.lua` (DOM version 20240114):

- `/body/DocFragment[N]/body/...`, where N is the spine position counted from 1. In a book with a single spine item it is `/body/DocFragment/body/...`, with no number.
- An element gets `[k]` only when it has siblings with the same name, counting from 1 among those siblings. The same goes for `text()`.
- `.offset` counts code points in the collapsed text node. An emoji counts as one. A space at the start of a node after an inline element is kept.
- KEPUB's `koboSpan` elements are ordinary steps in the path.
- crengine splits text nodes longer than 8,192 characters. For those, rely on the quote.
- A path past the end of a node gives empty text, not an error. That is why step 4 exists.

The KOReader builder generates at least 200 real cases into `testdata/xpointer/`, covering nested inline tags, tables, lists, ruby, entities, comments, CDATA, `<br/>`, empty paragraphs, preformatted text, right-to-left text, KEPUB, non-linear spine items and long nodes. The server must get every one right or mark it `approximate`. It may never be wrong and say `exact`.

### Using a locator

- **Phone**: build a Readium `Locator` from `href`, `progression` and `text`. Highlights use text anchoring.
- **Kobo**: if `xpointer` is present, `file_sha256` matches the file on the device and `isXPointerInDocument` says yes, compare `getTextFromXPointers` with the quote. Equal: go there. Otherwise go to `total_progression`. A highlight that fails the check is not placed, and is tried again when it changes.

## Sync

One request does everything: `POST /sync`. It sends queued changes and gets everything new since the last cursor.

Request: `cursor` (null the first time), `client_now`, and up to 200 `ops`. Response: `cursor`, `server_now`, one result per op, `settings`, and changed `books`, `reading` states and `highlights`, up to 500 items in all. If `more` is true, call again with the new cursor.

- The cursor is opaque. It covers one server-wide counter that goes up on every change. If the server no longer knows it, it answers `409 cursor_expired`; the client starts again from null and keeps its unsent ops.
- Save the response's data and the new cursor in one transaction. Remove an op from the queue only after its result arrives.
- Every op has an `op_id`. Sending it again gives the same result with no second effect. The server remembers them for 90 days.
- One bad op is `rejected` and the rest still apply. A rejected op is dropped, never retried.

### Clocks

Kobo clocks drift. The client sends `client_now`; the server works out the difference from its own clock, shifts every `at` in the request by it, and caps the result at its own time. Clients compare times only as given by the server.

### Position: the latest reading wins

- Each book has one position. The op with the latest `at` wins, even if it is an earlier page. The loser is `superseded`.
- `at` is when the reader last turned a page, not when the op was sent.
- **A client creates a position op only after the reader moves.** Opening a book, being moved by sync, changing the font or turning the screen creates nothing. Without this rule, opening an old copy would overwrite newer reading.
- On opening a book or waking inside one, the client pulls. If the server's position is newer and the reader has not turned a page since opening or waking, it moves there without asking. If they have already turned a page, it stays, and that page is now the latest.
- A small jump under one page is ignored.

### Status

`not_started`, `reading`, `finished`. Latest wins. The first position op moves `not_started` to `reading`. "Mark as finished" sets `finished` and leaves the position. Turning pages in a finished book moves it back to `reading`, unless the position is past 98%.

### Highlights

- The device that makes a highlight gives it a UUID. Later changes and deletions use that ID.
- `highlight_put` carries the whole highlight; the latest `at` wins. `highlight_delete` is another change with a time, so a later edit brings it back.
- Deleted highlights are sent to clients as `deleted: true` and forgotten after 90 days.
- Colours are `yellow`, `green`, `blue`, `pink`, `grey`. Unknown colours from KOReader become `yellow`. Style is `highlight` or `underline`; KOReader's `lighten` and `invert` become `highlight`, `strikeout` becomes `underline`.
- Bookmarks without text are highlights of `kind: bookmark` with an empty `exact`.

### The "KOReader sync" switch

When off, Kobo ops get `rejected: sync_disabled` and Kobo responses have no `reading` or `highlights`. Books still arrive. `settings.koreader_sync` tells the plugin to keep its queue until it is on again, so it should not send ops while the switch is off.

## Reading history

The server records an entry when a position op is applied, at most one per book and device every 5 minutes, plus every status change. That is what "Export reading history" contains.

## Exports

| Route | Contents |
|---|---|
| `GET /export/highlights` | Zip, one Markdown file per book |
| `GET /export/history` | JSON, `{"format": "babel-history", "version": 1, "entries": [...]}` |
| `GET /export/catalogue` | Zip with `catalogue.json` (`"format": "babel-catalogue", "version": 1`) and `covers/` |

Markdown escapes any text from books and notes, so it can't add links or HTML.

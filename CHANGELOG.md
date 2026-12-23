# Changelog

Each version covers the server, the web page, the Android app and the KOReader plugin.

## Unreleased

- Babel is now licensed under the AGPL-3.0. Versions up to 0.1.1 are under the GPL-3.0.
- New README and documentation.

## 0.1.1

**Web page**

- The upload panel stays in place while the library scrolls.
- Search by title or author, a book count, and a download link for each book.
- Plainer messages when a book is refused, and a warning before leaving during an upload.

**Android**

- Nothing covers the page while you read. Tap the middle for the title and tools.
- A ribbon marks a bookmarked page, and bookmarks have their own list.
- Book details, pull to refresh, and "Sync now".

**KOReader**

- Bookmarks made on the phone now appear on the Kobo, and the other way round.
- Books you are reading come first, with an up-to-date percentage.

**Setup**

- The guide lists what you need first, and `deploy/setkey.sh` saves the Tailscale key.

There is no database change, and devices stay connected. To update a Kobo, see [Babel for KOReader](koreader/README.md#update).

## 0.1.0

The first version: adding books on the web page, finding details and covers, reading on Android and KOReader, sync of positions and highlights, OPDS and exports.

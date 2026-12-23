# Android design

The app is one Kotlin module with the packages `net`, `data`, `sync`, `reader` and `ui`. It uses Compose with Material 3, Readium, Room, DataStore with Tink, WorkManager and OkHttp. Requirement IDs such as A-7 are in the [security design](security.md).

## The reader is the risky part

A book is a small website written by a stranger. Readium shows it in a WebView with JavaScript on and a native object attached. Three layers keep a book's own code away from that object:

1. **Clean.** `ChapterCleaner` rebuilds every chapter from an allow-list before the WebView sees it. Scripts, frames, forms, event attributes and outside addresses do not survive.
2. **Forbid.** A content policy goes in as the first thing in `<head>`. Scripts run only with a random nonce that no book can know. Readium's own files are served from the book's origin, because Chromium ignores a policy source that contains an underscore, such as `https://readium_assets`.
3. **Cut the network.** `WebViewGuard` answers requests for the book and for Readium's files, and refuses the rest.

The size limits from the security design are applied again on the phone, because a file could be replaced on disk. The hostile books in `testdata/hostile` test all of this on a device.

## Reading

- Volume Down goes to the next page and Volume Up to the previous one, but only while a page is showing. Elsewhere they change the volume.
- Reading fonts are Literata (the default), Source Serif 4, Merriweather, Bitter, Atkinson Hyperlegible and Work Sans.
- The system's "remove animations" setting is respected.

## Sync

Sync runs when the app starts, when a book opens or closes, shortly after a page turn, on reconnecting, and in the background while changes are unsent. Unsent changes wait in the app's database.

Only a move made by the reader creates a new position. A layout change reported by Readium does not. The [contract](contract.md#position-the-latest-reading-wins) explains why this matters.

## Speed targets

For a release build on a mid-range phone: cold start under 800 ms, opening a downloaded 5 MB book under 1 s, no dropped frames when turning pages or scrolling 2,000 books. These are goals and have not been measured.

# Android app

Read `security.md` and `contract.md` first. Folder: `/android`.

## Setup

- Kotlin, Compose, Android Gradle Plugin 9.5, Material 3 1.5.0, Readium 3.4.0 (`readium-shared`, `readium-streamer`, `readium-navigator` only), Room, DataStore with Tink, WorkManager, OkHttp 5.5.1, kotlinx.serialization. Check for newer stable versions once at the start, then pin.
- `compileSdk` and `targetSdk` 37, `minSdk` 29. Package `io.github.alexha192.babel`, easy to change until the first signed install.
- One module, packages `net`, `data`, `sync`, `reader`, `ui`. No dependency injection framework.
- The build needs `dl.google.com`. Alex allowed it in the cloud environment on 23 December 2026.

## Look

Follow the mockups in light and dark: mint scheme, Young Serif for titles, Work Sans for the rest, flexible navigation bar, wavy progress, segmented lists, filter chips, floating reader toolbar, bottom sheet for text settings. Use the real Material 3 Expressive components and spring motion. No joined-up button bars. Honour the system's "remove animations" setting.

Fonts in the app: Young Serif, Work Sans, Literata, Source Serif 4, Merriweather, Bitter, Atkinson Hyperlegible, all under the Open Font License. Ship their licences.

Not drawn, to be designed in the same style: connect, contents, search in book, bookmarks and highlights list, book details, empty and error states.

## The reader is the risky part

A book is a small website written by a stranger. Readium shows it in a WebView with JavaScript on and a native object named `Android` attached. Three layers keep book code away from it:

1. **Clean.** Wrap the publication's container in a `TransformingContainer` through `PublicationOpener`'s `onCreatePublication`. For every HTML resource, parse with jsoup's XML parser and:
   - remove `script`, `iframe`, `frame`, `frameset`, `object`, `embed`, `applet`, `base`, `form`, `portal`, `template`, `noscript` wrappers, `meta[http-equiv]` and `link` other than local stylesheets;
   - remove every attribute starting with `on`, plus `srcdoc`, `ping`, `formaction`;
   - remove `href`, `src`, `srcset`, `poster`, `xlink:href` and similar unless relative, `#fragment`, or, for links only, `http` or `https`; allow `data:` for images only;
   - clean inline SVG by the same rules and also remove `foreignObject`, `use` with an outside target, `animate` and `set` that target links;
   - refuse to show spine items that aren't XHTML.
   Use an allow-list of elements where practical. Apply the size limits from `security.md` again, because a book could be replaced on disk.
2. **Forbid.** Insert as the first child of `<head>`, creating `<head>` if missing:
   ```
   default-src 'none'; script-src https://readium_assets; style-src https://readium_package https://readium_assets 'unsafe-inline'; img-src https://readium_package data:; font-src https://readium_package https://readium_assets data:; media-src https://readium_package; connect-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'
   ```
   Readium adds its own script just before `</head>`, so the policy comes first and applies to it. The host names contain an underscore, which the CSP grammar does not strictly allow. **Prove on a device that Chromium accepts them and that a book's own script from `readium_package` is refused.** If it doesn't, stop and report; don't loosen the policy to `https:`.
3. **Cut the network.** A-8. Readium's own request handling sits behind internal classes, so find out first whether its WebView settings and client can be reached (for example by walking the fragment's view tree after creation). If they can't, keep a small patched copy of `readium-navigator` in the repository and record the change. Do not skip this layer.

Do A2 first and prove it with the hostile books before building anything on top. Also: never register extra JavaScript interfaces, set `isInspectable`-type options only in debug builds, and handle `onRenderProcessGone` by returning to the library with a message.

## Stages

**A1. Project and hardening.** Skeleton, theme, navigation, manifest rules, network rules, dependency verification, CI with unit tests and an emulator. Covers A-1, A-5, A-6, A-12, A-13.

**A2. Reader.** Open a bundled test book: pages, contents, search, fonts, size, Day, Dusk and Night, bookmarks, highlights with colours and notes. Volume Down is next page and Volume Up is previous, only while the page is showing. Both key-down and key-up are consumed so the volume panel never appears; with a menu, dialog or sheet open the keys change the volume. Covers A-7 to A-9.

**A3. Connect, library, downloads.** Connect screen, Room database filled by sync, search and the two chips working offline, downloads one at a time with stop and resume. Covers A-2, A-3, A-4, A-10, A-11, A-14.

**A4. Sync.** Runs on app start, on opening and closing a book, 10 s after the last page turn (at most once a minute), on reconnecting, and every 6 hours through WorkManager when there are unsent changes. The queue is a Room table. A position op needs a real page turn: track whether a locator change came from the reader's touch or key, not from Readium reporting a new layout. For `text.exact` use the first visible text.

**A5. Your data.** Server address and book count, both switches, three exports through the system file picker, version, Disconnect. Turning OPDS on shows the address, user name and password once with a copy button that marks the clipboard as sensitive.

## Speed targets

On a mid-range phone, release build: cold start to Reading screen under 800 ms, opening a downloaded 5 MB book under 1 s, page turn without dropped frames, library scrolling at full frame rate with 2,000 books, nothing on the main thread over 16 ms.

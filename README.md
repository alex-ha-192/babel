# Babel

[![Server tests](https://github.com/alex-ha-192/babel/actions/workflows/server.yml/badge.svg)](https://github.com/alex-ha-192/babel/actions/workflows/server.yml)
[![Licence: AGPL v3](https://img.shields.io/badge/licence-AGPLv3-blue.svg)](LICENSE)

Your own e-book library, on your own server. Drop in EPUB files, read them on your phone or Kobo, and carry on from the same paragraph on either one.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/web-dark.png">
  <img src="docs/images/web-light.png" alt="Babel's web page: a panel for dropping books beside a searchable library">
</picture>

## What it does

- **One page to add books.** Drop EPUB or KEPUB files on the web page. Babel finds titles, authors and covers for you.
- **Your place follows you.** Positions, highlights, notes and bookmarks sync between an Android app and [KOReader](https://koreader.rocks) on a Kobo.
- **Works offline.** Downloaded books open without a connection, and changes are sent when it comes back.
- **Nothing is locked in.** Books stay ordinary files. Export your highlights as Markdown, and your reading history and catalogue as JSON. Other reading apps can connect through OPDS, which is off until you turn it on.
- **Private by design.** Babel is reached only over your [Tailscale](https://tailscale.com) network. There are no ads, analytics or tracking.

| Library on KOReader | A book's page | Reading |
|---|---|---|
| ![Babel's library in KOReader](docs/images/koreader-library.png) | ![A book's page, with its cover and a Read button](docs/images/koreader-book-page.png) | ![An open book in KOReader](docs/images/koreader-open-book.png) |

_KOReader on a desktop, at the screen size of a Kobo Libra 2._

## Before you install

Babel is young, so keep your own copy of your books. It has some limits:

- One account per server.
- EPUB and KEPUB only: no PDF, comics or audiobooks, and no copy-protected books.
- Tailscale is the only supported way to reach it.
- The KOReader plugin is written for the Kobo Libra 2 and KOReader v2026.07.1. It is tested on desktop KOReader, not yet on a real Kobo.
- The Android app needs Android 10 or newer.

## Get started

You need a Linux machine that stays on, Docker with Compose and Buildx, and a Tailscale account.

1. [Set up the server](docs/setup.md). It takes about half an hour.
2. Install the Android app from a [release](https://github.com/alex-ha-192/babel/releases), if there is one, or [build it](android/README.md).
3. [Add the plugin to your Kobo](koreader/README.md).

To try the server on your own computer first, with three sample books, you need only [Go](https://go.dev/dl/):

```sh
git clone https://github.com/alex-ha-192/babel
cd babel/server
BABEL_LISTEN=127.0.0.1:8443 go run ./cmd/babel serve --dev
```

Open `https://localhost:8443` and enter the setup code printed in the terminal. Your browser will warn about the certificate, because this mode makes its own.

## Security

Babel treats every book as untrusted. The server checks files before reading them, the Android app removes scripts from books and blocks their network access, and the KOReader plugin verifies the server's certificate itself. The [security design](docs/security.md) lists the threats, the requirements, and the risks that remain.

Found a hole? Please report it [privately](SECURITY.md), not in an issue.

## Help and contributing

- [Documentation](docs/README.md)
- [What changed in each version](CHANGELOG.md)
- [Report a bug or suggest an idea](https://github.com/alex-ha-192/babel/issues)
- [How to contribute](CONTRIBUTING.md)

| Folder | Contents |
|---|---|
| `server/` | Go server and web page |
| `android/` | Android app, in Kotlin |
| `koreader/` | KOReader plugin, in Lua |
| `deploy/` | Docker Compose setup |
| `docs/` | Setup guide and design |
| `testdata/` | Test cases shared by all three parts |

## Licence

Babel is free software under the [GNU Affero General Public License v3.0](LICENSE). If you change Babel and let other people use it over a network, you must offer them your source code. It includes fonts and icons under their own licences, listed in [THIRD_PARTY.md](THIRD_PARTY.md).

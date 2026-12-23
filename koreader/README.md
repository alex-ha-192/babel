# Babel for KOReader

Your Babel library on a Kobo: browse, download, and keep your place and
highlights in step with your phone. Written for a Kobo Libra 2 on KOReader
v2026.07.1, and tested on desktop KOReader. **Not yet tested on a real Kobo.**

## Update

Replace the folder `.adds/koreader/plugins/babel.koplugin` with the new one and
restart KOReader. The sign-in, downloaded books, highlights and bookmarks are
kept elsewhere, so the Kobo stays connected. The version is shown at the bottom
of the library's menu.

## Bookmarks

KOReader does this part itself: tap the top right corner of a page to bookmark
it (the corner folds), and find the list under the menu's first tab,
**Bookmarks**. Babel keeps those bookmarks in step with your other devices. A
bookmark made on the phone without any text can land a page or so off.

## Install

1. Set up Tailscale on the Kobo (below).
2. Copy the folder `babel.koplugin` into `.adds/koreader/plugins/`.
3. Restart KOReader. Open the menu, tools tab, **Babel library**.
4. Enter your server's address (`babel.your-tailnet.ts.net`), username, and
   either your password or a one-time code from the web page's Devices dialog.
   Use the code: your real password then never touches the Kobo.

## Tailscale on the Kobo

Uses the [koreader-tailscale](https://github.com/victoria-riley-barnett/koreader-tailscale)
plugin. It is someone else's code, it runs as root like all of KOReader, and
it has not been reviewed for Babel. Its authors have mostly tested on Kindle.

1. Download it from its releases page and copy `tailscale.koplugin` into
   `.adds/koreader/plugins/`.
2. In the Tailscale admin page, make an auth key that is **single use** and
   **tagged `tag:kobo`**. Your access rules should let `tag:kobo` reach only
   Babel's port 443.
3. In KOReader: Network, Tailscale VPN, Install/Update Tailscale. If you prefer
   to copy the program files yourself, take them from
   `pkgs.tailscale.com/stable` and check the `.sha256` file.
4. Plugin config: turn on **Force userspace mode** (the Libra 2 has no TUN
   device) and **Automatically configure HTTP proxy**. The proxy is
   `http://127.0.0.1:1056`.
5. Plugin config: turn **Accept subnet routes off** (it is on by default).
   Leave Tailscale SSH off.
6. Sign in with the key, then check that `bin/auth.key` in the plugin folder
   is gone.
7. Watch the battery for a week with it running.

Babel sends only encrypted traffic through that proxy and checks the server's
certificate itself, so the Tailscale plugin cannot read or change it.

## What is kept where

| What | Where | Visible over USB |
|---|---|---|
| Sign-in token | `/usr/local/babel/token` | No |
| Books | `Babel/` in your home folder | Yes |
| Titles, places, highlights waiting to be sent | `settings/babel/` | Yes |
| Password | nowhere | |

Anyone who holds the Kobo can read the books and highlights. Someone who can
change its files over USB can also change KOReader's own code, which runs as
root, and so could reach the token. **If the Kobo is lost, remove it in the web
page (Devices) and in the Tailscale admin page.**

## Why Babel has its own networking

KOReader v2026.07.1 accepts any TLS certificate. Babel never uses it: every
request goes through `babel/tls.lua`, which checks the certificate and the name
before a single byte is sent. `tests/lint.sh` keeps it that way.

## Tests

```
KOREADER=/path/to/lib/koreader koreader/tests/run.sh
```

`KOREADER` is the `lib/koreader` folder of a KOReader Linux release. Needs
`python3` with `cryptography`. The tests run the whole plugin inside KOReader
with no display; `SHOTS=<dir>` keeps screenshots.

Against the real server, with a second client playing the phone:

```
(cd server && go build -o /tmp/babel ./cmd/babel)
BABEL=/tmp/babel KOREADER=/path/to/lib/koreader koreader/tests/live.sh
```

## Good to know

- Modules are under `babel.koplugin/babel/`, so their names cannot collide with
  another plugin's.
- A reply to sync is applied a few items at a time, each written at once. The
  cursor is saved only after all of them. A single transaction for the whole
  reply would have caught up the reader's own changes made meanwhile.
- A change the server refuses because KOReader sync is off is kept under a new
  id, since the server remembers the old id's answer.

# Reference code

Run on 23 December 2026 against `koreader-linux-x86_64-v2026.07.1.tar.xz` from KOReader's GitHub releases. A starting point, not finished code.

- `babel_tls.lua`: a verified TLS connection for KOReader. Results on localhost: trusted certificate connected, directly and through an HTTP proxy. Wrong name, self-signed, unknown CA, missing CA file, and wrong name through a proxy were all refused. Expired certificates and TLS 1.1 were **not** tested. It reads proxy replies one byte at a time on purpose, so no TLS bytes are swallowed.
- `xpointer_oracle.lua`: opens an EPUB in KOReader's real engine without a screen and prints the XPointers of search hits.

To run either: unpack the release, `cd lib/koreader`, then `./luajit /path/to/script.lua`. The scripts need `require("setupkoenv")` first. No display is needed.

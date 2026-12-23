# Babel

A small self-hosted library for EPUB and KEPUB books: one server with one web page, an Android app and a KOReader plugin. It is meant to be reached only over Tailscale.

To run it, follow [docs/setup.md](docs/setup.md).

The build plan, including the security requirements, is in [docs/plan](docs/plan/README.md).

| Folder | Contents |
|---|---|
| `server/` | Go server and web page |
| `android/` | Android app |
| `koreader/` | KOReader plugin |
| `deploy/` | Docker deployment |
| `testdata/` | Golden requests, hostile books and position cases shared by all three |

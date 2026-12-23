# Golden requests and responses

One file per case, shared by the server, the phone and the Kobo. `docs/plan/openapi.yaml` is the source of truth; `server/internal/contract` checks every file against it, that every operation has a case and that every error code appears.

- `request.auth` is `none`, `device` (bearer token) or `web` (session cookie).
- `response.content_type` marks a response a client should treat as that type. Binary bodies are not stored.
- `invalid_request: true` means the request body is deliberately wrong.
- IDs, hashes, tokens and codes are made up.

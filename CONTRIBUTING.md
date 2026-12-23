# Contributing

Bug reports, ideas, documentation and code are all welcome. For anything larger than a small fix, please [open an issue](https://github.com/alex-ha-192/babel/issues) first, so that nobody writes something that won't be merged. Babel stays small on purpose, and [some things are left out](docs/architecture.md#decisions).

Report security problems [privately](SECURITY.md).

Be kind, and discuss the work, not the person. Comments that don't do this may be removed.

## Working on the code

| Part | You need | Run the tests |
|---|---|---|
| Server | Go, the version in `server/go.mod` | `cd server && go vet ./... && go test -race ./...` |
| Web page | Node.js as well | See below |
| Android | JDK 21 and the Android SDK | See [android/README.md](android/README.md) |
| KOReader plugin | A KOReader Linux release, and Python | See [koreader/README.md](koreader/README.md#tests) |

To run a server with sample books, use `go run ./cmd/babel serve --dev` in `server/`. Its data goes in `server/dev-data`, which you can delete to start again.

To test the web page in a browser:

```sh
cd server
go build -o /tmp/babel ./cmd/babel
cd e2e
npm ci --ignore-scripts
npx playwright install chromium
BABEL_BIN=/tmp/babel npm test
```

Keep a pull request in draft while you work on it. The slow Android device tests run only once it is marked ready.

## Rules for changes

1. **Don't weaken a security check to make something work.** If a change touches a requirement in the [security design](docs/security.md), name its ID and include a test.
2. **The contract is shared.** A change to a request or response updates `docs/openapi.yaml`, `docs/contract.md` and `testdata/contract/` together.
3. **Prefer the standard library.** Give a reason for each new dependency.
4. **Never log** tokens, passwords, codes, book titles or highlight text.
5. **Only submit work you may share** under Babel's [licence](LICENSE).
6. **Say what you tested**, and on which device. A desktop result is not a Kobo result.

Never commit real books, databases, keys or your tailnet's name. Test books must be made up or in the public domain.

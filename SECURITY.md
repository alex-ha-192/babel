# Security policy

## Reporting a vulnerability

Please report it privately, not in a public issue: open the repository's **Security** tab and choose [**Report a vulnerability**](https://github.com/alex-ha-192/babel/security/advisories/new).

Say what an attacker could do, how to reproduce it, and which version you used. If a book file triggers it, attach the file. Leave out real passwords, tokens and Tailscale keys.

Babel is looked after in spare time, so there is no promised response time. Please allow time for a fix before publishing details.

## Supported versions

Only the newest version gets fixes.

## What counts

Anything that breaks a requirement in the [security design](docs/security.md) counts, for example:

- a book that runs code, reaches the network, or crashes the server or an app;
- a device that can do more than it should, or still works after it was removed;
- a password, token or highlight that ends up in a log or a place it should not be.

That page also lists the risks Babel accepts. Problems in Tailscale, KOReader or Readium belong with those projects, unless Babel makes them worse.

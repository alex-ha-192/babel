# Setting Babel up

For one Proxmox server and one Tailscale network. It takes about half an hour.
Babel is only ever reachable over your tailnet, at `https://babel.<your-tailnet>.ts.net`.

## 1. A virtual machine

Make a small Debian or Ubuntu **virtual machine** (2 cores, 2 GB of memory, a disk big enough for your books) and [install Docker](https://docs.docker.com/engine/install/) in it. Use a virtual machine, not an LXC container: anything that broke out of Docker would then meet a second wall.

In the Proxmox firewall, block this machine from reaching your home network, apart from DNS and your router. Babel already refuses to fetch from home addresses; this is a second lock.

## 2. Tailscale

In the [admin console](https://login.tailscale.com/admin):

1. Under **DNS**, turn on **MagicDNS** and **HTTPS certificates**. The machine's name, `babel`, will appear in public certificate logs.
2. Under **Access controls**, add the following to your policy. **Merge it into what you have**, because saving a policy replaces the whole thing.

```json
{
  "tagOwners": {"tag:babel": ["autogroup:admin"], "tag:kobo": ["autogroup:admin"]},
  "grants": [
    {"src": ["autogroup:member"], "dst": ["tag:babel"], "ip": ["tcp:443"]},
    {"src": ["tag:kobo"], "dst": ["tag:babel"], "ip": ["tcp:443"]}
  ]
}
```

These rules only limit anything once the default "allow all" rule is gone. Then a stolen Kobo can reach Babel's sign-in page and nothing else, and Babel can't start a connection to any of your machines. Check that your own machines can still reach each other before you close the console.

3. Under **Settings**, then **Keys**, make an auth key that is **not reusable**, not ephemeral, and tagged `tag:babel`.
4. Never turn on **Funnel** for this machine. That would put Babel on the public internet.

## 3. Start it

```sh
git clone https://github.com/alex-ha-192/babel
cd babel/deploy

mkdir data books secrets
sudo chown 10001:10001 data books     # the user Babel runs as
sudo chmod 700 data

# Paste the key, press Enter, then Ctrl-D. It stays out of your shell history.
sudo sh -c 'umask 077; cat > secrets/ts_authkey'

sudo docker compose up -d --build
sudo docker compose logs babel        # shows the setup code
```

Open `https://babel.<your-tailnet>.ts.net`, enter the setup code, and choose a username and a password of at least 12 characters. Use one you use nowhere else.

Once the page loads, empty the key file. The node stays signed in without it.

```sh
sudo truncate -s 0 secrets/ts_authkey
```

In the admin console, open the `babel` machine and check that key expiry is disabled (tagged machines have it off by default).

## 4. Check that nothing else can reach it

From another machine on your tailnet:

```sh
nmap -Pn -p- babel.<your-tailnet>.ts.net     # only 443 should be open
```

From a machine at home that is **not** on Tailscale, scan the virtual machine's home address. Babel's ports (443 and 8080) must not be open.

On the server, `sudo docker compose exec tailscale tailscale serve status` must say **tailnet only**.

## 5. Add books and devices

Drop EPUB or KEPUB files on the web page. Books copied into `deploy/books` are picked up within five minutes; make them readable by user 10001.

For a phone or a Kobo, open **Devices** on the web page, then **Add a phone or Kobo**. On the device, enter the address, your username, and the one-time code in place of the password. See [the KOReader plugin](../koreader/README.md) for the Kobo.

A Kobo needs Tailscale of its own. Give it an auth key tagged `tag:kobo`, so that it can only reach Babel.

To look up titles and covers, Babel asks Open Library, and Google Books if you give it a key. Add these under `environment:` in `compose.yaml` if you want them:

| Variable | What it does |
|---|---|
| `BABEL_CONTACT` | An address Open Library can use to reach you. It allows more requests |
| `BABEL_GOOGLE_BOOKS_KEY` | Also search Google Books |
| `BABEL_METADATA: "off"` | Never ask anyone. Covers are drawn from the title and author |

## Backups

Babel copies its database to `data/backups` once a day and keeps seven. Those copies are on the same disk, so back up `data` and `books` somewhere else too, for example with Proxmox Backup Server. The database holds your password hash, highlights and reading history, so **encrypt the backup**.

To restore a day's copy:

```sh
sudo docker compose stop babel
sudo rm -f data/babel.db-wal data/babel.db-shm
sudo cp data/backups/babel-YYYY-MM-DD.db data/babel.db
sudo chown 10001:10001 data/babel.db
sudo docker compose start babel
```

Devices notice an older database only if it has less in it than they have seen. To be sure a phone or Kobo has everything, remove it and connect it again after a restore.

## Updating

```sh
cd babel && git pull && cd deploy
sudo docker compose up -d --build
```

The base images are pinned to exact versions, and the repository proposes updates to them each week. Merge those, then run the commands above.

## When something goes wrong

- **Forgotten password:** `sudo docker compose exec -it babel /babel reset-password`
- **A lost or sold device:** remove it under **Devices**, and in the Tailscale admin console.
- **Recent activity** under **Devices** lists sign-ins, failures and changes.
- `sudo docker compose logs babel` shows errors. It never shows passwords, tokens, titles or highlights.

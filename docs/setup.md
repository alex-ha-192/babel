# Setting Babel up

It takes about half an hour.
Babel is only ever reachable over your tailnet, at `https://babel.<your-tailnet>.ts.net`.

## Before you start

You need:

- A Linux machine that stays on, with **Docker Engine and its Compose and Buildx plugins**. [Docker's own install instructions](https://docs.docker.com/engine/install/) include both. A distribution's own `docker` package often leaves them out: add `docker-compose-v2` and `docker-buildx` on Ubuntu, or `docker-compose` and `docker-buildx` on Arch. Both of these must print a version:

  ```sh
  docker compose version
  docker buildx version
  ```

- `git`.
- A Tailscale account, with Tailscale on the devices you will read on.

## 1. A virtual machine

Skip this if you are only trying Babel out on your own computer.

For keeps, give Babel a small Debian or Ubuntu **virtual machine** (2 cores, 2 GB of memory, a disk big enough for your books). Anything that broke out of Docker would then meet a second wall. On Proxmox, use a virtual machine, not an LXC container.

In your hypervisor's firewall, block this machine from reaching your home network, apart from DNS and your router. Babel already refuses to fetch from home addresses; this is a second lock.

## 2. Tailscale

In the [admin console](https://login.tailscale.com/admin), **in this order**:

1. Under **DNS**, turn on **MagicDNS** and **HTTPS certificates**. The machine's name, `babel`, will appear in public certificate logs.

2. Under **Access controls**, create the `babel` tag. **Without it, Babel cannot join your tailnet.** Add this to your policy, merged into what you have (if there is a `tagOwners` section already, add the two lines inside it), and save:

   ```json
   "tagOwners": {
     "tag:babel": ["autogroup:admin"],
     "tag:kobo":  ["autogroup:admin"]
   },
   ```

3. Under **Settings**, then **Keys**, choose **Generate auth key**. Leave **Reusable** and **Ephemeral** off, turn **Tags** on and pick `tag:babel`. Copy the key; you paste it in step 3 below.

4. Never turn on **Funnel** for this machine. That would put Babel on the public internet.

### Limit who can reach what (recommended, can wait)

Add these rules under `grants`:

```json
{"src": ["autogroup:member"], "dst": ["tag:babel"], "ip": ["tcp:443"]},
{"src": ["tag:kobo"],         "dst": ["tag:babel"], "ip": ["tcp:443"]}
```

They only limit anything once the default "allow all" rule is gone. Then a stolen Kobo can reach Babel's sign-in page and nothing else, and Babel can't start a connection to any of your machines. Check that your own machines can still reach each other before you close the console.

## 3. Start it

Run these **one block at a time**.

```sh
git clone https://github.com/alex-ha-192/babel
cd babel/deploy
mkdir data books
sudo chown 10001:10001 data books     # the user Babel runs as
sudo chmod 700 data
```

Save the auth key. This asks for it and waits for you to paste:

```sh
sudo sh setkey.sh
```

Build and start. The first build takes a few minutes.

```sh
sudo docker compose up -d --build
```

Check that Babel joined your tailnet. The first line should be `babel` with a `100.` address, and it should be in the admin console's **Machines** list.

```sh
sudo docker compose exec tailscale tailscale status
```

If it did not, see [It doesn't appear in the tailnet](#it-doesnt-appear-in-the-tailnet). Then get the **setup code** and Babel's address:

```sh
sudo docker compose logs babel | grep 'setup code'            # use the last one
sudo docker compose exec tailscale tailscale serve status     # shows https://babel.....ts.net
```

Open the address on a device that is on your tailnet, enter the setup code, and choose a username and a password of at least 12 characters. Use one you use nowhere else. The first load can take a minute while the certificate is made.

Then empty the key file. Babel stays signed in without it.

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

The Android app has no ready-made download yet. [Build it](../android/README.md) and install it on your phone.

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

Read the [changelog](../CHANGELOG.md) first: it says when a version needs more than this. The base images are pinned to exact versions, so updating Babel is also how you get their fixes.

## It doesn't appear in the tailnet

```sh
sudo docker compose logs tailscale | grep -iE 'invalid|tag|error|authenticate|approv|denied' | tail -30
```

| The log says | What to do |
|---|---|
| `requested tags [tag:babel] are invalid or not permitted` | Create the tag (step 2.2), then make a new key |
| `invalid key` | The key was used, expired or cut short. Make a new one |
| `To authenticate, visit:` | No key was saved. Run `sudo sh setkey.sh` |
| `permission denied` | SELinux (Fedora and similar) is keeping the container from its files |
| Nothing wrong | In **Machines**, approve `babel` if it is waiting, and check you are in the right tailnet |

After fixing the tag or the key:

```sh
sudo sh setkey.sh
sudo docker compose up -d --force-recreate
```

## When something goes wrong

- **Forgotten password:** `sudo docker compose exec -it babel /babel reset-password`
- **A lost or sold device:** remove it under **Devices**, and in the Tailscale admin console.
- **Recent activity** under **Devices** lists sign-ins, failures and changes.
- `sudo docker compose logs babel` shows errors. It never shows passwords, tokens, titles or highlights.

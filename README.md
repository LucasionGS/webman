# webman

[![Build and test](https://github.com/LucasionGS/webman/actions/workflows/build.yml/badge.svg)](https://github.com/LucasionGS/webman/actions/workflows/build.yml) [![Release](https://github.com/LucasionGS/webman/actions/workflows/release.yml/badge.svg?branch=release)](https://github.com/LucasionGS/webman/releases/latest)

## Overview
webman manages a web server from one fast binary, with a scriptable CLI and a terminal UI. It looks after nginx sites, logs, Let's Encrypt certificates, DNS records and MySQL/MariaDB databases, and can set up new projects from templates.

Both the CLI and the TUI call the same internal API, so `webman site enable`, the Sites view and `webman api site.enable` do exactly the same thing. Every command can print JSON with `-j`, and nothing ever waits for input when there's no terminal. That makes it safe to drive from scripts, CI or over `ssh`.

webman runs as your own user. Anything that needs root goes through one validated sudo call per change: webman saves a snapshot of the files, writes them, runs `nginx -t` and puts everything back if nginx says no. Each change is recorded, so `webman rollback` can undo it.

On first run webman reads your existing nginx setup and suggests settings from it. It works out the layout (sites-available/enabled or conf.d), where web roots and logs usually live, the web user, PHP-FPM sockets, certbot and MariaDB.

## Installation
Install the latest release (linux x64 or arm64) to `/usr/local/bin`, with a `wm` alias:
```bash
curl -fsSL https://raw.githubusercontent.com/LucasionGS/webman/release/install.sh | bash
```
The script downloads the binary from the latest GitHub release, checks it against the release's `SHA256SUMS` and uses sudo only to copy it into place. Set `WEBMAN_VERSION=0.1.0` to pick a version, or `INSTALL_DIR=~/.local/bin` to install without sudo.

Prefer to build it yourself? With Go 1.27:
```bash
make build   # dist/linux_x64/bin/webman and dist/linux_arm64/bin/webman, plus a `wm` symlink
sudo install -m 755 dist/linux_x64/bin/webman /usr/local/bin/webman
sudo ln -sf webman /usr/local/bin/wm
```

Then run `webman` in a terminal. The first start walks you through the setup.

## Usage
Running `webman` with no arguments in a terminal opens the TUI. Every command below also takes `-j/--json`, `-y/--yes`, `--no-input` and `--trace`.

### Terminal UI
- **Command:** `webman tui`
- **Description:** Opens the terminal UI: dashboard, sites, logs, certificates, DNS, databases, templates, history and settings. Press `ctrl+p` for the command palette and `?` for help.

### Setup
- **Command:** `webman init [-y]`
- **Description:** Detects the nginx setup and writes the webman config. Each setting is suggested from what was found, along with the evidence. `-y` accepts the suggestions without asking.

### Analyze
- **Command:** `webman analyze`
- **Description:** Shows the detected nginx setup with evidence, without changing anything.

### Settings
- **Command:** `webman config get [KEY]` / `set <KEY> <VALUE>` / `edit` / `path`
- **Description:** Shows or changes settings such as `nginx.layout`, `web.root` or `certbot.email`. `edit` opens `config.yaml` and checks it before saving.

### List sites
- **Command:** `webman site list [--certs]`
- **Alias:** `webman site ls`
- **Description:** Lists every site, whether it's enabled, its domains and web root, and with `--certs` how many days its certificate has left.

### Show a site
- **Command:** `webman site show <SITE>` / `where <SITE>` / `root <SITE>` / `logpath <SITE>`
- **Description:** Shows a site's details, or just the path of its config file, its web root or its log files.

### Create a site
- **Command:** `webman site create <DOMAIN> [-t TEMPLATE] [--init] [-a ALIAS]... [--var KEY=VALUE]... [--enable] [--cert] [--dns]`
- **Description:** Creates a vhost from a template (`static` by default). By default only the vhost is written. `--init` also creates the web root, copies the template's files, runs its setup steps as your user and creates a database if the template asks for one. `--cert` issues a certificate and `--dns` creates the DNS records.

### Edit a site
- **Command:** `webman site edit <SITE>`
- **Description:** Opens the vhost in your editor. If nginx rejects the result, the old file is put back and you can edit again.

### Enable and disable
- **Command:** `webman site enable <SITE>` / `webman site disable <SITE>`
- **Description:** Turns a site on or off, using whatever your layout uses (symlinks or `.disabled` files), then tests and reloads nginx.

### Remove a site
- **Command:** `webman site remove <SITE> [--keep-logs] [--remove-root] [--remove-cert] [--no-snapshot]`
- **Alias:** `webman site rm`
- **Description:** Deletes the vhost and its logs. The web root and the certificate are kept unless you ask for them to go too.

### nginx
- **Command:** `webman nginx test|reload|restart|start|stop|status`
- **Description:** Tests and controls the nginx service. Reload and restart run `nginx -t` first.

### Logs
- **Command:** `webman log <SITE> [access|error] [-f] [-n N] [--status 5xx] [--since 1h] [--ip IP] [--path REGEX] [--bots only|none] [-g TEXT]`
- **Description:** Shows a site's access or error log, filtered. Reads backwards from the end, so it's quick even on huge files. `-f` follows the log live, and `-r` includes rotated `.1` and `.gz` files.

### Log stats
- **Command:** `webman log stats <SITE> [--since 24h] [--by path|ip|status|ua|referer]`
- **Description:** Summarises traffic: status codes, top paths and IPs, bot share, request-time percentiles and a little sparkline of requests over time.

### Certificates
- **Command:** `webman cert list` / `status [SITE]` / `issue <SITE>` / `install <SITE>` / `renew [SITE]` / `delete <SITE>`
- **Description:** Manages Let's Encrypt certificates through certbot. `issue` gets the certificate and writes the SSL lines and an HTTPS redirect into the vhost itself, so the change is validated and can be rolled back like any other.

### DNS
- **Command:** `webman dns list [ZONE]` / `create <NAME> [--type A|AAAA|CNAME] [--content VALUE] [--proxied]` / `delete <NAME>` / `verify`
- **Description:** Manages DNS records with your provider (Cloudflare for now). `create` points the record at this server's public IP unless you give it something else.

### Databases
- **Command:** `webman db list` / `tables <DB>` / `describe <DB> <TABLE>` / `rows <DB> <TABLE> [--where --sort --limit]` / `query <DB> <SQL>`
- **Description:** Browses MySQL/MariaDB and runs SQL. `--where` filters run in a read-only transaction, and destructive statements ask before running.

### Edit rows
- **Command:** `webman db row insert|update|delete <DB> <TABLE> --key COL=VAL --set COL=VAL`
- **Description:** Changes a single row, picked by its primary or unique key. You see the SQL first, and if no row matches, nothing changes.

### Database admin
- **Command:** `webman db create|drop <DB>` / `db user list|create|drop|grants|grant|revoke|passwd` / `db dump <DB> [-o FILE]` / `db import <DB> <FILE>`
- **Description:** Creates databases and users (generated passwords are shown once), manages grants, and dumps or imports SQL. webman hands your connection password to `mariadb-dump`/`mysqldump` through a pipe, so it never appears in the process list or on disk. To set a user's password yourself without it landing in your shell history, pipe it in with `--password-stdin`. Imports run the client in sandbox mode, so a dump can't run shell commands.

### Connection profiles
- **Command:** `webman db profile add|list|remove|test`
- **Description:** Saves how to connect: your own socket login, a password, a password command or `~/.my.cnf`. Passwords live in `credentials.yaml` (mode 600). Use `-p NAME` on any `db` command to pick one.

### Templates
- **Command:** `webman template list` / `show <TEMPLATE>` / `new <NAME>` / `validate [DIR]`
- **Description:** Lists templates and whether this machine has what they need. A template that is missing tools for `--init` can still be used for the vhost alone.

### Template sources
- **Command:** `webman template source list|add|remove|update`
- **Description:** Manages where templates come from: your local templates, git repositories (the default is [webman-templates](https://github.com/LucasionGS/webman-templates)) and the built-in ones.

### History and rollback
- **Command:** `webman history [ID]` / `webman rollback [ID]`
- **Description:** Lists every change webman made, with a diff, and undoes one. A rollback is checked with `nginx -t` too.

### API
- **Command:** `webman api [METHOD] [JSON]`
- **Description:** Calls any internal API method by name and prints JSON. Run it without a method to list them all. Handy for scripts and remote use: `ssh server webman api site.list`.

### Update
- **Command:** `webman update [--check] [--force] [--version X.Y.Z]`
- **Description:** Updates webman to the latest GitHub release. It shows what's new, asks first (`-y` skips that), checks the download's SHA256 and makes sure the new binary runs before swapping it in. If webman lives somewhere root-owned like `/usr/local/bin`, the swap goes through the sudo helper, which fetches the release itself, so nothing can hand it a binary to install. `--check` only tells you whether there's a newer version.

### Other
- **Command:** `webman completions bash|fish|zsh` / `webman version`
- **Description:** Shell completions and the version.

## Configuration
Settings live in `~/.webman/config.yaml`, or `/etc/webman/config.yaml` when running as root. `WEBMAN_CONFIG` overrides the path. Secrets (the Cloudflare token, database passwords) live next to it in `credentials.yaml`, mode 600. The settings you'll touch most:

| Key | What it does |
|---|---|
| `nginx.layout` | `sites` (sites-available/enabled), `confd` or `custom` |
| `nginx.naming` | Vhost file name, e.g. `{domain}` or `{domain}.conf` |
| `web.root` | Web root pattern for new sites, e.g. `/var/www/{domain}` |
| `logs.access_pattern` / `logs.error_pattern` | Log file patterns for new sites |
| `certbot.email` | The email certbot registers with |
| `dns.provider` | The DNS provider, e.g. `cloudflare` |
| `db.default_profile` | The database profile used when `-p` isn't given |

Run `webman config get` to see every setting and its current value.

### Passwordless sudo (optional)
To skip the sudo password prompt, allow only the helper:
```
youruser ALL=(root) NOPASSWD: /usr/local/bin/webman __priv
```
Be aware that this gives that user root-equivalent power, because whoever can write nginx config and reload nginx effectively controls the machine. The helper still refuses anything outside the folders webman manages, runs only nginx, systemctl, certbot and journalctl with allow-listed options, and never follows symlinks out of a managed folder.

## Writing templates
A template is a folder with a `template.yaml`, a `vhost.conf.tmpl` and an optional `files/` folder for the scaffold. See [the templates README](templates/README.md) for the format and [webman-templates](https://github.com/LucasionGS/webman-templates) for examples. `webman template new my-template` gives you a starting point in `~/.webman/templates`.

## Technical details
- Written in Go with cobra and Bubble Tea. It's a single static binary for linux x64 and arm64.
- The nginx config parser keeps the file exactly as written: edits are spliced into the original text, so comments and formatting survive.
- Root work runs as `sudo webman __priv`, with one JSON request on stdin. Paths are resolved with `openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS)`, and history lives in `/var/lib/webman/history` (root-only).
- Exit codes: `0` ok, `1` failure, `2` bad arguments, `3` nginx rejected the change (it was undone), `4` sudo needs a password, `5` a required tool is missing.
- Tests: `make test` for the parsers and policies, `docker/run.sh "$(cat docker/e2e.sh)"` for the end-to-end run in a Debian container, and `docker/pebble.sh` for certificates against a local ACME server.
- Releases: pushing to the `release` branch publishes a GitHub release `v<version>` whenever the version in `internal/buildinfo/buildinfo.go` has no release yet. Bump it with `./set_version.sh x.y.z`. `make release-assets` builds the same files locally in `dist/release`.
- Code layout and extension points (DNS providers, database engines, layouts, template sources) are described in [STRUCTURE.md](STRUCTURE.md).

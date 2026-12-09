# webman structure

Go module `github.com/LucasionGS/webman`. One binary (`webman`, plus a `wm` symlink). CLI and TUI are thin front ends over `app.App`.

## Tree

```
cmd/webman/main.go          entry: argv[0] name, signal ctx, panic guard, cli.Execute(RunTUI: tui.Run)
templates/                  built-in templates, embedded (embed.go exports FS); one dir per template
internal/
  buildinfo/                Version, DefaultTemplateRepo, ReleaseRepo, ReleaseAPI (set with -ldflags -X), Platform()
  textx/                    Safe/SafeStyled: make untrusted text safe to print to a terminal
  apperr/                   error model: *Error{Code 1-5, Message, Hint, Detail}
  progress/                 progress.Sink for long operations (steps + tool output lines)
  config/                   Config (config.yaml), Credentials (credentials.yaml, 0600), Paths, Defaults, key get/set
  system/                   distro detection, install hints, dependency registry, exec, systemd, TTY, public IP
  history/                  snapshot entries, root-side Store, user-side Service over history.Backend
  priv/                     Transaction + ops, Executor (Local as root | Sudo → `webman __priv`), helper protocol (incl. self_update: tag only)
  webserver/                server-neutral Server interface + Site, LogRef, Status
  nginx/                    Nginx (implements webserver.Server), Layout strategies, sites CRUD, service control
    parser/                 lossless config parser: AST with byte spans, Editor (text splices), include Tree, nginx -T
    analyze/                first-run detection: Result with Value[T]{Value, Found, Evidence}
  logs/                     log location, log_format compiler, read/follow, Filter, Stats
  certs/                    certbot lineages via priv + x509, site mapping, issue/renew/delete
  dns/                      neutral Provider interface + registry + Service
    cloudflare/             Cloudflare provider (registers "cloudflare")
  db/                       neutral Engine/Conn interfaces + registry + Service (profiles, history, provisioning)
    mysql/                  MariaDB/MySQL engine (registers "mariadb", alias "mysql")
  update/                   Service: Check / Install of webman itself (in-process when the binary's dir is writable, else priv SelfUpdate)
    release/                GitHub release lookup, semver, SHA256SUMS, download + verify + smoke test + atomic replace (shared with the helper)
  templates/                Source interface (local, git, dir, builtin), Manifest, availability, render, init steps
  app/                      App: loads config, builds every service; cross-service workflows (Init, CreateSite, RemoveSite, Dashboard)
  api/                      method registry `Register[P, R]`; one file per area
  cli/                      cobra commands, house-style help, Printer/Prompter/Editor, error → exit code
  tui/                      root Bubble Tea model (sidebar, palette, modals, ExecProcess for sudo/editor)
    ui/                     View interface, ui.Context, shared messages, Theme
    views/                  one file per view + views.All()
```

## Dependency rules

```
cmd/webman ──► cli, tui
cli, tui, api ──► app ──► domain packages ──► priv, history, system, config ──► apperr, progress, buildinfo
```

| Package | May import (internal) |
|---|---|
| apperr, progress, buildinfo, textx | nothing internal |
| config | apperr, buildinfo |
| system | config, apperr, progress |
| history | apperr (must NOT import priv; commands are stored as argv) |
| update/release | apperr, progress, buildinfo, textx |
| priv | history, system, apperr, progress, update/release, buildinfo |
| update | priv, update/release, apperr, progress, buildinfo |
| webserver | priv, apperr |
| nginx/parser | nothing internal (pure; reads go through `parser.Loader`) |
| nginx, nginx/analyze | nginx/parser, webserver, priv, system, config, apperr, progress |
| logs, certs | webserver, priv, system, config, apperr, progress |
| dns, db, templates | system, priv, config, apperr, progress (templates may also import nginx/parser) |
| dns/cloudflare, db/mysql | their parent (dns, db) + config, system, apperr, progress |
| app | any domain package, the `templates/` embed package, provider/engine packages (blank imports) |
| api, cli, tui | app and the types of the packages app exposes; never each other (main wires cli to tui) |

- Domain packages never import each other (except `webserver` for `Site`, and `nginx/parser`). Workflows that span services live in `app`.
- Domain packages never import `cli`, `tui`, `api` or `app`.
- `cli`/`tui` never touch files, sudo, nginx or SQL directly. They call `App` services and `App` workflow methods.
- Untrusted text (log fields, DB cells, remote data) goes through `textx.Safe` before it reaches a terminal; `--json` output stays raw.
- `cli`, `tui` and `app` never name a concrete DNS provider or DB engine. They use `dns.Service`/`dns.Capabilities` and `db.Service`/`db.Capabilities`.

## Where does new X go?

| New thing | Where | Also touch |
|---|---|---|
| CLI command in an existing area | `internal/cli/<area>.go`, `runX` func | nothing |
| New area (CLI) | `internal/cli/<area>.go` with `newXCmd(env)` | one `AddCommand` line in `cli/root.go` |
| API method | `internal/api/<area>.go` via `Register[P, R]` | nothing (new area: one line in `api.New`) |
| TUI view | `internal/tui/views/<name>.go` implementing `ui.View` | one line in `views.All` |
| Config setting | field + yaml/json tag in `internal/config/config.go`, default in `Defaults()` | `config get/set` pick it up by reflection |
| Secret | `internal/config/credentials.go` (`json:"-"`) | nothing |
| Service method | the domain package's `Service` | api + cli + tui wiring |
| Cross-service workflow | `internal/app/<topic>.go` method on `*App` | nothing |
| DNS provider | `internal/dns/<name>/`, `dns.Register` in `init()` | blank import in `app/app.go` |
| DB engine | `internal/db/<name>/`, `db.Register` in `init()` | blank import in `app/app.go` |
| Nginx layout | type implementing `nginx.Layout` | entry in `nginx.Layouts` + `config.Layout*` constant |
| Web server | package implementing `webserver.Server` | selection in `app.New` |
| Template source kind | type implementing `templates.Source` | construction in `templates.Service` + `config.TemplateSource.Type` value |
| Built-in template | `templates/<name>/template.yaml` + `vhost.conf.tmpl` | nothing |
| System dependency (templates `requires:`) | entry in `system.Deps` | nothing |
| Privileged command | entry in `priv.AllowedCommands` | nothing |

## Extension points

- **`webserver.Server`**: sites CRUD, log formats, test/control/status. `nginx.Nginx` is the only implementation. `App.Web` is the interface, and `App.Nginx` is for nginx-only extras (layout setup, `Tree`).
- **`nginx.Layout`** (`Layouts` registry keyed by `config.Nginx.Layout`): `SitesLayout` (sites-available/enabled symlinks) and `DirLayout` (confd/custom, `.disabled` suffix). A layout only adds ops to a `priv.Transaction`. Validation and reload are added by `Nginx`.
- **`templates.Source`**: local dir, git clone, plain dir, embedded built-ins. Resolution: local > config sources in order > builtin. `source/name` forces one.
- **`dns.Provider`** + `dns.Capabilities` + `dns.Register(info, factory)`. A factory gets `config.DNS.Providers[name]` (options) and `credentials.DNS[name]` (secrets) as `map[string]string`. The provider decodes its own keys.
- **`db.Engine` / `db.Conn`** + `db.Capabilities` + `db.Register(engine)`. `Profile.Engine` selects it (`""` = `mariadb`). Engine-specific settings go in `Profile.Options`. Row-edit SQL generation, identifier quoting and dump/import tools belong to the engine. Template DB provisioning is `db.Service.Provision`, which uses `Conn.CreateDatabase/CreateUser/Grant` (no raw SQL).
- **`api.Register[P, R]`**: typed handlers, strict JSON params decoding.
- **`system.Deps`**, **`priv.AllowedCommands`**, **`views.All`**.

## Error model and exit codes

`apperr.Error{Code, Kind, Message, Hint, Detail, Err, ShowUsage}`. Services return it, or wrap a cause with `apperr.Wrap`. An unknown error maps to exit 1.

| Code | Constructor | When |
|---|---|---|
| 0 | | success |
| 1 | `apperr.Failed`, `Wrap(General, …)` | anything else, including Ctrl+C (printed silently) |
| 2 | `apperr.BadArg` (+ `.WithUsage()` for arg errors) | bad args or flags, unknown site/profile/template, confirmation needed without a TTY, unsupported by provider/engine |
| 3 | `apperr.Invalid(detail, …)` | `nginx -t` failed; the change was restored. `Detail` holds the nginx output |
| 4 | `apperr.Sudo(…)` | sudo needs a password and there is no TTY (`sudo -n`) |
| 5 | `apperr.Missing(dep, system.OSInfo.InstallHint(dep))` | missing system tool |

CLI mapping (`cli/errors.go`): human output prints `Message`, an indented `Detail`, the `Hint`, and the usage block when `ShowUsage` is set, all on stderr. `--trace` adds the cause chain, and on a panic, the stack. With `--json`, `{"error": <apperr.Error>}` goes to stderr and stdout stays empty. The process exits with `Code`. The `__priv` helper exits with the same code, and the Sudo executor turns its JSON error back into `*apperr.Error`.

## `--json` contract

- Stdout carries exactly one JSON value: the service result struct or slice itself, with no envelope. Nil slices print as `[]`. It is indented when stdout is a TTY and compact otherwise.
- Streaming commands (`log -f`) print NDJSON, one value per line.
- All JSON tags are snake_case. Times are RFC 3339. Secrets are tagged `json:"-"`.
- `webman api <method> [JSON|-]` returns the same value the matching CLI command prints with `--json`.
- Progress sentences always go to stderr, so stdout stays parseable.

## Nothing blocks without a TTY

`Env.Interactive()` is true only when stdin and stdout are TTYs and `--no-input` is not set. When it is false:
- `Prompter.Confirm` fails with exit 2 and the hint "Pass --yes". `Input` returns the default, or exit 2 naming the flag.
- `EditBytes` fails with exit 2. Without a TTY, `site edit` has no non-editor path; use `api site.write`.
- sudo runs with `-n`. If a password is needed, it fails with exit 4 and the hint (`sudo -v`, or the NOPASSWD line below).
- No pager, and no follow unless `-f` is passed. With no args the TUI is not started; help is printed instead.
- Destructive commands always confirm unless `-y` is passed.

Optional sudoers line (this makes `webman` root-equivalent for that user, so say so in docs):
`user ALL=(root) NOPASSWD: /usr/local/bin/webman __priv`

## Privileged flow

Service → `priv.Transaction` (fluent: `Write/Symlink/Remove/Mkdir/Rename/Chown`, `ValidateWith("nginx","-t")`, `Then("systemctl","reload","nginx")`) → `Executor.Apply` → (non-root) `sudo [-n] webman __priv` with `Request{kind:"apply"}` on stdin → `history.Store.Begin/Add` snapshot → atomic ops → validate → on failure `Restore` + exit 3 → post → `Finish`. Rollback is `history.Service.Rollback` → `Backend.HistoryRollback`, which is itself recorded and validated. Reads (`ReadFile`, `Open`, `Follow`…) try the current user first and fall back to sudo only on EACCES.

TUI: before a privileged action, send `ui.PrivMsg`. The root runs `App.Priv.AuthCmd()` via `tea.ExecProcess` when `NeedsAuth`.

## Parcels (file ownership)

Builders fill `// TODO(builder)` bodies in files they own. Exported signatures and types in the skeleton are the contract. Don't change them in place. Report a needed change instead.

| Parcel | Agent | Owns |
|---|---|---|
| a. parser | builder-opus | `internal/nginx/parser/**` (+ `_test.go`) |
| b. priv + history | builder-opus | `internal/priv/**`, `internal/history/**`, `cli/history.go`, `api/history.go`, `tui/views/history.go` |
| c. nginx + analyze + system | builder | `internal/nginx/*.go`, `internal/nginx/analyze/**`, `internal/system/**`, `internal/webserver/server.go` (`Site.Domains` body only), `app/init.go`, `app/site.go`, `cli/{init,nginx,site}.go`, `api/{site,nginx}.go` |
| d. templates | builder | `internal/templates/**`, `templates/**`, `app/site_create.go`, `cli/{site_create,template}.go`, `api/template.go` |
| e. logs | builder | `internal/logs/**`, `cli/log.go`, `api/logs.go` |
| f. certs + dns service | builder | `internal/certs/**`, `internal/dns/*.go`, `cli/{cert,dns}.go`, `api/{cert,dns}.go` |
| f2. cloudflare provider | builder | `internal/dns/cloudflare/**` |
| g. db service | builder | `internal/db/*.go`, `cli/db.go`, `api/db.go` |
| g2. mariadb engine | builder-opus | `internal/db/mysql/**` |
| h. cli core | builder | `cli/{root,env,output,prompt,errors,help,editor,system,config}.go`, `config/keys.go`, `api/registry.go`, `api/system.go` |
| i. tui | builder | `internal/tui/**` except `views/history.go` |

**Main session only:** `go.mod`/`go.sum`, `Makefile`, `set_version.sh`, `internal/app/app.go`, `internal/config/{config,credentials,paths}.go`, `internal/apperr/**`, `internal/progress/**`, `internal/buildinfo/**`, `internal/webserver/server.go` (types), `STRUCTURE.md`.

The domain packages are vertical slices (service + `cli/<area>.go` + `api/<area>.go`), so each builder can verify its own commands end to end once (h) and (b) land. Until then the cli core in the skeleton already works: help, version, errors, `--json`, Printer and Confirm are implemented.

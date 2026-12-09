# Built-in templates

Embedded into the binary. One directory per template:

```
<name>/
  template.yaml      manifest (see internal/templates/manifest.go)
  vhost.conf.tmpl    nginx vhost, text/template with RenderContext
  files/             optional scaffold copied into the web root on --init
```

Built-ins: `static`, `php` (PHP-FPM), `proxy` (reverse proxy with WebSocket support, `upstream_port`) and `spa`.
Bigger stacks (Laravel, WordPress, Node) live in the webman-templates git repository.

## Init steps and secrets

Init steps run through `sh -c` in the web root, as your user (never root). The `run` text is rendered first,
so quote every value you put into it: `{{ shquote .Vars.name }}`.

Never render secrets with `{{ }}` into `run`: the command line is visible to every user in `ps`. Read them from
the environment instead. Every step gets `WEBMAN_DOMAIN` and `WEBMAN_ROOT`, and, when the template's database was
provisioned, `WEBMAN_DB_NAME`, `WEBMAN_DB_USER`, `WEBMAN_DB_PASSWORD`, `WEBMAN_DB_HOST` and `WEBMAN_DB_PORT`
(use them as `"$WEBMAN_DB_PASSWORD"`). The `database.env` values written to the env file are the exception: they
never touch a command line.

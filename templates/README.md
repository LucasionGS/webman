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

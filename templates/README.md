# Built-in templates

Embedded into the binary. One directory per template:

```
<name>/
  template.yaml      manifest (see internal/templates/manifest.go)
  vhost.conf.tmpl    nginx vhost, text/template with RenderContext
  files/             optional scaffold copied into the web root on --init
```

Planned: `static`, `php-fpm`, `reverse-proxy`, `spa`, `laravel`, `node-pm2`.

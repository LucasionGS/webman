package templates

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// copyTree copies every file of src into dir (created as needed), keeping the
// executable bits. Used by `template new --from`.
func copyTree(src fs.FS, dir string) error {
	return fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dest := filepath.Join(dir, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		data, err := fs.ReadFile(src, p)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if info, err := d.Info(); err == nil && info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		return os.WriteFile(dest, data, mode)
	})
}

const skeletonManifest = `# Template manifest. Check it with: webman template validate <DIR>
name: %s
description: Describe what this template sets up

requires:
  vhost: []   # system dependencies the vhost needs, e.g. [php-fpm]
  init: []    # dependencies only --init needs, e.g. [php, composer]

# Variables are available as {{ .Vars.<name> }} in the vhost, init steps and files.
# Add a prompt to be asked for it interactively; give it a default or mark it required.
variables: []
#  - { name: root_subdir, prompt: "Public directory", default: public }

# Steps run with --init, in the web root, as your user, through sh -c.
init: []
#  - run: echo "Hello from {{ .Domain }}"
#    name: Say hello

# database:
#   create: true
#   env_file: .env
#   env: { DB_DATABASE: "{{ .DB.Name }}", DB_USERNAME: "{{ .DB.User }}", DB_PASSWORD: "{{ .DB.Password }}" }
`

const skeletonVhost = `# Static site. See the built-in templates for more: webman template show static
server {
    listen 80;
    listen [::]:80;
    server_name {{ .Domain }}{{ range .Aliases }} {{ . }}{{ end }};

    root {{ .Root }};
    index index.html;

    access_log {{ .AccessLog }};
    error_log {{ .ErrorLog }};

    location / {
        try_files $uri $uri/ =404;
    }
}
`

// writeSkeleton creates a minimal template directory.
func writeSkeleton(dir, name string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(fmt.Sprintf(skeletonManifest, name)), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, VhostFile), []byte(skeletonVhost), 0o644)
}

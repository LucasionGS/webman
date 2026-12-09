// Package buildinfo holds values stamped in at build time with `-ldflags -X`.
// It is a leaf package: anything may import it.
package buildinfo

import "runtime"

// Version is the webman version. The Makefile overrides it with `-X`; the
// literal here is kept in sync with ipm-package.yaml by set_version.sh.
var Version = "0.1.0"

// DefaultTemplateRepo is the git URL of the default template source. It is
// written into config.yaml on init, after which the user can remove it like
// any other source.
var DefaultTemplateRepo = "https://github.com/LucasionGS/webman-templates.git"

// Platform returns the IPM platform string for the running binary, e.g.
// `linux_x64` or `linux_arm64`.
func Platform() string {
	arch := runtime.GOARCH
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "x86"
	}
	return runtime.GOOS + "_" + arch
}

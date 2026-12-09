// Package buildinfo holds values stamped in at build time with `-ldflags -X`.
// It is a leaf package: anything may import it.
package buildinfo

import "runtime"

// Version is the webman version: the single source of truth, set by
// set_version.sh and read by the Makefile, which also stamps it in with `-X`.
var Version = "0.1.0"

// DefaultTemplateRepo is the git URL of the default template source. It is
// written into config.yaml on init, after which the user can remove it like
// any other source.
var DefaultTemplateRepo = "https://github.com/LucasionGS/webman-templates.git"

// ReleaseRepo is the GitHub repository (`owner/name`) that `webman update`
// and install.sh take releases from.
var ReleaseRepo = "LucasionGS/webman"

// ReleaseAPI is the GitHub API base URL used to look up releases. Test builds
// point it at a mock server with `-X`; nothing at runtime can change it.
var ReleaseAPI = "https://api.github.com"

// ReleaseWeb is the GitHub web base URL. Release downloads and the
// `releases/latest` redirect live here, outside the API's rate limit. Test
// builds point it at a mock server with `-X`.
var ReleaseWeb = "https://github.com"

// Platform returns the platform string for the running binary, e.g.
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

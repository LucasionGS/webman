// Package system wraps the host OS: distro detection, package install hints,
// running external commands, systemd, users/groups, TTY detection and the
// public IP. It imports only apperr, progress and config. It never needs
// root; privileged commands go through priv.
package system

import (
	"os"
)

// Family is the distro family, which decides the package manager.
type Family string

const (
	FamilyArch    Family = "arch"    // /etc/arch-release, pacman
	FamilyDebian  Family = "debian"  // /etc/debian_version, apt (Debian and Ubuntu)
	FamilyUnknown Family = "unknown" // no hints; install hints fall back to generic text
)

// OSInfo describes the running distro.
type OSInfo struct {
	Family     Family `json:"family"`
	ID         string `json:"id"`          // ID from /etc/os-release, e.g. "arch", "debian", "ubuntu"
	PrettyName string `json:"pretty_name"` // PRETTY_NAME from /etc/os-release
}

// DetectOS identifies the distro from /etc/arch-release, /etc/debian_version and /etc/os-release.
func DetectOS() OSInfo {
	// TODO(builder): parse /etc/os-release for ID and PRETTY_NAME.
	info := OSInfo{Family: FamilyUnknown}
	if _, err := os.Stat("/etc/arch-release"); err == nil {
		info.Family = FamilyArch
	} else if _, err := os.Stat("/etc/debian_version"); err == nil {
		info.Family = FamilyDebian
	}
	return info
}

// IsRoot reports whether the process runs with euid 0.
func IsRoot() bool { return os.Geteuid() == 0 }

// CurrentUser returns the invoking user's name. Under sudo it returns $SUDO_USER.
func CurrentUser() string {
	if u := os.Getenv("SUDO_USER"); u != "" {
		return u
	}
	// TODO(builder): os/user.Current().Username with $USER fallback.
	return os.Getenv("USER")
}

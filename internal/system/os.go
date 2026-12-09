// Package system wraps the host OS: distro detection, package install hints,
// running external commands, systemd, users/groups, TTY detection and the
// public IP. It imports only apperr, progress and config. It never needs
// root; privileged commands go through priv.
package system

import (
	"bufio"
	"os"
	osuser "os/user"
	"strings"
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
	info := OSInfo{Family: FamilyUnknown}
	if _, err := os.Stat("/etc/arch-release"); err == nil {
		info.Family = FamilyArch
	} else if _, err := os.Stat("/etc/debian_version"); err == nil {
		info.Family = FamilyDebian
	}
	info.ID, info.PrettyName = readOSRelease("/etc/os-release")
	return info
}

// readOSRelease returns ID and PRETTY_NAME from an os-release file ("" when unreadable).
func readOSRelease(path string) (id, pretty string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, value, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"'`)
		switch key {
		case "ID":
			id = value
		case "PRETTY_NAME":
			pretty = value
		}
	}
	return id, pretty
}

// IsRoot reports whether the process runs with euid 0.
func IsRoot() bool { return os.Geteuid() == 0 }

// CurrentUser returns the invoking user's name. Under sudo it returns $SUDO_USER.
func CurrentUser() string {
	if u := os.Getenv("SUDO_USER"); u != "" {
		return u
	}
	if u, err := osuser.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return os.Getenv("USER")
}

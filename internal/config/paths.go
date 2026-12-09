package config

import (
	"os"
	"path/filepath"
	"strings"
)

// EnvConfigDir overrides the config directory when set.
const EnvConfigDir = "WEBMAN_CONFIG"

// Paths are the on-disk locations of webman's own files.
type Paths struct {
	Dir             string `json:"dir"`              // ~/.webman, /etc/webman as root, or $WEBMAN_CONFIG
	ConfigFile      string `json:"config_file"`      // <Dir>/config.yaml
	CredentialsFile string `json:"credentials_file"` // <Dir>/credentials.yaml (0600)
	TemplatesDir    string `json:"templates_dir"`    // <Dir>/templates (local templates)
	SourcesDir      string `json:"sources_dir"`      // <Dir>/sources (git source clones, one dir per source name)
	SQLHistoryFile  string `json:"sql_history_file"` // <Dir>/sql_history (JSON lines)
}

// ResolvePaths returns the paths for the current process: $WEBMAN_CONFIG if
// set, /etc/webman when running as root, ~/.webman otherwise.
func ResolvePaths() Paths {
	if dir := os.Getenv(EnvConfigDir); dir != "" {
		return PathsIn(dir)
	}
	if os.Geteuid() == 0 {
		return PathsIn("/etc/webman")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "."
	}
	return PathsIn(filepath.Join(home, ".webman"))
}

// PathsIn returns the paths rooted at dir.
func PathsIn(dir string) Paths {
	return Paths{
		Dir:             dir,
		ConfigFile:      filepath.Join(dir, "config.yaml"),
		CredentialsFile: filepath.Join(dir, "credentials.yaml"),
		TemplatesDir:    filepath.Join(dir, "templates"),
		SourcesDir:      filepath.Join(dir, "sources"),
		SQLHistoryFile:  filepath.Join(dir, "sql_history"),
	}
}

func expand(pattern, placeholder, value string) string {
	return strings.ReplaceAll(pattern, placeholder, value)
}

func containsPlaceholder(pattern, placeholder string) bool {
	return strings.Contains(pattern, placeholder)
}

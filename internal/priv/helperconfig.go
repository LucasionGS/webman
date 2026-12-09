package priv

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/LucasionGS/webman/internal/apperr"
	"go.yaml.in/yaml/v3"
)

// HelperConfigFile holds the root side's own settings. It is optional and
// must be root-owned and not writable by others, because the helper trusts
// nothing the unprivileged caller sends about history.
//
// Example:
//
//	keep: 50                       # history entries kept (minimum 5)
//	max_snapshot_bytes: 268435456  # largest snapshot of a recursive removal
const HelperConfigFile = "/etc/webman/helper.yaml"

// Defaults and limits for HelperConfigFile.
const (
	DefaultHistoryKeep      = 50
	MinHistoryKeep          = 5
	DefaultMaxSnapshotBytes = 256 << 20
)

// helperConfig is the content of HelperConfigFile.
type helperConfig struct {
	Keep             int   `yaml:"keep"`
	MaxSnapshotBytes int64 `yaml:"max_snapshot_bytes"`
}

// loadHelperConfig reads HelperConfigFile, falling back to the defaults when it is missing.
func loadHelperConfig() (helperConfig, error) {
	cfg := helperConfig{Keep: DefaultHistoryKeep, MaxSnapshotBytes: DefaultMaxSnapshotBytes}
	data, err := os.ReadFile(HelperConfigFile)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, apperr.Wrap(apperr.General, err, "Could not read %s.", HelperConfigFile)
	}
	if err := trustedFile(HelperConfigFile); err != nil {
		return cfg, apperr.Wrap(apperr.General, err, "%s is not protected.", HelperConfigFile).
			WithHint("Make it root-owned and not writable by others: sudo chown root:root %s && sudo chmod 644 %s", HelperConfigFile, HelperConfigFile)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return cfg, apperr.Wrap(apperr.General, err, "Invalid %s.", HelperConfigFile)
	}
	cfg.Keep = max(cfg.Keep, MinHistoryKeep)
	if cfg.MaxSnapshotBytes <= 0 {
		cfg.MaxSnapshotBytes = DefaultMaxSnapshotBytes
	}
	return cfg, nil
}

// snapshotBudget returns the most bytes a snapshot may take: the configured
// maximum, and at most half the free space on the history filesystem.
func (c helperConfig) snapshotBudget(historyDir string) int64 {
	budget := c.MaxSnapshotBytes
	dir := historyDir
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err == nil {
			return min(budget, int64(st.Bavail)*int64(st.Bsize)/2)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return budget
		}
		dir = parent
	}
}

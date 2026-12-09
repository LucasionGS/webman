package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LucasionGS/webman/internal/apperr"
)

// ReadRaw returns the bytes of a config file, for `config edit`.
func ReadRaw(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", path)
	}
	return data, nil
}

// SaveRaw validates data as a config.yaml (see Validate) and replaces path
// with it atomically: a random temp file in the same directory is written,
// synced and renamed over path. An existing file keeps its mode; a new one
// gets 0644. Nothing is written when validation fails.
func SaveRaw(path string, data []byte) error {
	if _, err := Validate(data); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", path)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to write %s.", path)
	}
	tmpName := tmp.Name()
	cleanup := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return apperr.Wrap(apperr.General, cause, "Failed to write %s.", path)
	}
	if _, err := tmp.Write(data); err != nil {
		return cleanup(err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return cleanup(err)
	}
	if err := tmp.Sync(); err != nil {
		return cleanup(err)
	}
	if err := tmp.Close(); err != nil {
		return cleanup(err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return cleanup(err)
	}
	return nil
}

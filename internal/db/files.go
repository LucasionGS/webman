package db

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
)

// ErrFileExists is wrapped by DumpToFile when the target exists and overwrite
// is false, so front ends can ask and retry with errors.Is.
var ErrFileExists = errors.New("file exists")

// isGzip reports whether a path names a gzip file (by extension).
func isGzip(path string) bool { return strings.HasSuffix(strings.ToLower(path), ".gz") }

// DumpToFile writes an SQL dump of db to path, gzipped when path ends in
// .gz. The dump goes to a 0600 temp file in the same directory that is renamed
// over path only when complete, so a failed dump never leaves a partial file.
// An existing path is an error wrapping ErrFileExists unless overwrite is set.
func (s *Service) DumpToFile(ctx context.Context, profile, db, path string, overwrite bool, sink progress.Sink) (*DumpFile, error) {
	if path == "" {
		return nil, apperr.BadArg("No output file given.").WithUsage()
	}
	if fi, err := os.Stat(path); err == nil {
		if fi.IsDir() {
			return nil, apperr.BadArg("%s is a directory.", path)
		}
		if !overwrite {
			return nil, apperr.Wrap(apperr.BadArgs, ErrFileExists, "%s already exists.", path).
				WithHint("Pass --yes to overwrite it, or choose another file.")
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.part") // mode 0600: dumps hold data
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to create a file next to %s.", path)
	}
	defer os.Remove(tmp.Name()) // no-op after the rename

	bw := bufio.NewWriterSize(tmp, 1<<20)
	var w io.Writer = bw
	var zw *gzip.Writer
	if isGzip(path) {
		zw = gzip.NewWriter(bw)
		w = zw
	}
	dumpErr := s.Dump(ctx, profile, db, w, sink)
	var closeErrs []error
	if zw != nil {
		closeErrs = append(closeErrs, zw.Close())
	}
	closeErrs = append(closeErrs, bw.Flush(), tmp.Close())
	if dumpErr != nil {
		return nil, dumpErr
	}
	if err := errors.Join(closeErrs...); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to write %s.", path)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to move the dump to %s.", path)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Failed to read %s.", path)
	}
	return &DumpFile{Database: db, File: path, Bytes: fi.Size(), Gzip: zw != nil}, nil
}

// ImportFile loads an SQL file into db, gunzipping it when path ends in .gz.
func (s *Service) ImportFile(ctx context.Context, profile, db, path string, opts ImportOptions, sink progress.Sink) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return apperr.BadArg("File %s does not exist.", path)
	}
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Failed to open %s.", path)
	}
	defer f.Close()
	var r io.Reader = bufio.NewReaderSize(f, 1<<20)
	if isGzip(path) {
		zr, err := gzip.NewReader(r)
		if err != nil {
			return apperr.Wrap(apperr.BadArgs, err, "%s is not a valid gzip file.", path)
		}
		defer zr.Close()
		r = zr
	}
	return s.Import(ctx, profile, db, r, opts, sink)
}

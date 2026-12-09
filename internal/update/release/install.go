package release

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/textx"
)

// smokeTimeout bounds `<new binary> version --json`.
const smokeTimeout = 20 * time.Second

// Installed reports a completed self-update.
type Installed struct {
	Version string `json:"version"` // the version now installed, without `v`
	Tag     string `json:"tag"`
	Path    string `json:"path"` // the replaced executable (symlinks resolved)
	SHA256  string `json:"sha256"`
}

// Executable returns the running binary's path with symlinks resolved, so a
// `wm` symlink keeps pointing at the replaced file.
func Executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Could not find the webman executable.")
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", apperr.Wrap(apperr.General, err, "Could not resolve the webman executable %s.", p)
	}
	return resolved, nil
}

// DirWritable reports whether the current user may create and rename files
// in the directory holding path.
func DirWritable(path string) bool {
	return syscall.Access(filepath.Dir(path), 0x2 /* W_OK */) == nil
}

// ParseSums parses a `sha256sum` file: `<64 hex>  <name>` per line (a `*`
// before the name marks binary mode). It returns name → lower-case hex.
func ParseSums(data []byte) (map[string]string, error) {
	sums := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Example:
		// 3b1f...e0c2  webman-linux_x64
		hash, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimLeft(name, " "), "*")
		if !ok || name == "" || len(hash) != sha256.Size*2 {
			return nil, fmt.Errorf("line %d is not in sha256sum format", n)
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return nil, fmt.Errorf("line %d has an invalid hash", n)
		}
		sums[name] = strings.ToLower(hash)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(sums) == 0 {
		return nil, errors.New("the file is empty")
	}
	return sums, nil
}

// Install downloads rel's binary for platform, verifies it against the
// release's SHA256SUMS, smoke-tests it and atomically renames it over
// target (a resolved executable path). The temp file lives next to target
// so the rename stays on one filesystem; it is removed on any failure, and
// target is untouched unless every check passed.
func (c *Client) Install(ctx context.Context, rel *Release, platform, target string, sink progress.Sink) (*Installed, error) {
	sink = progress.Or(sink)
	asset, err := rel.BinaryAsset(platform)
	if err != nil {
		return nil, err
	}
	sumsAsset := rel.Asset(SumsAsset)
	if sumsAsset == nil {
		return nil, apperr.Failed("webman %s has no %s file, so its download cannot be verified.", rel.Version(), SumsAsset).
			WithHint("See %s.", c.ReleasesURL())
	}
	st, err := os.Stat(target)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not read the webman executable %s.", target)
	}
	if !st.Mode().IsRegular() {
		return nil, apperr.Failed("%s is not a regular file, so it cannot be replaced.", target)
	}

	sink.Step(fmt.Sprintf("Downloading webman %s for %s...", rel.Version(), platform))
	sumsData, err := c.downloadBytes(ctx, sumsAsset, maxSumsSize)
	if errors.Is(err, errNotFound) {
		return nil, c.tagNotFound(rel.TagName)
	}
	if err != nil {
		return nil, err
	}
	sums, err := ParseSums(sumsData)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "The release's %s file is invalid.", SumsAsset).WithDetail(err.Error())
	}
	want, ok := sums[asset.Name]
	if !ok { // SHA256SUMS lists every binary the release workflow built
		return nil, apperr.Failed("webman %s has no build for this platform (%s).", rel.Version(), platform).
			WithHint("See %s.", textx.Safe(rel.HTMLURL))
	}

	tmp, err := os.CreateTemp(filepath.Dir(target), ".webman-update-*")
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not create a temporary file next to %s.", target)
	}
	tmpPath := tmp.Name()
	installed := false
	defer func() {
		if !installed {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	err = c.download(ctx, asset, maxBinarySize, io.MultiWriter(tmp, h))
	if errors.Is(err, errNotFound) {
		err = apperr.Failed("webman %s has no build for this platform (%s).", rel.Version(), platform).
			WithHint("See %s.", textx.Safe(rel.HTMLURL))
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil && cerr != nil {
		err = apperr.Wrap(apperr.General, cerr, "Could not write %s.", tmpPath)
	}
	if err != nil {
		return nil, err
	}

	sink.Step("Verifying the checksum...")
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return nil, apperr.Failed("The downloaded %s does not match its checksum, so it was not installed.", asset.Name).
			WithDetail(fmt.Sprintf("expected %s\ngot      %s", want, got)).
			WithHint("Try again; if it keeps failing, report it at https://github.com/%s/issues.", c.Repo)
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not make %s executable.", tmpPath)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		// Keep the owner of the file being replaced; only root can give it away.
		if err := os.Lchown(tmpPath, int(sys.Uid), int(sys.Gid)); err != nil && !errors.Is(err, fs.ErrPermission) {
			return nil, apperr.Wrap(apperr.General, err, "Could not set the owner of %s.", tmpPath)
		}
	}

	sink.Step("Testing the new binary...")
	if err := smokeTest(ctx, tmpPath, rel.Version()); err != nil {
		return nil, err
	}

	sink.Step(fmt.Sprintf("Replacing %s...", target))
	if err := os.Rename(tmpPath, target); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not replace %s.", target)
	}
	installed = true
	if dir, err := os.Open(filepath.Dir(target)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return &Installed{Version: rel.Version(), Tag: rel.TagName, Path: target, SHA256: got}, nil
}

// downloadBytes downloads a small asset into memory.
func (c *Client) downloadBytes(ctx context.Context, a *Asset, limit int64) ([]byte, error) {
	var buf bytes.Buffer
	if err := c.download(ctx, a, limit, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// download streams an asset into w. Downloads larger than limit are refused.
func (c *Client) download(ctx context.Context, a *Asset, limit int64, w io.Writer) error {
	u, err := url.Parse(a.DownloadURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return apperr.Failed("The release asset %s has an invalid download URL.", a.Name)
	}
	if c.secure() && u.Scheme != "https" {
		return apperr.Failed("Refusing to download %s over plain http.", a.Name)
	}
	if a.Size > limit {
		return apperr.Failed("The release asset %s is too large (%d bytes).", a.Name, a.Size)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return apperr.Wrap(apperr.General, err, "Invalid download URL for %s.", a.Name)
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return apperr.Wrap(apperr.General, errNotFound, "%s was not found (HTTP 404).", a.Name)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return statusError(resp, body)
	}

	n, err := io.Copy(writeErrs{w}, io.LimitReader(resp.Body, limit+1))
	var we writeErr
	switch {
	case errors.As(err, &we):
		return apperr.Wrap(apperr.General, we.err, "Could not save the download of %s.", a.Name)
	case err != nil:
		return c.netError(req, err)
	case n > limit:
		return apperr.Failed("The download of %s is larger than %d bytes and was stopped.", a.Name, limit)
	}
	return nil
}

// writeErrs marks errors from the destination writer so download can tell
// a full disk from a dropped connection.
type writeErrs struct{ w io.Writer }

type writeErr struct{ err error }

func (e writeErr) Error() string { return e.err.Error() }

func (w writeErrs) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, writeErr{err}
	}
	return n, nil
}

// smokeTest runs `<path> version --json` and checks the reported version.
func smokeTest(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, smokeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version", "--json")
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "NO_COLOR=1"}
	cmd.Dir = "/"
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	fail := func(msg string, args ...any) error {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		detail = textx.Safe(detail)
		e := apperr.Failed(msg, args...).WithHint("The current webman was left unchanged.")
		if detail != "" {
			e = e.WithDetail(detail)
		}
		return e
	}
	if err != nil {
		return fail("The new binary failed to run (%v), so it was not installed.", err)
	}
	var info struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		return fail("The new binary printed unexpected output for `version --json`, so it was not installed.")
	}
	if info.Version != version {
		return fail("The new binary reports version %q instead of %q, so it was not installed.", textx.Safe(info.Version), version)
	}
	return nil
}

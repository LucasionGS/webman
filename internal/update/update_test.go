package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/update/release"
)

// fakeBinary is a stand-in webman that answers `version --json`.
func fakeBinary(version string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = version ] && [ \"$2\" = --json ]; then echo '{\"version\":\"%s\",\"platform\":\"linux_x64\"}'; exit 0; fi\nexit 1\n", version))
}

// mockRelease serves /repos/<repo>/releases/{latest,tags/<tag>} for one
// release plus its assets. badSum serves a wrong hash in SHA256SUMS.
type mockRelease struct {
	tag      string
	binary   []byte
	badSum   bool
	status   int // non-zero: every API call answers with this status
	requests []string
	agents   []string
}

func (m *mockRelease) server(t *testing.T, platform string) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.requests = append(m.requests, r.URL.Path)
		m.agents = append(m.agents, r.UserAgent())
		asset := "webman-" + platform
		sum := sha256.Sum256(m.binary)
		hash := hex.EncodeToString(sum[:])
		if m.badSum {
			hash = strings.Repeat("0", 64)
		}
		switch r.URL.Path {
		case "/repos/test/webman/releases/latest", "/repos/test/webman/releases/tags/" + m.tag:
			if m.status != 0 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", "1900000000")
				w.WriteHeader(m.status)
				_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name":     m.tag,
				"html_url":     "https://github.com/test/webman/releases/" + m.tag,
				"body":         "## Changes\n- Things",
				"published_at": "2026-12-01T10:00:00Z",
				"assets": []map[string]any{
					{"name": asset, "size": len(m.binary), "browser_download_url": srv.URL + "/dl/" + asset},
					{"name": "SHA256SUMS", "size": 100, "browser_download_url": srv.URL + "/dl/SHA256SUMS"},
				},
			})
		case "/dl/" + asset:
			_, _ = w.Write(m.binary)
		case "/dl/SHA256SUMS":
			fmt.Fprintf(w, "%s  %s\n", hash, asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fakeExec records SelfUpdate calls; every other Executor method panics.
type fakeExec struct {
	priv.Executor
	tags []string
}

func (f *fakeExec) SelfUpdate(ctx context.Context, tag string, sink progress.Sink) (*release.Installed, error) {
	f.tags = append(f.tags, tag)
	return &release.Installed{Version: strings.TrimPrefix(tag, "v"), Tag: tag, Path: "/usr/local/bin/webman"}, nil
}

// newTestService builds a Service against srv with a fake executable at exe.
func newTestService(srv *httptest.Server, current, exe string, ex priv.Executor) *Service {
	c := release.NewClient()
	c.API = srv.URL
	c.Repo = "test/webman"
	return &Service{
		exec:       ex,
		client:     c,
		current:    current,
		platform:   "linux_x64",
		executable: func() (string, error) { return exe, nil },
	}
}

// installExe writes the "current" binary into a temp dir and returns its path.
func installExe(t *testing.T, dir string) string {
	exe := filepath.Join(dir, "webman")
	if err := os.WriteFile(exe, fakeBinary("0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestInstallFlow(t *testing.T) {
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.2.0")}
	srv := m.server(t, "linux_x64")
	dir := t.TempDir()
	exe := installExe(t, dir)
	link := filepath.Join(dir, "wm")
	if err := os.Symlink("webman", link); err != nil {
		t.Fatal(err)
	}
	s := newTestService(srv, "0.1.0", exe, &fakeExec{})

	check, err := s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !check.UpdateAvailable || check.Latest != "0.2.0" || check.Tag != "v0.2.0" || !check.PlatformBuild || check.Notes == "" {
		t.Fatalf("Check = %+v", check)
	}

	var steps []string
	res, err := s.Install(context.Background(), nil, progress.Funcs{OnStep: func(msg string) { steps = append(steps, msg) }})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Sudo || res.Previous != "0.1.0" || res.Version != "0.2.0" || res.Path != exe {
		t.Fatalf("Install = %+v", res)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != string(m.binary) {
		t.Fatal("the executable was not replaced")
	}
	st, _ := os.Stat(exe)
	if st.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v, want 0755", st.Mode().Perm())
	}
	if target, err := os.Readlink(link); err != nil || target != "webman" {
		t.Errorf("symlink = %q, %v", target, err)
	}
	if len(steps) == 0 || !strings.HasPrefix(steps[0], "Downloading webman 0.2.0 for linux_x64") {
		t.Errorf("steps = %q", steps)
	}
	assertNoTemp(t, dir)
	for _, ua := range m.agents {
		if !strings.HasPrefix(ua, "webman/") {
			t.Errorf("User-Agent = %q", ua)
		}
	}

	// Already up to date: no download, no change.
	s.current = "0.2.0"
	m.requests = nil
	res, err = s.Install(context.Background(), &InstallOptions{}, nil)
	if err != nil || res.Updated {
		t.Fatalf("up-to-date Install = %+v, %v", res, err)
	}
	for _, r := range m.requests {
		if strings.HasPrefix(r, "/dl/") {
			t.Errorf("downloaded %s while up to date", r)
		}
	}
}

func TestInstallBadChecksum(t *testing.T) {
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.2.0"), badSum: true}
	srv := m.server(t, "linux_x64")
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := newTestService(srv, "0.1.0", exe, &fakeExec{})

	_, err := s.Install(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "does not match its checksum") {
		t.Fatalf("err = %v, want a checksum error", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(fakeBinary("0.1.0")) {
		t.Fatal("the executable changed after a failed checksum")
	}
	assertNoTemp(t, dir)
}

func TestInstallSmokeTestMismatch(t *testing.T) {
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.3.0")}
	srv := m.server(t, "linux_x64")
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := newTestService(srv, "0.1.0", exe, &fakeExec{})

	_, err := s.Install(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "reports version") {
		t.Fatalf("err = %v, want a version mismatch", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != string(fakeBinary("0.1.0")) {
		t.Fatal("the executable changed after a failed smoke test")
	}
	assertNoTemp(t, dir)
}

func TestInstallNoPlatformBuild(t *testing.T) {
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.2.0")}
	srv := m.server(t, "linux_arm64")
	dir := t.TempDir()
	s := newTestService(srv, "0.1.0", installExe(t, dir), &fakeExec{})
	_, err := s.Install(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no build for this platform") {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallThroughHelper(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.2.0")}
	srv := m.server(t, "linux_x64")
	dir := t.TempDir()
	exe := installExe(t, dir)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	ex := &fakeExec{}
	s := newTestService(srv, "0.1.0", exe, ex)

	res, err := s.Install(context.Background(), &InstallOptions{Version: "0.2.0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Sudo || !res.Updated || len(ex.tags) != 1 || ex.tags[0] != "v0.2.0" {
		t.Fatalf("Install = %+v, helper tags = %q", res, ex.tags)
	}
}

func TestAPIErrors(t *testing.T) {
	m := &mockRelease{tag: "v0.2.0", binary: fakeBinary("0.2.0"), status: http.StatusForbidden}
	srv := m.server(t, "linux_x64")
	s := newTestService(srv, "0.1.0", "/nonexistent", &fakeExec{})
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("rate limit err = %v", err)
	}

	m.status = 0
	m.tag = "v9.9.9" // the server no longer knows v0.5.0
	if _, err := s.Resolve(context.Background(), "0.5.0"); apperr.CodeOf(err) != apperr.BadArgs || !strings.Contains(err.Error(), "was not found") {
		t.Errorf("missing tag err = %v", err)
	}
	if _, err := s.Resolve(context.Background(), "latest"); apperr.CodeOf(err) != apperr.BadArgs {
		t.Errorf("bad version err = %v", err)
	}

	empty := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(empty.Close)
	s = newTestService(empty, "0.1.0", "/nonexistent", &fakeExec{})
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "No webman releases") {
		t.Errorf("no releases err = %v", err)
	}

	empty.Close()
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "Could not reach") {
		t.Errorf("unreachable err = %v", err)
	}
}

func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, ".webman-update-*"))
	if len(matches) > 0 {
		t.Errorf("temp files left behind: %q", matches)
	}
}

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
	"sync"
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

// mock is GitHub for one release of test/webman: an API server and a web
// server, like api.github.com and github.com.
type mock struct {
	tag      string
	binary   []byte
	platform string // the platform the release has a binary for

	badSum      bool   // SHA256SUMS holds a wrong hash
	apiStatus   int    // non-zero: every API call answers with this status (403 = rate limited)
	webLocation string // overrides the releases/latest redirect target

	mu       sync.Mutex
	apiCalls []string
	webCalls []string
	agents   []string

	api, web *httptest.Server
}

func newMock(t *testing.T, tag string, binary []byte) *mock {
	m := &mock{tag: tag, binary: binary, platform: "linux_x64"}
	m.api = httptest.NewServer(http.HandlerFunc(m.serveAPI))
	m.web = httptest.NewServer(http.HandlerFunc(m.serveWeb))
	t.Cleanup(m.api.Close)
	t.Cleanup(m.web.Close)
	return m
}

func (m *mock) record(calls *[]string, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	*calls = append(*calls, r.Method+" "+r.URL.Path)
	m.agents = append(m.agents, r.UserAgent())
}

func (m *mock) serveAPI(w http.ResponseWriter, r *http.Request) {
	m.record(&m.apiCalls, r)
	if m.apiStatus != 0 {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1900000000")
		w.WriteHeader(m.apiStatus)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		return
	}
	if r.URL.Path != "/repos/test/webman/releases/latest" {
		http.NotFound(w, r)
		return
	}
	dl := m.web.URL + "/test/webman/releases/download/" + m.tag + "/"
	_ = json.NewEncoder(w).Encode(map[string]any{
		"tag_name":     m.tag,
		"html_url":     m.web.URL + "/test/webman/releases/tag/" + m.tag,
		"body":         "## Changes\n- Things",
		"published_at": "2026-12-01T10:00:00Z",
		"assets": []map[string]any{
			{"name": "webman-" + m.platform, "size": len(m.binary), "browser_download_url": dl + "webman-" + m.platform},
			{"name": "SHA256SUMS", "size": 100, "browser_download_url": dl + "SHA256SUMS"},
		},
	})
}

func (m *mock) serveWeb(w http.ResponseWriter, r *http.Request) {
	m.record(&m.webCalls, r)
	asset := "webman-" + m.platform
	base := "/test/webman/releases/"
	switch r.URL.Path {
	case base + "latest":
		loc := m.webLocation
		if loc == "" {
			loc = m.web.URL + base + "tag/" + m.tag
		}
		http.Redirect(w, r, loc, http.StatusFound)
	case base + "tag/" + m.tag:
		w.WriteHeader(http.StatusOK)
	case base + "download/" + m.tag + "/" + asset:
		_, _ = w.Write(m.binary)
	case base + "download/" + m.tag + "/SHA256SUMS":
		sum := sha256.Sum256(m.binary)
		hash := hex.EncodeToString(sum[:])
		if m.badSum {
			hash = strings.Repeat("0", 64)
		}
		fmt.Fprintf(w, "%s  %s\n", hash, asset)
	default:
		http.NotFound(w, r)
	}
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

// service builds a Service against the mock with a fake executable at exe.
func (m *mock) service(current, exe string, ex priv.Executor) *Service {
	c := release.NewClient()
	c.API = m.api.URL
	c.Web = m.web.URL
	c.Repo = "test/webman"
	return &Service{
		exec:       ex,
		client:     c,
		current:    current,
		platform:   "linux_x64",
		executable: func() (string, error) { return exe, nil },
	}
}

// installExe writes the "current" binary into dir and returns its path.
func installExe(t *testing.T, dir string) string {
	exe := filepath.Join(dir, "webman")
	if err := os.WriteFile(exe, fakeBinary("0.1.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestInstallFlow(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	dir := t.TempDir()
	exe := installExe(t, dir)
	link := filepath.Join(dir, "wm")
	if err := os.Symlink("webman", link); err != nil {
		t.Fatal(err)
	}
	s := m.service("0.1.0", exe, &fakeExec{})

	check, err := s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !check.UpdateAvailable || check.Latest != "0.2.0" || check.Tag != "v0.2.0" || !check.PlatformBuild || check.Notes == "" || check.Source != "api" || check.PublishedAt == nil {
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
	m.webCalls = nil
	res, err = s.Install(context.Background(), &InstallOptions{}, nil)
	if err != nil || res.Updated {
		t.Fatalf("up-to-date Install = %+v, %v", res, err)
	}
	for _, c := range m.webCalls {
		if strings.Contains(c, "/download/") {
			t.Errorf("downloaded %s while up to date", c)
		}
	}
}

func TestRateLimitFallsBackToWeb(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	m.apiStatus = http.StatusForbidden
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := m.service("0.1.0", exe, &fakeExec{})

	check, err := s.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if check.Source != "web" || check.Tag != "v0.2.0" || !check.UpdateAvailable || check.Notes != "" || check.PublishedAt != nil || !strings.HasSuffix(check.URL, "/test/webman/releases/tag/v0.2.0") {
		t.Fatalf("Check = %+v", check)
	}
	res, err := s.Install(context.Background(), nil, nil)
	if err != nil || !res.Updated || res.Version != "0.2.0" {
		t.Fatalf("Install = %+v, %v", res, err)
	}

	// An API outage falls back the same way.
	m.apiStatus = http.StatusBadGateway
	if check, err := s.Check(context.Background()); err != nil || check.Source != "web" {
		t.Fatalf("Check during an outage = %+v, %v", check, err)
	}
}

func TestWebRedirectBadTag(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	m.apiStatus = http.StatusTooManyRequests
	s := m.service("0.1.0", "/nonexistent", &fakeExec{})

	m.webLocation = m.web.URL + "/test/webman/releases/tag/v0.2.0;rm%20-rf"
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected tag") {
		t.Errorf("bad tag err = %v", err)
	}
	m.webLocation = m.web.URL + "/test/webman/releases/tag/..%2F..%2Fetc"
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "unexpected tag") {
		t.Errorf("traversal tag err = %v", err)
	}
	m.webLocation = m.web.URL + "/test/webman/releases" // what GitHub does without releases
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "No webman releases") {
		t.Errorf("no releases err = %v", err)
	}
	m.webLocation = m.web.URL + "/other/repo/releases/tag/v9.9.9"
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "No webman releases") {
		t.Errorf("foreign repo redirect err = %v", err)
	}
}

func TestByTagNeverUsesAPI(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := m.service("0.1.0", exe, &fakeExec{})

	rel, err := s.client.ByTag(context.Background(), "v0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.client.Install(context.Background(), rel, "linux_x64", exe, nil); err != nil {
		t.Fatal(err)
	}
	// --version X goes straight to the web as well.
	if _, err := s.Install(context.Background(), &InstallOptions{Version: "0.2.0", Force: true}, nil); err != nil {
		t.Fatal(err)
	}
	if len(m.apiCalls) != 0 {
		t.Errorf("API calls: %q", m.apiCalls)
	}
	if _, err := s.client.ByTag(context.Background(), "v0.2.0/../../x"); apperr.CodeOf(err) != apperr.BadArgs {
		t.Errorf("ByTag(bad) err = %v", err)
	}

	// A tag that does not exist fails on its SHA256SUMS.
	rel, _ = s.client.ByTag(context.Background(), "v9.9.9")
	if _, err := s.client.Install(context.Background(), rel, "linux_x64", exe, nil); apperr.CodeOf(err) != apperr.BadArgs || !strings.Contains(err.Error(), "was not found") {
		t.Errorf("missing tag err = %v", err)
	}
	assertNoTemp(t, dir)
}

func TestInstallBadChecksum(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	m.badSum = true
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := m.service("0.1.0", exe, &fakeExec{})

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
	m := newMock(t, "v0.2.0", fakeBinary("0.3.0"))
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := m.service("0.1.0", exe, &fakeExec{})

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
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	m.platform = "linux_arm64"
	dir := t.TempDir()
	exe := installExe(t, dir)
	s := m.service("0.1.0", exe, &fakeExec{})
	if _, err := s.Install(context.Background(), nil, nil); err == nil || !strings.Contains(err.Error(), "no build for this platform") {
		t.Fatalf("API err = %v", err)
	}
	// Through the web URLs the asset 404s instead.
	m.apiStatus = http.StatusForbidden
	if _, err := s.Install(context.Background(), nil, nil); err == nil || !strings.Contains(err.Error(), "no build for this platform") {
		t.Fatalf("web err = %v", err)
	}
	assertNoTemp(t, dir)
}

func TestInstallThroughHelper(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to any directory")
	}
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	dir := t.TempDir()
	exe := installExe(t, dir)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	ex := &fakeExec{}
	s := m.service("0.1.0", exe, ex)

	res, err := s.Install(context.Background(), &InstallOptions{Version: "0.2.0"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Sudo || !res.Updated || len(ex.tags) != 1 || ex.tags[0] != "v0.2.0" {
		t.Fatalf("Install = %+v, helper tags = %q", res, ex.tags)
	}
}

func TestLookupErrors(t *testing.T) {
	m := newMock(t, "v0.2.0", fakeBinary("0.2.0"))
	s := m.service("0.1.0", "/nonexistent", &fakeExec{})
	if _, err := s.Resolve(context.Background(), "0.5.0"); apperr.CodeOf(err) != apperr.BadArgs || !strings.Contains(err.Error(), "was not found") {
		t.Errorf("missing version err = %v", err)
	}
	if _, err := s.Resolve(context.Background(), "latest"); apperr.CodeOf(err) != apperr.BadArgs {
		t.Errorf("bad version err = %v", err)
	}

	// No releases: the API 404 is final, with no web fallback.
	empty := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(empty.Close)
	s.client.API = empty.URL
	if _, err := s.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "No webman releases") {
		t.Errorf("no releases err = %v", err)
	}

	// API rate limited and the web unreachable: the web error is reported.
	m.apiStatus = http.StatusForbidden
	s.client.API = m.api.URL
	m.web.Close()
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

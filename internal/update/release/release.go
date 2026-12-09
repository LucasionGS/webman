// Package release is the self-update core shared by update.Service (as the
// current user) and the root `__priv` helper: it looks up GitHub releases,
// picks the asset for this platform, downloads and verifies it against
// SHA256SUMS, smoke-tests it and atomically replaces the executable.
//
// It imports only apperr, progress and buildinfo, so priv can import it.
// The helper always builds its Client with NewClient, so the repository and
// API URL come from buildinfo and never from a request or the environment.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/textx"
)

// Limits on what the updater reads from the network.
const (
	maxJSONSize   = 4 << 20   // release JSON
	maxSumsSize   = 64 << 10  // SHA256SUMS
	maxBinarySize = 256 << 20 // release binary

	apiTimeout      = 30 * time.Second
	downloadTimeout = 10 * time.Minute
)

// SumsAsset is the name of the checksum asset in every release.
const SumsAsset = "SHA256SUMS"

// Release is the subset of a GitHub release the updater uses.
type Release struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

// Asset is one downloadable file of a release.
type Asset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	DownloadURL string `json:"browser_download_url"`
}

// Version returns the release's version: its tag without the `v` prefix.
func (r *Release) Version() string {
	return strings.TrimPrefix(r.TagName, "v")
}

// AssetName returns the binary asset name for a platform, e.g. `webman-linux_x64`.
func AssetName(platform string) string {
	return "webman-" + platform
}

// Asset returns the asset named name, or nil.
func (r *Release) Asset(name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// BinaryAsset returns the binary for platform, failing with a readable
// message that lists the platforms the release does have.
func (r *Release) BinaryAsset(platform string) (*Asset, error) {
	if a := r.Asset(AssetName(platform)); a != nil {
		return a, nil
	}
	var have []string
	for _, a := range r.Assets {
		if p, ok := strings.CutPrefix(a.Name, "webman-"); ok {
			have = append(have, textx.Safe(p))
		}
	}
	e := apperr.Failed("webman %s has no build for this platform (%s).", r.Version(), platform)
	if len(have) > 0 {
		return nil, e.WithHint("Available platforms: %s.", strings.Join(have, ", "))
	}
	return nil, e.WithHint("The release has no webman binaries.")
}

// Client talks to the GitHub releases API and downloads assets.
type Client struct {
	API       string // API base URL, e.g. https://api.github.com
	Repo      string // owner/name
	UserAgent string
	HTTP      *http.Client
}

// NewClient returns a Client for the compiled-in buildinfo.ReleaseAPI and
// buildinfo.ReleaseRepo.
func NewClient() *Client {
	return newClient(buildinfo.ReleaseAPI, buildinfo.ReleaseRepo)
}

// newClient builds a Client with timeouts on every phase of a request. When
// the API is https, downloads and their redirects must stay on https.
func newClient(api, repo string) *Client {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	c := &Client{
		API:       strings.TrimRight(api, "/"),
		Repo:      repo,
		UserAgent: "webman/" + buildinfo.Version,
	}
	c.HTTP = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if c.secure() && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect to insecure URL %s", req.URL.Redacted())
			}
			return nil
		},
	}
	return c
}

// secure reports whether the API is https (every real build); test builds
// pointed at a plain-http mock may then download over http too.
func (c *Client) secure() bool {
	return strings.HasPrefix(c.API, "https://")
}

// ReleasesURL is the human release page of the repository.
func (c *Client) ReleasesURL() string {
	return "https://github.com/" + c.Repo + "/releases"
}

// Latest returns the latest published release (GitHub excludes drafts and prereleases).
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	rel, err := c.getRelease(ctx, "/repos/"+c.Repo+"/releases/latest")
	if errors.Is(err, errNotFound) {
		return nil, apperr.Failed("No webman releases are published yet.").WithHint("See %s.", c.ReleasesURL())
	}
	return rel, err
}

// ByTag returns the release tagged tag (e.g. `v0.2.0`).
func (c *Client) ByTag(ctx context.Context, tag string) (*Release, error) {
	if !ValidTag(tag) {
		return nil, apperr.BadArg("Invalid release tag: %q.", tag).WithHint("Tags look like v0.2.0 or v0.2.0-rc.1.")
	}
	rel, err := c.getRelease(ctx, "/repos/"+c.Repo+"/releases/tags/"+url.PathEscape(tag))
	if errors.Is(err, errNotFound) {
		return nil, apperr.BadArg("webman %s was not found.", strings.TrimPrefix(tag, "v")).
			WithHint("See the published versions at %s.", c.ReleasesURL())
	}
	if err != nil {
		return nil, err
	}
	if rel.TagName != tag {
		return nil, apperr.Failed("GitHub returned release %q when asked for %q.", textx.Safe(rel.TagName), tag)
	}
	return rel, nil
}

// errNotFound is a 404 from the API; the caller rewords it.
var errNotFound = errors.New("not found")

// getRelease GETs and decodes one release. A 404 returns errNotFound.
func (c *Client) getRelease(ctx context.Context, path string) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.API+path, nil)
	if err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Invalid release API URL %q.", c.API)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONSize+1))
	if err != nil {
		return nil, c.netError(req, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp, body)
	}
	if len(body) > maxJSONSize {
		return nil, apperr.Failed("The release information from %s is too large.", req.URL.Host)
	}
	var rel Release
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, apperr.Wrap(apperr.General, err, "Could not read the release information from %s.", req.URL.Host)
	}
	if !ValidTag(rel.TagName) {
		return nil, apperr.Failed("The release has an unexpected tag %q.", textx.Safe(rel.TagName)).
			WithHint("Release tags must look like v0.2.0.")
	}
	return &rel, nil
}

// do sends a request with the User-Agent set and turns transport failures into readable errors.
func (c *Client) do(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, c.netError(req, err)
	}
	return resp, nil
}

// netError describes a failed request by host.
func (c *Client) netError(req *http.Request, err error) error {
	ctxErr := req.Context().Err()
	if errors.Is(ctxErr, context.Canceled) {
		return ctxErr
	}
	host := req.URL.Host
	var e *apperr.Error
	switch {
	case errors.Is(ctxErr, context.DeadlineExceeded) || isTimeout(err):
		e = apperr.Wrap(apperr.General, err, "Timed out talking to %s.", host)
	default:
		e = apperr.Wrap(apperr.General, err, "Could not reach %s.", host)
	}
	return e.WithDetail(err.Error()).WithHint("Check the network connection and try again.")
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// statusError maps a non-200 GitHub response to a readable error, with the
// rate limit reset time when that is the cause.
func statusError(resp *http.Response, body []byte) error {
	var gh struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &gh)
	limited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || strings.Contains(strings.ToLower(gh.Message), "rate limit")))
	if limited {
		e := apperr.Failed("GitHub's API rate limit was reached.")
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
			return e.WithHint("Try again after %s.", time.Unix(reset, 0).Local().Format("15:04"))
		}
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs > 0 {
			return e.WithHint("Try again in %s.", time.Duration(secs)*time.Second)
		}
		return e.WithHint("Try again in a few minutes.")
	}
	e := apperr.Failed("%s returned HTTP %d.", resp.Request.URL.Host, resp.StatusCode)
	if gh.Message != "" {
		e = e.WithDetail(textx.Safe(gh.Message))
	}
	if resp.StatusCode >= 500 {
		e = e.WithHint("GitHub may be having problems; try again later.")
	}
	return e
}

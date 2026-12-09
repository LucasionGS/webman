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
	"os"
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
	Source      string    `json:"-"` // SourceAPI or SourceWeb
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

// Release sources: where a Release's details came from.
const (
	SourceAPI = "api" // the GitHub API: version, notes, date and asset list
	SourceWeb = "web" // github.com URLs only: tag and asset URLs, no notes or date
)

// Client looks up releases and downloads assets. The API is only used to
// find the latest release (with notes); everything else uses the web URLs
// under Web, which are outside the API's rate limit.
type Client struct {
	API       string // API base URL, e.g. https://api.github.com
	Web       string // web base URL, e.g. https://github.com
	Repo      string // owner/name
	UserAgent string
	// Token is sent as `Authorization: Bearer` to the API (https only), never
	// to downloads. Only the user side sets it, through FromEnvironment.
	Token string
	HTTP  *http.Client

	transport *http.Transport
}

// NewClient returns a Client for the compiled-in buildinfo.ReleaseAPI,
// ReleaseWeb and ReleaseRepo. It reads nothing from the environment: no
// token and no proxy. The root helper only ever uses this.
func NewClient() *Client {
	return newClient(buildinfo.ReleaseAPI, buildinfo.ReleaseWeb, buildinfo.ReleaseRepo)
}

// FromEnvironment adds the caller's GitHub token (`GITHUB_TOKEN`, else
// `GH_TOKEN`) and the standard proxy variables. For the user side only.
func (c *Client) FromEnvironment() *Client {
	c.Token = os.Getenv("GITHUB_TOKEN")
	if c.Token == "" {
		c.Token = os.Getenv("GH_TOKEN")
	}
	c.transport.Proxy = http.ProxyFromEnvironment
	return c
}

// newClient builds a Client with timeouts on every phase of a request. A
// redirect from an https URL must stay on https.
func newClient(api, web, repo string) *Client {
	c := &Client{
		API:       strings.TrimRight(api, "/"),
		Web:       strings.TrimRight(web, "/"),
		Repo:      repo,
		UserAgent: "webman/" + buildinfo.Version,
		transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			IdleConnTimeout:       60 * time.Second,
			ForceAttemptHTTP2:     true,
		},
	}
	c.HTTP = &http.Client{
		Transport: c.transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if (c.secure() || via[0].URL.Scheme == "https") && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect to insecure URL %s", req.URL.Redacted())
			}
			return nil
		},
	}
	return c
}

// secure reports whether downloads must use https: true when either base is
// https (every real build). Test builds pointed at plain-http mocks may use http.
func (c *Client) secure() bool {
	return strings.HasPrefix(c.API, "https://") || strings.HasPrefix(c.Web, "https://")
}

// ReleasesURL is the human release list of the repository.
func (c *Client) ReleasesURL() string {
	return c.Web + "/" + c.Repo + "/releases"
}

// noReleases is the error for a repository without published releases.
func (c *Client) noReleases() error {
	return apperr.Failed("No webman releases are published yet.").WithHint("See %s.", c.ReleasesURL())
}

// Latest returns the latest published release (GitHub excludes drafts and
// prereleases). It asks the API first for the notes; when the API fails for
// any reason other than "no releases" (rate limit, outage), it falls back to
// the `releases/latest` redirect on the web, which has no notes.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	rel, err := c.getRelease(ctx, "/repos/"+c.Repo+"/releases/latest")
	switch {
	case err == nil:
		return rel, nil
	case errors.Is(err, errNotFound):
		return nil, c.noReleases()
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	return c.webLatest(ctx)
}

// ByTag returns the release tagged tag (e.g. `v0.2.0`) built from the web
// download URLs, without any network call. A tag that does not exist fails
// when its SHA256SUMS is downloaded; use Exists to check up front.
func (c *Client) ByTag(ctx context.Context, tag string) (*Release, error) {
	if !ValidTag(tag) {
		return nil, apperr.BadArg("Invalid release tag: %q.", tag).WithHint("Tags look like v0.2.0 or v0.2.0-rc.1.")
	}
	base := c.Web + "/" + c.Repo + "/releases"
	rel := &Release{TagName: tag, HTMLURL: base + "/tag/" + tag, Source: SourceWeb}
	for _, name := range []string{AssetName("linux_x64"), AssetName("linux_arm64"), SumsAsset} { // the release workflow's assets
		rel.Assets = append(rel.Assets, Asset{Name: name, DownloadURL: base + "/download/" + tag + "/" + name})
	}
	return rel, nil
}

// Exists checks that the release page of tag exists (HEAD, no API).
func (c *Client) Exists(ctx context.Context, tag string) error {
	rel, err := c.ByTag(ctx, tag)
	if err != nil {
		return err
	}
	resp, err := c.webRequest(ctx, http.MethodHead, rel.HTMLURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return c.tagNotFound(tag)
	case resp.StatusCode >= 400:
		return statusError(resp, nil)
	}
	return nil
}

// tagNotFound is the error for a release tag that does not exist.
func (c *Client) tagNotFound(tag string) error {
	return apperr.BadArg("webman %s was not found.", strings.TrimPrefix(tag, "v")).
		WithHint("See the published versions at %s.", c.ReleasesURL())
}

// webLatest resolves the latest release from the `releases/latest` redirect.
func (c *Client) webLatest(ctx context.Context) (*Release, error) {
	resp, err := c.webRequest(ctx, http.MethodGet, c.Web+"/"+c.Repo+"/releases/latest")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxJSONSize))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, c.noReleases()
	case resp.StatusCode >= 400:
		return nil, statusError(resp, nil)
	case resp.StatusCode < 300:
		return nil, c.noReleases() // no redirect: nothing published
	}

	// Example:
	// Location: https://github.com/LucasionGS/webman/releases/tag/v0.1.0
	loc, err := resp.Location()
	if err != nil {
		return nil, c.noReleases()
	}
	prefix := "/" + c.Repo + "/releases/tag/"
	rest, ok := strings.CutPrefix(loc.EscapedPath(), prefix)
	if !ok {
		return nil, c.noReleases() // e.g. a redirect to /releases when there are none
	}
	tag, err := url.PathUnescape(rest)
	if err != nil || !ValidTag(tag) {
		return nil, apperr.Failed("The latest release has an unexpected tag %q.", textx.Safe(rest)).
			WithHint("Release tags must look like v0.2.0.")
	}
	return c.ByTag(ctx, tag)
}

// webRequest sends a request to a web URL without following redirects.
func (c *Client) webRequest(ctx context.Context, method, u string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		cancel()
		return nil, apperr.Wrap(apperr.General, err, "Invalid release URL %q.", u)
	}
	req.Header.Set("User-Agent", c.UserAgent)
	noFollow := *c.HTTP
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := noFollow.Do(req)
	if err != nil {
		err = c.netError(req, err) // before cancel, which would read as Ctrl+C
		cancel()
		return nil, err
	}
	resp.Body = cancelBody{resp.Body, cancel}
	return resp, nil
}

// cancelBody releases a request's timeout context when its body is closed.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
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
	if c.Token != "" && strings.HasPrefix(c.API, "https://") {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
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
	rel.Source = SourceAPI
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

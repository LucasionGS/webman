// Package update is webman's self-updater: it checks GitHub for a newer
// release and installs it over the running executable. The download, verify
// and replace core lives in update/release, shared with the root helper.
//
// When the executable's directory is writable by the current user the
// update runs in-process; otherwise (the usual /usr/local/bin case) it goes
// through priv.Executor.SelfUpdate, which sends only the release tag to
// `sudo webman __priv`.
package update

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/update/release"
)

// CheckResult describes the current version and a release to compare it with.
type CheckResult struct {
	Current         string     `json:"current"`                // running version
	Latest          string     `json:"latest"`                 // the release's version (the target, when one was asked for)
	Tag             string     `json:"tag"`                    // the release's tag, e.g. v0.2.0
	UpdateAvailable bool       `json:"update_available"`       // Latest is newer than Current
	Platform        string     `json:"platform"`               // e.g. linux_x64
	PlatformBuild   bool       `json:"platform_build"`         // the release has a binary for Platform
	URL             string     `json:"url"`                    // release page
	PublishedAt     *time.Time `json:"published_at,omitempty"` // nil when the API was unavailable
	Notes           string     `json:"notes"`                  // release notes (Markdown, untrusted text); "" when the API was unavailable
	Source          string     `json:"source"`                 // "api", or "web" when looked up without the API (rate limit, or a given version)
}

// Compare reports how the release relates to the running version: -1 older, 0 same, 1 newer.
func (r *CheckResult) Compare() int {
	c, err := release.CompareVersions(r.Latest, r.Current)
	if err != nil {
		return 1 // an unparseable dev version is treated as older
	}
	return c
}

// ShouldInstall reports whether Install would replace the binary: always
// with force; for an explicitly chosen version when it differs from the
// running one; for the latest release only when it is newer.
func (r *CheckResult) ShouldInstall(force, explicit bool) bool {
	cmp := r.Compare()
	return force || cmp > 0 || (explicit && cmp < 0)
}

// InstallOptions select what Install installs.
type InstallOptions struct {
	Force   bool   `json:"force,omitempty"`   // reinstall even when the version is already installed
	Version string `json:"version,omitempty"` // version or tag to install ("0.2.0" or "v0.2.0"); "" = latest
}

// InstallResult reports what Install did.
type InstallResult struct {
	Previous string `json:"previous"` // version before the update
	Version  string `json:"version"`  // version installed (or already present when Updated is false)
	Tag      string `json:"tag"`
	Path     string `json:"path"`    // the executable that was (or would be) replaced, symlinks resolved
	Updated  bool   `json:"updated"` // false when already up to date and Force was not set
	Sudo     bool   `json:"sudo"`    // the replacement went through the root helper
	SHA256   string `json:"sha256,omitempty"`
}

// Service checks for and installs webman releases.
type Service struct {
	exec     priv.Executor
	client   *release.Client
	current  string
	platform string
	// executable returns the resolved path to replace; tests point it at a temp file.
	executable func() (string, error)
}

// NewService creates the update service. The release source is the
// compiled-in buildinfo.ReleaseAPI, ReleaseWeb and ReleaseRepo; the API
// lookup uses `GITHUB_TOKEN`/`GH_TOKEN` when set.
func NewService(exec priv.Executor) *Service {
	return &Service{
		exec:       exec,
		client:     release.NewClient().FromEnvironment(),
		current:    buildinfo.Version,
		platform:   buildinfo.Platform(),
		executable: release.Executable,
	}
}

// Current returns the running version.
func (s *Service) Current() string { return s.current }

// Check compares the running version with the latest release.
func (s *Service) Check(ctx context.Context) (*CheckResult, error) {
	return s.Resolve(ctx, "")
}

// Resolve looks up the release for version ("" = latest; "0.2.0" or
// "v0.2.0" = that release, prereleases included) and compares it with the
// running version.
func (s *Service) Resolve(ctx context.Context, version string) (*CheckResult, error) {
	_, res, err := s.resolve(ctx, version)
	return res, err
}

// resolve fetches the release for version ("" = latest) and builds its CheckResult.
func (s *Service) resolve(ctx context.Context, version string) (*release.Release, *CheckResult, error) {
	var rel *release.Release
	var err error
	if version == "" {
		rel, err = s.client.Latest(ctx)
	} else {
		var tag string
		if tag, err = release.NormalizeTag(version); err != nil {
			return nil, nil, err
		}
		if err = s.client.Exists(ctx, tag); err != nil {
			return nil, nil, err
		}
		rel, err = s.client.ByTag(ctx, tag)
	}
	if err != nil {
		return nil, nil, err
	}
	res := &CheckResult{
		Current:       s.current,
		Latest:        rel.Version(),
		Tag:           rel.TagName,
		Platform:      s.platform,
		PlatformBuild: rel.Asset(release.AssetName(s.platform)) != nil,
		URL:           rel.HTMLURL,
		Notes:         rel.Body,
		Source:        rel.Source,
	}
	if !rel.PublishedAt.IsZero() {
		res.PublishedAt = &rel.PublishedAt
	}
	res.UpdateAvailable = res.Compare() > 0
	return rel, res, nil
}

// Install installs the latest release (or opts.Version) over the running
// executable. Without opts.Force it does nothing when that version is
// already installed, or, for the latest release, when it is not newer.
// Steps are reported to sink as plain sentences.
func (s *Service) Install(ctx context.Context, opts *InstallOptions, sink progress.Sink) (*InstallResult, error) {
	if opts == nil {
		opts = &InstallOptions{}
	}
	sink = progress.Or(sink)
	target, err := s.executable()
	if err != nil {
		return nil, err
	}

	rel, check, err := s.resolve(ctx, opts.Version)
	if err != nil {
		return nil, err
	}
	res := &InstallResult{Previous: s.current, Version: check.Latest, Tag: check.Tag, Path: target}
	if !check.ShouldInstall(opts.Force, opts.Version != "") {
		res.Version = s.current
		return res, nil
	}
	if !check.PlatformBuild {
		return nil, apperr.Failed("webman %s has no build for this platform (%s).", check.Latest, s.platform).
			WithHint("See %s.", s.client.ReleasesURL())
	}

	var installed *release.Installed
	if release.DirWritable(target) {
		installed, err = s.client.Install(ctx, rel, s.platform, target, sink)
	} else {
		sink.Step(fmt.Sprintf("You cannot write to %s, so sudo will replace %s.", filepath.Dir(target), filepath.Base(target)))
		res.Sudo = true
		installed, err = s.exec.SelfUpdate(ctx, check.Tag, sink)
	}
	if err != nil {
		return nil, err
	}
	res.Updated = true
	res.Version = installed.Version
	res.Path = installed.Path
	res.SHA256 = installed.SHA256
	return res, nil
}

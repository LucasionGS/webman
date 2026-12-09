package priv

import (
	"context"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/buildinfo"
	"github.com/LucasionGS/webman/internal/progress"
	"github.com/LucasionGS/webman/internal/update/release"
)

// SelfUpdate implements Executor. As root (in-process or as the helper) it
// installs the release tagged tag over this process's resolved executable.
// The release source is always the compiled-in one (release.NewClient) and
// the request carries no path or content, so a caller can only choose which
// published release to install.
func (l *Local) SelfUpdate(ctx context.Context, tag string, sink progress.Sink) (*release.Installed, error) {
	if !release.ValidTag(tag) {
		return nil, apperr.BadArg("Invalid release tag: %q.", tag).WithHint("Tags look like v0.2.0 or v0.2.0-rc.1.")
	}
	target, err := release.Executable()
	if err != nil {
		return nil, err
	}
	client := release.NewClient()
	rel, err := client.ByTag(ctx, tag)
	if err != nil {
		return nil, err
	}
	return client.Install(ctx, rel, buildinfo.Platform(), target, sink)
}

// SelfUpdate implements Executor through `sudo webman __priv`; progress
// sentences from the helper are forwarded to sink.
func (s *Sudo) SelfUpdate(ctx context.Context, tag string, sink progress.Sink) (*release.Installed, error) {
	if !release.ValidTag(tag) {
		return nil, apperr.BadArg("Invalid release tag: %q.", tag).WithHint("Tags look like v0.2.0 or v0.2.0-rc.1.")
	}
	resp, err := s.call(ctx, &Request{Kind: ReqSelfUpdate, Tag: tag}, progress.Or(sink))
	if err != nil {
		return nil, err
	}
	if resp.Update == nil {
		return nil, apperr.Failed("The privileged helper did not report the update result.")
	}
	return resp.Update, nil
}

package nginx

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LucasionGS/webman/internal/apperr"
	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/system"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Test implements webserver.Server (`nginx -t` through priv; it needs root to read certs).
func (n *Nginx) Test(ctx context.Context) (*webserver.TestResult, error) {
	if _, err := n.Binary(); err != nil {
		return nil, err
	}
	out, err := n.exec.Run(ctx, priv.Command{Name: "nginx", Args: []string{"-t"}}, nil)
	if err != nil {
		return nil, err
	}
	return &webserver.TestResult{OK: out.ExitCode == 0, Output: strings.TrimSpace(out.Output)}, nil
}

// Control implements webserver.Server. reload/restart run `nginx -t` first and
// refuse with apperr.Validation when it fails.
func (n *Nginx) Control(ctx context.Context, action webserver.Action) (*priv.CommandOutput, error) {
	switch action {
	case webserver.ActionReload, webserver.ActionRestart, webserver.ActionStart, webserver.ActionStop:
	default:
		return nil, apperr.BadArg("Unknown nginx action: %q.", string(action)).WithHint("Use reload, restart, start or stop.")
	}
	if _, err := n.Binary(); err != nil {
		return nil, err
	}
	if action == webserver.ActionReload || action == webserver.ActionRestart {
		res, err := n.Test(ctx)
		if err != nil {
			return nil, err
		}
		if !res.OK {
			return nil, apperr.Invalid(res.Output, "The nginx config test failed, so the %s was not done.", string(action))
		}
	}
	if system.Systemd() {
		return n.exec.Run(ctx, priv.Command{Name: "systemctl", Args: []string{string(action), n.unit()}}, nil)
	}
	return n.controlWithoutSystemd(ctx, action)
}

// controlWithoutSystemd drives the nginx binary directly (containers, init-less hosts).
func (n *Nginx) controlWithoutSystemd(ctx context.Context, action webserver.Action) (*priv.CommandOutput, error) {
	run := func(args ...string) (*priv.CommandOutput, error) {
		return n.exec.Run(ctx, priv.Command{Name: "nginx", Args: args}, nil)
	}
	switch action {
	case webserver.ActionReload:
		return run("-s", "reload")
	case webserver.ActionStop:
		return run("-s", "quit")
	case webserver.ActionStart:
		return run()
	}
	// Restart: stop, wait for the master to exit, start.
	out, err := run("-s", "quit")
	if err != nil {
		return nil, err
	}
	for i := 0; i < 50 && n.pidAlive(n.readPid(ctx)); i++ {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if out.ExitCode != 0 && n.pidAlive(n.readPid(ctx)) {
		return out, nil
	}
	return run()
}

// readPid reads nginx's master PID from the pid file (0 when absent).
func (n *Nginx) readPid(ctx context.Context) int {
	info, err := n.BuildInfo(ctx)
	if err != nil || info.PidPath == "" {
		return 0
	}
	data, err := n.exec.ReadFile(ctx, info.PidPath)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	return pid
}

// pidAlive reports whether a process with that PID exists.
func (n *Nginx) pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	_, err := os.Stat("/proc/" + strconv.Itoa(pid))
	return err == nil
}

// Status implements webserver.Server (system.UnitState + `nginx -v` + site counts).
func (n *Nginx) Status(ctx context.Context) (*webserver.Status, error) {
	st := &webserver.Status{Server: n.Name(), Unit: n.unit()}
	bin, err := n.Binary()
	if err != nil {
		if apperr.CodeOf(err) == apperr.MissingDep {
			return st, nil
		}
		return nil, err
	}
	st.Installed, st.Binary = true, bin
	info, err := ReadBuildInfo(ctx, bin)
	if err == nil {
		st.Version = info.Version
	}
	if system.Systemd() {
		unit, err := system.UnitState(ctx, n.unit())
		if err != nil {
			return nil, err
		}
		st.Running, st.Enabled, st.PID, st.Since = unit.Active, unit.Enabled, unit.MainPID, unit.ActiveSince
	} else if info != nil {
		pid := n.readPid(ctx)
		if n.pidAlive(pid) {
			st.Running, st.PID = true, pid
			if fi, err := os.Stat("/proc/" + strconv.Itoa(pid)); err == nil {
				st.Since = fi.ModTime()
			}
		}
	}
	if sites, err := n.Sites(ctx); err == nil {
		st.SiteCount = len(sites)
		for _, s := range sites {
			if s.Enabled {
				st.EnabledSites++
			}
		}
	}
	return st, nil
}

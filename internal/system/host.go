package system

import (
	"context"
	"net"
	"os"
	"time"
)

// UnitStatus is the state of a systemd unit.
type UnitStatus struct {
	Unit        string    `json:"unit"`
	Exists      bool      `json:"exists"`
	Active      bool      `json:"active"`
	State       string    `json:"state"`     // ActiveState, e.g. "active", "failed"
	SubState    string    `json:"sub_state"` // e.g. "running", "dead"
	Enabled     bool      `json:"enabled"`   // UnitFileState == enabled
	MainPID     int       `json:"main_pid"`
	ActiveSince time.Time `json:"active_since"` // zero when inactive
}

// Systemd reports whether systemctl is available (containers often lack it).
func Systemd() bool {
	_, ok := Which("systemctl")
	return ok
}

// UnitState reads a unit's status with `systemctl show` (no root needed).
func UnitState(ctx context.Context, unit string) (*UnitStatus, error) {
	// TODO(builder): systemctl show -p ActiveState,SubState,UnitFileState,MainPID,ActiveEnterTimestamp,LoadState <unit>.
	panic("not implemented")
}

// PublicIPv4 returns the host's public IPv4 address via an external echo
// service with a short timeout, falling back to the first global address on an interface.
func PublicIPv4(ctx context.Context) (net.IP, error) {
	// TODO(builder): GET https://api.ipify.org (5s timeout), validate; fallback to net.InterfaceAddrs.
	panic("not implemented")
}

// UserExists reports whether an OS user exists (/etc/passwd lookup).
func UserExists(name string) bool {
	// TODO(builder): os/user.Lookup.
	panic("not implemented")
}

// GroupExists reports whether an OS group exists.
func GroupExists(name string) bool {
	// TODO(builder): os/user.LookupGroup.
	panic("not implemented")
}

// IsTerminal reports whether f is a character device (a TTY).
func IsTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// Interactive reports whether both stdin and stdout are terminals, i.e. it
// is safe to prompt, open an editor, ask for a sudo password or start the TUI.
func Interactive() bool {
	return IsTerminal(os.Stdin) && IsTerminal(os.Stdout)
}

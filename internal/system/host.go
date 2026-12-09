package system

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	osuser "os/user"
	"strconv"
	"strings"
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

// Systemd reports whether systemctl is available and systemd is the running
// init (containers often lack it or ship systemctl without booting systemd).
func Systemd() bool {
	if _, ok := Which("systemctl"); !ok {
		return false
	}
	fi, err := os.Stat("/run/systemd/system")
	return err == nil && fi.IsDir()
}

// UnitState reads a unit's status with `systemctl show` (no root needed).
func UnitState(ctx context.Context, unit string) (*UnitStatus, error) {
	st := &UnitStatus{Unit: unit}
	if !Systemd() {
		return st, nil
	}
	res, err := Run(ctx, RunOptions{}, "systemctl", "show", "-p", "ActiveState,SubState,UnitFileState,MainPID,ActiveEnterTimestamp,LoadState", unit)
	if err != nil {
		return nil, err
	}
	// Example:
	// ActiveState=active
	// ActiveEnterTimestamp=Tue 2026-12-01 10:00:00 UTC
	props := map[string]string{}
	for _, line := range strings.Split(res.Stdout, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			props[key] = strings.TrimSpace(value)
		}
	}
	st.Exists = props["LoadState"] != "" && props["LoadState"] != "not-found"
	st.State = props["ActiveState"]
	st.SubState = props["SubState"]
	st.Active = st.State == "active"
	st.Enabled = props["UnitFileState"] == "enabled"
	st.MainPID, _ = strconv.Atoi(props["MainPID"])
	if st.Active {
		// "Tue 2026-12-01 10:00:00 UTC": drop the weekday, parse the rest; a failure leaves the zero time.
		if _, rest, ok := strings.Cut(props["ActiveEnterTimestamp"], " "); ok {
			if t, err := time.Parse("2006-01-02 15:04:05 MST", rest); err == nil {
				st.ActiveSince = t
			}
		}
	}
	return st, nil
}

// PublicIPv4 returns the host's public IPv4 address via an external echo
// service with a short timeout, falling back to the first global address on an interface.
func PublicIPv4(ctx context.Context) (net.IP, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, PublicIPService, nil); err == nil {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			_ = resp.Body.Close()
			if ip := net.ParseIP(strings.TrimSpace(string(body))); ip != nil && ip.To4() != nil && resp.StatusCode == http.StatusOK {
				return ip, nil
			}
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil && ipNet.IP.IsGlobalUnicast() && !ipNet.IP.IsPrivate() {
			return ipNet.IP, nil
		}
	}
	return nil, errNoPublicIP
}

// PublicIPService is the plain-text IP echo service used by PublicIPv4.
const PublicIPService = "https://api.ipify.org"

var errNoPublicIP = errors.New("no public IPv4 address found")

// DetectWebAccount returns the user and group the web server most likely
// runs as, from the accounts present on the host (www-data on Debian, http on
// Arch, then nginx/apache). Empty strings when none exists.
func DetectWebAccount() (user, group string) {
	for _, name := range []string{"www-data", "http", "nginx", "apache", "www"} {
		if UserExists(name) {
			user = name
			break
		}
	}
	for _, name := range []string{user, "www-data", "http", "nginx", "apache", "www"} {
		if name != "" && GroupExists(name) {
			group = name
			break
		}
	}
	return user, group
}

// UserExists reports whether an OS user exists (/etc/passwd lookup).
func UserExists(name string) bool {
	_, err := osuser.Lookup(name)
	return err == nil
}

// GroupExists reports whether an OS group exists.
func GroupExists(name string) bool {
	_, err := osuser.LookupGroup(name)
	return err == nil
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

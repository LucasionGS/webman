package nginx

import (
	"context"

	"github.com/LucasionGS/webman/internal/priv"
	"github.com/LucasionGS/webman/internal/webserver"
)

// Test implements webserver.Server (`nginx -t` through priv; it needs root to read certs).
func (n *Nginx) Test(ctx context.Context) (*webserver.TestResult, error) {
	// TODO(builder)
	panic("not implemented")
}

// Control implements webserver.Server. reload/restart run `nginx -t` first and
// refuse with apperr.Validation when it fails.
func (n *Nginx) Control(ctx context.Context, action webserver.Action) (*priv.CommandOutput, error) {
	// TODO(builder)
	panic("not implemented")
}

// Status implements webserver.Server (system.UnitState + `nginx -v` + site counts).
func (n *Nginx) Status(ctx context.Context) (*webserver.Status, error) {
	// TODO(builder)
	panic("not implemented")
}

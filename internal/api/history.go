package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/history"
)

// HistoryIDParams address one history entry. ID "" means the latest
// (for rollback: the latest applied change); a unique ID prefix works too.
type HistoryIDParams struct {
	ID string `json:"id,omitempty"`
}

// registerHistory registers the history area. Methods: history.list, history.show, history.rollback.
func registerHistory(r *Registry, a *app.App) {
	Register(r, "history.list", "List recorded changes, newest first.", Options{}, func(ctx context.Context, p None) ([]history.Entry, error) {
		return a.History.List(ctx)
	})
	Register(r, "history.show", "Show one recorded change with diffs against the current files.", Options{}, func(ctx context.Context, p HistoryIDParams) (*history.Detail, error) {
		return a.History.Get(ctx, p.ID)
	})
	Register(r, "history.rollback", "Restore the files of a recorded change (validated, recorded as a new change).", Options{Mutating: true}, func(ctx context.Context, p HistoryIDParams) (*history.Entry, error) {
		return a.History.Rollback(ctx, p.ID)
	})
}

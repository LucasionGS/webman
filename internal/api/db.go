package api

import (
	"github.com/LucasionGS/webman/internal/app"
)

// registerDB registers the db area. Methods: db.profile.list|add|remove|test, db.databases, db.tables, db.describe, db.rows, db.query, db.history, db.change.plan, db.change.apply, db.create, db.drop, db.user.list|create|drop|passwd, db.grants, db.grant, db.revoke, db.provision. (dump/import are CLI only: they stream files.)
func registerDB(r *Registry, a *app.App) {
	_ = a
	// TODO(builder)
}

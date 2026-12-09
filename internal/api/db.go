package api

import (
	"context"

	"github.com/LucasionGS/webman/internal/app"
	"github.com/LucasionGS/webman/internal/db"
)

// registerDB registers the db area. Methods: db.profile.list|add|remove|test, db.databases, db.tables, db.describe, db.rows, db.query, db.history, db.change.plan, db.change.apply, db.create, db.drop, db.user.list|create|drop|passwd, db.grants, db.grant, db.revoke, db.provision. (dump/import are CLI only: they stream files.)
func registerDB(r *Registry, a *app.App) {
	mut := Options{Mutating: true}

	// Profiles
	Register(r, "db.profile.list", "List database connection profiles.", Options{}, func(ctx context.Context, p None) ([]db.ProfileInfo, error) {
		return a.DB.Profiles(), nil
	})
	Register(r, "db.profile.add", "Add or replace a connection profile (tested unless no_test).", mut, func(ctx context.Context, p DBProfileAddParams) (*db.ProfileInfo, error) {
		prof := p.Profile
		prof.Password = p.Password
		prof.PasswordCmd = p.PasswordCmd
		if err := a.DB.AddProfile(ctx, prof, !p.NoTest); err != nil {
			return nil, err
		}
		for _, info := range a.DB.Profiles() {
			if info.Name == prof.Name {
				return &info, nil
			}
		}
		return nil, nil
	})
	Register(r, "db.profile.remove", "Remove a connection profile.", mut, func(ctx context.Context, p DBNameParams) (*DBNameParams, error) {
		return &p, a.DB.RemoveProfile(p.Name)
	})
	Register(r, "db.profile.test", "Connect with a profile and return the server info.", Options{}, func(ctx context.Context, p DBProfileParams) (*db.ServerInfo, error) {
		return a.DB.Test(ctx, p.Profile)
	})

	// Browse + query
	Register(r, "db.databases", "List databases.", Options{}, func(ctx context.Context, p DBProfileParams) ([]db.Database, error) {
		return a.DB.Databases(ctx, p.Profile)
	})
	Register(r, "db.tables", "List tables of a database.", Options{}, func(ctx context.Context, p DBParams) ([]db.Table, error) {
		return a.DB.Tables(ctx, p.Profile, p.DB)
	})
	Register(r, "db.describe", "Show a table's columns, keys and indexes.", Options{}, func(ctx context.Context, p DBTableParams) (*db.TableSchema, error) {
		return a.DB.Describe(ctx, p.Profile, p.DB, p.Table)
	})
	Register(r, "db.rows", "Read a page of rows (where runs in a read-only transaction).", Options{}, func(ctx context.Context, p DBRowsParams) (*db.RowPage, error) {
		return a.DB.Rows(ctx, p.Profile, p.RowsQuery)
	})
	Register(r, "db.query", "Run one SQL statement and record it in the SQL history.", mut, func(ctx context.Context, p DBQueryParams) (*db.QueryResult, error) {
		return a.DB.Query(ctx, p.Profile, p.DB, p.SQL, p.MaxRows)
	})
	Register(r, "db.history", "Show the newest SQL history entries (limit 0 = all).", Options{}, func(ctx context.Context, p DBHistoryParams) ([]db.HistoryItem, error) {
		return a.DB.History(p.Limit)
	})

	// Row editing
	Register(r, "db.change.plan", "Plan a one-row insert, update or delete and return its SQL.", Options{}, func(ctx context.Context, p DBChangeParams) (*db.Statement, error) {
		return a.DB.PlanChange(ctx, p.Profile, p.Change)
	})
	Register(r, "db.change.apply", "Apply a planned row change (re-planned from change; rolled back unless exactly one row is affected).", mut, func(ctx context.Context, p DBApplyParams) (*db.ExecResult, error) {
		return a.DB.ApplyChange(ctx, p.Profile, &p.Statement)
	})

	// Admin
	Register(r, "db.create", "Create a database.", mut, func(ctx context.Context, p DBCreateParams) (*DBParams, error) {
		return &DBParams{Profile: p.Profile, DB: p.DB}, a.DB.CreateDatabase(ctx, p.Profile, p.DB, p.DatabaseOptions)
	})
	Register(r, "db.drop", "Drop a database.", mut, func(ctx context.Context, p DBParams) (*DBParams, error) {
		return &p, a.DB.DropDatabase(ctx, p.Profile, p.DB)
	})
	Register(r, "db.user.list", "List database users.", Options{}, func(ctx context.Context, p DBProfileParams) ([]db.User, error) {
		return a.DB.Users(ctx, p.Profile)
	})
	Register(r, "db.user.create", "Create a user; an empty password is generated and returned once.", mut, func(ctx context.Context, p DBUserPasswordParams) (*db.NewPassword, error) {
		res, err := newPassword(p)
		if err != nil {
			return nil, err
		}
		return res, a.DB.CreateUser(ctx, p.Profile, p.User, res.Password)
	})
	Register(r, "db.user.drop", "Drop a user.", mut, func(ctx context.Context, p DBUserParams) (*db.User, error) {
		return &p.User, a.DB.DropUser(ctx, p.Profile, p.User)
	})
	Register(r, "db.user.passwd", "Change a user's password; an empty password is generated and returned once.", mut, func(ctx context.Context, p DBUserPasswordParams) (*db.NewPassword, error) {
		res, err := newPassword(p)
		if err != nil {
			return nil, err
		}
		return res, a.DB.SetPassword(ctx, p.Profile, p.User, res.Password)
	})
	Register(r, "db.grants", "List a user's grants.", Options{}, func(ctx context.Context, p DBUserParams) ([]string, error) {
		return a.DB.Grants(ctx, p.Profile, p.User)
	})
	Register(r, "db.grant", "Grant privileges on a database (\"*\" = all) and return the user's grants.", mut, func(ctx context.Context, p DBGrantParams) ([]string, error) {
		if err := a.DB.Grant(ctx, p.Profile, p.GrantSpec); err != nil {
			return nil, err
		}
		return a.DB.Grants(ctx, p.Profile, p.User)
	})
	Register(r, "db.revoke", "Revoke privileges on a database and return the user's grants.", mut, func(ctx context.Context, p DBGrantParams) ([]string, error) {
		if err := a.DB.Revoke(ctx, p.Profile, p.GrantSpec); err != nil {
			return nil, err
		}
		return a.DB.Grants(ctx, p.Profile, p.User)
	})
	Register(r, "db.provision", "Create a database with its own user and an ALL grant; returns the credentials once.", mut, func(ctx context.Context, p db.ProvisionRequest) (*db.Provisioned, error) {
		return a.DB.Provision(ctx, p)
	})
}

// newPassword returns the given password or a generated one.
func newPassword(p DBUserPasswordParams) (*db.NewPassword, error) {
	res := &db.NewPassword{User: p.User, Password: p.Password}
	if res.Password == "" {
		pw, err := db.GeneratePassword(0)
		if err != nil {
			return nil, err
		}
		res.Password, res.Generated = pw, true
	}
	return res, nil
}

// DBProfileParams selects a profile ("" = default).
type DBProfileParams struct {
	Profile string `json:"profile"`
}

// DBNameParams names a profile.
type DBNameParams struct {
	Name string `json:"name"`
}

// DBProfileAddParams are the params of db.profile.add (secrets are separate because Profile hides them from JSON).
type DBProfileAddParams struct {
	db.Profile
	Password    string `json:"password,omitempty"`
	PasswordCmd string `json:"password_cmd,omitempty"`
	NoTest      bool   `json:"no_test,omitempty"`
}

// DBParams addresses a database.
type DBParams struct {
	Profile string `json:"profile"`
	DB      string `json:"db"`
}

// DBTableParams addresses a table.
type DBTableParams struct {
	Profile string `json:"profile"`
	DB      string `json:"db"`
	Table   string `json:"table"`
}

// DBRowsParams are the params of db.rows.
type DBRowsParams struct {
	Profile string `json:"profile"`
	db.RowsQuery
}

// DBQueryParams are the params of db.query.
type DBQueryParams struct {
	Profile string `json:"profile"`
	DB      string `json:"db"`
	SQL     string `json:"sql"`
	MaxRows int    `json:"max_rows"` // 0 = 1000
}

// DBHistoryParams are the params of db.history.
type DBHistoryParams struct {
	Limit int `json:"limit"`
}

// DBChangeParams are the params of db.change.plan.
type DBChangeParams struct {
	Profile string       `json:"profile"`
	Change  db.RowChange `json:"change"`
}

// DBApplyParams are the params of db.change.apply: the statement returned by db.change.plan.
type DBApplyParams struct {
	Profile string `json:"profile"`
	db.Statement
}

// DBCreateParams are the params of db.create.
type DBCreateParams struct {
	Profile string `json:"profile"`
	DB      string `json:"db"`
	db.DatabaseOptions
}

// DBUserParams address an account.
type DBUserParams struct {
	Profile string  `json:"profile"`
	User    db.User `json:"user"`
}

// DBUserPasswordParams are the params of db.user.create and db.user.passwd.
type DBUserPasswordParams struct {
	Profile  string  `json:"profile"`
	User     db.User `json:"user"`
	Password string  `json:"password,omitempty"` // "" = generate
}

// DBGrantParams are the params of db.grant and db.revoke.
type DBGrantParams struct {
	Profile string `json:"profile"`
	db.GrantSpec
}

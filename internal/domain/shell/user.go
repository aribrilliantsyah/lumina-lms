package shell

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9_-]+`)

// registerUserHooks ports Frappe's core User behaviour plus lms/lms/user.py.
func registerUserHooks(p *platform.Platform) {
	// Users created via SSO, signup, or extapi have owner = Administrator/Guest;
	// grant each user read/write/select on their own User document.
	p.Perm.RegisterShare("User", func(_ context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return doc.Name() == a.User && (pt == perm.Read || pt == perm.Write || pt == perm.Select)
	}, func(_ context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return sq.Eq{`"user"."name"`: a.User}, nil
	})
	p.Hooks.On("User", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		d := hc.Doc
		email := strings.ToLower(strings.TrimSpace(d.Str("email")))
		if email == "" && d.Name() != "" && d.Name() != "Administrator" && d.Name() != "Guest" {
			email = strings.ToLower(d.Name())
		}
		if email != "" {
			d["email"] = email
		}
		if d.Name() == "" {
			if email == "" {
				return compat.Mandatory("User: Email is mandatory")
			}
			d["name"] = email
		}
		if !d.Has("enabled") || d["enabled"] == nil {
			d["enabled"] = 1
		}
		if d.Str("user_type") == "" {
			d["user_type"] = "Website User"
		}
		// before_insert: add_lms_student_role
		if d.Name() != "Administrator" && d.Name() != "Guest" {
			roles := d.Children("roles")
			has := false
			for _, r := range roles {
				if r.Str("role") == "LMS Student" {
					has = true
				}
			}
			if !has {
				roles = append(roles, document.Doc{"role": "LMS Student"})
			}
			d["roles"] = roles
		}
		return nil
	})
	p.Hooks.On("User", hooks.Validate, func(hc *hooks.Ctx) error {
		d := hc.Doc
		first := strings.TrimSpace(d.Str("first_name"))
		if first == "" && d.Name() != "" {
			first = strings.SplitN(d.Str("email"), "@", 2)[0]
			d["first_name"] = first
		}
		full := strings.TrimSpace(strings.Join(strings.Fields(first+" "+d.Str("last_name")), " "))
		if full != "" {
			d["full_name"] = full
		}
		return validateUsername(hc.Ctx, p, hc.Tx, d)
	})
}

func usernameTaken(ctx context.Context, q store.DB, username, self string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM "user" WHERE username = $1 AND name <> $2)`, username, self).Scan(&ok)
	return ok
}

// validateUsername ports validate_username_duplicates.
func validateUsername(ctx context.Context, p *platform.Platform, q store.DB, d document.Doc) error {
	if d.Name() == "Administrator" || d.Name() == "Guest" {
		if d.Str("username") == "" {
			d["username"] = strings.ToLower(d.Name())
		}
		return nil
	}
	u := d.Str("username")
	if u == "" || usernameTaken(ctx, q, u, d.Name()) {
		base := nonSlug.ReplaceAllString(strings.ToLower(strings.ReplaceAll(strings.TrimSpace(d.Str("full_name")), " ", "-")), "")
		if base == "" {
			base = "user"
		}
		cand := base
		for i := 1; usernameTaken(ctx, q, cand, d.Name()); i++ {
			cand = fmt.Sprintf("%s-%d", base, i)
		}
		u = cand
	}
	u = strings.ReplaceAll(u, " ", "")
	if len(u) < 4 {
		u = strings.NewReplacer("@", "", ".", "").Replace(d.Str("email"))
	}
	d["username"] = u
	return nil
}

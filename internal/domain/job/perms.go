package job

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/perm"
	"lms/internal/platform"
)

// registerPermissions ports the DocShare that LMSJobApplication.after_insert
// grants to the job owner (read only). hooks.py has no has_permission or
// permission_query_conditions for either job doctype; docperms (if_owner for
// LMS Student) apply as-is.
func registerPermissions(p *platform.Platform) {
	p.Perm.RegisterShare(DocApplication,
		func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
			if pt != perm.Read || doc.Str("job") == "" {
				return false
			}
			var owner string
			err := p.Model.DB(ctx).QueryRow(ctx, `SELECT owner FROM job_opportunity WHERE name = $1`, doc.Str("job")).Scan(&owner)
			return err == nil && owner == a.User
		},
		func(_ context.Context, a actor.Actor) (sq.Sqlizer, error) {
			return sq.Expr(`"lms_job_application"."job" IN (SELECT name FROM job_opportunity WHERE owner = ?)`, a.User), nil
		})
}

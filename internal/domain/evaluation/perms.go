package evaluation

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

// ignorePerms marks a document inserted with ignore_permissions=True. Keys
// starting with "__" are never stored.
const ignorePerms = "__ignore_permissions"

// isPlaceholder reports the model's doctype-level create probe ({"owner": user}).
func isPlaceholder(doc document.Doc) bool { return len(doc) == 1 && doc.Has("owner") }

func isReadPType(pt perm.PType) bool {
	return pt == perm.Read || pt == perm.Select || pt == perm.Print
}

// getEvaluator ports utils.get_evaluator.
func getEvaluator(ctx context.Context, p *platform.Platform, course, batch string) string {
	q := p.Model.DB(ctx)
	var ev *string
	if batch != "" {
		_ = q.QueryRow(ctx, `SELECT evaluator FROM batch_course WHERE parent = $1 AND course = $2 ORDER BY idx LIMIT 1`, batch, course).Scan(&ev)
	} else {
		_ = q.QueryRow(ctx, `SELECT evaluator FROM lms_course WHERE name = $1`, course).Scan(&ev)
	}
	if ev == nil {
		return ""
	}
	return *ev
}

func exists(ctx context.Context, p *platform.Platform, sql string, args ...any) bool {
	var ok bool
	_ = p.Model.DB(ctx).QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}

// evaluatesCertificate ports lms_certificate.evaluates_certificate.
func evaluatesCertificate(ctx context.Context, p *platform.Platform, course, batch, member, user string) bool {
	if course != "" {
		return getEvaluator(ctx, p, course, batch) == user
	}
	if batch == "" {
		return false
	}
	return exists(ctx, p, `SELECT 1 FROM batch_course WHERE parent = $1 AND parenttype = 'LMS Batch' AND evaluator = $2`, batch, user) &&
		exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, member)
}

// certificateHasPermission ports lms_certificate.has_permission.
func certificateHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if a.IsSystemManager() || a.HasAnyRole(common.RoleModerator, common.RoleInstructor) {
		return true
	}
	if a.HasRole(common.RoleEvaluator) {
		if isReadPType(pt) || (pt == perm.Create && isPlaceholder(doc)) {
			return true
		}
		return isAssignedEvaluator(ctx, p, doc, pt, a.User)
	}
	if doc.Str("owner") == a.User {
		return true
	}
	if !isReadPType(pt) {
		return false
	}
	return doc.Bool("published") || doc.Str("member") == a.User
}

// isAssignedEvaluator: scope comes from the stored row, never from the caller's copy.
func isAssignedEvaluator(ctx context.Context, p *platform.Platform, doc document.Doc, pt perm.PType, user string) bool {
	if pt == perm.Create {
		return evaluatesCertificate(ctx, p, doc.Str("course"), doc.Str("batch_name"), doc.Str("member"), user)
	}
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Certificate",
		Fields: []string{"evaluator", "course", "batch_name", "member"}, Filters: store.Eq(map[string]any{"name": doc.Name()})})
	if err != nil || len(rows) == 0 {
		return false
	}
	st := rows[0]
	if st.Str("evaluator") != user && !evaluatesCertificate(ctx, p, st.Str("course"), st.Str("batch_name"), st.Str("member"), user) {
		return false
	}
	if doc.Str("course") == st.Str("course") && doc.Str("batch_name") == st.Str("batch_name") && doc.Str("member") == st.Str("member") {
		return true
	}
	return evaluatesCertificate(ctx, p, doc.Str("course"), doc.Str("batch_name"), doc.Str("member"), user)
}

func isEvaluationAdmin(a actor.Actor) bool {
	return a.IsSystemManager() || a.HasRole(common.RoleModerator)
}

// evaluationHasPermission ports lms_certificate_evaluation.has_permission.
func evaluationHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if isEvaluationAdmin(a) {
		return true
	}
	switch {
	case isReadPType(pt):
		return doc.Str("evaluator") == a.User || doc.Str("member") == a.User
	case pt == perm.Create:
		if isPlaceholder(doc) {
			return true
		}
		return doc.Str("evaluator") == a.User && getEvaluator(ctx, p, doc.Str("course"), doc.Str("batch_name")) == a.User
	case pt == perm.Write || pt == perm.Delete:
		return doc.Str("evaluator") == a.User
	}
	return false
}

// createGate re-checks "create" with the full document (the model only probes a placeholder).
func createGate(p *platform.Platform, doctype string) hooks.Fn {
	return func(hc *hooks.Ctx) error {
		if hc.Doc.Bool(ignorePerms) || !p.Perm.CanDoctype(hc.Actor, doctype, perm.Create) {
			return nil
		}
		if !p.Perm.Can(hc.Ctx, hc.Actor, doctype, perm.Create, hc.Doc) {
			return compat.Permission("No permission for %s", doctype)
		}
		return nil
	}
}

func registerPermissions(p *platform.Platform) {
	p.Perm.RegisterHasPermission("LMS Certificate", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return certificateHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Certificate", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if a.HasAnyRole(common.RoleModerator, common.RoleInstructor, common.RoleEvaluator) {
			return nil, nil
		}
		return sq.Expr(`("lms_certificate"."published" = 1 OR "lms_certificate"."member" = ?)`, a.User), nil
	})
	p.Perm.RegisterHasPermission("LMS Certificate Evaluation", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return evaluationHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Certificate Evaluation", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		if isEvaluationAdmin(a) {
			return nil, nil
		}
		return sq.Expr(`("lms_certificate_evaluation"."evaluator" = ? OR "lms_certificate_evaluation"."member" = ?)`, a.User, a.User), nil
	})
	p.Hooks.On("LMS Certificate", hooks.BeforeInsert, createGate(p, "LMS Certificate"))
	p.Hooks.On("LMS Certificate Evaluation", hooks.BeforeInsert, createGate(p, "LMS Certificate Evaluation"))
}

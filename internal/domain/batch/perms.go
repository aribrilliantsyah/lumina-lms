package batch

import (
	"context"

	sq "github.com/Masterminds/squirrel"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

const (
	roleModerator = "Moderator"
	roleEvaluator = "Batch Evaluator"
	roleCreator   = "Course Creator"
)

// isNewDoc mirrors doc.is_new(): the model checks create against a placeholder
// document that has never been stored.
func isNewDoc(doc document.Doc) bool { return doc.Str("creation") == "" }

// isPlaceholder reports the model's doctype-level create probe ({"owner": user}).
func isPlaceholder(doc document.Doc) bool { return len(doc) == 1 && doc.Has("owner") }

func isReadPType(pt perm.PType) bool {
	return pt == perm.Read || pt == perm.Select || pt == perm.Print
}

// narrowedPType mirrors permissions.NARROWED_PTYPES.
func narrowedPType(pt perm.PType) bool {
	return pt == perm.Write || pt == perm.Delete || pt == perm.Create
}

func registerPermissions(p *platform.Platform) {
	p.Perm.RegisterHasPermission("LMS Batch", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return batchHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Batch", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return batchQueryCondition(ctx, p, a), nil
	})
	p.Perm.RegisterHasPermission("LMS Live Class", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return liveClassHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Live Class", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return liveClassQueryCondition(a), nil
	})
	p.Perm.RegisterHasPermission("LMS Program", func(ctx context.Context, a actor.Actor, doc document.Doc, pt perm.PType) bool {
		return programHasPermission(ctx, p, a, doc, pt)
	})
	p.Perm.RegisterQueryCondition("LMS Program", func(ctx context.Context, a actor.Actor) (sq.Sqlizer, error) {
		return programQueryCondition(ctx, p, a), nil
	})

	// The model checks "create" against an empty placeholder, so the live class
	// batch is authorised here with the full document (Frappe runs has_permission
	// on the doc being inserted). A sudo insert by an actor without the grant is
	// ignore_permissions and is not checked, as in Frappe.
	p.Hooks.On("LMS Live Class", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if !p.Perm.CanDoctype(hc.Actor, "LMS Live Class", perm.Create) {
			return nil
		}
		if !p.Perm.Can(hc.Ctx, hc.Actor, "LMS Live Class", perm.Create, hc.Doc) {
			return compat.Permission("No permission for LMS Live Class")
		}
		return nil
	})

	for _, dt := range []string{"LMS Program", "LMS Program Course", "LMS Program Member"} {
		p.Hooks.On(dt, hooks.Validate, func(hc *hooks.Ctx) error { return childRowMoveGate(p, dt, hc) })
	}
}

func guestBlocked(ctx context.Context, p *platform.Platform, a actor.Actor) bool {
	return a.IsGuest() && !access.GuestAccessAllowed(ctx, p.Store, p.Model.DB(ctx), a.User)
}

func exists(ctx context.Context, p *platform.Platform, sql string, args ...any) bool {
	var ok bool
	_ = p.Model.DB(ctx).QueryRow(ctx, "SELECT EXISTS("+sql+")", args...).Scan(&ok)
	return ok
}

// batchHasPermission ports lms_batch.has_permission.
func batchHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if guestBlocked(ctx, p, a) {
		return false
	}
	if a.HasRole(roleModerator) {
		return true
	}
	if !isReadPType(pt) {
		return isNewDoc(doc) || access.CanAuthorBatch(ctx, p.Model.DB(ctx), doc.Name(), a.User)
	}
	if a.HasRole(roleEvaluator) {
		return true
	}
	if exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, doc.Name(), a.User) {
		return true
	}
	return exists(ctx, p, `SELECT 1 FROM lms_batch WHERE name = $1 AND published = 1`, doc.Name())
}

func batchQueryCondition(ctx context.Context, p *platform.Platform, a actor.Actor) sq.Sqlizer {
	if a.IsAdmin() {
		return nil
	}
	if guestBlocked(ctx, p, a) {
		return sq.Expr("1 = 0")
	}
	if a.HasAnyRole(roleModerator, roleEvaluator) {
		return nil
	}
	return sq.Expr(`("lms_batch"."published" = 1 OR "lms_batch"."name" IN (SELECT batch FROM lms_batch_enrollment WHERE member = ?))`, a.User)
}

// liveClassHasPermission ports lms_live_class.has_permission.
func liveClassHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if a.HasRole(roleModerator) {
		return true
	}
	q := p.Model.DB(ctx)
	if !isReadPType(pt) {
		if pt == perm.Create && isPlaceholder(doc) {
			// The model's doctype-level placeholder; the BeforeInsert hook asks again with the real doc.
			return true
		}
		if !access.CanAuthorBatch(ctx, q, doc.Str("batch_name"), a.User) {
			return false
		}
		if isNewDoc(doc) {
			return true
		}
		stored, _ := p.Store.Value(ctx, q, "LMS Live Class", doc.Name(), "batch_name")
		s := document.ToString(stored)
		return s == "" || access.CanAuthorBatch(ctx, q, s, a.User)
	}
	if a.HasRole(roleEvaluator) {
		return true
	}
	return exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, doc.Str("batch_name"), a.User)
}

func liveClassQueryCondition(a actor.Actor) sq.Sqlizer {
	if a.IsAdmin() || a.HasAnyRole(roleModerator, roleEvaluator) {
		return nil
	}
	return sq.Expr(`("lms_live_class"."batch_name" IN (SELECT batch FROM lms_batch_enrollment WHERE member = ?))`, a.User)
}

// hasProgramAuthoringRole ports lms_program.has_authoring_role.
func hasProgramAuthoringRole(a actor.Actor) bool { return a.HasAnyRole(roleModerator, roleCreator) }

// programHasPermission ports lms_program.has_permission.
func programHasPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doc document.Doc, pt perm.PType) bool {
	if guestBlocked(ctx, p, a) {
		return false
	}
	if !isReadPType(pt) {
		return hasProgramAuthoringRole(a) && hasAuthoredContentPermission(ctx, p, a, "LMS Program", doc, pt)
	}
	if hasProgramAuthoringRole(a) {
		return true
	}
	if exists(ctx, p, `SELECT 1 FROM lms_program_member WHERE parent = $1 AND member = $2`, doc.Name(), a.User) {
		return true
	}
	return exists(ctx, p, `SELECT 1 FROM lms_program WHERE name = $1 AND published = 1`, doc.Name())
}

func programQueryCondition(ctx context.Context, p *platform.Platform, a actor.Actor) sq.Sqlizer {
	if a.IsAdmin() {
		return nil
	}
	if guestBlocked(ctx, p, a) {
		return sq.Expr("1 = 0")
	}
	if hasProgramAuthoringRole(a) {
		return nil
	}
	return sq.Expr(`("lms_program"."published" = 1 OR "lms_program"."name" IN (SELECT parent FROM lms_program_member WHERE member = ?))`, a.User)
}

// hasAuthoredContentPermission ports permissions.has_authored_content_permission.
func hasAuthoredContentPermission(ctx context.Context, p *platform.Platform, a actor.Actor, doctype string, doc document.Doc, pt perm.PType) bool {
	if !narrowedPType(pt) {
		return true
	}
	if a.IsSystemManager() || a.HasRole(roleModerator) {
		return true
	}
	if isNewDoc(doc) || doc.Name() == "" {
		return true
	}
	return isContentAuthor(ctx, p, doctype, doc.Name(), a.User)
}

// storedAuthors ports permissions.stored_authors.
func storedAuthors(ctx context.Context, p *platform.Platform, doctype, name string) []string {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT author FROM lms_content_author
		WHERE parent = $1 AND parenttype = $2 AND parentfield = 'authors' AND coalesce(author, '') <> '' ORDER BY idx`, name, doctype)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			out = append(out, s)
		}
	}
	return out
}

func isContentAuthor(ctx context.Context, p *platform.Platform, doctype, name, user string) bool {
	if authors := storedAuthors(ctx, p, doctype, name); len(authors) > 0 {
		for _, au := range authors {
			if au == user {
				return true
			}
		}
		return false
	}
	owner, _ := p.Store.Value(ctx, p.Model.DB(ctx), doctype, name, "owner")
	return document.ToString(owner) == user
}

// childRowMoveGate ports permissions.refuse_moving_child_rows_out_of_content_the_user_cannot_write.
func childRowMoveGate(p *platform.Platform, doctype string, hc *hooks.Ctx) error {
	dt, err := p.Store.Meta(doctype)
	if err != nil {
		return err
	}
	if dt.IsTable {
		return refuseRowsTakenFromParent(p, hc, doctype, []string{hc.Doc.Name()}, hc.Doc.Str("parent"), hc.Doc.Str("parenttype"))
	}
	for _, f := range dt.Fields {
		if !isTableField(f.Fieldtype) {
			continue
		}
		var names []string
		for _, row := range hc.Doc.Children(f.Fieldname) {
			if n := row.Name(); n != "" {
				names = append(names, n)
			}
		}
		if err := refuseRowsTakenFromParent(p, hc, f.Options, names, hc.Doc.Name(), doctype); err != nil {
			return err
		}
	}
	return nil
}

func isTableField(ft string) bool { return ft == "Table" || ft == "Table MultiSelect" }

func refuseRowsTakenFromParent(p *platform.Platform, hc *hooks.Ctx, childDoctype string, names []string, parent, parenttype string) error {
	if len(names) == 0 {
		return nil
	}
	ctx := hc.Ctx
	q := p.Model.DB(ctx)
	rows, err := q.Query(ctx, "SELECT coalesce(parent,''), coalesce(parenttype,'') FROM "+store.QI(schema.TableName(childDoctype))+" WHERE name = ANY($1)", names)
	if err != nil {
		return err
	}
	type src struct{ parenttype, parent string }
	var stored []src
	for rows.Next() {
		var s src
		if rows.Scan(&s.parent, &s.parenttype) == nil {
			stored = append(stored, s)
		}
	}
	rows.Close()
	checked := map[src]bool{}
	for _, s := range stored {
		if s.parenttype == parenttype && s.parent == parent {
			continue
		}
		ok, seen := checked[s]
		if !seen {
			ok = canWriteStoredParent(p, hc, s.parenttype, s.parent)
			checked[s] = ok
		}
		if !ok {
			return compat.Permission("You do not have permission to move this row out of %s %s", s.parenttype, s.parent)
		}
	}
	return nil
}

func canWriteStoredParent(p *platform.Platform, hc *hooks.Ctx, parenttype, parent string) bool {
	if parenttype == "" || parent == "" {
		return false
	}
	doc, err := p.Store.Get(hc.Ctx, p.Model.DB(hc.Ctx), parenttype, parent)
	if err != nil {
		return false
	}
	return p.Perm.Can(hc.Ctx, hc.Actor, parenttype, perm.Write, doc)
}

package job

import (
	"context"
	"strings"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/platform"
)

// registerAttachments ports Frappe's attach_files_to_document (on_update of
// every doctype) for the job doctypes' Attach fields, plus File.has_permission
// for private files attached to them: whoever may read the document may read
// the file (the job poster downloads applicants' resumes this way).
func registerAttachments(p *platform.Platform, f *files.Files) {
	p.Hooks.On(DocJob, hooks.OnUpdate, func(hc *hooks.Ctx) error { return attachField(hc, "company_logo") })
	p.Hooks.On(DocApplication, hooks.OnUpdate, func(hc *hooks.Ctx) error { return attachField(hc, "resume") })
	if f == nil {
		return
	}
	f.RegisterAccess(func(ctx context.Context, a actor.Actor, file document.Doc) bool {
		dt, dn := file.Str("attached_to_doctype"), file.Str("attached_to_name")
		if (dt != DocJob && dt != DocApplication) || dn == "" || a.IsGuest() {
			return false
		}
		doc, err := p.Store.Get(ctx, p.Model.DB(ctx), dt, dn)
		return err == nil && p.Perm.Can(ctx, a, dt, perm.Read, doc)
	})
}

// attachField links the unattached upload in field to the saved document.
func attachField(hc *hooks.Ctx, field string) error {
	u := hc.Doc.Str(field)
	if !strings.HasPrefix(u, "/files/") && !strings.HasPrefix(u, "/private/files/") {
		return nil
	}
	file, err := attachableFile(hc.Ctx, hc.Tx, u, hc.Doc, hc.Actor.User)
	if err != nil || file == nil {
		return err
	}
	_, err = hc.Tx.Exec(hc.Ctx, `UPDATE file SET attached_to_doctype = $1, attached_to_name = $2, attached_to_field = $3
		WHERE name = $4 AND coalesce(attached_to_name, '') = ''`, hc.Doc.Doctype(), hc.Doc.Name(), field, file.Str("name"))
	return err
}

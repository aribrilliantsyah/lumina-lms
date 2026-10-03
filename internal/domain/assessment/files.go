package assessment

import (
	"context"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/perm"
)

// registerFileAccess lets a private File attached to a quiz submission (answer
// images) or a violation log row (proctoring frames) be read by whoever may
// read the row it hangs off -- Frappe's File.has_permission deferral.
func (m *module) registerFileAccess() {
	m.f.RegisterAccess(func(ctx context.Context, a actor.Actor, file document.Doc) bool {
		name := file.Str("attached_to_name")
		if name == "" {
			return false
		}
		q := m.p.Model.DB(ctx)
		switch file.Str("attached_to_doctype") {
		case dtQuizSubmission:
			return m.canReadQuizSubmission(ctx, a, name)
		case "LMS Quiz Violation Log":
			sub := scalar(ctx, q, `SELECT quiz_submission FROM lms_quiz_violation_log WHERE name = $1`, name)
			return sub != "" && m.p.Perm.CanDoctype(a, "LMS Quiz Violation Log", perm.Read) && m.canReadQuizSubmission(ctx, a, sub)
		case dtAssignmentSubmission:
			d, err := m.p.Store.Get(ctx, q, dtAssignmentSubmission, name)
			return err == nil && m.p.Perm.Can(ctx, a, dtAssignmentSubmission, perm.Read, d)
		}
		return false
	})
}

func (m *module) canReadQuizSubmission(ctx context.Context, a actor.Actor, name string) bool {
	d, err := m.p.Store.Get(ctx, m.p.Model.DB(ctx), dtQuizSubmission, name)
	return err == nil && m.p.Perm.Can(ctx, a, dtQuizSubmission, perm.Read, d)
}

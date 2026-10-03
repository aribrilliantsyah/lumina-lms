package assessment

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/domain/notify"
	"lms/internal/hooks"
	"lms/internal/perm"
	"lms/internal/schema"
	"lms/internal/store"
)

// privilegedRoles is utils.PRIVILEGED_ROLES.
var privilegedRoles = []string{common.RoleModerator, common.RoleInstructor, common.RoleEvaluator, common.RoleSystemManager}

func privileged(a actor.Actor) bool { return a.HasAnyRole(privilegedRoles...) }

// authoredDoctypes carry an `authors` table (AuthoredDocument mixin).
var authoredDoctypes = []string{dtQuiz, dtAssignment, dtExercise, dtQuestion}

func (m *module) registerHooks() {
	h := m.p.Hooks
	for _, dt := range authoredDoctypes {
		h.On(dt, hooks.BeforeInsert, seedAuthors)
		h.On(dt, hooks.Validate, requireAuthorRows)
		h.On(dt, hooks.Validate, m.childRowMoveGate)
	}
	h.On(dtQuiz, hooks.BeforeInsert, m.slugName(dtQuiz, nil))
	h.On(dtAssignment, hooks.BeforeInsert, m.slugName(dtAssignment, reservedNew))
	h.On(dtExercise, hooks.BeforeInsert, m.slugName(dtExercise, reservedNew))

	h.On(dtQuiz, hooks.Validate, validateQuiz)
	h.On(dtQuestion, hooks.Validate, validateQuestion)
	h.On(dtQuestion, hooks.OnUpdate, m.updateQuestionTitle)
	h.On(dtAssignment, hooks.Validate, func(hc *hooks.Ctx) error { return validateScheduleFields(hc.Doc) })
	h.On(dtExercise, hooks.Validate, validateExercise)

	h.On(dtQuizSubmission, hooks.Validate, m.validateQuizSubmission)
	h.On(dtQuizSubmission, hooks.OnUpdate, m.notifyQuizScore)
	h.On(dtAssignmentSubmission, hooks.Validate, m.validateAssignmentSubmission)
	h.On(dtAssignmentSubmission, hooks.OnUpdate, m.attachAnswerImages)
}

// seedAuthors is AuthoredDocument.before_insert.
func seedAuthors(hc *hooks.Ctx) error {
	if len(hc.Doc.Children("authors")) == 0 {
		hc.Doc["authors"] = []document.Doc{{"author": hc.Actor.User}}
	}
	return nil
}

// requireAuthorRows enforces LMS Content Author.author reqd=1 (the generic store
// checks mandatory fields on parents only).
func requireAuthorRows(hc *hooks.Ctx) error {
	for i, row := range hc.Doc.Children("authors") {
		if strings.TrimSpace(row.Str("author")) == "" {
			return compat.Mandatory("Error: Value missing for LMS Content Author: Author (row %d)", i+1)
		}
	}
	return nil
}

var reservedNew = map[string]bool{"new": true}

// slugName is generate_slug-based autoname (insert only, explicit name wins).
func (m *module) slugName(doctype string, reserved map[string]bool) hooks.Fn {
	return func(hc *hooks.Ctx) error {
		if hc.Doc.Str("name") != "" {
			return nil
		}
		base := store.Slugify(hc.Doc.Str("title"))
		taken := func(n string) bool {
			if reserved[n] {
				return true
			}
			ok, _ := m.p.Store.Exists(hc.Ctx, hc.Tx, doctype, n)
			return ok
		}
		name := base
		for i := 2; taken(name); i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		hc.Doc["name"] = name
		return nil
	}
}

// --- child row move gate ---------------------------------------------------

// childRowMoveGate is refuse_moving_child_rows_out_of_content_the_user_cannot_write
// on the parent: a submitted row stored under another parent answers to it.
// Child doctypes never fire their own hooks here (rows are only written
// through their parent), so the parent entry point covers both doors.
func (m *module) childRowMoveGate(hc *hooks.Ctx) error {
	dt, err := m.p.Store.Meta(hc.Doc.Doctype())
	if err != nil {
		return err
	}
	parent := hc.Doc.Name()
	for _, tf := range dt.TableFields() {
		var names []string
		for _, row := range hc.Doc.Children(tf.Fieldname) {
			if n := row.Str("name"); n != "" && !row.Bool("__islocal") {
				names = append(names, n)
			}
		}
		if err := m.refuseRowsTaken(hc, tf.Options, names, parent, dt.Name); err != nil {
			return err
		}
	}
	return nil
}

func (m *module) refuseRowsTaken(hc *hooks.Ctx, childDoctype string, names []string, parent, parenttype string) error {
	if len(names) == 0 {
		return nil
	}
	rows, err := hc.Tx.Query(hc.Ctx, "SELECT coalesce(parent, ''), coalesce(parenttype, '') FROM "+store.QI(schema.TableName(childDoctype))+" WHERE name = ANY($1)", names)
	if err != nil {
		return err
	}
	type src struct{ typ, name string }
	var stored []src
	for rows.Next() {
		var s src
		if rows.Scan(&s.name, &s.typ) == nil {
			stored = append(stored, s)
		}
	}
	rows.Close()
	checked := map[src]bool{}
	for _, s := range stored {
		if s.typ == parenttype && s.name == parent {
			continue
		}
		ok, seen := checked[s]
		if !seen {
			ok = m.canWriteStoredParent(hc, s.typ, s.name)
			checked[s] = ok
		}
		if !ok {
			return compat.Permission("You do not have permission to move this row out of %s %s", s.typ, s.name)
		}
	}
	return nil
}

func (m *module) canWriteStoredParent(hc *hooks.Ctx, parenttype, parent string) bool {
	if parenttype == "" || parent == "" {
		return false
	}
	d, err := m.p.Store.Get(hc.Ctx, hc.Tx, parenttype, parent)
	if err != nil {
		return false
	}
	return m.p.Perm.Can(hc.Ctx, hc.Actor, parenttype, perm.Write, d)
}

// --- schedule ----------------------------------------------------------------

func toTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, !x.IsZero()
	case compat.Datetime:
		return time.Time(x), true
	case compat.Date:
		return time.Time(x), true
	case string:
		if strings.TrimSpace(x) == "" {
			return time.Time{}, false
		}
		t, err := compat.ParseDatetime(x)
		return t, err == nil
	}
	return time.Time{}, false
}

// validateScheduleFields is schedule_utils.validate_schedule_fields.
func validateScheduleFields(d document.Doc) error {
	if !d.Bool("enable_scheduling") {
		d["schedule_start"] = nil
		d["schedule_end"] = nil
		return nil
	}
	start, ok := toTime(d["schedule_start"])
	if !ok {
		return compat.Validation("Schedule Start is required when scheduling is enabled.")
	}
	if end, ok := toTime(d["schedule_end"]); ok && !end.After(start) {
		return compat.Validation("Schedule End must be after Schedule Start.")
	}
	return nil
}

// now returns the wall clock as naive local time, the way Datetime columns store it.
func now() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), n.Hour(), n.Minute(), n.Second(), n.Nanosecond(), time.UTC)
}

// scheduleBlockReason is schedule_utils.get_schedule_block_reason.
func scheduleBlockReason(enabled bool, start, end any) any {
	if !enabled {
		return nil
	}
	n := now()
	if s, ok := toTime(start); ok && n.Before(s) {
		return "not_started"
	}
	if e, ok := toTime(end); ok && n.After(e) {
		return "ended"
	}
	return nil
}

// assertWithinSchedule is schedule_utils.assert_within_schedule.
func assertWithinSchedule(enabled bool, start, end any, label string) error {
	reason := scheduleBlockReason(enabled, start, end)
	if reason == nil {
		return nil
	}
	if reason == "not_started" {
		s, _ := toTime(start)
		return compat.Validation("%s opens on %s.", label, s.Format("02-01-2006 15:04:05"))
	}
	return compat.Validation("The schedule for %s has ended.", label)
}

// isoOffset is schedule_utils.datetime_to_iso (naive values are system-timezone).
func isoOffset(v any) any {
	t, ok := toTime(v)
	if !ok {
		return nil
	}
	local := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.Local)
	if local.Nanosecond() == 0 {
		return local.Format("2006-01-02T15:04:05-07:00")
	}
	return local.Format("2006-01-02T15:04:05.000000-07:00")
}

// enrichSchedule is schedule_utils.enrich_schedule_payload.
func enrichSchedule(d document.Doc) document.Doc {
	d["schedule_block_reason"] = scheduleBlockReason(d.Bool("enable_scheduling"), d["schedule_start"], d["schedule_end"])
	d["schedule_start_iso"] = isoOffset(d["schedule_start"])
	d["schedule_end_iso"] = isoOffset(d["schedule_end"])
	return d
}

// --- LMS Quiz ----------------------------------------------------------------

func commaAnd(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func validateQuiz(hc *hooks.Ctx) error {
	d := hc.Doc
	qs := d.Children("questions")
	counts := map[string]int{}
	for _, q := range qs {
		counts[q.Str("question")]++
	}
	var dup []string
	for i, q := range qs {
		if counts[q.Str("question")] > 1 {
			dup = append(dup, fmt.Sprint(i+1))
		}
	}
	if len(dup) > 0 {
		return compat.Validation("Rows <strong>%s</strong> have the duplicate questions.", commaAnd(dup))
	}
	if !d.Bool("shuffle_questions") && d.Int("limit_questions_to") != 0 {
		d["limit_questions_to"] = 0
	}
	limit := int(d.Int("limit_questions_to"))
	if limit != 0 && limit >= len(qs) {
		return compat.Validation("Limit cannot be greater than or equal to the number of questions in the quiz.")
	}
	if limit != 0 && limit < len(qs) {
		marks := map[int64]bool{}
		for _, q := range qs {
			marks[q.Int("marks")] = true
		}
		if len(marks) > 1 {
			return compat.Validation("All questions should have the same marks if the limit is set.")
		}
	}
	if len(qs) == 0 {
		d["total_marks"] = 0
		d["passing_percentage"] = 100
	} else {
		use := qs
		if limit != 0 {
			use = qs[:limit]
		}
		var total int64
		for _, q := range use {
			total += q.Int("marks")
		}
		d["total_marks"] = total
	}
	types := map[string]bool{}
	for _, q := range qs {
		types[questionType(hc, q)] = true
	}
	if types["Open Ended"] {
		if len(types) > 1 {
			return compat.Validation("If you want open ended questions then make sure each question in the quiz is of open ended type.")
		}
		d["show_answers"] = 0
	}
	d["questions"] = qs
	return validateScheduleFields(d)
}

// questionType reads the row's type, fetching it from the question when the
// row does not carry it yet (fetch_from runs after validate here).
func questionType(hc *hooks.Ctx, row document.Doc) string {
	if t := row.Str("type"); t != "" {
		return t
	}
	var t *string
	_ = hc.Tx.QueryRow(hc.Ctx, `SELECT type FROM lms_question WHERE name = $1`, row.Str("question")).Scan(&t)
	if t == nil {
		return ""
	}
	return *t
}

// --- LMS Question ------------------------------------------------------------

func validateQuestion(hc *hooks.Ctx) error {
	d := hc.Doc
	switch d.Str("type") {
	case "Choices":
		seen := map[string]bool{}
		for i := 1; i <= 10; i++ {
			o := d.Str(fmt.Sprintf("option_%d", i))
			if o == "" {
				continue
			}
			if seen[o] {
				return compat.Validation("Duplicate options found for this question.")
			}
			seen[o] = true
		}
		if d.Str("option_1") == "" || d.Str("option_2") == "" {
			return compat.Validation("Minimum two options are required for multiple choice questions.")
		}
		correct := 0
		for i := 1; i <= 10; i++ {
			if d.Int(fmt.Sprintf("is_correct_%d", i)) == 1 {
				correct++
			}
		}
		if correct > 1 {
			d["multiple"] = 1
		} else {
			d["multiple"] = 0
		}
		if correct == 0 {
			return compat.Validation("At least one option must be correct for this question.")
		}
	case "User Input":
		for i := 1; i <= 10; i++ {
			if d.Str(fmt.Sprintf("possibility_%d", i)) != "" {
				return nil
			}
		}
		return compat.Validation("Add at least one possible answer for this question: <strong>%s</strong>", d.Str("question"))
	}
	return nil
}

// updateQuestionTitle mirrors the question text onto quiz rows (not on insert).
func (m *module) updateQuestionTitle(hc *hooks.Ctx) error {
	if hc.IsNew {
		return nil
	}
	_, err := hc.Tx.Exec(hc.Ctx, `UPDATE lms_quiz_question SET question_detail = $1 WHERE question = $2`, hc.Doc.Str("question"), hc.Doc.Name())
	return err
}

// --- LMS Programming Exercise --------------------------------------------------

func validateExercise(hc *hooks.Ctx) error {
	if len(hc.Doc.Children("test_cases")) == 0 {
		return compat.Validation("At least one test case is required for the programming exercise.")
	}
	return nil
}

// --- LMS Quiz Submission -------------------------------------------------------

func maxAttemptsExceeded(n int64) error {
	return &compat.Error{ExcType: "MaximumAttemptsExceededError", Status: 409,
		Messages: []string{fmt.Sprintf("You have exceeded the maximum number of attempts (%d) for this quiz", n)}}
}

func (m *module) validateQuizSubmission(hc *hooks.Ctx) error {
	d := hc.Doc
	var maxAttempts *int64
	_ = hc.Tx.QueryRow(hc.Ctx, `SELECT max_attempts FROM lms_quiz WHERE name = $1`, d.Str("quiz")).Scan(&maxAttempts)
	if maxAttempts != nil && *maxAttempts != 0 {
		var n int64
		_ = hc.Tx.QueryRow(hc.Ctx, `SELECT count(*) FROM lms_quiz_submission WHERE quiz = $1 AND member = $2`, d.Str("quiz"), d.Str("member")).Scan(&n)
		if n >= *maxAttempts {
			return maxAttemptsExceeded(*maxAttempts)
		}
	}
	rows := d.Children("result")
	var score int64
	for i, r := range rows {
		r["answer"] = sanitizeRichText(r["answer"])
		r["question"] = sanitizeRichText(r["question"])
		if r.Int("marks") > r.Int("marks_out_of") {
			idx := r.Int("idx")
			if idx == 0 {
				idx = int64(i + 1)
			}
			return compat.Validation("Marks for question number %d cannot be greater than the marks allotted for that question.", idx)
		}
		score += r.Int("marks")
	}
	d["result"] = rows
	d["score"] = score
	if score != 0 && d.Int("score_out_of") != 0 {
		d["percentage"] = submissionPercentage(score, d.Int("score_out_of"))
	}
	return nil
}

// submissionPercentage is set_percentage: floored at zero.
func submissionPercentage(score, outOf int64) float64 {
	return math.Max(0, float64(score)/float64(outOf)*100)
}

func (m *module) notifyQuizScore(hc *hooks.Ctx) error {
	d := hc.Doc
	if d.Int("score") == 0 || (hc.Old != nil && hc.Old.Int("score") == d.Int("score")) {
		return nil
	}
	title := d.Str("quiz_title")
	return notify.Notify(hc.Ctx, m.p, notify.Notification{
		ForUser:      d.Str("member"),
		FromUser:     hc.Actor.User,
		Subject:      fmt.Sprintf("You have got a score of <strong>%d</strong> for the quiz <strong>%s</strong>", d.Int("score"), title),
		EmailContent: fmt.Sprintf("There has been an update on your submission. You have got a score of <strong>%d</strong> for the quiz <strong>%s</strong>", d.Int("score"), title),
		DocumentType: dtQuizSubmission,
		DocumentName: d.Name(),
	})
}

// --- LMS Assignment Submission -------------------------------------------------

func (m *module) validateAssignmentSubmission(hc *hooks.Ctx) error {
	d, a := hc.Doc, hc.Actor
	priv := privileged(a)
	if !priv {
		if mem := d.Str("member"); mem != "" && mem != a.User {
			return compat.Permission("You can only submit assignments for your own account.")
		}
		d["member"] = a.User
		for field, def := range map[string]any{"status": "Not Graded", "comments": nil, "evaluator": nil} {
			if hc.Old != nil {
				d[field] = hc.Old[field]
			} else {
				d[field] = def
			}
		}
	}
	d["comments"] = sanitizeRichText(d["comments"])
	d["answer"] = sanitizeRichText(d["answer"])
	if !priv && d.Str("assignment") != "" {
		var title *string
		var enabled *int16
		var start, end *time.Time
		err := hc.Tx.QueryRow(hc.Ctx, `SELECT title, enable_scheduling, schedule_start, schedule_end FROM lms_assignment WHERE name = $1`,
			d.Str("assignment")).Scan(&title, &enabled, &start, &end)
		if err == nil {
			label := "This assignment"
			if title != nil && *title != "" {
				label = *title
			}
			if err := assertWithinSchedule(enabled != nil && *enabled != 0, timeOrNil(start), timeOrNil(end), label); err != nil {
				return err
			}
		}
	}
	if err := m.validateAssignmentDuplicate(hc); err != nil {
		return err
	}
	if d.Str("type") == "URL" && !validURL(d.Str("answer")) {
		return compat.Validation("Please enter a valid URL.")
	}
	if err := m.validateAttachableFile(hc, "assignment_attachment", "Assignment Attachment"); err != nil {
		return err
	}
	if hc.Old != nil && (hc.Old.Str("status") != d.Str("status") || hc.Old.Str("comments") != d.Str("comments")) {
		return notify.Notify(hc.Ctx, m.p, notify.Notification{
			ForUser:      d.Str("member"),
			FromUser:     d.Str("evaluator"),
			Subject:      fmt.Sprintf("The instructor has left a comment on your assignment <strong>%s</strong>", d.Str("assignment_title")),
			EmailContent: d.Str("comments"),
			DocumentType: dtAssignmentSubmission,
			DocumentName: d.Name(),
			Link:         common.LMSRoute(m.p, fmt.Sprintf("assignment-submission/%s/%s", d.Str("assignment"), d.Name())),
		})
	}
	return nil
}

func timeOrNil(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

func (m *module) validateAssignmentDuplicate(hc *hooks.Ctx) error {
	d := hc.Doc
	var exists bool
	_ = hc.Tx.QueryRow(hc.Ctx, `SELECT EXISTS(SELECT 1 FROM lms_assignment_submission WHERE assignment = $1 AND member = $2 AND name <> $3)`,
		d.Str("assignment"), d.Str("member"), d.Str("name")).Scan(&exists)
	if !exists {
		return nil
	}
	var title *string
	if l := d.Str("lesson"); l != "" {
		_ = hc.Tx.QueryRow(hc.Ctx, `SELECT title FROM course_lesson WHERE name = $1`, l).Scan(&title)
	} else {
		_ = hc.Tx.QueryRow(hc.Ctx, `SELECT title FROM lms_assignment WHERE name = $1`, d.Str("assignment")).Scan(&title)
	}
	memberName := d.Str("member_name")
	if memberName == "" {
		var fn *string
		_ = hc.Tx.QueryRow(hc.Ctx, `SELECT full_name FROM "user" WHERE name = $1`, d.Str("member")).Scan(&fn)
		if fn != nil {
			memberName = *fn
		}
	}
	t := "None"
	if title != nil {
		t = *title
	}
	return compat.Validation("A submission for %s by %s already exists.", t, memberName)
}

// validURL is frappe.utils.validate_url(url, True, ["http", "https"]).
func validURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

type fileRow struct{ name, url, attDoctype, attName, owner string }

// attachableFiles is utils.get_attachable_files.
func (m *module) attachableFiles(ctx context.Context, q store.DB, urls []string, doctype, docname, user string) map[string]fileRow {
	out := map[string]fileRow{}
	if len(urls) == 0 {
		return out
	}
	rows, err := q.Query(ctx, `SELECT name, coalesce(file_url,''), coalesce(attached_to_doctype,''), coalesce(attached_to_name,''), coalesce(owner,'')
		FROM file WHERE file_url = ANY($1)`, urls)
	if err != nil {
		return out
	}
	var all []fileRow
	for rows.Next() {
		var r fileRow
		if rows.Scan(&r.name, &r.url, &r.attDoctype, &r.attName, &r.owner) == nil {
			all = append(all, r)
		}
	}
	rows.Close()
	for _, u := range urls {
		var cand *fileRow
		for i := range all {
			r := all[i]
			if r.url == u && docname != "" && r.attDoctype == doctype && r.attName == docname {
				cand = &all[i]
				break
			}
		}
		if cand == nil {
			for i := range all {
				r := all[i]
				if r.url == u && r.attDoctype == "" && r.attName == "" && r.owner == user && user != "Guest" {
					cand = &all[i]
					break
				}
			}
		}
		if cand != nil {
			out[u] = *cand
		}
	}
	return out
}

// validateAttachableFile is utils.validate_attachable_file.
func (m *module) validateAttachableFile(hc *hooks.Ctx, field, label string) error {
	u := hc.Doc.Str(field)
	if !strings.HasPrefix(u, "/private/") || (hc.Old != nil && hc.Old.Str(field) == u) {
		return nil
	}
	if _, ok := m.attachableFiles(hc.Ctx, hc.Tx, []string{u}, hc.Doc.Doctype(), hc.Doc.Name(), hc.Actor.User)[u]; ok {
		return nil
	}
	return compat.Permission("Please upload the file for %s again. Only a file you uploaded can be attached.", label)
}

var imgSrcRE = regexp.MustCompile(`(?i)<img\b[^>]*?\bsrc\s*=\s*["']([^"']*)["']`)

// attachAnswerImages is validate_private_attachments (on_update).
func (m *module) attachAnswerImages(hc *hooks.Ctx) error {
	d := hc.Doc
	if d.Str("type") != "Text" {
		return nil
	}
	var sources []string
	for _, mm := range imgSrcRE.FindAllStringSubmatch(d.Str("answer"), -1) {
		if strings.HasPrefix(mm[1], "/private/files/") {
			sources = append(sources, mm[1])
		}
	}
	files := m.attachableFiles(hc.Ctx, hc.Tx, sources, dtAssignmentSubmission, d.Name(), hc.Actor.User)
	for _, src := range sources {
		if f, ok := files[src]; ok {
			if _, err := hc.Tx.Exec(hc.Ctx, `UPDATE file SET attached_to_doctype = $1, attached_to_name = $2, attached_to_field = 'answer' WHERE name = $3`,
				dtAssignmentSubmission, d.Name(), f.name); err != nil {
				return err
			}
		}
	}
	return nil
}

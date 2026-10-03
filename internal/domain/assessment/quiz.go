package assessment

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"mime"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
)

// Ports of the whitelisted functions of lms/lms/doctype/lms_quiz/lms_quiz.py.

var (
	violationEventTypes = map[string]bool{"tab_switch": true, "no_face": true, "multiple_faces": true, "focus_loss": true, "camera_disconnect": true}
	submissionReasons   = map[string]bool{"manual": true, "timer_expired": true, "max_violations": true, "browser_closed": true}
	allowedImageExts    = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".avif": true, ".bmp": true}
	questionBankTypes   = []string{"Choices", "User Input", "Open Ended"}
)

const (
	maxViolationEvents     = 500
	maxViolationFrameChars = 400_000
	maxViolationFrameBytes = 250 * 1024
	maxViolationFrames     = 40
)

func optionField(i int) string      { return fmt.Sprintf("option_%d", i) }
func correctField(i int) string     { return fmt.Sprintf("is_correct_%d", i) }
func explanationField(i int) string { return fmt.Sprintf("explanation_%d", i) }
func possibilityField(i int) string { return fmt.Sprintf("possibility_%d", i) }

// parseJSONArg is _parse_json_arg: a JSON string (or an already-decoded value).
func parseJSONArg(raw any, label string) (any, error) {
	if s, ok := raw.(string); ok {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return nil, compat.Validation("Invalid %s submitted.", label)
		}
		return v, nil
	}
	return raw, nil
}

func (m *module) canAccessQuiz(ctx context.Context, quiz, user string) bool {
	return m.r.canAccess(ctx, dtQuiz, quiz, user)
}

// --- submit_quiz -------------------------------------------------------------

type quizDetails struct {
	Name, Title, Lesson, Course               string
	TotalMarks, PassingPercentage, MarksToCut int64
	MaxViolations                             int64
	NegativeMarking, Proctoring, Scheduling   bool
	ScheduleStart, ScheduleEnd                any
}

func (m *module) loadQuizDetails(ctx context.Context, quiz string) (*quizDetails, error) {
	d, err := m.p.Store.Get(ctx, m.p.Model.DB(ctx), dtQuiz, quiz)
	if err != nil {
		return nil, nil
	}
	return &quizDetails{
		Name: d.Name(), Title: d.Str("title"), Lesson: d.Str("lesson"), Course: d.Str("course"),
		TotalMarks: d.Int("total_marks"), PassingPercentage: d.Int("passing_percentage"), MarksToCut: d.Int("marks_to_cut"),
		MaxViolations: d.Int("max_violations"), NegativeMarking: d.Bool("enable_negative_marking"),
		Proctoring: d.Bool("enable_proctoring"), Scheduling: d.Bool("enable_scheduling"),
		ScheduleStart: d["schedule_start"], ScheduleEnd: d["schedule_end"],
	}, nil
}

func (m *module) submitQuiz(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	quiz, ok := a["quiz"].(string)
	if !ok {
		return nil, compat.Validation("Invalid quiz.")
	}
	results := []any{}
	if raw := a["results"]; pyTruthy(raw) {
		v, err := parseJSONArg(raw, "quiz results")
		if err != nil {
			return nil, err
		}
		list, ok := v.([]any)
		if !ok {
			return nil, compat.Validation("Invalid quiz results submitted.")
		}
		results = list
	}
	for _, r := range results {
		rm, ok := r.(map[string]any)
		if !ok || !pyTruthy(rm["question_name"]) {
			return nil, compat.Validation("Invalid quiz results submitted.")
		}
		if ans, has := rm["answer"]; has && ans != nil {
			if _, ok := ans.([]any); !ok {
				return nil, compat.Validation("Invalid quiz results submitted.")
			}
		}
	}
	qd, _ := m.loadQuizDetails(ctx, quiz)
	if qd == nil {
		return nil, compat.Validation("Invalid quiz.")
	}
	if !m.canAccessQuiz(ctx, quiz, user) {
		return nil, compat.Permission("You are not authorized to submit this quiz.")
	}
	label := qd.Title
	if label == "" {
		label = "This quiz"
	}
	if err := assertWithinSchedule(qd.Scheduling, qd.ScheduleStart, qd.ScheduleEnd, label); err != nil {
		return nil, err
	}
	var out map[string]any
	err := m.p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
		data, err := m.processResults(ctx, results, qd)
		if err != nil {
			return err
		}
		pr, err := buildProctoringRecord(qd, a.Int("violation_count", 0), a.String("submission_reason"), a["violation_events"])
		if err != nil {
			return err
		}
		sub, err := m.p.Model.Insert(model.Sudo(ctx), document.Doc{
			"doctype": dtQuizSubmission, "quiz": quiz, "result": data.results, "score": 0,
			"score_out_of": qd.TotalMarks, "member": user, "percentage": 0,
			"passing_percentage": qd.PassingPercentage, "violation_count": pr.count, "submission_reason": pr.reason,
		})
		if err != nil {
			return err
		}
		percentage := sub.Float("percentage")
		if err := m.saveProgressAfterQuiz(c, ctx, qd, percentage); err != nil {
			return err
		}
		m.saveViolationEvents(ctx, sub.Name(), user, pr.events)
		if len(data.files) > 0 {
			if _, err := m.p.Model.DB(ctx).Exec(ctx, `UPDATE file SET attached_to_doctype = $1, attached_to_name = $2 WHERE name = ANY($3)`,
				dtQuizSubmission, sub.Name(), data.files); err != nil {
				return err
			}
		}
		out = map[string]any{
			"score": sub.Int("score"), "score_out_of": sub.Int("score_out_of"), "submission": sub.Name(),
			"pass": percentage >= float64(qd.PassingPercentage), "percentage": pyNumber(percentage), "is_open_ended": data.openEnded,
		}
		return nil
	})
	return out, err
}

// pyNumber renders an int-valued float as an int, like Python's Int column readback.
func pyNumber(f float64) any {
	if f == float64(int64(f)) {
		return int64(f)
	}
	return f
}

type processed struct {
	results   []document.Doc
	openEnded bool
	files     []string
}

func (m *module) processResults(ctx context.Context, results []any, qd *quizDetails) (*processed, error) {
	q := m.p.Model.DB(ctx)
	out := &processed{results: []document.Doc{}}
	for _, r := range results {
		rm := r.(map[string]any)
		row, err := queryMap(ctx, q, `SELECT question, marks, question_detail, type FROM lms_quiz_question
			WHERE parent = $1 AND parenttype = 'LMS Quiz' AND question = $2 ORDER BY idx LIMIT 1`, qd.Name, document.ToString(rm["question_name"]))
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, compat.Validation("Invalid quiz results submitted.")
		}
		answers := []string{}
		if list, ok := rm["answer"].([]any); ok {
			for _, x := range list {
				s, _ := x.(string)
				answers = append(answers, s)
			}
		}
		if len(answers) == 0 {
			answers = []string{""}
		}
		res := document.Doc{
			"question_name": row["question"], "question": row["question_detail"],
			"marks_out_of": row["marks"], "question_type": row["type"],
		}
		qname, typ := row.Str("question"), row.Str("type")
		if typ != "Open Ended" {
			var correct bool
			if typ == "User Input" {
				correct = m.checkInputAnswers(ctx, qname, answers[0]) == 1
			} else {
				correct = m.verifyAnswer(ctx, qname, answers)
			}
			res["answer"] = strings.Join(answers, ", ")
			switch {
			case correct:
				res["marks"] = row.Int("marks")
			case qd.NegativeMarking:
				res["marks"] = -qd.MarksToCut
			default:
				res["marks"] = 0
			}
			res["is_correct"] = boolInt(correct)
		} else {
			out.openEnded = true
			res["is_correct"] = 0
			answer, err := m.saveInlineImages(ctx, answers[0], &out.files)
			if err != nil {
				return nil, err
			}
			res["answer"] = sanitizeHTML(answer)
		}
		out.results = append(out.results, res)
	}
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (m *module) questionDetails(ctx context.Context, question string) document.Doc {
	d, err := m.p.Store.Get(ctx, m.p.Model.DB(ctx), dtQuestion, question)
	if err != nil {
		return document.Doc{}
	}
	return d
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// optionIn mirrors Python's `option in answer`, where a NULL option never matches a string.
func optionIn(d document.Doc, i int, answers []string) bool {
	if d[optionField(i)] == nil {
		return false
	}
	return contains(answers, d.Str(optionField(i)))
}

// verifyAnswer is lms_quiz.verify_answer.
func (m *module) verifyAnswer(ctx context.Context, question string, answers []string) bool {
	d := m.questionDetails(ctx, question)
	if d.Bool("multiple") {
		for i := 1; i <= 10; i++ {
			in, correct := optionIn(d, i, answers), d.Bool(correctField(i))
			if in && !correct || correct && !in {
				return false
			}
		}
		return true
	}
	correct := false
	for i := 1; i <= 10; i++ {
		if optionIn(d, i, answers) {
			correct = d.Bool(correctField(i))
		}
	}
	return correct
}

var dataImgRE = regexp.MustCompile(`<img[^>]*src\s*=\s*["'](data:.*?)["']`)

// saveInlineImages is the re.sub(_save_file) pass: data: URIs become private Files.
func (m *module) saveInlineImages(ctx context.Context, answer string, created *[]string) (string, error) {
	var firstErr error
	out := dataImgRE.ReplaceAllStringFunc(answer, func(match string) string {
		if firstErr != nil {
			return match
		}
		sub := dataImgRE.FindStringSubmatch(match)
		repl, err := m.saveDataURL(ctx, sub[1], created)
		if err != nil {
			firstErr = err
			return match
		}
		return repl
	})
	return out, firstErr
}

func (m *module) saveDataURL(ctx context.Context, dataURL string, created *[]string) (string, error) {
	data := strings.SplitN(dataURL, "data:", 2)[1]
	parts := strings.Split(data, ",")
	if len(parts) != 2 {
		return "", compat.Validation("Invalid quiz results submitted.")
	}
	headers, content := parts[0], parts[1]
	mtype := strings.SplitN(headers, ";", 2)[0]
	if !strings.HasPrefix(strings.ToLower(mtype), "image/") {
		return "", compat.Validation("Only image data is allowed in quiz answers.")
	}
	decoded, err := safeB64Decode(content)
	if err != nil {
		return `<img src="#broken-image" alt="Image: Corrupted Data Stream"`, nil
	}
	var filename string
	if i := strings.LastIndex(headers, "filename="); i >= 0 {
		filename = strings.SplitN(headers[i+len("filename="):], ";", 2)[0]
	} else {
		filename = randomFilename(mtype)
	}
	if !allowedImageExts[strings.ToLower(filepath.Ext(filename))] {
		return "", compat.Validation("File type of %s is not allowed in quiz answers.", html.EscapeString(filename))
	}
	f, err := m.f.Save(ctx, filename, bytes.NewReader(decoded), true, nil)
	if err != nil {
		return "", err
	}
	*created = append(*created, f.Name())
	return fmt.Sprintf(`<img src="%s"`, f.Str("file_url")), nil
}

// safeB64Decode is frappe safe_b64decode: tolerant of missing padding.
func safeB64Decode(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if pad := len(s) % 4; pad != 0 {
		s += strings.Repeat("=", 4-pad)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return base64.URLEncoding.DecodeString(s)
	}
	return b, nil
}

// randomFilename is frappe get_random_filename(content_type).
func randomFilename(mtype string) string {
	ext := ""
	if exts, _ := mime.ExtensionsByType(mtype); len(exts) > 0 {
		sort.Strings(exts)
		ext = exts[0]
		if mtype == "image/jpeg" {
			ext = ".jpg"
		}
	}
	return store.RandomHash(12) + ext
}

// --- proctoring ----------------------------------------------------------------

type violationEvent struct {
	eventType, severity string
	timestamp           time.Time
	frame               string
}

type proctoringRecord struct {
	count  int
	reason string
	events []violationEvent
}

func buildProctoringRecord(qd *quizDetails, count int, reason string, rawEvents any) (*proctoringRecord, error) {
	if !submissionReasons[reason] {
		reason = "manual"
	}
	if !qd.Proctoring {
		if reason == "max_violations" {
			reason = "manual"
		}
		return &proctoringRecord{reason: reason}, nil
	}
	events, err := normaliseViolationEvents(rawEvents)
	if err != nil {
		return nil, err
	}
	if pyTruthy(rawEvents) {
		count = 0
		for _, e := range events {
			if e.severity == "violation" {
				count++
			}
		}
	}
	if qd.MaxViolations != 0 && int64(count) >= qd.MaxViolations {
		reason = "max_violations"
	} else if reason == "max_violations" {
		reason = "manual"
	}
	return &proctoringRecord{count: count, reason: reason, events: events}, nil
}

func normaliseViolationEvents(raw any) ([]violationEvent, error) {
	if !pyTruthy(raw) {
		return nil, nil
	}
	v, err := parseJSONArg(raw, "violation events")
	if err != nil {
		return nil, err
	}
	list, ok := v.([]any)
	if !ok {
		return nil, compat.Validation("Invalid violation events submitted.")
	}
	if len(list) > maxViolationEvents {
		list = list[:maxViolationEvents]
	}
	received := now()
	var out []violationEvent
	for _, e := range list {
		em, ok := e.(map[string]any)
		if !ok {
			continue
		}
		typ, _ := em["eventType"].(string)
		if typ == "" {
			typ, _ = em["event_type"].(string)
		}
		if !violationEventTypes[typ] {
			continue
		}
		sev, _ := em["severity"].(string)
		if sev != "violation" && sev != "warning" {
			sev = "violation"
		}
		out = append(out, violationEvent{eventType: typ, severity: sev,
			timestamp: violationTimestamp(em["timestamp"], received), frame: violationFrame(em["frame"])})
	}
	return out, nil
}

func violationFrame(raw any) string {
	s, ok := raw.(string)
	if !ok || !strings.HasPrefix(s, "data:image/") || len(s) > maxViolationFrameChars {
		return ""
	}
	return s
}

// violationTimestamp converts a client UTC stamp to naive system time, never in the future.
func violationTimestamp(raw any, received time.Time) time.Time {
	s, _ := raw.(string)
	if s == "" {
		return received
	}
	t, err := compat.ParseDatetime(s)
	if err != nil {
		return received
	}
	local := t.In(time.Local)
	naive := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), local.Second(), local.Nanosecond(), time.UTC)
	if naive.After(received) {
		return received
	}
	return naive
}

// saveViolationEvents is best effort, like the Python bulk insert.
func (m *module) saveViolationEvents(ctx context.Context, submission, user string, events []violationEvent) {
	if len(events) == 0 {
		return
	}
	q := m.p.Model.DB(ctx)
	ts := now()
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = store.RandomHash(10)
		if _, err := q.Exec(ctx, `INSERT INTO lms_quiz_violation_log(name, creation, modified, modified_by, owner, docstatus, idx,
			quiz_submission, event_type, severity, timestamp) VALUES ($1, $2, $2, $3, $3, 0, 0, $4, $5, $6, $7)`,
			names[i], ts, user, submission, e.eventType, e.severity, e.timestamp); err != nil {
			m.p.Log.Error("could not save quiz violation events", "submission", submission, "err", err)
			return
		}
	}
	saved := 0
	for i, e := range events {
		if saved >= maxViolationFrames {
			break
		}
		if e.frame == "" {
			continue
		}
		if m.saveViolationFrame(ctx, names[i], e.frame) {
			saved++
		}
	}
}

func (m *module) saveViolationFrame(ctx context.Context, logName, dataURL string) bool {
	headers, content, ok := strings.Cut(dataURL, ",")
	if !ok || content == "" {
		return false
	}
	mtype := strings.SplitN(strings.SplitN(headers, "data:", 2)[1], ";", 2)[0]
	if !strings.HasPrefix(strings.ToLower(mtype), "image/") {
		return false
	}
	decoded, err := safeB64Decode(content)
	if err != nil || len(decoded) == 0 || len(decoded) > maxViolationFrameBytes {
		return false
	}
	filename := randomFilename(mtype)
	if !allowedImageExts[strings.ToLower(filepath.Ext(filename))] {
		return false
	}
	_, err = m.f.Save(ctx, filename, bytes.NewReader(decoded), true,
		document.Doc{"attached_to_doctype": "LMS Quiz Violation Log", "attached_to_name": logName})
	if err != nil {
		m.p.Log.Error("could not save proctoring frame", "log", logName, "err", err)
		return false
	}
	return true
}

// saveProgressAfterQuiz marks the quiz's lesson complete through the lesson
// area's save_progress, skipping a lesson the sequential gate still locks.
func (m *module) saveProgressAfterQuiz(c *echo.Context, ctx context.Context, qd *quizDetails, percentage float64) error {
	if qd.Lesson == "" || qd.Course == "" {
		return nil
	}
	if qd.PassingPercentage != 0 && percentage < float64(qd.PassingPercentage) {
		return nil
	}
	q := m.p.Model.DB(ctx)
	course := access.ResolveLessonCourse(ctx, q, qd.Lesson)
	if course == "" || access.LockedLessons(ctx, q, course, actor.From(ctx).User)[qd.Lesson] {
		return nil
	}
	meth, ok := m.p.Methods.Get("lms.lms.doctype.course_lesson.course_lesson.save_progress")
	if !ok || meth.Handler == nil {
		return nil
	}
	// Run inside the submission's transaction, as Python does.
	req := c.Request()
	c.SetRequest(req.WithContext(ctx))
	defer c.SetRequest(req)
	_, err := meth.Handler(c, compat.Args{"lesson": qd.Lesson, "course": course})
	return err
}

// --- other quiz endpoints --------------------------------------------------------

func (m *module) isOpenEndedSubmission(c *echo.Context, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	q := m.p.Model.DB(ctx)
	quiz := scalar(ctx, q, `SELECT quiz FROM lms_quiz_submission WHERE name = $1`, a.String("submission"))
	if quiz == "" {
		return false, nil
	}
	typ := scalar(ctx, q, `SELECT type FROM lms_quiz_question WHERE parent = $1 ORDER BY creation LIMIT 1`, quiz)
	return typ == "Open Ended", nil
}

func (m *module) getQuizViolationLogs(c *echo.Context, a compat.Args) (any, error) {
	ctx, act := common.Ctx(c), common.Actor(c)
	q := m.p.Model.DB(ctx)
	name := a.String("submission")
	sub, err := m.p.Store.Get(ctx, q, dtQuizSubmission, name)
	if err != nil {
		return nil, compat.Validation("Invalid submission.")
	}
	if sub.Str("member") != act.User && !m.p.Perm.Can(ctx, act, dtQuizSubmission, perm.Read, sub) {
		return nil, compat.Permission("Insufficient Permission")
	}
	logs, err := queryMaps(ctx, q, `SELECT name, event_type, severity, timestamp FROM lms_quiz_violation_log
		WHERE quiz_submission = $1 ORDER BY timestamp ASC`, name)
	if err != nil {
		return nil, err
	}
	if len(logs) == 0 {
		return logs, nil
	}
	names := make([]string, len(logs))
	for i, l := range logs {
		names[i] = l.Str("name")
	}
	frames, err := queryMaps(ctx, q, `SELECT attached_to_name, file_url FROM file WHERE attached_to_doctype = 'LMS Quiz Violation Log' AND attached_to_name = ANY($1)`, names)
	if err != nil {
		return nil, err
	}
	byLog := map[string]any{}
	for _, f := range frames {
		byLog[f.Str("attached_to_name")] = f["file_url"]
	}
	for _, l := range logs {
		l["frame"] = byLog[l.Str("name")]
	}
	return logs, nil
}

var answerAdminRoles = []string{"System Manager", "Moderator", "Course Creator", "Batch Evaluator"}

func (m *module) checkAnswer(c *echo.Context, a compat.Args) (any, error) {
	ctx, act := common.Ctx(c), common.Actor(c)
	q := m.p.Model.DB(ctx)
	quiz, question := a.String("quiz"), a.String("question")
	if !m.canAccessQuiz(ctx, quiz, act.User) {
		m.p.Log.Warn("Quiz answer check denied", "user", act.User, "quiz", quiz)
		return nil, compat.Permission("You are not authorized to view this quiz.")
	}
	if !exists(ctx, q, `SELECT 1 FROM lms_quiz_question WHERE parent = $1 AND question = $2`, quiz, question) {
		return nil, compat.Permission("Question not found in this quiz.")
	}
	if !act.HasAnyRole(answerAdminRoles...) && scalar(ctx, q, `SELECT show_answers::text FROM lms_quiz WHERE name = $1`, quiz) != "1" {
		return nil, compat.Permission("Live answer checking is not enabled for this quiz.")
	}
	answers := []any{}
	if raw := a["answers"]; pyTruthy(raw) {
		v, err := parseJSONArg(raw, "answers")
		if err != nil {
			return nil, err
		}
		list, ok := v.([]any)
		if !ok {
			return nil, compat.Validation("Invalid answers submitted.")
		}
		answers = list
	}
	if a.String("question_type") == "Choices" {
		return m.checkChoiceAnswers(ctx, question, answers), nil
	}
	answer := ""
	if len(answers) > 0 {
		answer, _ = answers[0].(string)
	}
	return m.checkInputAnswers(ctx, question, answer), nil
}

// checkChoiceAnswers: per option 1 correct pick, 0 wrong/unpicked, 2 missed correct.
func (m *module) checkChoiceAnswers(ctx context.Context, question string, answers []any) []int64 {
	d := m.questionDetails(ctx, question)
	picked := []string{}
	hasNil := false
	for _, x := range answers {
		if x == nil {
			hasNil = true
			continue
		}
		picked = append(picked, document.ToString(x))
	}
	out := make([]int64, 0, 10)
	for i := 1; i <= 10; i++ {
		in := optionIn(d, i, picked) || (d[optionField(i)] == nil && hasNil)
		switch {
		case in:
			out = append(out, d.Int(correctField(i)))
		case d.Bool(correctField(i)):
			out = append(out, 2)
		default:
			out = append(out, 0)
		}
	}
	return out
}

func (m *module) requireAuthorRole(ctx context.Context, user, msg string) error {
	q := m.p.Model.DB(ctx)
	if access.HasModeratorRole(ctx, q, user) || access.HasInstructorRole(ctx, q, user) {
		return nil
	}
	return compat.Permission("%s", msg)
}

func (m *module) getQuestionMeta(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	if err := m.requireAuthorRole(ctx, user, "You are not permitted to read question details."); err != nil {
		return nil, err
	}
	raw := a["questions"]
	if s, ok := raw.(string); ok {
		var v any
		if json.Unmarshal([]byte(s), &v) != nil {
			return nil, compat.Validation("questions must be a JSON list of question names.")
		}
		raw = v
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, compat.Validation("questions must be a list.")
	}
	names := []string{}
	for _, x := range list {
		if s, ok := x.(string); ok && s != "" {
			names = append(names, s)
		}
	}
	meta := map[string]any{}
	if len(names) == 0 {
		return meta, nil
	}
	q := m.p.Model.DB(ctx)
	rows, err := queryMaps(ctx, q, `SELECT question, parent FROM lms_quiz_question WHERE question = ANY($1) AND parenttype = 'LMS Quiz'`, names)
	if err != nil {
		return nil, err
	}
	seen := map[string]map[string]bool{}
	for _, r := range rows {
		k := r.Str("question")
		if seen[k] == nil {
			seen[k] = map[string]bool{}
		}
		seen[k][r.Str("parent")] = true
	}
	qs, err := queryMaps(ctx, q, `SELECT name, type, multiple FROM lms_question WHERE name = ANY($1)`, names)
	if err != nil {
		return nil, err
	}
	for _, x := range qs {
		meta[x.Str("name")] = map[string]any{"quizzes": len(seen[x.Str("name")]), "type": x["type"], "multiple": x.Int("multiple")}
	}
	return meta, nil
}

// nameList is _name_list: a list argument that may arrive as JSON.
func nameList(v any) []string {
	if s, ok := v.(string); ok {
		var x any
		if json.Unmarshal([]byte(s), &x) != nil {
			return nil
		}
		v = x
	}
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (m *module) getQuestionBank(c *echo.Context, a compat.Args) (any, error) {
	ctx, user := common.Ctx(c), common.Actor(c).User
	if err := m.requireAuthorRole(ctx, user, "You are not permitted to access the question bank."); err != nil {
		return nil, err
	}
	var filters []store.Filter
	var offered []any
	for _, t := range nameList(a["allowed_types"]) {
		if contains(questionBankTypes, t) {
			offered = append(offered, t)
		}
	}
	qt, _ := a["question_type"].(string)
	if contains(questionBankTypes, qt) {
		if len(offered) > 0 && !containsAny(offered, qt) {
			return []any{}, nil
		}
		filters = append(filters, store.Filter{Field: "type", Op: "=", Value: qt})
	} else if len(offered) > 0 {
		filters = append(filters, store.Filter{Field: "type", Op: "in", Value: offered})
	}
	if ex := nameList(a["exclude"]); len(ex) > 0 {
		vals := make([]any, len(ex))
		for i, x := range ex {
			vals[i] = x
		}
		filters = append(filters, store.Filter{Field: "name", Op: "not in", Value: vals})
	}
	lq := store.ListQuery{Doctype: dtQuestion, Fields: []string{"name", "question", "type", "multiple", "marks"},
		Filters: filters, OrderBy: "modified desc", Limit: 100}
	if s, ok := a["search"].(string); ok && s != "" {
		like := "%" + strings.TrimSpace(s) + "%"
		lq.OrFilters = []store.Filter{{Field: "question", Op: "like", Value: like}, {Field: "name", Op: "like", Value: like}}
	}
	q := m.p.Model.DB(ctx)
	rows, err := m.p.Store.List(ctx, q, lq)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []any{}, nil
	}
	inQuiz := map[string]bool{}
	if quiz, ok := a["quiz"].(string); ok && quiz != "" {
		qq, _ := queryMaps(ctx, q, `SELECT question FROM lms_quiz_question WHERE parent = $1 AND parenttype = 'LMS Quiz'`, quiz)
		for _, r := range qq {
			inQuiz[r.Str("question")] = true
		}
	}
	for _, r := range rows {
		r["already_in_quiz"] = inQuiz[r.Name()]
		if r["marks"] != nil {
			r["default_marks"] = r.Int("marks")
		} else {
			r["default_marks"] = 1
		}
	}
	return rows, nil
}

func containsAny(xs []any, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// pyTruthy is Python truthiness for decoded JSON values.
func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return compat.Truthy(v)
}

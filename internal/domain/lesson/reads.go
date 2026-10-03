package lesson

import (
	"context"
	"log/slog"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

func userOf(c *echo.Context) string {
	u := actor.From(c.Request().Context()).User
	if u == "" {
		return "Guest"
	}
	return u
}

// getCourseOutline ports utils.get_course_outline.
func getCourseOutline(p *platform.Platform) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		q := p.Model.DB(ctx)
		user := userOf(c)
		if raw, ok := a["course"]; ok && raw != nil {
			if _, isStr := raw.(string); !isStr {
				return nil, compat.Validation("Course must be a string.")
			}
		}
		course := a.String("course")
		progress := a.Bool("progress")
		if !access.GuestAccessAllowed(ctx, p.Store, q, user) || !canViewCourse(ctx, q, course, user) {
			return []any{}, nil
		}
		chapters, err := queryMaps(ctx, q, `SELECT cr.idx AS idx, ch.name AS name, ch.title AS title,
			ch.is_scorm_package AS is_scorm_package, ch.scorm_package AS scorm_package
			FROM chapter_reference cr JOIN course_chapter ch ON ch.name = cr.chapter
			WHERE cr.parent = $1 ORDER BY cr.idx`, course)
		if err != nil {
			return nil, err
		}
		if len(chapters) == 0 {
			return []any{}, nil
		}
		hasScorm := false
		for _, ch := range chapters {
			if ch.Bool("is_scorm_package") && ch.Str("scorm_package") != "" {
				hasScorm = true
			}
		}
		if hasScorm && !access.CanModifyCourse(ctx, q, course, user) {
			for _, ch := range chapters {
				ch["scorm_package"] = nil
			}
		}
		names := make([]string, len(chapters))
		for i, ch := range chapters {
			names[i] = ch.Name()
		}
		lessonRows, err := queryMaps(ctx, q, `SELECT lr.parent AS chapter_name, lr.idx AS lesson_idx, cl.name, cl.title,
			cl.include_in_preview, cl.body, cl.content, cl.youtube, cl.quiz_id, cl.question, cl.file_type, cl.course, cl.chapter
			FROM lesson_reference lr JOIN course_lesson cl ON cl.name = lr.lesson
			WHERE lr.parent = ANY($1) ORDER BY lr.idx`, names)
		if err != nil {
			return nil, err
		}
		files, err := scormFiles(ctx, q, chapters)
		if err != nil {
			return nil, err
		}
		completed := map[string]bool{}
		enforce := false
		if progress {
			completed = completedLessons(ctx, q, course, user, lessonRows)
			enforce = access.EnforcesLessonCompletion(ctx, q, course, user)
		}
		return buildOutline(chapters, lessonRows, files, completed, progress, enforce), nil
	}
}

// canViewCourse ports utils.can_view_course.
func canViewCourse(ctx context.Context, q store.DB, course, user string) bool {
	var published *int16
	if err := q.QueryRow(ctx, `SELECT published FROM lms_course WHERE name = $1`, course).Scan(&published); err != nil {
		return false
	}
	if published != nil && *published != 0 {
		return true
	}
	if user == "Guest" {
		return false
	}
	return access.CanModifyCourse(ctx, q, course, user) || access.GetMembership(ctx, q, course, user) != nil
}

func scormFiles(ctx context.Context, q store.DB, chapters []document.Doc) (map[string]document.Doc, error) {
	var names []string
	for _, ch := range chapters {
		if ch.Bool("is_scorm_package") && ch.Str("scorm_package") != "" {
			names = append(names, ch.Str("scorm_package"))
		}
	}
	out := map[string]document.Doc{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := queryMaps(ctx, q, `SELECT name, file_name, file_size, file_url FROM file WHERE name = ANY($1)`, names)
	for _, r := range rows {
		out[r.Name()] = r
	}
	return out, err
}

func completedLessons(ctx context.Context, q store.DB, course, user string, rows []document.Doc) map[string]bool {
	out := map[string]bool{}
	if user == "Guest" || len(rows) == 0 {
		return out
	}
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.Name()
	}
	done, _ := pluck(ctx, q, `SELECT lesson FROM lms_course_progress WHERE course = $1 AND member = $2 AND status = 'Complete' AND lesson = ANY($3)`, course, user, names)
	for _, l := range done {
		out[l] = true
	}
	return out
}

// buildOutline ports utils.build_outline.
func buildOutline(chapters, lessonRows []document.Doc, files map[string]document.Doc, completed map[string]bool, progress, enforce bool) []document.Doc {
	chapterIdx := map[string]any{}
	for _, ch := range chapters {
		chapterIdx[ch.Name()] = ch["idx"]
	}
	byChapter := map[string][]document.Doc{}
	for _, lr := range lessonRows {
		l := document.Doc{
			"name": lr["name"], "title": lr["title"], "include_in_preview": lr["include_in_preview"],
			"icon":    lessonIcon(lr.Str("body"), lr.Str("content")),
			"youtube": lr["youtube"], "quiz_id": lr["quiz_id"], "question": lr["question"],
			"file_type": lr["file_type"], "course": lr["course"], "chapter": lr["chapter"],
			"number": document.ToString(chapterIdx[lr.Str("chapter_name")]) + "-" + lr.Str("lesson_idx"),
		}
		if progress {
			l["is_complete"] = completed[lr.Name()]
		}
		byChapter[lr.Str("chapter_name")] = append(byChapter[lr.Str("chapter_name")], l)
	}
	if progress && enforce {
		var ordered []string
		for _, ch := range chapters {
			for _, l := range byChapter[ch.Name()] {
				ordered = append(ordered, l.Name())
			}
		}
		locked := access.ComputeLockedLessons(ordered, completed)
		for _, ls := range byChapter {
			for _, l := range ls {
				l["locked"] = 0
				if locked[l.Name()] {
					l["locked"] = 1
					l["quiz_id"] = nil
				}
			}
		}
	}
	out := []document.Doc{}
	for _, ch := range chapters {
		lessons := byChapter[ch.Name()]
		if lessons == nil {
			lessons = []document.Doc{}
		}
		d := document.Doc{"name": ch["name"], "title": ch["title"], "is_scorm_package": ch["is_scorm_package"],
			"scorm_package": ch["scorm_package"], "idx": ch["idx"], "lessons": lessons}
		if f, ok := files[ch.Str("scorm_package")]; ok && ch.Bool("is_scorm_package") && ch.Str("scorm_package") != "" {
			d["scorm_package"] = f
		}
		out = append(out, d)
	}
	return out
}

// lessonIndex ports utils.get_lesson_index.
func lessonIndex(ctx context.Context, q store.DB, lesson string) string {
	ref, _ := queryMap(ctx, q, `SELECT idx, parent FROM lesson_reference WHERE lesson = $1 ORDER BY creation LIMIT 1`, lesson)
	if ref == nil {
		return "1-1"
	}
	ch, _ := queryMap(ctx, q, `SELECT idx FROM chapter_reference WHERE chapter = $1 ORDER BY creation LIMIT 1`, ref.Str("parent"))
	if ch == nil {
		return "1-1"
	}
	return ch.Str("idx") + "-" + ref.Str("idx")
}

func courseTitle(ctx context.Context, q store.DB, course string) any {
	return nullableScalar(ctx, q, `SELECT title FROM lms_course WHERE name = $1`, course)
}

func nullableScalar(ctx context.Context, q store.DB, sql string, args ...any) any {
	var v *string
	if err := q.QueryRow(ctx, sql, args...).Scan(&v); err != nil || v == nil {
		return nil
	}
	return *v
}

// gateRedirect ports utils._gate_redirect.
func gateRedirect(ctx context.Context, q store.DB, course, user string) map[string]any {
	_, resume := access.LessonGate(ctx, q, course, user)
	if resume == "" {
		return map[string]any{}
	}
	return map[string]any{"locked": 1, "not_found": 1, "title": "Lesson not found",
		"course_title": courseTitle(ctx, q, course), "redirect_to": lessonIndex(ctx, q, resume)}
}

// getLesson ports utils.get_lesson.
func getLesson(p *platform.Platform) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		q := p.Model.DB(ctx)
		user := userOf(c)
		if !access.GuestAccessAllowed(ctx, p.Store, q, user) {
			return map[string]any{}, nil
		}
		course := a.String("course")
		chapter, lesson := a.Int("chapter", 0), a.Int("lesson", 0)
		chRow, err := queryMap(ctx, q, `SELECT cr.chapter AS name, ch.title AS title FROM chapter_reference cr
			JOIN course_chapter ch ON ch.name = cr.chapter WHERE cr.parent = $1 AND cr.idx = $2 LIMIT 1`, course, chapter)
		if err != nil {
			return nil, err
		}
		if chRow == nil {
			return gateRedirect(ctx, q, course, user), nil
		}
		lessonName := scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, chRow.Name(), lesson)
		if lessonName == "" {
			return gateRedirect(ctx, q, course, user), nil
		}
		d, err := queryMap(ctx, q, `SELECT name, title, include_in_preview, is_scorm_package, body, creation, youtube, quiz_id,
			question, file_type, instructor_notes, course, content, instructor_content FROM course_lesson WHERE name = $1`, lessonName)
		if err != nil {
			return nil, err
		}
		if d == nil {
			return gateRedirect(ctx, q, course, user), nil
		}
		locked, resume := access.LessonGate(ctx, q, course, user)
		if locked[lessonName] {
			redirect := "1-1"
			if resume != "" {
				redirect = lessonIndex(ctx, q, resume)
			}
			return map[string]any{"locked": 1, "title": d["title"], "course_title": courseTitle(ctx, q, course), "redirect_to": redirect}, nil
		}
		if d.Bool("is_scorm_package") {
			return map[string]any{"is_scorm_package": true, "chapter_name": chRow.Name()}, nil
		}
		var membership any = false
		if m := membershipDoc(ctx, q, course, user); m != nil {
			membership = m
		}
		info, _ := queryMap(ctx, q, `SELECT title, paid_certificate, disable_self_learning FROM lms_course WHERE name = $1`, course)
		if info == nil {
			info = document.Doc{}
		}
		isInstructor, canAccess := access.ResolveLessonAccess(ctx, p.Store, q, lessonName, user)
		if !canAccess {
			return map[string]any{"no_preview": 1, "title": d["title"], "course_title": info["title"],
				"disable_self_learning": info["disable_self_learning"]}, nil
		}
		if !isInstructor {
			d["instructor_content"] = nil
			d["instructor_notes"] = nil
		}
		var progress any = 0
		if user != "Guest" {
			progress = lessonProgress(ctx, q, d.Str("course"), lessonName, user)
		}
		prev, next := neighbourLessons(ctx, q, course, chapter, lesson)
		instructors, err := courseInstructors(ctx, q, course)
		if err != nil {
			return nil, err
		}
		videos, err := queryMaps(ctx, q, `SELECT source, watch_time FROM lms_video_watch_duration WHERE lesson = $1 AND member = $2 ORDER BY creation DESC`, lessonName, user)
		if err != nil {
			return nil, err
		}
		d["chapter_title"] = chRow["title"]
		d["next"] = next
		d["progress"] = progress
		d["prev"] = prev
		d["membership"] = membership
		d["icon"] = lessonIcon(d.Str("body"), d.Str("content"))
		d["instructors"] = instructors
		d["course_title"] = info["title"]
		d["paid_certificate"] = info["paid_certificate"]
		d["disable_self_learning"] = info["disable_self_learning"]
		d["videos"] = videos
		d["content"] = rewritePrivateMedia(d["content"])
		d["instructor_content"] = rewritePrivateMedia(d["instructor_content"])
		return d, nil
	}
}

// membershipDoc is utils.get_membership as a dict (nil when not enrolled).
func membershipDoc(ctx context.Context, q store.DB, course, member string) document.Doc {
	d, _ := queryMap(ctx, q, `SELECT name, current_lesson, progress, member, course, purchased_certificate, certificate
		FROM lms_enrollment WHERE member = $1 AND course = $2 ORDER BY creation LIMIT 1`, member, course)
	return d
}

// lessonProgress ports utils.get_progress: the progress row name or nil.
func lessonProgress(ctx context.Context, q store.DB, course, lesson, member string) any {
	return nullableScalar(ctx, q, `SELECT name FROM lms_course_progress WHERE course = $1 AND member = $2 AND lesson = $3 AND status = 'Complete' LIMIT 1`, course, member, lesson)
}

// neighbourLessons ports utils.get_neighbour_lesson.
func neighbourLessons(ctx context.Context, q store.DB, course string, chapter, lesson int) (any, any) {
	rows, err := queryMaps(ctx, q, `SELECT cr.idx AS chapter_idx, lr.idx AS lesson_idx FROM chapter_reference cr
		JOIN lesson_reference lr ON lr.parent = cr.chapter WHERE cr.parent = $1 ORDER BY cr.idx, lr.idx`, course)
	if err != nil {
		return nil, nil
	}
	numbers := make([]string, len(rows))
	for i, r := range rows {
		numbers[i] = r.Str("chapter_idx") + "." + r.Str("lesson_idx")
	}
	i := pyIndex(numbers, document.ToString(chapter)+"."+document.ToString(lesson))
	if i < 0 {
		return nil, nil
	}
	var prev, next any
	if i > 0 {
		prev = numbers[i-1]
	}
	if i+1 < len(numbers) {
		next = numbers[i+1]
	}
	return prev, next
}

// courseInstructors ports utils.get_instructors("LMS Course", course).
func courseInstructors(ctx context.Context, q store.DB, course string) ([]document.Doc, error) {
	return queryMaps(ctx, q, `SELECT u.name, u.username, u.full_name, u.user_image, u.first_name, u.bio
		FROM course_instructor ci JOIN "user" u ON u.name = ci.instructor
		WHERE ci.parent = $1 AND ci.parenttype = 'LMS Course' ORDER BY ci.idx`, course)
}

// getLessonCreationDetails ports utils.get_lesson_creation_details.
func getLessonCreationDetails(p *platform.Platform) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		act := actor.From(ctx)
		if !act.IsAdmin() && !act.HasAnyRole("Moderator", "Course Creator") {
			return nil, compat.Permission("Not permitted")
		}
		q := p.Model.DB(ctx)
		course := a.String("course")
		chapterName := scalar(ctx, q, `SELECT chapter FROM chapter_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, course, a.Int("chapter", 0))
		lessonName := scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 AND idx = $2 LIMIT 1`, chapterName, a.Int("lesson", 0))
		var lesson any
		if lessonName != "" {
			d, err := queryMap(ctx, q, `SELECT name, title, include_in_preview, body, content, instructor_notes, instructor_content,
				youtube, quiz_id FROM course_lesson WHERE name = $1`, lessonName)
			if err != nil {
				return nil, err
			}
			if d != nil {
				lesson = d
			}
		}
		var chapter any
		if d, _ := queryMap(ctx, q, `SELECT title, name FROM course_chapter WHERE name = $1`, chapterName); d != nil {
			chapter = d
		}
		return map[string]any{"course_title": courseTitle(ctx, q, course), "chapter": chapter, "lesson": lesson}, nil
	}
}

// scormLesson ports course_chapter.get_scorm_lesson.
func scormLesson(ctx context.Context, q store.DB, chapter string) string {
	return scalar(ctx, q, `SELECT lesson FROM lesson_reference WHERE parent = $1 ORDER BY idx ASC LIMIT 1`, chapter)
}

// resolveScormAccess ports course_chapter.resolve_scorm_access: (canAccess, locked).
func resolveScormAccess(ctx context.Context, p *platform.Platform, course, lesson, user string) (bool, bool) {
	q := p.Model.DB(ctx)
	if lesson == "" || !access.CanAccessLesson(ctx, p.Store, q, lesson, user, false) {
		return false, false
	}
	return true, access.LockedLessons(ctx, q, course, user)[lesson]
}

// getScormPlayback ports course_chapter.get_scorm_playback.
func getScormPlayback(p *platform.Platform) compat.Handler {
	return func(c *echo.Context, a compat.Args) (any, error) {
		ctx := c.Request().Context()
		q := p.Model.DB(ctx)
		chapter, ok := a["chapter"].(string)
		if !ok || chapter == "" {
			return nil, compat.Validation("chapter must be a non-empty string")
		}
		row, err := queryMap(ctx, q, `SELECT name, course, title, course_title, launch_file FROM course_chapter WHERE name = $1`, chapter)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, compat.NotFound("Chapter %s not found", chapter)
		}
		act := actor.From(ctx)
		full, err := p.Store.Get(ctx, q, "Course Chapter", row.Name())
		if err != nil {
			return nil, err
		}
		if !p.Perm.Can(ctx, act, "Course Chapter", perm.Read, full) {
			return nil, compat.Permission("No permission for Course Chapter")
		}
		user := userOf(c)
		lesson := scormLesson(ctx, q, row.Name())
		canAccess, locked := resolveScormAccess(ctx, p, row.Str("course"), lesson, user)
		if locked {
			slog.Warn("SCORM launch file withheld from a locked chapter", "user", user, "chapter", row.Name())
		}
		var lessonOut, launch any
		if lesson != "" {
			lessonOut = lesson
		}
		if canAccess && !locked {
			launch = row["launch_file"]
		}
		return map[string]any{
			"chapter": row["name"], "course": row["course"], "title": row["title"], "course_title": row["course_title"],
			"lesson": lessonOut, "locked": b2i(locked), "can_access": b2i(canAccess), "launch_file": launch,
		}, nil
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

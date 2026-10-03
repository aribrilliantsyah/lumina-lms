package course

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	defaultPageLength = 24
	maxPageLength     = 120
)

// courseFields is utils.get_course_fields.
var courseFields = []string{
	"name", "title", "tags", "image", "video_link", "card_gradient", "short_introduction", "description",
	"published", "upcoming", "featured", "disable_self_learning", "published_on", "category", "status",
	"paid_course", "paid_certificate", "course_price", "currency", "amount_usd", "enable_certification",
	"lessons", "enrollments", "rating",
}

func registerReads(p *platform.Platform) {
	p.Methods.AddGuest("lms.lms.utils.get_courses", func(c *echo.Context, a compat.Args) (any, error) {
		return getCourses(c, p, a)
	})
	p.Methods.AddGuest("lms.lms.utils.get_course_count", func(c *echo.Context, a compat.Args) (any, error) {
		return getCourseCount(common.Ctx(c), p, a)
	})
	p.Methods.AddGuest("lms.lms.utils.get_course_categories", func(c *echo.Context, a compat.Args) (any, error) {
		return getCourseCategories(common.Ctx(c), p)
	})
	p.Methods.AddGuest("lms.lms.utils.get_course_details", func(c *echo.Context, a compat.Args) (any, error) {
		return getCourseDetails(common.Ctx(c), p, a.String("course"))
	})
	p.Methods.AddGuest("lms.lms.utils.get_related_courses", func(c *echo.Context, a compat.Args) (any, error) {
		return getRelatedCourses(common.Ctx(c), p, a.String("course"))
	})
	p.Methods.AddGuest("lms.lms.utils.get_reviews", func(c *echo.Context, a compat.Args) (any, error) {
		return getReviews(common.Ctx(c), p, a.String("course"))
	})
	p.Methods.AddGuest("lms.lms.utils.get_course_completion_data", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		q := db(ctx, p)
		all := count(ctx, q, `SELECT count(*) FROM lms_enrollment`)
		done := count(ctx, q, `SELECT count(*) FROM lms_enrollment WHERE progress::text LIKE '%100%'`)
		return []map[string]any{{"label": "Completed", "value": done}, {"label": "In Progress", "value": all - done}}, nil
	})
	p.Methods.Add("lms.lms.api.get_my_courses", func(c *echo.Context, a compat.Args) (any, error) {
		return getMyCourses(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.get_created_courses", func(c *echo.Context, a compat.Args) (any, error) {
		return getCreatedCourses(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.get_course_progress_distribution", func(c *echo.Context, a compat.Args) (any, error) {
		return getCourseProgressDistribution(common.Ctx(c), p, a.String("course"))
	})
}

func guestAccessAllowed(ctx context.Context, p *platform.Platform) bool {
	return access.GuestAccessAllowed(ctx, p.Store, db(ctx, p), actor.From(ctx).User)
}

// courseFilters is the parsed result of utils.update_course_filters.
type courseFilters struct {
	filters      map[string]any
	orFilters    map[string]any
	showFeatured bool
}

// parseCourseFilters ports is_self_scoped + update_course_filters + restrict_to_published.
func parseCourseFilters(ctx context.Context, p *platform.Platform, a compat.Args) (courseFilters, error) {
	raw := map[string]any{}
	if err := a.JSON("filters", &raw); err != nil {
		return courseFilters{}, compat.Validation("Invalid filters")
	}
	if raw == nil {
		raw = map[string]any{}
	}
	user := actor.From(ctx).User
	q := db(ctx, p)
	selfScoped := compat.Truthy(raw["created"]) || compat.Truthy(raw["enrolled"])
	cf := courseFilters{filters: raw, orFilters: map[string]any{}}
	if t, ok := raw["title"]; ok {
		if truthyValue(t) {
			for _, k := range []string{"title", "short_introduction", "description", "tags"} {
				cf.orFilters[k] = t
			}
		}
		delete(raw, "title")
	}
	if compat.Truthy(raw["enrolled"]) {
		courses, err := pluck(ctx, q, `SELECT course FROM lms_enrollment WHERE member = $1`, user)
		if err != nil {
			return cf, err
		}
		raw["name"] = []any{"in", toAny(courses)}
	}
	delete(raw, "enrolled")
	if compat.Truthy(raw["created"]) {
		courses, err := pluck(ctx, q, `SELECT parent FROM course_instructor WHERE instructor = $1`, user)
		if err != nil {
			return cf, err
		}
		raw["name"] = []any{"in", toAny(courses)}
	}
	delete(raw, "created")
	if compat.Truthy(raw["live"]) {
		raw["featured"] = 0
		cf.showFeatured = true
	}
	delete(raw, "live")
	if compat.Truthy(raw["certification"]) {
		cf.orFilters["enable_certification"] = 1
		cf.orFilters["paid_certificate"] = 1
	}
	delete(raw, "certification")
	if !selfScoped && !canListUnpublished(ctx) {
		raw["published"] = 1
	}
	return cf, nil
}

func truthyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	}
	return true
}

// canListUnpublished ports utils.can_list_unpublished.
func canListUnpublished(ctx context.Context) bool {
	a := actor.From(ctx)
	if a.IsGuest() {
		return false
	}
	return a.HasAnyRole("Moderator", "System Manager")
}

func (cf courseFilters) query(p *platform.Platform, extra map[string]any) (store.ListQuery, error) {
	dt, err := p.Store.Meta("LMS Course")
	if err != nil {
		return store.ListQuery{}, err
	}
	f := map[string]any{}
	for k, v := range cf.filters {
		f[k] = v
	}
	for k, v := range extra {
		f[k] = v
	}
	filters, err := store.ParseFilters(dt, f)
	if err != nil {
		return store.ListQuery{}, err
	}
	var or []store.Filter
	if len(cf.orFilters) > 0 {
		if or, err = store.ParseFilters(dt, cf.orFilters); err != nil {
			return store.ListQuery{}, err
		}
	}
	return store.ListQuery{Doctype: "LMS Course", Filters: filters, OrFilters: or}, nil
}

func getCourses(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	if !guestAccessAllowed(ctx, p) {
		return []any{}, nil
	}
	cf, err := parseCourseFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	pageLength := a.Int("limit_page_length", 0)
	if pageLength == 0 {
		pageLength = defaultPageLength
	}
	pageLength = min(max(pageLength, 1), maxPageLength)
	start := a.Int("start", 0)
	q := db(ctx, p)

	var featured []document.Doc
	if cf.showFeatured {
		lq, err := cf.query(p, map[string]any{"featured": 1})
		if err != nil {
			return nil, err
		}
		lq.Fields, lq.OrderBy, lq.Limit = courseFields, "enrollments desc", start+pageLength
		if featured, err = p.Store.List(ctx, q, lq); err != nil {
			return nil, err
		}
	}
	courses := []document.Doc{}
	if start < len(featured) {
		courses = append(courses, featured[start:min(start+pageLength, len(featured))]...)
	}
	if remaining := pageLength - len(courses); remaining > 0 {
		lq, err := cf.query(p, nil)
		if err != nil {
			return nil, err
		}
		lq.Fields, lq.OrderBy, lq.Limit, lq.Start = courseFields, "enrollments desc", remaining, max(start-len(featured), 0)
		rest, err := p.Store.List(ctx, q, lq)
		if err != nil {
			return nil, err
		}
		courses = append(courses, rest...)
	}
	user := actor.From(ctx).User
	for _, course := range courses {
		m, err := queryMap(ctx, q, `SELECT name, course, current_lesson, progress, member FROM lms_enrollment
			WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, course.Name(), user)
		if err != nil {
			return nil, err
		}
		if m != nil {
			course["membership"] = m
		}
		course["instructors"] = getInstructors(ctx, p, "LMS Course", course.Name())
		if course.Bool("paid_course") && course.Int("published") == 1 {
			amount, currency, err := checkMulticurrency(ctx, p, c.RealIP(), course.Float("course_price"), course.Str("currency"), course.Float("amount_usd"))
			if err != nil {
				return nil, err
			}
			course["amount"], course["currency"] = amount, currency
			course["price"] = fmtMoney(ctx, p, amount, currency)
		}
	}
	return courses, nil
}

func getCourseCount(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	if !guestAccessAllowed(ctx, p) {
		return 0, nil
	}
	cf, err := parseCourseFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	q := db(ctx, p)
	lq, err := cf.query(p, nil)
	if err != nil {
		return nil, err
	}
	total, err := p.Store.Count(ctx, q, lq)
	if err != nil {
		return nil, err
	}
	if cf.showFeatured {
		lq, err := cf.query(p, map[string]any{"featured": 1})
		if err != nil {
			return nil, err
		}
		n, err := p.Store.Count(ctx, q, lq)
		if err != nil {
			return nil, err
		}
		total += n
	}
	return total, nil
}

func getCourseCategories(ctx context.Context, p *platform.Platform) (any, error) {
	if !guestAccessAllowed(ctx, p) {
		return []any{}, nil
	}
	rows, err := pluck(ctx, db(ctx, p), `SELECT DISTINCT category FROM lms_course
		WHERE published = 1 AND category IS NOT NULL AND category <> '' ORDER BY category ASC`)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{{"label": "", "value": nil}}
	for _, r := range rows {
		out = append(out, map[string]any{"label": r, "value": r})
	}
	return out, nil
}

// getInstructors ports utils.get_instructors.
func getInstructors(ctx context.Context, p *platform.Platform, doctype, docname string) []document.Doc {
	rows, err := queryMaps(ctx, db(ctx, p), `SELECT u.name, u.username, u.full_name, u.user_image, u.first_name, u.bio
		FROM course_instructor ci JOIN "user" u ON u.name = ci.instructor
		WHERE ci.parent = $1 AND ci.parenttype = $2 ORDER BY ci.idx`, docname, doctype)
	if err != nil {
		return []document.Doc{}
	}
	return rows
}

// getMembership ports utils.get_membership (nil when not enrolled).
func getMembership(ctx context.Context, p *platform.Platform, course, member string) document.Doc {
	m, _ := queryMap(ctx, db(ctx, p), `SELECT name, current_lesson, progress, member, course, purchased_certificate, certificate
		FROM lms_enrollment WHERE member = $1 AND course = $2 ORDER BY creation LIMIT 1`, member, course)
	return m
}

// getCourseDetails ports utils.get_course_details ({} when hidden).
func getCourseDetails(ctx context.Context, p *platform.Platform, course string) (document.Doc, error) {
	if !guestAccessAllowed(ctx, p) {
		return document.Doc{}, nil
	}
	q := db(ctx, p)
	user := actor.From(ctx).User
	membership := getMembership(ctx, p, course, user)
	published := count(ctx, q, `SELECT coalesce(published, 0) FROM lms_course WHERE name = $1`, course) != 0
	if !published && !access.CanModifyCourse(ctx, q, course, user) && membership == nil {
		return document.Doc{}, nil
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course", Fields: courseFields,
		Filters: []store.Filter{{Field: "name", Op: "=", Value: course}}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return document.Doc{}, nil
	}
	d := rows[0]
	d["instructors"] = getInstructors(ctx, p, "LMS Course", d.Name())
	if membership != nil {
		d["membership"] = membership
	} else {
		d["membership"] = false
	}
	d["rating_count"] = count(ctx, q, `SELECT count(*) FROM lms_course_review WHERE course = $1`, course)
	d["quiz_count"] = quizCount(ctx, p, course)
	if d.Bool("paid_course") || d.Bool("paid_certificate") {
		d["price"] = fmtMoney(ctx, p, d.Float("course_price"), d.Str("currency"))
	}
	if actor.From(ctx).IsGuest() {
		d["is_instructor"] = false
	}
	if membership != nil && membership.Str("current_lesson") != "" {
		_, resume := access.LessonGate(ctx, q, course, user)
		if resume == "" {
			resume = membership.Str("current_lesson")
		}
		d["current_lesson"] = lessonIndex(ctx, p, resume)
	}
	return d, nil
}

// quizCount ports utils.get_course_content_stats.
func quizCount(ctx context.Context, p *platform.Platform, course string) int {
	contents, err := pluck(ctx, db(ctx, p), `SELECT coalesce(cl.content, '') FROM chapter_reference cr
		JOIN lesson_reference lr ON lr.parent = cr.chapter
		LEFT JOIN course_lesson cl ON cl.name = lr.lesson
		WHERE cr.parent = $1`, course)
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range contents {
		for _, b := range editorJSBlocks(c) {
			if b["type"] == "quiz" {
				n++
			}
		}
	}
	return n
}

// editorJSBlocks ports utils.get_editorjs_blocks.
func editorJSBlocks(content string) []map[string]any {
	var data map[string]any
	if json.Unmarshal([]byte(content), &data) != nil {
		return nil
	}
	blocks, _ := data["blocks"].([]any)
	var out []map[string]any
	for _, b := range blocks {
		m, ok := b.(map[string]any)
		if !ok {
			continue
		}
		if d, has := m["data"]; has {
			if _, ok := d.(map[string]any); !ok {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// lessonIndex ports utils.get_lesson_index.
func lessonIndex(ctx context.Context, p *platform.Platform, lesson string) string {
	q := db(ctx, p)
	l, _ := queryMap(ctx, q, `SELECT idx, parent FROM lesson_reference WHERE lesson = $1 ORDER BY creation LIMIT 1`, lesson)
	if l == nil {
		return "1-1"
	}
	ch, _ := queryMap(ctx, q, `SELECT idx FROM chapter_reference WHERE chapter = $1 ORDER BY creation LIMIT 1`, l.Str("parent"))
	if ch == nil {
		return "1-1"
	}
	return ch.Str("idx") + "-" + l.Str("idx")
}

func getRelatedCourses(ctx context.Context, p *platform.Platform, course string) (any, error) {
	if !guestAccessAllowed(ctx, p) {
		return []any{}, nil
	}
	related, err := pluck(ctx, db(ctx, p), `SELECT course FROM related_courses WHERE parent = $1 ORDER BY idx`, course)
	if err != nil {
		return nil, err
	}
	out := []document.Doc{}
	for _, r := range related {
		d, err := getCourseDetails(ctx, p, r)
		if err != nil {
			return nil, err
		}
		if len(d) > 0 {
			out = append(out, d)
		}
	}
	return out, nil
}

// reviews ports utils.get_reviews.
func reviews(ctx context.Context, p *platform.Platform, course string) ([]document.Doc, error) {
	q := db(ctx, p)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course Review", Fields: []string{"review", "rating", "owner", "creation"},
		Filters: []store.Filter{{Field: "course", Op: "=", Value: course}}, OrderBy: "creation desc"})
	if err != nil {
		return nil, err
	}
	outOf := 5.0
	if dt, err := p.Store.Meta("LMS Course Review"); err == nil {
		if f, ok := dt.Field("rating"); ok && f.Options != "" {
			outOf = document.ToFloat(f.Options)
		}
	}
	for _, r := range rows {
		r["rating"] = r.Float("rating") * outOf
		od, _ := queryMap(ctx, q, `SELECT username, full_name, user_image FROM "user" WHERE name = $1`, r.Str("owner"))
		if od == nil {
			r["owner_details"] = nil
		} else {
			r["owner_details"] = od
		}
	}
	return rows, nil
}

func getReviews(ctx context.Context, p *platform.Platform, course string) (any, error) {
	return reviews(ctx, p, course)
}

// averageRating ports utils.get_average_rating.
func averageRating(ctx context.Context, p *platform.Platform, course string) (float64, bool) {
	rows, err := reviews(ctx, p, course)
	if err != nil || len(rows) == 0 {
		return 0, false
	}
	sum := 0.0
	for _, r := range rows {
		sum += r.Float("rating")
	}
	return sum / float64(len(rows)), true
}

func courseDetailsList(ctx context.Context, p *platform.Platform, names []string) ([]document.Doc, error) {
	out := []document.Doc{}
	for _, n := range names {
		d, err := getCourseDetails(ctx, p, n)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func getMyCourses(ctx context.Context, p *platform.Platform) (any, error) {
	q := db(ctx, p)
	courses, err := pluck(ctx, q, `SELECT course FROM lms_enrollment WHERE member = $1 ORDER BY modified DESC LIMIT 3`, actor.From(ctx).User)
	if err != nil {
		return nil, err
	}
	if len(courses) == 0 {
		if courses, err = pluck(ctx, q, `SELECT name FROM lms_course WHERE published = 1 AND featured = 1 ORDER BY published_on DESC LIMIT 3`); err != nil {
			return nil, err
		}
	}
	if len(courses) == 0 {
		if courses, err = pluck(ctx, q, `SELECT name FROM lms_course WHERE published = 1 ORDER BY enrollments DESC LIMIT 3`); err != nil {
			return nil, err
		}
	}
	return courseDetailsList(ctx, p, courses)
}

func getCreatedCourses(ctx context.Context, p *platform.Platform) (any, error) {
	q := db(ctx, p)
	a := actor.From(ctx)
	const base = `SELECT c.name FROM course_instructor ci JOIN lms_course c ON ci.parent = c.name %s
		GROUP BY c.name, c.published_on ORDER BY c.published_on DESC LIMIT 3`
	courses, err := pluck(ctx, q, fmt.Sprintf(base, "WHERE ci.instructor = $1"), a.User)
	if err != nil {
		return nil, err
	}
	if len(courses) == 0 && a.HasRole("Moderator") {
		if courses, err = pluck(ctx, q, fmt.Sprintf(base, "")); err != nil {
			return nil, err
		}
	}
	return courseDetailsList(ctx, p, courses)
}

func getCourseProgressDistribution(ctx context.Context, p *platform.Platform, course string) (any, error) {
	q := db(ctx, p)
	if !access.CanModifyCourse(ctx, q, course, actor.From(ctx).User) {
		return nil, compat.Permission("You do not have permission to access this course's progress data.")
	}
	rows, err := q.Query(ctx, `SELECT coalesce(progress, 0) FROM lms_enrollment WHERE course = $1`, course)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []float64
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	var average any = 0
	if len(all) > 0 {
		sum := 0.0
		for _, v := range all {
			sum += v
		}
		average = math.Round(sum/float64(len(all))*1000) / 1000
	}
	bucket := func(lo, hi float64) int {
		n := 0
		for _, v := range all {
			if v >= lo && v < hi {
				n++
			}
		}
		return n
	}
	completed := 0
	for _, v := range all {
		if v == 100 {
			completed++
		}
	}
	return map[string]any{
		"average_progress": average,
		"progress_distribution": []map[string]any{
			{"name": "Just Started (0-30%)", "value": bucket(0, 30)},
			{"name": "In Progress (30-60%)", "value": bucket(30, 60)},
			{"name": "Advanced (60-99%)", "value": bucket(60, 100)},
			{"name": "Completed (100%)", "value": completed},
		},
	}, nil
}

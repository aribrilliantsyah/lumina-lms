package extapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

// Course is the public view of a published course, for showing it on another website.
type Course struct {
	ID                string       `json:"id"`
	Title             string       `json:"title"`
	ShortIntroduction string       `json:"short_introduction"`
	DescriptionHTML   string       `json:"description_html,omitempty"`
	ImageURL          string       `json:"image_url"`
	VideoURL          string       `json:"video_url"`
	URL               string       `json:"url"`
	Category          string       `json:"category"`
	Tags              []string     `json:"tags"`
	Featured            bool                 `json:"featured"`
	Upcoming            bool                 `json:"upcoming"`
	DisableSelfLearning bool                 `json:"disable_self_learning"`
	Paid                bool                 `json:"paid"`
	Price               *float64             `json:"price"`
	Currency            string               `json:"currency"`
	Certificate         bool                 `json:"certificate"`
	PaidCertificate     bool                 `json:"paid_certificate"`
	Lessons             int                  `json:"lessons"`
	Enrollments         int                  `json:"enrollments"`
	Rating              *float64             `json:"rating"`
	Reviews             int                  `json:"reviews"`
	PublishedOn         *time.Time           `json:"published_on"`
	UpdatedAt           time.Time            `json:"updated_at"`
	Instructors         []Instructor         `json:"instructors"`
	Chapters            []Chapter            `json:"chapters,omitempty"`
	Batches             []CourseBatchSummary `json:"batches,omitempty"`
}

// Instructor is who teaches a course. No email: it is shown publicly.
type Instructor struct {
	Username string `json:"username"`
	FullName string `json:"full_name"`
	ImageURL string `json:"image_url"`
}

// Chapter is one section of the course outline.
type Chapter struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Lessons []Lesson `json:"lessons"`
}

// Lesson is a title in the outline; the content stays in Lumina.
type Lesson struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Preview bool   `json:"preview"`
}

// baseURL is the address callers should link to.
func baseURL(c *echo.Context) string {
	r := c.Request()
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func absURL(base, u string) string {
	if u == "" || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	return base + u
}

const courseCols = `c.name, coalesce(c.title,''), coalesce(c.short_introduction,''), coalesce(c.description,''),
	coalesce(c.image,''), coalesce(c.video_link,''), coalesce(c.category,''), coalesce(c.tags,''),
	coalesce(c.featured,0)=1, coalesce(c.upcoming,0)=1, coalesce(c.disable_self_learning,0)=1,
	coalesce(c.paid_course,0)=1, c.course_price::float8,
	coalesce(c.currency,''), coalesce(c.enable_certification,0)=1, coalesce(c.paid_certificate,0)=1,
	coalesce(c.lessons,0), coalesce(c.enrollments,0), c.published_on::timestamptz, c.modified,
	(SELECT round(avg(r.rating)::numeric * 5, 1)::float8 FROM lms_course_review r WHERE r.course = c.name),
	(SELECT count(*) FROM lms_course_review r WHERE r.course = c.name)`

func splitTags(raw string) []string {
	out := []string{}
	for _, t := range strings.Split(raw, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func scanCourse(row interface{ Scan(...any) error }, base string) (Course, error) {
	var (
		co   Course
		img  string
		tags string
	)
	err := row.Scan(&co.ID, &co.Title, &co.ShortIntroduction, &co.DescriptionHTML, &img, &co.VideoURL, &co.Category,
		&tags, &co.Featured, &co.Upcoming, &co.DisableSelfLearning, &co.Paid, &co.Price, &co.Currency, &co.Certificate, &co.PaidCertificate,
		&co.Lessons, &co.Enrollments, &co.PublishedOn, &co.UpdatedAt, &co.Rating, &co.Reviews)
	if err != nil {
		return co, err
	}
	co.ImageURL = absURL(base, img)
	co.URL = base + "/lms/courses/" + co.ID
	co.Tags = splitTags(tags)
	if !co.Paid {
		co.Price, co.Currency = nil, ""
	}
	return co, nil
}

// instructorsFor loads instructors of several courses at once.
func (a *API) instructorsFor(ctx context.Context, base string, ids []string) (map[string][]Instructor, error) {
	return a.instructorsForType(ctx, base, "LMS Course", ids)
}

func (a *API) instructorsForType(ctx context.Context, base, parentType string, ids []string) (map[string][]Instructor, error) {
	out := map[string][]Instructor{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := a.P.Pool.Query(ctx, `SELECT ci.parent, coalesce(u.username,''), coalesce(u.full_name, u.name), coalesce(u.user_image,'')
		FROM course_instructor ci JOIN "user" u ON u.name = ci.instructor
		WHERE ci.parenttype = $1 AND ci.parent = ANY($2) ORDER BY ci.parent, ci.idx`, parentType, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var parent, img string
		var in Instructor
		if err := rows.Scan(&parent, &in.Username, &in.FullName, &img); err != nil {
			return nil, err
		}
		in.ImageURL = absURL(base, img)
		out[parent] = append(out[parent], in)
	}
	return out, rows.Err()
}

// GET /api/v1/courses?q=&category=&tag=&featured=&paid=&upcoming=&sort=&page=&per_page=
func (a *API) listCourses(c *echo.Context) error {
	ctx := c.Request().Context()
	base := baseURL(c)
	page, _ := strconv.Atoi(c.QueryParam("page"))
	per, _ := strconv.Atoi(c.QueryParam("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 100 {
		per = 20
	}
	where, args := []string{"c.published = 1"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if q := strings.TrimSpace(c.QueryParam("q")); q != "" {
		add("(c.title ILIKE ? OR c.short_introduction ILIKE ? OR c.tags ILIKE ?)", "%"+q+"%")
	}
	if v := strings.TrimSpace(c.QueryParam("category")); v != "" {
		add("c.category = ?", v)
	}
	if v := strings.TrimSpace(c.QueryParam("tag")); v != "" {
		add("? = ANY(string_to_array(replace(coalesce(c.tags,''), ', ', ','), ','))", v)
	}
	boolFilter := func(param, col string) {
		switch c.QueryParam(param) {
		case "true", "1":
			where = append(where, "coalesce("+col+",0) = 1")
		case "false", "0":
			where = append(where, "coalesce("+col+",0) = 0")
		}
	}
	boolFilter("featured", "c.featured")
	boolFilter("paid", "c.paid_course")
	boolFilter("upcoming", "c.upcoming")
	switch c.QueryParam("self_learning") {
	case "true", "1":
		where = append(where, "coalesce(c.disable_self_learning,0) = 0")
	case "false", "0":
		where = append(where, "coalesce(c.disable_self_learning,0) = 1")
	}
	order := "c.featured DESC NULLS LAST, c.published_on DESC NULLS LAST, c.creation DESC"
	switch c.QueryParam("sort") {
	case "newest":
		order = "c.published_on DESC NULLS LAST, c.creation DESC"
	case "popular":
		order = "c.enrollments DESC NULLS LAST, c.creation DESC"
	case "title":
		order = "c.title ASC"
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.P.Pool.QueryRow(ctx, `SELECT count(*) FROM lms_course c WHERE `+cond, args...).Scan(&total); err != nil {
		return err
	}
	args = append(args, per, (page-1)*per)
	rows, err := a.P.Pool.Query(ctx, `SELECT `+courseCols+` FROM lms_course c WHERE `+cond+` ORDER BY `+order+
		` LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return err
	}
	data := []Course{}
	ids := []string{}
	for rows.Next() {
		co, err := scanCourse(rows, base)
		if err != nil {
			rows.Close()
			return err
		}
		co.DescriptionHTML = "" // list stays light; ask for one course to get it
		data = append(data, co)
		ids = append(ids, co.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ins, err := a.instructorsFor(ctx, base, ids)
	if err != nil {
		return err
	}
	for i := range data {
		data[i].Instructors = ins[data[i].ID]
		if data[i].Instructors == nil {
			data[i].Instructors = []Instructor{}
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"data": data, "meta": map[string]any{"page": page, "per_page": per, "total": total}})
}

// GET /api/v1/courses/:id — one published course with description and outline.
func (a *API) getCourse(c *echo.Context) error {
	ctx := c.Request().Context()
	base := baseURL(c)
	co, err := scanCourse(a.P.Pool.QueryRow(ctx, `SELECT `+courseCols+` FROM lms_course c WHERE c.name = $1 AND c.published = 1`,
		c.Param("id")), base)
	if err != nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No published course with that id.")
	}
	ins, err := a.instructorsFor(ctx, base, []string{co.ID})
	if err != nil {
		return err
	}
	co.Instructors = ins[co.ID]
	if co.Instructors == nil {
		co.Instructors = []Instructor{}
	}
	rows, err := a.P.Pool.Query(ctx, `SELECT ch.name, coalesce(ch.title,''), l.name, coalesce(l.title,''), coalesce(l.include_in_preview,0)=1
		FROM chapter_reference cr
		JOIN course_chapter ch ON ch.name = cr.chapter
		LEFT JOIN lesson_reference lr ON lr.parent = ch.name AND lr.parenttype = 'Course Chapter'
		LEFT JOIN course_lesson l ON l.name = lr.lesson
		WHERE cr.parent = $1 AND cr.parenttype = 'LMS Course'
		ORDER BY cr.idx, lr.idx`, co.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	co.Chapters = []Chapter{}
	for rows.Next() {
		var chID, chTitle string
		var lID, lTitle *string
		var preview *bool
		if err := rows.Scan(&chID, &chTitle, &lID, &lTitle, &preview); err != nil {
			return err
		}
		if n := len(co.Chapters); n == 0 || co.Chapters[n-1].ID != chID {
			co.Chapters = append(co.Chapters, Chapter{ID: chID, Title: chTitle, Lessons: []Lesson{}})
		}
		if lID != nil {
			ch := &co.Chapters[len(co.Chapters)-1]
			ch.Lessons = append(ch.Lessons, Lesson{ID: *lID, Title: deref(lTitle), Preview: preview != nil && *preview})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	batches, err := a.batchesForCourse(ctx, base, co.ID)
	if err != nil {
		return err
	}
	co.Batches = batches
	return c.JSON(http.StatusOK, map[string]any{"data": co})
}

// GET /api/v1/categories — categories that have at least one published course or batch.
func (a *API) listCategories(c *echo.Context) error {
	rows, err := a.P.Pool.Query(c.Request().Context(), `
		SELECT name, sum(courses)::bigint, sum(batches)::bigint FROM (
			SELECT c.category AS name, count(*) AS courses, 0::bigint AS batches
			FROM lms_course c WHERE c.published = 1 AND coalesce(c.category,'') <> '' GROUP BY 1
			UNION ALL
			SELECT b.category AS name, 0::bigint AS courses, count(*) AS batches
			FROM lms_batch b WHERE b.published = 1 AND coalesce(b.category,'') <> '' GROUP BY 1
		) s
		GROUP BY name ORDER BY name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	data := []map[string]any{}
	for rows.Next() {
		var name string
		var courses, batches int64
		if err := rows.Scan(&name, &courses, &batches); err != nil {
			return err
		}
		data = append(data, map[string]any{"name": name, "courses": courses, "batches": batches})
	}
	return c.JSON(http.StatusOK, map[string]any{"data": data})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

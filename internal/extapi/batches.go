package extapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

// Batch is the public view of a published cohort batch.
type Batch struct {
	ID                  string        `json:"id"`
	Title               string        `json:"title"`
	Description         string        `json:"description"`
	BatchDetailsHTML    string        `json:"batch_details_html,omitempty"`
	ImageURL            string        `json:"image_url"`
	VideoURL            string        `json:"video_url"`
	URL                 string        `json:"url"`
	Category            string        `json:"category"`
	Medium              string        `json:"medium"`
	StartDate           string        `json:"start_date"`
	EndDate             string        `json:"end_date"`
	StartTime           string        `json:"start_time"`
	EndTime             string        `json:"end_time"`
	Timezone            string        `json:"timezone"`
	SeatCount           int           `json:"seat_count"`
	SeatsLeft           *int          `json:"seats_left"`
	Enrollments         int           `json:"enrollments"`
	AcceptEnrollments   bool          `json:"accept_enrollments"`
	AllowSelfEnrollment bool          `json:"allow_self_enrollment"`
	Paid                bool          `json:"paid"`
	Amount              *float64      `json:"amount"`
	Currency            string        `json:"currency"`
	Certification       bool          `json:"certification"`
	UpdatedAt           time.Time     `json:"updated_at"`
	Instructors         []Instructor  `json:"instructors"`
	Courses             []BatchCourse `json:"courses,omitempty"`
	Assessments         []string      `json:"assessments,omitempty"`
}

// BatchCourse is a course bundled inside a batch.
type BatchCourse struct {
	ID                  string `json:"id"`
	Title               string `json:"title"`
	ShortIntroduction   string `json:"short_introduction,omitempty"`
	ImageURL            string `json:"image_url,omitempty"`
	Category            string `json:"category,omitempty"`
	Lessons             int    `json:"lessons"`
	DisableSelfLearning bool   `json:"disable_self_learning"`
}

// CourseBatchSummary is a compact batch reference attached to a course detail response.
type CourseBatchSummary struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	Medium            string   `json:"medium"`
	StartDate         string   `json:"start_date"`
	EndDate           string   `json:"end_date"`
	StartTime         string   `json:"start_time"`
	EndTime           string   `json:"end_time"`
	Timezone          string   `json:"timezone"`
	SeatCount         int      `json:"seat_count"`
	SeatsLeft         *int     `json:"seats_left"`
	AcceptEnrollments bool     `json:"accept_enrollments"`
	Paid              bool     `json:"paid"`
	Amount            *float64 `json:"amount"`
	Currency          string   `json:"currency"`
	URL               string   `json:"url"`
}

const batchCols = `b.name, coalesce(b.title,''), coalesce(b.description,''), coalesce(b.batch_details,''),
	coalesce(b.meta_image,''), coalesce(b.video_link,''), coalesce(b.category,''), coalesce(b.medium,'Online'),
	coalesce(b.start_date::text,''), coalesce(b.end_date::text,''),
	coalesce(b.start_time::text,''), coalesce(b.end_time::text,''),
	coalesce(b.timezone,''), coalesce(b.seat_count,0),
	(SELECT count(*) FROM lms_batch_enrollment be WHERE be.batch = b.name),
	coalesce(b.allow_self_enrollment,0)=1, coalesce(b.paid_batch,0)=1,
	b.amount::float8, coalesce(b.currency,''), coalesce(b.certification,0)=1, b.modified`

func scanBatch(row interface{ Scan(...any) error }, base string, now time.Time) (Batch, error) {
	var (
		b   Batch
		img string
	)
	err := row.Scan(&b.ID, &b.Title, &b.Description, &b.BatchDetailsHTML, &img, &b.VideoURL, &b.Category, &b.Medium,
		&b.StartDate, &b.EndDate, &b.StartTime, &b.EndTime, &b.Timezone, &b.SeatCount, &b.Enrollments,
		&b.AllowSelfEnrollment, &b.Paid, &b.Amount, &b.Currency, &b.Certification, &b.UpdatedAt)
	if err != nil {
		return b, err
	}
	b.ImageURL = absURL(base, img)
	b.URL = base + "/lms/batches/" + url.PathEscape(b.ID)
	if !b.Paid {
		b.Amount, b.Currency = nil, ""
	}
	if b.SeatCount > 0 {
		left := b.SeatCount - b.Enrollments
		if left < 0 {
			left = 0
		}
		b.SeatsLeft = &left
	}
	b.AcceptEnrollments = batchAcceptsEnrollment(b.StartDate, b.StartTime, b.Timezone, b.SeatCount, b.Enrollments, now)
	return b, nil
}

func batchAcceptsEnrollment(startDate, startTime, tz string, seatCount, enrollments int, now time.Time) bool {
	if seatCount > 0 && enrollments >= seatCount {
		return false
	}
	if startDate == "" {
		return false
	}
	loc := now.Location()
	if tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	localNow := now.In(loc)
	today := localNow.Format("2006-01-02")
	if startDate > today {
		return true
	}
	if startDate < today {
		return false
	}
	if startTime == "" {
		return false
	}
	return normalizeClock(startTime) > localNow.Format("15:04:05")
}

func normalizeClock(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		s = s[:idx]
	}
	if len(s) == 5 {
		return s + ":00"
	}
	return s
}

func (a *API) batchCoursesFor(ctx context.Context, base string, batchIDs []string) (map[string][]BatchCourse, error) {
	out := map[string][]BatchCourse{}
	if len(batchIDs) == 0 {
		return out, nil
	}
	rows, err := a.P.Pool.Query(ctx, `
		SELECT bc.parent, bc.course, coalesce(c.title, bc.title, bc.course), coalesce(c.short_introduction,''),
		       coalesce(c.image,''), coalesce(c.category,''), coalesce(c.lessons,0), coalesce(c.disable_self_learning,0)=1
		FROM batch_course bc
		LEFT JOIN lms_course c ON c.name = bc.course
		WHERE bc.parenttype = 'LMS Batch' AND bc.parent = ANY($1)
		ORDER BY bc.parent, bc.idx`, batchIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var batchID, img string
		var bc BatchCourse
		if err := rows.Scan(&batchID, &bc.ID, &bc.Title, &bc.ShortIntroduction, &img, &bc.Category, &bc.Lessons, &bc.DisableSelfLearning); err != nil {
			return nil, err
		}
		bc.ImageURL = absURL(base, img)
		out[batchID] = append(out[batchID], bc)
	}
	return out, rows.Err()
}

// GET /api/v1/batches?q=&category=&medium=&status=&paid=&course=&sort=&page=&per_page=
func (a *API) listBatches(c *echo.Context) error {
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
	where, args := []string{"b.published = 1"}, []any{}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if q := strings.TrimSpace(c.QueryParam("q")); q != "" {
		add("(b.title ILIKE ? OR b.description ILIKE ?)", "%"+q+"%")
	}
	if v := strings.TrimSpace(c.QueryParam("category")); v != "" {
		add("b.category = ?", v)
	}
	if v := strings.TrimSpace(c.QueryParam("medium")); v != "" {
		add("lower(coalesce(b.medium,'')) = lower(?)", v)
	}
	if v := strings.TrimSpace(c.QueryParam("course")); v != "" {
		add("EXISTS (SELECT 1 FROM batch_course bc WHERE bc.parenttype = 'LMS Batch' AND bc.parent = b.name AND bc.course = ?)", v)
	}
	switch c.QueryParam("paid") {
	case "true", "1":
		where = append(where, "coalesce(b.paid_batch,0) = 1")
	case "false", "0":
		where = append(where, "coalesce(b.paid_batch,0) = 0")
	}
	switch c.QueryParam("status") {
	case "upcoming":
		where = append(where, "b.start_date >= current_date")
	case "ongoing":
		where = append(where, "b.start_date <= current_date AND b.end_date >= current_date")
	case "archived":
		where = append(where, "b.end_date < current_date")
	}
	order := "b.start_date ASC NULLS LAST, b.creation DESC"
	switch c.QueryParam("sort") {
	case "newest":
		order = "b.creation DESC"
	case "popular":
		order = "(SELECT count(*) FROM lms_batch_enrollment be WHERE be.batch = b.name) DESC, b.start_date ASC"
	case "title":
		order = "b.title ASC"
	case "price_asc":
		order = "coalesce(b.amount, 0) ASC, b.start_date ASC"
	case "price_desc":
		order = "coalesce(b.amount, 0) DESC, b.start_date ASC"
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.P.Pool.QueryRow(ctx, `SELECT count(*) FROM lms_batch b WHERE `+cond, args...).Scan(&total); err != nil {
		return err
	}
	args = append(args, per, (page-1)*per)
	rows, err := a.P.Pool.Query(ctx, `SELECT `+batchCols+` FROM lms_batch b WHERE `+cond+` ORDER BY `+order+
		` LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return err
	}
	now := a.now()
	data := []Batch{}
	ids := []string{}
	for rows.Next() {
		b, err := scanBatch(rows, base, now)
		if err != nil {
			rows.Close()
			return err
		}
		b.BatchDetailsHTML = "" // keep list payload light
		data = append(data, b)
		ids = append(ids, b.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ins, err := a.instructorsForType(ctx, base, "LMS Batch", ids)
	if err != nil {
		return err
	}
	coursesMap, err := a.batchCoursesFor(ctx, base, ids)
	if err != nil {
		return err
	}
	for i := range data {
		data[i].Instructors = ins[data[i].ID]
		if data[i].Instructors == nil {
			data[i].Instructors = []Instructor{}
		}
		data[i].Courses = coursesMap[data[i].ID]
		if data[i].Courses == nil {
			data[i].Courses = []BatchCourse{}
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"data": data, "meta": map[string]any{"page": page, "per_page": per, "total": total}})
}

// GET /api/v1/batches/:id — one published batch with details, courses, and assessments.
func (a *API) getBatch(c *echo.Context) error {
	ctx := c.Request().Context()
	base := baseURL(c)
	b, err := scanBatch(a.P.Pool.QueryRow(ctx, `SELECT `+batchCols+` FROM lms_batch b WHERE b.name = $1 AND b.published = 1`,
		pathID(c)), base, a.now())
	if err != nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No published batch with that id.")
	}
	ins, err := a.instructorsForType(ctx, base, "LMS Batch", []string{b.ID})
	if err != nil {
		return err
	}
	b.Instructors = ins[b.ID]
	if b.Instructors == nil {
		b.Instructors = []Instructor{}
	}
	coursesMap, err := a.batchCoursesFor(ctx, base, []string{b.ID})
	if err != nil {
		return err
	}
	b.Courses = coursesMap[b.ID]
	if b.Courses == nil {
		b.Courses = []BatchCourse{}
	}
	aRows, err := a.P.Pool.Query(ctx, `SELECT assessment_name FROM lms_assessment
		WHERE parenttype = 'LMS Batch' AND parent = $1 ORDER BY idx`, b.ID)
	if err != nil {
		return err
	}
	defer aRows.Close()
	b.Assessments = []string{}
	for aRows.Next() {
		var name string
		if err := aRows.Scan(&name); err != nil {
			return err
		}
		b.Assessments = append(b.Assessments, name)
	}
	if err := aRows.Err(); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"data": b})
}

func (a *API) batchesForCourse(ctx context.Context, base, courseID string) ([]CourseBatchSummary, error) {
	rows, err := a.P.Pool.Query(ctx, `
		SELECT b.name, coalesce(b.title,''), coalesce(b.medium,'Online'),
		       coalesce(b.start_date::text,''), coalesce(b.end_date::text,''),
		       coalesce(b.start_time::text,''), coalesce(b.end_time::text,''),
		       coalesce(b.timezone,''), coalesce(b.seat_count,0),
		       (SELECT count(*) FROM lms_batch_enrollment be WHERE be.batch = b.name),
		       coalesce(b.paid_batch,0)=1, b.amount::float8, coalesce(b.currency,'')
		FROM batch_course bc
		JOIN lms_batch b ON b.name = bc.parent
		WHERE bc.parenttype = 'LMS Batch' AND bc.course = $1 AND b.published = 1
		  AND b.end_date >= current_date
		ORDER BY b.start_date ASC`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := a.now()
	out := []CourseBatchSummary{}
	for rows.Next() {
		var s CourseBatchSummary
		var enrollments int
		if err := rows.Scan(&s.ID, &s.Title, &s.Medium, &s.StartDate, &s.EndDate, &s.StartTime, &s.EndTime,
			&s.Timezone, &s.SeatCount, &enrollments, &s.Paid, &s.Amount, &s.Currency); err != nil {
			return nil, err
		}
		if !s.Paid {
			s.Amount, s.Currency = nil, ""
		}
		if s.SeatCount > 0 {
			left := s.SeatCount - enrollments
			if left < 0 {
				left = 0
			}
			s.SeatsLeft = &left
		}
		s.AcceptEnrollments = batchAcceptsEnrollment(s.StartDate, s.StartTime, s.Timezone, s.SeatCount, enrollments, now)
		s.URL = base + "/lms/batches/" + url.PathEscape(s.ID)
		out = append(out, s)
	}
	return out, rows.Err()
}

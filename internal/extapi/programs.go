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

// Program is the public view of a published LMS Program (Learning Path).
type Program struct {
	ID                 string          `json:"id"`
	Title              string          `json:"title"`
	URL                string          `json:"url"`
	EnforceCourseOrder bool            `json:"enforce_course_order"`
	CourseCount        int             `json:"course_count"`
	MemberCount        int             `json:"member_count"`
	UpdatedAt          time.Time       `json:"updated_at"`
	Courses            []ProgramCourse `json:"courses"`
}

// ProgramCourse is an ordered step inside an LMS Program.
type ProgramCourse struct {
	ID                  string   `json:"id"`
	Title               string   `json:"title"`
	ShortIntroduction   string   `json:"short_introduction"`
	ImageURL            string   `json:"image_url"`
	Category            string   `json:"category"`
	Tags                []string `json:"tags"`
	Lessons             int      `json:"lessons"`
	Paid                bool     `json:"paid"`
	Price               *float64 `json:"price"`
	Currency            string   `json:"currency"`
	DisableSelfLearning bool     `json:"disable_self_learning"`
}

func (a *API) programCoursesFor(ctx context.Context, base string, programIDs []string) (map[string][]ProgramCourse, error) {
	out := map[string][]ProgramCourse{}
	if len(programIDs) == 0 {
		return out, nil
	}
	rows, err := a.P.Pool.Query(ctx, `
		SELECT pc.parent, pc.course, coalesce(c.title, pc.course_title, pc.course), coalesce(c.short_introduction,''),
		       coalesce(c.image,''), coalesce(c.category,''), coalesce(c.tags,''), coalesce(c.lessons,0),
		       coalesce(c.paid_course,0)=1, c.course_price::float8, coalesce(c.currency,''),
		       coalesce(c.disable_self_learning,0)=1
		FROM lms_program_course pc
		LEFT JOIN lms_course c ON c.name = pc.course
		WHERE pc.parenttype = 'LMS Program' AND pc.parent = ANY($1)
		ORDER BY pc.parent, pc.idx`, programIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var progID, img, tags string
		var pc ProgramCourse
		if err := rows.Scan(&progID, &pc.ID, &pc.Title, &pc.ShortIntroduction, &img, &pc.Category, &tags,
			&pc.Lessons, &pc.Paid, &pc.Price, &pc.Currency, &pc.DisableSelfLearning); err != nil {
			return nil, err
		}
		pc.ImageURL = absURL(base, img)
		if !pc.Paid {
			pc.Price, pc.Currency = nil, ""
		}
		pc.Tags = splitTags(tags)
		out[progID] = append(out[progID], pc)
	}
	return out, rows.Err()
}

// GET /api/v1/programs?q=&page=&per_page=
func (a *API) listPrograms(c *echo.Context) error {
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
	where, args := []string{"p.published = 1"}, []any{}
	if q := strings.TrimSpace(c.QueryParam("q")); q != "" {
		args = append(args, "%"+q+"%")
		where = append(where, "p.title ILIKE $1")
	}
	cond := strings.Join(where, " AND ")
	var total int64
	if err := a.P.Pool.QueryRow(ctx, `SELECT count(*) FROM lms_program p WHERE `+cond, args...).Scan(&total); err != nil {
		return err
	}
	args = append(args, per, (page-1)*per)
	rows, err := a.P.Pool.Query(ctx, `
		SELECT p.name, coalesce(p.title, p.name), coalesce(p.enforce_course_order,0)=1,
		       coalesce(p.course_count,0), coalesce(p.member_count,0), p.modified
		FROM lms_program p
		WHERE `+cond+`
		ORDER BY p.creation DESC
		LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return err
	}
	data := []Program{}
	ids := []string{}
	for rows.Next() {
		var p Program
		if err := rows.Scan(&p.ID, &p.Title, &p.EnforceCourseOrder, &p.CourseCount, &p.MemberCount, &p.UpdatedAt); err != nil {
			rows.Close()
			return err
		}
		p.URL = base + "/lms/programs/" + url.PathEscape(p.ID)
		data = append(data, p)
		ids = append(ids, p.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	coursesMap, err := a.programCoursesFor(ctx, base, ids)
	if err != nil {
		return err
	}
	for i := range data {
		data[i].Courses = coursesMap[data[i].ID]
		if data[i].Courses == nil {
			data[i].Courses = []ProgramCourse{}
		}
		if data[i].CourseCount == 0 {
			data[i].CourseCount = len(data[i].Courses)
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"data": data, "meta": map[string]any{"page": page, "per_page": per, "total": total}})
}

// GET /api/v1/programs/:id — one published LMS Program with ordered courses.
func (a *API) getProgram(c *echo.Context) error {
	ctx := c.Request().Context()
	base := baseURL(c)
	var p Program
	err := a.P.Pool.QueryRow(ctx, `
		SELECT p.name, coalesce(p.title, p.name), coalesce(p.enforce_course_order,0)=1,
		       coalesce(p.course_count,0), coalesce(p.member_count,0), p.modified
		FROM lms_program p
		WHERE p.name = $1 AND p.published = 1`, pathID(c)).
		Scan(&p.ID, &p.Title, &p.EnforceCourseOrder, &p.CourseCount, &p.MemberCount, &p.UpdatedAt)
	if err != nil {
		return jsonError(c, http.StatusNotFound, "not_found", "No published program with that id.")
	}
	p.URL = base + "/lms/programs/" + url.PathEscape(p.ID)
	coursesMap, err := a.programCoursesFor(ctx, base, []string{p.ID})
	if err != nil {
		return err
	}
	p.Courses = coursesMap[p.ID]
	if p.Courses == nil {
		p.Courses = []ProgramCourse{}
	}
	if p.CourseCount == 0 {
		p.CourseCount = len(p.Courses)
	}
	return c.JSON(http.StatusOK, map[string]any{"data": p})
}

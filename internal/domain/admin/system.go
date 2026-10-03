package admin

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

//go:embed timezones.txt
var timezonesTxt string

// timezones ports frappe.core.doctype.user.user.get_timezones()["timezones"] (pytz.all_timezones).
var timezones = func() []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(timezonesTxt))
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			out = append(out, s)
		}
	}
	return out
}()

// personaURL, when set, is where capture_user_persona forwards answers.
// Empty by default: Lumina keeps survey answers on this site only.
var personaURL = ""

var demoUsers = []string{"ash@ipp.com", "john.doe@example.com", "jane.smith@example.com", "jannat@example.com"}

func registerSystem(p *platform.Platform) {
	r := p.Methods
	r.Add("lms.lms.api.get_system_preferences", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := common.Ctx(c)
		ss, err := p.Store.GetSingle(ctx, p.Model.DB(ctx), "System Settings")
		if err != nil {
			return nil, err
		}
		return map[string]any{"language": ss["language"], "time_zone": ss["time_zone"], "timezones": timezones}, nil
	})
	r.Add("lms.lms.api.set_system_preferences", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleSystemManager); err != nil {
			return nil, err
		}
		q := p.Model.DB(ctx)
		if lang := a.String("language"); lang != "" {
			if ok, _ := p.Store.Exists(ctx, q, "Language", lang); !ok {
				return nil, compat.Validation("%s is not a valid language", lang)
			}
			if err := p.Store.SetValue(ctx, q, "System Settings", "System Settings", document.Doc{"language": lang}); err != nil {
				return nil, err
			}
		}
		if tz := a.String("time_zone"); tz != "" {
			if !slices.Contains(timezones, tz) {
				return nil, compat.Validation("%s is not a valid timezone", tz)
			}
			if err := p.Store.SetValue(ctx, q, "System Settings", "System Settings", document.Doc{"time_zone": tz}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	r.Add("lms.lms.api.capture_user_persona", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleSystemManager); err != nil {
			return nil, err
		}
		var data any
		if err := a.JSON("responses", &data); err != nil {
			return nil, compat.Validation("Invalid responses")
		}
		b, _ := json.Marshal(data)
		if personaURL == "" {
			// Keep it local: log the answers and mark the survey done so it is
			// not asked again. Nothing leaves the server.
			if err := p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Settings", "LMS Settings", document.Doc{"persona_captured": 1}); err != nil {
				return nil, err
			}
			p.Log.Info("persona captured", "responses", string(b))
			return map[string]any{"message": map[string]any{"name": "local"}}, nil
		}
		resp, err := postForm(ctx, personaURL, url.Values{"response": {string(b)}})
		if err != nil {
			return nil, err
		}
		if compat.Truthy(nested(resp, "message", "name")) || document.ToString(nested(resp, "message", "name")) != "" {
			if err := p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Settings", "LMS Settings", document.Doc{"persona_captured": 1}); err != nil {
				return nil, err
			}
		}
		return resp, nil
	})
	r.Add("lms.lms.api.delete_documents", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		doctype := a.String("doctype")
		dt, ok := p.Reg.Get(doctype)
		if !ok {
			return nil, compat.NotFound("DocType %s not found", doctype)
		}
		if dt.Module != "LMS" && doctype != "Payment Gateway" && doctype != "Email Template" {
			return nil, compat.Validation("Deletion not allowed for %s", doctype)
		}
		var docs []any
		if err := a.JSON("documents", &docs); err != nil {
			return nil, compat.Validation("Invalid document name")
		}
		return nil, p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error {
			for _, d := range docs {
				name, ok := d.(string)
				if !ok || strings.TrimSpace(name) == "" {
					return compat.Validation("Invalid document name")
				}
				if err := p.Model.Delete(ctx, doctype, name); err != nil {
					return err
				}
			}
			return nil
		})
	})
	r.Add("lms.lms.api.delete_category", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		category, ok := a["category"].(string)
		if !ok || category == "" {
			return nil, compat.Validation("Category is required.")
		}
		if ok, _ := p.Store.Exists(ctx, p.Model.DB(ctx), "LMS Category", category); !ok {
			return nil, compat.Validation("Category %s does not exist.", category)
		}
		unlinked := map[string]any{}
		err := p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
			for _, doctype := range []string{"LMS Course", "LMS Batch"} {
				tag, err := tx.Exec(ctx, "UPDATE "+store.QI(schema.TableName(doctype))+" SET category = NULL WHERE category = $1", category)
				if err != nil {
					return err
				}
				unlinked[doctype] = tag.RowsAffected()
			}
			return p.Model.Delete(ctx, "LMS Category", category)
		})
		if err != nil {
			return nil, err
		}
		return unlinked, nil
	})
	r.Add("lms.lms.api.clear_demo_data", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := common.Ctx(c)
		if err := common.OnlyFor(common.Actor(c), common.RoleModerator); err != nil {
			return nil, err
		}
		return nil, p.Model.Tx(ctx, func(ctx context.Context, _ pgx.Tx) error { return clearDemoData(ctx, p) })
	})
}

func nested(m map[string]any, keys ...string) any {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[k]
	}
	return cur
}

// postForm ports frappe.integrations.utils.make_post_request (form body, JSON reply).
func postForm(ctx context.Context, endpoint string, form url.Values) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, compat.Validation("Could not reach %s: %v", endpoint, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return nil, compat.Validation("%s answered %d", endpoint, res.StatusCode)
	}
	out := map[string]any{}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, compat.Validation("Invalid response from %s", endpoint)
	}
	return out, nil
}

func clearDemoData(ctx context.Context, p *platform.Platform) error {
	if err := dbDelete(ctx, p, "LMS Quiz", map[string]any{"title": "Do you know Lumina?"}); err != nil {
		return err
	}
	courses, err := pluck(ctx, p, "LMS Course", "name", map[string]any{"title": "A guide to Lumina"})
	if err != nil {
		return err
	}
	if len(courses) > 0 {
		if err := deleteCourse(ctx, p, courses[0]); err != nil {
			return err
		}
	}
	for _, u := range demoUsers {
		if ok, _ := p.Store.Exists(ctx, p.Model.DB(ctx), "User", u); ok {
			if err := p.Model.Delete(model.Sudo(ctx), "User", u); err != nil {
				return err
			}
		}
	}
	return p.Store.SetValue(ctx, p.Model.DB(ctx), "LMS Settings", "LMS Settings", document.Doc{"demo_data_present": 0})
}

// deleteCourse is a private port of lms.lms.api.delete_course (minus the
// permission check: clear_demo_data already required Moderator).
func deleteCourse(ctx context.Context, p *platform.Platform, course string) error {
	for _, dt := range []string{"LMS Enrollment", "LMS Course Progress", "LMS Video Watch Duration", "LMS Certificate",
		"LMS Certificate Request", "LMS Certificate Evaluation", "LMS Course Interest", "LMS Course Mentor Mapping",
		"Batch Course", "LMS Course Review", "Related Courses", "LMS Program Course"} {
		if err := dbDelete(ctx, p, dt, map[string]any{"course": course}); err != nil {
			return err
		}
	}
	for _, c := range []struct {
		dt     string
		fields []string
	}{{"LMS Quiz", []string{"course", "lesson"}}, {"LMS Quiz Submission", []string{"course"}},
		{"LMS Assignment Submission", []string{"course", "lesson"}}, {"LMS Assignment", []string{"course"}}} {
		if err := dbClear(ctx, p, c.dt, "course", course, c.fields...); err != nil {
			return err
		}
	}
	chapters, err := pluck(ctx, p, "Course Chapter", "name", map[string]any{"course": course})
	if err != nil {
		return err
	}
	if err := dbDelete(ctx, p, "Chapter Reference", map[string]any{"parent": course}); err != nil {
		return err
	}
	for _, ch := range chapters {
		lessons, err := pluck(ctx, p, "Course Lesson", "name", map[string]any{"chapter": ch})
		if err != nil {
			return err
		}
		if err := dbDelete(ctx, p, "Lesson Reference", map[string]any{"parent": ch}); err != nil {
			return err
		}
		for _, l := range lessons {
			topics, err := pluck(ctx, p, "Discussion Topic", "name", map[string]any{"reference_doctype": "Course Lesson", "reference_docname": l})
			if err != nil {
				return err
			}
			for _, t := range topics {
				if err := dbDelete(ctx, p, "Discussion Reply", map[string]any{"topic": t}); err != nil {
					return err
				}
				if err := dbDelete(ctx, p, "Discussion Topic", map[string]any{"name": t}); err != nil {
					return err
				}
			}
			if err := p.Model.Delete(ctx, "Course Lesson", l); err != nil {
				return fmt.Errorf("delete lesson %s: %w", l, err)
			}
		}
	}
	for _, ch := range chapters {
		if err := p.Model.Delete(ctx, "Course Chapter", ch); err != nil {
			return err
		}
	}
	return p.Model.Delete(ctx, "LMS Course", course)
}

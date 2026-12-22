package batch

import (
	"context"
	"fmt"
	"math"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// registerProgram ports the LMS Program controller (lms_program.py) and its
// AuthoredDocument mixin.
func registerProgram(p *platform.Platform) {
	p.Hooks.On("LMS Program", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if len(document.ToDocs(hc.Doc["authors"])) == 0 {
			hc.Doc["authors"] = []document.Doc{{"author": hc.Actor.User}}
		}
		return nil
	})
	p.Hooks.On("LMS Program", hooks.Validate, validateProgram)
	p.Methods.Add("lms.lms.utils.get_programs", func(c *echo.Context, a compat.Args) (any, error) {
		return getPrograms(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.utils.get_program_details", func(c *echo.Context, a compat.Args) (any, error) {
		return getProgramDetails(common.Ctx(c), p, a.String("program_name"))
	})
	p.Methods.Add("lms.lms.utils.enroll_in_program", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, enrollInProgram(common.Ctx(c), p, a.String("program"))
	})
}

// getPrograms ports utils.get_programs.
func getPrograms(ctx context.Context, p *platform.Platform) (any, error) {
	if !guestAllowed(ctx, p) {
		return nil, compat.Validation("Please login to view programs.")
	}
	q := p.Model.DB(ctx)
	members, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Program Member", Fields: []string{"parent", "progress"},
		Filters: store.Eq(map[string]any{"member": actor.From(ctx).User})})
	if err != nil {
		return nil, err
	}
	enrolled := []document.Doc{}
	seen := map[string]bool{}
	for _, m := range members {
		prog := document.Doc{"name": m["parent"], "progress": m["progress"]}
		rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Program", Fields: []string{"name", "course_count", "member_count", "enforce_course_order"},
			Filters: store.Eq(map[string]any{"name": m.Str("parent")}), Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, compat.Validation("LMS Program %s not found", m.Str("parent"))
		}
		for k, v := range rows[0] {
			prog[k] = v
		}
		seen[m.Str("parent")] = true
		enrolled = append(enrolled, prog)
	}
	published, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Program", Fields: []string{"name", "course_count", "member_count", "enforce_course_order"},
		Filters: store.Eq(map[string]any{"published": 1})})
	if err != nil {
		return nil, err
	}
	rest := []document.Doc{}
	for _, pr := range published {
		if !seen[pr.Name()] {
			rest = append(rest, pr)
		}
	}
	return map[string]any{"enrolled": enrolled, "published": rest}, nil
}

// getProgramDetails ports utils.get_program_details.
func getProgramDetails(ctx context.Context, p *platform.Platform, name string) (any, error) {
	if !guestAllowed(ctx, p) {
		return nil, compat.Validation("Please login to view program details.")
	}
	q := p.Model.DB(ctx)
	act := actor.From(ctx)
	user := act.User
	isMember := !act.IsGuest() && exists(ctx, p, `SELECT 1 FROM lms_program_member WHERE parent = $1 AND member = $2`, name, user)
	isAuthor := act.IsAdmin() || hasProgramAuthoringRole(act)
	if !exists(ctx, p, `SELECT 1 FROM lms_program WHERE name = $1 AND published = 1`, name) && !isMember && !isAuthor {
		return nil, compat.Validation("You are not authorized to view the details of this program.")
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Program",
		Fields:  []string{"name", "member_count", "course_count", "published", "enforce_course_order"},
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	prog := rows[0]
	prog["is_enrolled"] = isMember
	if isMember {
		var progress any = 0
		if r, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Program Member", Fields: []string{"progress"},
			Filters: store.Eq(map[string]any{"parent": name, "member": user}), Limit: 1}); err == nil && len(r) > 0 && r[0]["progress"] != nil {
			progress = r[0]["progress"]
		}
		prog["progress"] = progress
	}
	courseRows, err := p.Store.List(ctx, q, store.ListQuery{
		Doctype: "LMS Program Course",
		Fields:  []string{"course"},
		Filters: store.Eq(map[string]any{"parent": name}),
		OrderBy: "idx asc",
	})
	if err != nil {
		return nil, err
	}
	list := []document.Doc{}
	previous := 0.0
	for _, cr := range courseRows {
		d, err := courseDetails(ctx, p, cr.Str("course"))
		if err != nil {
			return nil, err
		}
		if len(d) == 0 {
			continue
		}
		d["eligible"] = len(list) == 0 || previous >= 100
		previous = 0
		if m, ok := d["membership"].(document.Doc); ok {
			previous = m.Float("progress")
		}
		list = append(list, d)
	}
	prog["courses"] = list
	return prog, nil
}

// enrollInProgram ports utils.enroll_in_program.
func enrollInProgram(ctx context.Context, p *platform.Platform, program string) error {
	act := actor.From(ctx)
	if act.IsGuest() {
		return compat.Validation("Please login to enroll in a program.")
	}
	if !exists(ctx, p, `SELECT 1 FROM lms_program WHERE name = $1 AND published = 1`, program) {
		return compat.Validation("You cannot enroll in an unpublished program.")
	}
	user := act.User
	if exists(ctx, p, `SELECT 1 FROM lms_program_member WHERE parent = $1 AND member = $2`, program, user) {
		return nil
	}
	// Python saves the row under parentfield "members", which LMS Program does not
	// have; the row is stored under program_members so the program counts it.
	if _, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "LMS Program Member", "parent": program,
		"parenttype": "LMS Program", "parentfield": "program_members", "member": user}); err != nil {
		return err
	}
	return syncProgramMemberProgress(ctx, p, program, user)
}

func syncProgramMemberProgress(ctx context.Context, p *platform.Platform, program, member string) error {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{
		Doctype: "LMS Program Course",
		Fields:  []string{"course"},
		Filters: store.Eq(map[string]any{"parent": program}),
		OrderBy: "idx asc",
	})
	if err != nil || len(rows) == 0 {
		return err
	}
	total := 0.0
	for _, r := range rows {
		var v *float64
		_ = q.QueryRow(ctx, `SELECT progress FROM lms_enrollment WHERE course = $1 AND member = $2 ORDER BY creation LIMIT 1`, r.Str("course"), member).Scan(&v)
		if v != nil {
			total += *v
		}
	}
	avg := math.Ceil(total / float64(len(rows)))
	_, err = q.Exec(ctx, `UPDATE lms_program_member SET progress = $3 WHERE parent = $1 AND member = $2`, program, member, avg)
	return err
}

func validateProgram(hc *hooks.Ctx) error {
	courses := document.ToDocs(hc.Doc["program_courses"])
	if d := firstDuplicate(courses, "course"); d != "" {
		return compat.Validation("Course %s has already been added to this program.", bold(d))
	}
	members := document.ToDocs(hc.Doc["program_members"])
	if d := firstDuplicate(members, "member"); d != "" {
		return compat.Validation("Member %s has already been added to this program.", bold(d))
	}
	hc.Doc["course_count"] = int64(len(courses))
	hc.Doc["member_count"] = int64(len(members))
	return nil
}

func firstDuplicate(rows []document.Doc, field string) string {
	seen := map[string]bool{}
	for _, r := range rows {
		v := r.Str(field)
		if seen[v] {
			return v
		}
		seen[v] = true
	}
	return ""
}

func bold(s string) string { return fmt.Sprintf("<strong>%s</strong>", s) }

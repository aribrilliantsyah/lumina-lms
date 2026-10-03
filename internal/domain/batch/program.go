package batch

import (
	"fmt"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/platform"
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

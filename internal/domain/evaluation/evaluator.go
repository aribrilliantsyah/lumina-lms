package evaluation

import (
	"context"
	"strings"
	"time"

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

var (
	evaluatorRoles      = []string{common.RoleEvaluator, common.RoleModerator}
	slotFields          = map[string]bool{"day": true, "start_time": true, "end_time": true}
	unavailabilityField = map[string]bool{"unavailable_from": true, "unavailable_to": true}
	slotDays            = map[string]bool{"Monday": true, "Tuesday": true, "Wednesday": true, "Thursday": true,
		"Friday": true, "Saturday": true, "Sunday": true}
)

func registerEvaluator(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.get_evaluator_details", func(c *echo.Context, a compat.Args) (any, error) {
		return getEvaluatorDetails(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.api.ensure_evaluator_calendar", func(c *echo.Context, a compat.Args) (any, error) {
		return ensureEvaluatorCalendar(common.Ctx(c), p)
	})
	p.Methods.Add("lms.lms.api.add_evaluator_slot", func(c *echo.Context, a compat.Args) (any, error) {
		return addEvaluatorSlot(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.api.update_evaluator_slot", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, updateEvaluatorSlot(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.api.delete_evaluator_slot", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, deleteEvaluatorSlot(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.api.set_evaluator_unavailability", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, setEvaluatorUnavailability(common.Ctx(c), p, a)
	})
	registerCourseEvaluatorHooks(p)
}

// registerCourseEvaluatorHooks ports CourseEvaluator.validate / on_trash.
func registerCourseEvaluatorHooks(p *platform.Platform) {
	p.Hooks.On("Course Evaluator", hooks.Validate, func(hc *hooks.Ctx) error {
		// Being a Course Evaluator is holding the Batch Evaluator role.
		if err := common.AddRole(hc.Ctx, p, hc.Doc.Str("evaluator"), common.RoleEvaluator); err != nil {
			return err
		}
		if err := validateTimeSlots(hc.Doc.Children("schedule")); err != nil {
			return err
		}
		from, okF := dateOf(hc.Doc["unavailable_from"])
		to, okT := dateOf(hc.Doc["unavailable_to"])
		if okF && okT && !from.Before(to) {
			return compat.Validation("Unavailable From Date cannot be greater than Unavailable To Date")
		}
		return nil
	})
	p.Hooks.On("Course Evaluator", hooks.OnTrash, func(hc *hooks.Ctx) error {
		return common.RemoveRole(hc.Ctx, p, hc.Doc.Str("evaluator"), common.RoleEvaluator)
	})
}

type slotTimes struct {
	day, name  string
	start, end time.Duration
}

func validateTimeSlots(rows []document.Doc) error {
	slots := make([]slotTimes, 0, len(rows))
	for _, r := range rows {
		s, okS := timeOf(r["start_time"])
		e, okE := timeOf(r["end_time"])
		if !okS || !okE {
			return compat.Validation("Start Time cannot be greater than End Time")
		}
		slots = append(slots, slotTimes{day: r.Str("day"), name: r.Str("name"), start: s, end: e})
	}
	for i, s := range slots {
		if s.start >= s.end {
			return compat.Validation("Start Time cannot be greater than End Time")
		}
		for j, o := range slots {
			if i == j || o.day != s.day || (s.name != "" && o.name == s.name) {
				continue
			}
			if (s.start <= o.start && o.start < s.end) || (s.start < o.end && o.end <= s.end) ||
				(o.start < s.start && s.end < o.end) {
				return compat.Validation("Slot Times are overlapping for some schedules.")
			}
		}
	}
	return nil
}

// enforceEvaluatorAccess: your own availability, or anyone's for a Moderator.
func enforceEvaluatorAccess(ctx context.Context, a compat.Args) (string, error) {
	act := actor.From(ctx)
	if err := common.OnlyFor(act, evaluatorRoles...); err != nil {
		return "", err
	}
	raw, isStr := a["evaluator"].(string)
	if !isStr || strings.TrimSpace(raw) == "" {
		return "", compat.Validation("Evaluator is required.")
	}
	evaluator := strings.TrimSpace(raw)
	if evaluator == act.User || act.HasRole(common.RoleModerator) {
		return evaluator, nil
	}
	return "", compat.Permission("You can only see or change your own availability.")
}

func getEvaluatorDetails(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	evaluator, err := enforceEvaluatorAccess(ctx, a)
	if err != nil {
		return nil, err
	}
	q := p.Model.DB(ctx)
	var slots document.Doc
	if ok, _ := p.Store.Exists(ctx, q, "Course Evaluator", evaluator); ok {
		if slots, err = p.Store.Get(ctx, q, "Course Evaluator", evaluator); err != nil {
			return nil, err
		}
		intChildNames(slots, "schedule")
	} else {
		slots = newDocDict(ctx, p, "Course Evaluator")
		slots["evaluator"] = evaluator
	}
	out := map[string]any{"slots": slots, "calendar": nil, "is_authorized": nil,
		"timezone": formatTimezone(systemTimezone(ctx, p), time.Time{})}
	cal, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Google Calendar", Fields: []string{"name", "authorization_code"},
		Filters: store.Eq(map[string]any{"user": evaluator}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(cal) > 0 {
		out["calendar"] = cal[0]["name"]
		out["is_authorized"] = cal[0]["authorization_code"]
	}
	return out, nil
}

// newDocDict mimics frappe.new_doc(doctype).as_dict().
func newDocDict(ctx context.Context, p *platform.Platform, doctype string) document.Doc {
	d := document.Doc{"doctype": doctype, "name": nil, "owner": actor.From(ctx).User, "creation": nil,
		"modified": nil, "modified_by": nil, "docstatus": 0, "idx": 0, "__islocal": 1, "__unsaved": 1}
	dt, err := p.Store.Meta(doctype)
	if err != nil {
		return d
	}
	for _, f := range dt.DataFields() {
		d[f.Fieldname] = nil
		if def := f.DefaultString(); def != "" {
			d[f.Fieldname] = def
		}
	}
	selectDefaults(p, d)
	for _, f := range dt.TableFields() {
		d[f.Fieldname] = []document.Doc{}
	}
	return d
}

// intChildNames turns autoincrement child names back into integers, as Frappe returns them.
func intChildNames(d document.Doc, field string) {
	for _, r := range d.Children(field) {
		if n := document.ToInt(r["name"]); n > 0 {
			r["name"] = n
		}
	}
}

func ensureEvaluatorCalendar(ctx context.Context, p *platform.Platform) (any, error) {
	act := actor.From(ctx)
	if err := common.OnlyFor(act, evaluatorRoles...); err != nil {
		return nil, err
	}
	if name := calendarOf(ctx, p, act.User); name != "" {
		return name, nil
	}
	doc, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "Google Calendar", "user": act.User, "calendar_name": act.User})
	if err != nil {
		if compat.IsExc(err, "DuplicateEntryError") {
			return calendarOf(ctx, p, act.User), nil
		}
		return nil, err
	}
	return doc.Name(), nil
}

func calendarOf(ctx context.Context, p *platform.Platform, user string) string {
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "Google Calendar", Fields: []string{"name"},
		Filters: store.Eq(map[string]any{"user": user}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return ""
	}
	return rows[0].Name()
}

// ownedEvaluatorDoc ports get_owned_evaluator_doc.
func ownedEvaluatorDoc(ctx context.Context, p *platform.Platform, a compat.Args, create bool) (document.Doc, error) {
	evaluator, err := enforceEvaluatorAccess(ctx, a)
	if err != nil {
		return nil, err
	}
	q := p.Model.DB(ctx)
	if ok, _ := p.Store.Exists(ctx, q, "Course Evaluator", evaluator); ok {
		return p.Store.Get(ctx, q, "Course Evaluator", evaluator)
	}
	if !create {
		return nil, compat.NotFound("%s has no availability set up yet.", evaluator)
	}
	if ok, _ := p.Store.Exists(ctx, q, "User", evaluator); !ok {
		return nil, compat.NotFound("Evaluator %s not found", evaluator)
	}
	doc, err := p.Model.Insert(model.Sudo(ctx), document.Doc{"doctype": "Course Evaluator", "evaluator": evaluator})
	if compat.IsExc(err, "DuplicateEntryError") {
		return p.Store.Get(ctx, p.Model.DB(ctx), "Course Evaluator", evaluator)
	}
	return doc, err
}

func validateSlotTime(v any) (string, error) {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", compat.Validation("A time is required.")
	}
	if _, err := parseClock(s); err != nil {
		return "", compat.Validation("%s is not a valid time.", s)
	}
	return strings.TrimSpace(s), nil
}

func validateUnavailabilityDate(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, compat.Validation("A date is required.")
	}
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	if _, ok := dateOf(strings.TrimSpace(s)); !ok {
		return nil, compat.Validation("%s is not a valid date.", s)
	}
	return strings.TrimSpace(s), nil
}

// ownedSlot finds slot within doc's schedule (index), never another evaluator's row.
func ownedSlot(doc document.Doc, a compat.Args) (int, error) {
	slot := strings.TrimSpace(a.String("slot"))
	if !a.Has("slot") || slot == "" {
		return -1, compat.Validation("Slot is required.")
	}
	for i, r := range doc.Children("schedule") {
		if r.Str("name") == slot {
			return i, nil
		}
	}
	return -1, compat.Permission("That slot does not belong to this evaluator.")
}

func saveSchedule(ctx context.Context, p *platform.Platform, doc document.Doc, values document.Doc) error {
	_, err := p.Model.Update(model.Sudo(ctx), "Course Evaluator", doc.Name(), values)
	return err
}

func addEvaluatorSlot(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	day := a.String("day")
	if !slotDays[day] {
		return nil, compat.Validation("%s is not a valid day.", day)
	}
	start, err := validateSlotTime(a["start_time"])
	if err != nil {
		return nil, err
	}
	end, err := validateSlotTime(a["end_time"])
	if err != nil {
		return nil, err
	}
	doc, err := ownedEvaluatorDoc(ctx, p, a, true)
	if err != nil {
		return nil, err
	}
	rows := append(doc.Children("schedule"), document.Doc{"day": day, "start_time": start, "end_time": end})
	if err := saveSchedule(ctx, p, doc, document.Doc{"schedule": rows}); err != nil {
		return nil, err
	}
	saved, err := p.Store.Get(ctx, p.Model.DB(ctx), "Course Evaluator", doc.Name())
	if err != nil {
		return nil, err
	}
	intChildNames(saved, "schedule")
	kids := saved.Children("schedule")
	return kids[len(kids)-1]["name"], nil
}

func updateEvaluatorSlot(ctx context.Context, p *platform.Platform, a compat.Args) error {
	doc, err := ownedEvaluatorDoc(ctx, p, a, false)
	if err != nil {
		return err
	}
	i, err := ownedSlot(doc, a)
	if err != nil {
		return err
	}
	field := a.String("fieldname")
	if !slotFields[field] {
		return compat.Validation("%s cannot be changed.", field)
	}
	var value any = a.String("value")
	if field == "day" {
		if !slotDays[a.String("value")] {
			return compat.Validation("%s is not a valid day.", a.String("value"))
		}
	} else if value, err = validateSlotTime(a["value"]); err != nil {
		return err
	}
	rows := doc.Children("schedule")
	rows[i][field] = value
	return saveSchedule(ctx, p, doc, document.Doc{"schedule": rows})
}

func deleteEvaluatorSlot(ctx context.Context, p *platform.Platform, a compat.Args) error {
	doc, err := ownedEvaluatorDoc(ctx, p, a, false)
	if err != nil {
		return err
	}
	i, err := ownedSlot(doc, a)
	if err != nil {
		return err
	}
	rows := doc.Children("schedule")
	rows = append(rows[:i:i], rows[i+1:]...)
	return saveSchedule(ctx, p, doc, document.Doc{"schedule": rows})
}

func setEvaluatorUnavailability(ctx context.Context, p *platform.Platform, a compat.Args) error {
	doc, err := ownedEvaluatorDoc(ctx, p, a, false)
	if err != nil {
		return err
	}
	field := a.String("fieldname")
	if !unavailabilityField[field] {
		return compat.Validation("%s cannot be changed.", field)
	}
	v, err := validateUnavailabilityDate(a["value"])
	if err != nil {
		return err
	}
	return saveSchedule(ctx, p, doc, document.Doc{field: v})
}

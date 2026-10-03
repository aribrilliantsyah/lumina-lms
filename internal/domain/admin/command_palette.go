package admin

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// Port of lms/command_palette.py. The SQLite FTS index (lms/sqlite.py) is
// replaced by a live Postgres title search over the same doctypes, producing
// the same index rows (id, doctype, name, title, published, start_date,
// status, owner, modified as a unix timestamp).

// categoryDoctypes are the categories the palette may narrow a search to.
var categoryDoctypes = map[string]string{
	"courses":     "LMS Course",
	"batches":     "LMS Batch",
	"jobs":        "Job Opportunity",
	"quizzes":     "LMS Quiz",
	"assignments": "LMS Assignment",
	"programs":    "LMS Program",
}

// doctypeGroups maps doctype → group title, in the order groups come back.
var doctypeGroups = []struct{ Doctype, Group string }{
	{"LMS Course", "Courses"},
	{"LMS Batch", "Batches"},
	{"Job Opportunity", "Job Opportunities"},
	{"LMS Quiz", "Quizzes"},
	{"LMS Assignment", "Assignments"},
	{"LMS Program", "Programs"},
}

var (
	permissionCheckedDoctypes = []string{"LMS Quiz", "LMS Assignment", "LMS Program"}
	courseScopedDoctypes      = []string{"LMS Quiz", "LMS Assignment"}
	authoringRoles            = []string{"Moderator", "Course Creator", "Batch Evaluator"}
	resultFields              = []string{"doctype", "name", "title", "modified"}
)

// searchLimit mirrors SQLiteSearch's default result cap.
const searchLimit = 100

// indexSource describes how one doctype becomes index rows.
type indexSource struct {
	title    string // title column
	modified string // SQL expression for the row's date (epoch seconds)
	extra    []string
}

var indexSources = map[string]indexSource{
	"LMS Course":      {"title", "coalesce(published_on::timestamp, creation)", []string{"published", "NULL::date AS start_date", "NULL AS status"}},
	"LMS Batch":       {"title", "coalesce(start_date::timestamp, creation)", []string{"published", "start_date", "NULL AS status"}},
	"Job Opportunity": {"job_title", "creation", []string{"0 AS published", "NULL::date AS start_date", "status"}},
	"LMS Quiz":        {"title", "modified", []string{"0 AS published", "NULL::date AS start_date", "NULL AS status"}},
	"LMS Assignment":  {"title", "modified", []string{"0 AS published", "NULL::date AS start_date", "NULL AS status"}},
	"LMS Program":     {"title", "modified", []string{"published", "NULL::date AS start_date", "NULL AS status"}},
}

func groupOf(doctype string) string {
	for _, g := range doctypeGroups {
		if g.Doctype == doctype {
			return g.Group
		}
	}
	return ""
}

func registerCommandPalette(p *platform.Platform) {
	p.Methods.Add("lms.command_palette.search_sqlite", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		query, ok := a["query"].(string)
		if !ok {
			return nil, compat.Validation("Search query must be text.")
		}
		var only string
		if raw, has := a["category"]; has && raw != nil {
			cat, ok := raw.(string)
			if !ok {
				return nil, compat.Validation("Search category must be text.")
			}
			dt, known := categoryDoctypes[cat]
			if !known {
				return nil, compat.Validation("Unknown search category: %s", cat)
			}
			only = dt
		}
		rows, err := searchTitles(ctx, p, query, only)
		if err != nil {
			return nil, err
		}
		permitted, err := permittedNames(ctx, p, actor.From(ctx), rows)
		if err != nil {
			return nil, err
		}
		return prepareSearchResults(rows, actor.From(ctx), permitted), nil
	})
}

// searchTitles matches every word of query against the title of each indexed
// doctype (the palette searches titles only) and returns the best rows.
func searchTitles(ctx context.Context, p *platform.Platform, query, only string) ([]map[string]any, error) {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil, nil
	}
	var out []map[string]any
	for _, g := range doctypeGroups {
		if only != "" && g.Doctype != only {
			continue
		}
		src := indexSources[g.Doctype]
		if _, ok := p.Reg.Get(g.Doctype); !ok {
			continue
		}
		cond := sq.And{}
		for _, w := range words {
			cond = append(cond, sq.Expr(store.QI(src.title)+" ILIKE ?", "%"+escapeLike(w)+"%"))
		}
		cols := append([]string{"name", "coalesce(" + store.QI(src.title) + ", '') AS title", "owner",
			"extract(epoch FROM " + src.modified + ")::float8 AS modified"}, src.extra...)
		sqlStr, args, err := store.PSQL.Select(cols...).From(store.QI(schema.TableName(g.Doctype))).Where(cond).
			OrderBy("modified DESC").Limit(searchLimit).ToSql()
		if err != nil {
			return nil, err
		}
		rows, err := p.Model.DB(ctx).Query(ctx, sqlStr, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var name, title, owner string
			var modified float64
			var published *int64
			var start *time.Time
			var status *string
			if err := rows.Scan(&name, &title, &owner, &modified, &published, &start, &status); err != nil {
				rows.Close()
				return nil, err
			}
			r := map[string]any{"id": g.Doctype + ":" + name, "doctype": g.Doctype, "name": name, "title": title,
				"owner": owner, "modified": modified, "published": int64(0), "start_date": nil, "status": nil}
			if published != nil {
				r["published"] = *published
			}
			if start != nil {
				r["start_date"] = compat.FormatDate(*start)
			}
			if status != nil {
				r["status"] = *status
			}
			r["score"] = titleScore(strings.ToLower(title), words) * doctypeBoost(r)
			out = append(out, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["score"].(float64) > out[j]["score"].(float64) })
	if len(out) > searchLimit {
		out = out[:searchLimit]
	}
	return out, nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// titleScore ranks exact, prefix and word-start matches above infix ones.
func titleScore(title string, words []string) float64 {
	q := strings.Join(words, " ")
	switch {
	case title == q:
		return 4
	case strings.HasPrefix(title, q):
		return 3
	}
	score := 1.0
	for _, w := range words {
		if strings.HasPrefix(title, w) || strings.Contains(title, " "+w) {
			score += 0.5
		}
	}
	return score
}

// doctypeBoost ports LearningSearch.get_doctype_boost.
func doctypeBoost(r map[string]any) float64 {
	switch r["doctype"] {
	case "LMS Course":
		if compat.Truthy(r["published"]) {
			return 1.3
		}
	case "LMS Batch":
		if compat.Truthy(r["published"]) && startsFromToday(r) {
			return 1.3
		} else if compat.Truthy(r["published"]) {
			return 1.2
		}
	}
	return 1.0
}

func nowdate() string { return time.Now().Format("2006-01-02") }

func startsFromToday(r map[string]any) bool {
	s, _ := r["start_date"].(string)
	return s != "" && s >= nowdate()
}

// prepareSearchResults ports prepare_search_results.
func prepareSearchResults(rows []map[string]any, a actor.Actor, permitted map[string]map[string]bool) []map[string]any {
	groups := groupedResults(rows, a, permitted)
	out := []map[string]any{}
	for _, g := range doctypeGroups {
		items, ok := groups[g.Group]
		if !ok {
			continue
		}
		items = removeDuplicates(items)
		sort.SliceStable(items, func(i, j int) bool { return toF(items[i]["modified"]) > toF(items[j]["modified"]) })
		list := make([]map[string]any, 0, len(items))
		for _, it := range items {
			list = append(list, asPaletteItem(it))
		}
		out = append(out, map[string]any{"title": g.Group, "items": list})
	}
	return out
}

func toF(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return 0
}

func asPaletteItem(r map[string]any) map[string]any {
	out := make(map[string]any, len(resultFields))
	for _, f := range resultFields {
		out[f] = r[f]
	}
	return out
}

// groupedResults ports get_grouped_results.
func groupedResults(rows []map[string]any, a actor.Actor, permitted map[string]map[string]bool) map[string][]map[string]any {
	groups := map[string][]map[string]any{}
	for _, r := range rows {
		if !describesItsOwnDoc(r) {
			continue
		}
		dt, _ := r["doctype"].(string)
		g := groupOf(dt)
		if g == "" || !isVisible(r, dt, a, permitted) {
			continue
		}
		groups[g] = append(groups[g], r)
	}
	return groups
}

func describesItsOwnDoc(r map[string]any) bool {
	return r["id"] == fmt.Sprintf("%v:%v", r["doctype"], r["name"])
}

// isVisible ports is_visible.
func isVisible(r map[string]any, doctype string, a actor.Actor, permitted map[string]map[string]bool) bool {
	switch doctype {
	case "LMS Course":
		return a.HasAnyRole("Course Creator", "Moderator") || compat.Truthy(r["published"])
	case "LMS Batch":
		return a.HasAnyRole("Batch Evaluator", "Moderator") || (compat.Truthy(r["published"]) && startsFromToday(r))
	case "Job Opportunity":
		return a.HasRole("Moderator") || r["status"] == "Open"
	}
	name, _ := r["name"].(string)
	return permitted[doctype][name]
}

func removeDuplicates(items []map[string]any) []map[string]any {
	seen := map[any]bool{}
	var out []map[string]any
	for _, it := range items {
		if !seen[it["name"]] {
			seen[it["name"]] = true
			out = append(out, it)
		}
	}
	return out
}

// permittedNames ports get_permitted_names.
func permittedNames(ctx context.Context, p *platform.Platform, a actor.Actor, rows []map[string]any) (map[string]map[string]bool, error) {
	wanted := map[string][]string{}
	for _, r := range rows {
		dt, _ := r["doctype"].(string)
		if slices.Contains(permissionCheckedDoctypes, dt) {
			wanted[dt] = append(wanted[dt], fmt.Sprint(r["name"]))
		}
	}
	permitted := map[string]map[string]bool{}
	for dt, names := range wanted {
		if slices.Contains(courseScopedDoctypes, dt) {
			set, err := authoredNames(ctx, p, a, dt, names)
			if err != nil {
				return nil, err
			}
			permitted[dt] = set
			continue
		}
		set := map[string]bool{}
		if p.Perm.CanDoctype(a, dt, "read") {
			listed, err := p.Model.List(actor.With(ctx, a), store.ListQuery{Doctype: dt, Fields: []string{"name"},
				Filters: []store.Filter{{Field: "name", Op: "in", Value: names}}})
			if err != nil && !compat.IsExc(err, "PermissionError") {
				return nil, err
			}
			for _, l := range listed {
				set[l.Name()] = true
			}
		}
		permitted[dt] = set
	}
	return permitted, nil
}

// authoredNames ports get_authored_names.
func authoredNames(ctx context.Context, p *platform.Platform, a actor.Actor, doctype string, names []string) (map[string]bool, error) {
	set := map[string]bool{}
	if !a.HasAnyRole(authoringRoles...) {
		return set, nil
	}
	if a.HasRole("Moderator") {
		for _, n := range names {
			set[n] = true
		}
		return set, nil
	}
	q := p.Model.DB(ctx)
	rows, err := q.Query(ctx, `SELECT d.name FROM `+store.QI(schema.TableName(doctype))+` d
		WHERE d.name = ANY($1) AND (d.owner = $2 OR EXISTS (SELECT 1 FROM course_instructor ci
			WHERE ci.parenttype = 'LMS Course' AND ci.parent = d.course AND ci.instructor = $2))`, names, a.User)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		set[n] = true
	}
	return set, rows.Err()
}

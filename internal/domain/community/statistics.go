package community

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

// statisticsCharts are the only Dashboard Charts get_chart_data serves (STATISTICS_CHARTS).
var statisticsCharts = []string{"New Signups", "Course Enrollments", "Certification"}

// standardCharts mirror lms/lms/dashboard_chart/*/*.json, synced like Frappe's migrate does.
var standardCharts = []document.Doc{
	{"chart_name": "New Signups", "document_type": "User", "based_on": "creation", "timespan": "Last Quarter",
		"filters_json": `[["User","enabled","=",1],["User","name","not in",["Administrator","Guest"]]]`},
	{"chart_name": "Course Enrollments", "document_type": "LMS Enrollment", "based_on": "creation", "timespan": "Last Quarter", "filters_json": "[]"},
	{"chart_name": "Certification", "document_type": "LMS Certificate", "based_on": "issue_date", "timespan": "Last Month",
		"filters_json": `[["LMS Certificate","published","=",1]]`},
	{"chart_name": "Lesson Completion", "document_type": "LMS Course Progress", "based_on": "creation", "timespan": "Last Month", "filters_json": "[]"},
}

func registerStatistics(p *platform.Platform) error {
	if err := seedCharts(context.Background(), p); err != nil {
		return err
	}
	r := p.Methods
	r.AddGuest("lms.lms.api.get_chart_details", func(c *echo.Context, _ compat.Args) (any, error) { return chartDetails(common.Ctx(c), p) })
	r.AddGuest("lms.lms.utils.get_chart_data", func(c *echo.Context, a compat.Args) (any, error) { return chartData(c, p, a) })
	r.Add("lms.lms.api.get_certified_participants", func(c *echo.Context, a compat.Args) (any, error) {
		return certifiedParticipants(common.Ctx(c), p, a)
	})
	r.Add("lms.lms.api.get_count_of_certified_members", func(c *echo.Context, a compat.Args) (any, error) {
		ctx := common.Ctx(c)
		var filters map[string]any
		_ = a.JSON("filters", &filters)
		sqlStr, args, err := certificationQuery(filters).ToSql()
		if err != nil {
			return nil, err
		}
		var n int64
		err = p.Model.DB(ctx).QueryRow(ctx, "SELECT count(*) FROM ("+sqlStr+") t", args...).Scan(&n)
		return n, err
	})
	r.Add("lms.lms.api.get_heatmap_data", func(c *echo.Context, a compat.Args) (any, error) { return heatmapData(c, p, a) })
	r.Add("lms.lms.api.get_streak_info", func(c *echo.Context, _ compat.Args) (any, error) {
		ctx := common.Ctx(c)
		dates, err := activityDates(ctx, p, userOf(ctx))
		if err != nil {
			return nil, err
		}
		streak, longest := calculateStreaks(dates)
		return map[string]any{"current_streak": currentStreak(dates, streak, today()), "longest_streak": longest}, nil
	})
	return nil
}

func seedCharts(ctx context.Context, p *platform.Platform) error {
	if _, ok := p.Reg.Get("Dashboard Chart"); !ok {
		return nil
	}
	for _, c := range standardCharts {
		if ok, _ := p.Store.Exists(ctx, p.Pool, "Dashboard Chart", c.Str("chart_name")); ok {
			continue
		}
		d := c.Clone()
		d["doctype"], d["name"] = "Dashboard Chart", c.Str("chart_name")
		d["chart_type"], d["is_public"], d["time_interval"], d["type"] = "Count", 1, "Daily", "Line"
		if _, err := p.Store.Insert(ctx, p.Pool, actor.System, d); err != nil && !compat.IsExc(err, "DuplicateEntryError") {
			return fmt.Errorf("seed chart %s: %w", c.Str("chart_name"), err)
		}
	}
	return nil
}

func count(ctx context.Context, p *platform.Platform, sqlStr string, args ...any) (int64, error) {
	var n int64
	err := p.Model.DB(ctx).QueryRow(ctx, sqlStr, args...).Scan(&n)
	return n, err
}

// chartDetails ports api.get_chart_details.
func chartDetails(ctx context.Context, p *platform.Platform) (any, error) {
	out := map[string]any{}
	for _, q := range []struct{ key, sql string }{
		{"enrollments", `SELECT count(*) FROM lms_enrollment`},
		{"courses", `SELECT count(*) FROM lms_course WHERE published = 1 AND upcoming = 0`},
		{"users", `SELECT count(*) FROM "user" WHERE enabled = 1 AND name NOT IN ('Administrator', 'Guest')`},
		// frappe.db.count(..., {"progress": ["like", "%100%"]}) matches on the textual value.
		{"completions", `SELECT count(*) FROM lms_enrollment WHERE progress::text LIKE '%100%'`},
		{"certifications", `SELECT count(*) FROM lms_certificate WHERE published = 1`},
	} {
		n, err := count(ctx, p, q.sql)
		if err != nil {
			return nil, err
		}
		out[q.key] = n
	}
	return out, nil
}

func chartRefused() error { return compat.Permission("This chart is not available.") }

// chartData ports utils.get_chart_data (Frappe Dashboard Chart "Count"/"Sum"/"Average" results).
func chartData(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	name, ok := a["chart_name"].(string)
	if !ok || !slices.Contains(statisticsCharts, name) {
		return nil, chartRefused()
	}
	q := p.Model.DB(ctx)
	if _, ok := p.Reg.Get("Dashboard Chart"); !ok {
		return nil, chartRefused()
	}
	chart, err := p.Store.Get(ctx, q, "Dashboard Chart", name)
	if err != nil {
		return nil, chartRefused()
	}
	if !compat.Truthy(chart["is_public"]) && !p.Perm.Can(ctx, common.Actor(c), "Dashboard Chart", "read", chart) {
		return nil, chartRefused()
	}
	from, to, err := chartDateRange(a.String("from_date"), a.String("to_date"))
	if err != nil {
		return nil, compat.Validation("Invalid date")
	}
	rows, err := chartRows(ctx, p, chart, from, to)
	if err != nil {
		return nil, err
	}
	timegrain := a.String("timegrain")
	if timegrain == "" {
		timegrain = "Daily"
	}
	out := []map[string]any{}
	for _, b := range chartResult(rows, timegrain, from, to, chart.Str("chart_type")) {
		out = append(out, map[string]any{"date": compat.Date(b.date), "count": b.value})
	}
	return out, nil
}

func today() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.Local)
}

// localDay re-anchors a Postgres date (decoded as UTC midnight) to local midnight.
func localDay(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.Local)
}

func parseDay(s string) (time.Time, error) {
	t, err := compat.ParseDatetime(s)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local), nil
}

// chartDateRange ports get_chart_date_range: from defaults to a month ago, to to today
// (to_date is a datetime at midnight, as get_datetime(getdate()) yields).
func chartDateRange(fromS, toS string) (time.Time, time.Time, error) {
	from, to := today().AddDate(0, -1, 0), today()
	var err error
	if fromS != "" {
		if from, err = parseDay(fromS); err != nil {
			return from, to, err
		}
	}
	if toS != "" {
		t, err := compat.ParseDatetime(toS)
		if err != nil {
			return from, to, err
		}
		to = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.Local)
	}
	return from, to, nil
}

type chartRow struct {
	day   time.Time
	sum   float64
	count int64
}

func chartRows(ctx context.Context, p *platform.Platform, chart document.Doc, from, to time.Time) ([]chartRow, error) {
	dt, ok := p.Reg.Get(chart.Str("document_type"))
	if !ok {
		return nil, chartRefused()
	}
	datefield := chart.Str("based_on")
	if !dt.HasColumn(datefield) {
		return nil, chartRefused()
	}
	value := "1"
	if v := chart.Str("value_based_on"); v != "" {
		if !dt.HasColumn(v) {
			return nil, chartRefused()
		}
		value = col(dt, v)
	}
	filters, err := store.ParseFilters(dt, chart.Str("filters_json"))
	if err != nil {
		return nil, err
	}
	where, err := store.BuildWhere(dt, filters)
	if err != nil {
		return nil, err
	}
	dcol := col(dt, datefield)
	b := store.PSQL.Select(dcol+"::date", "sum("+value+")::float8", "count(*)").From(store.QI(dt.Table())).
		Where(sq.Lt{col(dt, "docstatus"): 2}).Where(sq.GtOrEq{dcol: from}).Where(sq.LtOrEq{dcol: to}).
		GroupBy("1").OrderBy("1")
	if len(where) > 0 {
		b = b.Where(where)
	}
	sqlStr, args, err := b.ToSql()
	if err != nil {
		return nil, err
	}
	rs, err := p.Model.DB(ctx).Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []chartRow
	for rs.Next() {
		var r chartRow
		var s *float64
		if err := rs.Scan(&r.day, &s, &r.count); err != nil {
			return nil, err
		}
		if s != nil {
			r.sum = *s
		}
		r.day = localDay(r.day)
		out = append(out, r)
	}
	return out, rs.Err()
}

func col(dt *schema.DocType, f string) string { return store.QI(dt.Table()) + "." + store.QI(f) }

type bucket struct {
	date  time.Time
	value any
}

// periodEnding ports frappe.utils.get_period_ending (weeks end on Saturday).
func periodEnding(d time.Time, grain string) time.Time {
	switch grain {
	case "Weekly":
		return d.AddDate(0, 0, 6-int(d.Weekday()))
	case "Monthly":
		return time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, d.Location())
	case "Quarterly":
		q := (int(d.Month())-1)/3*3 + 3
		return time.Date(d.Year(), time.Month(q)+1, 0, 0, 0, 0, 0, d.Location())
	case "Yearly":
		return time.Date(d.Year(), 12, 31, 0, 0, 0, 0, d.Location())
	}
	return d
}

func grainStep(d time.Time, grain string) time.Time {
	switch grain {
	case "Weekly":
		return d.AddDate(0, 0, 7)
	case "Monthly":
		return time.Date(d.Year(), d.Month()+1, 1, 0, 0, 0, 0, d.Location())
	case "Quarterly":
		return time.Date(d.Year(), d.Month()+3, 1, 0, 0, 0, 0, d.Location())
	case "Yearly":
		return time.Date(d.Year()+1, 1, 1, 0, 0, 0, 0, d.Location())
	}
	return d.AddDate(0, 0, 1)
}

// chartResult ports frappe.desk.doctype.dashboard_chart.dashboard_chart.get_result.
func chartResult(rows []chartRow, grain string, from, to time.Time, chartType string) []bucket {
	toDay := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, from.Location())
	dates := []time.Time{periodEnding(from, grain)}
	for dates[len(dates)-1].Before(toDay) {
		dates = append(dates, periodEnding(grainStep(dates[len(dates)-1], grain), grain))
	}
	out := make([]bucket, 0, len(dates))
	i := 0
	for _, d := range dates {
		var sum float64
		var n int64
		for i < len(rows) && !rows[i].day.After(d) {
			sum += rows[i].sum
			n += rows[i].count
			i++
		}
		var v any = sum
		switch {
		case chartType == "Count":
			v = n
		case chartType == "Average" && n != 0:
			v = sum / float64(n)
		}
		out = append(out, bucket{date: d, value: v})
	}
	return out
}

// certificationQuery ports get_certification_query.
func certificationQuery(filters map[string]any) sq.SelectBuilder {
	b := store.PSQL.Select("c.member", "max(c.issue_date) AS issue_date").
		From("lms_certificate c").Join(`"user" u ON c.member = u.name`).
		Where("c.published = 1").Where("u.enabled = 1").GroupBy("c.member")
	for field, value := range filters {
		switch field {
		case "category":
			like := "%" + document.ToString(value) + "%"
			b = b.Where(sq.Or{sq.Like{"c.course_title": like}, sq.Like{"c.batch_title": like}})
		case "member_name":
			if arr, ok := value.([]any); ok && len(arr) > 1 {
				b = b.Where(sq.Like{"c.member_name": document.ToString(arr[1])})
			}
		case "open_to_work":
			b = b.Where(sq.Eq{"u.open_to": "Work"})
		case "hiring":
			b = b.Where(sq.Eq{"u.open_to": "Hiring"})
		}
	}
	return b
}

func certifiedParticipants(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	start, length := a.Int("start", 0), a.Int("page_length", 40)
	if a.Has("limit_page_length") {
		length = a.Int("limit_page_length", 0)
	}
	if a.Has("limit_start") {
		start = a.Int("limit_start", 0)
	}
	var filters map[string]any
	_ = a.JSON("filters", &filters)
	b := certificationQuery(filters).OrderBy("issue_date DESC")
	if length > 0 {
		b = b.Limit(uint64(length))
	}
	if start > 0 {
		b = b.Offset(uint64(start))
	}
	sqlStr, args, err := b.ToSql()
	if err != nil {
		return nil, err
	}
	q := p.Model.DB(ctx)
	rs, err := q.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	type row struct {
		member string
		issued *time.Time
	}
	var rows []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.member, &r.issued); err != nil {
			rs.Close()
			return nil, err
		}
		rows = append(rows, r)
	}
	rs.Close()
	out := []document.Doc{}
	for _, r := range rows {
		d := document.Doc{"issue_date": nil}
		if r.issued != nil {
			d["issue_date"] = compat.Date(*r.issued)
		}
		u, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: []string{"full_name", "user_image", "username", "creation", "headline", "open_to"},
			Filters: store.Eq(map[string]any{"name": r.member}), Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(u) > 0 {
			for k, v := range u[0] {
				d[k] = v
			}
		}
		n, err := count(ctx, p, `SELECT count(*) FROM lms_certificate WHERE member = $1`, r.member)
		if err != nil {
			return nil, err
		}
		d["certificate_count"] = n
		out = append(out, d)
	}
	return out, nil
}

var activityDoctypes = []string{"lms_course_progress", "lms_quiz_submission", "lms_assignment_submission", "lms_programming_exercise_submission"}

// activityDates ports fetch_activity_dates: distinct sorted activity days.
func activityDates(ctx context.Context, p *platform.Platform, user string) ([]time.Time, error) {
	parts := make([]string, len(activityDoctypes))
	for i, t := range activityDoctypes {
		parts[i] = "SELECT creation::date AS d FROM " + store.QI(t) + " WHERE member = $1"
	}
	rs, err := p.Model.DB(ctx).Query(ctx, "SELECT DISTINCT d FROM ("+strings.Join(parts, " UNION ALL ")+") x ORDER BY d", user)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []time.Time
	for rs.Next() {
		var d time.Time
		if err := rs.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, localDay(d))
	}
	return out, rs.Err()
}

func weekend(d time.Time) bool { return d.Weekday() == time.Saturday || d.Weekday() == time.Sunday }

// calculateStreaks ports calculate_streaks: weekday streaks, weekends skipped.
func calculateStreaks(dates []time.Time) (int, int) {
	streak, longest := 0, 0
	var prev time.Time
	for _, d := range dates {
		if weekend(d) {
			continue
		}
		if prev.IsZero() {
			streak = 1
		} else {
			expected := prev.AddDate(0, 0, 1)
			for weekend(expected) {
				expected = expected.AddDate(0, 0, 1)
			}
			if d.Equal(expected) {
				streak++
			} else {
				streak = 1
			}
		}
		longest = max(longest, streak)
		prev = d
	}
	return streak, longest
}

// currentStreak ports calculate_current_streak.
func currentStreak(dates []time.Time, streak int, now time.Time) int {
	if len(dates) == 0 {
		return 0
	}
	last := dates[len(dates)-1]
	ref := now
	for weekend(ref) {
		ref = ref.AddDate(0, 0, -1)
	}
	if last.Equal(ref) || last.Equal(ref.AddDate(0, 0, -1)) {
		return streak
	}
	return 0
}

func heatmapData(c *echo.Context, p *platform.Platform, a compat.Args) (any, error) {
	ctx := common.Ctx(c)
	q := p.Model.DB(ctx)
	user := userOf(ctx)
	if !common.UserHasRole(ctx, q, user, common.RoleInstructor) && !common.UserHasRole(ctx, q, user, common.RoleModerator) &&
		!common.UserHasRole(ctx, q, user, common.RoleEvaluator) {
		return nil, compat.Permission("You do not have permission to access heatmap data.")
	}
	member := a.String("member")
	baseDays := a.Int("base_days", 200)
	now := today()
	start, numberOfDays := heatmapRange(now, baseDays)
	counts := map[string]int{}
	for i := 0; i <= numberOfDays; i++ {
		counts[start.AddDate(0, 0, i).Format("2006-01-02")] = 0
	}
	for _, sqlStr := range []string{
		`SELECT creation::date FROM lms_course_progress WHERE member = $1 AND creation >= $2 AND status = 'Complete'`,
		`SELECT creation::date FROM lms_quiz_submission WHERE member = $1 AND creation >= $2`,
		`SELECT creation::date FROM lms_assignment_submission WHERE member = $1 AND creation >= $2`,
	} {
		rs, err := q.Query(ctx, sqlStr, member, start)
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			var d time.Time
			if err := rs.Scan(&d); err != nil {
				rs.Close()
				return nil, err
			}
			if k := d.Format("2006-01-02"); hasKey(counts, k) {
				counts[k]++
			}
		}
		rs.Close()
	}
	return heatmapResult(start, numberOfDays, counts), nil
}

// heatmapRange ports calculate_date_ranges: the grid starts on a Sunday and ends on a Saturday.
func heatmapRange(now time.Time, baseDays int) (time.Time, int) {
	paddingEnd := 6 - int(now.Weekday())
	base := now.AddDate(0, 0, -baseDays)
	dob := int(base.Weekday())
	return base.AddDate(0, 0, -dob), baseDays + dob + paddingEnd
}

// heatmapResult ports prepare_heatmap_data.
func heatmapResult(start time.Time, numberOfDays int, counts map[string]int) map[string]any {
	days := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	data := map[string][]map[string]any{}
	for _, d := range days {
		data[d] = []map[string]any{}
	}
	weeks := (numberOfDays + 6) / 7
	labels := make([]string, max(weeks, 0))
	keys := make([]string, 0, len(counts))
	total := 0
	for k, n := range counts {
		keys = append(keys, k)
		total += n
	}
	slices.Sort(keys)
	lastMonth := ""
	for _, k := range keys {
		d, _ := time.ParseInLocation("2006-01-02", k, start.Location())
		n := counts[k]
		col := int(d.Sub(start).Hours()+12) / 24 / 7
		if col < 0 || col >= weeks {
			continue
		}
		data[d.Format("Mon")] = append(data[d.Format("Mon")], map[string]any{
			"date": k, "count": n, "label": fmt.Sprintf("%d activities on %s", n, d.Format("02 Jan")),
		})
		if m := d.Format("Jan"); m != lastMonth {
			labels[col] = m
			lastMonth = m
		}
	}
	formatted := make([]map[string]any, 0, len(days))
	for _, d := range days {
		formatted = append(formatted, map[string]any{"name": d, "data": data[d]})
	}
	return map[string]any{"heatmap_data": formatted, "labels": labels, "total_activities": total, "weeks": weeks}
}

func hasKey(m map[string]int, k string) bool { _, ok := m[k]; return ok }

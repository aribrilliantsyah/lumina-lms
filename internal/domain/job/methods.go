package job

import (
	"context"
	"html"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	methodReport          = "lms.job.doctype.job_opportunity.job_opportunity.report"
	methodApplicationUser = "lms.lms.api.get_application_users"
	methodJobDetails      = "lms.lms.api.get_job_details"
	methodJobs            = "lms.lms.api.get_job_opportunities"
	methodJobsCount       = "lms.lms.api.get_job_opportunities_count"
)

var (
	allowedFilters   = map[string]bool{"status": true, "type": true, "work_mode": true, "country": true}
	allowedOrFilters = map[string]bool{"job_title": true, "company_name": true, "location": true}
	listFields       = []string{"job_title", "location", "country", "type", "work_mode", "company_name",
		"company_logo", "name", "creation", "description"}
	detailFields = []string{"job_title", "location", "country", "type", "work_mode", "company_name",
		"company_logo", "company_website", "name", "creation", "description", "owner"}
)

func registerMethods(p *platform.Platform) {
	r := p.Methods
	r.AddGuest(methodJobDetails, func(c *echo.Context, a compat.Args) (any, error) {
		return jobDetails(c.Request().Context(), p, a)
	})
	r.AddGuest(methodJobs, func(c *echo.Context, a compat.Args) (any, error) {
		return jobOpportunities(c.Request().Context(), p, a)
	})
	r.AddGuest(methodJobsCount, func(c *echo.Context, a compat.Args) (any, error) {
		return jobOpportunitiesCount(c.Request().Context(), p, a)
	})
	r.Add(methodApplicationUser, func(c *echo.Context, a compat.Args) (any, error) {
		return applicationUsers(c.Request().Context(), p, a)
	})
	limiter := newRateLimiter(5, time.Hour)
	r.Add(methodReport, func(c *echo.Context, a compat.Args) (any, error) {
		// frappe.rate_limit(key="job"): one window per client IP and job.
		if !limiter.allow(c.RealIP() + ":" + a.String("job")) {
			return nil, &compat.Error{ExcType: "RateLimitExceededError", Status: 417,
				Messages: []string{"You hit the rate limit because of too many requests. Please try after sometime."}}
		}
		return nil, report(c.Request().Context(), p, a.String("job"), a.String("reason"))
	})
}

// jobDetails ports api.get_job_details.
func jobDetails(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	job, ok := a.Raw("job").(string)
	if !ok {
		return nil, compat.Validation("Job must be a string.")
	}
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: DocJob, Fields: detailFields,
		Filters: store.Eq(map[string]any{"name": job}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	d := rows[0]
	n, err := countApplications(ctx, p, job)
	if err != nil {
		return nil, err
	}
	d["applicants"] = n
	return d, nil
}

func countApplications(ctx context.Context, p *platform.Platform, job string) (int64, error) {
	return p.Store.Count(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: DocApplication,
		Filters: store.Eq(map[string]any{"job": job})})
}

// sanitizeFilters ports api.sanitize_job_filters.
func sanitizeFilters(ctx context.Context, p *platform.Platform, a compat.Args) (filters, orFilters []store.Filter, err error) {
	dt, err := p.Store.Meta(DocJob)
	if err != nil {
		return nil, nil, err
	}
	pick := func(key string, allowed map[string]bool) (map[string]any, error) {
		raw := map[string]any{}
		if a.Has(key) {
			if err := a.JSON(key, &raw); err != nil {
				return nil, compat.Validation("Invalid %s", key)
			}
		}
		out := map[string]any{}
		for k, v := range raw {
			if allowed[k] {
				out[k] = v
			}
		}
		return out, nil
	}
	f, err := pick("filters", allowedFilters)
	if err != nil {
		return nil, nil, err
	}
	of, err := pick("or_filters", allowedOrFilters)
	if err != nil {
		return nil, nil, err
	}
	if status, _ := f["status"].(string); status == "Closed" && !actor.From(ctx).HasRole("Moderator") {
		f["owner"] = actor.From(ctx).User
	}
	if filters, err = store.ParseFilters(dt, f); err != nil {
		return nil, nil, err
	}
	if orFilters, err = store.ParseFilters(dt, of); err != nil {
		return nil, nil, err
	}
	return filters, orFilters, nil
}

// jobOpportunities ports api.get_job_opportunities.
func jobOpportunities(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	start, pageLength := a.Int("start", 0), a.Int("page_length", 40)
	if a.Has("limit_page_length") {
		pageLength = a.Int("limit_page_length", 0)
	}
	if a.Has("limit_start") {
		start = a.Int("limit_start", 0)
	}
	filters, orFilters, err := sanitizeFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	jobs, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: DocJob, Fields: listFields,
		Filters: filters, OrFilters: orFilters, Start: start, Limit: pageLength, OrderBy: "creation desc"})
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if d, ok := j["description"].(string); ok {
			j["description"] = stripHTMLTags(d)
		}
		n, err := countApplications(ctx, p, j.Name())
		if err != nil {
			return nil, err
		}
		j["applicants"] = n
	}
	return jobs, nil
}

// jobOpportunitiesCount ports api.get_job_opportunities_count. Python passes
// or_filters as the `debug` argument of frappe.db.count, so the search terms
// never narrow the count; that is kept here.
func jobOpportunitiesCount(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	filters, _, err := sanitizeFilters(ctx, p, a)
	if err != nil {
		return nil, err
	}
	return p.Store.Count(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: DocJob, Filters: filters})
}

// applicationUsers ports api.get_application_users: users whose applications
// the caller may read (permission-checked), with basic profile fields.
func applicationUsers(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	var names []any
	if err := a.JSON("user_names", &names); err != nil {
		return nil, compat.Validation("user_names must be a list")
	}
	if len(names) == 0 {
		return []any{}, nil
	}
	visible, err := p.Model.List(ctx, store.ListQuery{Doctype: DocApplication, Fields: []string{"user"},
		Filters: []store.Filter{{Field: "user", Op: "in", Value: names}}})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	users := []any{}
	for _, r := range visible {
		if u := r.Str("user"); !seen[u] {
			seen[u] = true
			users = append(users, u)
		}
	}
	if len(users) == 0 {
		return []any{}, nil
	}
	return p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "User",
		Fields:  []string{"name", "user_image", "full_name", "email"},
		Filters: []store.Filter{{Field: "name", Op: "in", Value: users}}})
}

var htmlTags = regexp.MustCompile(`<[^>]*>`)

// stripHTMLTags ports frappe.utils.strip_html_tags.
func stripHTMLTags(s string) string { return htmlTags.ReplaceAllString(s, "") }

// report ports job_opportunity.report: emails every System Manager.
func report(ctx context.Context, p *platform.Platform, job, reason string) error {
	q := p.Model.DB(ctx)
	managers, err := pluck(ctx, q, `SELECT u.name FROM "user" u JOIN has_role r ON r.parent = u.name
		WHERE r.parenttype = 'User' AND r.role = 'System Manager' AND u.user_type = 'System User'
		AND u.enabled = 1 AND u.name NOT IN ('Guest', 'Administrator') ORDER BY u.name`)
	if err != nil {
		return err
	}
	fullName, err := p.Store.Value(ctx, q, "User", actor.From(ctx).User, "full_name")
	if err != nil {
		return err
	}
	user := document.ToString(fullName)
	jobURL := siteURL(p, "/app/job-opportunity/"+job)
	link := `<a href="` + html.EscapeString(jobURL) + `">` + html.EscapeString(job) + `</a>`
	body, err := render("job_report", pongo2.Context{"job": job, "job_url": pongo2.AsSafeValue(link),
		"user": user, "reason": reason})
	if err != nil {
		return err
	}
	return p.Mail.Send(ctx, platform.Mail{To: managers,
		Subject: "User " + user + " has reported the job post " + job, HTML: body})
}

// siteURL ports frappe.utils.get_url for a path.
func siteURL(p *platform.Platform, path string) string {
	host := p.Cfg.SiteName
	if host == "" {
		return path
	}
	if strings.HasPrefix(host, "http") {
		return strings.TrimRight(host, "/") + path
	}
	return "https://" + host + path
}

// rateLimiter is a fixed-window counter per key (frappe.rate_limiter).
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string]*window
}

type window struct {
	start time.Time
	n     int
}

func newRateLimiter(limit int, d time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: d, hits: map[string]*window{}}
}

func (r *rateLimiter) allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for k, w := range r.hits {
		if now.Sub(w.start) >= r.window {
			delete(r.hits, k)
		}
	}
	w := r.hits[key]
	if w == nil {
		w = &window{start: now}
		r.hits[key] = w
	}
	w.n++
	return w.n <= r.limit
}

// Package site serves the public, server-rendered pages that sit in front of
// the SPA: the homepage (/), the course catalog (/catalog) and the Help
// Center (/docs). They are plain HTML (no JS needed), branded from Website
// Settings, and only ever show published content.
package site

import (
	"context"
	"embed"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/domain/evaluation"
	"lms/internal/files"
	"lms/internal/platform"
)

//go:embed templates/*.html
var templatesFS embed.FS

// DefaultAppName is shown until the site sets its own Brand Name.
const DefaultAppName = "Lumina"

var (
	tplOnce sync.Once
	tpl     *template.Template
)

func templates() *template.Template {
	tplOnce.Do(func() {
		tpl = template.Must(template.New("").Funcs(template.FuncMap{
			"year":  func() int { return time.Now().Year() },
			"price": formatPrice,
			"initial": func(s string) string {
				for _, r := range strings.TrimSpace(s) {
					return strings.ToUpper(string(r))
				}
				return "·"
			},
		}).ParseFS(templatesFS, "templates/*.html"))
	})
	return tpl
}

// Register adds no whitelisted methods; the site is pages only.
func Register(*platform.Platform, *files.Files) error { return nil }

// Mount adds the public routes.
func Mount(p *platform.Platform, e *echo.Echo, _ *files.Files) {
	e.GET("/", func(c *echo.Context) error { return home(c, p) })
	e.GET("/catalog", func(c *echo.Context) error { return catalog(c, p) })
	e.GET("/docs", func(c *echo.Context) error { return docsIndex(c, p) })
	e.GET("/docs/:slug", func(c *echo.Context) error { return docsArticle(c, p, c.Param("slug")) })
	e.GET("/docs/", func(c *echo.Context) error { return c.Redirect(http.StatusMovedPermanently, "/docs") })
	e.GET("/verify", func(c *echo.Context) error { return verify(c, p, c.QueryParam("number")) })
	e.GET("/verify/:number", func(c *echo.Context) error {
		// Numbers may contain "/"; an escaped one (%2F) arrives still encoded.
		n, err := url.PathUnescape(c.Param("number"))
		if err != nil {
			n = c.Param("number")
		}
		return verify(c, p, n)
	})
}

type verifyData struct {
	Brand  Brand
	Number string
	Result *evaluation.Verification
}

// verify is the public certificate check: a number in, published facts out.
func verify(c *echo.Context, p *platform.Platform, number string) error {
	ctx := model(c)
	d := verifyData{Brand: brand(ctx, p), Number: strings.TrimSpace(number)}
	if d.Number != "" {
		res, err := evaluation.VerifyCertificate(ctx, p, d.Number)
		if err != nil {
			return err
		}
		d.Result = res
	}
	return render(c, http.StatusOK, "verify.html", d)
}

// Brand is what every public page shows in its header and footer.
type Brand struct {
	Name, Logo, Favicon, LMSPath, Footer string
	ContactEmail, ContactURL             string
	LoggedIn, SignupDisabled             bool
}

func brand(ctx context.Context, p *platform.Platform) Brand {
	q := p.Model.DB(ctx)
	ws, _ := p.Store.GetSingle(ctx, q, "Website Settings")
	ls, _ := p.Store.GetSingle(ctx, q, "LMS Settings")
	b := Brand{
		Name:           ws.Str("app_name"),
		Logo:           firstNonEmpty(ws.Str("banner_image"), ws.Str("app_logo")),
		Favicon:        firstNonEmpty(ws.Str("favicon"), "/assets/lms/frontend/favicon.png"),
		LMSPath:        common.LMSRoute(p, ""),
		Footer:         ls.Str("home_footer_text"),
		ContactEmail:   ls.Str("contact_us_email"),
		ContactURL:     safeHref(ls.Str("contact_us_url")),
		LoggedIn:       !actor.From(ctx).IsGuest(),
		SignupDisabled: ws.Bool("disable_signup") || ls.Bool("disable_signup"),
	}
	if b.Name == "" {
		b.Name = DefaultAppName
	}
	return b
}

func render(c *echo.Context, status int, name string, data any) error {
	var sb strings.Builder
	if err := templates().ExecuteTemplate(&sb, name, data); err != nil {
		return err
	}
	c.Response().Header().Set("Cache-Control", "no-cache")
	return c.HTML(status, sb.String())
}

// ---- homepage + catalog ----

// Course is one card.
type Course struct {
	Name, Title, Intro, Image, Gradient, Category, Price, URL string
	Lessons, Students                                         int64
	Instructors                                               []string
	Upcoming, Featured                                        bool
}

// Batch is one upcoming batch row.
type Batch struct {
	Title, Intro, URL, Dates, Price string
	SeatsLeft                       int64
	HasSeats                        bool
}

// Program is one learning path.
type Program struct {
	Title, URL string
	Courses    int64
}

type homeData struct {
	Brand      Brand
	Headline   string
	Sub        string
	Hero       string
	CTA        string
	About      template.HTML
	Featured   []Course
	Courses    []Course
	Batches    []Batch
	Programs   []Program
	Categories []string
	Stats      struct{ Courses, Students, Instructors int64 }
}

func home(c *echo.Context, p *platform.Platform) error {
	ctx := model(c)
	q := p.Model.DB(ctx)
	ls, _ := p.Store.GetSingle(ctx, q, "LMS Settings")
	if v, ok := ls["enable_homepage"]; ok && v != nil && !compat.Truthy(v) {
		return c.Redirect(http.StatusFound, common.LMSRoute(p, ""))
	}
	d := homeData{Brand: brand(ctx, p)}
	d.Headline = firstNonEmpty(ls.Str("home_headline"), "Learn new skills with "+d.Brand.Name)
	d.Sub = firstNonEmpty(ls.Str("home_subheadline"),
		"Courses, live batches and certificates, taught by people who do the work.")
	d.Hero = ls.Str("home_hero_image")
	d.CTA = firstNonEmpty(ls.Str("home_cta_label"), "Browse courses")
	d.About = sanitize(ls.Str("home_about"))

	all, err := courses(ctx, p, "", "", 0)
	if err != nil {
		return err
	}
	for _, co := range all {
		if co.Featured && len(d.Featured) < 3 {
			d.Featured = append(d.Featured, co)
		}
	}
	if len(all) > 6 {
		d.Courses = all[:6]
	} else {
		d.Courses = all
	}
	if !optOut(ls, "home_show_batches") {
		d.Batches, _ = upcomingBatches(ctx, p, 4)
	}
	if !optOut(ls, "home_show_programs") {
		d.Programs, _ = programs(ctx, p, 6)
	}
	d.Categories = categories(all)
	_ = q.QueryRow(ctx, `SELECT count(*) FROM lms_course WHERE published = 1`).Scan(&d.Stats.Courses)
	_ = q.QueryRow(ctx, `SELECT count(DISTINCT member) FROM lms_enrollment`).Scan(&d.Stats.Students)
	_ = q.QueryRow(ctx, `SELECT count(DISTINCT ci.instructor) FROM course_instructor ci
		JOIN lms_course c ON c.name = ci.parent WHERE ci.parenttype = 'LMS Course' AND c.published = 1`).Scan(&d.Stats.Instructors)
	return render(c, http.StatusOK, "home.html", d)
}

type catalogData struct {
	Brand      Brand
	Courses    []Course
	Categories []string
	Category   string
	Search     string
	Total      int
}

func catalog(c *echo.Context, p *platform.Platform) error {
	ctx := model(c)
	cat := strings.TrimSpace(c.QueryParam("category"))
	search := strings.TrimSpace(c.QueryParam("q"))
	list, err := courses(ctx, p, cat, search, 0)
	if err != nil {
		return err
	}
	everything, err := courses(ctx, p, "", "", 0)
	if err != nil {
		return err
	}
	return render(c, http.StatusOK, "catalog.html", catalogData{Brand: brand(ctx, p), Courses: list,
		Categories: categories(everything), Category: cat, Search: search, Total: len(list)})
}

// courses lists published courses, featured first, newest next. Upcoming
// courses are listed (they are published) and flagged.
func courses(ctx context.Context, p *platform.Platform, category, search string, limit int) ([]Course, error) {
	q := p.Model.DB(ctx)
	sql := `SELECT c.name, coalesce(c.title,''), coalesce(c.short_introduction,''), coalesce(c.image,''),
		coalesce(c.card_gradient,''), coalesce(c.category,''), c.paid_course, coalesce(c.course_price,0)::float8,
		coalesce(c.currency,''), coalesce(c.lessons,0), coalesce(c.enrollments,0), c.upcoming, c.featured
		FROM lms_course c WHERE c.published = 1`
	args := []any{}
	if category != "" {
		args = append(args, category)
		sql += ` AND c.category = $1`
	}
	if search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		sql += ` AND (c.title ILIKE $` + itoa(n) + ` OR c.short_introduction ILIKE $` + itoa(n) + ` OR c.tags ILIKE $` + itoa(n) + `)`
	}
	sql += ` ORDER BY c.featured DESC, coalesce(c.published_on, c.creation::date) DESC, c.creation DESC`
	if limit > 0 {
		sql += ` LIMIT ` + itoa(limit)
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	var out []Course
	for rows.Next() {
		var co Course
		var paid int
		var upcoming, featured int
		var amount float64
		var currency string
		if err := rows.Scan(&co.Name, &co.Title, &co.Intro, &co.Image, &co.Gradient, &co.Category, &paid, &amount,
			&currency, &co.Lessons, &co.Students, &upcoming, &featured); err != nil {
			rows.Close()
			return nil, err
		}
		co.Upcoming, co.Featured = upcoming == 1, featured == 1
		if paid == 1 && amount > 0 {
			co.Price = formatPrice(amount, currency)
		}
		co.Gradient = gradient(co.Gradient)
		co.URL = common.LMSRoute(p, "courses/"+co.Name)
		out = append(out, co)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	names := make([]string, len(out))
	for i, co := range out {
		names[i] = co.Name
	}
	inst := instructors(ctx, p, names)
	for i := range out {
		out[i].Instructors = inst[out[i].Name]
	}
	return out, nil
}

func instructors(ctx context.Context, p *platform.Platform, courses []string) map[string][]string {
	out := map[string][]string{}
	if len(courses) == 0 {
		return out
	}
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT ci.parent, coalesce(nullif(u.full_name,''), ci.instructor)
		FROM course_instructor ci LEFT JOIN "user" u ON u.name = ci.instructor
		WHERE ci.parenttype = 'LMS Course' AND ci.parent = ANY($1) ORDER BY ci.idx`, courses)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c, n string
		if rows.Scan(&c, &n) == nil {
			out[c] = append(out[c], n)
		}
	}
	return out
}

func upcomingBatches(ctx context.Context, p *platform.Platform, limit int) ([]Batch, error) {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT b.name, coalesce(b.title,''), coalesce(b.description,''),
		b.start_date, b.end_date, coalesce(b.seat_count,0), b.paid_batch, coalesce(b.amount,0)::float8, coalesce(b.currency,''),
		(SELECT count(*) FROM lms_batch_enrollment e WHERE e.batch = b.name)
		FROM lms_batch b WHERE b.published = 1 AND (b.start_date IS NULL OR b.start_date >= current_date)
		ORDER BY b.start_date NULLS LAST LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Batch
	for rows.Next() {
		var b Batch
		var name string
		var start, end *time.Time
		var seats, enrolled int64
		var paid int
		var amount float64
		var currency string
		if err := rows.Scan(&name, &b.Title, &b.Intro, &start, &end, &seats, &paid, &amount, &currency, &enrolled); err != nil {
			return nil, err
		}
		b.URL = common.LMSRoute(p, "batches/details/"+name)
		b.Dates = dateRange(start, end)
		if seats > 0 {
			b.HasSeats = true
			b.SeatsLeft = max(seats-enrolled, 0)
		}
		if paid == 1 && amount > 0 {
			b.Price = formatPrice(amount, currency)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func programs(ctx context.Context, p *platform.Platform, limit int) ([]Program, error) {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT pr.name, coalesce(pr.title, pr.name),
		(SELECT count(*) FROM lms_program_course pc WHERE pc.parent = pr.name)
		FROM lms_program pr WHERE pr.published = 1 ORDER BY pr.creation DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Program
	for rows.Next() {
		var pr Program
		var name string
		if err := rows.Scan(&name, &pr.Title, &pr.Courses); err != nil {
			return nil, err
		}
		pr.URL = common.LMSRoute(p, "programs")
		out = append(out, pr)
	}
	return out, rows.Err()
}

func categories(list []Course) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range list {
		if c.Category != "" && !seen[c.Category] {
			seen[c.Category] = true
			out = append(out, c.Category)
		}
	}
	return out
}

// ---- helpers ----

// model returns a request context that may read published content as the
// visitor; public pages never depend on guest-access settings because they
// show catalogue data only (title, intro, price), never lesson content.
func model(c *echo.Context) context.Context { return common.Ctx(c) }

func optOut(ls document.Doc, field string) bool {
	v, ok := ls[field]
	return ok && v != nil && !compat.Truthy(v)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// safeHref allows only http(s) and mailto links and site-relative paths.
func safeHref(u string) string {
	u = strings.TrimSpace(u)
	l := strings.ToLower(u)
	switch {
	case u == "":
		return ""
	case strings.HasPrefix(l, "https://"), strings.HasPrefix(l, "http://"), strings.HasPrefix(l, "mailto:"):
		return u
	case strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"):
		return u
	}
	return ""
}

var gradients = map[string]string{
	"red": "#b91c1c,#7f1d1d", "blue": "#1d4ed8,#1e3a8a", "green": "#15803d,#14532d", "amber": "#b45309,#78350f",
	"cyan": "#0e7490,#164e63", "orange": "#c2410c,#7c2d12", "pink": "#be185d,#831843", "purple": "#7e22ce,#581c87",
	"teal": "#0f766e,#134e4a", "violet": "#6d28d9,#4c1d95", "yellow": "#a16207,#713f12", "gray": "#4b5563,#1f2937",
}

func gradient(name string) string {
	if g, ok := gradients[strings.ToLower(name)]; ok {
		return g
	}
	return gradients["blue"]
}

var currencySymbols = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "INR": "₹", "IDR": "Rp ", "JPY": "¥", "SGD": "S$", "MYR": "RM "}

func formatPrice(amount float64, currency string) string {
	sym, ok := currencySymbols[strings.ToUpper(currency)]
	whole := amount == float64(int64(amount))
	var num string
	if whole {
		num = groupThousands(itoa(int(amount)))
	} else {
		cents := int64(amount*100+0.5) % 100
		num = groupThousands(itoa(int(amount))) + "." + pad2(cents)
	}
	if ok {
		return sym + num
	}
	if currency == "" {
		return num
	}
	return num + " " + strings.ToUpper(currency)
}

func groupThousands(s string) string {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + itoa(int(n))
	}
	return itoa(int(n))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func dateRange(start, end *time.Time) string {
	switch {
	case start == nil:
		return "Dates to be announced"
	case end == nil || end.Equal(*start):
		return start.Format("2 Jan 2006")
	case start.Year() == end.Year():
		return start.Format("2 Jan") + " – " + end.Format("2 Jan 2006")
	}
	return start.Format("2 Jan 2006") + " – " + end.Format("2 Jan 2006")
}

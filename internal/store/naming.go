package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/schema"
)

var fieldRef = regexp.MustCompile(`\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)
var hashRef = regexp.MustCompile(`\{(#+)\}`)

// NewName assigns a name per the doctype's autoname rule.
func (s *Store) NewName(ctx context.Context, q DB, dt *schema.DocType, d document.Doc) (string, error) {
	auto := strings.TrimSpace(dt.Autoname)
	explicit := strings.TrimSpace(d.Str("name"))
	switch {
	case auto == "" || auto == "prompt" || auto == "Prompt":
		if explicit != "" {
			return explicit, nil
		}
		return RandomHash(10), nil
	case auto == "hash":
		if explicit != "" && d.Bool("__allow_name") {
			return explicit, nil
		}
		return RandomHash(10), nil
	case auto == "autoincrement":
		var n int64
		if err := q.QueryRow(ctx, fmt.Sprintf("SELECT nextval('%s')", dt.Table()+"_name_seq")).Scan(&n); err != nil {
			return "", err
		}
		return fmt.Sprint(n), nil
	case strings.HasPrefix(auto, "field:"):
		f := strings.TrimSpace(strings.TrimPrefix(auto, "field:"))
		v := strings.TrimSpace(d.Str(f))
		if v == "" {
			if explicit != "" {
				return explicit, nil
			}
			fld, _ := dt.Field(f)
			label := fld.Label
			if label == "" {
				label = f
			}
			return "", compat.Mandatory("%s: %s is mandatory", dt.Name, label)
		}
		return v, nil
	case strings.HasPrefix(auto, "format:"):
		return s.formatName(ctx, q, strings.TrimSpace(strings.TrimPrefix(auto, "format:")), d)
	}
	if explicit != "" {
		return explicit, nil
	}
	return RandomHash(10), nil
}

func (s *Store) formatName(ctx context.Context, q DB, pattern string, d document.Doc) (string, error) {
	now := s.Now()
	out := pattern
	out = strings.ReplaceAll(out, "{YYYY}", now.Format("2006"))
	out = strings.ReplaceAll(out, "{YY}", now.Format("06"))
	out = strings.ReplaceAll(out, "{MM}", now.Format("01"))
	out = strings.ReplaceAll(out, "{DD}", now.Format("02"))
	out = fieldRef.ReplaceAllStringFunc(out, func(m string) string {
		return d.Str(m[1 : len(m)-1])
	})
	loc := hashRef.FindStringIndex(out)
	if loc == nil {
		return out, nil
	}
	width := loc[1] - loc[0] - 2
	prefix := out[:loc[0]]
	n, err := NextSeries(ctx, q, prefix)
	if err != nil {
		return "", err
	}
	return prefix + fmt.Sprintf("%0*d", width, n) + out[loc[1]:], nil
}

// NextSeries increments and returns the counter for prefix.
func NextSeries(ctx context.Context, q DB, prefix string) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `INSERT INTO series(name, current) VALUES ($1, 1)
		ON CONFLICT (name) DO UPDATE SET current = series.current + 1 RETURNING current`, prefix).Scan(&n)
	return n, err
}

var slugStrip = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify mirrors python-slugify's basic behaviour for names.
func Slugify(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = slugStrip.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// UniqueSlug returns a slug of title not already used as a name in doctype.
func (s *Store) UniqueSlug(ctx context.Context, q DB, doctype, title string) (string, error) {
	dt, err := s.Meta(doctype)
	if err != nil {
		return "", err
	}
	base := Slugify(title)
	if base == "" {
		base = RandomHash(6)
	}
	cand := base
	for i := 1; ; i++ {
		var one int
		err := q.QueryRow(ctx, fmt.Sprintf("SELECT 1 FROM %s WHERE name = $1", qi(dt.Table())), cand).Scan(&one)
		if err != nil {
			return cand, nil
		}
		cand = fmt.Sprintf("%s-%d", base, i)
	}
}

var _ = time.Now

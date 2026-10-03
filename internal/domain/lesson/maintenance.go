package lesson

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/microcosm-cc/bluemonday"

	"lms/internal/actor"
	"lms/internal/model"
	"lms/internal/platform"
)

const (
	untitledLessonTitle = "Untitled lesson"
	renameBatchLimit    = 500
)

// renameSettledUntitledLessons ports course_lesson.rename_settled_untitled_lessons:
// "NNNN Untitled lesson" docnames untouched for a day take their real title.
// Only the English placeholder exists here (no translation catalogue).
func renameSettledUntitledLessons(ctx context.Context, p *platform.Platform) error {
	ctx = model.Sudo(actor.With(ctx, actor.System))
	rows, err := queryMaps(ctx, p.Pool, `SELECT name, title FROM course_lesson
		WHERE name LIKE $1 AND modified < $2 ORDER BY modified ASC LIMIT $3`,
		"% "+untitledLessonTitle, time.Now().Add(-24*time.Hour), renameBatchLimit)
	if err != nil {
		return err
	}
	for _, r := range rows {
		prefix, rest, _ := strings.Cut(r.Name(), " ")
		if rest != untitledLessonTitle {
			continue
		}
		title := strings.TrimSpace(r.Str("title"))
		if title == "" || title == untitledLessonTitle {
			continue
		}
		newName := prefix + " " + title
		if runes := []rune(newName); len(runes) > 140 {
			newName = string(runes[:140])
		}
		if newName == r.Name() {
			continue
		}
		if err := p.Model.Rename(ctx, "Course Lesson", r.Name(), newName); err != nil {
			slog.Warn("Failed to rename settled untitled lesson", "lesson", r.Name(), "err", err)
		}
	}
	if len(rows) == renameBatchLimit {
		slog.Info("rename_settled_untitled_lessons hit the per-run cap; remaining lessons handled next run")
	}
	return nil
}

// sanitizeRichText ports html_sanitizer.sanitize_rich_text: the HTML allowlist,
// with form controls stripped but the text they wrapped kept.
func sanitizeRichText(v string) string {
	if !strings.Contains(v, "<") {
		return v
	}
	return richPolicy.Sanitize(v)
}

// richPolicy is htmlPolicy minus formControlTags; bluemonday drops a disallowed
// element and keeps its text content.
var richPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowStyling()
	p.AllowAttrs("style").Globally()
	p.AllowAttrs("target").OnElements("a")
	return p
}()

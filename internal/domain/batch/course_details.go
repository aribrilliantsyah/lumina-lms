package batch

import (
	"context"
	"encoding/json"
	"fmt"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/platform"
	"lms/internal/store"
)

// Private port of utils.get_course_details (owned by the course area).

var courseFields = []string{"name", "title", "tags", "image", "video_link", "card_gradient", "short_introduction",
	"description", "published", "upcoming", "featured", "disable_self_learning", "published_on", "category", "status",
	"paid_course", "paid_certificate", "course_price", "currency", "amount_usd", "enable_certification", "lessons",
	"enrollments", "rating"}

// membershipDoc ports utils.get_membership; nil when not enrolled (Python False).
func membershipDoc(ctx context.Context, p *platform.Platform, course, member string) document.Doc {
	rows, err := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: "LMS Enrollment",
		Fields:  []string{"name", "current_lesson", "progress", "member", "course", "purchased_certificate", "certificate"},
		Filters: store.Eq(map[string]any{"member": member, "course": course}), OrderBy: "creation asc", Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rows[0]
}

// courseDetails returns the course card; an empty map means {}.
func courseDetails(ctx context.Context, p *platform.Platform, course string) (document.Doc, error) {
	if !guestAllowed(ctx, p) {
		return document.Doc{}, nil
	}
	q := p.Model.DB(ctx)
	user := actor.From(ctx).User
	membership := membershipDoc(ctx, p, course, user)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "LMS Course", Fields: courseFields,
		Filters: store.Eq(map[string]any{"name": course}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return document.Doc{}, nil
	}
	d := rows[0]
	if !d.Bool("published") && !access.CanModifyCourse(ctx, q, course, user) && membership == nil {
		return document.Doc{}, nil
	}
	d["instructors"] = getInstructors(ctx, p, "LMS Course", course)
	if membership != nil {
		d["membership"] = membership
	} else {
		d["membership"] = false
	}
	var reviews int64
	_ = q.QueryRow(ctx, `SELECT count(*) FROM lms_course_review WHERE course = $1`, course).Scan(&reviews)
	d["rating_count"] = reviews
	d["quiz_count"] = quizCount(ctx, p, course)
	if d.Bool("paid_course") || d.Bool("paid_certificate") {
		d["price"] = fmtMoney(ctx, p, d.Float("course_price"), d.Str("currency"))
	}
	if actor.From(ctx).IsGuest() {
		d["is_instructor"] = false
	}
	if membership != nil && membership.Str("current_lesson") != "" {
		_, resume := access.LessonGate(ctx, q, course, user)
		if resume == "" {
			resume = membership.Str("current_lesson")
		}
		d["current_lesson"] = lessonIndex(ctx, p, resume)
	}
	return d, nil
}

// quizCount ports utils.get_course_content_stats.
func quizCount(ctx context.Context, p *platform.Platform, course string) int {
	rows, err := p.Model.DB(ctx).Query(ctx, `SELECT coalesce(l.content, '') FROM chapter_reference cr
		JOIN lesson_reference lr ON lr.parent = cr.chapter JOIN course_lesson l ON l.name = lr.lesson
		WHERE cr.parent = $1`, course)
	if err != nil {
		return 0
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var content string
		if rows.Scan(&content) != nil {
			continue
		}
		var data struct {
			Blocks []struct {
				Type string `json:"type"`
			} `json:"blocks"`
		}
		if json.Unmarshal([]byte(content), &data) != nil {
			continue
		}
		for _, b := range data.Blocks {
			if b.Type == "quiz" {
				n++
			}
		}
	}
	return n
}

// lessonIndex ports utils.get_lesson_index ("chapter-lesson").
func lessonIndex(ctx context.Context, p *platform.Platform, lesson string) string {
	var lidx, cidx int64
	var chapter string
	q := p.Model.DB(ctx)
	if q.QueryRow(ctx, `SELECT idx, parent FROM lesson_reference WHERE lesson = $1 ORDER BY creation LIMIT 1`, lesson).Scan(&lidx, &chapter) != nil {
		return "1-1"
	}
	if q.QueryRow(ctx, `SELECT idx FROM chapter_reference WHERE chapter = $1 ORDER BY creation LIMIT 1`, chapter).Scan(&cidx) != nil {
		return "1-1"
	}
	return fmt.Sprintf("%d-%d", cidx, lidx)
}

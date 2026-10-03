package course

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/schema"
	"lms/internal/store"
)

func registerWrites(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.delete_course", func(c *echo.Context, a compat.Args) (any, error) {
		return nil, deleteCourse(common.Ctx(c), p, a.String("course"))
	})
}

// deleteCourse ports api.delete_course.
func deleteCourse(ctx context.Context, p *platform.Platform, course string) error {
	if !access.CanModifyCourse(ctx, db(ctx, p), course, actor.From(ctx).User) {
		return compat.Permission("You do not have permission to delete this course.")
	}
	return p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		del := func(doctype, field string) error {
			t := schema.TableName(doctype)
			if !tableExists(ctx, tx, t) {
				return nil
			}
			_, err := tx.Exec(ctx, `DELETE FROM `+store.QI(t)+` WHERE `+store.QI(field)+` = $1`, course)
			return err
		}
		for _, dt := range []string{"LMS Enrollment", "LMS Course Progress", "LMS Video Watch Duration", "LMS Certificate",
			"LMS Certificate Request", "LMS Certificate Evaluation", "LMS Course Interest", "LMS Course Mentor Mapping",
			"Batch Course", "LMS Course Review", "Related Courses", "LMS Program Course"} {
			if err := del(dt, "course"); err != nil {
				return err
			}
		}
		// Preserve authored assessments and graded work: unlink rather than delete.
		for _, u := range []struct {
			doctype     string
			clearLesson bool
		}{{"LMS Quiz", true}, {"LMS Quiz Submission", false}, {"LMS Assignment Submission", true}, {"LMS Assignment", false}} {
			t := schema.TableName(u.doctype)
			if !tableExists(ctx, tx, t) {
				continue
			}
			set := "course = NULL"
			if u.clearLesson {
				set += ", lesson = NULL"
			}
			if _, err := tx.Exec(ctx, `UPDATE `+store.QI(t)+` SET `+set+` WHERE course = $1`, course); err != nil {
				return err
			}
		}
		chapters, err := pluck(ctx, tx, `SELECT name FROM course_chapter WHERE course = $1`, course)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chapter_reference WHERE parent = $1`, course); err != nil {
			return err
		}
		sudo := model.Sudo(ctx)
		for _, ch := range chapters {
			lessons, err := pluck(ctx, tx, `SELECT name FROM course_lesson WHERE chapter = $1`, ch)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM lesson_reference WHERE parent = $1`, ch); err != nil {
				return err
			}
			for _, l := range lessons {
				if tableExists(ctx, tx, "discussion_topic") {
					topics, err := pluck(ctx, tx, `SELECT name FROM discussion_topic WHERE reference_doctype = 'Course Lesson' AND reference_docname = $1`, l)
					if err != nil {
						return err
					}
					for _, t := range topics {
						if _, err := tx.Exec(ctx, `DELETE FROM discussion_reply WHERE topic = $1`, t); err != nil {
							return err
						}
						if _, err := tx.Exec(ctx, `DELETE FROM discussion_topic WHERE name = $1`, t); err != nil {
							return err
						}
					}
				}
				if err := p.Model.Delete(sudo, "Course Lesson", l); err != nil {
					return err
				}
			}
		}
		for _, ch := range chapters {
			if err := p.Model.Delete(sudo, "Course Chapter", ch); err != nil {
				return err
			}
		}
		return p.Model.Delete(sudo, "LMS Course", course)
	})
}

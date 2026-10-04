// Package all lists every LMS area. Only cmd/lms (and full-app tests) import it.
package all

import (
	"lms/internal/domain"
	"lms/internal/domain/admin"
	"lms/internal/domain/assessment"
	"lms/internal/domain/batch"
	"lms/internal/domain/community"
	"lms/internal/domain/course"
	"lms/internal/domain/evaluation"
	"lms/internal/domain/job"
	"lms/internal/domain/lesson"
	"lms/internal/domain/payment"
	"lms/internal/domain/site"
	"lms/internal/extapi"
	"lms/internal/setup"
)

// Areas returns every area in registration order (shell is added by app).
func Areas() []domain.Area {
	return []domain.Area{
		{Name: "course", Register: course.Register, Mount: course.Mount},
		{Name: "lesson", Register: lesson.Register, Mount: lesson.Mount},
		{Name: "assessment", Register: assessment.Register, Mount: assessment.Mount},
		{Name: "batch", Register: batch.Register, Mount: batch.Mount},
		{Name: "evaluation", Register: evaluation.Register, Mount: evaluation.Mount},
		{Name: "community", Register: community.Register, Mount: community.Mount},
		{Name: "admin", Register: admin.Register, Mount: admin.Mount},
		{Name: "payment", Register: payment.Register, Mount: payment.Mount},
		{Name: "job", Register: job.Register, Mount: job.Mount},
		{Name: "site", Register: site.Register, Mount: site.Mount},
		{Name: "setup", Register: setup.Register, Mount: setup.Mount},
		{Name: "extapi", Register: extapi.Register, Mount: extapi.Mount},
	}
}

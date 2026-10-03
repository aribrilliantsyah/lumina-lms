package job

import (
	"context"
	"time"

	"lms/internal/platform"
)

func registerJobs(p *platform.Platform) {
	if p.Periodic == nil {
		return
	}
	p.Periodic("job_opportunity.update_job_openings", "@daily", func(ctx context.Context) error {
		return updateJobOpenings(ctx, p, time.Now())
	})
}

// updateJobOpenings ports job_opportunity.update_job_openings: open jobs
// created three or more months ago are closed (db.set_value: no hooks).
func updateJobOpenings(ctx context.Context, p *platform.Platform, now time.Time) error {
	y, m, d := now.Date()
	cutoff := time.Date(y, m, d, 0, 0, 0, 0, now.Location()).AddDate(0, -3, 0)
	_, err := p.Model.DB(ctx).Exec(ctx, `UPDATE job_opportunity SET status = 'Closed'
		WHERE status = 'Open' AND creation <= $1`, cutoff)
	return err
}

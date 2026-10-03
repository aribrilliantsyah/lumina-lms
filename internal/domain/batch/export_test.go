package batch

import (
	"context"

	"lms/internal/platform"
)

// Test hooks for the external endpoints and scheduled jobs.

// SetEndpoints points the Zoom and Google APIs at base (a fake server).
func SetEndpoints(base string) func() {
	z1, z2, g1, g2 := zoomOAuthURL, zoomAPIURL, googleTokenURL, googleCalendarAPI
	zoomOAuthURL, zoomAPIURL = base+"/zoom/oauth/token", base+"/zoom/v2"
	googleTokenURL, googleCalendarAPI = base+"/google/token", base+"/google/calendar/v3"
	return func() { zoomOAuthURL, zoomAPIURL, googleTokenURL, googleCalendarAPI = z1, z2, g1, g2 }
}

// RunDailyReminders runs the daily batch-start and live-class reminder jobs.
func RunDailyReminders(ctx context.Context, p *platform.Platform) error {
	if err := sendBatchStartReminder(ctx, p); err != nil {
		return err
	}
	return sendLiveClassReminder(ctx, p)
}

// RunUpdateAttendance runs the hourly Zoom attendance job.
func RunUpdateAttendance(ctx context.Context, p *platform.Platform) error {
	return updateAttendance(ctx, p)
}

package common

import (
	"context"
	"os"

	"lms/internal/platform"
	"lms/internal/store"
)

// OutgoingMailConfigured reports whether mail can be delivered: a default
// outgoing Email Account (Settings > Email Accounts) or LMS_SMTP_HOST. It is
// the same rule the mailer uses to pick a server, so "configured" here means
// the queued mail will actually go out.
func OutgoingMailConfigured(ctx context.Context, p *platform.Platform, q store.DB) bool {
	if os.Getenv("LMS_SMTP_HOST") != "" {
		return true
	}
	if _, ok := p.Reg.Get("Email Account"); !ok {
		return false
	}
	if q == nil {
		q = p.Model.DB(ctx)
	}
	n, _ := p.Store.Count(ctx, q, store.ListQuery{Doctype: "Email Account",
		Filters: store.Eq(map[string]any{"default_outgoing": 1, "enable_outgoing": 1})})
	return n > 0
}

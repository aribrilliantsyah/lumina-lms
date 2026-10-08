package dakssso

import (
	"context"
	"time"

	"lms/internal/platform"
)

// CreateUserForTest exposes createUser for tests.
func CreateUserForTest(ctx context.Context, p *platform.Platform, cl Claims) (string, bool, error) {
	h := &handler{p: p, cfg: p.Cfg, now: time.Now}
	return h.createUser(ctx, cl)
}

// Package jobs runs periodic background work.
package jobs

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

type job struct {
	name  string
	every time.Duration
	daily bool
	fn    func(ctx context.Context) error
}

// Scheduler runs registered periodic jobs.
type Scheduler struct {
	mu   sync.Mutex
	jobs []job
}

// NewScheduler returns an empty scheduler.
func NewScheduler() *Scheduler { return &Scheduler{} }

// Add registers fn. spec: "@hourly", "@daily", "@weekly", "@every <duration>".
func (s *Scheduler) Add(name, spec string, fn func(ctx context.Context) error) {
	j := job{name: name, fn: fn}
	switch {
	case spec == "@hourly":
		j.every = time.Hour
	case spec == "@daily":
		j.every, j.daily = 24*time.Hour, true
	case spec == "@weekly":
		j.every = 7 * 24 * time.Hour
	case strings.HasPrefix(spec, "@every "):
		d, err := time.ParseDuration(strings.TrimPrefix(spec, "@every "))
		if err != nil {
			panic("bad schedule " + spec)
		}
		j.every = d
	default:
		panic("bad schedule " + spec)
	}
	s.mu.Lock()
	s.jobs = append(s.jobs, j)
	s.mu.Unlock()
}

// Names lists registered job names.
func (s *Scheduler) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.jobs))
	for i, j := range s.jobs {
		out[i] = j.name
	}
	return out
}

// Start launches the jobs.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	jobs := append([]job{}, s.jobs...)
	s.mu.Unlock()
	for _, j := range jobs {
		go func(j job) {
			t := time.NewTicker(j.every)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					run(ctx, j)
				}
			}
		}(j)
	}
}

func run(ctx context.Context, j job) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("job panic", "job", j.name, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	start := time.Now()
	if err := j.fn(ctx); err != nil {
		slog.Error("job failed", "job", j.name, "err", err)
		return
	}
	slog.Debug("job done", "job", j.name, "took", time.Since(start))
}

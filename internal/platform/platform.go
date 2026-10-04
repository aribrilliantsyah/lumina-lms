// Package platform is the dependency bag handed to every domain package.
package platform

import (
	"context"
	"log/slog"
	"runtime/debug"

	"github.com/jackc/pgx/v5/pgxpool"

	"lms/internal/auth"
	"lms/internal/client"
	"lms/internal/compat"
	"lms/internal/config"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/schema"
	"lms/internal/store"
)

// Publisher sends realtime events.
type Publisher interface {
	// PublishUser emits event to room user:<user>.
	PublishUser(user, event string, data any)
	// PublishDoctype emits event to room doctype:<doctype>.
	PublishDoctype(doctype, event string, data any)
	// PublishDoc emits event to room doc:<doctype>/<name>.
	PublishDoc(doctype, name, event string, data any)
	// PublishAll emits event to everyone.
	PublishAll(event string, data any)
}

// Mailer sends email (queued).
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// Mail is an outgoing email.
type Mail struct {
	To       []string
	Cc       []string
	Subject  string
	HTML     string
	Template string         // optional template name under domain templates
	Args     map[string]any // template args
	ReplyTo  string
	// Attachments are sent as files with the message.
	Attachments []Attachment
}

// Attachment is a file attached to a Mail.
type Attachment struct {
	Name    string
	Content []byte
}

// Enqueuer runs work in the background.
type Enqueuer interface {
	// Enqueue runs fn asynchronously (best effort, logged on error).
	Enqueue(name string, fn func(ctx context.Context) error)
}

// Platform is the shared dependency bag.
type Platform struct {
	Cfg     config.Config
	Pool    *pgxpool.Pool
	Reg     *schema.Registry
	Store   *store.Store
	Perm    *perm.Engine
	Hooks   *hooks.Bus
	Model   *model.Model
	Methods *compat.Registry
	Auth    *auth.Auth
	Client  *client.Client
	RT      Publisher
	Mail    Mailer
	Jobs    Enqueuer
	// Periodic registers a scheduled job (cron-like spec "@every 1h", "@daily", "@hourly", "@weekly").
	Periodic func(name, spec string, fn func(ctx context.Context) error)
	Log      *slog.Logger
}

// NopPublisher discards events.
type NopPublisher struct{}

func (NopPublisher) PublishUser(string, string, any)        {}
func (NopPublisher) PublishDoctype(string, string, any)     {}
func (NopPublisher) PublishDoc(string, string, string, any) {}
func (NopPublisher) PublishAll(string, any)                 {}

// SyncEnqueuer runs jobs inline (tests).
type SyncEnqueuer struct{}

// Enqueue runs fn now.
func (SyncEnqueuer) Enqueue(name string, fn func(ctx context.Context) error) {
	if err := fn(context.Background()); err != nil {
		slog.Error("job failed", "job", name, "err", err)
	}
}

// GoEnqueuer runs jobs in goroutines.
type GoEnqueuer struct{}

// Enqueue runs fn in a goroutine.
func (GoEnqueuer) Enqueue(name string, fn func(ctx context.Context) error) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("job panic", "job", name, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		if err := fn(context.Background()); err != nil {
			slog.Error("job failed", "job", name, "err", err)
		}
	}()
}

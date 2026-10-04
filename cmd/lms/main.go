// Command lms runs the LMS server.
//
//	lms serve                 migrate, sync schema, seed, serve
//	lms migrate               migrate + sync schema + seed only
//	lms user add <email> <first name> [roles...]   (password from LMS_PASSWORD)
//	lms user passwd <email>                        (password from LMS_PASSWORD)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"lms/internal/actor"
	"lms/internal/app"
	"lms/internal/auth"
	"lms/internal/config"
	"lms/internal/db"
	"lms/internal/document"
	"lms/internal/domain/all"
	"lms/internal/install"
	"lms/internal/logging"
	"lms/internal/mail"
	"lms/internal/model"
	"lms/internal/schema"
)

func main() {
	// .env in the working directory (or the file named by LMS_ENV_FILE)
	// fills in anything not already exported.
	envFile := os.Getenv("LMS_ENV_FILE")
	if envFile == "" {
		envFile = ".env"
	}
	if err := config.LoadDotenv(envFile); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	err := run()
	if err != nil {
		slog.Error("exit", "err", err)
	}
	_ = logCloser()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// logCloser flushes the log file on exit.
var logCloser = func() error { return nil }

func setup(ctx context.Context) (config.Config, *pgxpool.Pool, *schema.Registry, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, nil, nil, err
	}
	dir := cfg.LogDir
	if dir == "-" {
		dir = ""
	}
	_, closeLog, err := logging.Setup(logging.Options{
		Dir:          dir,
		Dev:          cfg.Dev,
		ArchiveAfter: time.Duration(cfg.LogArchiveDays) * 24 * time.Hour,
		KeepArchive:  time.Duration(cfg.LogKeepDays) * 24 * time.Hour,
	})
	if err != nil {
		return cfg, nil, nil, err
	}
	logCloser = closeLog
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return cfg, nil, nil, err
	}
	if err := db.Migrate(ctx, pool); err != nil {
		return cfg, nil, nil, err
	}
	reg, err := schema.Load(schema.Embedded)
	if err != nil {
		return cfg, nil, nil, err
	}
	if err := schema.Sync(ctx, pool, reg); err != nil {
		return cfg, nil, nil, err
	}
	return cfg, pool, reg, nil
}

func run() error {
	if len(os.Args) < 2 {
		return fmt.Errorf("usage: lms serve|migrate|user")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, pool, reg, err := setup(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	a, err := app.New(cfg, pool, reg, app.Options{Areas: all.Areas()})
	if err != nil {
		return err
	}
	m := a.Platform.Model
	if err := install.Run(ctx, m, ""); err != nil {
		return fmt.Errorf("install: %w", err)
	}
	switch os.Args[1] {
	case "serve":
		if mm, ok := a.Platform.Mail.(*mail.Mailer); ok {
			a.Sched.Add("mail.flush", "@every 30s", mm.Flush)
		}
		return a.Run(ctx)
	case "migrate":
		slog.Info("database ready")
		return nil
	case "user":
		return userCmd(ctx, m, os.Args[2:])
	}
	return fmt.Errorf("unknown command %q", os.Args[1])
}

func userCmd(ctx context.Context, m *model.Model, args []string) error {
	ctx = model.Sudo(actor.With(ctx, actor.System))
	if len(args) < 2 {
		return fmt.Errorf("usage: lms user add <email> <first name> [roles...] | lms user passwd <email>")
	}
	pw := os.Getenv("LMS_PASSWORD")
	switch args[0] {
	case "add":
		if len(args) < 3 {
			return fmt.Errorf("usage: lms user add <email> <first name> [roles...]")
		}
		email := strings.ToLower(args[1])
		roles := []any{}
		for _, r := range args[3:] {
			roles = append(roles, map[string]any{"role": r})
		}
		if len(args[3:]) == 0 {
			roles = append(roles, map[string]any{"role": "LMS Student"})
		}
		if !m.Exists(ctx, "User", email) {
			if _, err := m.Insert(ctx, document.Doc{"doctype": "User", "name": email, "email": email, "first_name": args[2],
				"full_name": args[2], "enabled": 1, "user_type": "Website User", "roles": roles}); err != nil {
				return err
			}
		}
		if pw != "" {
			return auth.SetPassword(ctx, m.DB(ctx), email, pw)
		}
		return nil
	case "passwd":
		if pw == "" {
			return fmt.Errorf("set LMS_PASSWORD")
		}
		return auth.SetPassword(ctx, m.DB(ctx), args[1], pw)
	}
	return fmt.Errorf("unknown user command %q", args[0])
}

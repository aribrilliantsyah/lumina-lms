// Package app wires every component into an Echo server.
package app

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"lms/internal/auth"
	"lms/internal/client"
	"lms/internal/compat"
	"lms/internal/config"
	"lms/internal/dakssso"
	"lms/internal/desk"
	"lms/internal/document"
	"lms/internal/domain"
	"lms/internal/domain/shell"
	"lms/internal/files"
	"lms/internal/hooks"
	"lms/internal/jobs"
	"lms/internal/mail"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/realtime"
	"lms/internal/schema"
	"lms/internal/store"
	"lms/internal/web"
	webdist "lms/web"
)

// App is the assembled server.
type App struct {
	Echo     *echo.Echo
	Platform *platform.Platform
	Files    *files.Files
	RT       *realtime.Server
	Web      *web.Web
	Sched    *jobs.Scheduler
}

// Options tweak construction (tests).
type Options struct {
	// SyncJobs runs Enqueue inline and disables the scheduler.
	SyncJobs bool
	// Mailer overrides the mailer (tests capture mail).
	Mailer platform.Mailer
	// Areas to register in addition to the shell area.
	Areas []domain.Area
}

// New builds the app on an already migrated and synced pool.
func New(cfg config.Config, pool *pgxpool.Pool, reg *schema.Registry, opt Options) (*App, error) {
	st := store.New(reg)
	pe := perm.New(reg)
	bus := hooks.New()
	m := model.New(pool, st, pe, bus, reg)
	methods := compat.NewRegistry()
	au := auth.New(pool, st, cfg)
	cl := client.New(m)

	rt := realtime.New(cfg.SiteName, au, pe)
	sched := jobs.NewScheduler()
	var enq platform.Enqueuer = platform.GoEnqueuer{}
	if opt.SyncJobs {
		enq = platform.SyncEnqueuer{}
	}
	var mailer platform.Mailer = opt.Mailer
	if mailer == nil {
		mailer = mail.New(pool, st)
	}
	p := &platform.Platform{
		Cfg: cfg, Pool: pool, Reg: reg, Store: st, Perm: pe, Hooks: bus, Model: m,
		Methods: methods, Auth: au, Client: cl, RT: rt, Mail: mailer, Jobs: enq,
		Periodic: sched.Add, Log: slog.Default(),
	}
	fsvc := files.New(m, cfg.FilesDir)
	fsvc.S3 = files.NewS3(cfg)

	au.Register(methods)
	cl.Register(methods)
	fsvc.Register(methods)
	desk.Register(p)
	areas := append([]domain.Area{{Name: "shell", Register: shell.Register}}, opt.Areas...)
	if err := domain.RegisterAll(p, fsvc, areas); err != nil {
		return nil, err
	}

	dist := cfg.DistFS
	if dist == nil {
		sub, err := fs.Sub(webdist.Dist, "dist")
		if err != nil {
			return nil, err
		}
		dist = sub
	}
	w := web.New(cfg, dist, domain.Boot(p))
	w.AppName = func(ctx context.Context) string {
		v, _ := p.Store.SingleValue(ctx, p.Pool, "Website Settings", "app_name")
		return document.ToString(v)
	}
	w.SignupDisabled = func(ctx context.Context) bool { return domain.SignupDisabled(ctx, p) }

	e := echo.New()
	e.HTTPErrorHandler = func(c *echo.Context, err error) {
		if r, _ := echo.UnwrapResponse(c.Response()); r != nil && r.Committed {
			return
		}
		// Echo v5 reports unknown routes with an unexported status-coded error
		// (echo.ErrNotFound), not *echo.HTTPError.
		if echo.StatusCode(err) == http.StatusNotFound {
			_ = compat.WriteError(c, compat.NotFound("Not found"), cfg.Dev)
			return
		}
		var he *echo.HTTPError
		if ok := asHTTPError(err, &he); ok {
			if he.Code == http.StatusNotFound {
				_ = compat.WriteError(c, compat.NotFound("Not found"), cfg.Dev)
				return
			}
			_ = c.JSON(he.Code, map[string]any{"message": he.Message})
			return
		}
		_ = compat.WriteError(c, err, cfg.Dev)
	}
	e.Use(requestID)
	e.Use(accessLog)
	e.Use(recoverPanics(cfg.Dev))
	e.Use(middleware.BodyLimit(300 << 20))
	e.Use(au.Middleware(cfg.Dev))

	e.Any("/api/method/:name", methods.Handler(cfg.Dev))
	sock := rt.Handler()
	e.Any("/socket.io/*", func(c *echo.Context) error {
		sock.ServeHTTP(c.Response(), c.Request())
		return nil
	})
	fsvc.Mount(e)
	domain.MountAll(p, e, fsvc, areas)
	if dakssso.Enabled(cfg) {
		dakssso.Mount(e, p, au, cfg)
	}
	w.Mount(e)

	return &App{Echo: e, Platform: p, Files: fsvc, RT: rt, Web: w, Sched: sched}, nil
}

// Run serves until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	srv := &http.Server{Addr: a.Platform.Cfg.Addr, Handler: a.Echo, ReadHeaderTimeout: 15 * time.Second}
	a.Sched.Start(ctx)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", a.Platform.Cfg.Addr, "pid", os.Getpid())
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-errc:
		return err
	}
}

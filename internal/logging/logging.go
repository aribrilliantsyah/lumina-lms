// Package logging sets up the server log: JSON lines in a log directory with
// daily rotation and monthly archiving, plus readable text on the console.
//
// Every line carries what a programmer needs to trace a problem:
//
//	{"time":"2026-10-04T15:04:05.123+07:00","level":"ERROR","msg":"method failed",
//	 "request_id":"5f2c9a1e0b7d4c36","user":"ari@lumina.local","method":"lms.api_keys.create",
//	 "err":"...","source":{"function":"lms/internal/compat.(*Registry).Handler.func1","file":"internal/compat/registry.go","line":164}}
//
// The request_id is also sent back in the X-Request-ID response header and in
// 5xx error bodies, so a user can quote it and the matching lines are found
// with: grep 5f2c9a1e0b7d4c36 logs/lumina.log
package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"lms/internal/actor"
)

// Options configure Setup.
type Options struct {
	Dir          string        // log directory; empty disables file logging
	Dev          bool          // debug level and text console
	ArchiveAfter time.Duration // daily files older than this are gzipped into archive/
	KeepArchive  time.Duration // archives older than this are deleted (0 = keep forever)
	Console      io.Writer     // defaults to os.Stderr
}

// Setup installs the default slog logger and returns a function that flushes
// and closes the log file.
func Setup(o Options) (*slog.Logger, func() error, error) {
	if o.Console == nil {
		o.Console = os.Stderr
	}
	lvl := slog.LevelInfo
	if o.Dev {
		lvl = slog.LevelDebug
	}
	root, _ := os.Getwd()
	console := slog.NewTextHandler(o.Console, &slog.HandlerOptions{Level: lvl, ReplaceAttr: replacer(root, false)})
	handlers := []slog.Handler{console}
	closer := func() error { return nil }
	if o.Dir != "" {
		w, err := NewRotator(o.Dir, "lumina", o.ArchiveAfter, o.KeepArchive)
		if err != nil {
			return nil, nil, err
		}
		file := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lvl, AddSource: true, ReplaceAttr: replacer(root, true)})
		handlers = append(handlers, file)
		closer = w.Close
	}
	l := slog.New(&ctxHandler{slog.NewMultiHandler(handlers...)})
	slog.SetDefault(l)
	return l, closer, nil
}

// Wrap adds request_id and user from the context to h's records. Setup uses
// it; tests use it to capture what production would write.
func Wrap(h slog.Handler) slog.Handler { return &ctxHandler{h} }

// ---- request context ----

type ridKey struct{}

// WithRequestID stores the request id on ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ridKey{}, id)
}

// RequestID returns the request id on ctx, or "".
func RequestID(ctx context.Context) string {
	s, _ := ctx.Value(ridKey{}).(string)
	return s
}

// NewRequestID returns 16 hex characters.
func NewRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidRequestID accepts an incoming X-Request-ID from a proxy only if it is
// short and plain, so it cannot inject anything into the log.
func ValidRequestID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// ctxHandler adds request_id and user from the context to every record.
type ctxHandler struct{ slog.Handler }

func (h *ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx != nil {
		if id := RequestID(ctx); id != "" {
			r.AddAttrs(slog.String("request_id", id))
		}
		if a := actor.From(ctx); a.User != "" && !a.IsGuest() {
			r.AddAttrs(slog.String("user", a.User))
		}
	}
	return h.Handler.Handle(ctx, r)
}

func (h *ctxHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &ctxHandler{h.Handler.WithAttrs(as)}
}

func (h *ctxHandler) WithGroup(name string) slog.Handler {
	return &ctxHandler{h.Handler.WithGroup(name)}
}

// ---- attribute hygiene ----

var secretKeys = []string{"password", "passwd", "pwd", "secret", "token", "api_key", "apikey", "authorization", "cookie", "sid", "key_hash"}

// IsSecretKey reports whether an attribute with this key must not be logged.
func IsSecretKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range secretKeys {
		if k == s || strings.HasSuffix(k, "_"+s) || strings.HasPrefix(k, s+"_") {
			return true
		}
	}
	return false
}

func replacer(root string, file bool) func([]string, slog.Attr) slog.Attr {
	return func(_ []string, a slog.Attr) slog.Attr {
		switch {
		case a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime:
			return slog.String(slog.TimeKey, a.Value.Time().Format("2006-01-02T15:04:05.000Z07:00"))
		case a.Key == slog.SourceKey:
			if src, ok := a.Value.Any().(*slog.Source); ok && src != nil {
				f := src.File
				if root != "" {
					if rel, err := filepath.Rel(root, f); err == nil && !strings.HasPrefix(rel, "..") {
						f = rel
					}
				}
				return slog.Any(slog.SourceKey, &slog.Source{Function: src.Function, File: f, Line: src.Line})
			}
		case IsSecretKey(a.Key):
			return slog.String(a.Key, "[redacted]")
		case a.Value.Kind() == slog.KindAny:
			if err, ok := a.Value.Any().(error); ok {
				if err == nil {
					return slog.Attr{}
				}
				return slog.String(a.Key, err.Error())
			}
			if a.Value.Any() == nil {
				return slog.Attr{}
			}
		case a.Value.Kind() == slog.KindDuration && file:
			// Numbers are easier to filter than "12.3ms".
			return slog.Float64(a.Key+"_ms", float64(a.Value.Duration().Microseconds())/1000)
		}
		return a
	}
}

// Stack returns the current goroutine's stack, trimmed of the logging frames.
func Stack(skip int) string {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(skip+2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, "runtime.") {
			b.WriteString(f.Function)
			b.WriteString("\n\t")
			b.WriteString(f.File)
			b.WriteByte(':')
			b.WriteString(itoa(f.Line))
			b.WriteByte('\n')
		}
		if !more {
			break
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

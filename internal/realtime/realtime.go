// Package realtime serves Socket.IO with Frappe's rooms and events.
package realtime

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/zishang520/socket.io/servers/socket/v3"

	"lms/internal/actor"
	"lms/internal/perm"
)

// SessionResolver resolves an actor from a Cookie header.
type SessionResolver interface {
	SessionFromCookieHeader(ctx context.Context, header string) (actor.Actor, bool)
}

// Server is the realtime hub.
type Server struct {
	io   *socket.Server
	nsp  string
	auth SessionResolver
	perm *perm.Engine
	h    http.Handler
}

// New creates the hub for namespace /<siteName>.
func New(siteName string, auth SessionResolver, pe *perm.Engine) *Server {
	opts := socket.DefaultServerOptions()
	opts.SetPath("/socket.io")
	io := socket.NewServer(nil, nil)
	s := &Server{io: io, nsp: "/" + siteName, auth: auth, perm: pe}
	s.h = io.ServeHandler(opts)
	nsp := io.Of(s.nsp, nil)
	nsp.Use(func(sock *socket.Socket, next func(*socket.ExtendedError)) {
		cookie := ""
		if req := sock.Request(); req != nil && req.Request() != nil {
			cookie = req.Request().Header.Get("Cookie")
		}
		a, ok := auth.SessionFromCookieHeader(context.Background(), cookie)
		if !ok {
			a = actor.Guest
		}
		sock.SetData(a)
		next(nil)
	})
	_ = nsp.On("connection", func(args ...any) {
		sock, ok := args[0].(*socket.Socket)
		if !ok {
			return
		}
		a, _ := sock.Data().(actor.Actor)
		if a.User == "" {
			a = actor.Guest
		}
		if !a.IsGuest() {
			sock.Join(socket.Room("user:" + a.User))
			if a.HasAnyRole("System Manager", "Moderator", "Course Creator", "Batch Evaluator") || a.IsAdmin() {
				sock.Join(socket.Room("all"))
			}
		}
		sock.Join(socket.Room("website"))
		_ = sock.On("doctype_subscribe", func(args ...any) {
			if len(args) == 0 {
				return
			}
			dt, _ := args[0].(string)
			if dt != "" && pe.CanDoctype(a, dt, perm.Read) {
				sock.Join(socket.Room("doctype:" + dt))
			}
		})
		_ = sock.On("doctype_unsubscribe", func(args ...any) {
			if len(args) > 0 {
				if dt, _ := args[0].(string); dt != "" {
					sock.Leave(socket.Room("doctype:" + dt))
				}
			}
		})
		_ = sock.On("doc_subscribe", func(args ...any) {
			if len(args) < 2 {
				return
			}
			dt, _ := args[0].(string)
			name, _ := args[1].(string)
			if dt != "" && name != "" && pe.CanDoctype(a, dt, perm.Read) {
				sock.Join(socket.Room("doc:" + dt + "/" + name))
			}
		})
		_ = sock.On("doc_unsubscribe", func(args ...any) {
			if len(args) >= 2 {
				dt, _ := args[0].(string)
				name, _ := args[1].(string)
				sock.Leave(socket.Room("doc:" + dt + "/" + name))
			}
		})
	})
	return s
}

// Handler serves /socket.io/.
func (s *Server) Handler() http.Handler { return s.h }

func (s *Server) emit(room, event string, data any) {
	if s == nil || s.io == nil {
		return
	}
	if err := s.io.Of(s.nsp, nil).To(socket.Room(room)).Emit(event, data); err != nil {
		slog.Debug("realtime emit", "room", room, "event", event, "err", err)
	}
}

// PublishUser emits to one user.
func (s *Server) PublishUser(user, event string, data any) { s.emit("user:"+user, event, data) }

// PublishDoctype emits to doctype subscribers.
func (s *Server) PublishDoctype(doctype, event string, data any) {
	s.emit("doctype:"+doctype, event, data)
}

// PublishDoc emits to document subscribers.
func (s *Server) PublishDoc(doctype, name, event string, data any) {
	s.emit("doc:"+doctype+"/"+name, event, data)
}

// PublishAll emits to every connected client.
func (s *Server) PublishAll(event string, data any) {
	if s == nil || s.io == nil {
		return
	}
	_ = s.io.Of(s.nsp, nil).Emit(event, data)
}

// IsSocketPath reports whether p is a socket.io path.
func IsSocketPath(p string) bool { return strings.HasPrefix(p, "/socket.io") }

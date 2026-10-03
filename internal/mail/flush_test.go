package mail_test

import (
	"bufio"
	"context"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/mail"
	"lms/internal/platform"
	"lms/internal/testutil"
)

// fakeSMTP accepts plain (no TLS, no AUTH) SMTP and records every DATA body.
type fakeSMTP struct {
	addr string
	mu   sync.Mutex
	msgs []string
	rcpt []string
}

func startFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	f := &fakeSMTP{addr: ln.Addr().String()}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	w("220 fake")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250 fake")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			f.mu.Lock()
			f.rcpt = append(f.rcpt, strings.Trim(strings.TrimSpace(line[8:]), "<>"))
			f.mu.Unlock()
			w("250 ok")
		case strings.HasPrefix(cmd, "DATA"):
			w("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			f.mu.Lock()
			f.msgs = append(f.msgs, b.String())
			f.mu.Unlock()
			w("250 queued")
		case strings.HasPrefix(cmd, "QUIT"):
			w("221 bye")
			return
		default:
			w("250 ok")
		}
	}
}

func (f *fakeSMTP) hostPort() (string, string) {
	h, p, _ := net.SplitHostPort(f.addr)
	return h, p
}

func status(t *testing.T, ctx context.Context, m *mail.Mailer) string {
	var s string
	require.NoError(t, m.Pool.QueryRow(ctx, `SELECT status FROM mail_outbox ORDER BY id DESC LIMIT 1`).Scan(&s))
	return s
}

func TestFlushUsesDefaultOutgoingEmailAccount(t *testing.T) {
	pool, _ := testutil.NewSyncedDB(t)
	ctx := context.Background()
	t.Setenv("LMS_SMTP_HOST", "")
	srv := startFakeSMTP(t)
	host, port := srv.hostPort()
	m := mail.New(pool, nil)

	require.NoError(t, m.Send(ctx, platform.Mail{To: []string{"student@x.com"}, Subject: "Hi", HTML: "<p>body</p>"}))
	require.NoError(t, m.Flush(ctx))
	require.Equal(t, "queued", status(t, ctx, m), "no server configured: stays queued")

	_, err := pool.Exec(ctx, `INSERT INTO email_account(name, email_id, enable_outgoing, default_outgoing, smtp_server, smtp_port,
		no_smtp_authentication, owner, modified_by, creation, modified)
		VALUES ('Main', 'lms@school.test', 1, 1, $1, $2, 1, 'Administrator', 'Administrator', now(), now())`, host, port)
	require.NoError(t, err)

	got, ok := m.Resolve(ctx)
	require.True(t, ok)
	require.Equal(t, "lms@school.test", got.From)

	require.NoError(t, m.Flush(ctx))
	require.Equal(t, "sent", status(t, ctx, m))
	require.Len(t, srv.msgs, 1)
	require.Contains(t, srv.msgs[0], "Subject: Hi")
	require.Contains(t, srv.msgs[0], "lms@school.test")
	require.Equal(t, []string{"student@x.com"}, srv.rcpt)
}

func TestFlushFallsBackToEnv(t *testing.T) {
	pool, _ := testutil.NewSyncedDB(t)
	ctx := context.Background()
	srv := startFakeSMTP(t)
	host, port := srv.hostPort()
	t.Setenv("LMS_SMTP_HOST", host)
	t.Setenv("LMS_SMTP_PORT", port)
	t.Setenv("LMS_SMTP_USER", "")
	t.Setenv("LMS_SMTP_FROM", "env@school.test")
	m := mail.New(pool, nil)

	require.NoError(t, m.Send(ctx, platform.Mail{To: []string{"a@x.com"}, Subject: "Env", HTML: "<p>b</p>"}))
	require.NoError(t, m.Flush(ctx))
	require.Equal(t, "sent", status(t, ctx, m))
	require.Contains(t, srv.msgs[0], "env@school.test")
}

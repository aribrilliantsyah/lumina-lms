// Package mail queues outgoing email in Postgres and delivers it over SMTP.
package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	gomail "github.com/wneessen/go-mail"

	"lms/internal/platform"
	"lms/internal/store"
)

// Mailer stores mail in mail_outbox.
type Mailer struct {
	Pool  *pgxpool.Pool
	Store *store.Store
}

// New returns a Mailer.
func New(pool *pgxpool.Pool, st *store.Store) *Mailer { return &Mailer{Pool: pool, Store: st} }

// Send queues m.
func (m *Mailer) Send(ctx context.Context, msg platform.Mail) error {
	if len(msg.To) == 0 {
		return nil
	}
	cc := msg.Cc
	if cc == nil {
		cc = []string{}
	}
	att := msg.Attachments
	if att == nil {
		att = []platform.Attachment{}
	}
	attJSON, err := json.Marshal(att)
	if err != nil {
		return err
	}
	_, err = m.Pool.Exec(ctx, `INSERT INTO mail_outbox(recipients, cc, subject, html, reply_to, attachments) VALUES ($1,$2,$3,$4,$5,$6)`,
		msg.To, cc, msg.Subject, msg.HTML, msg.ReplyTo, attJSON)
	return err
}

// SMTP is the resolved outgoing server.
type SMTP struct {
	Host, User, Password, From string
	Port                       int
	SSL                        bool // implicit TLS (465); otherwise STARTTLS when offered
	NoAuth                     bool
}

// Resolve picks the SMTP server: the default outgoing Email Account from
// Settings first (what the UI configures), then LMS_SMTP_* from the env.
// ok is false when neither is configured; mail then stays queued.
func (m *Mailer) Resolve(ctx context.Context) (SMTP, bool) {
	if s, ok := m.fromEmailAccount(ctx); ok {
		return s, true
	}
	host := os.Getenv("LMS_SMTP_HOST")
	if host == "" {
		return SMTP{}, false
	}
	port, _ := strconv.Atoi(os.Getenv("LMS_SMTP_PORT"))
	if port == 0 {
		port = 587
	}
	return SMTP{Host: host, Port: port, User: os.Getenv("LMS_SMTP_USER"), Password: os.Getenv("LMS_SMTP_PASSWORD"),
		From: os.Getenv("LMS_SMTP_FROM"), SSL: port == 465, NoAuth: os.Getenv("LMS_SMTP_USER") == ""}, true
}

func (m *Mailer) fromEmailAccount(ctx context.Context) (SMTP, bool) {
	var (
		emailID, loginID, password, server, port string
		diff, ssl, noAuth                        int
	)
	err := m.Pool.QueryRow(ctx, `SELECT coalesce(email_id,''), coalesce(login_id,''), login_id_is_different,
		coalesce(password,''), coalesce(smtp_server,''), coalesce(smtp_port,''), use_ssl_for_outgoing, no_smtp_authentication
		FROM email_account WHERE enable_outgoing = 1 AND default_outgoing = 1 ORDER BY modified DESC LIMIT 1`).
		Scan(&emailID, &loginID, &diff, &password, &server, &port, &ssl, &noAuth)
	if err != nil || server == "" {
		return SMTP{}, false
	}
	n, _ := strconv.Atoi(port)
	if n == 0 {
		n = 587
		if ssl == 1 {
			n = 465
		}
	}
	user := emailID
	if diff == 1 && loginID != "" {
		user = loginID
	}
	return SMTP{Host: server, Port: n, User: user, Password: password, From: emailID, SSL: ssl == 1, NoAuth: noAuth == 1}, true
}

// Flush delivers queued mail. Without a configured server mail stays queued
// and goes out once one is set up.
func (m *Mailer) Flush(ctx context.Context) error {
	srv, ok := m.Resolve(ctx)
	if !ok {
		return nil
	}
	from := srv.From
	opts := []gomail.Option{gomail.WithPort(srv.Port), gomail.WithTimeout(20 * time.Second)}
	if srv.SSL {
		opts = append(opts, gomail.WithSSL())
	} else {
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	}
	if !srv.NoAuth && srv.User != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover), gomail.WithUsername(srv.User), gomail.WithPassword(srv.Password))
	}
	cl, err := gomail.NewClient(srv.Host, opts...)
	if err != nil {
		return err
	}
	rows, err := m.Pool.Query(ctx, `SELECT id, recipients, cc, subject, html, reply_to, attachments FROM mail_outbox
		WHERE status = 'queued' AND attempts < 5 ORDER BY id LIMIT 50`)
	if err != nil {
		return err
	}
	type item struct {
		id               int64
		to, cc           []string
		subj, body, repl string
		att              []byte
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.to, &it.cc, &it.subj, &it.body, &it.repl, &it.att); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	for _, it := range items {
		msg := gomail.NewMsg()
		err := msg.From(from)
		if err == nil {
			err = msg.To(it.to...)
		}
		if err == nil && len(it.cc) > 0 {
			err = msg.Cc(it.cc...)
		}
		if err == nil && it.repl != "" {
			err = msg.ReplyTo(it.repl)
		}
		if err == nil {
			msg.Subject(it.subj)
			msg.SetBodyString(gomail.TypeTextHTML, it.body)
			var atts []platform.Attachment
			_ = json.Unmarshal(it.att, &atts)
			for _, a := range atts {
				err = msg.AttachReader(a.Name, bytes.NewReader(a.Content))
				if err != nil {
					break
				}
			}
		}
		if err == nil {
			err = cl.DialAndSendWithContext(ctx, msg)
		}
		if err != nil {
			slog.Error("mail send", "id", it.id, "err", err)
			_, _ = m.Pool.Exec(ctx, `UPDATE mail_outbox SET attempts = attempts + 1, error = $2,
				status = CASE WHEN attempts + 1 >= 5 THEN 'error' ELSE 'queued' END WHERE id = $1`, it.id, fmt.Sprint(err))
			continue
		}
		_, _ = m.Pool.Exec(ctx, `UPDATE mail_outbox SET status = 'sent', sent_at = now() WHERE id = $1`, it.id)
	}
	return nil
}

// Capture records mail in memory (tests).
type Capture struct{ Sent []platform.Mail }

// Send records msg.
func (c *Capture) Send(_ context.Context, msg platform.Mail) error {
	c.Sent = append(c.Sent, msg)
	return nil
}

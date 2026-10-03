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

// Flush delivers queued mail via SMTP settings from env (LMS_SMTP_*).
// Without LMS_SMTP_HOST mail stays queued (status 'queued').
func (m *Mailer) Flush(ctx context.Context) error {
	host := os.Getenv("LMS_SMTP_HOST")
	if host == "" {
		return nil
	}
	port, _ := strconv.Atoi(os.Getenv("LMS_SMTP_PORT"))
	if port == 0 {
		port = 587
	}
	from := os.Getenv("LMS_SMTP_FROM")
	opts := []gomail.Option{gomail.WithPort(port), gomail.WithTLSPolicy(gomail.TLSOpportunistic)}
	if u := os.Getenv("LMS_SMTP_USER"); u != "" {
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthPlain), gomail.WithUsername(u), gomail.WithPassword(os.Getenv("LMS_SMTP_PASSWORD")))
	}
	cl, err := gomail.NewClient(host, opts...)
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

package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/jackc/pgx/v5"
	gomail "github.com/wneessen/go-mail"

	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/platform"
)

const reminderTemplate = `<div>
    <p>Hi {{ billing_name }},</p>
    <br>
    <p>We noticed that you started enrolling in the {{ type }} {{ title }} but didn’t complete your payment.</p>
    <br>
    <p>We have a limited number of seats, and they won't be available for long!</p>
    <br>
    <p>Don’t miss this opportunity to enhance your skills. Click below to complete your enrollment:</p>
    <br>
    <p><a href="{{ link }}">👉 Complete Your Enrollment</a></p>
    <br>
    <p>If you have any questions or need assistance, feel free to reach out to our support team.</p>
    <br>
    <p>Looking forward to seeing you enrolled!</p>
</div>`

func registerJobs(p *platform.Platform) {
	if p.Periodic == nil {
		return
	}
	p.Periodic("lms.payment.send_payment_reminder", "@daily", func(ctx context.Context) error {
		return sendPaymentReminders(ctx, p)
	})
	p.Periodic("lms.payment.flush_outbox", "@every 1m", func(ctx context.Context) error {
		return flushOutbox(ctx, p)
	})
}

// sendPaymentReminders ports lms_payment.send_payment_reminder.
func sendPaymentReminders(ctx context.Context, p *platform.Platform) error {
	if acc, err := defaultOutgoing(ctx, p); err != nil || acc == nil {
		return err
	}
	var types []string
	if document.ToInt(setting(ctx, p, "send_payment_reminders_for_batch")) != 0 {
		types = append(types, "LMS Batch")
	}
	if document.ToInt(setting(ctx, p, "send_payment_reminders_for_course")) != 0 {
		types = append(types, "LMS Course")
	}
	if len(types) == 0 {
		return nil
	}
	since := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	rows, err := db(ctx, p).Query(ctx, `SELECT name, coalesce(member,''), coalesce(payment_for_document,''),
		coalesce(payment_for_document_type,''), coalesce(billing_name,'') FROM lms_payment
		WHERE coalesce(payment_received,0) = 0 AND creation > $1::date AND payment_for_document_type = ANY($2)`, since, types)
	if err != nil {
		return err
	}
	type pending struct{ name, member, doc, doctype, billing string }
	var list []pending
	for rows.Next() {
		var r pending
		if err := rows.Scan(&r.name, &r.member, &r.doc, &r.doctype, &r.billing); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	for _, r := range list {
		if exists(ctx, p, `SELECT 1 FROM lms_payment WHERE member = $1 AND payment_received = 1 AND payment_for_document = $2
			AND payment_for_document_type = $3`, r.member, r.doc, r.doctype) {
			continue
		}
		if r.doctype == "LMS Batch" && batchSoldOut(ctx, p, r.doc) {
			continue
		}
		if err := sendReminder(ctx, p, r.member, r.doc, r.doctype, r.billing); err != nil {
			slog.Error("payment reminder", "payment", r.name, "err", err)
		}
	}
	return nil
}

func sendReminder(ctx context.Context, p *platform.Platform, member, doc, doctype, billing string) error {
	kind := strings.ToLower(doctype[strings.LastIndex(doctype, " ")+1:])
	title, _ := p.Store.Value(ctx, db(ctx, p), doctype, doc, "title")
	args := pongo2.Context{"billing_name": billing, "type": kind, "title": document.ToString(title),
		"link": common.LMSRoute(p, "billing/"+kind+"/"+doc)}
	subject := "Complete Your Enrollment - Don't miss out!"
	body := reminderTemplate
	if custom := document.ToString(setting(ctx, p, "payment_reminder_template")); custom != "" {
		tpl, err := p.Store.Get(ctx, db(ctx, p), "Email Template", custom)
		if err != nil {
			return err
		}
		subject, body = tpl.Str("subject"), tpl.Str("response")
		if tpl.Bool("use_html") {
			body = tpl.Str("response_html")
		}
		if subject, err = render(subject, args); err != nil {
			return err
		}
	}
	html, err := render(body, args)
	if err != nil {
		return err
	}
	var cc []string
	rows, err := db(ctx, p).Query(ctx, `SELECT instructor FROM course_instructor WHERE parenttype = $1 AND parent = $2`, doctype, doc)
	if err == nil {
		for rows.Next() {
			var i *string
			if rows.Scan(&i) == nil && i != nil {
				cc = append(cc, *i)
			}
		}
		rows.Close()
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{member}, Cc: cc, Subject: subject, HTML: html})
}

func render(src string, args pongo2.Context) (string, error) {
	tpl, err := pongo2.FromString(src)
	if err != nil {
		return "", err
	}
	return tpl.Execute(args)
}

// flushOutbox delivers queued mail through the default outgoing Email Account.
// Without one, mail stays queued.
func flushOutbox(ctx context.Context, p *platform.Platform) error {
	acc, err := defaultOutgoing(ctx, p)
	if err != nil || acc == nil {
		return err
	}
	if acc.Str("smtp_server") == "" {
		return nil
	}
	client, err := smtpClient(acc)
	if err != nil {
		return err
	}
	rows, err := p.Pool.Query(ctx, `SELECT id, recipients, cc, subject, html, reply_to FROM mail_outbox
		WHERE status = 'queued' AND attempts < 5 ORDER BY id LIMIT 50`)
	if err != nil {
		return err
	}
	type item struct {
		id               int64
		to, cc           []string
		subj, body, repl string
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (item, error) {
		var it item
		err := r.Scan(&it.id, &it.to, &it.cc, &it.subj, &it.body, &it.repl)
		return it, err
	})
	if err != nil {
		return err
	}
	from := acc.Str("email_id")
	for _, it := range items {
		msg := gomail.NewMsg()
		err := errors.Join(msg.From(from), msg.To(it.to...))
		if err == nil && len(it.cc) > 0 {
			err = msg.Cc(it.cc...)
		}
		if err == nil && it.repl != "" {
			err = msg.ReplyTo(it.repl)
		}
		if err == nil {
			msg.Subject(it.subj)
			msg.SetBodyString(gomail.TypeTextHTML, it.body)
			err = client.DialAndSendWithContext(ctx, msg)
		}
		if err != nil {
			slog.Error("mail send", "id", it.id, "err", err)
			_, _ = p.Pool.Exec(ctx, `UPDATE mail_outbox SET attempts = attempts + 1, error = $2,
				status = CASE WHEN attempts + 1 >= 5 THEN 'error' ELSE 'queued' END WHERE id = $1`, it.id, fmt.Sprint(err))
			continue
		}
		_, _ = p.Pool.Exec(ctx, `UPDATE mail_outbox SET status = 'sent', sent_at = now() WHERE id = $1`, it.id)
	}
	return nil
}

func smtpClient(acc document.Doc) (*gomail.Client, error) {
	port, _ := strconv.Atoi(acc.Str("smtp_port"))
	if port == 0 {
		port = 587
	}
	opts := []gomail.Option{gomail.WithPort(port), gomail.WithTimeout(30 * time.Second)}
	switch {
	case acc.Bool("use_ssl_for_outgoing"):
		opts = append(opts, gomail.WithSSL())
	case acc.Bool("use_tls"):
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSOpportunistic))
	}
	if !acc.Bool("no_smtp_authentication") {
		login := acc.Str("email_id")
		if acc.Bool("login_id_is_different") && acc.Str("login_id") != "" {
			login = acc.Str("login_id")
		}
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthPlain), gomail.WithUsername(login), gomail.WithPassword(acc.Str("password")))
	}
	return gomail.NewClient(acc.Str("smtp_server"), opts...)
}

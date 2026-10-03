package payment

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/platform"
	"lms/internal/store"
)

func registerCommunication(p *platform.Platform) {
	p.Methods.Add("frappe.core.doctype.communication.email.make", func(c *echo.Context, a compat.Args) (any, error) {
		return makeCommunication(c.Request().Context(), p, a)
	})
	p.Methods.Add("lms.lms.api.send_contact_us_email", func(c *echo.Context, a compat.Args) (any, error) {
		return sendContactUs(c.Request().Context(), p, a.Raw("subject"), a.Raw("content"))
	})
}

func splitEmails(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if e := strings.TrimSpace(part); e != "" {
			out = append(out, e)
		}
	}
	return out
}

func fullName(ctx context.Context, p *platform.Platform, user string) string {
	var name *string
	_ = db(ctx, p).QueryRow(ctx, `SELECT full_name FROM "user" WHERE name = $1`, user).Scan(&name)
	if name == nil || *name == "" {
		return user
	}
	return *name
}

// makeCommunication ports frappe.core.doctype.communication.email.make: the caller
// needs "email" permission on the reference document.
func makeCommunication(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	ac := actor.From(ctx)
	doctype, name := a.String("doctype"), a.String("name")
	if doctype != "" && name != "" {
		doc, err := p.Store.Get(ctx, db(ctx, p), doctype, name)
		if err != nil {
			return nil, err
		}
		if !p.Perm.Can(ctx, ac, doctype, perm.Email, doc) {
			return nil, compat.Permission("You are not allowed to send emails related to this document")
		}
	}
	recipients, cc, bcc := splitEmails(a.String("recipients")), splitEmails(a.String("cc")), splitEmails(a.String("bcc"))
	subject, content := a.String("subject"), a.String("content")
	sender := a.String("sender")
	if sender == "" {
		sender = ac.User
	}
	comm := document.Doc{
		"doctype": "Communication", "communication_type": "Communication", "communication_medium": "Email",
		"subject": subject, "content": content, "sender": sender, "sender_full_name": fullName(ctx, p, ac.User),
		"recipients": strings.Join(recipients, ", "), "cc": strings.Join(cc, ", "), "bcc": strings.Join(bcc, ", "),
		"sent_or_received": "Sent", "communication_date": time.Now().Format("2006-01-02 15:04:05.000000"),
		"read_receipt": truthyInt(a.Raw("read_receipt")), "reference_doctype": nilIfEmpty(doctype), "reference_name": nilIfEmpty(name),
		"message_id": newMessageID(p),
	}
	saved, err := p.Model.Insert(model.Sudo(ctx), comm)
	if err != nil {
		return nil, err
	}
	if compat.Truthy(a.Raw("send_email")) {
		if err := deliver(ctx, p, recipients, cc, bcc, subject, content, sender); err != nil {
			return nil, err
		}
	}
	return map[string]any{"name": saved.Name(), "emails_not_sent_to": ""}, nil
}

// deliver queues the message; Bcc recipients get their own copy so they stay hidden.
func deliver(ctx context.Context, p *platform.Platform, to, cc, bcc []string, subject, html, replyTo string) error {
	if len(to) > 0 {
		if err := p.Mail.Send(ctx, platform.Mail{To: to, Cc: cc, Subject: subject, HTML: html, ReplyTo: replyTo}); err != nil {
			return err
		}
	}
	for _, b := range bcc {
		if err := p.Mail.Send(ctx, platform.Mail{To: []string{b}, Subject: subject, HTML: html, ReplyTo: replyTo}); err != nil {
			return err
		}
	}
	return nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func newMessageID(p *platform.Platform) string {
	host := p.Cfg.SiteName
	if host == "" {
		host = "lms"
	}
	return store.RandomHash(20) + "@" + host
}

var (
	tagRE      = regexp.MustCompile(`(?s)<[^>]*>`)
	mediaTagRE = regexp.MustCompile(`(?i)<(img|video)\b`)
)

// hasMessage ports utils.has_message: an image on its own is a message.
func hasMessage(html string) bool {
	if html == "" {
		return false
	}
	text := tagRE.ReplaceAllString(html, "")
	text = strings.NewReplacer("\u00a0", " ", "&nbsp;", " ").Replace(text)
	if strings.TrimSpace(text) != "" {
		return true
	}
	return mediaTagRE.MatchString(html)
}

// sendContactUs ports api.send_contact_us_email.
func sendContactUs(ctx context.Context, p *platform.Platform, subjectV, contentV any) (any, error) {
	subject, ok1 := subjectV.(string)
	content, ok2 := contentV.(string)
	if !ok1 || !ok2 {
		return nil, compat.Validation("Subject and message must both be text.")
	}
	if strings.TrimSpace(subject) == "" {
		return nil, compat.Validation("Please add a subject.")
	}
	if !hasMessage(content) {
		return nil, compat.Validation("Please write a message.")
	}
	recipient := document.ToString(setting(ctx, p, "contact_us_email"))
	if recipient == "" {
		return nil, compat.Validation("This site has no contact address. Ask a moderator to set one in LMS Settings.")
	}
	subject = strings.TrimSpace(subject)
	user := actor.From(ctx).User
	saved, err := p.Model.Insert(model.Sudo(ctx), document.Doc{
		"doctype": "Communication", "communication_type": "Communication", "communication_medium": "Email",
		"subject": subject, "content": content, "sender": user, "sender_full_name": fullName(ctx, p, user),
		"recipients": recipient, "sent_or_received": "Sent", "message_id": newMessageID(p),
		"communication_date": time.Now().Format("2006-01-02 15:04:05.000000"),
	})
	if err != nil {
		return nil, err
	}
	if err := p.Mail.Send(ctx, platform.Mail{To: []string{recipient}, Subject: subject, HTML: saved.Str("content"), ReplyTo: user}); err != nil {
		return nil, err
	}
	return saved.Name(), nil
}

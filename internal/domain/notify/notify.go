// Package notify creates Notification Log entries (frappe "make_notification_logs")
// and optionally emails them. Realtime pings are sent by the shell area's
// Notification Log after-commit hook.
package notify

import (
	"context"
	"strings"

	"lms/internal/document"
	"lms/internal/model"
	"lms/internal/platform"
)

// Notification is one in-app notification for one user.
type Notification struct {
	ForUser      string
	FromUser     string
	Subject      string
	EmailContent string
	DocumentType string
	DocumentName string
	Link         string
	// Type is the Notification Log type; empty means "Alert".
	Type string
	// Email also sends Subject/EmailContent to ForUser by mail.
	Email bool
}

// Notify inserts a Notification Log for n.ForUser (permissions bypassed) and
// emails it when n.Email is set. Users "Guest" or empty are ignored.
func Notify(ctx context.Context, p *platform.Platform, n Notification) error {
	if n.ForUser == "" || n.ForUser == "Guest" {
		return nil
	}
	typ := n.Type
	if typ == "" {
		typ = "Alert"
	}
	doc := document.Doc{
		"doctype":       "Notification Log",
		"for_user":      n.ForUser,
		"from_user":     n.FromUser,
		"subject":       n.Subject,
		"email_content": n.EmailContent,
		"document_type": n.DocumentType,
		"document_name": n.DocumentName,
		"link":          n.Link,
		"type":          typ,
	}
	for k, v := range doc {
		if v == "" {
			delete(doc, k)
		}
	}
	if _, err := p.Model.Insert(model.Sudo(ctx), doc); err != nil {
		return err
	}
	if !n.Email || !strings.Contains(n.ForUser, "@") {
		return nil
	}
	body := n.EmailContent
	if body == "" {
		body = n.Subject
	}
	return p.Mail.Send(ctx, platform.Mail{To: []string{n.ForUser}, Subject: stripTags(n.Subject), HTML: body})
}

// NotifyAll calls Notify for every user in users (deduplicated, in order).
func NotifyAll(ctx context.Context, p *platform.Platform, users []string, n Notification) error {
	seen := map[string]bool{}
	for _, u := range users {
		if seen[u] {
			continue
		}
		seen[u] = true
		n.ForUser = u
		if err := Notify(ctx, p, n); err != nil {
			return err
		}
	}
	return nil
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>' && in:
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

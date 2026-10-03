package payment_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/payment"
)

func TestPaymentReminderAndOutbox(t *testing.T) {
	f := newRedemptionFixture(t)
	env := f.env
	_, err := env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", document.Doc{"send_payment_reminders_for_course": 1})
	require.NoError(t, err)
	f.payment(t, "", 1000, 0)

	// No default outgoing account: nothing is sent.
	require.NoError(t, payment.SendPaymentReminders(env.Ctx, env.P))
	require.Empty(t, env.Mail.Sent)
	require.NoError(t, payment.FlushOutbox(env.Ctx, env.P))

	env.Insert(t, document.Doc{"doctype": "Email Account", "email_account_name": "Out", "email_id": "out@acme.com",
		"enable_outgoing": 1, "default_outgoing": 1})
	require.NoError(t, payment.SendPaymentReminders(env.Ctx, env.P))
	require.Len(t, env.Mail.Sent, 1)
	m := env.Mail.Sent[0]
	require.Equal(t, []string{f.learner}, m.To)
	require.Equal(t, []string{"inst@x.com"}, m.Cc)
	require.Equal(t, "Complete Your Enrollment - Don't miss out!", m.Subject)
	require.Contains(t, m.HTML, "/lms/billing/course/"+f.course)
	require.Contains(t, m.HTML, "Redemption Course")

	// Paid later: no reminder.
	pay := f.payment(t, "", 1000, 0)
	_, err = env.P.Pool.Exec(env.Ctx, `UPDATE lms_payment SET payment_received = 1 WHERE name = $1`, pay)
	require.NoError(t, err)
	require.NoError(t, payment.SendPaymentReminders(env.Ctx, env.P))
	require.Len(t, env.Mail.Sent, 1)

	// An account without an SMTP server leaves the outbox alone.
	_, err = env.P.Pool.Exec(env.Ctx, `INSERT INTO mail_outbox(recipients, subject, html) VALUES ('{a@b.com}', 's', 'h')`)
	require.NoError(t, err)
	require.NoError(t, payment.FlushOutbox(env.Ctx, env.P))
	var status string
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT status FROM mail_outbox LIMIT 1`).Scan(&status))
	require.Equal(t, "queued", status)
}

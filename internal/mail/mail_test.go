package mail_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/mail"
	"lms/internal/platform"
	"lms/internal/testutil"
)

func TestSendQueuesAttachments(t *testing.T) {
	pool := testutil.NewDB(t)
	ctx := context.Background()
	m := mail.New(pool, nil)
	require.NoError(t, m.Send(ctx, platform.Mail{To: []string{"a@x.com"}, Subject: "s", HTML: "<p>b</p>",
		Attachments: []platform.Attachment{{Name: "cv.pdf", Content: []byte("PDF")}}}))
	var raw []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT attachments FROM mail_outbox`).Scan(&raw))
	var got []platform.Attachment
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, []platform.Attachment{{Name: "cv.pdf", Content: []byte("PDF")}}, got)
}

package payment_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
	"lms/internal/domain/payment"
)

func TestCommunicationMake(t *testing.T) {
	env := newEnv(t)
	mod := env.User(t, "mod@x.com", "Moderator")
	student := env.User(t, "s@x.com", "LMS Student")
	batch := mkBatch(t, env, "Mail Batch", mod, nil)
	args := map[string]any{"recipients": "mod@x.com", "bcc": "a@x.com, b@x.com", "subject": "Hi", "content": "<p>Hello</p>",
		"doctype": "LMS Batch", "name": batch, "send_email": 1}

	env.Login(t, student).Fail(t, "frappe.core.doctype.communication.email.make", args, "PermissionError")
	require.Empty(t, env.Mail.Sent)

	var out map[string]any
	env.Login(t, mod).Call(t, "frappe.core.doctype.communication.email.make", args, &out)
	require.NotEmpty(t, out["name"])
	comm := env.Get(t, "Communication", out["name"].(string))
	require.Equal(t, "LMS Batch", comm["reference_doctype"])
	require.Equal(t, batch, comm["reference_name"])
	require.Len(t, env.Mail.Sent, 3)
	require.Equal(t, []string{"mod@x.com"}, env.Mail.Sent[0].To)
}

func TestContactUsEmail(t *testing.T) {
	env := newEnv(t)
	student := env.User(t, "s@x.com", "LMS Student")
	cl := env.Login(t, student)
	cl.Fail(t, "lms.lms.api.send_contact_us_email", map[string]any{"subject": "", "content": "x"}, "ValidationError")
	cl.Fail(t, "lms.lms.api.send_contact_us_email", map[string]any{"subject": "Help", "content": "<p>&nbsp;</p>"}, "ValidationError")
	cl.Fail(t, "lms.lms.api.send_contact_us_email", map[string]any{"subject": "Help", "content": "<p>Hi</p>"}, "ValidationError") // no address

	_, err := env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", document.Doc{"contact_us_email": "help@acme.com"})
	require.NoError(t, err)
	var name string
	cl.Call(t, "lms.lms.api.send_contact_us_email", map[string]any{"subject": " Help ", "content": `<p><img src="/files/a.png"></p>`, "recipients": "evil@x.com"}, &name)
	require.NotEmpty(t, name)
	require.Len(t, env.Mail.Sent, 1)
	require.Equal(t, []string{"help@acme.com"}, env.Mail.Sent[0].To)
	require.Equal(t, "Help", env.Mail.Sent[0].Subject)
}

// Port of TestGetRavenSetup in lms/lms/test_raven_provider.py: without either app
// the answer is the not-installed shape, and the gate is System Manager.
func TestRavenSetup(t *testing.T) {
	env := newEnv(t)
	env.User(t, "mod@x.com", "Moderator")
	env.User(t, "sm@x.com", "System Manager")
	env.Login(t, "mod@x.com").Fail(t, "lms.raven_provider.get_raven_setup", nil, "PermissionError")
	var out map[string]any
	env.Login(t, "sm@x.com").Call(t, "lms.raven_provider.get_raven_setup", nil, &out)
	require.Equal(t, map[string]any{"raven": false, "raven_integration": false, "enabled": false}, out)
}

func TestUnsplashPhotos(t *testing.T) {
	env := newEnv(t)
	cl := env.Login(t, env.User(t, "s@x.com", "LMS Student"))
	var photos []any
	cl.Call(t, "lms.lms.api.get_unsplash_photos", nil, &photos)
	require.Empty(t, photos, "unconfigured site answers an empty list")
	cl.Fail(t, "lms.lms.api.get_unsplash_photos", map[string]any{"keyword": 5}, "ValidationError")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Client-ID k", r.Header.Get("Authorization"))
		if r.URL.Path == "/search/photos" {
			_, _ = w.Write([]byte(`{"results":[{"id":"q-` + r.URL.Query().Get("query") + `"}]}`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":"p1"}]`))
	}))
	defer srv.Close()
	restore := payment.SetUnsplashURL(srv.URL)
	defer restore()
	_, err := env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", document.Doc{"unsplash_access_key": "k"})
	require.NoError(t, err)
	cl.Call(t, "lms.lms.api.get_unsplash_photos", map[string]any{"keyword": "sea"}, &photos)
	require.Equal(t, "q-sea", photos[0].(map[string]any)["id"])
	cl.Call(t, "lms.lms.api.get_unsplash_photos", nil, &photos)
	require.Equal(t, "p1", photos[0].(map[string]any)["id"])
}

func TestPaymentGatewayDetails(t *testing.T) {
	env := newEnv(t)
	env.User(t, "s@x.com", "LMS Student")
	env.User(t, "mod@x.com", "Moderator")
	env.Login(t, "s@x.com").Fail(t, "lms.lms.api.get_new_gateway_fields", map[string]any{"doctype": "Razorpay Settings"}, "PermissionError")
	mod := env.Login(t, "mod@x.com")
	var fields []map[string]any
	mod.Call(t, "lms.lms.api.get_new_gateway_fields", map[string]any{"doctype": "Razorpay Settings"}, &fields)
	require.Equal(t, map[string]any{"label": "API Key", "name": "api_key", "type": "Data", "reqd": float64(1)}, fields[0])
	mod.Fail(t, "lms.lms.api.get_new_gateway_fields", map[string]any{"doctype": "Nope Settings"}, "ValidationError")

	env.Insert(t, document.Doc{"doctype": "Payment Gateway", "gateway": "Razorpay"})
	_, err := env.P.Model.Update(env.Ctx, "Razorpay Settings", "Razorpay Settings", document.Doc{"api_key": "rzp_key", "api_secret": "s"})
	require.NoError(t, err)
	var out map[string]any
	mod.Call(t, "lms.lms.api.get_payment_gateway_details", map[string]any{"payment_gateway": "Razorpay"}, &out)
	require.Equal(t, "Razorpay Settings", out["doctype"])
	require.Equal(t, "Razorpay Settings", out["docname"])
	require.Equal(t, "rzp_key", out["data"].(map[string]any)["api_key"])

	env.Insert(t, document.Doc{"doctype": "Stripe Settings", "gateway_name": "Main", "publishable_key": "pk", "secret_key": "sk"})
	env.Insert(t, document.Doc{"doctype": "Payment Gateway", "gateway": "Stripe-Main", "gateway_settings": "Stripe Settings", "gateway_controller": "Main"})
	mod.Call(t, "lms.lms.api.get_payment_gateway_details", map[string]any{"payment_gateway": "Stripe-Main"}, &out)
	require.Equal(t, "Stripe Settings", out["doctype"])
	require.Equal(t, "Main", out["docname"])
}

package payment_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/apptest"
	"lms/internal/document"
	"lms/internal/domain/payment"
	"lms/internal/model"
)

var billingAddress = map[string]any{"billing_name": "Coupon Tester", "address_line1": "1 Test Street", "city": "Mumbai",
	"country": "India", "source": "Website", "member_consent": 1}

type redemptionFixture struct {
	env     *apptest.Env
	learner string
	course  string
	cl      *apptest.Client
}

func newRedemptionFixture(t *testing.T) *redemptionFixture {
	env := newEnv(t)
	inst := env.User(t, "inst@x.com", "Course Creator", "Moderator")
	learner := env.User(t, "learner@x.com", "LMS Student")
	env.Insert(t, document.Doc{"doctype": "Country", "country_name": "India"})
	env.Insert(t, document.Doc{"doctype": "LMS Source", "source": "Website"})
	course := mkCourse(t, env, "Redemption Course", inst, document.Doc{"paid_course": 1, "course_price": 1000, "currency": "INR"})
	return &redemptionFixture{env: env, learner: learner, course: course, cl: env.Login(t, learner)}
}

func (f *redemptionFixture) coupon(t *testing.T, code string, pct int, usageLimit any, redeemed int) string {
	d := couponDoc(code, pct, [2]string{"LMS Course", f.course})
	d["usage_limit"] = usageLimit
	name := f.env.Insert(t, d).Name()
	if redeemed > 0 {
		_, err := f.env.P.Pool.Exec(f.env.Ctx, `UPDATE lms_coupon SET redemption_count = $2 WHERE name = $1`, name, redeemed)
		require.NoError(t, err)
	}
	return name
}

func (f *redemptionFixture) payment(t *testing.T, coupon string, amount float64, forCert int) string {
	d := document.Doc{"doctype": "LMS Payment", "member": f.learner, "billing_name": "Coupon Tester", "amount": amount,
		"currency": "INR", "payment_for_document_type": "LMS Course", "payment_for_document": f.course,
		"payment_for_certificate": forCert, "source": "Website", "address": f.address(t)}
	if coupon != "" {
		d["coupon"] = coupon
	}
	return f.env.Insert(t, d).Name()
}

func (f *redemptionFixture) address(t *testing.T) string {
	return f.env.Insert(t, document.Doc{"doctype": "Address", "address_title": "Coupon Tester", "address_type": "Billing",
		"address_line1": "1 Test Street", "city": "Mumbai", "country": "India", "email_id": f.learner}).Name()
}

func (f *redemptionFixture) count(t *testing.T, coupon string) int64 {
	return f.env.Get(t, "LMS Coupon", coupon).Int("redemption_count")
}

func (f *redemptionFixture) enrolled(t *testing.T) bool {
	var n int
	require.NoError(t, f.env.P.Pool.QueryRow(f.env.Ctx, `SELECT count(*) FROM lms_enrollment WHERE member = $1 AND course = $2`, f.learner, f.course).Scan(&n))
	return n > 0
}

func (f *redemptionFixture) ctx() context.Context {
	return model.Sudo(actor.With(context.Background(), actor.Actor{User: f.learner, Roles: []string{"LMS Student", "All"}}))
}

func (f *redemptionFixture) checkout(t *testing.T, code string, address map[string]any) string {
	if address == nil {
		address = billingAddress
	}
	var out string
	f.cl.Call(t, "lms.lms.payments.get_payment_link", map[string]any{"doctype": "LMS Course", "docname": f.course,
		"address": address, "payment_for_certificate": 0, "coupon_code": code, "country": "India"}, &out)
	return out
}

// Port of lms/tests/test_coupon_redemption.py.
func TestCouponRedemption(t *testing.T) {
	t.Run("no coupon is a noop; separate payments each count; timestamp moves", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "COUNT", 10, nil, 0)
		require.NoError(t, payment.UpdateCouponRedemption(f.ctx(), f.env.P, "", 1000))
		require.EqualValues(t, 0, f.count(t, c))
		before := f.env.Get(t, "LMS Coupon", c)["modified"]
		for i := 0; i < 5; i++ {
			require.NoError(t, payment.UpdateCouponRedemption(f.ctx(), f.env.P, c, 1000))
		}
		require.EqualValues(t, 5, f.count(t, c))
		require.NotEqual(t, before, f.env.Get(t, "LMS Coupon", c)["modified"])
	})

	t.Run("usage limit: paid overshoot is recorded, free overshoot is rejected", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "LIMIT", 10, 2, 2)
		require.NoError(t, payment.UpdateCouponRedemption(f.ctx(), f.env.P, c, 900))
		require.EqualValues(t, 3, f.count(t, c))
		free := f.coupon(t, "FREE", 100, 1, 1)
		err := payment.UpdateCouponRedemption(f.ctx(), f.env.P, free, 0)
		require.Error(t, err)
		require.EqualValues(t, 1, f.count(t, free))
	})

	t.Run("gateway callback enrolls and counts one redemption; replay credits nothing", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "CB", 10, nil, 0)
		paid := f.payment(t, c, 900, 0)
		require.NoError(t, payment.UpdatePaymentRecord(f.ctx(), f.env.P, paid, "pay_first", ""))
		require.EqualValues(t, 1, f.env.Get(t, "LMS Payment", paid)["payment_received"])
		require.True(t, f.enrolled(t))
		require.EqualValues(t, 1, f.count(t, c))

		require.NoError(t, payment.UpdatePaymentRecord(f.ctx(), f.env.P, paid, "pay_first", ""))
		open := f.payment(t, c, 900, 0)
		require.NoError(t, payment.UpdatePaymentRecord(f.ctx(), f.env.P, open, "pay_first", ""))
		require.EqualValues(t, 0, f.env.Get(t, "LMS Payment", open)["payment_received"])
		require.EqualValues(t, 1, f.count(t, c))
	})

	t.Run("missing payment record fails with a readable error", func(t *testing.T) {
		f := newRedemptionFixture(t)
		err := payment.CompleteEnrollment(f.ctx(), f.env.P, f.learner, "LMS-PAY-does-not-exist", "LMS Course", f.course)
		require.ErrorContains(t, err, "payment record")
	})

	t.Run("certificate purchase enrolls a learner who is not enrolled", func(t *testing.T) {
		f := newRedemptionFixture(t)
		_, err := f.env.P.Pool.Exec(f.env.Ctx, `UPDATE lms_course SET paid_certificate = 1 WHERE name = $1`, f.course)
		require.NoError(t, err)
		pay := f.payment(t, "", 500, 1)
		require.NoError(t, payment.CompleteEnrollment(f.ctx(), f.env.P, f.learner, pay, "LMS Course", f.course))
		var cert int
		require.NoError(t, f.env.P.Pool.QueryRow(f.env.Ctx, `SELECT purchased_certificate FROM lms_enrollment WHERE member = $1 AND course = $2`, f.learner, f.course).Scan(&cert))
		require.Equal(t, 1, cert)
	})

	t.Run("fully discounted checkout enrolls once; repeat burns nothing", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "FULL", 100, nil, 0)
		require.Equal(t, "/lms/courses/"+f.course, f.checkout(t, "FULL", nil))
		require.True(t, f.enrolled(t))
		require.EqualValues(t, 1, f.count(t, c))
		f.checkout(t, "FULL", nil)
		require.EqualValues(t, 1, f.count(t, c))
		var n int
		require.NoError(t, f.env.P.Pool.QueryRow(f.env.Ctx, `SELECT count(*) FROM lms_payment WHERE coupon = $1`, c).Scan(&n))
		require.Equal(t, 1, n)
	})

	t.Run("repeat paid checkout creates no second payment and still saves the address", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "PAID", 10, nil, 0)
		pay := f.payment(t, c, 900, 0)
		require.NoError(t, payment.UpdatePaymentRecord(f.ctx(), f.env.P, pay, "pay_first", ""))
		addr := map[string]any{}
		for k, v := range billingAddress {
			addr[k] = v
		}
		addr["address_line1"] = "42 New Street"
		require.Equal(t, "/lms/courses/"+f.course, f.checkout(t, "PAID", addr))
		var n int
		require.NoError(t, f.env.P.Pool.QueryRow(f.env.Ctx, `SELECT count(*) FROM lms_payment WHERE payment_for_document = $1`, f.course).Scan(&n))
		require.Equal(t, 1, n)
		require.EqualValues(t, 1, f.count(t, c))
		var line string
		require.NoError(t, f.env.P.Pool.QueryRow(f.env.Ctx, `SELECT address_line1 FROM address WHERE email_id = $1`, f.learner).Scan(&line))
		require.Equal(t, "42 New Street", line)
	})

	t.Run("parallel redemptions are not lost; parallel callbacks credit once", func(t *testing.T) {
		f := newRedemptionFixture(t)
		c := f.coupon(t, "PAR", 10, nil, 0)
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				require.NoError(t, payment.UpdateCouponRedemption(f.ctx(), f.env.P, c, 900))
			}()
		}
		wg.Wait()
		require.EqualValues(t, 4, f.count(t, c))

		c2 := f.coupon(t, "PAR2", 10, nil, 0)
		pays := []string{f.payment(t, c2, 900, 0), f.payment(t, c2, 900, 0), f.payment(t, c2, 900, 0)}
		errs := make(chan error, 6)
		for _, pay := range append(pays, pays[0], pays[0], pays[0]) {
			wg.Add(1)
			go func(pay string) {
				defer wg.Done()
				errs <- payment.UpdatePaymentRecord(f.ctx(), f.env.P, pay, "pay_shared", "")
			}(pay)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				require.Contains(t, err.Error(), "duplicate", "unexpected error")
			}
		}
		require.EqualValues(t, 1, f.count(t, c2))
	})
}

func TestPaymentLinkGateways(t *testing.T) {
	f := newRedemptionFixture(t)
	env := f.env

	// No gateway configured: a clear ValidationError and no orphan rows.
	f.cl.Fail(t, "lms.lms.payments.get_payment_link", map[string]any{"doctype": "LMS Course", "docname": f.course,
		"address": billingAddress, "payment_for_certificate": 0, "country": "India"}, "ValidationError")
	var n int
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM lms_payment`).Scan(&n))
	require.Zero(t, n)

	var mu sync.Mutex
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotBody = string(b)
		mu.Unlock()
		switch {
		case r.URL.Path == "/rzp/payment_links":
			u, p, _ := r.BasicAuth()
			require.Equal(t, "rzp_key", u)
			require.Equal(t, "rzp_secret", p)
			_, _ = w.Write([]byte(`{"id":"plink_1","short_url":"https://rzp.io/i/abc"}`))
		case r.URL.Path == "/stripe/checkout/sessions":
			require.Equal(t, "Bearer sk_test", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"id":"cs_1","url":"https://checkout.stripe.com/c/cs_1"}`))
		case strings.HasPrefix(r.URL.Path, "/stripe/checkout/sessions/cs_1"):
			mu.Lock()
			pay := stripeRef
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"payment_status": "paid", "client_reference_id": pay, "payment_intent": "pi_1"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer payment.SetGatewayURLs(srv.URL+"/rzp", srv.URL+"/stripe")()

	setSettings := func(v document.Doc) {
		_, err := env.P.Model.Update(env.Ctx, "LMS Settings", "LMS Settings", v)
		require.NoError(t, err)
	}

	// Razorpay
	env.Insert(t, document.Doc{"doctype": "Payment Gateway", "gateway": "Razorpay"})
	_, err := env.P.Model.Update(env.Ctx, "Razorpay Settings", "Razorpay Settings", document.Doc{"api_key": "rzp_key", "api_secret": "rzp_secret"})
	require.NoError(t, err)
	setSettings(document.Doc{"payment_gateway": "Razorpay"})
	link := f.checkout(t, "", nil)
	require.Equal(t, "https://rzp.io/i/abc", link)
	var pay string
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT name FROM lms_payment WHERE member = $1`, f.learner).Scan(&pay))
	require.Contains(t, gotBody, `"amount":100000`)
	require.EqualValues(t, "plink_1", env.Get(t, "LMS Payment", pay)["order_id"])

	// A forged callback is refused; a signed one enrolls and redirects.
	cbURL := func(sig string) string {
		q := url.Values{"payment": {pay}, "razorpay_payment_id": {"pay_1"}, "razorpay_payment_link_id": {"plink_1"},
			"razorpay_payment_link_reference_id": {pay}, "razorpay_payment_link_status": {"paid"}, "razorpay_signature": {sig}}
		return payment.CallbackPath + "?" + q.Encode()
	}
	resp, _ := f.cl.GetURL(cbURL("forged"))
	require.NotEqual(t, http.StatusFound, resp.StatusCode)
	require.False(t, f.enrolled(t))
	mac := hmac.New(sha256.New, []byte("rzp_secret"))
	mac.Write([]byte("plink_1|" + pay + "|paid|pay_1"))
	resp, _ = f.cl.GetURL(cbURL(hex.EncodeToString(mac.Sum(nil))))
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "/lms/courses/"+f.course, resp.Header.Get("Location"))
	require.True(t, f.enrolled(t))
	require.Equal(t, "pay_1", env.Get(t, "LMS Payment", pay)["payment_id"])

	// Stripe (batch)
	batch := mkBatch(t, env, "Paid Batch", "inst@x.com", document.Doc{"paid_batch": 1, "amount": 50, "currency": "USD"})
	env.Insert(t, document.Doc{"doctype": "Stripe Settings", "gateway_name": "Main", "publishable_key": "pk", "secret_key": "sk_test"})
	env.Insert(t, document.Doc{"doctype": "Payment Gateway", "gateway": "Stripe-Main", "gateway_settings": "Stripe Settings", "gateway_controller": "Main"})
	setSettings(document.Doc{"payment_gateway": "Stripe-Main"})
	var out string
	f.cl.Call(t, "lms.lms.payments.get_payment_link", map[string]any{"doctype": "LMS Batch", "docname": batch,
		"address": billingAddress, "payment_for_certificate": 0, "country": "India"}, &out)
	require.Equal(t, "https://checkout.stripe.com/c/cs_1", out)
	require.Contains(t, gotBody, "unit_amount%5D=5000")
	var bpay string
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT name FROM lms_payment WHERE payment_for_document = $1`, batch).Scan(&bpay))
	mu.Lock()
	stripeRef = bpay
	mu.Unlock()
	resp, _ = f.cl.GetURL(payment.CallbackPath + "?payment=" + bpay + "&session_id=cs_1")
	require.Equal(t, http.StatusFound, resp.StatusCode)
	require.Equal(t, "/lms/batches/"+batch, resp.Header.Get("Location"))
	require.NoError(t, env.P.Pool.QueryRow(env.Ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, f.learner, batch).Scan(&n))
	require.Equal(t, 1, n)
}

var stripeRef string

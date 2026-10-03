package payment

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/model"
	"lms/internal/platform"
)

// callbackPath is where a gateway sends the learner back after paying.
const callbackPath = "/api/lms/payment/callback"

func registerPayments(p *platform.Platform) {
	p.Methods.Add("lms.lms.payments.get_payment_link", func(c *echo.Context, a compat.Args) (any, error) {
		var address map[string]any
		if a.Has("address") {
			if err := a.JSON("address", &address); err != nil {
				return nil, compat.Validation("address must be an object")
			}
		}
		req := linkRequest{
			Doctype: a.String("doctype"), Docname: a.String("docname"), Address: address,
			ForCertificate: compat.Truthy(a.Raw("payment_for_certificate")),
			Coupon:         a.String("coupon_code"), Country: a.String("country"),
			BaseURL: c.Scheme() + "://" + c.Request().Host,
		}
		return paymentLink(c.Request().Context(), p, req)
	})
}

type linkRequest struct {
	Doctype, Docname string
	Address          map[string]any
	ForCertificate   bool
	Coupon, Country  string
	BaseURL          string
}

func redirectURL(p *platform.Platform, doctype, docname string, forCertificate bool) string {
	switch {
	case forCertificate:
		return common.LMSRoute(p, "courses/"+docname+"/certification")
	case doctype == "LMS Course":
		return common.LMSRoute(p, "courses/"+docname)
	}
	return common.LMSRoute(p, "batches/"+docname)
}

// paymentLink ports payments.get_payment_link.
func paymentLink(ctx context.Context, p *platform.Platform, r linkRequest) (any, error) {
	user := actor.From(ctx).User
	redirect := redirectURL(p, r.Doctype, r.Docname, r.ForCertificate)
	details, err := orderSummary(ctx, p, r.Doctype, r.Docname, r.Coupon, r.Country)
	if err != nil {
		return nil, err
	}
	original := details.Float("original_amount")
	discount := details.Float("discount_amount")
	gst := details.Float("gst_applied")
	amount := original - discount
	amountWithGST := 0.0
	if gst != 0 {
		amountWithGST = amount + gst
	}
	total := amount
	if amountWithGST != 0 {
		total = amountWithGST
	}

	if alreadyHasAccess(ctx, p, user, r.Doctype, r.Docname, r.ForCertificate) {
		if _, err := saveAddress(ctx, p, user, r.Address); err != nil {
			return nil, err
		}
		return redirect, nil
	}

	// Resolve the gateway first so a misconfigured one leaves no orphan rows.
	var gw *gateway
	if total > 0 {
		if gw, err = resolveGateway(ctx, p); err != nil {
			return nil, err
		}
	}

	var result any
	err = p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		pay, err := recordPayment(ctx, p, user, r, details, amount, amountWithGST)
		if err != nil {
			return err
		}
		if total <= 0 {
			if err := p.Store.SetValue(ctx, tx, "LMS Payment", pay, document.Doc{"payment_received": 1}); err != nil {
				return err
			}
			result = redirect
			return completeEnrollment(ctx, p, user, pay, r.Doctype, r.Docname)
		}
		title := details.Str("title")
		callback := r.BaseURL + callbackPath + "?payment=" + url.QueryEscape(pay)
		link, orderID, err := gw.startCheckout(ctx, checkout{
			Payment: pay, Amount: total, Currency: details.Str("currency"),
			Title:       "Payment for " + r.Doctype + " " + title + " " + r.Docname,
			Description: document.ToString(r.Address["billing_name"]) + "'s payment for " + title,
			PayerEmail:  user, PayerName: document.ToString(r.Address["billing_name"]),
			CallbackURL: callback, CancelURL: r.BaseURL + common.LMSRoute(p, "billing/"+billingType(r)+"/"+r.Docname),
		})
		if err != nil {
			return err
		}
		result = link
		return p.Store.SetValue(ctx, tx, "LMS Payment", pay, document.Doc{"order_id": orderID})
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func billingType(r linkRequest) string {
	switch {
	case r.ForCertificate:
		return "certificate"
	case r.Doctype == "LMS Course":
		return "course"
	}
	return "batch"
}

func alreadyHasAccess(ctx context.Context, p *platform.Platform, user, doctype, docname string, forCertificate bool) bool {
	if forCertificate {
		return exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2 AND purchased_certificate = 1`, user, docname)
	}
	if doctype == "LMS Course" {
		return exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, user, docname)
	}
	return exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, user, docname)
}

// saveAddress ports payments.save_address: one billing address per user, updated in place.
func saveAddress(ctx context.Context, p *platform.Platform, user string, address map[string]any) (string, error) {
	dt := p.Reg.MustGet("Address")
	values := document.Doc{}
	for k, v := range address {
		if _, ok := dt.Field(k); ok {
			values[k] = v
		}
	}
	var title *string
	_ = db(ctx, p).QueryRow(ctx, `SELECT full_name FROM "user" WHERE name = $1`, user).Scan(&title)
	values["address_title"] = deStr(title)
	values["address_type"] = "Billing"
	values["is_primary_address"] = 1
	values["email_id"] = user
	sctx := model.Sudo(ctx)
	var existing string
	err := db(ctx, p).QueryRow(ctx, `SELECT name FROM address WHERE email_id = $1 ORDER BY creation DESC LIMIT 1`, user).Scan(&existing)
	if err == nil {
		_, err = p.Model.Update(sctx, "Address", existing, values)
		return existing, err
	}
	values["doctype"] = "Address"
	saved, err := p.Model.Insert(sctx, values)
	if err != nil {
		return "", err
	}
	return saved.Name(), nil
}

func deStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// recordPayment ports payments.record_payment.
func recordPayment(ctx context.Context, p *platform.Platform, user string, r linkRequest, details document.Doc, amount, amountWithGST float64) (string, error) {
	addr, err := saveAddress(ctx, p, user, r.Address)
	if err != nil {
		return "", err
	}
	a := document.Doc(r.Address)
	doc := document.Doc{
		"doctype": "LMS Payment", "member": user, "billing_name": a.Str("billing_name"), "address": addr,
		"amount": amount, "currency": details.Str("currency"), "discount_amount": details.Float("discount_amount"),
		"amount_with_gst": amountWithGST, "gstin": nilIfEmpty(a.Str("gstin")), "pan": nilIfEmpty(a.Str("pan")),
		"source": nilIfEmpty(a.Str("source")), "payment_for_document_type": r.Doctype, "payment_for_document": r.Docname,
		"payment_for_certificate": boolInt(r.ForCertificate), "member_consent": truthyInt(a["member_consent"]),
	}
	if r.Coupon != "" {
		doc["coupon"] = details["coupon"]
		doc["coupon_code"] = r.Coupon
		doc["original_amount"] = details.Float("original_amount")
	}
	saved, err := p.Model.Insert(model.Sudo(ctx), doc)
	if err != nil {
		return "", err
	}
	return saved.Name(), nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// asMember runs enrollment writes as the paying member (Python uses session.user).
func asMember(ctx context.Context, member string) context.Context {
	return model.Sudo(actor.With(ctx, actor.Actor{User: member, Roles: []string{"All", common.RoleStudent}}))
}

// completeEnrollment ports utils.complete_enrollment.
func completeEnrollment(ctx context.Context, p *platform.Platform, member, payment, doctype, docname string) error {
	var coupon *string
	var forCert int64
	var amount, amountWithGST *float64
	err := db(ctx, p).QueryRow(ctx, `SELECT coupon, coalesce(payment_for_certificate,0), amount::float8, amount_with_gst::float8
		FROM lms_payment WHERE name = $1`, payment).Scan(&coupon, &forCert, &amount, &amountWithGST)
	if err != nil {
		slog.Error("Payment record missing while completing enrollment", "payment", payment, "doctype", doctype, "docname", docname)
		return compat.Validation("We could not find your payment record. Please contact the administrator.")
	}
	mctx := asMember(ctx, member)
	switch {
	case forCert != 0:
		if err := enrollInCourse(mctx, p, member, docname, payment); err != nil {
			return err
		}
		if _, err := db(ctx, p).Exec(ctx, `UPDATE lms_enrollment SET purchased_certificate = 1, payment = $3 WHERE member = $1 AND course = $2`,
			member, docname, payment); err != nil {
			return err
		}
	case doctype == "LMS Course":
		if err := enrollInCourse(mctx, p, member, docname, payment); err != nil {
			return err
		}
	default:
		if err := enrollInBatch(mctx, p, member, docname, payment); err != nil {
			return err
		}
	}
	total := deF(amountWithGST)
	if total == 0 {
		total = deF(amount)
	}
	return updateCouponRedemption(ctx, p, deStr(coupon), total)
}

func deF(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}

func enrollInCourse(ctx context.Context, p *platform.Platform, member, course, payment string) error {
	// Lock the course row so concurrent callbacks see each other's enrollment.
	if _, err := db(ctx, p).Exec(ctx, `SELECT 1 FROM lms_course WHERE name = $1 FOR UPDATE`, course); err != nil {
		return err
	}
	if exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, member, course) {
		return nil
	}
	_, err := p.Model.Insert(ctx, document.Doc{"doctype": "LMS Enrollment", "member": member, "course": course, "payment": payment})
	return err
}

func enrollInBatch(ctx context.Context, p *platform.Platform, member, batch, payment string) error {
	if ok, _ := p.Store.Exists(ctx, db(ctx, p), "LMS Batch", batch); !ok {
		return compat.Validation("The specified batch does not exist.")
	}
	var source *string
	_ = db(ctx, p).QueryRow(ctx, `SELECT source FROM lms_payment WHERE name = $1`, payment).Scan(&source)
	_, err := p.Model.Insert(ctx, document.Doc{"doctype": "LMS Batch Enrollment", "member": member, "batch": batch,
		"payment": payment, "source": nilIfEmpty(deStr(source))})
	return err
}

// updateCouponRedemption ports utils.update_coupon_redemption.
func updateCouponRedemption(ctx context.Context, p *platform.Platform, coupon string, total float64) error {
	if coupon == "" {
		return nil
	}
	// The row lock holds until the transaction ends, so concurrent redemptions
	// cannot both read the same count.
	return p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var limit, count *int64
		err := tx.QueryRow(ctx, `SELECT usage_limit, redemption_count FROM lms_coupon WHERE name = $1 FOR UPDATE`, coupon).Scan(&limit, &count)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n := deref(count) + 1
		if l := deref(limit); l != 0 && n > l {
			if total == 0 {
				return compat.Validation("This coupon has reached its maximum usage limit.")
			}
			slog.Error("Coupon redeemed beyond its usage limit", "coupon", coupon, "redemptions", n, "usage_limit", l)
		}
		_, err = tx.Exec(ctx, `UPDATE lms_coupon SET redemption_count = $2, modified = now() WHERE name = $1`, coupon, n)
		return err
	})
}

var uniqueIndexDone sync.Map // *pgxpool.Pool -> bool

// ensureUniquePaymentID ports lms_payment.add_unique_payment_id_constraint: one
// gateway payment belongs to one LMS Payment. A site with duplicates keeps them
// and callbacks fall back to the row lock alone.
func ensureUniquePaymentID(ctx context.Context, p *platform.Platform) {
	if _, done := uniqueIndexDone.Load(p.Pool); done {
		return
	}
	if _, err := p.Pool.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS unique_payment_id ON lms_payment (payment_id)
		WHERE payment_id IS NOT NULL AND payment_id <> ''`); err != nil {
		slog.Error("Duplicate payment ids block a unique constraint on LMS Payment", "err", err)
		return
	}
	uniqueIndexDone.Store(p.Pool, true)
}

// updatePaymentRecord ports utils.update_payment_record for a verified gateway
// payment: it credits the LMS Payment once and enrolls the member.
func updatePaymentRecord(ctx context.Context, p *platform.Platform, payment, paymentID, orderID string) error {
	ensureUniquePaymentID(ctx, p)
	return p.Model.Tx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var received int64
		var member, doctype, docname string
		err := tx.QueryRow(ctx, `SELECT coalesce(payment_received,0), coalesce(member,''), coalesce(payment_for_document_type,''),
			coalesce(payment_for_document,'') FROM lms_payment WHERE name = $1 FOR UPDATE`, payment).Scan(&received, &member, &doctype, &docname)
		if err != nil {
			return compat.Validation("We could not find your payment record. Please contact the administrator.")
		}
		if received != 0 {
			return nil
		}
		if paymentID != "" && exists(ctx, p, `SELECT 1 FROM lms_payment WHERE payment_id = $1`, paymentID) {
			return nil // a replayed callback for money already credited elsewhere
		}
		values := document.Doc{"payment_received": 1, "payment_id": nilIfEmpty(paymentID)}
		if orderID != "" {
			values["order_id"] = orderID
		}
		// A savepoint keeps the transaction usable when another callback for the
		// same gateway payment won the unique index.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		if err := p.Store.SetValue(ctx, sp, "LMS Payment", payment, values); err != nil {
			_ = sp.Rollback(ctx)
			if compat.IsExc(err, "DuplicateEntryError") || strings.Contains(err.Error(), "unique_payment_id") {
				return nil
			}
			return err
		}
		if err := sp.Commit(ctx); err != nil {
			return err
		}
		return completeEnrollment(ctx, p, member, payment, doctype, docname)
	})
}

// paymentCallback verifies the gateway's redirect, credits the payment and sends
// the learner to the page they paid for.
func paymentCallback(p *platform.Platform) echo.HandlerFunc {
	return func(c *echo.Context) error {
		ctx := c.Request().Context()
		q := c.QueryParams()
		payment := q.Get("payment")
		var doctype, docname string
		var forCert int64
		if err := db(ctx, p).QueryRow(ctx, `SELECT coalesce(payment_for_document_type,''), coalesce(payment_for_document,''),
			coalesce(payment_for_certificate,0) FROM lms_payment WHERE name = $1`, payment).Scan(&doctype, &docname, &forCert); err != nil {
			return compat.NotFound("Payment %s not found", payment)
		}
		gw, err := resolveGateway(ctx, p)
		if err != nil {
			return err
		}
		paymentID, orderID, err := verifyCallback(ctx, gw, payment, q)
		if err != nil {
			return err
		}
		if err := updatePaymentRecord(ctx, p, payment, paymentID, orderID); err != nil {
			return err
		}
		return c.Redirect(http.StatusFound, redirectURL(p, doctype, docname, forCert != 0))
	}
}

func verifyCallback(ctx context.Context, gw *gateway, payment string, q url.Values) (string, string, error) {
	switch gw.Provider {
	case "Razorpay":
		linkID, paymentID := q.Get("razorpay_payment_link_id"), q.Get("razorpay_payment_id")
		status := q.Get("razorpay_payment_link_status")
		ref := q.Get("razorpay_payment_link_reference_id")
		if ref != payment || status != "paid" ||
			!gw.razorpaySignatureValid(linkID, ref, status, paymentID, q.Get("razorpay_signature")) {
			return "", "", compat.Validation("The payment could not be verified.")
		}
		return paymentID, linkID, nil
	case "Stripe":
		sessionID := q.Get("session_id")
		if sessionID == "" {
			return "", "", compat.Validation("The payment could not be verified.")
		}
		intent, err := gw.stripeSessionPaid(ctx, sessionID, payment)
		return intent, sessionID, err
	}
	return "", "", compat.Validation("The payment gateway %s is not supported.", gw.Name)
}

package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
	"lms/internal/store"
)

// paymentMetaFields are the LMS Payment fields get_payment_field_meta describes.
var paymentMetaFields = []string{
	"member", "billing_name", "source", "payment_for_document_type", "payment_for_document",
	"currency", "amount", "amount_with_gst", "original_amount", "discount_amount", "coupon",
	"coupon_code", "address", "gstin", "pan", "payment_id", "order_id", "member_consent",
}

var addressMetaFields = []string{"address_line1", "address_line2", "city", "state", "country", "pincode", "phone"}

func registerBilling(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.get_payment_field_meta", func(c *echo.Context, a compat.Args) (any, error) {
		return fieldMeta("LMS Payment", paymentMetaFields...), nil
	})
	p.Methods.Add("lms.lms.api.validate_billing_access", func(c *echo.Context, a compat.Args) (any, error) {
		return validateBillingAccess(c.Request().Context(), p, a.String("billing_type"), a.String("name"))
	})
	p.Methods.Add("lms.lms.utils.get_order_summary", func(c *echo.Context, a compat.Args) (any, error) {
		return orderSummary(c.Request().Context(), p, a.String("doctype"), a.String("docname"), a.String("coupon"), a.String("country"))
	})
	// The payments app is not part of this backend: the gateways it provides are
	// built in, so the Python answer for "payments not installed" never applies and
	// LMS Settings.payment_gateway is already a plain field.
	p.Methods.Add("lms.lms.doctype.lms_settings.lms_settings.check_payments_app", func(c *echo.Context, a compat.Args) (any, error) {
		return true, nil
	})
}

func db(ctx context.Context, p *platform.Platform) store.DB { return p.Model.DB(ctx) }

func exists(ctx context.Context, p *platform.Platform, query string, args ...any) bool {
	var one int
	return db(ctx, p).QueryRow(ctx, query, args...).Scan(&one) == nil
}

func setting(ctx context.Context, p *platform.Platform, field string) any {
	v, _ := p.Store.SingleValue(ctx, db(ctx, p), "LMS Settings", field)
	return v
}

// validateBillingAccess ports api.validate_billing_access.
func validateBillingAccess(ctx context.Context, p *platform.Platform, billingType, name string) (any, error) {
	doctype := "LMS Course"
	if billingType == "batch" {
		doctype = "LMS Batch"
	}
	user := actor.From(ctx).User
	access, message := verifyBillingAccess(ctx, p, doctype, name, billingType, user)

	var address any
	row := document.Doc{}
	var n, title, l1, l2, city, state, country, pin, phone *string
	err := db(ctx, p).QueryRow(ctx, `SELECT name, address_title, address_line1, address_line2, city, state, country, pincode, phone
		FROM address WHERE email_id = $1 ORDER BY creation LIMIT 1`, user).Scan(&n, &title, &l1, &l2, &city, &state, &country, &pin, &phone)
	if err == nil {
		for k, v := range map[string]*string{"name": n, "billing_name": title, "address_line1": l1, "address_line2": l2,
			"city": city, "state": state, "country": country, "pincode": pin, "phone": phone} {
			if v != nil {
				row[k] = *v
			} else {
				row[k] = nil
			}
		}
		address = row
	}

	meta := fieldMeta("LMS Payment", paymentMetaFields...)
	for k, v := range fieldMeta("Address", addressMetaFields...) {
		meta[k] = v
	}
	var hasQRIS bool
	_ = db(ctx, p).QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM qris_payment_methods WHERE is_active = TRUE AND deleted_at IS NULL)`).Scan(&hasQRIS)

	return map[string]any{
		"access":             access,
		"message":            message,
		"address":            address,
		"billing_field_meta": meta,
		"has_qris_methods":   hasQRIS,
	}, nil
}

func verifyBillingAccess(ctx context.Context, p *platform.Platform, doctype, name, billingType, user string) (bool, string) {
	if user == "" || user == "Guest" {
		return false, "Please login to continue with payment."
	}
	if billingType != "course" && billingType != "batch" && billingType != "certificate" {
		return false, "Module is incorrect."
	}
	if ok, _ := p.Store.Exists(ctx, db(ctx, p), doctype, name); !ok {
		return false, "Module Name is incorrect or does not exist."
	}
	access, message := true, ""
	switch billingType {
	case "course":
		if exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE member = $1 AND course = $2`, user, name) {
			access, message = false, "You are already enrolled for this course."
		}
	case "batch":
		if exists(ctx, p, `SELECT 1 FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, user, name) {
			access, message = false, "You are already enrolled for this batch."
		}
		if batchSoldOut(ctx, p, name) {
			access, message = false, "Batch is sold out."
		}
		var start *time.Time
		_ = db(ctx, p).QueryRow(ctx, `SELECT start_date FROM lms_batch WHERE name = $1`, name).Scan(&start)
		if start != nil && start.Format("2006-01-02") < time.Now().Format("2006-01-02") {
			access, message = false, "Batch has already started."
		}
	case "certificate":
		if exists(ctx, p, `SELECT 1 FROM lms_enrollment WHERE course = $1 AND member = $2 AND purchased_certificate = 1`, name, user) {
			access, message = false, "You have already purchased the certificate for this course."
		}
	}
	return access, message
}

func batchSoldOut(ctx context.Context, p *platform.Platform, batch string) bool {
	var seats, students int64
	_ = db(ctx, p).QueryRow(ctx, `SELECT coalesce(seat_count, 0) FROM lms_batch WHERE name = $1`, batch).Scan(&seats)
	_ = db(ctx, p).QueryRow(ctx, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1`, batch).Scan(&students)
	return seats <= students
}

// orderSummary ports utils.get_order_summary.
func orderSummary(ctx context.Context, p *platform.Platform, doctype, docname, coupon, country string) (document.Doc, error) {
	var details document.Doc
	var err error
	if doctype == "LMS Course" {
		details, err = paidCourseDetails(ctx, p, docname)
	} else {
		details, err = paidBatchDetails(ctx, p, docname)
	}
	if err != nil {
		return nil, err
	}
	amount, currency, err := checkMulticurrency(ctx, p, details.Float("amount"), details.Str("currency"), country, details.Float("amount_usd"))
	if err != nil {
		return nil, err
	}
	details["amount"], details["currency"] = amount, currency
	details["original_amount"] = amount
	details["original_amount_formatted"] = fmtMoney(ctx, p, amount, currency)

	if coupon != "" {
		discount, subtotal, name, err := applyCoupon(ctx, p, doctype, docname, coupon, amount)
		if err != nil {
			return nil, err
		}
		details["amount"] = subtotal
		details["discount_amount"] = discount
		details["discount_amount_formatted"] = fmtMoney(ctx, p, discount, currency)
		details["coupon"] = name
	}
	if currency == "INR" {
		total, gst := applyGST(ctx, p, details.Float("amount"), country)
		details["amount"], details["gst_applied"] = total, gst
		details["gst_amount_formatted"] = fmtMoney(ctx, p, gst, currency)
	}
	details["total_amount"] = details["amount"]
	details["total_amount_formatted"] = fmtMoney(ctx, p, details.Float("amount"), currency)
	return details, nil
}

func paidCourseDetails(ctx context.Context, p *platform.Platform, name string) (document.Doc, error) {
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "LMS Course",
		Fields:  []string{"title", "name", "paid_course", "paid_certificate", "course_price", "currency", "amount_usd"},
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, compat.NotFound("LMS Course %s not found", name)
	}
	d := rows[0]
	d["amount"] = d["course_price"]
	delete(d, "course_price")
	if !d.Bool("paid_course") && !d.Bool("paid_certificate") {
		return nil, compat.Validation("This course is free.")
	}
	return d, nil
}

func paidBatchDetails(ctx context.Context, p *platform.Platform, name string) (document.Doc, error) {
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "LMS Batch",
		Fields:  []string{"title", "name", "paid_batch", "amount", "currency", "amount_usd"},
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, compat.NotFound("LMS Batch %s not found", name)
	}
	if !rows[0].Bool("paid_batch") {
		return nil, compat.Validation("To join this batch, please contact the Administrator.")
	}
	return rows[0], nil
}

// checkMulticurrency ports utils.check_multicurrency.
func checkMulticurrency(ctx context.Context, p *platform.Platform, amount float64, currency, country string, amountUSD float64) (float64, string, error) {
	settings, err := p.Store.GetSingle(ctx, db(ctx, p), "LMS Settings")
	if err != nil {
		return 0, "", err
	}
	var exceptions []string
	for _, row := range settings.Children("exception_country") {
		exceptions = append(exceptions, row.Str("country"))
	}
	user := actor.From(ctx).User
	if country == "" {
		_ = db(ctx, p).QueryRow(ctx, `SELECT coalesce(country,'') FROM address WHERE email_id = $1 ORDER BY creation LIMIT 1`, user).Scan(&country)
	}
	if country == "" {
		_ = db(ctx, p).QueryRow(ctx, `SELECT coalesce(country,'') FROM "user" WHERE name = $1`, user).Scan(&country)
	}
	if country == "" || contains(exceptions, country) {
		return amount, currency, nil
	}
	if !settings.Bool("show_usd_equivalent") || currency == "USD" {
		return amount, currency, nil
	}
	if amountUSD != 0 {
		return amountUSD, "USD", nil
	}
	rate, err := exchangeRate(ctx, currency, "USD")
	if err != nil {
		return 0, "", err
	}
	amount = math.Round(amount*rate*100) / 100
	if settings.Bool("apply_rounding") && math.Mod(amount, 100) != 0 {
		amount = amount + 100 - math.Mod(amount, 100)
	}
	return math.RoundToEven(amount), "USD", nil
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

// exchangeRateURL is the Frankfurter endpoint (a var so tests can point it elsewhere).
var exchangeRateURL = "https://api.frankfurter.app/latest"

func exchangeRate(ctx context.Context, source, target string) (float64, error) {
	u := exchangeRateURL + "?from=" + url.QueryEscape(source) + "&to=" + url.QueryEscape(target)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, compat.Validation("Could not fetch the exchange rate for %s", source)
	}
	defer resp.Body.Close()
	var out struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Rates[target] == 0 {
		return 0, compat.Validation("Could not fetch the exchange rate for %s", source)
	}
	return out.Rates[target], nil
}

// applyGST ports utils.apply_gst.
func applyGST(ctx context.Context, p *platform.Platform, amount float64, country string) (float64, float64) {
	if country == "" {
		_ = db(ctx, p).QueryRow(ctx, `SELECT coalesce(country,'') FROM "user" WHERE name = $1`, actor.From(ctx).User).Scan(&country)
	}
	gst := 0.0
	if document.ToInt(setting(ctx, p, "apply_gst")) != 0 && country == "India" {
		gst = amount * 0.18
		amount += gst
	}
	return amount, gst
}

// applyCoupon ports utils.apply_coupon; reads bypass permissions like frappe.db.*.
func applyCoupon(ctx context.Context, p *platform.Platform, doctype, docname, code string, base float64) (float64, float64, string, error) {
	var (
		name, discountType string
		expires            *time.Time
		usageLimit, count  *int64
		pct, fixed         *int64
	)
	err := db(ctx, p).QueryRow(ctx, `SELECT name, expires_on, usage_limit, redemption_count, coalesce(discount_type,''),
		percentage_discount, fixed_amount_discount FROM lms_coupon WHERE code = $1 AND enabled = 1 ORDER BY creation LIMIT 1`, code).
		Scan(&name, &expires, &usageLimit, &count, &discountType, &pct, &fixed)
	if err != nil {
		return 0, 0, "", compat.Validation("The coupon code '%s' is invalid.", code)
	}
	if expires != nil && expires.Format("2006-01-02") < time.Now().Format("2006-01-02") {
		return 0, 0, "", compat.Validation("This coupon has expired.")
	}
	if deref(usageLimit) != 0 && deref(count) >= deref(usageLimit) {
		return 0, 0, "", compat.Validation("This coupon has reached its maximum usage limit.")
	}
	if !exists(ctx, p, `SELECT 1 FROM lms_coupon_item WHERE parent = $1 AND reference_doctype = $2 AND reference_name = $3`, name, doctype, docname) {
		kind := "Batch"
		if doctype == "LMS Course" {
			kind = "Course"
		}
		return 0, 0, "", compat.Validation("This coupon is not applicable to this %s.", kind)
	}
	discount := 0.0
	switch discountType {
	case "Percentage":
		discount = base * float64(deref(pct)) / 100
	case "Fixed Amount":
		discount = base - float64(deref(fixed))
	}
	return discount, math.Max(base-discount, 0), name, nil
}

func deref(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// knownSymbols covers the common currencies when no Currency record carries a symbol.
var knownSymbols = map[string]string{"INR": "₹", "USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "IDR": "Rp"}

// fmtMoney ports frappe.utils.fmt_money(amount, 0, currency).
func fmtMoney(ctx context.Context, p *platform.Platform, amount float64, currency string) string {
	symbol, numberFormat := "", ""
	if currency != "" {
		var sym, nf *string
		_ = db(ctx, p).QueryRow(ctx, `SELECT symbol, number_format FROM currency WHERE name = $1`, currency).Scan(&sym, &nf)
		if sym != nil {
			symbol = *sym
		}
		if nf != nil {
			numberFormat = *nf
		}
		if symbol == "" {
			symbol = knownSymbols[currency]
		}
		if symbol == "" {
			symbol = currency
		}
	}
	if numberFormat == "" {
		numberFormat = "#,###.##"
		if currency == "INR" {
			numberFormat = "#,##,###.##"
		}
	}
	s := groupDigits(fmt.Sprintf("%.0f", math.Abs(amount)), numberFormat)
	if amount < 0 && s != "0" {
		s = "-" + s
	}
	if symbol == "" {
		return s
	}
	return symbol + " " + s
}

func groupDigits(digits, numberFormat string) string {
	sep := ","
	switch {
	case strings.HasPrefix(numberFormat, "#.###"):
		sep = "."
	case strings.HasPrefix(numberFormat, "# ###"):
		sep = " "
	case strings.HasPrefix(numberFormat, "#'###"):
		sep = "'"
	case strings.HasPrefix(numberFormat, "####"):
		return digits
	}
	indian := strings.HasPrefix(numberFormat, "#,##,###")
	if len(digits) <= 3 {
		return digits
	}
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	group := 3
	if indian {
		group = 2
	}
	var parts []string
	for len(head) > group {
		parts = append([]string{head[len(head)-group:]}, parts...)
		head = head[:len(head)-group]
	}
	parts = append([]string{head}, parts...)
	return strings.Join(append(parts, tail), sep)
}

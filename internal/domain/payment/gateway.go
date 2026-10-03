package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/platform"
)

// Gateway REST endpoints (vars so tests can point them at stub servers).
var (
	razorpayAPI = "https://api.razorpay.com/v1"
	stripeAPI   = "https://api.stripe.com/v1"
)

const gatewayNotConfigured = "No payment gateway is configured. Please contact the administrator."

// gateway is a configured checkout provider.
type gateway struct {
	Name     string // Payment Gateway name (LMS Settings.payment_gateway)
	Provider string // "Razorpay" or "Stripe"
	Key      string // Razorpay key id / Stripe publishable key
	Secret   string // Razorpay key secret / Stripe secret key
}

// checkout is what a provider needs to start a payment.
type checkout struct {
	Payment     string
	Amount      float64
	Currency    string
	Title       string
	Description string
	PayerEmail  string
	PayerName   string
	CallbackURL string
	CancelURL   string
}

// resolveGateway ports payments.get_controller/validate_payment_gateway: the
// configured Payment Gateway and the credentials of its settings document.
func resolveGateway(ctx context.Context, p *platform.Platform) (*gateway, error) {
	name := document.ToString(setting(ctx, p, "payment_gateway"))
	if name == "" {
		return nil, compat.Validation(gatewayNotConfigured)
	}
	gw, err := p.Store.Get(ctx, db(ctx, p), "Payment Gateway", name)
	if err != nil {
		return nil, compat.Validation("The configured payment gateway %s does not exist. Please contact the administrator.", name)
	}
	settingsDoctype, settingsName := name+" Settings", ""
	if gw.Str("gateway_controller") != "" {
		settingsDoctype, settingsName = gw.Str("gateway_settings"), gw.Str("gateway_controller")
	}
	dt, ok := p.Reg.Get(settingsDoctype)
	if !ok {
		return nil, compat.Validation("%s Settings not found", name)
	}
	var s document.Doc
	if dt.IsSingle {
		s, err = p.Store.GetSingle(ctx, db(ctx, p), settingsDoctype)
	} else {
		s, err = p.Store.Get(ctx, db(ctx, p), settingsDoctype, settingsName)
	}
	if err != nil {
		return nil, compat.Validation("%s Settings not found", name)
	}
	g := &gateway{Name: name}
	switch settingsDoctype {
	case "Razorpay Settings":
		g.Provider, g.Key, g.Secret = "Razorpay", s.Str("api_key"), s.Str("api_secret")
	case "Stripe Settings":
		g.Provider, g.Key, g.Secret = "Stripe", s.Str("publishable_key"), s.Str("secret_key")
	default:
		return nil, compat.Validation("The payment gateway %s is not supported.", name)
	}
	if g.Secret == "" || (g.Provider == "Razorpay" && g.Key == "") {
		return nil, compat.Validation("%s is not configured. Please contact the administrator.", settingsDoctype)
	}
	return g, nil
}

// zeroDecimal lists currencies the gateways take in whole units.
var zeroDecimal = map[string]bool{"BIF": true, "CLP": true, "DJF": true, "GNF": true, "JPY": true, "KMF": true,
	"KRW": true, "MGA": true, "PYG": true, "RWF": true, "UGX": true, "VND": true, "VUV": true, "XAF": true, "XOF": true, "XPF": true}

func minorUnits(amount float64, currency string) int64 {
	if zeroDecimal[strings.ToUpper(currency)] {
		return int64(math.Round(amount))
	}
	return int64(math.Round(amount * 100))
}

// startCheckout creates the provider-side order and returns (checkout URL, order id).
func (g *gateway) startCheckout(ctx context.Context, c checkout) (string, string, error) {
	if g.Provider == "Razorpay" {
		return g.razorpayLink(ctx, c)
	}
	return g.stripeSession(ctx, c)
}

func (g *gateway) razorpayLink(ctx context.Context, c checkout) (string, string, error) {
	body, _ := json.Marshal(map[string]any{
		"amount": minorUnits(c.Amount, c.Currency), "currency": c.Currency, "description": c.Title,
		"reference_id": c.Payment, "customer": map[string]any{"name": c.PayerName, "email": c.PayerEmail},
		"notify": map[string]any{"email": false, "sms": false}, "callback_url": c.CallbackURL, "callback_method": "get",
		"notes": map[string]any{"payment": c.Payment},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, razorpayAPI+"/payment_links", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.SetBasicAuth(g.Key, g.Secret)
	req.Header.Set("Content-Type", "application/json")
	var out struct {
		ID       string `json:"id"`
		ShortURL string `json:"short_url"`
	}
	if err := doJSON(req, &out); err != nil {
		return "", "", err
	}
	return out.ShortURL, out.ID, nil
}

func (g *gateway) stripeSession(ctx context.Context, c checkout) (string, string, error) {
	form := url.Values{
		"mode":                                   {"payment"},
		"success_url":                            {c.CallbackURL + "&session_id={CHECKOUT_SESSION_ID}"},
		"cancel_url":                             {c.CancelURL},
		"client_reference_id":                    {c.Payment},
		"customer_email":                         {c.PayerEmail},
		"metadata[payment]":                      {c.Payment},
		"line_items[0][quantity]":                {"1"},
		"line_items[0][price_data][currency]":    {strings.ToLower(c.Currency)},
		"line_items[0][price_data][unit_amount]": {strconv.FormatInt(minorUnits(c.Amount, c.Currency), 10)},
		"line_items[0][price_data][product_data][name]":        {c.Title},
		"line_items[0][price_data][product_data][description]": {c.Description},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, stripeAPI+"/checkout/sessions", strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+g.Secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := doJSON(req, &out); err != nil {
		return "", "", err
	}
	return out.URL, out.ID, nil
}

// stripeSessionPaid fetches a Checkout Session and returns its payment intent when paid.
func (g *gateway) stripeSessionPaid(ctx context.Context, sessionID, payment string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stripeAPI+"/checkout/sessions/"+url.PathEscape(sessionID), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+g.Secret)
	var out struct {
		PaymentStatus     string `json:"payment_status"`
		ClientReferenceID string `json:"client_reference_id"`
		PaymentIntent     any    `json:"payment_intent"`
	}
	if err := doJSON(req, &out); err != nil {
		return "", err
	}
	if out.PaymentStatus != "paid" || out.ClientReferenceID != payment {
		return "", compat.Validation("The payment was not completed.")
	}
	switch pi := out.PaymentIntent.(type) {
	case string:
		return pi, nil
	case map[string]any:
		return document.ToString(pi["id"]), nil
	}
	return sessionID, nil
}

// razorpaySignatureValid checks a payment link callback signature.
func (g *gateway) razorpaySignatureValid(linkID, reference, status, paymentID, signature string) bool {
	mac := hmac.New(sha256.New, []byte(g.Secret))
	mac.Write([]byte(linkID + "|" + reference + "|" + status + "|" + paymentID))
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature))
}

func doJSON(req *http.Request, dst any) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return compat.Validation("Could not reach the payment gateway. Please try again.")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return compat.Validation("The payment gateway refused the request: %s", gatewayError(body, resp.StatusCode))
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("payment gateway response: %w", err)
	}
	return nil
}

func gatewayError(body []byte, status int) string {
	var e struct {
		Error struct {
			Description string `json:"description"`
			Message     string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil {
		if e.Error.Description != "" {
			return e.Error.Description
		}
		if e.Error.Message != "" {
			return e.Error.Message
		}
	}
	return "HTTP " + strconv.Itoa(status)
}

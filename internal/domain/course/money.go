package course

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/platform"
)

// knownSymbols covers common currencies when no Currency record carries a symbol.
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
	if len(digits) <= 3 {
		return digits
	}
	head, tail := digits[:len(digits)-3], digits[len(digits)-3:]
	group := 3
	if strings.HasPrefix(numberFormat, "#,##,###") {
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

var httpClient = &http.Client{Timeout: 10 * time.Second}

// Endpoints are vars so tests can point them elsewhere.
var (
	exchangeRateURL = "https://api.frankfurter.app/latest"
	ipLookupURL     = "http://ip-api.com/json/"
)

// checkMulticurrency ports utils.check_multicurrency. The country lookup only
// matters when a conversion could happen, so it runs after the cheap checks
// (same result as Python, without a network call per card).
func checkMulticurrency(ctx context.Context, p *platform.Platform, ip string, amount float64, currency string, amountUSD float64) (float64, string, error) {
	settings, err := p.Store.GetSingle(ctx, db(ctx, p), "LMS Settings")
	if err != nil {
		return 0, "", err
	}
	if !settings.Bool("show_usd_equivalent") || currency == "USD" {
		return amount, currency, nil
	}
	exceptions := map[string]bool{}
	for _, row := range settings.Children("exception_country") {
		exceptions[row.Str("country")] = true
	}
	q := db(ctx, p)
	user := actor.From(ctx).User
	country := scalar(ctx, q, `SELECT country FROM address WHERE email_id = $1 ORDER BY creation LIMIT 1`, user)
	if country == "" {
		country = scalar(ctx, q, `SELECT country FROM "user" WHERE name = $1`, user)
	}
	if country == "" {
		country = countryFromIP(ctx, p, ip)
	}
	if country == "" || exceptions[country] {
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

// countryFromIP ports utils.get_country_code.
func countryFromIP(ctx context.Context, p *platform.Platform, ip string) string {
	if ip == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ipLookupURL+url.PathEscape(ip), nil)
	if err != nil {
		return ""
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		Status      string `json:"status"`
		CountryCode string `json:"countryCode"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || out.Status == "fail" {
		return ""
	}
	return scalar(ctx, db(ctx, p), `SELECT name FROM country WHERE lower(code) = lower($1) LIMIT 1`, out.CountryCode)
}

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

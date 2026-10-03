package payment

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	sq "github.com/Masterminds/squirrel"
	"github.com/labstack/echo/v5"

	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/common"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

// Ports lms/lms/email_account.py: Settings > Communication > Email Accounts,
// fronted by Moderator-gated endpoints because the role holds no DocPerm on
// Email Account.

const (
	customService           = "Custom"
	emailAccountsPageLength = 13
	settingsRole            = "Moderator"
)

// emailServiceConfig holds the host/port presets per service.
var emailServiceConfig = map[string]map[string]any{
	"Frappe Mail": {
		"use_imap": 0, "use_ssl": 0, "validate_ssl_certificate": 0, "use_starttls": 0,
		"email_server": nil, "incoming_port": 0, "always_use_account_email_id_as_sender": 1,
		"use_tls": 0, "use_ssl_for_outgoing": 0, "smtp_server": nil, "smtp_port": nil,
		"no_smtp_authentication": 0,
	},
	"GMail":       {"email_server": "imap.gmail.com", "use_ssl": 1, "smtp_server": "smtp.gmail.com"},
	"Outlook.com": {"email_server": "imap-mail.outlook.com", "use_ssl": 1, "smtp_server": "smtp-mail.outlook.com"},
	"Sendgrid":    {"smtp_server": "smtp.sendgrid.net", "smtp_port": 587},
	"SparkPost":   {"smtp_server": "smtp.sparkpostmail.com"},
	"Yahoo Mail":  {"email_server": "imap.mail.yahoo.com", "use_ssl": 1, "smtp_server": "smtp.mail.yahoo.com", "smtp_port": 587},
	"Yandex.Mail": {"email_server": "imap.yandex.com", "use_ssl": 1, "smtp_server": "smtp.yandex.com", "smtp_port": 587},
}

var (
	stringFields = []string{"email_id", "email_account_name", "password", "api_key", "api_secret",
		"frappe_mail_site", "email_server", "smtp_server", "login"}
	portFields     = []string{"incoming_port", "smtp_port"}
	defaultFields  = map[string]string{"incoming": "default_incoming", "outgoing": "default_outgoing"}
	enabledFields  = map[string]string{"incoming": "enable_incoming", "outgoing": "enable_outgoing"}
	accountFields  = []string{"name", "email_account_name", "email_id", "service", "frappe_mail_site", "enable_incoming", "enable_outgoing", "default_incoming", "default_outgoing", "email_server", "incoming_port", "smtp_server", "smtp_port", "use_imap", "use_ssl", "use_ssl_for_outgoing", "login_id", "login_id_is_different"}
	writableString = []string{"email_id", "email_server", "smtp_server", "frappe_mail_site", "login_id"}
	writableCheck  = []string{"enable_incoming", "enable_outgoing", "default_incoming", "default_outgoing",
		"use_imap", "use_ssl", "use_ssl_for_outgoing", "use_tls", "login_id_is_different"}
	writableCredential = []string{"password", "api_key", "api_secret"}
)

func registerEmailAccount(p *platform.Platform) {
	gated := func(fn func(ctx context.Context, a compat.Args) (any, error)) compat.Handler {
		return func(c *echo.Context, a compat.Args) (any, error) {
			if err := common.OnlyFor(common.Actor(c), settingsRole); err != nil {
				return nil, err
			}
			return fn(c.Request().Context(), a)
		}
	}
	p.Methods.Add("lms.lms.email_account.create_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		return createEmailAccount(ctx, p, a.Raw("data"))
	}))
	p.Methods.Add("lms.lms.email_account.set_default_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		return setDefaultEmailAccount(ctx, p, rawOr(a, "email_account"), rawOr(a, "kind"))
	}))
	p.Methods.Add("lms.lms.email_account.get_email_accounts", gated(func(ctx context.Context, a compat.Args) (any, error) {
		return getEmailAccounts(ctx, p, rawOr(a, "search"), a.Raw("start"))
	}))
	p.Methods.Add("lms.lms.email_account.get_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		name, err := requireAccount(ctx, p, a.Raw("name"))
		if err != nil {
			return nil, err
		}
		return accountRow(ctx, p, name)
	}))
	p.Methods.Add("lms.lms.email_account.update_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		return updateEmailAccount(ctx, p, a.Raw("name"), a.Raw("data"))
	}))
	p.Methods.Add("lms.lms.email_account.rename_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		return renameEmailAccount(ctx, p, a.Raw("name"), a.Raw("new_name"))
	}))
	p.Methods.Add("lms.lms.email_account.delete_email_account", gated(func(ctx context.Context, a compat.Args) (any, error) {
		name, err := requireAccount(ctx, p, a.Raw("name"))
		if err != nil {
			return nil, err
		}
		return name, p.Model.Delete(model.Sudo(ctx), "Email Account", name)
	}))
	// Email Account names itself from email_account_name; fall back to the address.
	p.Hooks.On("Email Account", hooks.BeforeInsert, func(hc *hooks.Ctx) error {
		if strings.TrimSpace(hc.Doc.Str("email_account_name")) == "" {
			hc.Doc["email_account_name"] = hc.Doc.Str("email_id")
		}
		return nil
	})
}

// rawOr returns the raw argument, or "" when absent (the Python default).
func rawOr(a compat.Args, k string) any {
	if v, ok := a[k]; ok {
		return v
	}
	return ""
}

func asObject(v any) (map[string]any, error) {
	if s, ok := v.(string); ok && strings.HasPrefix(strings.TrimSpace(s), "{") {
		var m map[string]any
		if err := compat.DecodeInto(s, &m); err == nil {
			return m, nil
		}
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, compat.Validation("data must be an object")
	}
	// A JSON request body decodes numbers as json.Number; the validators
	// below speak float64 (what a JSON-string argument decodes to).
	out := make(map[string]any, len(m))
	for k, x := range m {
		out[k] = plainNumber(x)
	}
	return out, nil
}

func plainNumber(v any) any {
	if n, ok := v.(json.Number); ok {
		if f, err := n.Float64(); err == nil {
			return f
		}
	}
	return v
}

func validateInput(data map[string]any) (string, error) {
	svc, has := data["service"]
	if !has || svc == nil {
		svc = ""
	}
	service, ok := svc.(string)
	if !ok {
		return "", compat.Validation("service must be a string")
	}
	if _, known := emailServiceConfig[service]; !known && service != customService {
		if service == "" {
			service = "''"
		}
		return "", compat.Validation("Email service %s is not supported", service)
	}
	for _, f := range stringFields {
		if v, ok := data[f]; ok && v != nil {
			if _, isStr := v.(string); !isStr {
				return "", compat.Validation("%s must be a string", f)
			}
		}
	}
	for _, f := range portFields {
		if err := validatePort(f, data[f]); err != nil {
			return "", err
		}
	}
	return service, nil
}

func validatePort(field string, v any) error {
	var s string
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
		s = x
	case float64:
		if x != float64(int64(x)) {
			return compat.Validation("%s must be a port number", field)
		}
		s = strconv.FormatInt(int64(x), 10)
	default:
		return compat.Validation("%s must be a port number", field)
	}
	n, err := strconv.Atoi(s)
	if err != nil || !isDigits(s) || n < 1 || n > 65535 {
		return compat.Validation("%s must be a port number between 1 and 65535", field)
	}
	return nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func truthyInt(v any) int {
	if compat.Truthy(v) {
		return 1
	}
	return 0
}

func orNil(v any) any {
	if v == nil || v == "" || v == float64(0) {
		return nil
	}
	return v
}

func createEmailAccount(ctx context.Context, p *platform.Platform, raw any) (any, error) {
	data, err := asObject(raw)
	if err != nil {
		return nil, err
	}
	service, err := validateInput(data)
	if err != nil {
		return nil, err
	}
	storedService := service
	if service == customService {
		storedService = ""
	}
	doc := document.Doc{
		"doctype": "Email Account", "email_id": data["email_id"], "email_account_name": data["email_account_name"],
		"service": storedService, "enable_incoming": truthyInt(data["enable_incoming"]),
		"enable_outgoing": truthyInt(data["enable_outgoing"]), "default_incoming": truthyInt(data["default_incoming"]),
		"default_outgoing": truthyInt(data["default_outgoing"]), "email_sync_option": "ALL",
		"initial_sync_count": "100", "track_email_status": 1, "use_tls": 1, "use_imap": 1, "smtp_port": 587,
	}
	for k, v := range emailServiceConfig[service] {
		doc[k] = v
	}
	if service == "Frappe Mail" {
		doc["api_key"], doc["api_secret"], doc["frappe_mail_site"] = data["api_key"], data["api_secret"], data["frappe_mail_site"]
	} else {
		if service == customService {
			applyCustomServer(doc, data)
		}
		if compat.Truthy(data["enable_incoming"]) {
			doc["imap_folder"] = []any{map[string]any{"append_to": "Communication", "folder_name": "INBOX"}}
		}
		doc["password"] = data["password"]
	}
	out, err := p.Model.Insert(model.Sudo(ctx), doc)
	if err != nil {
		return nil, compat.Validation("%s", err.Error())
	}
	return out.Name(), nil
}

func applyCustomServer(doc document.Doc, data map[string]any) {
	doc["email_server"] = data["email_server"]
	doc["incoming_port"] = orNil(data["incoming_port"])
	doc["smtp_server"] = data["smtp_server"]
	doc["smtp_port"] = data["smtp_port"]
	if orNil(doc["smtp_port"]) == nil {
		doc["smtp_port"] = 587
	}
	doc["use_imap"] = truthyInt(data["use_imap"])
	doc["use_ssl"] = truthyInt(data["use_ssl"])
	doc["use_ssl_for_outgoing"] = truthyInt(data["use_ssl_for_outgoing"])
	doc["use_tls"] = 1 - doc["use_ssl_for_outgoing"].(int)
	if login, _ := data["login"].(string); login != "" && login != data["email_id"] {
		doc["login_id_is_different"] = 1
		doc["login_id"] = login
	}
}

func validateName(v any, label string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", compat.Validation("%s must be a string", label)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", compat.Validation("%s is required", label)
	}
	return s, nil
}

func requireAccount(ctx context.Context, p *platform.Platform, v any) (string, error) {
	name, err := validateName(v, "email_account")
	if err != nil {
		return "", err
	}
	if ok, _ := p.Store.Exists(ctx, db(ctx, p), "Email Account", name); !ok {
		return "", compat.NotFound("Email Account %s does not exist", name)
	}
	return name, nil
}

func setDefaultEmailAccount(ctx context.Context, p *platform.Platform, accountV, kindV any) (any, error) {
	account, ok1 := accountV.(string)
	kind, ok2 := kindV.(string)
	if !ok1 || !ok2 {
		return nil, compat.Validation("email_account and kind must be strings")
	}
	field, ok := defaultFields[kind]
	if !ok {
		return nil, compat.Validation("kind must be 'incoming' or 'outgoing'")
	}
	if account != "" {
		name, err := requireAccount(ctx, p, account)
		if err != nil {
			return nil, err
		}
		account = name
		v, _ := p.Store.Value(ctx, db(ctx, p), "Email Account", account, enabledFields[kind])
		if document.ToInt(v) == 0 {
			return nil, compat.Validation("Enable %s on %s before making it the default.", kind, account)
		}
	}
	// field comes from the fixed defaultFields map, never from the request.
	_, err := db(ctx, p).Exec(ctx, `UPDATE email_account SET `+store.QI(field)+` = 0 WHERE `+store.QI(field)+` = 1 AND name <> $1`, account)
	if err != nil {
		return nil, err
	}
	if account != "" {
		if err := p.Store.SetValue(ctx, db(ctx, p), "Email Account", account, document.Doc{field: 1}); err != nil {
			return nil, err
		}
	}
	return map[string]any{"email_account": account, "kind": kind}, nil
}

func getEmailAccounts(ctx context.Context, p *platform.Platform, searchV, startV any) (any, error) {
	search, ok := searchV.(string)
	if !ok {
		return nil, compat.Validation("search must be a string")
	}
	start := 0
	switch s := plainNumber(startV).(type) {
	case nil:
	case float64:
		if s < 0 || s != float64(int64(s)) {
			return nil, compat.Validation("start must be a number")
		}
		start = int(s)
	case string:
		if s != "" {
			if !isDigits(s) {
				return nil, compat.Validation("start must be a number")
			}
			start, _ = strconv.Atoi(s)
		}
	default:
		return nil, compat.Validation("start must be a number")
	}
	where := sq.And{sq.Expr(`coalesce("email_account"."email_id", '') NOT LIKE '%example%'`)}
	if term := strings.TrimSpace(search); term != "" {
		like := "%" + term + "%"
		where = append(where, sq.Or{sq.Expr(`"email_account"."email_account_name" ILIKE ?`, like), sq.Expr(`"email_account"."email_id" ILIKE ?`, like)})
	}
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "Email Account", Fields: accountFields,
		Where: where, OrderBy: "email_account_name asc", Start: start, Limit: emailAccountsPageLength})
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []document.Doc{}
	}
	return rows, nil
}

func accountRow(ctx context.Context, p *platform.Platform, name string) (document.Doc, error) {
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "Email Account", Fields: accountFields,
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func validateCheck(field string, v any) (int, error) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case float64:
		if x == 0 || x == 1 {
			return int(x), nil
		}
	case string:
		if t := strings.TrimSpace(x); t == "0" || t == "1" {
			return int(t[0] - '0'), nil
		}
	}
	return 0, compat.Validation("%s must be 0 or 1", field)
}

func validatedUpdate(raw any) (document.Doc, error) {
	data, err := asObject(raw)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{"service": true}
	for _, group := range [][]string{writableString, writableCheck, portFields, writableCredential} {
		for _, f := range group {
			allowed[f] = true
		}
	}
	var unknown []string
	for f := range data {
		if !allowed[f] {
			unknown = append(unknown, f)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, compat.Validation("Email accounts cannot be updated through %s", strings.Join(unknown, ", "))
	}
	values := document.Doc{}
	for _, f := range writableString {
		v, ok := data[f]
		if !ok {
			continue
		}
		s, isStr := v.(string)
		if v != nil && !isStr {
			return nil, compat.Validation("%s must be a string", f)
		}
		values[f] = s
	}
	for _, f := range writableCheck {
		if v, ok := data[f]; ok {
			n, err := validateCheck(f, v)
			if err != nil {
				return nil, err
			}
			values[f] = n
		}
	}
	for _, f := range portFields {
		v, ok := data[f]
		if !ok {
			continue
		}
		if err := validatePort(f, v); err != nil {
			return nil, err
		}
		values[f] = orNil(v)
	}
	if v, ok := data["service"]; ok {
		s, isStr := v.(string)
		if !isStr {
			return nil, compat.Validation("service must be a string")
		}
		if s == customService {
			s = ""
		}
		if _, known := emailServiceConfig[s]; s != "" && !known {
			return nil, compat.Validation("Email service %s is not supported", s)
		}
		values["service"] = s
	}
	for _, f := range writableCredential {
		v, ok := data[f]
		if !ok {
			continue
		}
		s, isStr := v.(string)
		if v != nil && !isStr {
			return nil, compat.Validation("%s must be a string", f)
		}
		if s != "" { // a blank credential is a form that was never given one
			values[f] = s
		}
	}
	return values, nil
}

func updateEmailAccount(ctx context.Context, p *platform.Platform, nameV, raw any) (any, error) {
	name, err := requireAccount(ctx, p, nameV)
	if err != nil {
		return nil, err
	}
	values, err := validatedUpdate(raw)
	if err != nil {
		return nil, err
	}
	if _, err := p.Model.Update(model.Sudo(ctx), "Email Account", name, values); err != nil {
		return nil, err
	}
	return accountRow(ctx, p, name)
}

func renameEmailAccount(ctx context.Context, p *platform.Platform, nameV, newV any) (any, error) {
	account, err := requireAccount(ctx, p, nameV)
	if err != nil {
		return nil, err
	}
	target, err := validateName(newV, "new_name")
	if err != nil {
		return nil, err
	}
	if target == account {
		return account, nil
	}
	if ok, _ := p.Store.Exists(ctx, db(ctx, p), "Email Account", target); ok {
		return nil, compat.Duplicate("Email Account %s already exists", target)
	}
	if err := p.Model.Rename(model.Sudo(ctx), "Email Account", account, target); err != nil {
		return nil, err
	}
	// The account name is also the autoname source; keep them in step.
	if err := p.Store.SetValue(ctx, db(ctx, p), "Email Account", target, document.Doc{"email_account_name": target}); err != nil {
		return nil, err
	}
	return target, nil
}

// defaultOutgoing returns the default, enabled outgoing Email Account (nil when none).
func defaultOutgoing(ctx context.Context, p *platform.Platform) (document.Doc, error) {
	rows, err := p.Store.List(ctx, db(ctx, p), store.ListQuery{Doctype: "Email Account", Fields: []string{"*"},
		Filters: store.Eq(map[string]any{"default_outgoing": 1, "enable_outgoing": 1}), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

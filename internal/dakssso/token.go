// Package dakssso implements single sign-on from dak.co.id (spec §3.1):
// a one-time HMAC-SHA256 token carried in the query string.
package dakssso

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

// ErrInvalid is returned for every rejected token; the reason is not exposed.
var ErrInvalid = errors.New("invalid sso token")

// Claims is the token payload.
type Claims struct {
	V     int    `json:"v"`
	Aud   string `json:"aud"`
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Iat   int64  `json:"iat"`
	Exp   int64  `json:"exp"`
	Nonce string `json:"nonce"`
}

// iatSkew is how far in the future iat may be (clock skew).
const iatSkew = 30

// maxLifetime caps exp-iat; the issuer uses 60 s, this leaves a margin.
const maxLifetime = 300

var b64 = base64.RawURLEncoding

func mac(data, secret string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(data))
	return h.Sum(nil)
}

// Sign builds a token for payloadJSON exactly as the issuer does.
func Sign(payloadJSON, secret string) string {
	p := b64.EncodeToString([]byte(payloadJSON))
	return p + "." + b64.EncodeToString(mac(p, secret))
}

// Verify checks format, signature, version, audience, time window and email
// (rules 1–5 of spec §3.1). Nonce reuse (rule 6) is the caller's job.
func Verify(token, secret, audience string, now time.Time) (Claims, error) {
	var c Claims
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return c, ErrInvalid
	}
	sig, err := b64.DecodeString(parts[1])
	if err != nil {
		return c, ErrInvalid
	}
	if !hmac.Equal(sig, mac(parts[0], secret)) {
		return c, ErrInvalid
	}
	raw, err := b64.DecodeString(parts[0])
	if err != nil {
		return c, ErrInvalid
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return Claims{}, ErrInvalid
	}
	if c.V != 1 || c.Aud != audience {
		return Claims{}, ErrInvalid
	}
	t := now.Unix()
	if c.Exp < t || c.Iat > t+iatSkew || c.Exp-c.Iat > maxLifetime {
		return Claims{}, ErrInvalid
	}
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	c.Name = strings.TrimSpace(c.Name)
	if c.Email == "" {
		return Claims{}, ErrInvalid
	}
	return c, nil
}

// SafeReturn keeps raw only when it is a local path: it must start with "/",
// must not start with "//", must not contain a backslash or a control
// character (browsers strip tab/CR/LF, so "/\t/x" would become "//x") and
// must parse without a scheme or host. Otherwise fallback.
func SafeReturn(raw, fallback string) string {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") ||
		strings.ContainsFunc(raw, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return fallback
	}
	if u, err := url.Parse(raw); err != nil || u.Scheme != "" || u.Host != "" {
		return fallback
	}
	return raw
}

package dakssso_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/dakssso"
)

// Test vector from spec §3.1 (docs/superpowers/specs/2026-10-08-dak-ecosystem-integration-design.md).
const (
	vectorSecret  = "test-secret"
	vectorPayload = `{"v":1,"aud":"lms","sub":"00000000-0000-4000-8000-000000000001","email":"budi@example.com","name":"Budi Santoso","iat":1791400000,"exp":1791400060,"nonce":"0123456789abcdef0123456789abcdef"}`
	vectorToken   = "eyJ2IjoxLCJhdWQiOiJsbXMiLCJzdWIiOiIwMDAwMDAwMC0wMDAwLTQwMDAtODAwMC0wMDAwMDAwMDAwMDEiLCJlbWFpbCI6ImJ1ZGlAZXhhbXBsZS5jb20iLCJuYW1lIjoiQnVkaSBTYW50b3NvIiwiaWF0IjoxNzkxNDAwMDAwLCJleHAiOjE3OTE0MDAwNjAsIm5vbmNlIjoiMDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWYifQ.Nb4FJ4Xqyg085UVLXkmgxsNch-4y2yIfMEZ94Zm3B6s"
)

func TestSignMatchesVector(t *testing.T) {
	require.Equal(t, vectorToken, dakssso.Sign(vectorPayload, vectorSecret))
}

func TestVerifyVector(t *testing.T) {
	c, err := dakssso.Verify(vectorToken, vectorSecret, "lms", time.Unix(1791400010, 0))
	require.NoError(t, err)
	require.Equal(t, "budi@example.com", c.Email)
	require.Equal(t, "Budi Santoso", c.Name)
	require.Equal(t, "00000000-0000-4000-8000-000000000001", c.Sub)
	require.Equal(t, "0123456789abcdef0123456789abcdef", c.Nonce)
	require.Equal(t, int64(1791400060), c.Exp)
}

func payload(v int, aud, email string, iat, exp int64) string {
	return fmt.Sprintf(`{"v":%d,"aud":%q,"sub":"s1","email":%q,"name":"X Y","iat":%d,"exp":%d,"nonce":"0123456789abcdef0123456789abcdef"}`, v, aud, email, iat, exp)
}

func TestVerifyRejects(t *testing.T) {
	now := time.Unix(1791400010, 0)
	b64 := base64.RawURLEncoding.EncodeToString
	cases := map[string]struct {
		token, secret, aud string
		now                time.Time
	}{
		"expired":           {vectorToken, vectorSecret, "lms", time.Unix(1791400061, 0)},
		"wrong secret":      {vectorToken, "other-secret", "lms", now},
		"wrong audience":    {vectorToken, vectorSecret, "daksara", now},
		"iat in future":     {dakssso.Sign(payload(1, "lms", "a@b.c", 1791400041, 1791400100), "k"), "k", "lms", now},
		"no dot":            {"abcdef", vectorSecret, "lms", now},
		"three segments":    {vectorToken + ".x", vectorSecret, "lms", now},
		"bad base64":        {"!!!." + "???", vectorSecret, "lms", now},
		"bad json":          {dakssso.Sign("{not json", "k"), "k", "lms", now},
		"version 2":         {dakssso.Sign(payload(2, "lms", "a@b.c", 1791400000, 1791400060), "k"), "k", "lms", now},
		"empty email":       {dakssso.Sign(payload(1, "lms", " ", 1791400000, 1791400060), "k"), "k", "lms", now},
		"lifetime too long": {dakssso.Sign(payload(1, "lms", "a@b.c", 1791400000, 1791400301), "k"), "k", "lms", now},
		"bad sig b64":       {b64([]byte(vectorPayload)) + ".***", vectorSecret, "lms", now},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := dakssso.Verify(tc.token, tc.secret, tc.aud, tc.now)
			require.True(t, errors.Is(err, dakssso.ErrInvalid), "got %v", err)
		})
	}
}

func TestVerifyAcceptsLifetimeUpTo300s(t *testing.T) {
	tok := dakssso.Sign(payload(1, "lms", "a@b.c", 1791400000, 1791400300), "k")
	_, err := dakssso.Verify(tok, "k", "lms", time.Unix(1791400010, 0))
	require.NoError(t, err)
}

func TestVerifyNormalizesEmail(t *testing.T) {
	tok := dakssso.Sign(payload(1, "lms", "  Budi@Example.COM ", 1791400000, 1791400060), "k")
	c, err := dakssso.Verify(tok, "k", "lms", time.Unix(1791400010, 0))
	require.NoError(t, err)
	require.Equal(t, "budi@example.com", c.Email)
}

func TestSafeReturn(t *testing.T) {
	require.Equal(t, "/lms/courses/a", dakssso.SafeReturn("/lms/courses/a", "/lms"))
	require.Equal(t, "/lms/courses/a?x=1#b", dakssso.SafeReturn("/lms/courses/a?x=1#b", "/lms"))
	for _, bad := range []string{"//evil.com", "https://evil.com", "/\\evil", "", "evil", "/a\\b",
		"/\t/evil.com", "/\r\n/evil.com", "/\n/evil.com", "/\x00x", "/\x7fx", "javascript:alert(1)", "/a\x1fb"} {
		require.Equal(t, "/lms", dakssso.SafeReturn(bad, "/lms"), bad)
	}
}

package domain_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/apptest"
	"lms/internal/config"
)

func TestBootDakCheckoutURL(t *testing.T) {
	env := apptest.NewWithConfig(t, func(c *config.Config) { c.DakCheckoutURL = "https://dak.co.id/kursus" })
	resp, body := env.Guest().GetURL("/lms/courses/x")
	require.Equal(t, 200, resp.StatusCode)
	require.Contains(t, string(body), `window["dak_checkout_url"] = "https://dak.co.id/kursus";`)

	plain := apptest.New(t)
	resp, body = plain.Guest().GetURL("/lms/courses/x")
	require.Equal(t, 200, resp.StatusCode)
	require.NotContains(t, string(body), "dak_checkout_url")
}

package config_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/config"
)

func TestLoadRequiresDatabaseURL(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "")
	_, err := config.Load()
	require.ErrorContains(t, err, "LMS_DATABASE_URL")
}

func TestLoadDefaults(t *testing.T) {
	// make (and a developer shell) export .env; defaults are about an empty env.
	for _, k := range []string{"LMS_ADDR", "LMS_PORT", "LMS_SITE_NAME", "LMS_PATH", "LMS_FILES_DIR"} {
		t.Setenv(k, "")
	}
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8000", c.Addr)
	require.Equal(t, "lms.localhost", c.SiteName)
	require.Equal(t, "lms", c.LMSPath)
	require.Equal(t, "./data/files", c.FilesDir)
}

func TestSignupDisabledEnvValues(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	for v, want := range map[string]bool{"1": true, "true": true, "TRUE": true, " True ": true, "": false, "0": false, "false": false, "yes": false} {
		t.Setenv("LMS_SIGNUP_DISABLED", v)
		c, err := config.Load()
		require.NoError(t, err)
		require.Equal(t, want, c.SignupDisabled, "%q", v)
	}
}

func TestLoadDakIntegration(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	t.Setenv("LMS_SIGNUP_DISABLED", "")
	t.Setenv("LMS_DAK_SSO_URL", "")
	t.Setenv("LMS_DAK_SSO_SECRET", "")
	t.Setenv("LMS_DAK_CHECKOUT_URL", "")
	c, err := config.Load()
	require.NoError(t, err)
	require.False(t, c.SignupDisabled)
	require.Empty(t, c.DakSSOURL)
	require.Empty(t, c.DakSSOSecret)
	require.Empty(t, c.DakCheckoutURL)

	t.Setenv("LMS_SIGNUP_DISABLED", "1")
	t.Setenv("LMS_DAK_SSO_URL", "https://dak.co.id/sso/lms")
	t.Setenv("LMS_DAK_SSO_SECRET", "s3cret")
	t.Setenv("LMS_DAK_CHECKOUT_URL", "https://dak.co.id/kursus")
	c, err = config.Load()
	require.NoError(t, err)
	require.True(t, c.SignupDisabled)
	require.Equal(t, "https://dak.co.id/sso/lms", c.DakSSOURL)
	require.Equal(t, "s3cret", c.DakSSOSecret)
	require.Equal(t, "https://dak.co.id/kursus", c.DakCheckoutURL)
}

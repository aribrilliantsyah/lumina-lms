// Package config loads runtime configuration from the environment.
package config

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// Config is the process-wide configuration.
type Config struct {
	DatabaseURL  string
	Addr         string
	SiteName     string
	LMSPath      string
	FilesDir     string
	Dev          bool
	CookieSecure bool
	// LogDir holds lumina.log and its rotated days; "-" turns file logging off.
	LogDir string
	// LogArchiveDays: daily files older than this are gzipped into LogDir/archive.
	LogArchiveDays int
	// LogKeepDays: archives older than this are deleted; 0 keeps them forever.
	LogKeepDays int
	// SignupDisabled (LMS_SIGNUP_DISABLED=1) forces self sign-up off,
	// overriding the disable_signup setting.
	SignupDisabled bool
	// DakSSOURL is the dak.co.id SSO issuer (LMS_DAK_SSO_URL); with
	// DakSSOSecret it enables "Masuk dengan akun DAK" and /sso/dak.
	DakSSOURL    string
	DakSSOSecret string
	// DakCheckoutURL (LMS_DAK_CHECKOUT_URL): paid courses are bought at
	// {DakCheckoutURL}/{course}/beli instead of the built-in billing page.
	DakCheckoutURL string
	// DistFS overrides the embedded SPA build (tests). Nil means embedded.
	DistFS fs.FS
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key))); err == nil && v >= 0 {
		return v
	}
	return def
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

// Load reads the LMS_* environment variables.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:    os.Getenv("LMS_DATABASE_URL"),
		Addr:           env("LMS_ADDR", ":"+env("LMS_PORT", "8000")),
		SiteName:       env("LMS_SITE_NAME", "lms.localhost"),
		LMSPath:        strings.Trim(env("LMS_PATH", "lms"), "/"),
		FilesDir:       env("LMS_FILES_DIR", "./data/files"),
		Dev:            os.Getenv("LMS_DEV") == "1",
		CookieSecure:   os.Getenv("LMS_COOKIE_SECURE") == "1",
		LogDir:         env("LMS_LOG_DIR", "./logs"),
		LogArchiveDays: envInt("LMS_LOG_ARCHIVE_DAYS", 30),
		LogKeepDays:    envInt("LMS_LOG_KEEP_DAYS", 365),
		SignupDisabled: envTrue(os.Getenv("LMS_SIGNUP_DISABLED")),
		DakSSOURL:      strings.TrimSpace(os.Getenv("LMS_DAK_SSO_URL")),
		DakSSOSecret:   os.Getenv("LMS_DAK_SSO_SECRET"),
		DakCheckoutURL: strings.TrimSpace(os.Getenv("LMS_DAK_CHECKOUT_URL")),
	}
	if c.DatabaseURL == "" {
		return c, errors.New("LMS_DATABASE_URL is required")
	}
	return c, nil
}

// envTrue: "1" or "true" (case-insensitive, surrounding spaces ignored).
func envTrue(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true"
}

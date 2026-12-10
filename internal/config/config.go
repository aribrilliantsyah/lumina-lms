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
	// S3 storage (optional; when S3Bucket + credentials are set, QRIS payment
	// proofs are uploaded to S3 instead of local disk).
	S3Endpoint       string
	S3Region         string
	S3Bucket         string
	S3AccessKey      string
	S3SecretKey      string
	S3ForcePathStyle bool
	// DistFS overrides the embedded SPA build (tests). Nil means embedded.
	DistFS fs.FS
}

// S3Enabled reports whether S3 object storage is configured.
func (c Config) S3Enabled() bool {
	return c.S3Bucket != "" && c.S3AccessKey != "" && c.S3SecretKey != ""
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

func firstEnv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// Load reads the LMS_* environment variables.
func Load() (Config, error) {
	s3Endpoint := firstEnv("LMS_S3_ENDPOINT", "S3_ENDPOINT")
	s3PathStyle := s3Endpoint != ""
	if v := firstEnv("LMS_S3_FORCE_PATH_STYLE", "S3_FORCE_PATH_STYLE"); v != "" {
		s3PathStyle = envTrue(v)
	}
	s3Region := firstEnv("LMS_S3_REGION", "S3_REGION")
	if s3Region == "" {
		s3Region = "us-east-1"
	}
	c := Config{
		DatabaseURL:      os.Getenv("LMS_DATABASE_URL"),
		Addr:             env("LMS_ADDR", ":"+env("LMS_PORT", "8000")),
		SiteName:         env("LMS_SITE_NAME", "lms.localhost"),
		LMSPath:          strings.Trim(env("LMS_PATH", "lms"), "/"),
		FilesDir:         env("LMS_FILES_DIR", "./data/files"),
		Dev:              os.Getenv("LMS_DEV") == "1",
		CookieSecure:     os.Getenv("LMS_COOKIE_SECURE") == "1",
		LogDir:           env("LMS_LOG_DIR", "./logs"),
		LogArchiveDays:   envInt("LMS_LOG_ARCHIVE_DAYS", 30),
		LogKeepDays:      envInt("LMS_LOG_KEEP_DAYS", 365),
		SignupDisabled:   envTrue(os.Getenv("LMS_SIGNUP_DISABLED")),
		DakSSOURL:        strings.TrimSpace(os.Getenv("LMS_DAK_SSO_URL")),
		DakSSOSecret:     os.Getenv("LMS_DAK_SSO_SECRET"),
		DakCheckoutURL:   strings.TrimSpace(os.Getenv("LMS_DAK_CHECKOUT_URL")),
		S3Endpoint:       s3Endpoint,
		S3Region:         s3Region,
		S3Bucket:         firstEnv("LMS_S3_BUCKET", "S3_BUCKET"),
		S3AccessKey:      firstEnv("LMS_S3_ACCESS_KEY", "S3_ACCESS_KEY_ID", "AWS_ACCESS_KEY_ID"),
		S3SecretKey:      firstEnv("LMS_S3_SECRET_KEY", "S3_SECRET_ACCESS_KEY", "AWS_SECRET_ACCESS_KEY"),
		S3ForcePathStyle: s3PathStyle,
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

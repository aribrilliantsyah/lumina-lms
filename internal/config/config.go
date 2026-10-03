// Package config loads runtime configuration from the environment.
package config

import (
	"errors"
	"io/fs"
	"os"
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
	// DistFS overrides the embedded SPA build (tests). Nil means embedded.
	DistFS fs.FS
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
		DatabaseURL:  os.Getenv("LMS_DATABASE_URL"),
		Addr:         env("LMS_ADDR", ":"+env("LMS_PORT", "8000")),
		SiteName:     env("LMS_SITE_NAME", "lms.localhost"),
		LMSPath:      strings.Trim(env("LMS_PATH", "lms"), "/"),
		FilesDir:     env("LMS_FILES_DIR", "./data/files"),
		Dev:          os.Getenv("LMS_DEV") == "1",
		CookieSecure: os.Getenv("LMS_COOKIE_SECURE") == "1",
	}
	if c.DatabaseURL == "" {
		return c, errors.New("LMS_DATABASE_URL is required")
	}
	return c, nil
}

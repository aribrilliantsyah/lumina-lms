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
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	c, err := config.Load()
	require.NoError(t, err)
	require.Equal(t, ":8000", c.Addr)
	require.Equal(t, "lms.localhost", c.SiteName)
	require.Equal(t, "lms", c.LMSPath)
	require.Equal(t, "./data/files", c.FilesDir)
}

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadDotenv(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(p, []byte(`# comment
LMS_T_PLAIN=a b
export LMS_T_EXPORTED=1
LMS_T_DQ="x # not a comment"
LMS_T_SQ='y'
LMS_T_TRAIL=z # trailing comment
LMS_T_EMPTY=
LMS_T_KEEP=from-file
`), 0o600))
	t.Setenv("LMS_T_KEEP", "from-env")
	for _, k := range []string{"LMS_T_PLAIN", "LMS_T_EXPORTED", "LMS_T_DQ", "LMS_T_SQ", "LMS_T_TRAIL", "LMS_T_EMPTY"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	require.NoError(t, LoadDotenv(p))
	require.Equal(t, "a b", os.Getenv("LMS_T_PLAIN"))
	require.Equal(t, "1", os.Getenv("LMS_T_EXPORTED"))
	require.Equal(t, "x # not a comment", os.Getenv("LMS_T_DQ"))
	require.Equal(t, "y", os.Getenv("LMS_T_SQ"))
	require.Equal(t, "z", os.Getenv("LMS_T_TRAIL"))
	require.Equal(t, "from-env", os.Getenv("LMS_T_KEEP"), "real env must win over the file")
	_, set := os.LookupEnv("LMS_T_EMPTY")
	require.True(t, set)

	require.NoError(t, LoadDotenv(filepath.Join(t.TempDir(), "missing.env")))
}

func TestPortShortcut(t *testing.T) {
	t.Setenv("LMS_DATABASE_URL", "postgres://x")
	t.Setenv("LMS_ADDR", "")
	t.Setenv("LMS_PORT", "9090")
	c, err := Load()
	require.NoError(t, err)
	require.Equal(t, ":9090", c.Addr)

	t.Setenv("LMS_ADDR", "127.0.0.1:7000")
	c, err = Load()
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:7000", c.Addr, "LMS_ADDR wins over LMS_PORT")
}

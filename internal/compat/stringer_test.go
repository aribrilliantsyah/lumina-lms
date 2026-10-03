package compat_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/document"
)

func TestCompatValuesStringify(t *testing.T) {
	require.Equal(t, "10:30:00", document.ToString(compat.Time(10*time.Hour+30*time.Minute)))
	require.Equal(t, "2026-10-03", document.ToString(compat.Date(time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC))))
	require.Equal(t, "2026-10-03 08:01:02", document.ToString(compat.Datetime(time.Date(2026, 10, 3, 8, 1, 2, 0, time.UTC))))
}

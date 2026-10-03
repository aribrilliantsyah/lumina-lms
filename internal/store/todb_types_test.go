package store_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"

	"lms/internal/compat"
	"lms/internal/store"
)

// Values returned by Get must be writable back unchanged (read-modify-write of child rows).
func TestToDBAcceptsStoreReadTypes(t *testing.T) {
	ts := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	v, err := store.ToDB("Date", compat.Date(ts))
	require.NoError(t, err)
	require.Equal(t, ts, v)
	v, err = store.ToDB("Datetime", compat.Datetime(ts))
	require.NoError(t, err)
	require.Equal(t, ts, v)
	v, err = store.ToDB("Time", compat.Time(9*time.Hour))
	require.NoError(t, err)
	require.Equal(t, pgtype.Time{Microseconds: (9 * time.Hour).Microseconds(), Valid: true}, v)
}

package db_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/testutil"
)

func TestMigrateCreatesSessionsAndRiver(t *testing.T) {
	pool := testutil.NewDB(t)
	var n int
	require.NoError(t, pool.QueryRow(context.Background(),
		`select count(*) from information_schema.tables where table_name in ('sessions','river_job','user_password','series')`).Scan(&n))
	require.Equal(t, 4, n)
}

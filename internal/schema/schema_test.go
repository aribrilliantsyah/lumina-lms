package schema_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/schema"
	"lms/internal/testutil"
)

func TestLoadAllDocTypes(t *testing.T) {
	r, err := schema.Load(schema.Embedded)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(r.All()), 80)
	c := r.MustGet("LMS Course")
	f, ok := c.Field("published")
	require.True(t, ok)
	require.Equal(t, "Check", f.Fieldtype)
	require.True(t, bool(r.MustGet("LMS Settings").IsSingle))
	require.True(t, bool(r.MustGet("Course Instructor").IsTable))
}

func TestTableName(t *testing.T) {
	require.Equal(t, "lms_course", schema.TableName("LMS Course"))
	require.Equal(t, "has_role", schema.TableName("Has Role"))
	require.Equal(t, "lms_quiz_violation_log", schema.TableName("LMS Quiz Violation Log"))
}

func TestColumnType(t *testing.T) {
	for ft, want := range map[string]string{"Check": "smallint", "Int": "bigint", "Float": "double precision",
		"Currency": "numeric(21,9)", "Date": "date", "Datetime": "timestamp(6)", "Time": "time(6)",
		"Data": "text", "Link": "text", "Text Editor": "text", "JSON": "jsonb", "Rating": "double precision"} {
		got, ok := schema.ColumnType(ft)
		require.True(t, ok)
		require.Equal(t, want, got, ft)
	}
	for _, ft := range []string{"Table", "Table MultiSelect", "Section Break", "Column Break", "Tab Break", "HTML", "Button"} {
		_, ok := schema.ColumnType(ft)
		require.False(t, ok, ft)
	}
}

func TestSyncCreatesTablesAndIsIdempotent(t *testing.T) {
	pool := testutil.NewDB(t)
	r, _ := schema.Load(schema.Embedded)
	ctx := context.Background()
	require.NoError(t, schema.Sync(ctx, pool, r))
	require.NoError(t, schema.Sync(ctx, pool, r))
	rows, err := pool.Query(ctx, `select column_name from information_schema.columns where table_name='course_instructor'`)
	require.NoError(t, err)
	var cols []string
	for rows.Next() {
		var c string
		_ = rows.Scan(&c)
		cols = append(cols, c)
	}
	require.Subset(t, cols, []string{"name", "parent", "parenttype", "parentfield", "instructor", "idx"})

	dt := r.MustGet("LMS Category")
	dt.Fields = append(dt.Fields, schema.Field{Fieldname: "x_new", Fieldtype: "Data"})
	r.Add(dt)
	require.NoError(t, schema.Sync(ctx, pool, r))
	var n int
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from information_schema.columns where table_name='lms_category' and column_name='x_new'`).Scan(&n))
	require.Equal(t, 1, n)
	require.NoError(t, pool.QueryRow(ctx, `select count(*) from information_schema.tables where table_name='lms_settings'`).Scan(&n))
	require.Equal(t, 0, n)
}

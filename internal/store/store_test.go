package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/store"
	"lms/internal/testutil"
)

func setup(t *testing.T) (*store.Store, *pgxpool.Pool, context.Context) {
	pool, r := testutil.NewSyncedDB(t)
	return store.New(r), pool, context.Background()
}

func excType(err error) string {
	if e, ok := err.(*compat.Error); ok {
		return e.ExcType
	}
	return ""
}

func TestInsertGetRoundTripWithChildren(t *testing.T) {
	st, pool, ctx := setup(t)
	d := document.Doc{"doctype": "LMS Course", "title": "Go 101", "name": "go-101", "description": "d", "short_introduction": "s",
		"instructors": []any{map[string]any{"instructor": "a@x.com"}}}
	_, err := st.Insert(ctx, pool, actor.System, d)
	require.NoError(t, err)
	got, err := st.Get(ctx, pool, "LMS Course", "go-101")
	require.NoError(t, err)
	require.Equal(t, "Go 101", got.Str("title"))
	kids := got.Children("instructors")
	require.Len(t, kids, 1)
	require.Equal(t, "a@x.com", kids[0].Str("instructor"))
	require.Equal(t, int64(1), kids[0].Int("idx"))
	require.Equal(t, "Administrator", got.Str("owner"))
	require.Equal(t, int64(0), got.Int("published"))
}

func TestInsertFieldNamingKeepsUnicode(t *testing.T) {
	st, pool, ctx := setup(t)
	_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "Pengembangan Diri & Karier"})
	require.NoError(t, err)
	_, err = st.Get(ctx, pool, "LMS Category", "Pengembangan Diri & Karier")
	require.NoError(t, err)
	_, err = st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "Pengembangan Diri & Karier"})
	require.Equal(t, "DuplicateEntryError", excType(err))
}

func TestInsertUnknownFieldAndMandatory(t *testing.T) {
	st, pool, ctx := setup(t)
	_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "x", "nope": 1})
	require.Equal(t, "ValidationError", excType(err))
	_, err = st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Course", "name": "c"})
	require.Equal(t, "MandatoryError", excType(err))
}

func TestUpdateChildRowMoveRefused(t *testing.T) {
	st, pool, ctx := setup(t)
	a, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Course", "name": "a", "title": "A", "description": "d", "short_introduction": "s",
		"instructors": []any{map[string]any{"instructor": "x@x.com"}}})
	require.NoError(t, err)
	_, err = st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Course", "name": "b", "title": "B", "description": "d", "short_introduction": "s"})
	require.NoError(t, err)
	row := a.Children("instructors")[0].Name()
	_, err = st.Update(ctx, pool, actor.System, "LMS Course", "b", document.Doc{"instructors": []any{map[string]any{"name": row, "instructor": "y@x.com"}}})
	require.Equal(t, "PermissionError", excType(err))
	got, _ := st.Get(ctx, pool, "LMS Course", "a")
	require.Len(t, got.Children("instructors"), 1)
}

func TestDeleteLinked(t *testing.T) {
	st, pool, ctx := setup(t)
	_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "Web"})
	require.NoError(t, err)
	_, err = st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Course", "name": "c", "title": "C", "description": "d", "short_introduction": "s", "category": "Web"})
	require.NoError(t, err)
	err = st.Delete(ctx, pool, "LMS Category", "Web")
	require.Equal(t, "LinkExistsError", excType(err))
}

func TestSingles(t *testing.T) {
	st, pool, ctx := setup(t)
	got, err := st.Get(ctx, pool, "LMS Settings", "LMS Settings")
	require.NoError(t, err)
	require.Equal(t, int64(30), got.Int("lesson_dwell_time"))
	_, err = st.Update(ctx, pool, actor.System, "LMS Settings", "LMS Settings", document.Doc{"lesson_dwell_time": 45})
	require.NoError(t, err)
	got, _ = st.Get(ctx, pool, "LMS Settings", "LMS Settings")
	require.Equal(t, int64(45), got.Int("lesson_dwell_time"))
}

func TestNamingFormatSeriesAndAutoincrement(t *testing.T) {
	st, pool, ctx := setup(t)
	d1, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Assignment Submission", "assignment": "a", "member": "m@x.com"})
	require.NoError(t, err)
	require.Equal(t, "ASG-SUB-00001", d1.Name())
	d2, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Assignment Submission", "assignment": "a", "member": "m@x.com"})
	require.NoError(t, err)
	require.Equal(t, "ASG-SUB-00002", d2.Name())
}

func TestRenameUpdatesLinks(t *testing.T) {
	st, pool, ctx := setup(t)
	_, _ = st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": "X"})
	_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Course", "name": "c", "title": "C", "description": "d", "short_introduction": "s", "category": "X"})
	require.NoError(t, err)
	require.NoError(t, st.Rename(ctx, pool, "LMS Category", "X", "Y"))
	c, _ := st.Get(ctx, pool, "LMS Course", "c")
	require.Equal(t, "Y", c.Str("category"))
}

func TestGetListFilterShapes(t *testing.T) {
	st, pool, ctx := setup(t)
	for _, c := range []string{"Web Development", "Business", "Design"} {
		_, err := st.Insert(ctx, pool, actor.System, document.Doc{"doctype": "LMS Category", "category": c})
		require.NoError(t, err)
	}
	dt := st.Reg.MustGet("LMS Category")
	shapes := []any{
		map[string]any{"category": []any{"like", "%web%"}},
		[]any{[]any{"category", "like", "%web%"}},
		[]any{[]any{"LMS Category", "category", "like", "%web%"}},
		`{"category": ["like", "%web%"]}`,
	}
	for _, s := range shapes {
		f, err := store.ParseFilters(dt, s)
		require.NoError(t, err)
		rows, err := st.List(ctx, pool, store.ListQuery{Doctype: "LMS Category", Fields: []string{"name"}, Filters: f})
		require.NoError(t, err)
		require.Len(t, rows, 1, "%v", s)
		require.Equal(t, "Web Development", rows[0].Name())
	}
	_, err := store.ParseFields(dt, []any{"name; drop table x"})
	require.Error(t, err)
	order, err := store.ParseOrderBy(dt, "category asc")
	require.NoError(t, err)
	rows, err := st.List(ctx, pool, store.ListQuery{Doctype: "LMS Category", Fields: []string{"name"}, OrderBy: "category asc", Start: 1, Limit: 1})
	require.NoError(t, err)
	_ = order
	require.Equal(t, "Design", rows[0].Name())
	f, _ := store.ParseFilters(dt, map[string]any{"category": []any{"in", []any{"Business", "Design"}}})
	n, err := st.Count(ctx, pool, store.ListQuery{Doctype: "LMS Category", Filters: f})
	require.NoError(t, err)
	require.Equal(t, int64(2), n)
}

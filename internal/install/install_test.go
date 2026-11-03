package install_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
	"lms/internal/hooks"
	"lms/internal/install"
	"lms/internal/model"
	"lms/internal/perm"
	"lms/internal/store"
	"lms/internal/testutil"
)

func setup(t *testing.T) (*model.Model, context.Context) {
	t.Helper()
	pool, r := testutil.NewSyncedDB(t)
	m := model.New(pool, store.New(r), perm.New(r), hooks.New(), r)
	ctx := model.Sudo(actor.With(context.Background(), actor.System))
	return m, ctx
}

func TestInstallSeedsRupiah(t *testing.T) {
	m, ctx := setup(t)
	require.NoError(t, install.Run(ctx, m, "secret"))

	require.True(t, m.Exists(ctx, "Currency", "IDR"))
	doc, err := m.Get(ctx, "Currency", "IDR")
	require.NoError(t, err)
	require.Equal(t, "IDR", doc.Str("currency_name"))
	require.Equal(t, int64(1), doc.Int("enabled"))
	require.Equal(t, "Sen", doc.Str("fraction"))
	require.Equal(t, int64(100), doc.Int("fraction_units"))
	require.Equal(t, "Rp", doc.Str("symbol"))
	require.Equal(t, "#.###,##", doc.Str("number_format"))

	cnt, err := m.Count(ctx, store.ListQuery{Doctype: "Currency"})
	require.NoError(t, err)
	require.Equal(t, int64(1), cnt)

	ls, err := m.Store.GetSingle(ctx, m.DB(ctx), "LMS Settings")
	require.NoError(t, err)
	require.Equal(t, "IDR", ls.Str("default_currency"))
}

func TestInstallIsIdempotentForCurrency(t *testing.T) {
	m, ctx := setup(t)
	require.NoError(t, install.Run(ctx, m, "secret"))
	require.NoError(t, install.Run(ctx, m, "secret"))

	cnt, err := m.Count(ctx, store.ListQuery{Doctype: "Currency"})
	require.NoError(t, err)
	require.Equal(t, int64(1), cnt)
	require.True(t, m.Exists(ctx, "Currency", "IDR"))
}

func TestInstallKeepsAdminDefaultCurrency(t *testing.T) {
	m, ctx := setup(t)

	_, err := m.Insert(ctx, document.Doc{
		"doctype":       "Currency",
		"currency_name": "USD",
		"name":          "USD",
		"enabled":       1,
		"fraction":      "Cent",
		"fraction_units": 100,
		"symbol":        "$",
		"number_format": "#,###.##",
	})
	require.NoError(t, err)

	_, err = m.Store.Update(ctx, m.DB(ctx), actor.System, "LMS Settings", "LMS Settings", document.Doc{
		"default_currency": "USD",
	})
	require.NoError(t, err)

	require.NoError(t, install.Run(ctx, m, "secret"))

	ls, err := m.Store.GetSingle(ctx, m.DB(ctx), "LMS Settings")
	require.NoError(t, err)
	require.Equal(t, "USD", ls.Str("default_currency"))

	require.True(t, m.Exists(ctx, "Currency", "IDR"))
}

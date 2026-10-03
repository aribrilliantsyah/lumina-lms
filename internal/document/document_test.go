package document_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/actor"
	"lms/internal/document"
)

func TestBool(t *testing.T) {
	for _, v := range []any{1, int64(1), "1", true, json.Number("1")} {
		require.True(t, document.Doc{"x": v}.Bool("x"), "%#v", v)
	}
	for _, v := range []any{0, "0", false, nil, ""} {
		require.False(t, document.Doc{"x": v}.Bool("x"), "%#v", v)
	}
}

func TestChildren(t *testing.T) {
	var d document.Doc
	require.NoError(t, json.Unmarshal([]byte(`{"rows":[{"a":1},{"a":2}]}`), &d))
	require.Len(t, d.Children("rows"), 2)
}

func TestAdminHasRole(t *testing.T) {
	require.True(t, actor.System.HasRole("Anything"))
	require.False(t, actor.Guest.HasRole("LMS Student"))
}

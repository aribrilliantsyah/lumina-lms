package i18n

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTranslationsBilingual(t *testing.T) {
	id := Translations("id")
	require.NotEmpty(t, id)
	require.Equal(t, "Kursus", id["Courses"])
	require.Equal(t, "Kelas", id["Batches"])
	require.Equal(t, "Beranda", id["Home"])
	require.Equal(t, "Ganti bahasa", id["Switch language"])

	en := Translations("en")
	require.Empty(t, en)
}

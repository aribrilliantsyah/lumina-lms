package community

import (
	"testing"

	"github.com/stretchr/testify/require"

	"lms/internal/document"
)

func TestBadgeConditions(t *testing.T) {
	doc := document.Doc{"progress": float64(100), "enabled": int64(1), "status": "Pass", "title": "Intro", "score": int64(7)}
	for cond, want := range map[string]bool{
		"doc.progress == 100":                            true,
		"doc.progress >= 50 and doc.enabled":             true,
		"doc.status == 'Fail' or doc.score > 5":          true,
		"not doc.enabled":                                false,
		`doc.get("status") in ["Pass", "Done"]`:          true,
		`doc["title"] not in ("x")`:                      true,
		"doc.missing":                                    false,
		"doc.score * 2 - 4 == 10":                        true,
		"doc.enabled == True":                            true,
		"(doc.score + 1) / 2 == 4 and 'In' in doc.title": true,
	} {
		require.Equal(t, want, evalCondition(doc, cond), cond)
	}
	for _, bad := range []string{"doc.enabled ==", "__import__('os')", "doc.x(", "1 +* 2", "'open"} {
		_, err := parseCondition(bad)
		require.Error(t, err, bad)
	}
}

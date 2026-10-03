package lesson

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Port of lms/tests/security/test_form_control_tag_parity.py.
func TestFormControlTagParity(t *testing.T) {
	src, err := os.ReadFile("../../../frontend/src/directives/safeHtmlLevels.ts")
	require.NoError(t, err, "safeHtmlLevels.ts moved; repoint this guard")
	m := regexp.MustCompile(`(?s)rich:\s*\{.*?FORBID_TAGS:\s*\[(.*?)\]`).FindSubmatch(src)
	require.NotNil(t, m, "could not find the rich profile's FORBID_TAGS; repair this guard")
	var frontend []string
	for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllSubmatch(m[1], -1) {
		frontend = append(frontend, string(q[1]))
	}
	backend := append([]string{}, formControlTags...)
	sort.Strings(frontend)
	sort.Strings(backend)
	require.Equal(t, frontend, backend, "safeHtmlLevels.ts and formControlTags have diverged")

	for _, tag := range formControlTags {
		out := sanitizeRichText("<p>x</p><" + tag + ">Login</" + tag + ">")
		require.NotContains(t, strings.ToLower(out), "<"+tag, tag)
	}
	require.Equal(t, "<p>x</p>Login", sanitizeRichText(`<p>x</p><button onclick="evil()">Login</button>`))
	require.Equal(t, "plain", sanitizeRichText("plain"))
}

func TestContentHelpers(t *testing.T) {
	require.Equal(t, []macro{{"YouTubeVideo", "abc"}, {"Quiz", "q-1"}}, findMacros(`{{ YouTubeVideo("abc") }} text {{Quiz('q-1')}}`))
	require.Equal(t, "icon-youtube", lessonIcon(`{{ Video("x") }}`, ""))
	require.Equal(t, "icon-quiz", lessonIcon("", `{"blocks":[{"type":"quiz","data":{"quiz":"q"}}]}`))
	require.Equal(t, "icon-youtube", lessonIcon("", `{"blocks":[{"type":"upload","data":{"file_type":"MP4"}}]}`))
	require.Equal(t, "icon-list", lessonIcon("", `not json`))
	require.Len(t, editorjsBlocks(`{"blocks":[1,{"type":"quiz","data":"x"},{"type":"quiz","data":null},{"type":"ok"}]}`), 1)

	require.Equal(t, "not json <b>", sanitizeEditorJS("not json <b>"))
	out := sanitizeEditorJS(`{"blocks":[{"type":"paragraph","data":{"text":"<img src=x onerror=alert(1)>hi"}}],"time":1765194986690}`).(string)
	require.NotContains(t, out, "onerror")
	require.Contains(t, out, "1765194986690")

	require.Equal(t, `"`+serveResourceEndpoint+`/private/files/a%20b.pdf"`, rewritePrivateMedia(`"/private/files/a b.pdf"`))
}
